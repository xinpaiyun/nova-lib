package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/xinpaiyun/nova-lib/config"
	"github.com/xinpaiyun/nova-lib/logging"
)

var (
	defaultStore Store
	defaultCfg   config.StorageConfig
)

// 编译期保证两种存储实现满足 Store 接口。
var (
	_ Store = (*LocalStore)(nil)
	_ Store = (*S3Store)(nil)
)

// UploadOptions 描述上传对象的业务归属。
// ObjectKey 非空时显式指定对象键（用于兼容既有键布局契约），否则自动生成：
// TenantID > 0 按 tenants/{TenantID}/ 分层（企业租户，优先）；
// 否则 UserID > 0 按 users/{UserID}/ 分层（个人用户）；两者均为 0 视为平台级文件。
// RefID > 0 时在文件类型段后追加 {RefID} 引用段。
// ContentType 非空时显式指定内容类型，否则按文件扩展名推断。
type UploadOptions struct {
	TenantID    uint64
	UserID      uint64
	FileType    string
	RefID       uint64
	ObjectKey   string
	ContentType string
}

// UploadResult 描述上传后的访问地址和对象键。
type UploadResult struct {
	URL       string `json:"url"`
	ObjectKey string `json:"objectKey"`
	Storage   string `json:"storage"`
}

// Store 定义文件存储适配器接口。
type Store interface {
	Upload(ctx context.Context, file io.Reader, filename string, contentLength int64, opts UploadOptions) (UploadResult, error)
	Delete(ctx context.Context, objectKey string) error
	PublicURL(objectKey string) string
	PresignGetURL(ctx context.Context, objectKey string, ttl time.Duration) (string, error)
	ReadURL(ctx context.Context, objectKey string, ttl time.Duration) (string, error)
	MoveFile(ctx context.Context, sourceKey, targetKey string) (string, error)
	Download(ctx context.Context, objectKey string, targetPath string) error
	Probe(ctx context.Context) error
	Enabled() bool
}

// Init 初始化默认文件存储适配器。
// 私有桶且配置了 CacheDir 时自动启用本地缓存清理器。
func Init(cfg config.StorageConfig) error {
	store, err := NewStore(cfg)
	if err != nil {
		return err
	}
	defaultStore = store
	defaultCfg = cfg
	if cfg.PrivateBucket && strings.TrimSpace(cfg.CacheDir) != "" {
		if err := os.MkdirAll(cfg.CacheDir, 0o755); err != nil {
			return fmt.Errorf("failed to create object cache directory: %v", err)
		}
		StartCacheCleaner(cfg.CacheDir, CachePolicyFromConfig(cfg))
	} else {
		StopCacheCleaner()
	}
	return nil
}

// NewStore 根据配置创建文件存储适配器。
func NewStore(cfg config.StorageConfig) (Store, error) {
	if cfg.IsLocal() {
		return NewLocalStore(cfg.LocalDir, cfg.LocalBaseURL)
	}
	return NewS3Store(cfg)
}

// Default 返回默认文件存储适配器。
func Default() Store {
	return defaultStore
}

// Upload 使用默认适配器上传文件。
func Upload(ctx context.Context, file io.Reader, filename string, contentLength int64, opts UploadOptions) (UploadResult, error) {
	if defaultStore == nil || !defaultStore.Enabled() {
		return UploadResult{}, fmt.Errorf("文件存储未初始化")
	}
	return defaultStore.Upload(ctx, file, filename, contentLength, opts)
}

// PublicURL 返回对象公开访问地址。
func PublicURL(objectKey string) string {
	if defaultStore == nil {
		return ""
	}
	return defaultStore.PublicURL(objectKey)
}

// ReadURL 按默认存储的桶模式返回最优读取地址：
// 公有桶返回公有直连地址，私有桶返回短时预签名 URL。
func ReadURL(ctx context.Context, objectKey string, ttl time.Duration) (string, error) {
	if defaultStore == nil || !defaultStore.Enabled() {
		return "", fmt.Errorf("文件存储未初始化")
	}
	return defaultStore.ReadURL(ctx, objectKey, ttl)
}

