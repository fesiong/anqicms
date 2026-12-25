package library

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

type mergeTestItem struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// mergeTestConfig 模拟设置类配置结构体：含常规字段、`-` 字段、无 tag 字段。
type mergeTestConfig struct {
	SiteName string          `json:"site_name"`
	Count    int             `json:"count"`
	Enabled  bool            `json:"enabled"`
	Items    []mergeTestItem `json:"items"`
	Hidden   string          `json:"-"`
	NoTag    string
}

func mustRaw(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("payload 解析失败: %v", err)
	}
	return m
}

// 部分更新：只传 site_name，其余字段保持基底值不被清空。
func TestMergeJSONPayloadPartialUpdate(t *testing.T) {
	dst := mergeTestConfig{
		SiteName: "旧名称",
		Count:    5,
		Enabled:  true,
		Items:    []mergeTestItem{{Name: "a"}},
		Hidden:   "keep",
		NoTag:    "keep",
	}
	err := MergeJSONPayload(mustRaw(t, `{"site_name":"新名称"}`), &dst)
	if err != nil {
		t.Fatalf("MergeJSONPayload: %v", err)
	}
	if dst.SiteName != "新名称" {
		t.Errorf("site_name 应被更新，得到 %q", dst.SiteName)
	}
	if dst.Count != 5 || !dst.Enabled {
		t.Errorf("未传字段应保持原值，得到 count=%d enabled=%v", dst.Count, dst.Enabled)
	}
	if len(dst.Items) != 1 || dst.Items[0].Name != "a" {
		t.Errorf("未传的 items 应保持原值，得到 %+v", dst.Items)
	}
	if dst.Hidden != "keep" || dst.NoTag != "keep" {
		t.Errorf("`-` 与无 tag 字段不应被更新，得到 hidden=%q noTag=%q", dst.Hidden, dst.NoTag)
	}
}

// 显式清空：传空字符串 / 0 必须生效，这是「主动清空」与「未传」的关键区别。
func TestMergeJSONPayloadExplicitClear(t *testing.T) {
	dst := mergeTestConfig{
		SiteName: "旧名称",
		Count:    5,
		Enabled:  true,
		Items:    []mergeTestItem{{Name: "a"}},
	}
	err := MergeJSONPayload(mustRaw(t, `{"site_name":"","count":0,"enabled":false,"items":[]}`), &dst)
	if err != nil {
		t.Fatalf("MergeJSONPayload: %v", err)
	}
	if dst.SiteName != "" || dst.Count != 0 || dst.Enabled || len(dst.Items) != 0 {
		t.Errorf("显式传入的空值应覆盖原值，得到 %+v", dst)
	}
}

// 未知字段应被忽略而不是报错（向前兼容）。
func TestMergeJSONPayloadIgnoresUnknownFields(t *testing.T) {
	dst := mergeTestConfig{SiteName: "旧名称"}
	err := MergeJSONPayload(mustRaw(t, `{"site_name":"新名称","ghost":123}`), &dst)
	if err != nil {
		t.Fatalf("未知字段不应报错: %v", err)
	}
	if dst.SiteName != "新名称" {
		t.Errorf("site_name 应被更新，得到 %q", dst.SiteName)
	}
}

// 类型不匹配必须报错，不能静默吞掉。
func TestMergeJSONPayloadTypeMismatch(t *testing.T) {
	dst := mergeTestConfig{Count: 1}
	err := MergeJSONPayload(mustRaw(t, `{"count":"abc"}`), &dst)
	if err == nil {
		t.Fatal("类型不匹配应返回错误")
	}
	if dst.Count != 1 {
		t.Errorf("出错时字段应保持原值，得到 %d", dst.Count)
	}
}

// dst 必须是结构体指针。
func TestMergeJSONPayloadRejectsNonStruct(t *testing.T) {
	var m map[string]string
	if err := MergeJSONPayload(mustRaw(t, `{"a":"b"}`), &m); err == nil {
		t.Fatal("非结构体指针应返回错误")
	}
}

