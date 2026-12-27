package graphql

import (
	"errors"
	"fmt"

	"github.com/graphql-go/graphql/language/ast"
	"github.com/graphql-go/graphql/language/parser"
	"github.com/graphql-go/graphql/language/source"
)

const (
	// maxQueryDepth 查询最大嵌套深度
	maxQueryDepth = 5
	// maxQueryComplexity 根级最大并行字段数（片段展开后）
	maxQueryComplexity = 50
	// maxFieldsPerSelectionSet 单个 selection set 展开片段后的最大字段数
	//
	// graphql-go 的 OverlappingFieldsCanBeMergedRule 会对同一 selection set 内
	// 同名响应字段做两两比较（vendor/github.com/graphql-go/graphql/
	// rules_overlapping_fields_can_be_merged.go 的 collectConflictsWithin，
	// 嵌套 for 循环），复杂度是 O(k²)。只要 k 能被撑大，一个未授权请求就能在
	// 任何解析器真正执行前吃掉几十秒 CPU，因此必须限制单个 set 的字段规模。
	maxFieldsPerSelectionSet = 50
	// maxTotalFields 整个文档允许的最大字段节点数（片段全部展开后统计）
	maxTotalFields = 500
	// maxExpandedFields 整个文档「完全展开」后的字段实例总数上限
	//
	// 上面三个上限（深度 / 根级字段数 / 单 set 字段数）都只统计**一层**，
	// 挡不住「逐层放大」：片段在**每个引用处**都会被展开一次，于是规模按
	// 层数乘法增长，而不是相加。相邻两层只要用同一个 response name（加个
	// 别名即可），graphql-go 的 OverlappingFieldsCanBeMergedRule 就会在
	// 「集合 vs 片段」「片段 vs 片段」之间反复交叉比较（collectConflictsBetween
	// + collectConflictsBetweenFieldsAndFragment + collectConflictsBetweenFragments），
	// 每一层把上一层的比较数乘一遍。
	//
	// 实测（当前 schema，5 层链，每层 n 个同别名字段）：
	//   展开规模 E=322    → 24ms
	//   展开规模 E=1,278  → 376ms
	//   展开规模 E=3,748  → 2.8s
	//   展开规模 E=9,070  → 14.3s
	//   展开规模 E=19,206 → 63s
	// 查询体只有几百字节，且旧的三层上限全部放行。展开规模与实际代价同向，
	// 所以用它当闸门：把 E 限制住，验证与执行两段开销一起被按住。
	//
	// 正常查询的展开规模远小于此：没有片段乘法时 E 等于 AST 字段节点数
	// （受 maxTotalFields=500 约束），因此这个上限不会误伤正常请求。
	maxExpandedFields = 1000
	// maxQueryBytes 查询语句最大字节数
	maxQueryBytes = 64 * 1024
	// countSaturate 计数饱和上限，避免片段互相引用时计数溢出
	countSaturate = 1 << 30
)

var (
	// ErrQueryTooDeep 查询嵌套过深
	ErrQueryTooDeep = errors.New("Query too deep")
	// ErrQueryTooComplex 根级并行字段过多
	ErrQueryTooComplex = errors.New("Query too complex")
	// ErrQueryTooManyFields 查询字段过多
	ErrQueryTooManyFields = errors.New("Query has too many fields")
	// ErrQueryTooExpanded 查询完全展开后的规模过大
	ErrQueryTooExpanded = errors.New("Query expands to too many fields")
	// ErrQueryTooLong 查询语句过长
	ErrQueryTooLong = errors.New("Query is too long")
	// ErrFragmentCycle 片段存在循环引用
	ErrFragmentCycle = errors.New("Fragment cycle detected")
	// ErrInvalidQuery 查询语句无法解析
	ErrInvalidQuery = errors.New("invalid GraphQL query")
)