// Config 返回默认存储配置副本，供业务层判断桶模式与缓存目录。
func Config() config.StorageConfig {
	return defaultCfg
}

// IsPrivateBucket 返回默认存储是否为私有桶模式。
func IsPrivateBucket() bool {
	return defaultCfg.PrivateBucket
}

// LocalFilePath 返回本地存储文件路径，用于开发环境文件代理。
func LocalFilePath(objectKey string) (string, bool) {
	store, ok := defaultStore.(*LocalStore)
	if !ok || store == nil {
		return "", false
	}
	return store.localPath(objectKey)
}

// LocalFilePathWithDir 返回指定本地目录下的文件路径。
func LocalFilePathWithDir(dir string, filename string) (string, bool) {
	cleanName := filepath.Base(normalizeObjectKey(filename))
	if cleanName == "." || cleanName == "" {
		return "", false
	}
	if strings.TrimSpace(dir) == "" {
		dir = "data/uploads"
	}
	return filepath.Join(dir, cleanName), true
}

// LocalStore 实现本地文件存储。
type LocalStore struct {
	dir     string
	baseURL string
}

// NewLocalStore 创建本地文件存储适配器。
func NewLocalStore(dir, baseURL string) (*LocalStore, error) {
	if strings.TrimSpace(dir) == "" {
		dir = "data/uploads"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &LocalStore{dir: dir, baseURL: strings.TrimRight(baseURL, "/")}, nil
}

// Upload 保存文件到本地目录（本地布局按文件名平铺，与对象键层级无关）。
func (s *LocalStore) Upload(_ context.Context, file io.Reader, filename string, _ int64, opts UploadOptions) (UploadResult, error) {
	objectKey := buildObjectKey(filename, opts)
	savePath := filepath.Join(s.dir, filepath.Base(objectKey))
	dst, err := os.Create(savePath)
	if err != nil {
		return UploadResult{}, err
	}
	defer dst.Close()
	if _, err := io.Copy(dst, file); err != nil {
		return UploadResult{}, err
	}
	return UploadResult{URL: s.PublicURL(objectKey), ObjectKey: objectKey, Storage: "local"}, nil
}

// Delete 删除本地文件。
func (s *LocalStore) Delete(_ context.Context, objectKey string) error {
	filename := filepath.Base(normalizeObjectKey(objectKey))
	if filename == "." || filename == "" {
		return nil
	}
	if err := os.Remove(filepath.Join(s.dir, filename)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// PublicURL 返回本地文件访问地址。
func (s *LocalStore) PublicURL(objectKey string) string {
	key := normalizeObjectKey(objectKey)
	if s.baseURL == "" {
		return "/uploads/" + key
	}
	return s.baseURL + "/" + key
}

// Enabled 返回本地文件存储是否可用。
func (s *LocalStore) Enabled() bool {
	return s != nil && s.dir != ""
}

// Probe 检查本地存储可用性（目录已存在即可写）。
func (s *LocalStore) Probe(_ context.Context) error {
	if !s.Enabled() {
		return fmt.Errorf("本地文件存储未初始化")
	}
	return nil
}

// Download 复制本地存储文件到目标路径。
func (s *LocalStore) Download(_ context.Context, objectKey string, targetPath string) error {
	sourcePath, ok := s.localPath(objectKey)
	if !ok {
		return fmt.Errorf("object key 不合法")
	}
	if _, err := os.Stat(sourcePath); err != nil {
		return fmt.Errorf("failed to read file from local storage: %v", err)
	}
	return copyFileToPath(sourcePath, targetPath)
}

// PresignGetURL 返回本地存储文件的访问地址（本地模式无需签名）。
func (s *LocalStore) PresignGetURL(_ context.Context, objectKey string, _ time.Duration) (string, error) {
	if !s.Enabled() {
		return "", fmt.Errorf("本地文件存储未初始化")
	}
	return s.PublicURL(objectKey), nil
}

// ReadURL 返回本地文件访问地址（本地模式无公私桶差异）。
func (s *LocalStore) ReadURL(_ context.Context, objectKey string, _ time.Duration) (string, error) {
	if !s.Enabled() {
		return "", fmt.Errorf("本地文件存储未初始化")
	}
	return s.PublicURL(objectKey), nil
}

// MoveFile 将本地存储文件移动到新的对象键，并返回新的访问地址。
func (s *LocalStore) MoveFile(_ context.Context, sourceKey, targetKey string) (string, error) {
	if !s.Enabled() {
		return "", fmt.Errorf("本地文件存储未初始化")
	}
	sourcePath, ok := s.localPath(sourceKey)
	if !ok {
		return "", fmt.Errorf("source object key 不合法")
	}
	targetPath, ok := s.localPath(targetKey)
	if !ok {
		return "", fmt.Errorf("target object key 不合法")
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(sourcePath, targetPath); err != nil {
		return "", err
	}
	return s.PublicURL(normalizeObjectKey(targetKey)), nil
}

// localPath 返回对象键对应的本地文件路径（平铺布局，取文件名，禁止目录穿越）。
func (s *LocalStore) localPath(objectKey string) (string, bool) {
	filename := filepath.Base(normalizeObjectKey(objectKey))
	if filename == "." || filename == "" {
		return "", false
	}
	return filepath.Join(s.dir, filename), true
}

// S3Store 实现 S3 兼容对象存储。
type S3Store struct {
	cfg    config.StorageConfig
	client *s3.Client
}

// NewS3Store 创建 S3 兼容对象存储适配器。
func NewS3Store(cfg config.StorageConfig) (*S3Store, error) {
	if strings.TrimSpace(cfg.BucketName) == "" {
		return nil, fmt.Errorf("storage.bucket_name 未配置")
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(context.Background(),
		awsconfig.WithRegion(cfg.Region),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.AccessKeySecret, "")),
	)
	if err != nil {
		return nil, err
	}
	// 阿里云 OSS 已停止 path-style（二级域名）访问：HeadBucket 直接 403、CreateBucket
	// 返回 SecondLevelDomainForbidden。endpoint 指向阿里云却配置 force_path_style 时
	// 自动纠偏为 virtual-host，并打警告提示修正配置。
	endpoint := strings.TrimSpace(s3Endpoint(cfg))
	usePathStyle, corrected := resolveUsePathStyle(cfg)
	if corrected {
		logging.Warn("oss force_path_style ignored for aliyun endpoint",
			"endpoint", endpoint,
			"note", "阿里云 OSS 仅支持 virtual-host（三级域名）访问，已自动纠偏",
		)
	}
	client := s3.NewFromConfig(awsCfg, func(options *s3.Options) {
		options.UsePathStyle = usePathStyle
		if endpoint != "" {
			options.BaseEndpoint = &endpoint
		}
		// 阿里云 OSS S3 兼容层不支持 SDK 默认的 aws-chunked 校验和上传。
		options.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
	})
	store := &S3Store{cfg: cfg, client: client}
	// 桶不存在时自动创建，公共桶创建后设置 public-read，免去手工开桶的部署步骤。
	if err := store.ensureBucket(context.Background()); err != nil {
		return nil, err
	}
	return store, nil
}

// ensureBucket 保障配置的桶可用：桶不存在（HeadBucket 404/403）时自动创建，
// 公共桶（PrivateBucket=false）创建后设置 public-read ACL，已存在的桶不改 ACL。
// 探测因网络故障等无法判定时静默跳过，保持构造阶段无强网络依赖的既有语义。
func (s *S3Store) ensureBucket(ctx context.Context) error {
	if !s.Enabled() {
		return fmt.Errorf("对象存储未初始化")
	}
	_, err := s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: &s.cfg.BucketName})
	if err == nil {
		logging.Info("oss bucket ready",
			"bucket", s.cfg.BucketName,
			"visibility", bucketVisibility(s.cfg.PrivateBucket),
		)
		return nil
	}
	if !shouldCreateBucket(err) {
		// 网络/凭据等无法判定：静默跳过，问题交由业务请求与上层 Probe 暴露。
		logging.Warn("oss bucket probe undetermined, skip auto create",
			"bucket", s.cfg.BucketName,
			"error", err,
		)
		return nil
	}
	input := &s3.CreateBucketInput{Bucket: &s.cfg.BucketName}
	// 非默认区域需显式声明 LocationConstraint，us-east-1 与空 region 省略。
	if region := strings.TrimSpace(s.cfg.Region); region != "" && region != "us-east-1" {
		input.CreateBucketConfiguration = &types.CreateBucketConfiguration{
			LocationConstraint: types.BucketLocationConstraint(ossLocationConstraint(region, s3Endpoint(s.cfg))),
		}
	}
	if _, err := s.client.CreateBucket(ctx, input); err != nil {
		if alreadyExists(err) {
			logging.Info("oss bucket ready",
				"bucket", s.cfg.BucketName,
				"visibility", bucketVisibility(s.cfg.PrivateBucket),
				"note", "created concurrently by another instance",
			)
			return nil
		}
		return fmt.Errorf("自动创建对象存储桶 %s 失败: %v", s.cfg.BucketName, err)
	}
	logging.Info("oss bucket auto-created",
		"bucket", s.cfg.BucketName,
		"visibility", bucketVisibility(s.cfg.PrivateBucket),
	)
	if !s.cfg.PrivateBucket {
		acl := types.BucketCannedACLPublicRead
		if _, err := s.client.PutBucketAcl(ctx, &s3.PutBucketAclInput{
			Bucket: &s.cfg.BucketName,
			ACL:    acl,
		}); err != nil {
			return fmt.Errorf("设置对象存储桶 %s 公共读失败: %v", s.cfg.BucketName, err)
		}
		logging.Info("oss bucket acl set", "bucket", s.cfg.BucketName, "acl", "public-read")
	}
	return nil
}

// bucketVisibility 返回桶的可见性描述，用于启动日志。
func bucketVisibility(private bool) string {
	if private {
		return "private"
	}
	return "public-read"
}

// shouldCreateBucket 判断桶探测错误是否值得尝试创建：
// 404 表示桶不存在；403 表示桶存在但无探测权限，交给 CreateBucket 幂等裁决；
// 网络/凭据等其他失败返回 false，交由业务请求与上层 Probe 暴露问题。
func shouldCreateBucket(err error) bool {
	var notFound *types.NotFound
	if errors.As(err, &notFound) {
		return true
	}
	status := httpStatus(err)
	return status == 404 || status == 403
}

// alreadyExists 判断 CreateBucket 错误是否为桶已存在（并发创建或权限探测误判）。
func alreadyExists(err error) bool {
	var conflict *types.BucketAlreadyExists
	if errors.As(err, &conflict) {
		return true
	}
	var owned *types.BucketAlreadyOwnedByYou
	if errors.As(err, &owned) {
		return true
	}
	return httpStatus(err) == 409
}

// httpStatus 提取 S3 错误对应的 HTTP 状态码，无法识别时返回 0。
func httpStatus(err error) int {
	var resp interface{ HTTPStatusCode() int }
	if errors.As(err, &resp) {
		return resp.HTTPStatusCode()
	}
	return 0
}

// ossLocationConstraint 返回 CreateBucket 使用的 LocationConstraint：
// 阿里云 OSS 的 S3 兼容层只接受带 oss- 前缀的区域 ID（cn-beijing → oss-cn-beijing），
// 其余 S3 兼容存储原样返回。
func ossLocationConstraint(region, endpoint string) string {
	if isAliyunOSSEndpoint(endpoint) && !strings.HasPrefix(region, "oss-") {
		return "oss-" + region
	}
	return region
}

// resolveUsePathStyle 决定 S3 客户端是否使用 path-style 访问：
// 阿里云 OSS 已停止 path-style（二级域名）访问，HeadBucket 直接 403、CreateBucket
// 返回 SecondLevelDomainForbidden；endpoint 指向阿里云却配置 force_path_style 时
// 自动纠偏为 virtual-host，corrected 标记是否发生纠偏。
func resolveUsePathStyle(cfg config.StorageConfig) (usePathStyle, corrected bool) {
	if cfg.ForcePathStyle && isAliyunOSSEndpoint(s3Endpoint(cfg)) {
		return false, true
	}
	return cfg.ForcePathStyle, false
}

// isAliyunOSSEndpoint 判断 endpoint 是否指向阿里云 OSS（公网/内网域名均含 aliyuncs.com）。
func isAliyunOSSEndpoint(endpoint string) bool {
	return strings.Contains(endpoint, "aliyuncs.com")
}

// s3Endpoint 返回 SDK 使用的 S3 兼容 endpoint，内网直连地址优先。
func s3Endpoint(cfg config.StorageConfig) string {
	if endpoint := strings.TrimSpace(cfg.InternalEndpoint); endpoint != "" {
		return normalizeS3Endpoint(endpoint, cfg.UseSSL)
	}
	return normalizeS3Endpoint(cfg.Endpoint, cfg.UseSSL)
}

// normalizeS3Endpoint 将 endpoint 规范化为带协议、无尾斜杠的 URL。
func normalizeS3Endpoint(endpoint string, useSSL bool) string {
	trimmed := strings.TrimSpace(endpoint)
	if trimmed == "" {
		return ""
	}
	if !strings.Contains(trimmed, "://") {
		scheme := "http"
		if useSSL {
			scheme = "https"
		}
		trimmed = fmt.Sprintf("%s://%s", scheme, trimmed)
	}
	return strings.TrimRight(trimmed, "/")
}

// Upload 上传文件到 S3 兼容对象存储。
func (s *S3Store) Upload(ctx context.Context, file io.Reader, filename string, contentLength int64, opts UploadOptions) (UploadResult, error) {
	objectKey := buildObjectKey(filename, opts)
	input := &s3.PutObjectInput{
		Bucket: &s.cfg.BucketName,
		Key:    &objectKey,
		Body:   file,
	}
	if contentLength > 0 {
		input.ContentLength = &contentLength
	}
	if opts.ContentType != "" {
		input.ContentType = &opts.ContentType
	} else if contentType := mime.TypeByExtension(strings.ToLower(filepath.Ext(filename))); contentType != "" {
		input.ContentType = &contentType
	}
	if _, err := s.client.PutObject(ctx, input); err != nil {
		return UploadResult{}, err
	}
	return UploadResult{URL: s.PublicURL(objectKey), ObjectKey: objectKey, Storage: "oss"}, nil
}

// Delete 删除 S3 兼容对象。
func (s *S3Store) Delete(ctx context.Context, objectKey string) error {
	objectKey = normalizeObjectKey(objectKey)
	if objectKey == "" {
		return nil
	}
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.cfg.BucketName, Key: &objectKey})
	return err
}