// MergeTestCredentials 模拟「配置里嵌入一份凭据」的结构，
// 对应真实场景 config.PluginHtmlCache 内嵌 config.PluginStorageConfig。
type MergeTestCredentials struct {
	AccessKeyId string `json:"access_key_id"`
	SecretKey   string `json:"secret_key"`
	Bucket      string `json:"bucket"`
	Timeout     int    `json:"timeout"`
}

type MergeTestEmbeddedConfig struct {
	Open      bool `json:"open"`
	Threshold int  `json:"threshold"`
	MergeTestCredentials
}

// MergeTestOuterWins 外层与嵌入层声明了同名 json 字段，用于验证浅层优先。
type MergeTestOuterWins struct {
	MergeTestCredentials
	Bucket string `json:"bucket"`
}

// MergeTestTaggedEmbedded 嵌入结构体带 json tag 时是「整体具名字段」，不参与提升。
type MergeTestTaggedEmbedded struct {
	Name                 string `json:"name"`
	MergeTestCredentials `json:"creds"`
}

// mergeTopLevelOnly 复刻修复前的实现：只合并顶层字段，不展开匿名嵌入结构体。
// 仅用于反向对照，证明新测试确实能区分「展开」与「不展开」两种行为。
func mergeTopLevelOnly(payload map[string]json.RawMessage, dst any) error {
	rv := reflect.ValueOf(dst)
	elem := rv.Elem()
	t := elem.Type()
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if !field.IsExported() {
			continue
		}
		name := strings.Split(field.Tag.Get("json"), ",")[0]
		if name == "" || name == "-" {
			continue
		}
		raw, ok := payload[name]
		if !ok {
			continue
		}
		if err := json.Unmarshal(raw, elem.Field(i).Addr().Interface()); err != nil {
			return err
		}
	}
	return nil
}

// 匿名嵌入结构体的字段必须参与合并。
//
// 实测踩过：config.PluginHtmlCache 内嵌 config.PluginStorageConfig，
// 修复前 MergeJSONPayload 只遍历顶层字段，嵌入字段的 json tag 取到空串被直接跳过，
// 于是「静态缓存页保存阿里云凭据」返回成功但值没进去——静默失效，err 为 nil。
func TestMergeJSONPayloadEmbeddedFields(t *testing.T) {
	dst := MergeTestEmbeddedConfig{
		Open:      true,
		Threshold: 5,
		MergeTestCredentials: MergeTestCredentials{
			AccessKeyId: "old-id",
			SecretKey:   "old-secret",
			Bucket:      "old-bucket",
		},
	}
	err := MergeJSONPayload(mustRaw(t, `{"threshold":9,"access_key_id":"new-id","secret_key":"new-secret","bucket":"new-bucket"}`), &dst)
	if err != nil {
		t.Fatalf("MergeJSONPayload: %v", err)
	}
	if dst.Threshold != 9 || !dst.Open {
		t.Errorf("外层字段应被更新，得到 threshold=%d open=%v", dst.Threshold, dst.Open)
	}
	if dst.AccessKeyId != "new-id" || dst.SecretKey != "new-secret" || dst.Bucket != "new-bucket" {
		t.Errorf("嵌入字段应被更新，得到 %+v", dst.MergeTestCredentials)
	}

	// 反向对照：修复前的实现（只合并顶层）不会更新嵌入字段。
	// 若两者结果相同，说明本测试抓不到真正的修复点。
	legacy := MergeTestEmbeddedConfig{
		MergeTestCredentials: MergeTestCredentials{AccessKeyId: "old-id"},
	}
	if err := mergeTopLevelOnly(mustRaw(t, `{"access_key_id":"new-id"}`), &legacy); err != nil {
		t.Fatalf("mergeTopLevelOnly: %v", err)
	}
	if legacy.AccessKeyId == dst.AccessKeyId {
		t.Fatal("反向对照失效：旧实现与新实现结果相同，无法区分嵌入字段是否被合并")
	}
	if legacy.AccessKeyId != "old-id" {
		t.Fatalf("反向对照前提不成立：旧实现本不该更新嵌入字段，却得到 %q", legacy.AccessKeyId)
	}
}

