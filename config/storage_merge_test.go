package config

import (
	"encoding/json"
	"testing"

	"kandaoni.com/anqicms/library"
)

// TestHtmlCacheStorageCredentialsAreMergeable 护栏：静态缓存内嵌的存储凭据必须真的能存进去。
//
// 实测踩过（2026-12-25）：config.PluginHtmlCache 内嵌 config.PluginStorageConfig，
// 而当时的 library.MergeJSONPayload 只遍历顶层字段，匿名嵌入结构体的 json tag 取到空串
// 被直接跳过——后台「静态缓存」页保存阿里云/七牛等凭据时接口返回成功，但值没进库，
// 属于 err=nil 的静默失效，护栏缺失时完全不可见。
//
// 反向对照：断言直接比对真实配置类型下的合并结果，一旦嵌入展开被去掉必然变红。
func TestHtmlCacheStorageCredentialsAreMergeable(t *testing.T) {
	body := []byte(`{
		"open": true,
		"index_cache": 60,
		"aliyun_access_key_id": "NEWID",
		"aliyun_access_key_secret": "NEWSECRET",
		"s3_bucket": "NEWBUCKET",
		"storage_type": "awss3"
	}`)
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("payload 解析失败: %v", err)
	}

	base := PluginHtmlCache{}
	base.AliyunAccessKeyId = "OLDID"
	base.AliyunAccessKeySecret = "OLDSECRET"
	base.S3Bucket = "OLDBUCKET"
	base.StorageType = "local"

	merged := base
	if err := library.MergeJSONPayload(payload, &merged); err != nil {
		t.Fatalf("MergeJSONPayload: %v", err)
	}

	if merged.AliyunAccessKeyId != "NEWID" {
		t.Errorf("内嵌的 access_key_id 未被合并，得到 %q", merged.AliyunAccessKeyId)
	}
	if merged.AliyunAccessKeySecret != "NEWSECRET" {
		t.Errorf("内嵌的 access_key_secret 未被合并，得到 %q", merged.AliyunAccessKeySecret)
	}
	if merged.S3Bucket != "NEWBUCKET" {
		t.Errorf("内嵌的 bucket 未被合并，得到 %q", merged.S3Bucket)
	}
	if merged.StorageType != "awss3" {
		t.Errorf("内嵌的 storage_type 未被合并，得到 %q", merged.StorageType)
	}
	// 外层字段同样要生效
	if merged.IndexCache != 60 || !merged.Open {
		t.Errorf("外层字段未生效，index_cache=%d open=%v", merged.IndexCache, merged.Open)
	}

	// 未传入的内嵌字段必须保持原值（部分更新语义）
	untouched := base
	if err := library.MergeJSONPayload(payload, &untouched); err != nil {
		t.Fatalf("MergeJSONPayload: %v", err)
	}
	if untouched.QiniuBucket != "" {
		t.Errorf("未传入的内嵌字段应保持原值，得到 %q", untouched.QiniuBucket)
	}
}
