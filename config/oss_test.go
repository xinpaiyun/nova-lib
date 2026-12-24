package config

import "testing"

/** TestOSSConfigIsEnabled 验证对象存储启用判定：enabled 为 true 且 endpoint / bucket / 密钥齐全才生效。 */
func TestOSSConfigIsEnabled(t *testing.T) {
	full := OSSConfig{
		Enabled: true, Endpoint: "oss-cn-beijing.aliyuncs.com",
		AccessKeyID: "ak", AccessKeySecret: "sk", BucketName: "b1",
	}
	if !full.IsEnabled() {
		t.Fatal("完整配置应视为已启用")
	}
	cases := map[string]OSSConfig{
		"未开启":        {Enabled: false, Endpoint: full.Endpoint, AccessKeyID: "ak", AccessKeySecret: "sk", BucketName: "b1"},
		"缺桶名":        {Enabled: true, Endpoint: full.Endpoint, AccessKeyID: "ak", AccessKeySecret: "sk"},
		"缺密钥":        {Enabled: true, Endpoint: full.Endpoint, BucketName: "b1"},
		"缺 endpoint": {Enabled: true, AccessKeyID: "ak", AccessKeySecret: "sk", BucketName: "b1"},
	}
	for name, cfg := range cases {
		if cfg.IsEnabled() {
			t.Fatalf("%s：不应视为已启用", name)
		}
	}
}

/** TestOSSConfigStorageFromOSS 验证 oss 段转换为存储配置：启用时切 s3 并覆盖连接参数，
 *  未启用时原样回退 storage 段的本地兜底配置。 */
func TestOSSConfigStorageFromOSS(t *testing.T) {
	local := StorageConfig{
		Driver: "local", LocalDir: "data/uploads", LocalBaseURL: "/uploads",
		MaxUploadBytes: 10 * 1024 * 1024,
	}
	disabled := OSSConfig{Enabled: false, Endpoint: "oss-cn-beijing.aliyuncs.com", BucketName: "b1", AccessKeyID: "ak", AccessKeySecret: "sk"}
	got := disabled.StorageFromOSS(local)
	if got.Driver != "local" || got.LocalDir != "data/uploads" || got.BucketName != "" {
		t.Fatalf("未启用时应回退本地配置：%+v", got)
	}

	enabled := OSSConfig{
		Enabled: true, Endpoint: "oss-cn-beijing.aliyuncs.com", InternalEndpoint: "oss-cn-beijing-internal.aliyuncs.com",
		AccessKeyID: "ak", AccessKeySecret: "sk", BucketName: "xinpaiyun-lingtong",
		Region: "cn-beijing", UseSSL: true, PublicBaseURL: "https://cdn.example.com",
		CacheDir: "data/object-cache", CacheTTLHours: 48, CacheMaxSizeMB: 512,
	}
	got = enabled.StorageFromOSS(local)
	if got.Driver != "s3" {
		t.Fatalf("Driver = %q, want s3", got.Driver)
	}
	if got.BucketName != "xinpaiyun-lingtong" || got.Endpoint != enabled.Endpoint || got.Region != "cn-beijing" {
		t.Fatalf("连接参数未覆盖：%+v", got)
	}
	if got.PublicBaseURL != "https://cdn.example.com" || got.CacheTTLHours != 48 || got.CacheMaxSizeMB != 512 {
		t.Fatalf("公网域名与缓存参数未覆盖：%+v", got)
	}
	if got.PrivateBucket {
		t.Fatal("主桶必须为公有读，PrivateBucket 应为 false")
	}
	// 本地兜底字段沿用 storage 段，保证 /uploads 回源与上传大小限制仍生效。
	if got.LocalDir != "data/uploads" || got.LocalBaseURL != "/uploads" || got.MaxUploadBytes != 10*1024*1024 {
		t.Fatalf("本地兜底字段应沿用 storage 段：%+v", got)
	}
}

/** TestOSSConfigPrivateStoreConfig 验证私有敏感桶配置：未配置桶名时返回 false，
 *  配置后强制私有读并清空公网域名与内网 endpoint（预签名地址面向浏览器直连）。 */
func TestOSSConfigPrivateStoreConfig(t *testing.T) {
	base := OSSConfig{
		Enabled: true, Endpoint: "oss-cn-beijing.aliyuncs.com",
		AccessKeyID: "ak", AccessKeySecret: "sk", BucketName: "public-bucket",
	}
	if _, ok := base.PrivateStoreConfig(); ok {
		t.Fatal("未配置私有桶名时应返回 false")
	}

	base.PrivateBucketName = "private-bucket"
	base.PublicBaseURL = "https://cdn.example.com"
	base.InternalEndpoint = "oss-cn-beijing-internal.aliyuncs.com"
	cfg, ok := base.PrivateStoreConfig()
	if !ok {
		t.Fatal("配置私有桶名后应返回 true")
	}
	if cfg.BucketName != "private-bucket" || !cfg.PrivateBucket {
		t.Fatalf("私有桶配置不正确：%+v", cfg)
	}
	if cfg.PublicBaseURL != "" || cfg.InternalEndpoint != "" {
		t.Fatalf("私有桶应清空公网域名与内网 endpoint：%+v", cfg)
	}
}
