package worker

import (
	"context"
	"fmt"
	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/store"
	"testing"
	"time"
)

type reviewCloud struct {
	fakeCloud
	stoppedIDs []string
}

func (f *reviewCloud) StartInstance(context.Context, string, string) error {
	return fmt.Errorf("simulated unavailable")
}
func (f *reviewCloud) StopInstance(_ context.Context, _, id, _ string) error {
	f.stoppedIDs = append(f.stoppedIDs, id)
	return nil
}
func TestFailedShiftAndInboundTraffic(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.SetSetting("notify_email_enabled", "0")
	for i, status := range []string{"Running", "Stopped"} {
		if err := st.UpsertAccount(app.Account{AccessKeyID: "test", AccessKeySecret: "test", RegionID: "cn-hongkong", InstanceID: fmt.Sprintf("i-%d", i), InstanceStatus: status, CloudPresence: "present", MaxTraffic: 200, GroupKey: "g"}); err != nil {
			t.Fatal(err)
		}
	}
	acc, _ := st.LoadAccounts(false)
	var a, b app.Account
	for _, item := range acc {
		if item.InstanceStatus == "Running" {
			a = item
		} else {
			b = item
		}
	}
	if a.ID == 0 || b.ID == 0 {
		t.Fatal("fixture")
	}
	rg, err := st.SaveRotationGroup(app.RotationGroup{Name: "start failure", Mode: "shift", DNSMode: "single_active", Enabled: true, Members: []app.RotationMember{{AccountID: a.ID}, {AccountID: b.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = st.UpdateRotationActive(rg.ID, a.ID, "before", time.Now()); err != nil {
		t.Fatal(err)
	}
	cli := &reviewCloud{}
	w := Worker{Store: st, Cloud: cli}
	msg, err := w.SwitchRotationNow(context.Background(), rg.ID)
	after, _ := st.GetRotationGroup(rg.ID)
	if err == nil || len(cli.stoppedIDs) > 0 || after.ActiveAccountID != a.ID {
		t.Errorf("new start failed: stopped=%v active=%d (old=%d new=%d), msg=%s err=%v", cli.stoppedIDs, after.ActiveAccountID, a.ID, b.ID, msg, err)
	}
	if _, err = st.EnsureProbe(a.ID, a.InstanceID, false); err != nil {
		t.Fatal(err)
	}
	p, err := st.RecordProbeReport(a.ID, "", "eth0", "test", "procfs", 1<<30, 195<<30, 0, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	probeClient := &fakeCloud{}
	before := a
	err = w.ApplyImmediateProtection(context.Background(), probeClient, &before, p.EffectiveGB, 95, "stop_and_notify", "KeepCharging")
	if p.EffectiveGB != 1 || probeClient.stopped > 0 {
		t.Errorf("tx=1 rx=195 quota=200 threshold=95%% effective=%.2f, simulated stops=%d err=%v", p.EffectiveGB, probeClient.stopped, err)
	}
}

func TestNoAutomaticRecoveryWhenDisabled(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.SetSetting("monthly_auto_start", "0")
	if err = st.UpsertAccount(app.Account{GroupKey: "grp", AccessKeyID: "test", RegionID: "cn-hongkong", InstanceID: "i-test", SoftBreakerState: "eip_unbound", EIPAllocationID: "eip-test", ScheduleBlockedByTraffic: true, TrafficBillingMonth: "2020-01"}); err != nil {
		t.Fatal(err)
	}
	if err = st.ResetMonthlyTraffic(); err != nil {
		t.Fatal(err)
	}
	cli := &advancedStubClient{}
	w := Worker{Store: st, Cloud: cli}
	w.autoRecoverSoftBreakers(t.Context(), time.Date(2026, 12, 1, 1, 0, 0, 0, app.BeijingLocation))
	if len(cli.associated) != 0 {
		t.Fatal("auto recovery while disabled")
	}
}
func TestFreshAlertAndWindowBoundary(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.SetSetting("notify_email_enabled", "0")
	if err = st.UpsertAccount(app.Account{AccessKeyID: "test", RegionID: "cn-hongkong", InstanceID: "i-test", InstanceStatus: "Running", CloudPresence: "present", MaxTraffic: 200, GroupKey: "g"}); err != nil {
		t.Fatal(err)
	}
	accounts, _ := st.LoadAccounts(false)
	now := time.Now()
	cli := &fakeCloud{describeStatus: "Running", cdtTraffic: 195, outboundPoints: 1, outboundBytes: 1 << 30, outboundLastMS: now.UnixMilli()}
	w := Worker{Store: st, Cloud: cli}
	w.processMonitorAccount(t.Context(), accounts[0], now, 95, "notify_only", "KeepCharging", false, false, 600)
	p, _ := st.Account(accounts[0].ID, false)
	cli.outboundLastMS = now.Add(11 * time.Minute).UnixMilli()
	w.processMonitorAccount(t.Context(), *p, now.Add(11*time.Minute), 95, "notify_only", "KeepCharging", false, false, 600)
	q, _ := st.Account(accounts[0].ID, false)
	if p.ProtectionNotifiedAt == 0 || q.ProtectionNotifiedAt != p.ProtectionNotifiedAt {
		t.Fatal("threshold notification repeated")
	}
	slots := []app.ScheduleWindow{{Days: "1", Start: "23:00", End: "05:00"}, {Days: "2", Start: "14:00", End: "15:00"}}
	if err := ValidateWindows(slots); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 6, 1, 23, 0, 0, 0, app.BeijingLocation)
	for _, n := range []int{0, 1, 5, 6, 10, 15, 16} {
		if withinWindows(slots, base.Add(time.Duration(n)*time.Hour)) != (n < 6 || n == 15) {
			t.Fatalf("boundary %d", n)
		}
	}
	if _, err := WarningLevels("65,95", 95); err == nil {
		t.Fatal("invalid warning accepted")
	}
	st.SetSetting("traffic_warnings", "65,80")
	w.checkWarnings(t.Context(), *q, now, 70, 95)
	w.checkWarnings(t.Context(), *q, now, 73, 95)
	w.checkWarnings(t.Context(), *q, now, 81, 95)
	var count int
	if err = st.DB.QueryRow("SELECT COUNT(*) FROM logs WHERE type='warning' AND message LIKE '%预警线%'").Scan(&count); err != nil || count != 2 {
		t.Fatalf("warning count %d, %v", count, err)
	}
}
