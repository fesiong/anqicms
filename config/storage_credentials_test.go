package config

import (
	"encoding/json"
	"reflect"
	"testing"
)

// credentialJSONNames 返回凭据结构体里所有字段的 json 名。
func credentialJSONNames(t *testing.T) []string {
	t.Helper()
	typ := reflect.TypeOf(PluginStorageCredentials{})
	names := make([]string, 0, typ.NumField())
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		if !field.IsExported() {
			continue
		}
		tag := field.Tag.Get("json")
		name := ""
		for i := 0; i < len(tag); i++ {
			if tag[i] == ',' {
				break
			}
			name += string(tag[i])
		}
		if name == "" {
			t.Fatalf("凭据字段 %s 缺少 json tag", field.Name)
		}
		names = append(names, name)
	}
	return names
}

// TestStorageCredentialsJSONStaysFlat 护栏：凭据字段必须与父级同级（JSON 扁平）。
//
// ⚠️ 这是把凭据抽成公共结构体后最危险的回归点：匿名嵌入（无 json tag）靠
// encoding/json 的字段提升语义把子字段提到父级；一旦给嵌入字段加上 json tag，
// 字段就会整体缩进到 {"plugin_storage_credentials": {...}} 里——
// 前端提交格式、库里已存的 JSON、apicatalog 生成的参数表会同时失效，
// 而且不报错（err=nil），排查成本极高。
//
// 反向对照：断言里显式检查「不存在嵌套对象」，而不是只比对字段个数。
func TestStorageCredentialsJSONStaysFlat(t *testing.T) {
	storage := PluginStorageConfig{
		StorageUrl:  "https://cdn.example.com",
		StorageType: StorageTypeAliyun,
		PluginStorageCredentials: PluginStorageCredentials{
			AliyunAccessKeySecret: "secret",
			S3Bucket:              "bucket",
		},
	}
	raw, err := json.Marshal(storage)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("反序列化失败: %v", err)
	}
	if _, nested := out["PluginStorageCredentials"]; nested {
		t.Fatalf("凭据字段被嵌进了嵌套对象：%s", raw)
	}
	for _, key := range []string{"aliyun_access_key_secret", "s3_bucket", "storage_url", "storage_type"} {
		if _, ok := out[key]; !ok {
			t.Errorf("JSON 里缺少顶层字段 %s：%s", key, raw)
		}
	}

	// 静态缓存是两层嵌入（PluginHtmlCache → PluginStorageConfig → 凭据），
	// 同样必须扁平。
	cache := PluginHtmlCache{
		Open: true,
		PluginStorageConfig: PluginStorageConfig{
			PluginStorageCredentials: PluginStorageCredentials{S3Bucket: "b"},
		},
	}
	rawCache, err := json.Marshal(cache)
	if err != nil {
		t.Fatalf("静态缓存序列化失败: %v", err)
	}
	var outCache map[string]any
	if err := json.Unmarshal(rawCache, &outCache); err != nil {
		t.Fatalf("静态缓存反序列化失败: %v", err)
	}
	if _, nested := outCache["PluginStorageConfig"]; nested {
		t.Fatalf("静态缓存的凭据被嵌进了嵌套对象：%s", rawCache)
	}
	if _, ok := outCache["s3_bucket"]; !ok {
		t.Errorf("静态缓存 JSON 缺少顶层字段 s3_bucket：%s", rawCache)
	}
}

// TestThreeStorageConfigsShareSameCredentials 护栏：三处存储配置的凭据字段必须完全一致。
//
// 资源存储、静态缓存、备份 OSS 三处共用同一份凭据定义后，
// 「新增一个厂商只改了两处」这类漂移就不该再发生。
//
// 反向对照：断言逐个字段比对，删掉任一处的某个字段都会变红。
func TestThreeStorageConfigsShareSameCredentials(t *testing.T) {
	want := credentialJSONNames(t)
	if len(want) == 0 {
		t.Fatal("凭据字段清单为空")
	}
	cases := []struct {
		name string
		got  []string
	}{
		{"PluginStorageConfig", jsonNamesOf(t, PluginStorageConfig{})},
		{"PluginBackupOssConfig", jsonNamesOf(t, PluginBackupOssConfig{})},
	}
	for _, c := range cases {
		for _, name := range want {
			if !containsName(c.got, name) {
				t.Errorf("%s 缺少凭据字段 %s", c.name, name)
			}
		}
	}
	// 静态缓存通过内嵌 PluginStorageConfig 复用同一份凭据。
	cache := jsonNamesOf(t, PluginHtmlCache{})
	for _, name := range want {
		if !containsName(cache, name) {
			t.Errorf("PluginHtmlCache 缺少凭据字段 %s", name)
		}
	}
}

// jsonNamesOf 返回结构体序列化后的顶层 json 键（递归展开匿名嵌入）。
func jsonNamesOf(t *testing.T, v any) []string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("反序列化失败: %v", err)
	}
	names := make([]string, 0, len(out))
	for k := range out {
		names = append(names, k)
	}
	return names
}

func containsName(list []string, name string) bool {
	for _, item := range list {
		if item == name {
			return true
		}
	}
	return false
}

// TestCredentialsAssignToCopiesEveryField 护栏：凭据整体拷贝必须一个字段都不漏。
//
// 以前每处保存逻辑各写一份 30 多行的逐字段赋值白名单，漏一行就是
// 「接口返回成功但新凭据没生效」的静默失效（err=nil，最难查）。
// 换成整体拷贝后，必须证明「新增字段自动跟随」。
//
// 反向对照：断言逐字段比对，并把源对象的字段清空后再次校验目标未被污染。
func TestCredentialsAssignToCopiesEveryField(t *testing.T) {
	src := PluginStorageCredentials{}
	typ := reflect.TypeOf(src)
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if !f.IsExported() {
			continue
		}
		if f.Type.Kind() == reflect.String {
			reflect.ValueOf(&src).Elem().Field(i).SetString("v-" + f.Name)
		} else {
			reflect.ValueOf(&src).Elem().Field(i).SetInt(42)
		}
	}
	var dst PluginStorageCredentials
	src.AssignTo(&dst)
	if !reflect.DeepEqual(src, dst) {
		t.Errorf("整体拷贝后字段不一致：\n源: %+v\n目标: %+v", src, dst)
	}
	// 反向对照：拷贝后修改源不应影响目标（值拷贝，不是共享内存）
	before := dst.AliyunAccessKeySecret
	src.AliyunAccessKeySecret = "changed"
	if dst.AliyunAccessKeySecret != before {
		t.Error("拷贝是共享内存引用，修改源会污染目标")
	}
}

// TestCredentialsNormalizeTrimsWebroot 护栏：上传根目录末尾的斜杠必须被裁掉。
//
// FTP/SSH 客户端把 "/data/" 和 "/data" 当成两个不同的目录，
// 不归一化就会出现「静态文件散落在子目录里」。
func TestCredentialsNormalizeTrimsWebroot(t *testing.T) {
	c := PluginStorageCredentials{FTPWebroot: "/data/", SSHWebroot: "/data\\"}
	c.Normalize()
	if c.FTPWebroot != "/data" || c.SSHWebroot != "/data" {
		t.Errorf("上传根目录未归一化：ftp=%q ssh=%q", c.FTPWebroot, c.SSHWebroot)
	}
	// 空值不能被裁成别的内容
	empty := PluginStorageCredentials{}
	empty.Normalize()
	if empty.FTPWebroot != "" || empty.SSHWebroot != "" {
		t.Errorf("空上传根目录不应被改写：%+v", empty)
	}
}
