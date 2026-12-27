package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var (
	wxPusherToken   = regexp.MustCompile(`^SPT_[A-Za-z0-9_-]{1,508}$`)
	wxPusherWarning = regexp.MustCompile(`^流量达到 [0-9]{1,3}% 预警线$`)
	wxPusherUsage   = regexp.MustCompile(`^[0-9]{1,9}(\.[0-9]{1,2})?%$`)
)

func ValidWxPusherSPT(spt string) bool {
	return wxPusherToken.MatchString(strings.TrimSpace(spt))
}

// Text and Summary may include account labels, access key IDs or raw errors.
// Select only known event names and bounded, structured status fields.
func wxPusherText(event Event, details bool) string {
	title := event.Title
	switch title {
	case "流量保护告警", "实例状态变化", "每日流量摘要", "定时远程备份失败",
		"已解除实例软熔断", "实例控制指令已提交", "实例释放已提交", "实例已释放",
		"公网 IP 已更换", "公网 IP 已变化", "ECS 创建成功", "阿里云凭据异常",
		"阿里云接口访问受限", "WxPusher 测试通知":
	default:
		if !wxPusherWarning.MatchString(title) {
			title = "有新事件，请查看控制台"
		}
	}
	text := "【ECS 控制台】" + title
	if !details {
		return text
	}
	fields := event.Fields
	switch title {
	case "每日流量摘要":
		if date, err := time.Parse("2006-01-02", fields["report_date"]); err == nil {
			text += "\n日期 " + date.Format("2006-01-02")
		}
		if status := fields["data_status"]; status == "完整" || status == "不完整" {
			text += "\n数据状态 " + status
		}
	case "实例状态变化":
		switch status := fields["to_status"]; status {
		case "Running", "Stopped", "Starting", "Stopping", "Pending":
			text += "\n新状态 " + status
		}
	default:
		if usage := fields["percentage"]; (title == "流量保护告警" || wxPusherWarning.MatchString(title)) && wxPusherUsage.MatchString(usage) {
			text += "\n当前使用率 " + usage
		}
	}
	return text
}

func SendWxPusher(ctx context.Context, spt string, event Event, details bool) error {
	return sendWxPusher(ctx, spt, wxPusherText(event, details), nil)
}

func sendWxPusher(ctx context.Context, spt, text string, transport http.RoundTripper) error {
	if !ValidWxPusherSPT(spt) {
		return errors.New("请填写有效的 WxPusher 个人推送令牌（SPT）")
	}
	body, err := json.Marshal(map[string]any{"spt": strings.TrimSpace(spt), "content": text, "contentType": 1})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://wxpusher.zjiecode.com/api/send/message/simple-push", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	client := &http.Client{
		Timeout:       8 * time.Second,
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("请求失败，请检查网络或超时设置")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	const limit = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(raw) > limit {
		return errors.New("无法读取响应")
	}
	type result struct {
		Code    int   `json:"code"`
		Success *bool `json:"success"`
	}
	var response struct {
		result
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &response) != nil {
		return errors.New("响应格式异常")
	}
	if response.Code != 1000 || (response.Success != nil && !*response.Success) {
		return fmt.Errorf("请求未受理（代码 %d）", response.Code)
	}
	var recipients []result
	if json.Unmarshal(response.Data, &recipients) != nil || len(recipients) != 1 {
		return errors.New("未确认单个收件结果")
	}
	target := recipients[0]
	if target.Code != 1000 || (target.Success != nil && !*target.Success) {
		return fmt.Errorf("个人推送未受理（代码 %d）", target.Code)
	}
	return nil
}
