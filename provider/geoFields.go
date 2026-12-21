package provider

import (
	"fmt"
	"strings"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// GEO 内置字段目录。
//
// 识别按「角色 + 类型」幂等匹配，不按字段名硬匹配（规格 5.1）：
//   - points：核心要点，texts，模板用 schemaRole="points" 过滤；
//   - faq：常见问题，texts，条目 key=问题、value=答案 → FAQPage；
//   - howto_steps：目录结构上预留，本期默认不启用。
type geoFieldRole struct {
	Role        string // schema_role 规范值
	DisplayName string // 后台显示名
	FieldName   string // 规范字段名
	Fallback    string // 规范名被占用时的备选名
	Type        string // 期望字段类型
	Enabled     bool   // 本期是否默认启用
}

var geoFieldRoles = []geoFieldRole{
	{Role: config.SchemaRolePoints, DisplayName: "核心要点", FieldName: "points", Fallback: "geo_points", Type: config.CustomFieldTypeTexts, Enabled: true},
	{Role: config.SchemaRoleFaq, DisplayName: "常见问题", FieldName: "faq", Fallback: "geo_faqs", Type: config.CustomFieldTypeTexts, Enabled: true},
	{Role: config.SchemaRoleHowToSteps, DisplayName: "操作步骤", FieldName: "howto_steps", Fallback: "geo_howto_steps", Type: config.CustomFieldTypeTimeline, Enabled: false},
}

// defaultGeoFieldRoles 是显式补齐入口未指定角色时的默认集合。
var defaultGeoFieldRoles = []string{config.SchemaRolePoints, config.SchemaRoleFaq}

// EnsureGeoFieldsResult 按模型返回字段补齐结果。
//
// 切片初始化为非 nil 空切片：JSON 里输出 [] 而不是 null，前端遍历不崩。
type EnsureGeoFieldsResult struct {
	ModuleID  uint     `json:"module_id"`
	TableName string   `json:"table_name"`
	Added     []string `json:"added"`
	Skipped   []string `json:"skipped"`
	Conflicts []string `json:"conflicts"`
}

func geoFieldRoleDef(role string) (*geoFieldRole, error) {
	role = strings.ToLower(strings.TrimSpace(role))
	for i := range geoFieldRoles {
		if geoFieldRoles[i].Role == role {
			return &geoFieldRoles[i], nil
		}
	}
	return nil, fmt.Errorf("未知的 GEO 字段角色: %q", role)
}

// mergeGeoFields 按角色把内置字段追加到现有字段列表（纯函数，不改入参）。
//
// 处理顺序（规格 5.1）：
//  1. 已有同角色且类型匹配的字段 → skipped，不重复新增、不改定义；
//  2. 同角色但类型错误 → conflicts，不自动转换、不删除、不追加第二个同角色字段；
//  3. 规范名未占用 → 用规范名；被占用 → 备选名 geo_points / geo_faqs，继续做同模块字段名唯一校验；
//  4. 只有本次由系统新增的字段标 IsSystem=true；已存在的用户自建字段保持原状。
func mergeGeoFields(fields []config.CustomField, roles []string) (merged []config.CustomField, result EnsureGeoFieldsResult) {
	result.Added = []string{}
	result.Skipped = []string{}
	result.Conflicts = []string{}
	merged = make([]config.CustomField, len(fields))
	copy(merged, fields)

	usedNames := make(map[string]struct{}, len(merged))
	for _, f := range merged {
		usedNames[f.FieldName] = struct{}{}
	}

	for _, role := range roles {
		def, err := geoFieldRoleDef(role)
		if err != nil {
			result.Conflicts = append(result.Conflicts, err.Error())
			continue
		}

		var matched *config.CustomField
		for i := range merged {
			f := &merged[i]
			if jsonLdNormalizeSchemaRole(f) == def.Role {
				matched = f
				break
			}
		}
		if matched != nil {
			result.Skipped = append(result.Skipped, matched.FieldName)
			continue
		}

		// 同角色但类型错误：记冲突，不动原字段。
		mismatch := false
		for i := range merged {
			f := &merged[i]
			if strings.EqualFold(strings.TrimSpace(f.SchemaRole), def.Role) && f.Type != def.Type {
				result.Conflicts = append(result.Conflicts,
					fmt.Sprintf("字段「%s」类型为 %q，期望 %q（角色 %s），未自动修改", f.FieldName, f.Type, def.Type, def.Role))
				mismatch = true
				break
			}
		}
		if mismatch {
			continue
		}

		fieldName := def.FieldName
		if _, ok := usedNames[fieldName]; ok {
			fieldName = def.Fallback
			if _, ok := usedNames[fieldName]; ok {
				for n := 2; ; n++ {
					candidate := fmt.Sprintf("%s%d", def.Fallback, n)
					if _, ok := usedNames[candidate]; !ok {
						fieldName = candidate
						break
					}
				}
			}
		}
		usedNames[fieldName] = struct{}{}
		merged = append(merged, config.CustomField{
			Name:       def.DisplayName,
			FieldName:  fieldName,
			Type:       def.Type,
			IsSystem:   true,
			SchemaRole: def.Role,
		})
		result.Added = append(result.Added, fieldName)
	}
	return merged, result
}

// EnsureModuleGeoFields 为指定内容模型补齐 GEO 内置字段（幂等）。
//
// 链路：读取完整模型 → 纯函数合并 → SaveModule 字段名校验与 module.Migrate 物理列迁移 → 清缓存。
// 没有新增字段时不写库，也不触发 DDL。
func (w *Website) EnsureModuleGeoFields(moduleID uint, roles []string) (*EnsureGeoFieldsResult, error) {
	if len(roles) == 0 {
		roles = defaultGeoFieldRoles
	}
	for _, r := range roles {
		if _, err := geoFieldRoleDef(r); err != nil {
			return nil, err
		}
	}

	module, err := w.GetModuleById(moduleID)
	if err != nil {
		return nil, err
	}
	merged, result := mergeGeoFields(module.Fields, roles)
	result.ModuleID = module.Id
	result.TableName = module.TableName

	if len(result.Added) == 0 {
		return &result, nil
	}

	status := module.Status
	kind := module.Kind
	req := &request.ModuleRequest{
		Id:             module.Id,
		UpdateAll:      true,
		TableName:      module.TableName,
		UrlToken:       module.UrlToken,
		Title:          module.Title,
		Name:           module.Name,
		Keywords:       &module.Keywords,
		Description:    &module.Description,
		Fields:         merged,
		CategoryFields: module.CategoryFields,
		Status:         &status,
		Kind:           &kind,
	}
	if _, err := w.SaveModule(req); err != nil {
		return nil, err
	}
	w.DeleteCacheModules()
	return &result, nil
}

// EnsureGeoFieldsForModules 批量补齐入口。
//
// all=true 遍历当前站点全部内容模型；否则只处理 moduleIDs 中的模型。
// roles 为空用默认 points/faq；未知角色直接返回错误，不静默跳过。
func (w *Website) EnsureGeoFieldsForModules(all bool, moduleIDs []uint, roles []string) ([]*EnsureGeoFieldsResult, error) {
	if len(roles) == 0 {
		roles = defaultGeoFieldRoles
	}
	for _, r := range roles {
		if _, err := geoFieldRoleDef(r); err != nil {
			return nil, err
		}
	}

	var modules []model.Module
	if all {
		ms, err := w.GetModules()
		if err != nil {
			return nil, err
		}
		modules = ms
	} else {
		for _, id := range moduleIDs {
			m, err := w.GetModuleById(id)
			if err != nil {
				return nil, err
			}
			modules = append(modules, *m)
		}
	}

	results := make([]*EnsureGeoFieldsResult, 0, len(modules))
	for i := range modules {
		res, err := w.EnsureModuleGeoFields(modules[i].Id, roles)
		if err != nil {
			return results, err
		}
		results = append(results, res)
	}
	return results, nil
}

// defaultGeoSystemFields 返回新站默认文章/产品模型内置的 GEO 字段定义。
//
// 只在 InitModelData 创建默认模型时使用；已运行站点的存量模型不走这里自动加字段。
func defaultGeoSystemFields() []config.CustomField {
	fields := make([]config.CustomField, 0, len(geoFieldRoles))
	for _, def := range geoFieldRoles {
		if !def.Enabled {
			continue
		}
		fields = append(fields, config.CustomField{
			Name:       def.DisplayName,
			FieldName:  def.FieldName,
			Type:       def.Type,
			IsSystem:   true,
			SchemaRole: def.Role,
		})
	}
	return fields
}
