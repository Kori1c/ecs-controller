package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/store"
)

// Exercise the actual RPC serializer, API decoder, monitor and on-disk state.
// Every transport is intercepted, including the owner and network lookups.
type trafficRPC struct {
	fixedMinute          int64
	minuteGB             float64
	t                    *testing.T
	a                    app.Account
	cdt, cms             float64
	status, failure      string
	stops, starts, reads int
	noCMS, noCDT         bool
}

func (r *trafficRPC) RoundTrip(req *http.Request) (*http.Response, error) {
	q := req.URL.Query()
	if q.Get("AccessKeyId") != r.a.AccessKeyID || q.Get("Signature") == "" {
		r.t.Error("incorrect request credentials")
	}
	data := map[string]any{"RequestId": "simulated"}
	code := 200
	switch q.Get("Action") {
	case "DescribeInstances":
		r.reads++
		if q.Get("InstanceIds") != fmt.Sprintf(`["%s"]`, r.a.InstanceID) {
			r.t.Error("wrong instance query")
		}
		data["Instances"] = map[string]any{"Instance": []map[string]any{{"InstanceId": r.a.InstanceID, "Status": r.status, "InternetChargeType": "PayByTraffic"}}}
	case "DescribeMetricList":
		if r.noCMS {
			code = 403
			data["Code"] = "Forbidden.RAM"
			break
		}
		end, _ := strconv.ParseInt(q.Get("EndTime"), 10, 64)
		avg := r.minuteGB * (1 << 30) * 8 / 60
		if q.Get("Period") == "60" && r.fixedMinute > 0 {
			end = r.fixedMinute
		}
		if q.Get("Period") == "3600" {
			avg = r.cms * (1 << 30) * 8 / 3600
		}
		data["Datapoints"] = []map[string]any{{"timestamp": end, "Average": avg}}
	case "ListCdtInternetTraffic":
		if r.noCDT {
			code = 403
			data["Code"] = "Forbidden.RAM"
			break
		}
		data["TrafficDetails"] = []map[string]any{{"BusinessRegionId": "cn-hongkong", "Traffic": int64(r.cdt * (1 << 30))}, {"BusinessRegionId": "cn-hangzhou", "Traffic": int64(300 << 30)}}
	case "StopInstance":
		r.stops++
		if req.URL.Host != "ecs.cn-hongkong.aliyuncs.com" || q.Get("InstanceId") != r.a.InstanceID || q.Get("RegionId") != r.a.RegionID || q.Get("StoppedMode") != "StopCharging" || q.Get("ForceStop") != "" || q.Get("DryRun") != "" || q.Get("Version") != "2014-05-26" {
			r.t.Error("incorrect StopInstance target or options")
		}
		switch r.failure {
		case "permission":
			code = 403
			data["Code"] = "Forbidden.RAM"
		case "timeout":
			return nil, context.DeadlineExceeded
		case "empty":
			delete(data, "RequestId")
		}
	case "StartInstance":
		r.starts++
	default:
		r.t.Errorf("unexpected RPC %s", q.Get("Action"))
		return nil, errors.New("unhandled RPC")
	}
	b, _ := json.Marshal(data)
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(b)))}, nil
}

