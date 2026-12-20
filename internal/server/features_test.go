package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/store"
)

type losslessFakeCloud struct {
	cloud.Client
	profile     *app.EIPProfile
	allocCount  int
	addedCBWP   []string
	removedCBWP []string
	associated  []string
	released    []string
}

func (f *losslessFakeCloud) InspectEIPProfile(context.Context, string, string) (*app.EIPProfile, error) {
	return f.profile, nil
}
func (f *losslessFakeCloud) AllocateEIPWithProfile(_ context.Context, opts cloud.EIPAllocateOptions) (string, string, error) {
	f.allocCount++
	if f.allocCount == 1 {
		return "eip-new-1", "47.242.88.2", nil
	}
	return "eip-new-2", "47.242.88.3", nil
}
func (f *losslessFakeCloud) AddCommonBandwidthPackageIP(_ context.Context, _ string, pkgID, allocID string) error {
	f.addedCBWP = append(f.addedCBWP, pkgID+":"+allocID)
	return nil
}
func (f *losslessFakeCloud) RemoveCommonBandwidthPackageIP(_ context.Context, _ string, pkgID, allocID string) error {
	f.removedCBWP = append(f.removedCBWP, pkgID+":"+allocID)
	return nil
}
func (f *losslessFakeCloud) AssociateEIP(_ context.Context, _ string, allocID, _ string) error {
	f.associated = append(f.associated, allocID)
	return nil
}
func (f *losslessFakeCloud) UnassociateEIP(context.Context, string, string) error { return nil }
func (f *losslessFakeCloud) ReleaseEIP(_ context.Context, _ string, allocID string) error {
	f.released = append(f.released, allocID)
	return nil
}
func (f *losslessFakeCloud) DescribeRegions(context.Context) ([]map[string]any, error) { return nil, nil }
func (f *losslessFakeCloud) DescribeZones(context.Context, string) ([]map[string]any, error) {
	return nil, nil
}
func (f *losslessFakeCloud) DescribeInstances(context.Context, string) ([]cloud.Instance, error) {
	return nil, nil
}
func (f *losslessFakeCloud) DescribeInstance(context.Context, string, string) (*cloud.Instance, error) {
	return &cloud.Instance{Status: "Running"}, nil
}
func (f *losslessFakeCloud) StartInstance(context.Context, string, string) error { return nil }
func (f *losslessFakeCloud) StopInstance(context.Context, string, string, string) error { return nil }
func (f *losslessFakeCloud) DeleteInstance(context.Context, string, string) error { return nil }
func (f *losslessFakeCloud) RunInstances(context.Context, cloud.RunRequest) (cloud.RunResult, error) {
	return cloud.RunResult{}, nil
}
func (f *losslessFakeCloud) AllocateEIP(context.Context, string) (string, string, error) {
	return "", "", nil
}
func (f *losslessFakeCloud) PrepareNetwork(context.Context, string, string, string, string) (string, string, string, error) {
	return "", "", "", nil
}
func (f *losslessFakeCloud) CleanupNetwork(context.Context, string, string, string, string) error {
	return nil
}
func (f *losslessFakeCloud) GetTraffic(context.Context, string) (float64, error) { return 0, nil }
func (f *losslessFakeCloud) GetOutboundTrafficDelta(context.Context, string, string, string, int64, int64) (float64, int64, int, string, error) {
	return 0, 0, 0, "", nil
}
func (f *losslessFakeCloud) GetBilling(context.Context, string, string, string) (float64, float64, string, error) {
	return 0, 0, "", nil
}

