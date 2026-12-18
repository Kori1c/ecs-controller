package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type BarkConfig struct {
	Enabled   bool
	ServerURL string
	DeviceKey string
	Group     string
	Sound     string
	Icon      string
	BasicUser string
	BasicPass string
}

// NormalizeBarkEndpoint extracts a clean base URL and device key, tolerating
// users who paste a full https://bark.example.com/<key> URL into either field.
func NormalizeBarkEndpoint(serverURL, deviceKey string) (string, string) {
	serverURL = strings.TrimSpace(serverURL)
	deviceKey = strings.TrimSpace(deviceKey)
	if serverURL == "" {
		serverURL = "https://api.day.app"
	}
	if strings.HasPrefix(deviceKey, "http://") || strings.HasPrefix(deviceKey, "https://") {
		if u, err := url.Parse(deviceKey); err == nil && u.Host != "" {
			seg := strings.Trim(u.Path, "/")
			if seg != "" {
				parts := strings.Split(seg, "/")
				key := parts[len(parts)-1]
				u.Path = "/" + strings.Join(parts[:len(parts)-1], "/")
				return strings.TrimRight(u.String(), "/"), key
			}
		}
	}
	if u, err := url.Parse(serverURL); err == nil && u.Host != "" {
		trimmed := strings.Trim(u.Path, "/")
		if deviceKey == "" && trimmed != "" && !strings.Contains(trimmed, "/") {
			u.Path = ""
			return strings.TrimRight(u.String(), "/"), trimmed
		}
	}
	return strings.TrimRight(serverURL, "/"), strings.Trim(deviceKey, "/")
}

func SendBark(ctx context.Context, cfg BarkConfig, title, body string) error {
	baseURL, key := NormalizeBarkEndpoint(cfg.ServerURL, cfg.DeviceKey)
	if key == "" {
		return fmt.Errorf("Bark Device Key 不能为空")
	}
	if title == "" {
		title = "ECS 控制台通知"
	}
	payload := map[string]any{
		"title": title,
		"body":  body,
	}
	if strings.TrimSpace(cfg.Group) != "" {
		payload["group"] = strings.TrimSpace(cfg.Group)
	}
	if strings.TrimSpace(cfg.Sound) != "" {
		payload["sound"] = strings.TrimSpace(cfg.Sound)
	}
	if strings.TrimSpace(cfg.Icon) != "" {
		payload["icon"] = strings.TrimSpace(cfg.Icon)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	endpoint := strings.TrimRight(baseURL, "/") + "/" + url.PathEscape(key)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if cfg.BasicUser != "" || cfg.BasicPass != "" {
		req.SetBasicAuth(cfg.BasicUser, cfg.BasicPass)
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respRaw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("Bark 返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respRaw)))
	}
	var parsed struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if len(respRaw) > 0 && json.Unmarshal(respRaw, &parsed) == nil && parsed.Code != 0 && parsed.Code != 200 {
		return fmt.Errorf("Bark 发送失败 (%d): %s", parsed.Code, parsed.Message)
	}
	return nil
}