func protectionFixture(t *testing.T, n int) (*Worker, []*trafficRPC) {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err = s.SetSettings(map[string]string{"notify_email_enabled": "0", "api_interval": "60", "traffic_threshold": "95", "threshold_action": "stop_and_notify", "shutdown_mode": "StopCharging", "keep_alive": "1", "monthly_auto_start": "1"}); err != nil {
		t.Fatal(err)
	}
	var gs []app.AccountGroup
	for i := range n {
		g := app.AccountGroup{GroupKey: fmt.Sprint("g", i), AccessKeyID: fmt.Sprint("key", i), AccessKeySecret: "dummy", RegionID: "cn-hongkong", MaxTraffic: 200}
		if err = s.SetOwner(g.AccessKeyID, fmt.Sprint(123456780+i)); err != nil {
			t.Fatal(err)
		}
		if err = s.UpsertAccount(app.Account{GroupKey: g.GroupKey, AccessKeyID: g.AccessKeyID, AccessKeySecret: g.AccessKeySecret, RegionID: g.RegionID, MaxTraffic: g.MaxTraffic, InstanceID: fmt.Sprint("i-sim-", i), InstanceStatus: "Running", CloudPresence: "present"}); err != nil {
			t.Fatal(err)
		}
		gs = append(gs, g)
	}
	if err = s.SaveGroups(gs); err != nil {
		t.Fatal(err)
	}
	all, err := s.LoadAccounts(false)
	if err != nil || len(all) != n {
		t.Fatal(err)
	}
	byKey := map[string]*trafficRPC{}
	var clients []*trafficRPC
	for _, a := range all {
		r := &trafficRPC{t: t, a: a, status: "Running", cdt: 1, cms: 1}
		byKey[a.AccessKeyID] = r
		clients = append(clients, r)
	}
	w := &Worker{Store: s, CloudFactory: func(g app.AccountGroup) cloud.Client {
		c := cloud.NewRPCService(g.AccessKeyID, g.AccessKeySecret, g.RegionID)
		for _, rpc := range []*cloud.RPCClient{c.ECS, c.CMS, c.CDT, c.VPC, c.EIP, c.BSS} {
			rpc.HTTPClient = &http.Client{Transport: byKey[g.AccessKeyID]}
		}
		return c
	}}
	return w, clients
}
func (r *trafficRPC) check(w *Worker, at time.Time) *app.Account {
	r.t.Helper()
	state, err := w.Store.Account(r.a.ID, false)
	if err != nil {
		r.t.Fatal(err)
	}
	w.processMonitorAccount(r.t.Context(), *state, at, 95, w.Store.GetSetting("threshold_action", "stop_and_notify"), "StopCharging", true, true, 60)
	state, err = w.Store.Account(r.a.ID, false)
	if err != nil {
		r.t.Fatal(err)
	}
	return state
}
func auditClock() time.Time {
	now := app.BillingNow(time.Now())
	return time.Date(now.Year(), now.Month(), 12, 12, 12, 0, 0, app.BeijingLocation)
}
func TestSixIndependentCDTPools(t *testing.T) {
	for _, gb := range []float64{189.99, 190, 195, 200} {
		t.Run(fmt.Sprint(gb), func(t *testing.T) {
			w, clients := protectionFixture(t, 6)
			now := auditClock()
			for i, r := range clients {
				if i == 3 {
					r.cdt = gb
				}
				st := r.check(w, now)
				expected := i == 3 && gb >= 190
				if r.starts != 0 || (r.stops == 1) != expected || r.stops > 1 || (st.InstanceStatus == "Stopping") != expected || st.ScheduleBlockedByTraffic != expected {
					t.Errorf("member %d, %.2fGB: stops=%d, starts=%d, status=%s, blocked=%t", i, r.cdt, r.stops, r.starts, st.InstanceStatus, st.ScheduleBlockedByTraffic)
				}
			}
			if gb >= 190 {
				target := clients[3]
				target.status = "Stopped"
				target.cdt = 1
				w.Store.DB.Exec("DELETE FROM shared_billing_cache")
				w.Store.DB.Exec("DELETE FROM billing_cache")
				st := target.check(w, now.Add(time.Minute))
				if st.InstanceStatus != "Stopped" || !st.ScheduleBlockedByTraffic || target.starts > 0 || target.stops != 1 {
					t.Fatal("unlocked after a lower reading")
				}
			}
		})
	}
}
func TestTrafficStopRetriesOnlyAfterCloudRead(t *testing.T) {
	for _, failure := range []string{"", "timeout", "permission", "empty"} {
		t.Run("response-"+failure, func(t *testing.T) {
			w, clients := protectionFixture(t, 1)
			r := clients[0]
			now := auditClock()
			r.cdt = 190
			r.failure = failure
			a := r.check(w, now)
			if r.stops != 1 || !a.ScheduleBlockedByTraffic {
				t.Fatalf("stop count=%d, durable lock=%v", r.stops, a.ScheduleBlockedByTraffic)
			}
			if failure != "" && a.InstanceStatus == "Stopping" {
				t.Error("unacknowledged stop marked accepted")
			}
			w.runCachedAutomation(t.Context(), w.clientForAccount(*a), a, now.Add(10*time.Second), 95, "stop_and_notify", "StopCharging", true, true)
			if r.stops != 1 {
				t.Fatal("blind write replay")
			}
			r.failure = ""
			st := r.check(w, now.Add(time.Minute))
			if r.stops != 2 || st.InstanceStatus != "Stopping" || r.reads < 2 {
				t.Fatalf("fresh Running did not retry: stops=%d reads=%d status=%s", r.stops, r.reads, st.InstanceStatus)
			}
			r.status = "Stopping"
			r.check(w, now.Add(2*time.Minute))
			r.status = "Stopped"
			st = r.check(w, now.Add(3*time.Minute))
			if st.InstanceStatus != "Stopped" || !st.ScheduleBlockedByTraffic || r.stops != 2 || r.starts != 0 {
				t.Fatal("incorrect completion or duplicate stop")
			}
		})
	}
}
func TestStaleWorkerCannotClearProtection(t *testing.T) {
	w, clients := protectionFixture(t, 1)
	r := clients[0]
	r.cdt = 190
	r.check(w, auditClock())
	if err := w.Store.SaveObservation(r.a); err != nil {
		t.Fatal(err)
	}
	st, _ := w.Store.Account(r.a.ID, false)
	if !st.ScheduleBlockedByTraffic {
		t.Error("stale snapshot cleared traffic lock")
	}
	stale := r.a
	stale.InstanceStatus = "Stopped"
	if w.start(t.Context(), w.clientForAccount(stale), stale) == nil || r.starts > 0 {
		t.Error("keepalive bypassed traffic lock")
	}
}
func TestProtectionControlsAndFallback(t *testing.T) {
	for _, scenario := range []string{"notify", "dry-run", "paused", "CMS failed", "CDT failed", "both failed", "fixed", "blank policy"} {
		t.Run(scenario, func(t *testing.T) {
			w, clients := protectionFixture(t, 1)
			r := clients[0]
			now := auditClock()
			r.cdt = 190
			want := 0
			switch scenario {
			case "notify":
				w.Store.SetSetting("threshold_action", "notify_only")
			case "dry-run":
				w.Store.SetSetting("dry_run", "1")
			case "paused":
				w.Store.SetSetting(fmt.Sprint("paused_", r.a.ID), "-1")
			case "CMS failed":
				r.noCMS = true
				want = 1
			case "CDT failed":
				r.noCDT = true
				r.cms = 189
				r.check(w, now.Add(-time.Minute))
				r.cms = 190
				want = 1
			case "both failed":
				r.noCMS = true
				r.noCDT = true
			case "fixed":
				r.a.EIPAllocationID = "sim"
				w.Store.UpsertAccount(r.a)
				w.Store.Observe(r.a, now.Add(-time.Hour), store.Observation{Mode: "EIP · 固定带宽"})
				w.Store.AlertOnce(fmt.Sprintf("package_mode_%d_%s", r.a.ID, store.Fingerprint("sim")), 1800, now)
			case "blank policy":
				w.Store.SetSetting("threshold_action", "invalid")
			}
			st := r.check(w, now)
			if r.stops != want || r.starts != 0 || scenario == "both failed" && !st.ProtectionSuspended {
				t.Fatalf("stop=%d start=%d suspended=%v", r.stops, r.starts, st.ProtectionSuspended)
			}
		})
	}
}