// queryStats 查询规模统计结果（所有指标都基于片段完全展开后的文档）
type queryStats struct {
	// Depth 展开片段后的最大嵌套深度
	Depth int
	// RootFields 根级并行字段数（片段展开后），多个 operation 取最大值
	RootFields int
	// TotalFields 文档中的字段节点总数（按 AST 节点去重）
	TotalFields int
	// MaxSetFields 单个 selection set 展开片段后的最大字段数
	MaxSetFields int
	// ExpandedFields 文档完全展开（片段按每个引用处乘法展开）后的字段实例总数
	ExpandedFields int
}

// queryCounter 负责把查询文档按片段展开后统计规模
type queryCounter struct {
	// fragments 文档中定义的全部片段（包含未被引用的片段）
	fragments map[string]*ast.FragmentDefinition
	// fragmentFields 记忆化的片段直接字段数，避免片段嵌套导致的重复展开
	fragmentFields map[string]int
	// fragmentDepths 记忆化的片段内部深度，避免片段嵌套导致的重复计算
	fragmentDepths map[string]int
	// visited 已统计过的 selection set，保证字段节点按 AST 节点去重计数
	visited map[*ast.SelectionSet]bool
	// expanded 记忆化「完全展开」的字段实例数，避免片段嵌套时重复展开
	expanded map[*ast.SelectionSet]int
	stats    queryStats
}

// analyzeQuery 解析查询并统计规模。
// 超过限制时返回对应的哨兵错误（ErrQueryTooComplex 等），由调用方直接拒绝请求。
func analyzeQuery(query string) (*queryStats, error) {
	if len(query) > maxQueryBytes {
		return nil, ErrQueryTooLong
	}

	doc, err := parser.Parse(parser.ParseParams{
		Source: source.NewSource(&source.Source{
			Body: []byte(query),
		}),
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidQuery, err.Error())
	}

	c := &queryCounter{
		fragments:      map[string]*ast.FragmentDefinition{},
		fragmentFields: map[string]int{},
		fragmentDepths: map[string]int{},
		visited:        map[*ast.SelectionSet]bool{},
		expanded:       map[*ast.SelectionSet]int{},
	}

	// 收集全部片段定义：graphql-go 的校验会遍历文档里的每一个 selection set，
	// 未被引用的片段同样会进入两两比较，所以不能只统计被引用的片段。
	for _, def := range doc.Definitions {
		if fd, ok := def.(*ast.FragmentDefinition); ok && fd.Name != nil {
			c.fragments[fd.Name.Value] = fd
		}
	}

	if err := c.detectFragmentCycles(); err != nil {
		return nil, err
	}

	for _, def := range doc.Definitions {
		switch d := def.(type) {
		case *ast.OperationDefinition:
			if d.SelectionSet == nil {
				continue
			}
			c.walk(d.SelectionSet)
			// 根级并行字段数：片段在引用处展开后计入根级
			if root := c.countSelectionSet(d.SelectionSet); root > c.stats.RootFields {
				c.stats.RootFields = root
			}
			if depth := c.selectionSetDepth(d.SelectionSet, 1); depth > c.stats.Depth {
				c.stats.Depth = depth
			}
		case *ast.FragmentDefinition:
			if d.SelectionSet == nil {
				continue
			}
			c.walk(d.SelectionSet)
		}
	}

	// 完全展开规模：片段在**每个引用处**各展开一次，规模按层数乘法增长。
	// 这是「逐层放大」绕过的主闸门（见 maxExpandedFields 的实测数据）。
	for _, def := range doc.Definitions {
		switch d := def.(type) {
		case *ast.OperationDefinition:
			c.stats.ExpandedFields = addCapped(c.stats.ExpandedFields, c.expandedSize(d.SelectionSet))
		case *ast.FragmentDefinition:
			c.stats.ExpandedFields = addCapped(c.stats.ExpandedFields, c.expandedSize(d.SelectionSet))
		}
	}

	switch {
	case c.stats.Depth > maxQueryDepth:
		return &c.stats, ErrQueryTooDeep
	case c.stats.RootFields > maxQueryComplexity:
		return &c.stats, ErrQueryTooComplex
	case c.stats.MaxSetFields > maxFieldsPerSelectionSet:
		return &c.stats, ErrQueryTooManyFields
	case c.stats.TotalFields > maxTotalFields:
		return &c.stats, ErrQueryTooManyFields
	case c.stats.ExpandedFields > maxExpandedFields:
		return &c.stats, ErrQueryTooExpanded
	}
	return &c.stats, nil
}

