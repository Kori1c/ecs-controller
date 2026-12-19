package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/Kori1c/ecs-controller/internal/app"
)

func (s *Server) integrationConfig(result map[string]any, m map[string]string) {
	result["RemoteBackup"] = map[string]any{
		"enabled": m["backup_enabled"] == "1", "provider": fallback(m["backup_provider"], "webdav"), "time": fallback(m["backup_time"], "03:00"),
		"url": m["backup_url"], "region": m["backup_region"], "user": m["backup_user"], "secret": masked(m["backup_secret"]), "password": masked(m["backup_password"]),
	}
	result["backup_status"] = m["backup_status"]
	dns := result["Ddns"].(map[string]any)
	for _, p := range []string{"alidns", "dnspod", "huawei"} {
		dns[p] = map[string]string{"id": m["ddns_id_"+p], "secret": masked(m["ddns_secret_"+p])}
	}
}

func (s *Server) validateIntegrations(data map[string]any) error {
	if dns, ok := data["Ddns"].(map[string]any); ok {
		provider := fallback(stringValue(dns["provider"]), "cloudflare")
		switch provider {
		case "cloudflare", "alidns", "dnspod", "huawei":
		default:
			return fmt.Errorf("不支持该 DNS 服务商")
		}
		if truthy(dns["enabled"]) && provider != "cloudflare" {
			cfg, _ := dns[provider].(map[string]any)
			if stringValue(cfg["id"]) == "" || stringValue(cfg["secret"]) == "" || stringValue(dns["domain"]) == "" {
				return fmt.Errorf("请填写 DNS 域名和独立凭据")
			}
			if stringValue(cfg["secret"]) == "********" && s.Store.GetSetting("ddns_id_"+provider, "") != stringValue(cfg["id"]) {
				return fmt.Errorf("更改 DNS 账号时需重新输入密钥")
			}
		}
	}
	if b, ok := data["RemoteBackup"].(map[string]any); ok {
		target, err := s.backupTarget(b)
		if err != nil {
			return err
		}
		if truthy(b["enabled"]) {
			return target.validate()
		}
	}
	return nil
}

type backupDestination struct{ Provider, URL, Region, User, Secret, Password, Time string }

func (s *Server) backupTarget(b map[string]any) (backupDestination, error) {
	cfg := s.Store.Settings()
	get := func(k string) string { return stringValue(b[k]) }
	t := backupDestination{get("provider"), get("url"), get("region"), get("user"), get("secret"), get("password"), get("time")}
	if t.Secret == "********" {
		if t.Provider != cfg["backup_provider"] || t.URL != cfg["backup_url"] || t.User != cfg["backup_user"] {
			return t, fmt.Errorf("修改远端地址或账号后请重新输入存储密钥")
		}
		var err error
		t.Secret, err = s.Store.OpenSecret(cfg["backup_secret"])
		if err != nil {
			return t, err
		}
	}
	if t.Password == "********" {
		var err error
		t.Password, err = s.Store.OpenSecret(cfg["backup_password"])
		if err != nil {
			return t, err
		}
	}
	return t, nil
}

func (t backupDestination) validate() error {
	u, err := url.Parse(t.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return fmt.Errorf("备份地址必须是无凭据和查询参数的 HTTPS 目录")
	}
	if t.Provider != "webdav" && t.Provider != "s3" {
		return fmt.Errorf("请选择 WebDAV 或 S3")
	}
	if t.Provider == "s3" && t.Region == "" {
		return fmt.Errorf("请填写 S3 区域")
	}
	if t.User == "" || t.Secret == "" {
		return fmt.Errorf("请填写远端账号和密钥")
	}
	if _, err := time.Parse("15:04", t.Time); err != nil || len(t.Time) != 5 {
		return fmt.Errorf("请选择自动备份时间")
	}
	return validateBackupPassword(t.Password)
}

func (s *Server) saveIntegrations(data map[string]any) error {
	settings := map[string]string{}
	seal := func(k, v string) error {
		if v == "********" {
			return nil
		}
		enc, err := s.Store.Seal(v)
		if err != nil {
			return err
		}
		settings[k] = enc
		return nil
	}
	if dns, ok := data["Ddns"].(map[string]any); ok {
		for _, p := range []string{"alidns", "dnspod", "huawei"} {
			if v, ok := dns[p].(map[string]any); ok {
				settings["ddns_id_"+p] = stringValue(v["id"])
				if err := seal("ddns_secret_"+p, stringValue(v["secret"])); err != nil {
					return err
				}
			}
		}
	}
	if b, ok := data["RemoteBackup"].(map[string]any); ok {
		for _, k := range []string{"provider", "url", "region", "user", "time"} {
			settings["backup_"+k] = stringValue(b[k])
		}
		settings["backup_enabled"] = bool01(b["enabled"])
		for _, k := range []string{"secret", "password"} {
			if err := seal("backup_"+k, stringValue(b[k])); err != nil {
				return err
			}
		}
	}
	if len(settings) == 0 {
		return nil
	}
	return s.Store.SetSettings(settings)
}

