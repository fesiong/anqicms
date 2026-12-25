package config

import (
	"reflect"
	"strings"
)

// StorageSecretMask 是敏感凭据的回显哨兵。
//
// 后台读取存储配置时用固定哨兵代替明文，浏览器拿不到真实密钥；
// 保存时前端把哨兵原样回传，表示「这一项沿用库里的真值」。
const StorageSecretMask = "******"

// StorageSecretJSONNames 列出所有必须掩码回显的敏感字段 json 名。
//
// 资源存储、静态缓存、备份 OSS 三处共用同一套凭据字段，因此掩码清单只维护这一份，
// 避免「新增一个厂商只改了两处、另一处仍在明文回显」。
//
// 注意：ssh_private_key 存的是私钥文件名（内容在 cert/ 目录），不是密钥本身，不列入本表。
var StorageSecretJSONNames = []string{
	"aliyun_access_key_secret",
	"tencent_secret_key",
	"qiniu_secret_key",
	"upyun_password",
	"ftp_password",
	"ssh_password",
	"google_credentials_json",
	"s3_secret_key",
}

// IsStorageSecretJSONName 判断某个 json 名是否为需要掩码的敏感凭据字段。
func IsStorageSecretJSONName(name string) bool {
	for _, item := range StorageSecretJSONNames {
		if item == name {
			return true
		}
	}
	return false
}

// MaskStorageSecrets 返回配置的副本，敏感字段以 StorageSecretMask 回显。
//
// 空值保持为空（区分「没配」与「配了但不回显」）；不修改原对象。
// 支持匿名嵌入结构体（静态缓存的存储配置就是内嵌在 PluginHtmlCache 里的）。
// 指针与结构体值都支持：传值时返回掩码后的新值，传指针时返回新的指针副本。
func MaskStorageSecrets[T any](cfg T) T {
	rv := reflect.ValueOf(cfg)
	switch rv.Kind() {
	case reflect.Pointer:
		if rv.IsNil() {
			return cfg
		}
		elem := rv.Elem()
		if elem.Kind() != reflect.Struct {
			return cfg
		}
		dst := reflect.New(elem.Type())
		dst.Elem().Set(elem)
		maskStorageSecretFields(dst.Elem())
		return dst.Interface().(T)
	case reflect.Struct:
		dst := reflect.New(rv.Type())
		dst.Elem().Set(rv)
		maskStorageSecretFields(dst.Elem())
		return dst.Elem().Interface().(T)
	}
	return cfg
}

// maskStorageSecretFields 就地把结构体（含匿名嵌入结构体）中的敏感字段替换为哨兵。
func maskStorageSecretFields(v reflect.Value) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if !field.IsExported() {
			continue
		}
		fv := v.Field(i)
		if !fv.CanSet() {
			continue
		}
		if field.Anonymous {
			if storageSecretJSONName(field) == "" {
				// 无 tag 的嵌入结构体：继续往里走（字段提升语义）。
				maskStorageSecretFields(fv)
			}
			continue
		}
		if !IsStorageSecretJSONName(storageSecretJSONName(field)) {
			continue
		}
		if fv.Kind() == reflect.String && fv.String() != "" {
			fv.SetString(StorageSecretMask)
		}
	}
}

// ApplyStorageSecretSentinels 用基底真值回填被哨兵或空值占位的敏感字段。
//
//   - target：合并后的配置，将被就地修正；
//   - base：合并前的真值基底（必须是合并前的那份，合并后的值已被哨兵覆盖，不能当基底用）；
//   - incoming：原始请求体解析结果（未经合并），用来判断用户是否真的填了新值。
//
// 规则：incoming 为 StorageSecretMask 或空串 → 沿用 base 的真值；否则写入新值。
//
// ⚠️ base 必须是真值基底：曾经踩过「用合并后的值当基底」的坑——合并时哨兵已经覆盖了真值，
// 再拿哨兵回写等于把 ****** 当成真密钥落库，表现为「保存成功但之后连不上」。
func ApplyStorageSecretSentinels[T any](target, base, incoming *T) {
	if target == nil || base == nil || incoming == nil {
		return
	}
	tv := reflect.ValueOf(target).Elem()
	bv := reflect.ValueOf(base).Elem()
	iv := reflect.ValueOf(incoming).Elem()
	if tv.Type() != bv.Type() || tv.Type() != iv.Type() {
		return
	}
	applyStorageSecretSentinels(tv, bv, iv)
}

// applyStorageSecretSentinels 递归处理一层结构体的敏感字段。
func applyStorageSecretSentinels(target, base, incoming reflect.Value) {
	t := target.Type()
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if !field.IsExported() {
			continue
		}
		fv := target.Field(i)
		if !fv.CanSet() {
			continue
		}
		if field.Anonymous {
			if storageSecretJSONName(field) == "" {
				applyStorageSecretSentinels(fv, base.Field(i), incoming.Field(i))
			}
			continue
		}
		if !IsStorageSecretJSONName(storageSecretJSONName(field)) {
			continue
		}
		if fv.Kind() != reflect.String {
			continue
		}
		submitted := incoming.Field(i).String()
		if submitted == "" || submitted == StorageSecretMask {
			// 未改动（或前端回传哨兵）→ 沿用真值基底。
			fv.SetString(base.Field(i).String())
			continue
		}
		fv.SetString(submitted)
	}
}

// storageSecretJSONName 返回字段的 json 名；无 tag 或 tag 为 "-" 返回空串。
func storageSecretJSONName(field reflect.StructField) string {
	if !field.IsExported() {
		return ""
	}
	name := strings.Split(field.Tag.Get("json"), ",")[0]
	if name == "-" {
		return ""
	}
	return name
}