func TestGuardNoCachedSpikeOrOldMonth(t *testing.T) {
	for _, test := range []string{"same timestamp", "spike then low", "new month crossing", "previous month cache", "60 second cadence", "offline high"} {
		t.Run(test, func(t *testing.T) {
			w, clients := protectionFixture(t, 1)
			r := clients[0]
			now := auditClock()
			want := 0
			switch test {
			case "same timestamp":
				r.cms = 195
				r.fixedMinute = now.UnixMilli()
				r.check(w, now)
				r.check(w, now.Add(time.Minute))
				if r.stops != 0 {
					t.Fatal("the same underlying point confirmed itself")
				}
				r.fixedMinute = 0
				r.check(w, now.Add(2*time.Minute))
				want = 1
			case "spike then low":
				r.cms = 195
				r.check(w, now)
				r.cms = 1
				r.check(w, now.Add(time.Minute))
				r.check(w, now.Add(2*time.Minute))
			case "new month crossing":
				now = time.Date(now.Year(), now.Month(), 1, 0, 45, 0, 0, app.BeijingLocation)
				r.minuteGB = 189
				r.check(w, now)
				r.minuteGB = 190
				r.check(w, now.Add(time.Minute))
				want = 1
			case "previous month cache":
				a := r.a
				a.TrafficBillingMonth = now.AddDate(0, -1, 0).Format("2006-01")
				a.TrafficUsed = 195
				a.TrafficAPIStatus = "ok"
				w.runCachedAutomation(t.Context(), w.clientForAccount(a), &a, now, 95, "stop_and_notify", "StopCharging", true, true)
				if a.ProtectionNotifiedAt != 0 {
					t.Error("wrong month")
				}
			case "60 second cadence":
				r.check(w, now)
				w.Store.DB.Exec("UPDATE shared_billing_cache SET updated_at=strftime('%s','now')-60")
				w.Store.DB.Exec("UPDATE billing_cache SET updated_at=strftime('%s','now')-60")
				r.cdt = 190
				r.check(w, now.Add(time.Minute))
				want = 1
			case "offline high":
				r.cdt = 191
				r.status = "Stopped"
				a := r.check(w, now)
				if !a.ScheduleBlockedByTraffic {
					t.Error("stopped over-limit instance not locked")
				}
			}
			if r.stops != want || r.starts != 0 {
				t.Fatalf("stops=%d want %d starts=%d", r.stops, want, r.starts)
			}
		})
	}
}