// PublicURL 返回对象公开访问地址。
func (s *S3Store) PublicURL(objectKey string) string {
	objectKey = normalizeObjectKey(objectKey)
	if objectKey == "" {
		return ""
	}
	if baseURL := strings.TrimRight(s.cfg.PublicBaseURL, "/"); baseURL != "" {
		return baseURL + "/" + objectKey
	}
	endpoint := strings.TrimRight(strings.TrimSpace(s.cfg.Endpoint), "/")
	if endpoint == "" {
		return objectKey
	}
	scheme := "https"
	if !s.cfg.UseSSL {
		scheme = "http"
	}
	host := endpoint
	// 公网地址必须使用外部 endpoint，内网 endpoint 仅用于服务端 SDK 访问。
	if parsed, err := url.Parse(endpoint); err == nil && parsed.Host != "" {
		host = parsed.Host
		if parsed.Scheme != "" {
			scheme = parsed.Scheme
		}
	}
	// 与 SDK 实际访问方式保持一致：阿里云等禁用 path-style 的端点必须使用
	// 「桶名.域名/对象键」的三级域名形式，否则浏览器访问会 404/403。
	usePathStyle, _ := resolveUsePathStyle(s.cfg)
	if usePathStyle {
		return fmt.Sprintf("%s://%s/%s/%s", scheme, host, s.cfg.BucketName, objectKey)
	}
	return fmt.Sprintf("%s://%s.%s/%s", scheme, s.cfg.BucketName, host, objectKey)
}