// expandedSize 计算 selection set 完全展开后的字段实例数。
//
// 片段在每个引用处都被展开一次，所以「引用一次 50 字段的片段」就是 50 个实例；
// 片段里再套片段就会乘法增长（n 层链、每层 n 个字段 → n^层数 个实例）。
// 这正是 graphql-go 交叉比较时真正要处理的规模，也是解析器实际要执行的规模。
//
// 结果按 selection set 记忆化：同一个片段的展开结果只算一次，
// 但它被引用几次就在总和中出现几次（乘法来自调用处的求和，不是来自递归）。
func (c *queryCounter) expandedSize(set *ast.SelectionSet) int {
	if set == nil {
		return 0
	}
	if v, ok := c.expanded[set]; ok {
		return v
	}
	// 先占位，防止异常结构导致递归展开（片段循环已在前面拦掉）
	c.expanded[set] = 0

	total := 0
	for _, sel := range set.Selections {
		switch s := sel.(type) {
		case *ast.Field:
			total = addCapped(total, 1)
			total = addCapped(total, c.expandedSize(s.SelectionSet))
		case *ast.InlineFragment:
			total = addCapped(total, c.expandedSize(s.SelectionSet))
		case *ast.FragmentSpread:
			if s.Name == nil {
				continue
			}
			frag := c.fragments[s.Name.Value]
			if frag == nil {
				// 未定义的片段交给 graphql 自身报错，这里不计数
				continue
			}
			total = addCapped(total, c.expandedSize(frag.SelectionSet))
		}
	}
	c.expanded[set] = total
	return total
}

// detectFragmentCycles 检测片段之间的循环引用。
// 循环片段既是无效 GraphQL，也会在展开统计时造成无限递归，必须先拦掉。
func (c *queryCounter) detectFragmentCycles() error {
	const (
		visiting = 1
		visited  = 2
	)
	state := map[string]int{}

	var visit func(name string) error
	visit = func(name string) error {
		switch state[name] {
		case visiting:
			return ErrFragmentCycle
		case visited:
			return nil
		}
		state[name] = visiting
		frag := c.fragments[name]
		if frag != nil && frag.SelectionSet != nil {
			for _, sel := range frag.SelectionSet.Selections {
				spread, ok := sel.(*ast.FragmentSpread)
				if !ok || spread.Name == nil {
					continue
				}
				if err := visit(spread.Name.Value); err != nil {
					return err
				}
			}
		}
		state[name] = visited
		return nil
	}

	for name := range c.fragments {
		if err := visit(name); err != nil {
			return err
		}
	}
	return nil
}

// walk 遍历 selection set，统计字段节点总数与单个 set 的最大字段数。
// 片段引用不在这里展开：片段自身的 selection set 会在片段定义处单独统计。
func (c *queryCounter) walk(set *ast.SelectionSet) {
	if set == nil || c.visited[set] {
		return
	}
	c.visited[set] = true

	if direct := c.countSelectionSet(set); direct > c.stats.MaxSetFields {
		c.stats.MaxSetFields = direct
	}

	for _, sel := range set.Selections {
		switch s := sel.(type) {
		case *ast.Field:
			c.stats.TotalFields++
			c.walk(s.SelectionSet)
		case *ast.InlineFragment:
			c.walk(s.SelectionSet)
		case *ast.FragmentSpread:
			// 片段定义的 selection set 由 walk 在片段定义处处理
		}
	}
}

