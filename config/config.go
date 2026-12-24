// Package config 定义 nova-lib 各能力包共享的配置结构。
//
// 各项目在自身的 config.yaml 加载逻辑中直接嵌入这些结构体，
// 从而保证数据库、Redis、JWT、短信、微信等基础配置格式全公司统一。
package config

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// DatabaseConfig 定义 GORM 数据库连接配置。
type DatabaseConfig struct {
	// Deprecated: 驱动不再由此字段决定；host 与 name 均非空时使用 MySQL，否则回退本地 SQLite。
	Driver                 string `yaml:"driver"`
	Host                   string `yaml:"host"`
	Port                   int    `yaml:"port"`
	User                   string `yaml:"user"`
	Password               string `yaml:"password"`
	Name                   string `yaml:"name"`
	Charset                string `yaml:"charset"`
	ParseTime              bool   `yaml:"parse_time"`
	Loc                    string `yaml:"loc"`
	SQLitePath             string `yaml:"sqlite_path"`
	MaxOpenConns           int    `yaml:"max_open_conns"`
	MaxIdleConns           int    `yaml:"max_idle_conns"`
	ConnMaxLifetimeMinutes int    `yaml:"conn_max_lifetime_minutes"`
}

// DSN 按分离配置字段组装 MySQL DSN；loc 含特殊字符时做 URL 编码。
func (d DatabaseConfig) DSN() string {
	charset := strings.TrimSpace(d.Charset)
	if charset == "" {
		charset = "utf8mb4"
	}
	loc := strings.TrimSpace(d.Loc)
	if loc == "" {
		loc = "Local"
	}
	return fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=%s&parseTime=%t&loc=%s",
		d.User, d.Password, d.Host, d.Port, d.Name, charset, d.ParseTime, url.PathEscape(loc))
}

// RedisConfig 定义 Redis 连接配置。
// 是否启用由 addr 决定：addr 非空即启用，不设独立开关字段。
type RedisConfig struct {
	Addr     string `yaml:"addr"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db"`
}

// JWTConfig 定义 JWT 认证配置。
type JWTConfig struct {
	Secret     string `yaml:"secret"`
	ExpireHour int    `yaml:"expire_hour"`
}

// TokenTTL 返回 JWT 有效期。
func (c JWTConfig) TokenTTL() time.Duration {
	return time.Duration(c.ExpireHour) * time.Hour
}

// CORSConfig 定义跨域访问控制配置。
type CORSConfig struct {
	AllowedOrigins   []string `yaml:"allowed_origins"`
	AllowCredentials bool     `yaml:"allow_credentials"`
	// AllowHeaders 覆盖 Access-Control-Allow-Headers 响应头；为空时使用内置默认列表。
	AllowHeaders []string `yaml:"allow_headers"`
	// MaxAgeSeconds 为预检结果缓存秒数；小于等于 0 时不输出 Access-Control-Max-Age。
	MaxAgeSeconds int `yaml:"max_age_seconds"`
}

// RateLimitConfig 定义 API 请求限流配置。
type RateLimitConfig struct {
	Enabled          bool `yaml:"enabled"`
	RequestsPerMin   int  `yaml:"requests_per_min"`
	TrustForwardedIP bool `yaml:"trust_forwarded_ip"`
}

// SecurityHeadersConfig 定义 HTTP 安全响应头配置。
type SecurityHeadersConfig struct {
	Enabled bool `yaml:"enabled"`
}

// AccessLogConfig 定义访问日志与慢请求告警配置。
type AccessLogConfig struct {
	// SlowThresholdMS 为慢请求告警阈值（毫秒），0 表示使用默认值。
	SlowThresholdMS int `yaml:"slow_threshold_ms"`
}

// BodyLimitConfig 定义请求体大小限制配置。
type BodyLimitConfig struct {
	Enabled  bool  `yaml:"enabled"`
	MaxBytes int64 `yaml:"max_bytes"`
}

// TenancyConfig 定义 SaaS、多租户和用户租户隔离业务形态。
type TenancyConfig struct {
	SaaSEnabled                bool `yaml:"saas_enabled"`
	MultiTenantEnabled         bool `yaml:"multi_tenant_enabled"`
	UserTenantIsolationEnabled bool `yaml:"user_tenant_isolation_enabled"`
}

