# GEO AI 片段落库与内置字段补齐规格

日期：2026-12-21
状态：待评审
范围：后台文章编辑页 GEO AI 生成、内容模型自定义字段、已运行站点的字段补齐。

## 1. 已确认决策

1. `key_points` 接入现有 `schema_role=points` 的 `texts` 自定义字段；模型没有该字段时降级插入正文。
2. `answer_block` 复用文章核心字段 `description`，同时把答案块插入正文开头；不得静默覆盖已有摘要。
3. `sources` 不新增自定义字段，确认后追加到正文末尾。
4. 内置字段按“角色 + 类型”幂等识别，不按字段名硬匹配；已运行站点通过显式补齐入口补字段，不在启动时强制给所有模型加列。
5. 被标记为系统内置的字段必须有后端保护，不能只依赖前端隐藏按钮。

## 2. 当前代码基线

- GEO AI 类型定义在 `provider/geoAi.go:17-23`，Prompt 分别生成答案块、要点、FAQ 和来源占位。
- FAQ 已支持写入 `schema_role=faq` 字段：`anqicms-admin/src/pages/content/archive/detail.tsx:1478-1489`、`1560-1589`。
- 非 FAQ 结果当前统一按正文块处理；`answer_block` 插到正文开头，其余类型追加到正文末尾：`detail.tsx:1592-1627`。
- `points` 角色已存在，模板可通过 `schemaRole="points"` 过滤字段：`config/constant.go:50-53`、`tags/archiveDetail.go`、`template/fenzhan/article/detail.html:37-46`。
- 文章摘要对应 `model.Archive.Description`：`model/archive.go:24`。
- 默认文章、产品模型在 `provider/dao.go:529-574` 创建或迁移，但默认 `Fields` 为空；模型 JSON 字段保存在 `model/module.go:30-43`。
- 模型保存是整组字段覆盖语义：`provider/module.go:182-220`、`257-269`；删除字段接口未检查 `IsSystem`：`provider/module.go:276-298`。
- 前端 texts 提交序列化器把 text 视为多值类型，并以 `values` 为主要真相：`anqicms-admin/src/components/customFieldTexts/types.ts:194-226`。

## 3. 本期交互与数据写入契约

### 3.1 key_points 写入 points 字段

当用户在文章编辑页生成要点并确认插入时：

1. 从当前模型 `module.fields` 中查找：
   - `type === "texts"`；
   - `schema_role === "points"`。
2. 找到字段时，把生成的每条要点追加到该字段已有条目之后，不覆盖人工内容。
3. 写入条目必须同时填充 `value` 与 `values`，并使用空 `type` 表示历史纯文本：

   ```ts
   { key: "", value: point, values: [point], type: "" }
   ```

   不能只填 `value`。当前 `serializeTextsItems` 对 text 多值条目会从 `values` 计算提交值；仅填 `value`、`values=[]` 时，序列化结果可能为空。FAQ 现有 AI 写入也应按同一构造方式修正答案值。
4. 字段不存在时，保持当前降级路径：把 Markdown/HTML 要点列表追加到正文，并在 GEO AI 弹窗显示“当前模型未配置要点字段”的提示和跳转模型设置入口。
5. 本期不做历史正文要点提取，也不自动把正文中的列表迁移到字段。

后端为了让前端使用结构化条目，在 `GenerateGeoStructure` 中为 `key_points` 增加 `Items`：

- 新增 `parseKeyPointItems(text string) []GeoAiItem`；
- 去掉每行开头的 `-`、`*` 和空白；
- 空行忽略；
- `GeoAiItem.Text` 保存单条要点；
- `Text`、`HTML` 保持不变，兼容现有正文降级路径。

### 3.2 answer_block 同时写 description 和正文开头

用户确认插入答案块时，一次操作完成两件事：

1. 按当前编辑器类型，把答案块 Markdown 或 HTML 插入正文开头，沿用现有 `answer_block` 前插逻辑。
2. 把同一段纯文本写入表单的 `description` 字段，使文章保存时落入 `archives.description`。

写入 `description` 前必须：

- 去除 Markdown 标记和多余空白；
- 按 rune 截断到 1000 字，与数据库 `varchar(1000)` 对齐；
- 通过 `formRef.current?.setFieldsValue({ description })` 更新表单。

已有摘要时不能静默覆盖。GEO AI 弹窗在 `answer_block` 场景显示冲突选择：

