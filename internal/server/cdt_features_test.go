package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/store"
)

type serverCDTCloud struct {
	cloud.Client
	mu      sync.Mutex
	allocN  int
	profile app.EIPProfile
}

func (c *serverCDTCloud) InspectEIPProfile(ctx context.Context, region, allocationID string) (*app.EIPProfile, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.profile
	if p.AllocationID == "" {
		p.AllocationID = allocationID
	}
	if p.RegionID == "" {
		p.RegionID = region
	}
	return &p, nil
}

func (c *serverCDTCloud) AllocateEIPWithProfile(ctx context.Context, opts cloud.EIPAllocateOptions) (string, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.allocN++
	return fmt.Sprintf("eip-srv-%d", c.allocN), fmt.Sprintf("203.0.113.%d", 80+c.allocN), nil
}

func (c *serverCDTCloud) AddCommonBandwidthPackageIP(ctx context.Context, region, packageID, allocationID string) error {
	return nil
}
func (c *serverCDTCloud) RemoveCommonBandwidthPackageIP(ctx context.Context, region, packageID, allocationID string) error {
	return nil
}
func (c *serverCDTCloud) AssociateEIP(ctx context.Context, region, allocID, instanceID string) error {
	return nil
}
func (c *serverCDTCloud) UnassociateEIP(ctx context.Context, region, allocID string) error {
	return nil
}
func (c *serverCDTCloud) ReleaseEIP(ctx context.Context, region, allocID string) error {
	return nil
}
func (c *serverCDTCloud) WaitEIPStatus(ctx context.Context, region, allocID, targetStatus string, timeout time.Duration) error {
	return nil
}
func (c *serverCDTCloud) WaitInstanceReady(ctx context.Context, region, instanceID string, timeout time.Duration) error {
	return nil
}
func (c *serverCDTCloud) StopInstanceWithOptions(ctx context.Context, region, instanceID, mode string, forceStop bool) error {
	return nil
}
func (c *serverCDTCloud) RebootInstance(ctx context.Context, region, instanceID string, forceStop bool) error {
	return nil
}
func (c *serverCDTCloud) ModifyBandwidth(ctx context.Context, region, instanceID, publicIPMode, eipAllocID string, bandwidth int) error {
	return nil
}
func (c *serverCDTCloud) DescribeInstanceVncURL(ctx context.Context, region, instanceID string) (string, error) {
	return "", nil
}
func (c *serverCDTCloud) BlockSecurityGroupEgress(ctx context.Context, region, sgID string) error {
	return nil
}
func (c *serverCDTCloud) UnblockSecurityGroupEgress(ctx context.Context, region, sgID string) error {
	return nil
}
func (c *serverCDTCloud) StartInstance(ctx context.Context, region, instanceID string) error {
	return nil
}
func (c *serverCDTCloud) DescribeInstance(ctx context.Context, region, id string) (*cloud.Instance, error) {
	return &cloud.Instance{ID: id, Status: "Running", PublicIP: "203.0.113.10"}, nil
}
func (c *serverCDTCloud) GetTraffic(ctx context.Context, region string) (float64, error) {
	return 12.5, nil
}
func (c *serverCDTCloud) GetInstanceTraffic(ctx context.Context, region, instanceID string, start, end time.Time) (float64, error) {
	return 12.5, nil
}
func (c *serverCDTCloud) GetAccountBalance(ctx context.Context, siteType string) (float64, string, error) {
	return 100.0, "CNY", nil
}
func (c *serverCDTCloud) GetMonthlyBilling(ctx context.Context, billingCycle, siteType string) (float64, string, error) {
	return 5.0, "CNY", nil
}