// StorageConfig 定义本地文件存储或 S3 兼容对象存储配置。
// PrivateBucket 为 true 时读取走预签名 URL 并自动启用本地缓存（CacheDir 非空时），
// 为 false 时读取走公有直连地址。
// S3 模式启动时若桶不存在会自动创建；自动创建的公共桶（private_bucket=false）
// 会一并设置 public-read ACL，已存在的桶不改 ACL。
type StorageConfig struct {
	Driver           string `yaml:"driver"`
	LocalDir         string `yaml:"local_dir"`
	LocalBaseURL     string `yaml:"local_base_url"`
	MaxUploadBytes   int64  `yaml:"max_upload_bytes"`
	Endpoint         string `yaml:"endpoint"`
	InternalEndpoint string `yaml:"internal_endpoint"`
	AccessKeyID      string `yaml:"access_key_id"`
	AccessKeySecret  string `yaml:"access_key_secret"`
	BucketName       string `yaml:"bucket_name"`
	Region           string `yaml:"region"`
	UseSSL           bool   `yaml:"use_ssl"`
	ForcePathStyle   bool   `yaml:"force_path_style"`
	PublicBaseURL    string `yaml:"public_base_url"`
	PrivateBucket    bool   `yaml:"private_bucket"`
	CacheDir         string `yaml:"cache_dir"`
	CacheTTLHours    int    `yaml:"cache_ttl_hours"`
	CacheMaxSizeMB   int64  `yaml:"cache_max_size_mb"`
}

// OSSConfig 定义全公司统一的对象存储配置（config.yaml 的 oss 段）。
// 各项目统一用该结构声明对象存储，不再各自定义 OSSConfig，也不再把 endpoint/密钥
// 写进 storage 段；配置全部来自平台写入容器内的 config.yaml，不走环境变量覆盖。
// 双桶约定：BucketName 为公有主桶（媒体产物、头像等长期直链），
// PrivateBucketName 为私有敏感桶（证件、合同、凭证等，读取走预签名 URL）。
type OSSConfig struct {
	Enabled           bool   `yaml:"enabled"`
	Endpoint          string `yaml:"endpoint"`
	InternalEndpoint  string `yaml:"internal_endpoint"`
	AccessKeyID       string `yaml:"access_key_id"`
	AccessKeySecret   string `yaml:"access_key_secret"`
	BucketName        string `yaml:"bucket_name"`
	PrivateBucketName string `yaml:"private_bucket_name"`
	Region            string `yaml:"region"`
	UseSSL            bool   `yaml:"use_ssl"`
	ForcePathStyle    bool   `yaml:"force_path_style"`
	PublicBaseURL     string `yaml:"public_base_url"`
	// CacheDir 为对象本地缓存目录：私有桶读取与本地回源时落盘于此。
	CacheDir       string `yaml:"cache_dir"`
	CacheTTLHours  int    `yaml:"cache_ttl_hours"`
	CacheMaxSizeMB int64  `yaml:"cache_max_size_mb"`
}

// IsEnabled 判断对象存储是否已启用且关键字段齐备（endpoint + bucket + 密钥）。
func (o OSSConfig) IsEnabled() bool {
	if !o.Enabled {
		return false
	}
	return strings.TrimSpace(o.Endpoint) != "" &&
		strings.TrimSpace(o.BucketName) != "" &&
		strings.TrimSpace(o.AccessKeyID) != "" &&
		strings.TrimSpace(o.AccessKeySecret) != ""
}