func TestGuardStopWatcher(t *testing.T) {
	for _, test := range []string{"confirmed", "retry", "rejected", "stuck", "pause", "simulation", "policy", "deleted", "aged", "rollover"} {
		t.Run(test, func(t *testing.T) {
			w, clients := protectionFixture(t, 1)
			r := clients[0]
			now := auditClock()
			r.cdt = 193
			if test == "rejected" || test == "confirmed" {
				r.failure = "timeout"
			}
			r.check(w, now)
			r.failure = ""
			want := 1
			switch test {
			case "confirmed":
				r.status = "Stopped"
			case "retry", "rejected":
				want = 2
			case "pause":
				w.Store.SetSetting(fmt.Sprint("paused_", r.a.ID), "-1")
			case "simulation":
				w.Store.SetSetting("dry_run", "1")
			case "policy":
				w.Store.SetSetting("threshold_action", "notify_only")
			case "deleted":
				w.Store.MarkDeleted(r.a.ID)
			case "stuck":
				r.status = "Stopping"
			case "aged":
				w.Store.DB.Exec("DELETE FROM shared_billing_cache")
				r.cdt = 2
			case "rollover":
				now = now.AddDate(0, 1, 0)
			}
			for _, sec := range []int{5, 21, 22} {
				w.checkTrafficStops(t.Context(), now.Add(time.Duration(sec)*time.Second))
			}
			if test == "stuck" {
				w.checkTrafficStops(t.Context(), now.Add(99*time.Second))
				w.finishCycle(t.Context(), now.Add(99*time.Second), time.Minute)
				if w.Store.GetSetting("cycle_bad", "") != "1" {
					t.Error("stuck stop reported healthy")
				}
			}
			if test == "confirmed" {
				st, err := w.Store.Account(r.a.ID, false)
				pending, _ := w.Store.PendingTrafficStops(now)
				if err != nil || st.InstanceStatus != "Stopped" || !st.ScheduleBlockedByTraffic || len(pending) > 0 {
					t.Fatal("cloud acknowledgement lost")
				}
			}
			if r.stops != want || r.starts != 0 {
				t.Fatalf("unexpected requests stops=%d starts=%d", r.stops, r.starts)
			}
		})
	}
}