func (t backupDestination) upload(ctx context.Context, client *http.Client, name string, data []byte, now time.Time) error {
	if err := t.validate(); err != nil {
		return err
	}
	dest := strings.TrimRight(t.URL, "/") + "/" + url.PathEscape(name)
	req, err := http.NewRequestWithContext(ctx, "PUT", dest, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("无法构造备份地址")
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("If-None-Match", "*")
	if t.Provider == "s3" {
		digest := fmt.Sprintf("%x", sha256.Sum256(data))
		req.Header.Set("X-Amz-Content-Sha256", digest)
		cred := aws.Credentials{AccessKeyID: t.User, SecretAccessKey: t.Secret}
		signer := v4.NewSigner(func(o *v4.SignerOptions) { o.DisableURIPathEscaping = true })
		if err := signer.SignHTTP(ctx, cred, req, digest, "s3", t.Region, now.UTC()); err != nil {
			return fmt.Errorf("S3 签名失败")
		}
	} else {
		req.SetBasicAuth(t.User, t.Secret)
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("备份网络请求失败，请检查 TLS 证书及网络")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 && res.StatusCode != 201 && res.StatusCode != 204 {
		return fmt.Errorf("远端拒绝写入（HTTP %d）", res.StatusCode)
	}
	return nil
}

// Use the same encrypted format as local exports. Never put remote credentials
// or the remote archive password inside the uploaded database snapshot.
func (s *Server) remoteBackup(ctx context.Context, manual bool) error {
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	m := s.Store.Settings()
	now := app.BillingNow(time.Now())
	day := now.Format("2006-01-02")
	if !manual && (m["backup_enabled"] != "1" || now.Format("15:04") < m["backup_time"] || m["backup_day"] == day) {
		return nil
	}
	cfg := map[string]any{"Ddns": map[string]any{}}
	s.integrationConfig(cfg, m)
	target, err := s.backupTarget(cfg["RemoteBackup"].(map[string]any))
	if err != nil {
		return err
	}
	if err = target.validate(); err != nil {
		return err
	}
	if !manual {
		if err = s.Store.SetSetting("backup_day", day); err != nil {
			return err
		}
	}
	err = s.sendBackup(ctx, target, now)
	status := now.Format("2006-01-02 15:04") + " 已上传"
	if err != nil {
		status = now.Format("2006-01-02 15:04") + " 失败 · " + err.Error()
	}
	_ = s.Store.SetSetting("backup_status", status)
	return err
}

func (s *Server) sendBackup(ctx context.Context, t backupDestination, now time.Time) error {
	tmp, err := os.CreateTemp(s.DataDir, ".remote-*.sqlite")
	if err != nil {
		return fmt.Errorf("创建备份临时文件失败")
	}
	path := tmp.Name()
	tmp.Close()
	defer os.Remove(path)
	if err = s.Store.Snapshot(path); err != nil {
		return fmt.Errorf("备份快照失败")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return fmt.Errorf("读取临时快照失败")
	}
	_, err = db.Exec("PRAGMA secure_delete=ON; DELETE FROM settings WHERE key GLOB 'backup_*'; VACUUM")
	closeErr := db.Close()
	if err != nil || closeErr != nil {
		return fmt.Errorf("无法清理备份目标设置")
	}
	data, err := buildBackupArchive(path, s.DataDir, s.Store.EncryptionKey())
	if err != nil {
		return fmt.Errorf("生成归档失败，检查数据库大小")
	}
	blob, err := encryptBackup(data, t.Password)
	if err != nil {
		return fmt.Errorf("加密失败")
	}
	client := &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return t.upload(ctx, client, "ecs-"+now.Format("20060102-150405")+"-"+randomToken(6)+".ecsbkp", blob, now)
}
func (s *Server) RunBackups(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if s.Store.GetSetting("backup_enabled", "0") != "1" {
				continue
			}
			if err := s.remoteBackup(ctx, false); err != nil {
				s.Store.AddLog("error", "远程备份失败: "+err.Error())
			}
		}
	}
}