// StorageFromOSS 把 oss 段转换为 nova-lib 存储配置。
// local 为 storage 段提供的本地兜底配置（local_dir / local_base_url / max_upload_bytes），
// oss 未启用或关键字段缺失时原样回退 local，保证本地开发开箱即跑。
func (o OSSConfig) StorageFromOSS(local StorageConfig) StorageConfig {
	if !o.IsEnabled() {
		cfg := local
		cfg.Driver = "local"
		return cfg
	}
	cfg := local
	cfg.Driver = "s3"
	cfg.Endpoint = o.Endpoint
	cfg.InternalEndpoint = o.InternalEndpoint
	cfg.AccessKeyID = o.AccessKeyID
	cfg.AccessKeySecret = o.AccessKeySecret
	cfg.BucketName = o.BucketName
	cfg.Region = o.Region
	cfg.UseSSL = o.UseSSL
	cfg.ForcePathStyle = o.ForcePathStyle
	cfg.PublicBaseURL = o.PublicBaseURL
	cfg.PrivateBucket = false
	// 缓存参数仅当 oss 段显式配置时覆盖，未配置时沿用 storage 段，避免回源缓存目录被清空。
	if strings.TrimSpace(o.CacheDir) != "" {
		cfg.CacheDir = o.CacheDir
	}
	if o.CacheTTLHours != 0 {
		cfg.CacheTTLHours = o.CacheTTLHours
	}
	if o.CacheMaxSizeMB != 0 {
		cfg.CacheMaxSizeMB = o.CacheMaxSizeMB
	}
	return cfg
}

// PrivateStoreConfig 返回私有敏感桶的存储配置副本；未配置私有桶名时返回 false。
// 私有桶强制私有读模式并清空公网域名与内网 endpoint，读取一律走预签名 URL。
func (o OSSConfig) PrivateStoreConfig() (StorageConfig, bool) {
	bucket := strings.TrimSpace(o.PrivateBucketName)
	if !o.IsEnabled() || bucket == "" {
		return StorageConfig{}, false
	}
	cfg := o.StorageFromOSS(StorageConfig{})
	cfg.BucketName = bucket
	cfg.PrivateBucket = true
	cfg.InternalEndpoint = ""
	cfg.PublicBaseURL = ""
	return cfg, true
}

// SMSConfig 定义短信验证码服务配置。
type SMSConfig struct {
	Enabled         bool   `yaml:"enabled"`
	Provider        string `yaml:"provider"`
	AccessKeyID     string `yaml:"access_key_id"`
	AccessKeySecret string `yaml:"access_key_secret"`
	SignName        string `yaml:"sign_name"`
	TemplateCode    string `yaml:"template_code"`
	Endpoint        string `yaml:"endpoint"` // 可选，自定义网关地址，默认 dysmsapi.aliyuncs.com
}

// WechatConfig 定义微信小程序登录与微信支付 V3 配置。
type WechatConfig struct {
	AppID         string `yaml:"app_id"`
	AppSecret     string `yaml:"app_secret"`
	MchID         string `yaml:"mch_id"`
	APIKeyV3      string `yaml:"api_key_v3"`
	APIBaseURL    string `yaml:"api_base_url"`
	CertPath      string `yaml:"cert_path"`
	CertSerialNo  string `yaml:"cert_serial_no"`
	PublicKeyPath string `yaml:"public_key_path"`
	PublicKeyID   string `yaml:"public_key_id"`
	NotifyURL     string `yaml:"notify_url"`
}

// MailConfig 定义 SMTP 邮件服务配置。
type MailConfig struct {
	Enabled  bool   `yaml:"enabled"`
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	From     string `yaml:"from"`
}

// OCRConfig 定义阿里云 OCR 配置。
type OCRConfig struct {
	Enabled         bool   `yaml:"enabled"`
	Endpoint        string `yaml:"endpoint"`
	AccessKeyID     string `yaml:"access_key_id"`
	AccessKeySecret string `yaml:"access_key_secret"`
}

// AIConfig 定义 OpenAI 兼容模型服务配置。
type AIConfig struct {
	Enabled     bool   `yaml:"enabled"`
	BaseURL     string `yaml:"base_url"`
	APIKey      string `yaml:"api_key"`
	Model       string `yaml:"model"`
	TextModel   string `yaml:"text_model"`
	VisionModel string `yaml:"vision_model"`
	OCRModel    string `yaml:"ocr_model"`
	// ASRModel 语音转文字模型（/audio/transcriptions）；阿里云百炼建议 qwen3-asr-flash。
	ASRModel string `yaml:"asr_model"`
	// TTSModel 文字转语音模型（/audio/speech）；阿里云百炼建议 qwen-tts。
	TTSModel string `yaml:"tts_model"`
	// TTSVoice 文字转语音音色；未配置时使用客户端内置默认音色。
	TTSVoice   string `yaml:"tts_voice"`
	TimeoutSec int    `yaml:"timeout_sec"`
}

