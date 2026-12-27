package notify

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type wxPusherTransport func(*http.Request) (*http.Response, error)

func (f wxPusherTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWxPusherEvents(t *testing.T) {
	for _, tc := range []struct {
		title  string
		fields map[string]string
		want   string
	}{
		{"流量保护告警", map[string]string{"percentage": "96.15%", "instance_id": "private"}, "流量保护告警\n当前使用率 96.15%"},
		{"流量达到 80% 预警线", map[string]string{"percentage": "80.00%"}, "流量达到 80% 预警线\n当前使用率 80.00%"},
		{"流量保护告警", map[string]string{"percentage": "1% private"}, "流量保护告警"},
		{"每日流量摘要", map[string]string{"report_date": "2026-01-01", "data_status": "不完整"}, "每日流量摘要\n日期 2026-01-01\n数据状态 不完整"},
		{"每日流量摘要", map[string]string{"report_date": "private", "data_status": "private"}, "每日流量摘要"},
		{"实例状态变化", map[string]string{"to_status": "Stopped"}, "实例状态变化\n新状态 Stopped"},
		{"实例状态变化", map[string]string{"to_status": "private"}, "实例状态变化"},
		{"定时远程备份失败", nil, "定时远程备份失败"},
		{"private", nil, "有新事件，请查看控制台"},
	} {
		event := Event{Title: tc.title, Summary: "private", AccountID: "private", Text: "private", Fields: tc.fields}
		if got := wxPusherText(event, true); got != "【ECS 控制台】"+tc.want {
			t.Errorf("%s: %q", tc.title, got)
		}
		if got := wxPusherText(event, false); got != "【ECS 控制台】"+strings.Split(tc.want, "\n")[0] {
			t.Errorf("unexpected preview %q", got)
		}
	}
}

func TestWxPusherConfig(t *testing.T) {
	if cfg := ConfigFromSettings(nil, nil); cfg.WxPusherEnabled || cfg.WxPusherDetails {
		t.Fatal("must be opt-in")
	}
	cfg := ConfigFromSettings(map[string]string{
		"notify_wxpusher_enabled": "1", "notify_wxpusher_spt": "sealed", "notify_wxpusher_details": "true",
	}, func(s string) (string, error) {
		if s == "sealed" {
			return "SPT_example", nil
		}
		return "", nil
	})
	if !cfg.WxPusherEnabled || !cfg.WxPusherDetails || cfg.WxPusherSPT != "SPT_example" {
		t.Fatal("wrong WxPusher settings")
	}
	cfg.WxPusherSPT = ""
	if err := (Dispatcher{Config: cfg}).Dispatch(context.Background(), Event{}); err == nil || !strings.Contains(err.Error(), "WxPusher") {
		t.Fatal("missing token must not count as success")
	}
}

func TestWxPusherResponse(t *testing.T) {
	const ok = `{"code":1000,"success":true,"data":[{"code":1000}]}`
	for _, tc := range []struct {
		name     string
		status   int
		body     string
		accepted bool
	}{
		{"ok", 200, ok, true},
		{"redirect", 307, ok, false},
		{"http", 500, ok, false},
		{"request", 200, `{"code":1001,"msg":"private","data":{}}`, false},
		{"recipient", 200, `{"code":1000,"data":[{"code":1001,"status":"private"}]}`, false},
		{"requestFlag", 200, `{"code":1000,"success":false,"data":[{"code":1000}]}`, false},
		{"recipientFlag", 200, `{"code":1000,"data":[{"code":1000,"success":false}]}`, false},
		{"missing", 200, `{"code":1000}`, false},
		{"ambiguous", 200, `{"code":1000,"data":[{"code":1000},{"code":1000}]}`, false},
		{"invalid", 200, "malformed private", false},
		{"oversized", 200, ok + strings.Repeat(" ", 65536), false},
		{"transport", 0, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			transport := wxPusherTransport(func(req *http.Request) (*http.Response, error) {
				requests++
				if req.Method != "POST" || req.URL.String() != "https://wxpusher.zjiecode.com/api/send/message/simple-push" || !strings.HasPrefix(req.Header.Get("Content-Type"), "application/json") {
					t.Fatal("unexpected destination or method")
				}
				var data map[string]any
				if err := json.NewDecoder(req.Body).Decode(&data); err != nil || len(data) != 3 || data["spt"] != "SPT_example" || data["content"] != "测试" || data["contentType"] != float64(1) {
					t.Fatal("wrong payload")
				}
				if tc.status == 0 {
					return nil, errors.New("private")
				}
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Location": {"https://example.invalid/"}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			err := sendWxPusher(context.Background(), " SPT_example ", "测试", transport)
			if (err == nil) != tc.accepted || requests != 1 {
				t.Fatalf("requests=%d err=%v", requests, err)
			}
			if err != nil && (strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "SPT_example")) {
				t.Fatal("unsafe error")
			}
		})
	}
}