- 现有 `description` 为空：默认写入，并提示“将同时更新摘要字段”。
- 现有 `description` 非空：默认“保留现有摘要，仅插入正文”；用户显式选择“替换为本次答案”后才覆盖。
- 不自动拼接新旧摘要，避免超过长度和产生重复 SEO 文案。

答案块不新增 `schema_role=answer_block`，也不新增 JSON-LD 映射；它首先是可见正文和摘要数据。

### 3.3 sources 追加正文末尾

`sources` 不写入自定义字段，不新增来源表。

- 保留后端现有“待核验”标记、URL 移除和占位解析逻辑：`provider/geoAi.go:251-290`。
- 前端确认后显式走“正文末尾追加”分支，避免后续调整 `answer_block` 时被默认分支误伤。
- 来源占位仍是正文内容，文章保存后随正文落库。

## 4. 内置字段目录

本期只做文档模型 `modules.fields`，不做 `category_fields`。分类页和单页字段链路存在 `module_id=0` 等独立问题，不在本期混入。

| 角色 | 显示名 | 规范字段名 | 类型 | 是否系统字段 | 用途 |
|---|---|---|---|---|---|
| `points` | 核心要点 | `points` | `texts` | 是 | 要点列表与模板渲染 |
| `faq` | 常见问题 | `faq` | `texts` | 是 | FAQ 可见列表与 `FAQPage` |

`howto_steps` 的运行时角色已经存在，但本期没有对应的 AI 写入交互，字段补齐器可在代码结构上预留角色目录，不默认给所有模型启用。

`property` 是多个行业标量字段的共同角色，不适合作为单个通用字段自动添加；继续使用行业预设包或手工配置。

## 5. 幂等字段补齐服务

新增 `provider/geoFields.go`，提供纯字段合并函数和站点服务方法。

### 5.1 识别与冲突规则

对每个目标角色按以下顺序处理：

1. **合法字段已存在**：字段类型与角色匹配，且 `jsonLdNormalizeSchemaRole` 能识别。跳过，不重复添加，不强制修改字段名、显示名、必填状态或 `is_system`。
2. **同角色存在但类型错误**：记为冲突，不自动转换类型、不删除原字段、不再追加第二个同角色字段。返回模块、字段名、期望类型和实际类型。
3. **规范字段名未被占用且无同角色字段**：使用 `points` 或 `faq`。
4. **字段名被其他字段占用**：使用稳定备选名 `geo_points`、`geo_faqs`，并继续做同模块字段名唯一校验。
5. **字段已存在但是用户自建**：补齐器只把它识别为“已配置”，不自动把它改成 `is_system=true`，避免突然锁定用户字段。只有本次由系统模板新增的字段标记 `IsSystem=true`。

返回结构按模块列出：

```go
type EnsureGeoFieldsResult struct {
    ModuleID    uint     `json:"module_id"`
    TableName   string   `json:"table_name"`
    Added       []string `json:"added"`
    Skipped     []string `json:"skipped"`
    Conflicts   []string `json:"conflicts"`
}
```

### 5.2 持久化与 DDL

站点服务方法建议签名：

```go
func (w *Website) EnsureModuleGeoFields(moduleID uint, roles []string) (*EnsureGeoFieldsResult, error)
```

批量入口遍历当前站点的内容模型，但必须显式传入 `all=true` 或指定模型 ID，不能在普通页面查询时隐式执行。

持久化复用现有模型保存和迁移链路：

1. 读取完整模型；
2. 纯函数追加字段；
3. 走 `SaveModule` 的字段名校验、字段处理和 `module.Migrate` 物理列迁移；
4. 清除模块缓存。

`points`、`faq` 都是 `texts`，对应模块数据表新增列；大表 DDL 仍受 MySQL 版本和表数据量影响，因此批量操作前需要前端确认影响模型数量。

### 5.3 新站默认值与老站入口

- 新安装：在 `InitModelData` 创建默认文章、产品模型时加入 `points`、`faq` 系统字段，并由现有模型迁移逻辑补列。
- 已运行站点：不在 `InitModelData` 启动流程中自动批量加字段，避免多站点并发 DDL 和非预期列。提供显式入口：
  - 后端：`POST /system/api/module/geo-fields/ensure`；
  - 请求：`{ "id": 1, "all": false, "roles": ["points", "faq"] }`；
  - 前端：模型列表页提供“补齐 GEO 字段”操作，展示新增、跳过和冲突结果。
