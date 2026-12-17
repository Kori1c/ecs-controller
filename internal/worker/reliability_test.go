package worker

import (
	"context"
	"errors"
	"fmt"
	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/notify"
	"github.com/Kori1c/ecs-controller/internal/store"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fleet(t *testing.T) (*store.Store, []app.Account) {
	t.Helper()
	s, e := store.Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	groups := []app.AccountGroup{}
	for i, region := range []string{"cn-hongkong", "ap-southeast-1"} {
		key := fmt.Sprint("g", i)
		ak := fmt.Sprint("ak", i)
		s.SetSetting("owner_"+store.Fingerprint(ak), "same-owner")
		groups = append(groups, app.AccountGroup{GroupKey: key, AccessKeyID: ak, RegionID: region, MaxTraffic: float64(200 + i*10)})
		if e = s.UpsertAccount(app.Account{GroupKey: key, AccessKeyID: ak, RegionID: region, InstanceID: fmt.Sprint("i-", i), InstanceStatus: "Running", PublicIP: fmt.Sprint("192.0.2.", 10+i), MaxTraffic: float64(200 + i*10)}); e != nil {
			t.Fatal(e)
		}
	}
	if e = s.SaveGroups(groups); e != nil {
		t.Fatal(e)
	}
	a, e := s.LoadAccounts(false)
	if e != nil || len(a) != 2 {
		t.Fatal("missing fixtures", e)
	}
	return s, a
}
func TestPoolProbeConfirmationAndPassiveControls(t *testing.T) {
	s, aa := fleet(t)
	now := time.Now()
	c := &fakeCloud{cdtTraffic: 191}
	w := &Worker{Store: s, Cloud: c}
	for i, a := range aa {
		if _, e := s.EnsureProbe(a.ID, a.InstanceID, false); e != nil {
			t.Fatal(e)
		}
		if _, e := s.RecordProbeReport(a.ID, "", "eth", "demo", "procfs", float64(100-9*i)*(1<<30), 0, 0, now); e != nil {
			t.Fatal(e)
		}
	}
	total, peers, e := s.ProbePool(aa[0])
	if e != nil || total != 191 || len(peers) != 2 || s.PoolLimit(aa[1]) != 200 {
		t.Fatal(total, len(peers), e)
	}
	s.SetSetting("dry_run", "1")
	for _, a := range peers {
		if err := w.ApplyImmediateProtection(t.Context(), c, &a, 100, 95, "stop_and_notify", "KeepCharging"); err != nil {
			t.Fatal(err)
		}
	}
	if c.stopped != 0 {
		t.Fatal("dry-run stopped an instance")
	}
	s.SetSetting("dry_run", "0")
	s.SetSetting(fmt.Sprint("paused_", aa[1].ID), "-1")
	for _, a := range peers {
		w.ApplyImmediateProtection(t.Context(), c, &a, 100, 95, "stop_and_notify", "KeepCharging")
	}
	if app.BillingNow(now).Day() != 1 && c.stopped != 1 {
		t.Fatal("shared threshold must protect only the non-maintenance member", c.stopped)
	}
}
func TestMaintenanceScheduleAndRotationConflict(t *testing.T) {
	s, aa := fleet(t)
	a := aa[0]
	w := &Worker{Store: s}
	cli := &fakeCloud{}
	a.InstanceStatus = "Stopped"
	a.ScheduleEnabled = true
	a.ScheduleStartEnabled = true
	a.StartTime = "00:00"
	a.StartCron = "* * * * *"
	a.AutoStartBlocked = true
	for _, mode := range []string{"daily", "windows", "cron"} {
		a.ScheduleMode = mode
		w.runSchedule(t.Context(), cli, &a, time.Now(), "KeepCharging")
	}
	if cli.started != 0 {
		t.Fatal("manual lock ignored")
	}
	s.SetAutoStartBlocked(a.ID, true)
	s.SaveObservation(aa[0])
	if !s.StopBlocked(a.ID) {
		t.Fatal("old observation lifted manual stop")
	}
	rg := app.RotationGroup{Name: "shift", Enabled: true, Mode: "shift", DomainRecord: "hk", Members: []app.RotationMember{{AccountID: a.ID}}}
	if _, err := s.SaveRotationGroup(rg); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveRotationGroup(rg); err == nil {
		t.Fatal("duplicate owner")
	}
	rg.Members[0].AccountID = aa[1].ID
	if _, err := s.SaveRotationGroup(rg); err == nil {
		t.Fatal("duplicate DNS")
	}
	if e := probeService(t.Context(), "127.0.0.1", 80); e == nil {
		t.Fatal("local endpoint allowed")
	}
}
func TestRebuildHandoffAndJobIsolation(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			s, aa := fleet(t)
			a := aa[0]
			hours := make([]int64, 24)
			hours[0] = a.ID
			rg, err := s.SaveRotationGroup(app.RotationGroup{Name: "shift", Enabled: true, Mode: "shift", Members: []app.RotationMember{{AccountID: a.ID}}, Plan: app.RotationPlan{Hours: hours}})
			if err != nil {
				t.Fatal(err)
			}
			s.UpdateRotationActive(rg.ID, a.ID, "", time.Now())
			tpl, err := s.SaveSpotTemplate(app.SpotTemplate{AccountID: a.ID, GroupKey: a.GroupKey, InstanceID: a.InstanceID, Enabled: true, ImageID: "img", ZoneID: "z", InstanceType: "small", RegionID: a.RegionID, PublicIPMode: "eip"})
			if err != nil {
				t.Fatal(err)
			}
			s.EnqueueJob("other", "rebuild_spot", fmt.Sprint(a.ID), nil)
			s.AddTrafficHistory(a.ID, 3, time.Now())
			if removed, err := s.PurgeCloudMissing(a.AccessKeyID, a.RegionID, a.InstanceID); err != nil || !removed {
				t.Fatal(err)
			}
			var n int
			s.DB.QueryRow("SELECT COUNT(*) FROM jobs WHERE job_id='other'").Scan(&n)
			if n != 1 {
				t.Fatal("unrelated task lost")
			}
			s.DB.QueryRow("SELECT COUNT(*) FROM history_days WHERE archived=1 AND total=3").Scan(&n)
			if n != 1 {
				t.Fatal("archive missing")
			}
			c := &fakeCloud{}
			if fail {
				c.assocErr = errors.New("simulated")
			}
			w := Worker{Store: s, Cloud: c}
			err = w.rebuildSpot(t.Context(), &store.Job{JobID: "test", Payload: fmt.Sprintf(`{"templateId":%d}`, tpl.ID)})
			if fail {
				if err == nil {
					t.Fatal("false rebuild success")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			restored, _ := s.GetRotationGroup(rg.ID)
			if len(restored.Members) != 1 || restored.Members[0].AccountID == a.ID || restored.Members[0].InstanceID != "i-created" || restored.Plan.Hours[0] != restored.Members[0].AccountID || restored.ActiveAccountID != restored.Members[0].AccountID {
				t.Fatalf("bad membership: %+v", restored)
			}
		})
	}
}
func TestPersistentDeliveryWithRecovery(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(503)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.SetSettings(map[string]string{"notify_wh_enabled": "1", "notify_wh_url": srv.URL, "traffic_warnings": "80"})
	w := Worker{Store: s}
	w.checkWarnings(t.Context(), app.Account{GroupKey: "g", InstanceID: "i-demo", MaxTraffic: 200}, time.Now(), 81, 95)
	var payload string
	var state int
	if e := s.DB.QueryRow("SELECT payload,done FROM deliveries").Scan(&payload, &state); e != nil || !strings.HasPrefix(payload, "ENC1") || state != 0 {
		t.Fatal("event not queued", e)
	}
	s.Close()
	s, err = store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w.Store = s
	s.DB.Exec("UPDATE deliveries SET next_at=0")
	cfg := notify.ConfigFromSettings(s.Settings(), s.OpenSecret)
	for range 2 {
		w.flush(context.Background(), "", targets(cfg, ""))
	}
	if calls.Load() != 2 {
		t.Fatal("retry missing or duplicated")
	}
	s.SetSetting("route_traffic", "off")
	w.Dispatch(t.Context(), notify.Event{Title: "流量"})
	if calls.Load() != 2 {
		t.Fatal("route not respected")
	}
}
func TestDetectionAndBilling(t *testing.T) {
	s, aa := fleet(t)
	w := Worker{Store: s}
	a := aa[0]
	s.SetSetting("burst_mbps", "10")
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, app.BeijingLocation)
	for i := 0; i < 3; i++ {
		at := now.Add(time.Duration(i) * time.Minute)
		w.inspectNetwork(t.Context(), &fakeCloud{}, a, cloud.Instance{Reclaim: true}, at)
		w.recordSample(t.Context(), a, float64(i), at)
	}
	o := s.Observation(a.ID)
	if !o.Burst || !o.Reclaim || o.Runtime != 120 {
		t.Fatalf("%+v", o)
	}
	w.recordSample(t.Context(), a, 2, now.Add(3*time.Minute))
	if s.Observation(a.ID).Burst {
		t.Fatal("burst failed to clear")
	}
	if err := w.SaveCostDay(t.Context(), "2026-12-12", "o", []cloud.BillingDetail{{ProductCode: "cdt", BillingItemCode: "internet_traffic", Amount: 2, Currency: "USD"}, {ProductCode: "ecs", Amount: 3, Currency: "USD"}}); err != nil {
		t.Fatal(err)
	}
	var total float64
	var parts string
	if e := s.DB.QueryRow("SELECT cost,details FROM cost_days").Scan(&total, &parts); e != nil || total != 5 || !strings.Contains(parts, "CDT 公网付费") {
		t.Fatal(e, parts)
	}
}
func TestBufferedHandoffRollbackAndSimulation(t *testing.T) {
	s, aa := fleet(t)
	c := &advancedStubClient{}
	w := Worker{Store: s, Cloud: c}
	old, next := aa[0], aa[1]
	next.PublicIP = "192.0.2.30"
	g, err := s.SaveRotationGroup(app.RotationGroup{Name: "demo", Enabled: true, Mode: "shift", Plan: app.RotationPlan{Grace: 60}, Members: []app.RotationMember{{AccountID: old.ID}, {AccountID: next.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.UpdateRotationActive(g.ID, old.ID, "", now)
	g.ActiveAccountID = old.ID
	all := map[int64]app.Account{old.ID: old, next.ID: next}
	g.Plan.Simulate = true
	if v, e := w.reconcileOneRotation(t.Context(), *g, all, now, 95, "KeepCharging", true); e != nil || !strings.Contains(v, "模拟") {
		t.Fatal(v, e)
	}
	g.Plan.Simulate = false
	if _, e := w.reconcileOneRotation(t.Context(), *g, all, now, 95, "KeepCharging", true); e != nil {
		t.Fatal(e)
	}
	if _, _, e := w.resumeCut(t.Context(), *g, all, now.Add(10*time.Second), "KeepCharging"); e != nil || len(c.stopped) > 0 {
		t.Fatal(e)
	}
	if msg, _, e := w.resumeCut(t.Context(), *g, all, now.Add(70*time.Second), "KeepCharging"); e != nil || msg != "已回滚" || len(c.stopped) != 0 {
		t.Fatal(msg, e)
	}
}

func TestPrewarmHourlyRuntimeAndCooldown(t *testing.T) {
	s, aa := fleet(t)
	w := Worker{Store: s, Cloud: &advancedStubClient{}}
	cli := w.Cloud.(*advancedStubClient)
	old, next := aa[0], aa[1]
	next.InstanceStatus = "Stopped"
	s.UpsertAccount(next)
	now := time.Date(2026, 12, 12, 9, 59, 20, 0, app.BeijingLocation)
	hours := make([]int64, 24)
	hours[9] = old.ID
	hours[10] = next.ID
	g, e := s.SaveRotationGroup(app.RotationGroup{Name: "hourly", Mode: "shift", Enabled: true, ShiftHours: 1, Plan: app.RotationPlan{Hours: hours, Warm: 60}, Members: []app.RotationMember{{AccountID: old.ID}, {AccountID: next.ID}}})
	if e != nil {
		t.Fatal(e)
	}
	g.ActiveAccountID = old.ID
	g.LastSwitchAt = now.Unix() - 1200
	m := map[int64]app.Account{old.ID: old, next.ID: next}
	run := func(at time.Time) {
		t.Helper()
		if _, e := w.reconcileOneRotation(t.Context(), *g, m, at, 95, "KeepCharging", false); e != nil {
			t.Fatal(e)
		}
	}
	run(now)
	if len(cli.started) != 1 || len(cli.stopped) > 0 {
		t.Fatal("prewarm failed")
	}
	next.InstanceStatus = "Running"
	m[next.ID] = next
	g.Plan.Cooldown = 1800
	run(now.Add(time.Minute))
	if len(cli.stopped) > 0 {
		t.Fatal("prewarmed target stopped inside cooldown")
	}
	g.Plan.Cooldown = 0
	run(now.Add(2 * time.Minute))
	if len(cli.stopped) != 1 || cli.stopped[0] != old.InstanceID {
		t.Fatal("scheduled switch failed")
	}
	g.Plan = app.RotationPlan{Simulate: true}
	g.Mode = "runtime"
	s.Observe(old, now, store.Observation{Runtime: 7200, Month: "2026-12"})
	msg, e := w.reconcileOneRotation(t.Context(), *g, m, now, 95, "", false)
	if e != nil || !strings.Contains(msg, next.InstanceID) {
		t.Fatal(msg, e)
	}
}
func TestStaleMonthAndSeparateConfirmation(t *testing.T) {
	s, aa := fleet(t)
	a := aa[0]
	w := Worker{Store: s}
	now := time.Date(2026, 12, 1, 0, 1, 0, 0, app.BeijingLocation)
	c := &fakeCloud{cdtTraffic: 199}
	if w.confirm(t.Context(), a, c, 199, 190, "CDT", now) {
		t.Fatal("prior-month spike accepted")
	}
	now = now.Add(4 * time.Hour)
	c.cdtTraffic = 1
	w.inspectNetwork(t.Context(), c, a, cloud.Instance{}, now)
	w.recordSample(t.Context(), a, 195, now)
	if w.confirm(t.Context(), a, c, 195, 190, "CMS", now) {
		t.Fatal("unconfirmed CMS spike")
	}
	if w.confirm(t.Context(), a, c, 195, 190, "CMS", now.Add(time.Minute)) {
		t.Fatal("cached sample counted twice")
	}
	w.recordSample(t.Context(), a, 196, now.Add(time.Minute))
	if !w.confirm(t.Context(), a, c, 196, 190, "CMS", now.Add(time.Minute)) {
		t.Fatal("fresh sample not accepted")
	}
}

type unavailableCloud struct {
	fakeCloud
	out bool
}

func (c *unavailableCloud) StartInstance(ctx context.Context, region, id string) error {
	c.started++
	if c.out {
		return fmt.Errorf("InsufficientStock")
	}
	return nil
}
func TestStockRetryAndHealth(t *testing.T) {
	s, aa := fleet(t)
	w := Worker{Store: s}
	a := aa[0]
	c := &unavailableCloud{out: true}
	for range 2 {
		if w.start(t.Context(), c, a) == nil {
			t.Fatal("missing error")
		}
	}
	if c.started != 1 {
		t.Fatal("missing cooldown")
	}
	c.out = false
	s.SetSetting(fmt.Sprint("stock_", a.ID), "1")
	if e := w.start(t.Context(), c, a); e != nil || c.started != 2 {
		t.Fatal(e)
	}
	now := time.Now()
	s.SetSetting("monitor_alerts", "1")
	for range 3 {
		w.finishCycle(t.Context(), now, time.Minute)
	}
	if s.GetSetting("cycle_alert", "") != "1" {
		t.Fatal("no monitor alert")
	}
	for _, v := range aa {
		if e := s.Observe(v, now, store.Observation{LastGood: now.Unix()}); e != nil {
			t.Fatal(e)
		}
	}
	w.finishCycle(t.Context(), now, time.Minute)
	if s.GetSetting("cycle_alert", "") != "0" || s.GetSetting("cycle_bad", "") != "0" {
		t.Fatal("failure not cleared")
	}
}

type budgetStub struct {
	advancedStubClient
	wrong, shared bool
}

func (c *budgetStub) DescribeInstancePublicNetworks(_ context.Context, _ string, ids []string) (map[string]cloud.InstancePublicNetwork, error) {
	id := "eip-1"
	if c.wrong {
		id = "other"
	}
	return map[string]cloud.InstancePublicNetwork{ids[0]: {AllocationID: id}}, nil
}
func (c *budgetStub) CheckDedicatedGroup(context.Context, string, string, string) error {
	if c.shared {
		return errors.New("not exclusive")
	}
	return nil
}
func (c *budgetStub) GetAccountBalance(context.Context, string) (float64, string, error) {
	return 20, "CNY", nil
}
func (c *budgetStub) GetBillOverview(context.Context, string, string) (float64, string, error) {
	return 10, "CNY", nil
}
func TestExplicitBudgetNetworkControls(t *testing.T) {
	for _, tc := range []struct {
		action             string
		wrong, shared, dry bool
		expected           string
	}{
		{"budget_unbind_eip", false, false, false, "eip_unbound"},
		{"budget_block_sg", false, false, false, "sg_blocked"},
		{"budget_unbind_eip", true, false, false, ""},
		{"budget_block_sg", false, true, false, ""},
		{"budget_unbind_eip", false, false, true, ""},
		{"unbind_eip_and_notify", false, false, false, ""},
		{"block_sg_and_notify", false, false, false, ""},
	} {
		t.Run(tc.action, func(t *testing.T) {
			s, aa := fleet(t)
			a := aa[0]
			a.SecurityGroupID = "sg-1"
			a.PublicIPMode = "eip"
			a.EIPAllocationID = "eip-1"
			if e := s.UpsertAccount(a); e != nil {
				t.Fatal(e)
			}
			if e := s.SaveGroups([]app.AccountGroup{{AccessKeyID: a.AccessKeyID, GroupKey: a.GroupKey, RegionID: a.RegionID, MonthlyBudgetLimit: 5, BudgetAction: tc.action}}); e != nil {
				t.Fatal(e)
			}
			if tc.dry {
				s.SetSetting("dry_run", "1")
			}
			c := &budgetStub{wrong: tc.wrong, shared: tc.shared}
			w := Worker{Store: s, Cloud: c}
			for range 2 {
				w.refreshBillingAccounts(t.Context(), []app.Account{a}, time.Now())
			}
			state, e := s.Account(a.ID, false)
			if e != nil || state.SoftBreakerState != tc.expected || len(c.stopped) > 0 {
				t.Fatal(e, state.SoftBreakerState, len(c.stopped))
			}
			actions := len(c.unassociated) + len(c.blockedSG)
			if tc.expected == "" && actions != 0 || tc.expected != "" && actions != 1 {
				t.Fatal("wrong number of changes", actions)
			}
		})
	}
}