// countSelectionSet 统计 selection set 在当前层（片段在引用处展开）的字段数。
// 只统计本层字段，不下钻字段的子选择集。
func (c *queryCounter) countSelectionSet(set *ast.SelectionSet) int {
	if set == nil {
		return 0
	}
	total := 0
	for _, sel := range set.Selections {
		switch s := sel.(type) {
		case *ast.Field:
			total = addCapped(total, 1)
		case *ast.InlineFragment:
			total = addCapped(total, c.countSelectionSet(s.SelectionSet))
		case *ast.FragmentSpread:
			total = addCapped(total, c.fragmentFieldCount(s.Name))
		}
	}
	return total
}

// fragmentFieldCount 返回片段被引用时在引用处贡献的字段数，结果记忆化。
func (c *queryCounter) fragmentFieldCount(name *ast.Name) int {
	if name == nil {
		return 0
	}
	key := name.Value
	if cached, ok := c.fragmentFields[key]; ok {
		return cached
	}
	frag := c.fragments[key]
	if frag == nil {
		// 未定义的片段交给 graphql 自身报错，这里不计数
		c.fragmentFields[key] = 0
		return 0
	}
	// 先占位，防止异常结构导致递归展开
	c.fragmentFields[key] = countSaturate
	count := c.countSelectionSet(frag.SelectionSet)
	c.fragmentFields[key] = count
	return count
}

// selectionSetDepth 计算 selection set 的最大层级（片段在引用处展开）。
// base 是本层的层级号（根级为 1）。
func (c *queryCounter) selectionSetDepth(set *ast.SelectionSet, base int) int {
	if set == nil {
		return base - 1
	}
	maxDepth := base - 1
	for _, sel := range set.Selections {
		switch s := sel.(type) {
		case *ast.Field:
			depth := base
			if s.SelectionSet != nil && len(s.SelectionSet.Selections) > 0 {
				depth = c.selectionSetDepth(s.SelectionSet, base+1)
			}
			if depth > maxDepth {
				maxDepth = depth
			}
		case *ast.InlineFragment:
			if depth := c.selectionSetDepth(s.SelectionSet, base); depth > maxDepth {
				maxDepth = depth
			}
		case *ast.FragmentSpread:
			// 片段内字段与引用处在同一层，片段内部深度额外叠加
			if fragDepth := c.fragmentDepth(s.Name); fragDepth > 0 {
				if depth := base + fragDepth - 1; depth > maxDepth {
					maxDepth = depth
				}
			}
		}
	}
	return maxDepth
}

// fragmentDepth 返回片段内部的最大层级（片段根为第 1 层），结果记忆化。
func (c *queryCounter) fragmentDepth(name *ast.Name) int {
	if name == nil {
		return 0
	}
	key := name.Value
	if cached, ok := c.fragmentDepths[key]; ok {
		return cached
	}
	frag := c.fragments[key]
	if frag == nil {
		c.fragmentDepths[key] = 0
		return 0
	}
	// 先占位，防止异常结构导致递归展开
	c.fragmentDepths[key] = countSaturate
	depth := c.selectionSetDepth(frag.SelectionSet, 1)
	c.fragmentDepths[key] = depth
	return depth
}

// addCapped 饱和加法，防止计数溢出
func addCapped(a, b int) int {
	if a >= countSaturate || b >= countSaturate {
		return countSaturate
	}
	if sum := a + b; sum > countSaturate {
		return countSaturate
	} else {
		return sum
	}
}

// queryErrorMessage 把守卫错误转换成可展示给调用方的提示
func queryErrorMessage(err error) string {
	switch {
	case errors.Is(err, ErrQueryTooDeep):
		return ErrQueryTooDeep.Error()
	case errors.Is(err, ErrQueryTooComplex):
		return ErrQueryTooComplex.Error()
	case errors.Is(err, ErrQueryTooManyFields):
		return ErrQueryTooManyFields.Error()
	case errors.Is(err, ErrQueryTooExpanded):
		return ErrQueryTooExpanded.Error()
	case errors.Is(err, ErrQueryTooLong):
		return ErrQueryTooLong.Error()
	case errors.Is(err, ErrFragmentCycle):
		return ErrFragmentCycle.Error()
	default:
		return ErrInvalidQuery.Error()
	}
}