// Enabled 返回 S3 存储是否可用。
func (s *S3Store) Enabled() bool {
	return s != nil && s.client != nil
}

// Probe 使用 HeadBucket 校验桶配置与凭据是否可用。
func (s *S3Store) Probe(ctx context.Context) error {
	if !s.Enabled() {
		return fmt.Errorf("对象存储未初始化")
	}
	_, err := s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: &s.cfg.BucketName})
	return err
}

// Download 下载对象到本地目标路径（先写临时文件再原子改名）。
func (s *S3Store) Download(ctx context.Context, objectKey string, targetPath string) error {
	key := normalizeObjectKey(objectKey)
	if key == "" {
		return fmt.Errorf("object key 不能为空")
	}
	if !s.Enabled() {
		return fmt.Errorf("对象存储未初始化")
	}
	resp, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &s.cfg.BucketName, Key: &key})
	if err != nil {
		return fmt.Errorf("failed to read file from object storage: %v", err)
	}
	defer resp.Body.Close()

	tmpPath := fmt.Sprintf("%s.tmp.%d", targetPath, time.Now().UnixNano())
	dst, err := os.Create(tmpPath)
	if err != nil {
		return fmt.Errorf("failed to create object cache file: %v", err)
	}
	if _, err := io.Copy(dst, resp.Body); err != nil {
		_ = dst.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to write object cache file: %v", err)
	}
	if err := dst.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to close object cache file: %v", err)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to move object cache file: %v", err)
	}
	return nil
}

