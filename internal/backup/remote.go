package backup

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Kori1c/ecs-controller/internal/store"
)

// RemoteConfig describes either a WebDAV folder or an S3-compatible bucket.
type RemoteConfig struct {
	Type      string `json:"type"` // "webdav" | "s3"
	URL       string `json:"url"`
	Username  string `json:"username"`
	Password  string `json:"password"`
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	Prefix    string `json:"prefix"`
	AccessKey string `json:"accessKey"`
	SecretKey string `json:"secretKey"`
	Retain    int    `json:"retain"`
}

type RemoteHistoryEntry struct {
	Key       string `json:"key"`
	Filename  string `json:"filename"`
	Size      int    `json:"size"`
	CreatedAt int64  `json:"createdAt"`
}

// ExecuteRemoteBackup creates an encrypted .ecsbkp archive, uploads it to the
// configured WebDAV/S3 target, prunes older entries beyond Retain, and records
// status settings.
func ExecuteRemoteBackup(ctx context.Context, st *store.Store, dataDir string) (filename, remoteKey string, err error) {
	open := func(k string) string {
		plain, err := st.OpenSecret(st.GetSetting(k, ""))
		if err != nil {
			return ""
		}
		return plain
	}
	retain, _ := strconv.Atoi(st.GetSetting("remote_backup_retain", "7"))
	if retain <= 0 {
		retain = 7
	}
	cfg := RemoteConfig{
		Type:      strings.TrimSpace(st.GetSetting("remote_backup_type", "webdav")),
		URL:       strings.TrimSpace(st.GetSetting("remote_backup_webdav_url", "")),
		Username:  strings.TrimSpace(st.GetSetting("remote_backup_webdav_user", "")),
		Password:  open("remote_backup_webdav_pass"),
		Endpoint:  strings.TrimSpace(st.GetSetting("remote_backup_s3_endpoint", "")),
		Region:    strings.TrimSpace(st.GetSetting("remote_backup_s3_region", "us-east-1")),
		Bucket:    strings.TrimSpace(st.GetSetting("remote_backup_s3_bucket", "")),
		Prefix:    strings.TrimSpace(st.GetSetting("remote_backup_prefix", "")),
		AccessKey: strings.TrimSpace(st.GetSetting("remote_backup_s3_access_key", "")),
		SecretKey: open("remote_backup_s3_secret_key"),
		Retain:    retain,
	}
	password := open("remote_backup_password")
	encrypted, filename, err := CreateEncrypted(st, dataDir, password)
	if err != nil {
		return "", "", err
	}
	remoteKey, err = Upload(ctx, cfg, filename, encrypted)
	if err != nil {
		return filename, "", err
	}

	var history []RemoteHistoryEntry
	if raw := st.GetSetting("remote_backup_history", ""); raw != "" {
		_ = json.Unmarshal([]byte(raw), &history)
	}
	history = append(history, RemoteHistoryEntry{
		Key:       remoteKey,
		Filename:  filename,
		Size:      len(encrypted),
		CreatedAt: time.Now().Unix(),
	})
	for len(history) > cfg.Retain {
		oldest := history[0]
		if delErr := Delete(ctx, cfg, oldest.Key); delErr != nil {
			st.AddLog("warning", fmt.Sprintf("清理旧远程备份 %s 失败: %v", oldest.Key, delErr))
		}
		history = history[1:]
	}
	if rawHist, marshalErr := json.Marshal(history); marshalErr == nil {
		_ = st.SetSetting("remote_backup_history", string(rawHist))
	}
	return filename, remoteKey, nil
}

// Upload uploads encrypted backup bytes to WebDAV or S3-compatible storage and returns the remote key/path.
func Upload(ctx context.Context, cfg RemoteConfig, filename string, data []byte) (string, error) {
	if strings.TrimSpace(filename) == "" {
		return "", fmt.Errorf("备份文件名不能为空")
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Type)) {
	case "webdav", "":
		return uploadWebDAV(ctx, cfg, filename, data)
	case "s3":
		return uploadS3(ctx, cfg, filename, data)
	default:
		return "", fmt.Errorf("不支持的远程备份类型: %s", cfg.Type)
	}
}

// Delete removes a previously uploaded backup file from WebDAV or S3-compatible storage.
func Delete(ctx context.Context, cfg RemoteConfig, remoteKey string) error {
	remoteKey = strings.TrimSpace(remoteKey)
	if remoteKey == "" {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Type)) {
	case "webdav", "":
		return deleteWebDAV(ctx, cfg, remoteKey)
	case "s3":
		return deleteS3(ctx, cfg, remoteKey)
	default:
		return fmt.Errorf("不支持的远程备份类型: %s", cfg.Type)
	}
}

func joinCleanPrefix(prefix, filename string) string {
	cleanPrefix := strings.Trim(strings.TrimSpace(prefix), "/")
	cleanName := strings.TrimLeft(strings.TrimSpace(filename), "/")
	if cleanPrefix == "" {
		return cleanName
	}
	return path.Join(cleanPrefix, cleanName)
}

