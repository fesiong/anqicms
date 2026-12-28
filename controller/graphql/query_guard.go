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
	// maxLiteralDepth 实参值里允许的最大嵌套深度
	//
	// graphql-go v0.8.1 的校验与报错对「深层嵌套的值」是 O(D²)：
	// 类型不匹配时 coerceString 会用 fmt.Sprint 把整棵子树在每一层重新打印一遍；
	// 类型匹配时 ValidateDocument 的 visitor 每层都要 json.Marshal + json.Unmarshal
	// 一次子树。
	//
	// 实测（未认证的真实 HTTP 链路，POST /api/graphql，本机单核，重复多次取区间）：
	//   类型不匹配路径（String 实参收到对象）1000 层 / 4 KB → 87~104 秒
	//                                     2000 层 / 8 KB → 518~619 秒
	//   类型匹配路径（JSON 标量实参）    1000 层 / 4 KB → 143 毫秒
	//                                     2000 层 / 8 KB → 775 毫秒
	//   更深一层：4000 层 → 1.81 秒；16000 层 / 64 KB（正好是 maxQueryBytes 上限）→ 30~46 秒
	// 而且旧漏洞把整棵子树塞进错误消息回吐给客户端（既是 CPU 炸弹也是响应放大）。
	// 这些查询的选择集深度只有 2、字段只有 1 个 → 只统计选择集的旧上限全部放行，
	// 所以必须在守卫里单独统计**值节点**。
	//
	// 上游 graphql-go v0.8.1（2023-04）至今没有修复版，而 vendor/ 在 .gitignore 里、
	// 无法持久地打补丁 —— 只能在我们这一层挡住。
	// 正常业务里的实参嵌套不会超过 10 层，这里留 32 层足够宽松。
	maxLiteralDepth = 32
	// maxLiteralNodes 整个查询里允许的值节点总数上限。
	//
	// 深度封顶之后，剩下的风险是「又宽又浅」的值（例如几万个并列的键）。
	// 查询语句本身受 maxQueryBytes（64 KB）限制，节点总数天然有界，
	// 但仍然给一个显式上限，避免把校验时间交给攻击者控制。
	maxLiteralNodes = 5000
	// maxTypeNesting 变量类型里允许的最大包装层数（List / NonNull）。
	//
	// 变量类型不是「值节点」，但 graphql-go v0.8.1 的校验对嵌套 List 类型
	// 同样会退化到 O(D²)：实测 query($v: [[[…Int…]]]) { __typename }
	// 14 KB / 7000 层 → validate 278 ms，60 KB / 30000 层 → 6.46 s。
	// 正常查询的变量类型只有几层，留 32 层足够宽松。
	maxTypeNesting = 32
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
	// ErrQueryTooDeepLiteral 实参值的嵌套层数超限
	ErrQueryTooDeepLiteral = errors.New("Query literal nests too deeply")
	// ErrQueryTooManyLiteralNodes 查询里的值节点总数超限
	ErrQueryTooManyLiteralNodes = errors.New("Query has too many literal nodes")
	// ErrQueryUnsupportedDefinition 文档里含有不可执行的 type-system 定义
	ErrQueryUnsupportedDefinition = errors.New("Query contains unsupported definition")
	// ErrQueryTooDeepType 变量类型的包装层数超限
	ErrQueryTooDeepType = errors.New("Query type nests too deeply")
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
	// LiteralDepth 实参值（字面量）的最大嵌套深度
	//
	// 与 Depth 分开统计：Depth 描述「选择集」有多深，LiteralDepth 描述「实参值」
	// 有多深。graphql-go 对后者是 O(D²)，两者必须各有各的上限。
	LiteralDepth int
	// LiteralNodes 文档里的值节点总数（对象/列表/标量各计一个）
	LiteralNodes int
	// TypeDepth 变量类型里 List / NonNull 包装的最大层数
	TypeDepth int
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
			// operation 级别的指令与变量默认值里的值节点也要统计
			c.countDirectives(d.Directives)
			for _, vd := range d.VariableDefinitions {
				if vd == nil {
					continue
				}
				c.countValue(vd.DefaultValue, 0)
				if depth := typeNestingDepth(vd.Type); depth > c.stats.TypeDepth {
					c.stats.TypeDepth = depth
				}
			}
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
			// 片段定义上的指令里也可能有实参值
			c.countDirectives(d.Directives)
			if d.SelectionSet == nil {
				continue
			}
			c.walk(d.SelectionSet)
		default:
			// graphql-go 的 parser.Parse 接受 type-system 定义（SDL，如
			// input X { a: String = {a:{…}} }、type Query { … }），它们没有
			// Operation/Fragment 也就不会被上面的选择集 / 值节点统计覆盖，
			// 但 graphql.Do 的 ValidateDocument 仍会遍历里面的默认值字面量与
			// 指令实参（对深层值同样是 O(D²)）。GraphQL 执行端点本来也不接受
			// 这类文档（执行阶段才报 cannot execute a request containing ...），
			// 这里直接拒绝，避免它们绕过值节点闸门。
			return &c.stats, ErrQueryUnsupportedDefinition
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
	case c.stats.LiteralDepth > maxLiteralDepth:
		return &c.stats, ErrQueryTooDeepLiteral
	case c.stats.LiteralNodes > maxLiteralNodes:
		return &c.stats, ErrQueryTooManyLiteralNodes
	case c.stats.TypeDepth > maxTypeNesting:
		return &c.stats, ErrQueryTooDeepType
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
			// 实参值与指令里的值节点是「值」，不走选择集的深度统计，
			// 单独按 maxLiteralDepth / maxLiteralNodes 记账。
			c.countArguments(s.Arguments)
			c.countDirectives(s.Directives)
			c.walk(s.SelectionSet)
		case *ast.InlineFragment:
			c.countDirectives(s.Directives)
			c.walk(s.SelectionSet)
		case *ast.FragmentSpread:
			c.countDirectives(s.Directives)
			// 片段定义的 selection set 由 walk 在片段定义处处理
		}
	}
}

