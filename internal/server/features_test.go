package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/store"
)

type featureStubCloud struct {
	cloud.Client
	rebooted  bool
	bandwidth int
	vncURL    string
}

func (f *featureStubCloud) StopInstanceWithOptions(ctx context.Context, region, instanceID, mode string, forceStop bool) error {
	return nil
}
func (f *featureStubCloud) RebootInstance(ctx context.Context, region, instanceID string, forceStop bool) error {
	f.rebooted = true
	return nil
}
func (f *featureStubCloud) ModifyBandwidth(ctx context.Context, region, instanceID, publicIPMode, eipAllocID string, bandwidth int) error {
	f.bandwidth = bandwidth
	return nil
}
func (f *featureStubCloud) DescribeInstanceVncURL(ctx context.Context, region, instanceID string) (string, error) {
	return f.vncURL, nil
}
func (f *featureStubCloud) BlockSecurityGroupEgress(ctx context.Context, region, sgID string) error {
	return nil
}
func (f *featureStubCloud) UnblockSecurityGroupEgress(ctx context.Context, region, sgID string) error {
	return nil
}
func (f *featureStubCloud) WaitEIPStatus(ctx context.Context, region, allocID, targetStatus string, timeout time.Duration) error {
	return nil
}
func (f *featureStubCloud) WaitInstanceReady(ctx context.Context, region, instanceID string, timeout time.Duration) error {
	return nil
}

func TestTrustedProxyRemoteIPAndLogoURLValidation(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := New(st, t.TempDir(), "", "tok", nil)

	// Untrusted public peer cannot spoof X-Forwarded-For
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "198.51.100.10:12345"
	req.Header.Set("X-Forwarded-For", "203.0.113.4")
	if got := srv.remoteIP(req); got != "198.51.100.10" {
		t.Fatalf("untrusted proxy spoofed IP: got %q", got)
	}

	// Trusted loopback proxy honors X-Forwarded-For
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.RemoteAddr = "127.0.0.1:12345"
	req2.Header.Set("X-Forwarded-For", "203.0.113.5, 127.0.0.1")
	if got := srv.remoteIP(req2); got != "203.0.113.5" {
		t.Fatalf("trusted proxy should honor XFF: got %q", got)
	}

	if validBrandLogoURL("javascript:alert(1)") || validBrandLogoURL("http://evil.example/x.png") || validBrandLogoURL("static/../etc/passwd") {
		t.Fatal("unsafe brand logo URLs must be rejected")
	}
	if !validBrandLogoURL("https://example.com/logo.png") || !validBrandLogoURL("index.php?action=brand_logo&v=1") || !validBrandLogoURL("") {
		t.Fatal("valid brand logo URLs should be allowed")
	}
}