// ReadURL 按桶模式返回最优读取地址：
// 公有桶返回公有直连地址；私有桶返回短时预签名 URL（外部服务端读取私有对象）。
func (s *S3Store) ReadURL(ctx context.Context, objectKey string, ttl time.Duration) (string, error) {
	if !s.cfg.PrivateBucket {
		if !s.Enabled() {
			return "", fmt.Errorf("对象存储未初始化")
		}
		return s.PublicURL(objectKey), nil
	}
	return s.PresignGetURL(ctx, objectKey, ttl)
}

// PresignGetURL 生成对象临时访问地址。
func (s *S3Store) PresignGetURL(ctx context.Context, objectKey string, ttl time.Duration) (string, error) {
	key := normalizeObjectKey(objectKey)
	if key == "" {
		return "", fmt.Errorf("object key 不能为空")
	}
	if !s.Enabled() {
		return "", fmt.Errorf("对象存储未初始化")
	}
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	out, err := s3.NewPresignClient(s.client).PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: &s.cfg.BucketName,
		Key:    &key,
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", err
	}
	return out.URL, nil
}

// MoveFile 将已有对象复制到新的对象键并删除源对象，返回新的访问地址。
func (s *S3Store) MoveFile(ctx context.Context, sourceKey, targetKey string) (string, error) {
	source := normalizeObjectKey(sourceKey)
	target := normalizeObjectKey(targetKey)
	if source == "" || target == "" {
		return "", fmt.Errorf("source 与 target object key 均不能为空")
	}
	if !s.Enabled() {
		return "", fmt.Errorf("对象存储未初始化")
	}
	if source == target {
		return s.PublicURL(target), nil
	}
	copySource := strings.ReplaceAll(url.PathEscape(s.cfg.BucketName+"/"+source), "%2F", "/")
	if _, err := s.client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket:     &s.cfg.BucketName,
		Key:        &target,
		CopySource: &copySource,
	}); err != nil {
		return "", err
	}
	if err := s.Delete(ctx, source); err != nil {
		return "", err
	}
	return s.PublicURL(target), nil
}