func loginTestServer(t *testing.T, st *store.Store, client cloud.Client) (*httptest.Server, *http.Client, string) {
	t.Helper()
	if err := st.SetAdminPassword("admin1234"); err != nil {
		t.Fatal(err)
	}
	srv := New(st, t.TempDir(), "", "setup-token", client)
	hs := httptest.NewServer(srv.Handler())
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar}
	resp, err := hc.Post(hs.URL+"/index.php?action=login", "application/json", bytes.NewBufferString(`{"password":"admin1234"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	csrf := resp.Header.Get("X-CSRF-Token")
	if csrf == "" {
		t.Fatal("missing csrf token")
	}
	return hs, hc, csrf
}

func postAuthedJSON(t *testing.T, hc *http.Client, url, csrf string, payload any) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestLosslessEIPSwapKeepOldAndRollback(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	_ = st.UpsertAccount(app.Account{
		AccessKeyID:       "ak",
		AccessKeySecret:   "sk",
		RegionID:          "cn-hongkong",
		GroupKey:          "g1",
		InstanceID:        "i-1",
		InstanceStatus:    "Running",
		MaxTraffic:        200,
		PublicIPMode:      "eip",
		EIPAllocationID:   "eip-old",
		EIPAddress:        "47.242.88.1",
		PublicIP:          "47.242.88.1",
		EIPManaged:        true,
		InternetBandwidth: 200,
	})

	fc := &losslessFakeCloud{
		profile: &app.EIPProfile{
			AllocationID:       "eip-old",
			IPAddress:          "47.242.88.1",
			RegionID:           "cn-hongkong",
			ISP:                "BGP",
			Bandwidth:          200,
			BandwidthPackageID: "cbwp-1",
		},
	}
	hs, hc, csrf := loginTestServer(t, st, fc)
	defer hs.Close()

	code, body := postAuthedJSON(t, hc, hs.URL+"/index.php?action=replace_instance_ip", csrf, map[string]any{
		"accountId": 1,
		"keepOld":   true,
	})
	if code != 200 || body["success"] != true {
		t.Fatalf("replace_instance_ip code=%d body=%#v", code, body)
	}
	if len(fc.released) != 0 || len(fc.addedCBWP) != 1 || fc.addedCBWP[0] != "cbwp-1:eip-new-1" {
		t.Fatalf("expected old EIP kept & new EIP added to CBWP: released=%v added=%v", fc.released, fc.addedCBWP)
	}

	code, body = postAuthedJSON(t, hc, hs.URL+"/index.php?action=rollback_eip_swap", csrf, map[string]any{"accountId": 1})
	if code != 200 || body["success"] != true {
		t.Fatalf("rollback_eip_swap code=%d body=%#v", code, body)
	}
	if len(fc.released) != 1 || fc.released[0] != "eip-new-1" {
		t.Fatalf("expected new EIP released after rollback, got %v", fc.released)
	}
	acc, err := st.Account(1, false)
	if err != nil || acc.PublicIP != "47.242.88.1" || acc.EIPAllocationID != "eip-old" {
		t.Fatalf("expected account reverted to old EIP, got %+v err=%v", acc, err)
	}
}

func TestAPIKeysAndWidgetSummaryEndpoint(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_ = st.UpsertAccount(app.Account{
		AccessKeyID:    "ak",
		RegionID:       "cn-hongkong",
		GroupKey:       "g1",
		InstanceID:     "i-w1",
		InstanceStatus: "Running",
		MaxTraffic:     200,
		TrafficUsed:    50,
		PublicIP:       "47.242.99.1",
	})

	hs, hc, csrf := loginTestServer(t, st, nil)
	defer hs.Close()

	code, res := postAuthedJSON(t, hc, hs.URL+"/index.php?action=create_api_key", csrf, map[string]any{"name": "widget-1"})
	if code != 200 || res["success"] != true {
		t.Fatalf("create_api_key code=%d res=%#v", code, res)
	}
	token, _ := res["token"].(string)
	if token == "" {
		t.Fatal("missing generated api key token")
	}

	// Unauthenticated request fails.
	unauthResp, err := http.Get(hs.URL + "/api/v1/widget/summary")
	if err != nil {
		t.Fatal(err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without key, got %d", unauthResp.StatusCode)
	}

	// Valid X-API-Key returns sanitized summary without IP unless requested.
	req, _ := http.NewRequest(http.MethodGet, hs.URL+"/api/v1/widget/summary", nil)
	req.Header.Set("X-API-Key", token)
	widgetResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer widgetResp.Body.Close()
	if widgetResp.StatusCode != http.StatusOK {
		t.Fatalf("widget status=%d", widgetResp.StatusCode)
	}
	var payload map[string]any
	_ = json.NewDecoder(widgetResp.Body).Decode(&payload)
	instances := payload["instances"].([]any)
	first := instances[0].(map[string]any)
	if _, hasIP := first["publicIp"]; hasIP {
		t.Fatal("publicIp must be omitted by default")
	}
}

func TestRunWindowAndDNSBindingsAndTrafficWarningsValidation(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_ = st.UpsertAccount(app.Account{AccessKeyID: "ak", RegionID: "cn-hk", GroupKey: "g1", InstanceID: "i-1"})
	hs, hc, csrf := loginTestServer(t, st, nil)
	defer hs.Close()

	code, _ := postAuthedJSON(t, hc, hs.URL+"/index.php?action=save_config", csrf, map[string]any{
		"save_scope":        "settings",
		"traffic_threshold": 90,
		"traffic_warnings":  "60,92",
	})
	if code != 400 {
		t.Fatalf("expected invalid traffic_warnings >= threshold to return 400, got %d", code)
	}

	code, _ = postAuthedJSON(t, hc, hs.URL+"/index.php?action=save_instance_window", csrf, map[string]any{
		"accountId":  1,
		"enabled":    true,
		"dailyStart": "20:00",
		"dailyEnd":   "06:00",
		"monthDays":  "1-15,31",
	})
	if code != 200 {
		t.Fatalf("save_instance_window failed with %d", code)
	}

	code, bindRes := postAuthedJSON(t, hc, hs.URL+"/index.php?action=save_dns_binding", csrf, map[string]any{
		"accountId": 1,
		"hostname":  "@",
	})
	if code != 200 || bindRes["success"] != true {
		t.Fatalf("save_dns_binding code=%d res=%#v", code, bindRes)
	}
}

func TestStatusFreshnessAndPoolHistoryEndpoint(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now()
	oldest := now.Add(-15 * time.Minute).Unix()
	newer := now.Add(-2 * time.Minute).Unix()

	_ = st.UpsertAccount(app.Account{
		AccessKeyID:    "ak-1",
		RegionID:       "cn-hongkong",
		GroupKey:       "pool-a",
		InstanceID:     "i-pa1",
		InstanceStatus: "Stopped",
		StoppedMode:    "StopCharging",
		UpdatedAt:      oldest,
		MaxTraffic:     200,
		TrafficUsed:    80,
	})
	_ = st.UpsertAccount(app.Account{
		AccessKeyID:    "ak-2",
		RegionID:       "ap-southeast-1",
		GroupKey:       "pool-b",
		InstanceID:     "i-pb1",
		InstanceStatus: "Running",
		UpdatedAt:      newer,
		MaxTraffic:     200,
		TrafficUsed:    40,
	})
	_ = st.AddTrafficHistory(1, 70, now.AddDate(0, 0, -1))
	_ = st.AddTrafficHistory(1, 80, now)
	_ = st.AddTrafficHistory(2, 35, now.AddDate(0, 0, -1))
	_ = st.AddTrafficHistory(2, 40, now)

	hs, hc, _ := loginTestServer(t, st, nil)
	defer hs.Close()

	resp, err := hc.Get(hs.URL + "/index.php?action=get_status")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var statusBody map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&statusBody); err != nil {
		t.Fatal(err)
	}
	if int64(statusBody["oldest_sample_at"].(float64)) != oldest {
		t.Fatalf("expected oldest_sample_at=%d, got %v", oldest, statusBody["oldest_sample_at"])
	}
	rows := statusBody["data"].([]any)
	var first map[string]any
	for _, raw := range rows {
		m := raw.(map[string]any)
		if m["instanceId"] == "i-pa1" {
			first = m
			break
		}
	}
	if first == nil || first["stoppedMode"] != "StopCharging" || int64(first["updatedAt"].(float64)) != oldest {
		t.Fatalf("expected i-pa1 stoppedMode=StopCharging and updatedAt=%d, got %#v", oldest, first)
	}

	// Aggregated history across all pools.
	hResp, err := hc.Get(hs.URL + "/index.php?action=get_history")
	if err != nil {
		t.Fatal(err)
	}
	defer hResp.Body.Close()
	var hBody map[string]any
	if err := json.NewDecoder(hResp.Body).Decode(&hBody); err != nil {
		t.Fatal(err)
	}
	hData := hBody["data"].(map[string]any)
	if hData["today_has_data"] != true || hData["today_outbound"].(float64) != 15 {
		t.Fatalf("expected aggregated today_outbound=15, got %#v", hData)
	}
	if len(hData["history_7d"].([]any)) != 2 {
		t.Fatalf("expected 2 points in history_7d, got %#v", hData["history_7d"])
	}

	// Filtered history for pool-a only.
	pResp, err := hc.Get(hs.URL + "/index.php?action=get_history&groupKey=pool-a")
	if err != nil {
		t.Fatal(err)
	}
	defer pResp.Body.Close()
	var pBody map[string]any
	if err := json.NewDecoder(pResp.Body).Decode(&pBody); err != nil {
		t.Fatal(err)
	}
	pData := pBody["data"].(map[string]any)
	if pData["today_outbound"].(float64) != 10 {
		t.Fatalf("expected pool-a today_outbound=10, got %#v", pData)
	}
}