// countArguments 统计一组实参里的值节点。
func (c *queryCounter) countArguments(args []*ast.Argument) {
	for _, arg := range args {
		if arg == nil {
			continue
		}
		c.countValue(arg.Value, 0)
	}
}

// countDirectives 统计一组指令里的实参值节点。
func (c *queryCounter) countDirectives(directives []*ast.Directive) {
	for _, directive := range directives {
		if directive == nil {
			continue
		}
		c.countArguments(directive.Arguments)
	}
}

// countValue 统计一个值节点带来的嵌套深度与节点数。
//
// depth 是该值节点所处的「容器层数」（顶层为 0）：对象 / 列表本身算一层，
// 标量（Int / String / Boolean / Float / Enum / Null / Variable）不构成嵌套。
//
// 深度与节点数要分开记：深度决定 graphql-go 那条 O(D²) 路径会不会被踩到，
// 节点数挡住「又宽又浅」的形状（深度没超，但节点极多）。
func (c *queryCounter) countValue(value ast.Value, depth int) {
	if value == nil {
		return
	}
	c.stats.LiteralNodes++
	switch v := value.(type) {
	case *ast.ObjectValue:
		c.countContainer(depth + 1)
		for _, field := range v.Fields {
			if field == nil {
				continue
			}
			c.countValue(field.Value, depth+1)
		}
	case *ast.ListValue:
		c.countContainer(depth + 1)
		for _, item := range v.Values {
			c.countValue(item, depth+1)
		}
	}
}

// typeNestingDepth 计算变量类型里 List / NonNull 的包装层数。
//
// 迭代实现，避免对恶意构造的深类型产生递归栈帧。
func typeNestingDepth(t ast.Type) int {
	depth := 0
	for t != nil {
		switch v := t.(type) {
		case *ast.List:
			depth++
			t = v.Type
		case *ast.NonNull:
			depth++
			t = v.Type
		default:
			return depth
		}
	}
	return depth
}

// countContainer 记录一层容器的嵌套深度。
func (c *queryCounter) countContainer(depth int) {
	if depth > c.stats.LiteralDepth {
		c.stats.LiteralDepth = depth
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
	case errors.Is(err, ErrQueryTooDeepLiteral):
		// 提示里不回显用户输入的值：旧漏洞正是把整棵子树塞进错误消息，
		// 既烧 CPU 又放大响应。
		return ErrQueryTooDeepLiteral.Error()
	case errors.Is(err, ErrQueryTooManyLiteralNodes):
		return ErrQueryTooManyLiteralNodes.Error()
	case errors.Is(err, ErrQueryUnsupportedDefinition):
		return ErrQueryUnsupportedDefinition.Error()
	case errors.Is(err, ErrQueryTooDeepType):
		return ErrQueryTooDeepType.Error()
	case errors.Is(err, ErrFragmentCycle):
		return ErrFragmentCycle.Error()
	default:
		return ErrInvalidQuery.Error()
	}
}