func TestNewFeatureEndpointsEndToEnd(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	stub := &featureStubCloud{vncURL: "https://g.alicdn.com/aliyun/ecs-console-vnc2/index.html?x=1"}
	srv := New(st, t.TempDir(), "", "setup-tok", stub)
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	resp := postJSON(t, client, httpSrv.URL+"/index.php?action=setup", map[string]any{"admin_password": "password123", "traffic_threshold": 95}, map[string]string{"X-Setup-Token": "setup-tok"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("setup status=%d", resp.StatusCode)
	}
	csrf := resp.Header.Get("X-CSRF-Token")
	resp.Body.Close()

	_ = st.SaveGroups([]app.AccountGroup{{AccessKeyID: "LTAI-F", AccessKeySecret: "sec", RegionID: "cn-hongkong", MaxTraffic: 200, Remark: "HK"}})
	groups, _ := st.LoadGroups()
	_ = st.UpsertAccount(app.Account{
		AccessKeyID: "LTAI-F", AccessKeySecret: "sec", RegionID: "cn-hongkong",
		InstanceID: "i-feat-1", InstanceName: "hk-node", GroupKey: groups[0].GroupKey,
		MaxTraffic: 200, PublicIP: "203.0.113.1", PublicIPMode: "eip", EIPAllocationID: "eip-1",
		InstanceStatus: "Running", CloudPresence: "present",
	})
	accs, _ := st.LoadAccounts(false)
	accID := accs[0].ID

	// 1. Version info & overview charts
	resp, err = client.Get(httpSrv.URL + "/index.php?action=version_info")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("version_info failed: %v", err)
	}
	resp.Body.Close()

	resp, err = client.Get(httpSrv.URL + "/index.php?action=get_overview_charts")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("get_overview_charts failed: %v", err)
	}
	resp.Body.Close()

	// 2. Probe install script + token + report
	resp, err = client.Get(httpSrv.URL + "/probe/install.sh")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("probe install.sh failed: %v", err)
	}
	scriptBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(scriptBody), "ecs-traffic-probe") {
		t.Fatal("install.sh missing probe content")
	}

	resp = postJSON(t, client, httpSrv.URL+"/index.php?action=create_probe_token", map[string]any{"accountId": accID}, map[string]string{"X-CSRF-Token": csrf})
	var probeResp map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&probeResp)
	resp.Body.Close()
	probeData, _ := probeResp["data"].(map[string]any)
	probeToken, _ := probeData["token"].(string)
	if probeToken == "" {
		t.Fatalf("expected probe token, got %+v", probeResp)
	}

	reportResp := postJSON(t, &http.Client{}, httpSrv.URL+"/api/probe/report", map[string]any{
		"iface": "eth0", "hostname": "hk1", "source": "procfs", "tx_bytes": 5 * 1024 * 1024 * 1024, "rx_bytes": 1024, "rate_bps": 800000,
	}, map[string]string{"Authorization": "Bearer " + probeToken})
	if reportResp.StatusCode != 200 {
		body, _ := io.ReadAll(reportResp.Body)
		t.Fatalf("probe report failed: %d %s", reportResp.StatusCode, body)
	}
	reportResp.Body.Close()

	// 3. Reboot, Modify Bandwidth, VNC
	resp = postJSON(t, client, httpSrv.URL+"/index.php?action=reboot_instance", map[string]any{"accountId": accID}, map[string]string{"X-CSRF-Token": csrf})
	if resp.StatusCode != 200 || !stub.rebooted {
		t.Fatalf("reboot failed: status=%d rebooted=%v", resp.StatusCode, stub.rebooted)
	}
	resp.Body.Close()

	resp = postJSON(t, client, httpSrv.URL+"/index.php?action=modify_bandwidth", map[string]any{"accountId": accID, "bandwidth": 200}, map[string]string{"X-CSRF-Token": csrf})
	if resp.StatusCode != 200 || stub.bandwidth != 200 {
		t.Fatalf("modify_bandwidth failed: status=%d bw=%d", resp.StatusCode, stub.bandwidth)
	}
	resp.Body.Close()

	resp = postJSON(t, client, httpSrv.URL+"/index.php?action=get_vnc_url", map[string]any{"accountId": accID}, map[string]string{"X-CSRF-Token": csrf})
	var vncResp map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&vncResp)
	resp.Body.Close()
	if vncResp["url"] != stub.vncURL {
		t.Fatalf("unexpected vnc response: %+v", vncResp)
	}

	// 4. API Keys & /api/v1/summary + scope check
	resp = postJSON(t, client, httpSrv.URL+"/index.php?action=create_api_key", map[string]any{"name": "iOS", "scopes": "read"}, map[string]string{"X-CSRF-Token": csrf})
	var keyResp map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&keyResp)
	resp.Body.Close()
	apiKey, _ := keyResp["key"].(string)
	if apiKey == "" {
		t.Fatalf("expected raw api key, got %+v", keyResp)
	}

	reqV1, _ := http.NewRequest(http.MethodGet, httpSrv.URL+"/api/v1/summary", nil)
	reqV1.Header.Set("Authorization", "Bearer "+apiKey)
	respV1, err := (&http.Client{}).Do(reqV1)
	if err != nil || respV1.StatusCode != 200 {
		t.Fatalf("v1 summary failed: %v", err)
	}
	respV1.Body.Close()

	// Read-only key cannot call control endpoint
	respCtrl := postJSON(t, &http.Client{}, httpSrv.URL+"/api/v1/instances/1/action", map[string]any{"action": "stop"}, map[string]string{"Authorization": "Bearer " + apiKey})
	if respCtrl.StatusCode != http.StatusForbidden {
		t.Fatalf("read-only key should get 403 on control action, got %d", respCtrl.StatusCode)
	}
	respCtrl.Body.Close()

	// 5. Sessions list
	resp, err = client.Get(httpSrv.URL + "/index.php?action=get_sessions")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("get_sessions failed: %v", err)
	}
	var sessResp map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&sessResp)
	resp.Body.Close()
	if list, ok := sessResp["data"].([]any); !ok || len(list) != 1 {
		t.Fatalf("expected 1 active session, got %+v", sessResp)
	}
}