// buildObjectKey 生成稳定的对象键路径；显式指定 ObjectKey 时直接使用。
// 归属分层：企业租户 tenants/{TenantID}/ 优先，其次个人用户 users/{UserID}/，
// 平台级文件无归属前缀；RefID > 0 时在文件类型段后追加 {RefID} 引用段，
// 不再生成 unbound 占位段（存量旧键按存储原值读取，不受影响）。
func buildObjectKey(filename string, opts UploadOptions) string {
	if explicit := normalizeObjectKey(opts.ObjectKey); explicit != "" {
		return explicit
	}
	ext := strings.ToLower(filepath.Ext(filename))
	name := fmt.Sprintf("%d%s", time.Now().UnixNano(), ext)
	fileType := normalizePathSegment(opts.FileType, "general")
	var prefix string
	switch {
	case opts.TenantID > 0:
		prefix = fmt.Sprintf("tenants/%d/%s", opts.TenantID, fileType)
	case opts.UserID > 0:
		prefix = fmt.Sprintf("users/%d/%s", opts.UserID, fileType)
	default:
		prefix = fileType
	}
	if opts.RefID > 0 {
		return fmt.Sprintf("%s/%d/%s", prefix, opts.RefID, name)
	}
	return fmt.Sprintf("%s/%s", prefix, name)
}