func uploadWebDAV(ctx context.Context, cfg RemoteConfig, filename string, data []byte) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if base == "" {
		return "", fmt.Errorf("WebDAV 地址不能为空")
	}
	rel := joinCleanPrefix(cfg.Prefix, filename)
	target := base + "/" + rel
	client := &http.Client{Timeout: 60 * time.Second}

	doPut := func() (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, target, bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/octet-stream")
		if cfg.Username != "" || cfg.Password != "" {
			req.SetBasicAuth(cfg.Username, cfg.Password)
		}
		return client.Do(req)
	}

	resp, err := doPut()
	if err != nil {
		return "", err
	}
	if resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusNotFound {
		_ = resp.Body.Close()
		if err := ensureWebDAVPrefix(ctx, client, base, cfg.Prefix, cfg.Username, cfg.Password); err == nil {
			resp, err = doPut()
			if err != nil {
				return "", err
			}
		} else {
			return "", fmt.Errorf("WebDAV 创建目录失败: %w", err)
		}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("WebDAV 上传失败 HTTP %d", resp.StatusCode)
	}
	return rel, nil
}

func ensureWebDAVPrefix(ctx context.Context, client *http.Client, base, prefix, user, pass string) error {
	clean := strings.Trim(strings.TrimSpace(prefix), "/")
	if clean == "" {
		return nil
	}
	cur := base
	for _, seg := range strings.Split(clean, "/") {
		if seg == "" {
			continue
		}
		cur += "/" + seg
		req, err := http.NewRequestWithContext(ctx, "MKCOL", cur, nil)
		if err != nil {
			return err
		}
		if user != "" || pass != "" {
			req.SetBasicAuth(user, pass)
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16<<10))
		_ = resp.Body.Close()
		if resp.StatusCode >= 400 && resp.StatusCode != http.StatusMethodNotAllowed {
			return fmt.Errorf("MKCOL %s returned HTTP %d", seg, resp.StatusCode)
		}
	}
	return nil
}

func deleteWebDAV(ctx context.Context, cfg RemoteConfig, remoteKey string) error {
	base := strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if base == "" {
		return fmt.Errorf("WebDAV 地址不能为空")
	}
	target := base + "/" + strings.TrimLeft(remoteKey, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, target, nil)
	if err != nil {
		return err
	}
	if cfg.Username != "" || cfg.Password != "" {
		req.SetBasicAuth(cfg.Username, cfg.Password)
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16<<10))
	if resp.StatusCode == http.StatusNotFound || (resp.StatusCode >= 200 && resp.StatusCode < 300) {
		return nil
	}
	return fmt.Errorf("WebDAV 删除失败 HTTP %d", resp.StatusCode)
}

func uploadS3(ctx context.Context, cfg RemoteConfig, filename string, data []byte) (string, error) {
	objectKey := joinCleanPrefix(cfg.Prefix, filename)
	req, err := newS3Request(ctx, http.MethodPut, cfg, objectKey, data)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("S3 上传失败 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return objectKey, nil
}

func deleteS3(ctx context.Context, cfg RemoteConfig, objectKey string) error {
	req, err := newS3Request(ctx, http.MethodDelete, cfg, strings.TrimLeft(objectKey, "/"), nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 16<<10))
	if resp.StatusCode == http.StatusNotFound || (resp.StatusCode >= 200 && resp.StatusCode < 300) {
		return nil
	}
	return fmt.Errorf("S3 删除失败 HTTP %d", resp.StatusCode)
}

func newS3Request(ctx context.Context, method string, cfg RemoteConfig, objectKey string, payload []byte) (*http.Request, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	bucket := strings.Trim(strings.TrimSpace(cfg.Bucket), "/")
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = "us-east-1"
	}
	if endpoint == "" || bucket == "" || cfg.AccessKey == "" || cfg.SecretKey == "" {
		return nil, fmt.Errorf("S3 配置不完整")
	}
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		endpoint = "https://" + endpoint
	}
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("S3 Endpoint 无效: %w", err)
	}
	basePath := strings.TrimRight(parsed.Path, "/")
	fullPath := basePath + "/" + bucket + "/" + strings.TrimLeft(objectKey, "/")
	parsed.Path = fullPath
	var bodyReader io.Reader
	if payload != nil {
		bodyReader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, parsed.String(), bodyReader)
	if err != nil {
		return nil, err
	}
	signS3Request(req, cfg.AccessKey, cfg.SecretKey, region, payload, time.Now().UTC())
	return req, nil
}

func signS3Request(req *http.Request, accessKey, secretKey, region string, payload []byte, now time.Time) {
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	payloadHash := sha256Hex(payload)

	req.Header.Set("Host", req.URL.Host)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	canonicalHeaders, signedHeaders := s3CanonicalHeaders(req)
	canonicalURI := req.URL.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	canonicalRequest := strings.Join([]string{
		req.Method,
		canonicalURI,
		req.URL.RawQuery,
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")

	scope := dateStamp + "/" + region + "/s3/aws4_request"
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, "s3")
	kSigning := hmacSHA256(kService, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))

	req.Header.Set("Authorization", fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		accessKey, scope, signedHeaders, signature,
	))
}

func s3CanonicalHeaders(req *http.Request) (string, string) {
	headers := map[string]string{
		"host":                 strings.TrimSpace(req.URL.Host),
		"x-amz-content-sha256": strings.TrimSpace(req.Header.Get("X-Amz-Content-Sha256")),
		"x-amz-date":           strings.TrimSpace(req.Header.Get("X-Amz-Date")),
	}
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte(':')
		b.WriteString(headers[k])
		b.WriteByte('\n')
	}
	return b.String(), strings.Join(keys, ";")
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(data))
	return mac.Sum(nil)
}