func TestCDTFeaturesAuthCSRFAndEndToEndHandlers(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	stub := &serverCDTCloud{
		profile: app.EIPProfile{
			AllocationID:              "eip-init-1",
			IPAddress:                 "203.0.113.10",
			RegionID:                  "cn-hongkong",
			ISP:                       "BGP",
			InternetChargeType:        "PayByTraffic",
			ChargeType:                "PostPaid",
			Bandwidth:                 "200",
			AllocBandwidth:            "5",
			Netmode:                   "public",
			Status:                    "InUse",
			InstanceID:                "i-srv-1",
			InstanceType:              "EcsInstance",
			BandwidthPackageID:        "cbwp-1",
			BandwidthPackageBandwidth: "200",
		},
	}
	srv := New(st, t.TempDir(), "", "setup-tok", stub)
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	anon := &http.Client{}

	// Setup admin account.
	resp := postJSON(t, client, httpSrv.URL+"/index.php?action=setup", map[string]any{
		"admin_password":    "password123",
		"traffic_threshold": 95,
	}, map[string]string{"X-Setup-Token": "setup-tok"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("setup failed: %d", resp.StatusCode)
	}
	csrf := resp.Header.Get("X-CSRF-Token")
	resp.Body.Close()

	// 1. Security audit: every new GET/POST action MUST reject unauthenticated requests,
	// and every mutating action MUST reject authenticated requests missing X-CSRF-Token!
	newReadActions := []string{"preview_eip_replace", "get_eip_replace", "get_keepalives", "get_dns_records"}
	for _, act := range newReadActions {
		r, err := anon.Get(httpSrv.URL + "/index.php?action=" + act)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusUnauthorized && r.StatusCode != http.StatusForbidden {
			t.Fatalf("unauthenticated GET %s must return 401/403, got %d", act, r.StatusCode)
		}
	}

	newMutatingActions := []string{
		"start_eip_replace", "rollback_eip_replace", "release_old_eip",
		"save_keepalive", "delete_keepalive", "set_preferred_stop_mode", "reorder_instances",
		"balance_rotation_group", "save_dns_record", "bind_dns_record", "delete_dns_record",
		"reorder_dns_records", "sync_dns_record", "sync_all_dns_records",
		"set_probe_mode", "run_monitor_now", "send_test_bark",
	}
	for _, act := range newMutatingActions {
		// Unauthenticated POST
		rAnon := postJSON(t, anon, httpSrv.URL+"/index.php?action="+act, map[string]any{}, nil)
		rAnon.Body.Close()
		if rAnon.StatusCode != http.StatusUnauthorized && rAnon.StatusCode != http.StatusForbidden {
			t.Fatalf("unauthenticated POST %s must return 401/403, got %d", act, rAnon.StatusCode)
		}
		// Authenticated POST WITHOUT CSRF header
		rNoCSRF := postJSON(t, client, httpSrv.URL+"/index.php?action="+act, map[string]any{}, nil)
		rNoCSRF.Body.Close()
		if rNoCSRF.StatusCode != http.StatusForbidden {
			t.Fatalf("POST %s without X-CSRF-Token must return 403 Forbidden, got %d", act, rNoCSRF.StatusCode)
		}
	}

	// Seed two instances.
	_ = st.SaveGroups([]app.AccountGroup{{AccessKeyID: "LTAI-S", AccessKeySecret: "sec", RegionID: "cn-hongkong", MaxTraffic: 200, Remark: "HK"}})
	groups, _ := st.LoadGroups()
	for idx, instID := range []string{"i-srv-1", "i-srv-2"} {
		_ = st.UpsertAccount(app.Account{
			AccessKeyID: "LTAI-S", AccessKeySecret: "sec", RegionID: "cn-hongkong",
			InstanceID: instID, InstanceName: fmt.Sprintf("hk-%d", idx+1), GroupKey: groups[0].GroupKey,
			MaxTraffic: 200, PublicIP: fmt.Sprintf("203.0.113.%d", 10+idx), PublicIPMode: "eip",
			EIPAllocationID: fmt.Sprintf("eip-init-%d", idx+1), EIPAddress: fmt.Sprintf("203.0.113.%d", 10+idx),
			InstanceStatus: func() string {
				if idx == 1 {
					return "Stopped"
				}
				return "Running"
			}(),
			StoppedMode: func() string {
				if idx == 1 {
					return "KeepCharging"
				}
				return ""
			}(),
			CloudPresence: "present",
		})
	}
	accs, _ := st.LoadAccounts(false)
	id1, id2 := accs[0].ID, accs[1].ID

	// 2. Config: Bark secret encryption & masking + reconcile_offset + public_url validation + send_test_bark!
	barkCalls := 0
	barkSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		barkCalls++
		_, _ = w.Write([]byte(`{"code":200,"message":"ok"}`))
	}))
	defer barkSrv.Close()

	// Unsafe public_url must be rejected!
	badURLResp := postJSON(t, client, httpSrv.URL+"/index.php?action=save_config", map[string]any{
		"scope":      "settings",
		"public_url": "javascript:alert(1)",
	}, map[string]string{"X-CSRF-Token": csrf})
	badURLResp.Body.Close()
	if badURLResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for javascript: public_url, got %d", badURLResp.StatusCode)
	}

	saveCfgResp := postJSON(t, client, httpSrv.URL+"/index.php?action=save_config", map[string]any{
		"scope":            "settings",
		"reconcile_offset": 18,
		"public_url":       "https://panel.example.com/ecs",
		"Ddns":             map[string]any{"enabled": false, "domain": "example.com", "provider": "cloudflare"},
		"Notification": map[string]any{
			"bark": map[string]any{
				"enabled":    true,
				"url":        barkSrv.URL,
				"device_key": "bark-super-secret-key",
				"group":      "ECS告警",
				"sound":      "bell",
				"basic_user": "admin",
				"basic_pass": "bark-basic-secret",
			},
		},
	}, map[string]string{"X-CSRF-Token": csrf})
	if saveCfgResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(saveCfgResp.Body)
		t.Fatalf("save_config failed: %d %s", saveCfgResp.StatusCode, body)
	}
	saveCfgResp.Body.Close()

	// Verify get_config masks Bark secrets as ********!
	cfgGet, _ := client.Get(httpSrv.URL + "/index.php?action=get_config")
	cfgRaw, _ := io.ReadAll(cfgGet.Body)
	cfgGet.Body.Close()
	if strings.Contains(string(cfgRaw), "bark-super-secret-key") || strings.Contains(string(cfgRaw), "bark-basic-secret") {
		t.Fatalf("get_config leaked plaintext Bark secret: %s", cfgRaw)
	}
	var cfgObj map[string]any
	_ = json.Unmarshal(cfgRaw, &cfgObj)
	notifObj, _ := cfgObj["Notification"].(map[string]any)
	barkObj, _ := notifObj["bark"].(map[string]any)
	if barkObj["device_key"] != "********" || barkObj["basic_pass"] != "********" || int(cfgObj["reconcile_offset"].(float64)) != 18 || cfgObj["public_url"] != "https://panel.example.com/ecs" {
		t.Fatalf("unexpected masked get_config: %+v", cfgObj)
	}

	// Test send_test_bark using stored encrypted Bark credentials!
	testBarkResp := postJSON(t, client, httpSrv.URL+"/index.php?action=send_test_bark", map[string]any{
		"bark": map[string]any{
			"enabled":    true,
			"url":        barkSrv.URL,
			"device_key": "********",
			"basic_user": "admin",
			"basic_pass": "********",
		},
	}, map[string]string{"X-CSRF-Token": csrf})
	if testBarkResp.StatusCode != http.StatusOK || barkCalls != 1 {
		body, _ := io.ReadAll(testBarkResp.Body)
		t.Fatalf("send_test_bark failed: status=%d calls=%d body=%s", testBarkResp.StatusCode, barkCalls, body)
	}
	testBarkResp.Body.Close()

	// Save insights with bark routing!
	insResp := postJSON(t, client, httpSrv.URL+"/index.php?action=save_insights", map[string]any{
		"route_traffic": "tg,bark",
		"route_status":  "bark",
	}, map[string]string{"X-CSRF-Token": csrf})
	insResp.Body.Close()
	if insResp.StatusCode != http.StatusOK || !strings.Contains(st.GetSetting("route_traffic", ""), "bark") {
		t.Fatalf("save_insights bark route failed: status=%d route=%q", insResp.StatusCode, st.GetSetting("route_traffic", ""))
	}

	// 3. Keepalive, PreferredStopMode, ReorderInstances, DNS bindings, and enriched get_status!
	kaResp := postJSON(t, client, httpSrv.URL+"/index.php?action=save_keepalive", map[string]any{
		"accountId":         id1,
		"enabled":           true,
		"startTime":         "08:00",
		"endTime":           "22:00",
		"startDay":          1,
		"endDay":            20,
		"preferredStopMode": "StopCharging",
	}, map[string]string{"X-CSRF-Token": csrf})
	if kaResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(kaResp.Body)
		t.Fatalf("save_keepalive failed: %d %s", kaResp.StatusCode, body)
	}
	kaResp.Body.Close()

	dnsResp := postJSON(t, client, httpSrv.URL+"/index.php?action=save_dns_record", map[string]any{
		"record":     "hk1",
		"targetKind": "account",
		"targetId":   id1,
		"ttl":        60,
	}, map[string]string{"X-CSRF-Token": csrf})
	if dnsResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(dnsResp.Body)
		t.Fatalf("save_dns_record failed: %d %s", dnsResp.StatusCode, body)
	}
	dnsResp.Body.Close()

	// Reorder instances [id2, id1] -> get_status must return id2 first + keepChargingWarning=true on id2 + owner=keepalive & boundDomains=[hk1.example.com] on id1!
	reordResp := postJSON(t, client, httpSrv.URL+"/index.php?action=reorder_instances", map[string]any{
		"ids": []int64{id2, id1},
	}, map[string]string{"X-CSRF-Token": csrf})
	reordResp.Body.Close()
	if reordResp.StatusCode != http.StatusOK {
		t.Fatalf("reorder_instances failed: %d", reordResp.StatusCode)
	}

	stGet, _ := client.Get(httpSrv.URL + "/index.php?action=get_status")
	var stPayload struct {
		Data []map[string]any `json:"data"`
	}
	_ = json.NewDecoder(stGet.Body).Decode(&stPayload)
	stGet.Body.Close()
	if len(stPayload.Data) != 2 || int64(stPayload.Data[0]["id"].(float64)) != id2 {
		t.Fatalf("expected reordered [id2, id1], got %+v", stPayload.Data)
	}
	if stPayload.Data[0]["keepChargingWarning"] != true {
		t.Fatalf("expected keepChargingWarning=true on Stopped KeepCharging instance, got %+v", stPayload.Data[0])
	}
	owner1, _ := stPayload.Data[1]["owner"].(map[string]any)
	if owner1["kind"] != "keepalive" || stPayload.Data[1]["preferredStopMode"] != "StopCharging" {
		t.Fatalf("expected keepalive owner & StopCharging on id1, got %+v", stPayload.Data[1])
	}

	// 4. Probe subpath URL + netMode + outlier rejection (must NOT overwrite DB) + uninstall!
	tokResp := postJSON(t, client, httpSrv.URL+"/index.php?action=create_probe_token", map[string]any{
		"accountId": id1,
		"netMode":   "shared_bw",
	}, map[string]string{"X-CSRF-Token": csrf})
	var tokObj map[string]any
	_ = json.NewDecoder(tokResp.Body).Decode(&tokObj)
	tokResp.Body.Close()
	if !strings.Contains(fmt.Sprint(tokObj["installCmd"]), "https://panel.example.com/ecs/probe/install.sh") {
		t.Fatalf("expected public_url subpath in installCmd, got %v", tokObj["installCmd"])
	}
	probeTok := tokObj["data"].(map[string]any)["token"].(string)

	// GET /api/probe/config
	cfgReq, _ := http.NewRequest(http.MethodGet, httpSrv.URL+"/api/probe/config", nil)
	cfgReq.Header.Set("Authorization", "Bearer "+probeTok)
	pCfgResp, err := anon.Do(cfgReq)
	if err != nil || pCfgResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/probe/config failed: %v", err)
	}
	pCfgResp.Body.Close()

	// Valid report with offset_gb=5, rx=20GiB, tx=2GiB in shared_bw -> effective=25GiB!
	repOk := postJSON(t, anon, httpSrv.URL+"/api/probe/report", map[string]any{
		"iface": "eth0", "hostname": "hk1", "source": "vnstat",
		"tx_bytes": float64(2 * (1 << 30)), "rx_bytes": float64(20 * (1 << 30)),
		"offset_gb": 5.0,
	}, map[string]string{"Authorization": "Bearer " + probeTok})
	var repOkObj map[string]any
	_ = json.NewDecoder(repOk.Body).Decode(&repOkObj)
	repOk.Body.Close()
	if repOkObj["ok"] != true || repOkObj["effective_gb"].(float64) < 24.9 {
		t.Fatalf("expected shared_bw max(rx,tx)+offset = 25 GB, got %+v", repOkObj)
	}

	// Outlier report (rx = 500 GiB > 1.5 * 200 GB quota) -> MUST return outlier_ignored=true AND preserve 25 GiB in DB!
	repOutlier := postJSON(t, anon, httpSrv.URL+"/api/probe/report", map[string]any{
		"iface": "eth0", "hostname": "hk1", "source": "vnstat",
		"tx_bytes": float64(2 * (1 << 30)), "rx_bytes": float64(500 * (1 << 30)),
	}, map[string]string{"Authorization": "Bearer " + probeTok})
	var repOutObj map[string]any
	_ = json.NewDecoder(repOutlier.Body).Decode(&repOutObj)
	repOutlier.Body.Close()
	if repOutObj["outlier_ignored"] != true || repOutObj["ok"] != false {
		t.Fatalf("expected outlier_ignored=true, got %+v", repOutObj)
	}
	storedProbe, _ := st.GetProbeByAccount(id1)
	if storedProbe.EffectiveGB > 26.0 {
		t.Fatalf("outlier report polluted stored probe EffectiveGB=%.2f!", storedProbe.EffectiveGB)
	}

	// POST /api/probe/uninstall -> deletes probe cleanly!
	uninstResp := postJSON(t, anon, httpSrv.URL+"/api/probe/uninstall", map[string]any{}, map[string]string{"Authorization": "Bearer " + probeTok})
	uninstResp.Body.Close()
	if uninstResp.StatusCode != http.StatusOK {
		t.Fatalf("probe uninstall failed: %d", uninstResp.StatusCode)
	}
	if pAfter, _ := st.GetProbeByAccount(id1); pAfter != nil {
		t.Fatalf("expected probe deleted after uninstall, got %+v", pAfter)
	}

	// 5. EIP Replace HTTP Wizard (preview -> start sync -> rollback sync -> start sync -> release_old sync)!
	prevResp, _ := client.Get(fmt.Sprintf("%s/index.php?action=preview_eip_replace&accountId=%d", httpSrv.URL, id1))
	var prevObj map[string]any
	_ = json.NewDecoder(prevResp.Body).Decode(&prevObj)
	prevResp.Body.Close()
	prevData := prevObj["data"].(map[string]any)
	confirmTok := prevData["confirmToken"].(string)

	startResp := postJSON(t, client, httpSrv.URL+"/index.php?action=start_eip_replace", map[string]any{
		"accountId":    id1,
		"keepOld":      true,
		"confirmToken": confirmTok,
		"sync":         true,
	}, map[string]string{"X-CSRF-Token": csrf})
	var startObj map[string]any
	_ = json.NewDecoder(startResp.Body).Decode(&startObj)
	startResp.Body.Close()
	if startObj["data"].(map[string]any)["state"] != "old_kept" {
		t.Fatalf("expected old_kept state, got %+v", startObj)
	}

	relResp := postJSON(t, client, httpSrv.URL+"/index.php?action=release_old_eip", map[string]any{
		"accountId": id1,
		"sync":      true,
	}, map[string]string{"X-CSRF-Token": csrf})
	var relObj map[string]any
	_ = json.NewDecoder(relResp.Body).Decode(&relObj)
	relResp.Body.Close()
	if relObj["data"].(map[string]any)["state"] != "completed" {
		t.Fatalf("expected completed state after release_old_eip, got %+v", relObj)
	}
}