// normalizeObjectKey 规范化对象键，禁止目录穿越，并剥离后端文件代理前缀。
func normalizeObjectKey(value string) string {
	value = strings.TrimSpace(value)
	if parsed, err := url.Parse(value); err == nil && parsed.Path != "" {
		value = parsed.Path
	}
	value = strings.TrimLeft(value, "/")
	value = strings.TrimPrefix(value, "uploads/")
	value = strings.TrimPrefix(value, "v1/files/")
	value = strings.TrimPrefix(value, "files/")
	value = filepath.ToSlash(filepath.Clean(value))
	if value == "." || strings.HasPrefix(value, "../") || value == ".." {
		return ""
	}
	return value
}

// NormalizeObjectKey 规范化对象键：剥离代理前缀、禁止目录穿越。
func NormalizeObjectKey(value string) string {
	return normalizeObjectKey(value)
}

// copyFileToPath 将本地文件复制到目标路径（先写临时文件再原子改名）。
func copyFileToPath(sourcePath, targetPath string) error {
	source, err := os.Open(sourcePath)
	if err != nil {
		return fmt.Errorf("failed to read file from local storage: %v", err)
	}
	defer source.Close()

	tmpPath := fmt.Sprintf("%s.tmp.%d", targetPath, time.Now().UnixNano())
	dst, err := os.Create(tmpPath)
	if err != nil {
		return fmt.Errorf("failed to create local cache file: %v", err)
	}
	if _, err := io.Copy(dst, source); err != nil {
		_ = dst.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to write local cache file: %v", err)
	}
	if err := dst.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to close local cache file: %v", err)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to move local cache file: %v", err)
	}
	return nil
}

// normalizePathSegment 规范化对象键路径片段。
func normalizePathSegment(value, fallback string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		return fallback
	}
	replacer := strings.NewReplacer("\\", "_", "/", "_", ".", "_", " ", "_")
	value = replacer.Replace(value)
	chars := make([]rune, 0, len(value))
	for _, item := range value {
		if (item >= 'a' && item <= 'z') || (item >= '0' && item <= '9') || item == '_' || item == '-' {
			chars = append(chars, item)
		}
	}
	if len(chars) == 0 {
		return fallback
	}
	return string(chars)
}
