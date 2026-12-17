package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/proxy"
)

type TelegramClient struct {
	Token      string
	BaseURL    string
	HTTPClient *http.Client
}

type TelegramResponse struct {
	OK          bool            `json:"ok"`
	Description string          `json:"description"`
	Result      json.RawMessage `json:"result"`
}

func NewTelegramClient(token, proxyType, customURL, proxyHost, proxyPort, proxyUser, proxyPass string) (*TelegramClient, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, fmt.Errorf("Telegram token 不能为空")
	}
	client := &http.Client{Timeout: 30 * time.Second}
	if proxyType == "custom" && strings.TrimSpace(customURL) != "" {
		base := strings.TrimRight(customURL, "/")
		return &TelegramClient{Token: token, BaseURL: base, HTTPClient: client}, nil
	}
	if proxyType == "socks5" && proxyHost != "" && proxyPort != "" {
		dialer, err := proxy.SOCKS5("tcp", net.JoinHostPort(proxyHost, proxyPort), auth(proxyUser, proxyPass), &net.Dialer{Timeout: 15 * time.Second})
		if err != nil {
			return nil, err
		}
		client.Transport = &http.Transport{
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				if cd, ok := dialer.(proxy.ContextDialer); ok {
					return cd.DialContext(ctx, network, address)
				}
				return dialer.Dial(network, address)
			},
		}
	}
	return &TelegramClient{Token: token, BaseURL: "https://api.telegram.org", HTTPClient: client}, nil
}

func auth(user, password string) *proxy.Auth {
	if user == "" && password == "" {
		return nil
	}
	return &proxy.Auth{User: user, Password: password}
}

func (c *TelegramClient) Call(ctx context.Context, method string, values url.Values) (TelegramResponse, error) {
	if c == nil || c.Token == "" {
		return TelegramResponse{}, fmt.Errorf("Telegram token 不能为空")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+"/bot"+c.Token+"/"+method, strings.NewReader(values.Encode()))
	if err != nil {
		return TelegramResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return TelegramResponse{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return TelegramResponse{}, err
	}
	var result TelegramResponse
	if err := json.Unmarshal(raw, &result); err != nil {
		return TelegramResponse{}, fmt.Errorf("Telegram 返回异常 HTTP %d: %w", resp.StatusCode, err)
	}
	if resp.StatusCode >= 400 || !result.OK {
		if resp.StatusCode == http.StatusNotFound && strings.EqualFold(strings.TrimSpace(result.Description), "Not Found") {
			return result, fmt.Errorf("Telegram Bot Token 无效或机器人不存在（API 返回 404 Not Found）")
		}
		return result, fmt.Errorf("Telegram: %s", result.Description)
	}
	return result, nil
}

func (c *TelegramClient) SendMessage(ctx context.Context, chatID, message string, keyboard any) error {
	values := url.Values{"chat_id": {chatID}, "text": {message}}
	if keyboard != nil {
		raw, err := json.Marshal(keyboard)
		if err != nil {
			return err
		}
		values.Set("reply_markup", string(raw))
	}
	_, err := c.Call(ctx, "sendMessage", values)
	return err
}

func (c *TelegramClient) EditMessage(ctx context.Context, chatID, messageID, message string, keyboard any) error {
	values := url.Values{"chat_id": {chatID}, "message_id": {messageID}, "text": {message}}
	if keyboard != nil {
		raw, err := json.Marshal(keyboard)
		if err != nil {
			return err
		}
		values.Set("reply_markup", string(raw))
	}
	_, err := c.Call(ctx, "editMessageText", values)
	return err
}

func (c *TelegramClient) AnswerCallback(ctx context.Context, id, message string) error {
	values := url.Values{"callback_query_id": {id}}
	if message != "" {
		values.Set("text", message)
	}
	_, err := c.Call(ctx, "answerCallbackQuery", values)
	return err
}

func (c *TelegramClient) GetUpdates(ctx context.Context, offset int64) ([]map[string]any, error) {
	values := url.Values{"offset": {strconv.FormatInt(offset, 10)}, "limit": {"20"}, "timeout": {"20"}, "allowed_updates": {`["message","callback_query"]`}}
	response, err := c.Call(ctx, "getUpdates", values)
	if err != nil {
		return nil, err
	}
	var updates []map[string]any
	if len(response.Result) == 0 {
		return updates, nil
	}
	if err := json.Unmarshal(response.Result, &updates); err != nil {
		return nil, err
	}
	return updates, nil
}

func Webhook(ctx context.Context, endpoint, method, contentType string, headers map[string]string, body any) error {
	if endpoint == "" {
		return fmt.Errorf("webhook URL 不能为空")
	}
	var data []byte
	var err error
	if strings.EqualFold(contentType, "form") {
		values := url.Values{}
		if fields, ok := body.(map[string]string); ok {
			for k, v := range fields {
				values.Set(k, v)
			}
		}
		data = []byte(values.Encode())
	} else {
		data, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, methodOrDefault(method), endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	if contentType == "" || strings.EqualFold(contentType, "json") {
		req.Header.Set("Content-Type", "application/json")
	} else {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("webhook 返回 HTTP %d", resp.StatusCode)
	}
	return nil
}

func Telegram(ctx context.Context, token, chatID, message string) error {
	if chatID == "" {
		return fmt.Errorf("Telegram token/chat_id 不能为空")
	}
	client, err := NewTelegramClient(token, "", "", "", "", "", "")
	if err != nil {
		return err
	}
	return client.SendMessage(ctx, chatID, message, nil)
}

func sanitizeMailHeader(v string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(strings.TrimSpace(v))
}

// Email sends a UTF-8 email while strictly honoring ctx timeouts/cancellation
// to prevent hung SMTP connections from leaking worker goroutines.
func Email(ctx context.Context, host string, port int, username, password, from, to, subject, body, secure string) error {
	host = strings.TrimSpace(host)
	to = sanitizeMailHeader(to)
	if host == "" || to == "" {
		return fmt.Errorf("SMTP host/收件人不能为空")
	}
	if port == 0 {
		port = 465
	}
	if from == "" {
		from = username
	}
	from = sanitizeMailHeader(from)
	encodedSubject := mime.QEncoding.Encode("utf-8", sanitizeMailHeader(subject))
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	msg := []byte(
		"From: " + from + "\r\n" +
			"To: " + to + "\r\n" +
			"Subject: " + encodedSubject + "\r\n" +
			"MIME-Version: 1.0\r\n" +
			"Content-Type: text/plain; charset=UTF-8\r\n\r\n" +
			body + "\r\n",
	)

	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
	}

	netDialer := &net.Dialer{Timeout: 15 * time.Second}
	tlsConfig := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	var conn net.Conn
	var err error
	secureMode := strings.ToLower(strings.TrimSpace(secure))
	if secureMode == "ssl" {
		tlsDialer := &tls.Dialer{NetDialer: netDialer, Config: tlsConfig}
		conn, err = tlsDialer.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = netDialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	}

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer client.Close()

	if secureMode != "ssl" && secureMode != "none" {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(tlsConfig); err != nil {
				return err
			}
		}
	}
	if username != "" || password != "" {
		if ok, _ := client.Extension("AUTH"); ok {
			if err := client.Auth(smtp.PlainAuth("", username, password, host)); err != nil {
				return err
			}
		}
	}
	if err := client.Mail(from); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		return err
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return client.Quit()
}