// 嵌入层未传的字段保持原值（部分更新语义不能因为嵌入而被打破）。
func TestMergeJSONPayloadEmbeddedKeepsUntouched(t *testing.T) {
	dst := MergeTestEmbeddedConfig{
		MergeTestCredentials: MergeTestCredentials{
			AccessKeyId: "old-id",
			SecretKey:   "old-secret",
			Bucket:      "old-bucket",
		},
	}
	if err := MergeJSONPayload(mustRaw(t, `{"access_key_id":"new-id"}`), &dst); err != nil {
		t.Fatalf("MergeJSONPayload: %v", err)
	}
	if dst.AccessKeyId != "new-id" {
		t.Errorf("传入的嵌入字段应被更新，得到 %q", dst.AccessKeyId)
	}
	if dst.SecretKey != "old-secret" || dst.Bucket != "old-bucket" {
		t.Errorf("未传的嵌入字段应保持原值，得到 %+v", dst.MergeTestCredentials)
	}
}

// 外层与嵌入层同名时外层优先（encoding/json 浅层优先规则）。
func TestMergeJSONPayloadOuterFieldWinsOverEmbedded(t *testing.T) {
	dst := MergeTestOuterWins{
		MergeTestCredentials: MergeTestCredentials{Bucket: "embedded-bucket"},
		Bucket:               "outer-bucket",
	}
	if err := MergeJSONPayload(mustRaw(t, `{"bucket":"payload-bucket"}`), &dst); err != nil {
		t.Fatalf("MergeJSONPayload: %v", err)
	}
	if dst.Bucket != "payload-bucket" {
		t.Errorf("外层同名字段应优先，得到 %q", dst.Bucket)
	}
	if dst.MergeTestCredentials.Bucket != "embedded-bucket" {
		t.Errorf("嵌入层同名字段不应被外层覆盖，得到 %q", dst.MergeTestCredentials.Bucket)
	}
}

// 嵌入结构体带 json tag 时按整体具名字段处理，不做字段提升。
func TestMergeJSONPayloadTaggedEmbeddedIsWholeObject(t *testing.T) {
	dst := MergeTestTaggedEmbedded{
		MergeTestCredentials: MergeTestCredentials{SecretKey: "old-secret"},
	}
	if err := MergeJSONPayload(mustRaw(t, `{"creds":{"secret_key":"new-secret"}}`), &dst); err != nil {
		t.Fatalf("MergeJSONPayload: %v", err)
	}
	if dst.SecretKey != "new-secret" {
		t.Errorf("带 tag 的嵌入结构体应按整体更新，得到 %q", dst.SecretKey)
	}

	other := MergeTestTaggedEmbedded{
		MergeTestCredentials: MergeTestCredentials{SecretKey: "old-secret"},
	}
	if err := MergeJSONPayload(mustRaw(t, `{"secret_key":"new-secret"}`), &other); err != nil {
		t.Fatalf("MergeJSONPayload: %v", err)
	}
	if other.SecretKey != "old-secret" {
		t.Errorf("带 tag 的嵌入结构体不应被提升字段污染，得到 %q", other.SecretKey)
	}
}

// 嵌入层的类型不匹配必须报错，不能静默吞掉。
func TestMergeJSONPayloadEmbeddedTypeMismatch(t *testing.T) {
	dst := MergeTestEmbeddedConfig{
		MergeTestCredentials: MergeTestCredentials{Timeout: 7},
	}
	err := MergeJSONPayload(mustRaw(t, `{"timeout":"abc"}`), &dst)
	if err == nil {
		t.Fatal("嵌入层字段类型不匹配应返回错误")
	}
	if dst.Timeout != 7 {
		t.Errorf("出错时嵌入字段应保持原值，得到 %d", dst.Timeout)
	}
}