// AlipayConfig 定义支付宝小程序开放平台参数。
type AlipayConfig struct {
	AppID          string `yaml:"app_id"`
	PrivateKey     string `yaml:"private_key"`
	PrivateKeyPath string `yaml:"private_key_path"`
	PublicKey      string `yaml:"public_key"`
	PublicKeyPath  string `yaml:"public_key_path"`
	EncryptKey     string `yaml:"encrypt_key"`
	GatewayURL     string `yaml:"gateway_url"`
	NotifyURL      string `yaml:"notify_url"`
	// ReturnURL 为电脑网站支付（alipay.trade.page.pay）完成后浏览器回跳地址。
	ReturnURL string `yaml:"return_url"`
}

// TencentMapConfig 定义腾讯位置服务 WebService API 配置。
type TencentMapConfig struct {
	WebServiceKey string `yaml:"webservice_key"`
	WebServiceSK  string `yaml:"webservice_sk"`
}

// ShengwangConfig 定义声网 RTC 与实时语音转写配置。
type ShengwangConfig struct {
	Enabled               bool   `yaml:"enabled"`
	AppID                 string `yaml:"app_id"`
	AppCertificate        string `yaml:"app_certificate"`
	CustomerKey           string `yaml:"customer_key"`
	CustomerSecret        string `yaml:"customer_secret"`
	Region                string `yaml:"region"`
	APIBaseURL            string `yaml:"api_base_url"`
	SDKDomain             string `yaml:"sdk_domain"`
	WebSDKVersion         string `yaml:"web_sdk_version"`
	JoinLinkSecret        string `yaml:"join_link_secret"`
	TokenExpireSeconds    int    `yaml:"token_expire_seconds"`
	RoomCloseDelaySeconds int    `yaml:"room_close_delay_seconds"`
	STTEnabled            bool   `yaml:"stt_enabled"`
	STTLanguage           string `yaml:"stt_language"`
	STTMaxIdleSeconds     int    `yaml:"stt_max_idle_seconds"`
}

// AllowsWildcard 返回 CORS 配置是否允许任意来源。
func (c CORSConfig) AllowsWildcard() bool {
	if len(c.AllowedOrigins) == 0 {
		return true
	}
	for _, origin := range c.AllowedOrigins {
		if strings.TrimSpace(origin) == "*" {
			return true
		}
	}
	return false
}

// IsLocal 返回当前是否使用本地文件存储。
func (c StorageConfig) IsLocal() bool {
	return strings.TrimSpace(c.Driver) == "" || strings.EqualFold(c.Driver, "local")
}

// UploadLimitBytes 返回单文件上传大小限制。
func (c StorageConfig) UploadLimitBytes() int64 {
	if c.MaxUploadBytes <= 0 {
		return 20 * 1024 * 1024
	}
	return c.MaxUploadBytes
}

// HasPayConfig 返回是否已完整配置微信支付 V3 参数。
func (c WechatConfig) HasPayConfig() bool {
	return strings.TrimSpace(c.AppID) != "" &&
		strings.TrimSpace(c.MchID) != "" &&
		strings.TrimSpace(c.APIKeyV3) != "" &&
		strings.TrimSpace(c.CertPath) != "" &&
		strings.TrimSpace(c.CertSerialNo) != "" &&
		strings.TrimSpace(c.PublicKeyPath) != "" &&
		strings.TrimSpace(c.PublicKeyID) != "" &&
		strings.TrimSpace(c.NotifyURL) != ""
}

// BootstrapConfig 定义首次启动时的默认租户和管理员配置。
type BootstrapConfig struct {
	AutoCreateAdmin  bool   `yaml:"auto_create_admin"`
	TenantName       string `yaml:"tenant_name"`
	AdminPhone       string `yaml:"admin_phone"`
	AdminEmail       string `yaml:"admin_email"`
	AdminPassword    string `yaml:"admin_password"`
	AdminDisplayName string `yaml:"admin_display_name"`
}
