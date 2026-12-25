package config

import "strings"

// PluginStorageCredentials 汇总所有对象存储 / 传输后端的连接凭据。
//
// 为什么单独抽一个结构体：仓库里有三处使用对象存储凭据——
//  1. 资源存储（公开静态资源）：config.PluginStorageConfig
//  2. 静态缓存（内嵌存储配置）：config.PluginHtmlCache → config.PluginStorageConfig
//  3. 备份专用远端存储（私有桶）：config.PluginBackupOssConfig
//
// 三者需要的厂商字段完全相同（阿里云 / 腾讯云 / 七牛 / 又拍云 / FTP / SSH / Google / S3-R2），
// 之前是各写一份 30+ 字段的结构体 + 各写一份 40 多行的赋值白名单，
// 带来两类真实缺陷：
//   - 新增一个厂商要改三遍，漏改就会「某一处存进去、另一处读不出来」；
//   - 掩码清单、校验规则、连接测试逻辑三处漂移。
//
// 抽成公共结构体后，凭据字段只有这一份定义；三处通过匿名嵌入复用。
// ⚠️ 匿名嵌入（无 json tag）是刻意的：encoding/json 的字段提升语义让这些字段
// 在 JSON 里仍然与父级同级，前端提交格式、数据库里已存的 JSON 都保持不变。
// 如果给嵌入字段加了 json tag，字段就会从父级消失，变成 {"plugin_storage_credentials": {...}}，
// 老数据与前端表单会同时失效。
//
// ⚠️ 嵌入层数：静态缓存是 PluginHtmlCache → PluginStorageConfig → PluginStorageCredentials
// 两层提升。凡是「按 json 名遍历字段」的工具（掩码、部分更新合并、apicatalog 生成参数
// schema）都必须能递归展开多层匿名嵌入，否则会出现「保存成功但值没进去」的静默失效。
type PluginStorageCredentials struct {
	AliyunEndpoint        string `json:"aliyun_endpoint"`          // 阿里云节点
	AliyunAccessKeyId     string `json:"aliyun_access_key_id"`     // 阿里云 AccessKeyId
	AliyunAccessKeySecret string `json:"aliyun_access_key_secret"` // 阿里云 AccessKeySecret
	AliyunBucketName      string `json:"aliyun_bucket_name"`       // 阿里云存储桶名称

	TencentSecretId  string `json:"tencent_secret_id"`  // 腾讯云 SecretId
	TencentSecretKey string `json:"tencent_secret_key"` // 腾讯云 SecretKey
	TencentBucketUrl string `json:"tencent_bucket_url"` // 腾讯云存储桶地址

	QiniuAccessKey string `json:"qiniu_access_key"` // 七牛云 AccessKey
	QiniuSecretKey string `json:"qiniu_secret_key"` // 七牛云 SecretKey
	QiniuBucket    string `json:"qiniu_bucket"`     // 七牛云存储桶名称
	QiniuRegion    string `json:"qiniu_region"`     // 七牛云存储区域：z0=华东，z1=华北，z2=华南，na0=北美，as0=东南亚，cn-east-2=华东-浙江2，fog-cn-east-1=雾存储华东区

	UpyunBucket   string `json:"upyun_bucket"`   // 又拍云存储服务名称
	UpyunOperator string `json:"upyun_operator"` // 又拍云操作员
	UpyunPassword string `json:"upyun_password"` // 又拍云操作员密码

	FTPHost     string `json:"ftp_host"`     // FTP IP地址
	FTPPort     int    `json:"ftp_port"`     // FTP 端口
	FTPUsername string `json:"ftp_username"` // FTP 用户名
	FTPPassword string `json:"ftp_password"` // FTP 密码
	FTPWebroot  string `json:"ftp_webroot"`  // FTP 上传根目录

	SSHHost       string `json:"ssh_host"`        // SSH IP地址
	SSHPort       int    `json:"ssh_port"`        // SSH 端口
	SSHUsername   string `json:"ssh_username"`    // SSH 用户名
	SSHPassword   string `json:"ssh_password"`    // SSH 密码
	SSHPrivateKey string `json:"ssh_private_key"` // SSH 私钥文件名（通过密钥上传接口上传）
	SSHWebroot    string `json:"ssh_webroot"`     // SSH 上传根目录

	GoogleProjectId       string `json:"google_project_id"`       // 谷歌云项目ID
	GoogleCredentialsJson string `json:"google_credentials_json"` // 谷歌云密钥文件Json
	GoogleBucketName      string `json:"google_bucket_name"`      // 谷歌云存储桶名称

	S3Region    string `json:"s3_region"`     // S3区域（亚马逊/Cloudflare R2共用配置）
	S3Bucket    string `json:"s3_bucket"`     // S3存储桶名称
	S3AccessKey string `json:"s3_access_key"` // S3 AccessKey
	S3SecretKey string `json:"s3_secret_key"` // S3 SecretKey
	S3Endpoint  string `json:"s3_endpoint"`   // Cloudflare R2 Endpoint
}

// Normalize 归一化路径类字段：去掉上传根目录末尾多余的斜杠。
//
// ⚠️ 必须在「写库之前」归一化，而不是在读取时裁剪：FTP/SSH 客户端会把 "/data/" 和 "/data"
// 当成两个不同的目录，写进去后静态文件就散落在子目录里。
func (c *PluginStorageCredentials) Normalize() {
	if c == nil {
		return
	}
	c.FTPWebroot = strings.TrimRight(c.FTPWebroot, "\\/")
	c.SSHWebroot = strings.TrimRight(c.SSHWebroot, "\\/")
}

// AssignTo 把源凭据整体拷贝到目标，并顺带做归一化。
//
// 用它取代「逐字段赋值白名单」：以前每加一个厂商字段就要在三处各补一行赋值，
// 漏一行就是「接口返回成功但新凭据没生效」的静默失效（err=nil，最难查）。
// 现在凭据是整体值拷贝，新增字段自动跟随，不存在漏赋值。
//
// ⚠️ 必须传指针 + 值拷贝：Website.PluginStorage 是指针，直接赋值会与请求副本共享内存。
func (c *PluginStorageCredentials) AssignTo(dst *PluginStorageCredentials) {
	if c == nil || dst == nil {
		return
	}
	*dst = *c
	dst.Normalize()
}