func TestGuardStopSurvivesProcessRestart(t *testing.T) {
	w, clients := protectionFixture(t, 1)
	r := clients[0]
	now := auditClock()
	r.failure = "timeout"
	r.cdt = 190
	r.check(w, now)
	var filename string
	if err := w.Store.DB.QueryRow(`SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&filename); err != nil {
		t.Fatal(err)
	}
	if err := w.Store.Close(); err != nil {
		t.Fatal(err)
	}
	fresh, err := store.Open(filepath.Dir(filename))
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	w.Store = fresh
	if pending, _ := fresh.PendingTrafficStops(now); len(pending) != 1 || !fresh.StopBlocked(r.a.ID) {
		t.Fatal("lost intent across restart")
	}
	r.status = "Stopped"
	w.checkTrafficStops(t.Context(), now.Add(30*time.Second))
	if pending, _ := fresh.PendingTrafficStops(now); len(pending) != 0 || !fresh.StopBlocked(r.a.ID) || r.stops != 1 || r.starts != 0 {
		t.Fatal("failed acknowledgement after restart")
	}
	if _, err = fresh.DB.Exec("UPDATE accounts SET traffic_billing_month='2000-01',auto_start_blocked=1"); err != nil {
		t.Fatal(err)
	}
	if err = fresh.ResetMonthlyTraffic(); err != nil {
		t.Fatal(err)
	}
	a, err := fresh.Account(r.a.ID, false)
	if err != nil || a.ScheduleBlockedByTraffic || !a.AutoStartBlocked || a.TrafficUsed != 0 {
		t.Fatal("month reset changed manual lock")
	}
}

func TestGuardConcurrentDecisions(t *testing.T) {
	w, clients := protectionFixture(t, 1)
	r := clients[0]
	now := auditClock()
	a := r.a
	a.LastSeenAt = now.Unix()
	c := w.clientForAccount(a)
	var wg sync.WaitGroup
	// Concurrent probe, monitor and retry decisions for a single physical ECS.
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			snapshot := a
			_, _, err := w.executeProtectionAction(t.Context(), c, &snapshot, now, "stop_and_notify", "StopCharging", false, "simulated threshold")
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if r.stops != 1 || r.starts != 0 || !w.Store.StopBlocked(a.ID) {
		t.Fatal("duplicate stop or unlocked", r.stops, r.starts)
	}
}

func TestGuardSharedPoolAndIndependentNeighbor(t *testing.T) {
	w, clients := protectionFixture(t, 3)
	now := auditClock()
	for i, r := range clients[:2] {
		if err := w.Store.SetOwner(r.a.AccessKeyID, "987654321"); err != nil {
			t.Fatal(err)
		}
		r.cms = float64(93 + i)
		r.check(w, now.Add(-time.Minute))
	}
	all, _ := w.Store.LoadAccounts(false)
	shared := w.sharedMembers(all)
	if len(shared) != 2 || shared[clients[2].a.ID] {
		t.Fatal("incorrect billing scope")
	}
	member := *w
	member.deferSharedSchedule = true
	var wg sync.WaitGroup
	// Both members cross the shared line together, neither crosses individually.
	for i, r := range clients {
		if i < 2 {
			r.cms = 95
		}
		wg.Add(1)
		go func() { defer wg.Done(); r.check(&member, now) }()
	}
	wg.Wait()
	w.completeSharedChecks(t.Context(), shared, now, 95, "stop_and_notify", "StopCharging", true, true)
	for i, r := range clients {
		if r.starts > 0 || (i < 2 && r.stops != 1) || (i == 2 && r.stops > 0) {
			t.Fatalf("member %d, starts %d, stops %d", i, r.starts, r.stops)
		}
	}
}

func TestGuardPolicyChangesBeforeWrite(t *testing.T) {
	for _, test := range []string{"increase threshold", "decrease threshold", "pool change", "quota change", "deleted", "maintenance", "mode", "force", "notify", "dry-run"} {
		t.Run(test, func(t *testing.T) {
			w, clients := protectionFixture(t, 1)
			r := clients[0]
			a := r.a
			proof := w.ruleFor(a, 200, 95)
			switch test {
			case "increase threshold":
				w.Store.SetSetting("traffic_threshold", "98")
			case "decrease threshold":
				w.Store.SetSetting("traffic_threshold", "90")
			case "pool change":
				w.Store.SetOwner(a.AccessKeyID, "8888888888")
			case "quota change":
				w.Store.DB.Exec("UPDATE accounts SET max_traffic=250")
			case "deleted":
				w.Store.MarkDeleted(a.ID)
			case "maintenance":
				w.Store.SetSetting(fmt.Sprint("paused_", a.ID), "-1")
			case "mode":
				w.Store.SetSetting("shutdown_mode", "KeepCharging")
			case "force":
				w.Store.SetSetting("force_stop", "1")
			case "notify":
				w.Store.SetSetting("threshold_action", "notify_only")
			case "dry-run":
				w.Store.SetSetting("dry_run", "1")
			}
			_, acted, err := w.executeAction(t.Context(), w.clientForAccount(a), &a, auditClock(), "stop_and_notify", "StopCharging", false, "simulated", false, proof)
			if acted || err != nil || r.stops != 0 {
				t.Fatal("stale policy authorized a stop")
			}
			if err := w.Store.SaveObservation(a); err != nil {
				t.Fatal(err)
			}
			st, _ := w.Store.Account(a.ID, false)
			if test == "quota change" && st.MaxTraffic != 250 || test == "deleted" && st != nil {
				t.Fatal("stale snapshot restored old settings")
			}
		})
	}
}

func TestGuardEarlyIndependentRecheck(t *testing.T) {
	for _, test := range []string{"new high", "same stamp", "lower", "expired", "paused", "disabled", "changed quota", "CDT independently high"} {
		t.Run(test, func(t *testing.T) {
			w, clients := protectionFixture(t, 1)
			r := clients[0]
			now := auditClock()
			r.cms = 192
			r.check(w, now)
			if r.stops != 0 {
				t.Fatal("initial lone spike stopped instance")
			}
			at := now.Add(12 * time.Second)
			want := 0
			switch test {
			case "new high":
				r.cms = 193
				want = 1
			case "same stamp":
				r.fixedMinute = now.UnixMilli()
			case "lower":
				r.cms = 1
			case "expired":
				at = now.Add(100 * time.Second)
			case "paused":
				w.Store.SetSetting(fmt.Sprint("paused_", r.a.ID), "-1")
			case "disabled":
				w.Store.SetSetting("threshold_action", "notify_only")
			case "changed quota":
				w.Store.SetSetting("traffic_threshold", "99")
			case "CDT independently high":
				r.cms = 1
				r.cdt = 190
				w.Store.DB.Exec("DELETE FROM shared_billing_cache")
				r.check(w, now.Add(time.Minute))
				want = 1
			}
			w.recheckHighSamples(t.Context(), at)
			w.recheckHighSamples(t.Context(), at.Add(12*time.Second))
			if r.stops != want || r.starts != 0 {
				t.Fatalf("stops=%d want %d starts=%d", r.stops, want, r.starts)
			}
		})
	}
}