- 多站点运维批量 CLI 列为后续项；若实现，应复用同一 service，并支持 `--site`、`--dry-run`、并发限制和逐站日志，不能另写一套字段合并逻辑。

新增路由后必须执行：

```bash
go run ./cmd/apicatalog
```

## 6. 系统字段后端保护

修改 `provider/module.go`：

1. `SaveModule` 先读取库中旧模型，建立 `IsSystem=true` 字段集合。
2. 当请求提交了完整字段列表时：
   - 请求中遗漏的系统字段由服务端保留，不能因旧前端或 API 调用未携带而被删除；
   - 请求中出现同名字段但修改了 `FieldName`、`Type`、`SchemaRole` 的，返回明确参数错误；
   - 系统字段的显示名、备注等非结构性属性是否允许修改，本期与前端保持一致：前端继续隐藏编辑入口，后端按不可变定义保护。
3. `DeleteModuleField` 在删除前检查目标字段 `IsSystem`，为真时返回错误。
4. 非系统字段即使设置了 `schema_role`，也不纳入本期硬删除保护，避免改变现有用户字段的可编辑性。

## 7. 前端实施切片

主要文件：`anqicms-admin/src/pages/content/archive/detail.tsx`。

1. 新增 `geoAiPointsField()`，与 `geoAiFaqField()` 同构。
2. `insertGeoAi` 调整为：
   - `faq`：保留专用字段写入，修正 texts 条目值结构；
   - `key_points`：优先写 `points` 字段，无字段时追加正文；
   - `answer_block`：前插正文，并按摘要冲突策略更新 `description`；
   - `sources`：显式追加正文末尾。
3. GEO AI 弹窗：
   - `key_points` 无字段时显示配置提示；
   - `answer_block` 有旧摘要时显示保留/替换选择；
   - 成功提示区分“已写入字段”和“已插入正文”。
4. 模型列表页增加补齐按钮和结果提示；补充 `zh-CN`、`en-US` 文案，繁体语言可按现有 key 回落或同步补齐。
5. 前端全量 `tsc` 在本仓可能被 SIGTERM；按项目约定使用 esbuild 对改动文件做语法校验，不把存量类型错误算作本次回归。

## 8. 测试与验收

### 8.1 后端单元测试

新增或扩展测试，至少证明以下错误机制会变红：

1. `parseKeyPointItems` 能去除列表符号、忽略空行。
2. 字段补齐：
   - 无角色字段时新增；
   - 已有任意字段名的合法 `points/faq` 时不重复新增；
   - 同角色类型错误时返回冲突且不修改；
   - 规范字段名被占用时使用备选名；
   - 连续执行两次结果一致。
3. 系统字段保护：
   - `SaveModule` 的字段列表遗漏系统字段时仍保留；
   - 修改系统字段类型或角色时失败；
   - `DeleteModuleField` 不能删除系统字段。
4. FAQ/points 写入条目经 `serializeTextsItems` 等价的后端 `SyncValues` 后仍能得到答案文本，防止只写 `value` 被多值序列化清空。

按项目约定分批运行：

```bash
go test ./provider -run 'GeoAi|GeoField|Module|SchemaRole|Faq|Points' -count=1
go test ./tags -run 'SchemaRole|ArchiveDetailExtra' -count=1
go build ./...
go vet ./...
go run ./cmd/apicatalog -check
```

### 8.2 人工验收

1. 新文章生成要点并确认，要点进入 points 字段；保存后重新打开仍存在，前台模板要点区块渲染。
2. 无 points 字段的模型生成要点时，内容追加到正文，且出现配置提示。
3. 空摘要文章生成答案块后，正文开头和 description 同时更新。
4. 已有摘要时默认不覆盖；显式替换后才更新 description。
5. sources 始终追加正文末尾，URL 仍按现有规则移除或提示。
6. 对同一模型重复执行 GEO 字段补齐，不产生重复列或重复字段。
7. 系统字段在 API 层不能被删除或改类型；普通自定义字段行为不变。

## 9. 明确不做

- 不把 `answer_block`、`sources` 做成 JSON-LD 角色字段。
- 不自动抽取历史 FAQ、要点或来源。
- 不在启动时跨所有站点强制 DDL。
- 不在本期处理分类页、单页的 `category_fields` 链路。
- 不删除已存在的物理列；回滚代码后新增字段和列保留，避免破坏性数据回滚。