func methodOrDefault(method string) string {
	if method == "" {
		return http.MethodPost
	}
	return strings.ToUpper(method)
}

// NormalizeBarkEndpoint extracts a clean server base URL and device key,
// handling cases where a user pastes "https://api.day.app/<key>" or ".../push".
func NormalizeBarkEndpoint(rawURL, rawKey string) (string, string) {
	server := strings.TrimSpace(rawURL)
	key := strings.TrimSpace(rawKey)
	if server == "" {
		server = "https://api.day.app"
	}
	if !strings.HasPrefix(strings.ToLower(server), "http://") && !strings.HasPrefix(strings.ToLower(server), "https://") {
		server = "https://" + server
	}
	server = strings.TrimRight(server, "/")
	if strings.HasSuffix(strings.ToLower(server), "/push") {
		server = strings.TrimRight(server[:len(server)-5], "/")
	}
	if key == "" {
		if parsed, err := url.Parse(server); err == nil {
			path := strings.Trim(parsed.Path, "/")
			if path != "" && !strings.Contains(path, "/") && !strings.EqualFold(path, "push") {
				key = path
				parsed.Path = ""
				server = strings.TrimRight(parsed.String(), "/")
			}
		}
	}
	return server, key
}

func redactSecrets(msg string, secrets ...string) string {
	for _, s := range secrets {
		s = strings.TrimSpace(s)
		if len(s) >= 3 {
			msg = strings.ReplaceAll(msg, s, "***")
		}
	}
	return msg
}

func Bark(ctx context.Context, serverURL, deviceKey, group, sound, basicUser, basicPass, title, body string) error {
	baseURL, key := NormalizeBarkEndpoint(serverURL, deviceKey)
	if parsedURL, uErr := url.Parse(baseURL); uErr == nil && parsedURL.User != nil {
		if strings.TrimSpace(basicUser) == "" {
			basicUser = parsedURL.User.Username()
		}
		if basicPass == "" {
			if pw, ok := parsedURL.User.Password(); ok {
				basicPass = pw
			}
		}
		parsedURL.User = nil
		baseURL = strings.TrimRight(parsedURL.String(), "/")
	}
	if key == "" {
		return fmt.Errorf("Bark Device Key 不能为空")
	}
	if strings.TrimSpace(group) == "" {
		group = "ECS控制台"
	}
	payload := map[string]any{
		"device_key": key,
		"title":      title,
		"body":       body,
		"group":      strings.TrimSpace(group),
	}
	if strings.TrimSpace(sound) != "" {
		payload["sound"] = strings.TrimSpace(sound)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/push", bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("构建 Bark 请求失败: %s", redactSecrets(err.Error(), key, basicPass))
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if strings.TrimSpace(basicUser) != "" || basicPass != "" {
		req.SetBasicAuth(strings.TrimSpace(basicUser), basicPass)
	}
	resp, err := (&http.Client{Timeout: 12 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("请求 Bark 服务失败: %s", redactSecrets(err.Error(), key, basicPass))
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var parsed struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	hasJSON := json.Unmarshal(respBytes, &parsed) == nil
	if resp.StatusCode >= 400 {
		detail := strings.TrimSpace(parsed.Message)
		if detail == "" {
			detail = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return fmt.Errorf("Bark 返回错误: %s", redactSecrets(detail, key, basicPass))
	}
	if hasJSON && parsed.Code != 0 && parsed.Code != 200 {
		detail := strings.TrimSpace(parsed.Message)
		if detail == "" {
			detail = fmt.Sprintf("code=%d", parsed.Code)
		}
		return fmt.Errorf("Bark 推送被拒绝: %s", redactSecrets(detail, key, basicPass))
	}
	return nil
}
