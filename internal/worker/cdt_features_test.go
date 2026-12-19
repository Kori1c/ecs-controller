package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/notify"
	"github.com/Kori1c/ecs-controller/internal/store"
)

type cdtMockCloud struct {
	cloud.Client
	mu                 sync.Mutex
	profile            app.EIPProfile
	allocSeq           int
	allocatedOpts      []cloud.EIPAllocateOptions
	associated         []string
	unassociated       []string
	released           []string
	cbwpAdded          []string
	cbwpRemoved        []string
	started            []string
	stopped            []string
	stopModes          []string
	rejectStopCharging bool
	stopErr            error
	startErrFor        map[string]error
	instStatus         map[string]string
	instStoppedMode    map[string]string
	instPublicIP       map[string]string
}

func newCDTMockCloud() *cdtMockCloud {
	return &cdtMockCloud{
		startErrFor:     map[string]error{},
		instStatus:      map[string]string{},
		instStoppedMode: map[string]string{},
		instPublicIP:    map[string]string{},
	}
}

func (m *cdtMockCloud) InspectEIPProfile(ctx context.Context, region, allocationID string) (*app.EIPProfile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.profile
	if p.AllocationID == "" {
		p.AllocationID = allocationID
	}
	if p.RegionID == "" {
		p.RegionID = region
	}
	return &p, nil
}

func (m *cdtMockCloud) AllocateEIPWithProfile(ctx context.Context, opts cloud.EIPAllocateOptions) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.allocSeq++
	m.allocatedOpts = append(m.allocatedOpts, opts)
	allocID := fmt.Sprintf("eip-new-%d", m.allocSeq)
	ip := fmt.Sprintf("203.0.113.%d", 50+m.allocSeq)
	return allocID, ip, nil
}

func (m *cdtMockCloud) AddCommonBandwidthPackageIP(ctx context.Context, region, packageID, allocationID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cbwpAdded = append(m.cbwpAdded, packageID+":"+allocationID)
	return nil
}

func (m *cdtMockCloud) RemoveCommonBandwidthPackageIP(ctx context.Context, region, packageID, allocationID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cbwpRemoved = append(m.cbwpRemoved, packageID+":"+allocationID)
	return nil
}

func (m *cdtMockCloud) AssociateEIP(ctx context.Context, region, allocID, instanceID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.associated = append(m.associated, allocID+":"+instanceID)
	return nil
}

func (m *cdtMockCloud) UnassociateEIP(ctx context.Context, region, allocID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.unassociated = append(m.unassociated, allocID)
	return nil
}

func (m *cdtMockCloud) ReleaseEIP(ctx context.Context, region, allocID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.released = append(m.released, allocID)
	return nil
}

func (m *cdtMockCloud) WaitEIPStatus(ctx context.Context, region, allocID, targetStatus string, timeout time.Duration) error {
	return nil
}

func (m *cdtMockCloud) WaitInstanceReady(ctx context.Context, region, instanceID string, timeout time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.startErrFor[instanceID]; err != nil {
		return err
	}
	return nil
}

func (m *cdtMockCloud) DescribeInstance(ctx context.Context, region, id string) (*cloud.Instance, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.instStatus[id]
	if st == "" {
		st = "Running"
	}
	ip := m.instPublicIP[id]
	if ip == "" {
		ip = "198.51.100.10"
	}
	return &cloud.Instance{
		ID:          id,
		Status:      st,
		StoppedMode: m.instStoppedMode[id],
		PublicIP:    ip,
	}, nil
}

func (m *cdtMockCloud) StartInstance(ctx context.Context, region, instanceID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.startErrFor[instanceID]; err != nil {
		return err
	}
	m.started = append(m.started, instanceID)
	m.instStatus[instanceID] = "Running"
	return nil
}

func (m *cdtMockCloud) StopInstance(ctx context.Context, region, instanceID, mode string) error {
	return m.StopInstanceWithOptions(ctx, region, instanceID, mode, false)
}

func (m *cdtMockCloud) StopInstanceWithOptions(ctx context.Context, region, instanceID, mode string, forceStop bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopErr != nil {
		return m.stopErr
	}
	if mode == "StopCharging" && m.rejectStopCharging {
		return &cloud.APIError{Code: "OperationDenied.NoStock", Message: "StopCharging economical mode not supported"}
	}
	m.stopped = append(m.stopped, instanceID)
	m.stopModes = append(m.stopModes, mode)
	m.instStatus[instanceID] = "Stopped"
	m.instStoppedMode[instanceID] = mode
	return nil
}

func (m *cdtMockCloud) RebootInstance(ctx context.Context, region, instanceID string, forceStop bool) error {
	return nil
}
func (m *cdtMockCloud) ModifyBandwidth(ctx context.Context, region, instanceID, publicIPMode, eipAllocID string, bandwidth int) error {
	return nil
}
func (m *cdtMockCloud) DescribeInstanceVncURL(ctx context.Context, region, instanceID string) (string, error) {
	return "", nil
}
func (m *cdtMockCloud) BlockSecurityGroupEgress(ctx context.Context, region, sgID string) error {
	return nil
}
func (m *cdtMockCloud) UnblockSecurityGroupEgress(ctx context.Context, region, sgID string) error {
	return nil
}

func setupTestDDNS(t *testing.T, st *store.Store) {
	t.Helper()
	_ = st.SetSetting("ddns_enabled", "1")
	_ = st.SetSetting("ddns_domain", "example.com")
	_ = st.SetSetting("ddns_provider", "cloudflare")
	sealed, err := st.Seal("cf-secret-token")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SetSetting("ddns_cf_token", sealed)
	_ = st.SetSetting("ddns_cf_zone_id", "zone-1")
}

func TestEIPReplacementFullLifecycleAndRollback(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	setupTestDDNS(t, st)

	_ = st.UpsertAccount(app.Account{
		AccessKeyID: "AK-EIP", AccessKeySecret: "sec", RegionID: "cn-hongkong",
		InstanceID: "i-eip-1", InstanceName: "hk-main", GroupKey: "g-eip",
		MaxTraffic: 200, PublicIP: "203.0.113.10", PublicIPMode: "eip",
		EIPAllocationID: "eip-old-1", EIPAddress: "203.0.113.10", EIPManaged: true,
		InstanceStatus: "Running", CloudPresence: "present",
	})
	accs, _ := st.LoadAccounts(false)
	acc := accs[0]

	dnsRec, err := st.SaveDNSRecord(app.DNSRecord{
		Record:     "hk",
		TargetKind: "account",
		TargetID:   acc.ID,
		TTL:        60,
	})
	if err != nil {
		t.Fatalf("SaveDNSRecord: %v", err)
	}

	mock := newCDTMockCloud()
	mock.profile = app.EIPProfile{
		AllocationID:              "eip-old-1",
		IPAddress:                 "203.0.113.10",
		RegionID:                  "cn-hongkong",
		ISP:                       "BGP",
		InternetChargeType:        "PayByTraffic",
		ChargeType:                "PostPaid",
		Bandwidth:                 "1000",
		AllocBandwidth:            "5",
		Netmode:                   "public",
		ResourceGroupID:           "rg-hk",
		Status:                    "InUse",
		InstanceID:                "i-eip-1",
		InstanceType:              "EcsInstance",
		BandwidthPackageID:        "cbwp-hk-1",
		BandwidthPackageName:      "HK-Shared-BW",
		BandwidthPackageBandwidth: "1000",
	}

	dnsLog := map[string][]string{}
	var dnsMu sync.Mutex
	w := &Worker{
		Store: st,
		Cloud: mock,
		SyncDNSFunc: func(ctx context.Context, name string, ips []string, proxy bool) error {
			dnsMu.Lock()
			defer dnsMu.Unlock()
			dnsLog[name] = append([]string(nil), ips...)
			return nil
		},
	}

	// 1. Safety guard: PrePaid must be blocked in preview & start.
	mock.profile.ChargeType = "PrePaid"
	prePreview, err := w.PreviewEIPReplacement(context.Background(), acc.ID)
	if err != nil || prePreview.CanReplace || !strings.Contains(prePreview.BlockReason, "PrePaid") {
		t.Fatalf("expected PrePaid block, got preview=%+v err=%v", prePreview, err)
	}
	mock.profile.ChargeType = "PostPaid"

	// 2. Preview 12 config items + HMAC confirm token.
	prev, err := w.PreviewEIPReplacement(context.Background(), acc.ID)
	if err != nil || !prev.CanReplace || len(prev.Items) != 12 || prev.ConfirmToken == "" {
		t.Fatalf("unexpected preview: %+v err=%v", prev, err)
	}

	// Tampered token must fail.
	if _, err := w.StartEIPReplacement(context.Background(), acc.ID, true, prev.ConfirmToken+"x", true); err == nil {
		t.Fatal("expected tampered confirmToken to be rejected")
	}

	// DeletionProtection + keepOld=false must fail.
	mock.profile.DeletionProtection = true
	prevDel, _ := w.PreviewEIPReplacement(context.Background(), acc.ID)
	if _, err := w.StartEIPReplacement(context.Background(), acc.ID, false, prevDel.ConfirmToken, true); err == nil {
		t.Fatal("expected DeletionProtection + keepOld=false to be rejected")
	}
	mock.profile.DeletionProtection = false
	prev, _ = w.PreviewEIPReplacement(context.Background(), acc.ID)

	// 3. Execute keepOld=true -> reaches old_kept, joins CBWP, updates account IP & DNS!
	task, err := w.StartEIPReplacement(context.Background(), acc.ID, true, prev.ConfirmToken, true)
	if err != nil {
		t.Fatalf("StartEIPReplacement failed: %v", err)
	}
	if task.State != "old_kept" || task.NewIP != "203.0.113.51" || !task.NewJoinedPackage {
		t.Fatalf("expected old_kept with new IP 203.0.113.51, got %+v", task)
	}
	if len(mock.allocatedOpts) != 1 || mock.allocatedOpts[0].Bandwidth != "5" || mock.allocatedOpts[0].ISP != "BGP" || mock.allocatedOpts[0].ResourceGroupID != "rg-hk" {
		t.Fatalf("expected standalone AllocBandwidth=5 & ISP=BGP, got %+v", mock.allocatedOpts)
	}
	if len(mock.cbwpAdded) != 1 || mock.cbwpAdded[0] != "cbwp-hk-1:eip-new-1" {
		t.Fatalf("expected new EIP added to CBWP, got %v", mock.cbwpAdded)
	}
	if len(mock.released) != 0 {
		t.Fatalf("old EIP must NOT be released when keepOld=true, got %v", mock.released)
	}
	updatedAcc, _ := st.Account(acc.ID, false)
	if updatedAcc.PublicIP != "203.0.113.51" || updatedAcc.EIPAllocationID != "eip-new-1" {
		t.Fatalf("account network not updated: %+v", updatedAcc)
	}
	updatedDNS, _ := st.GetDNSRecord(dnsRec.ID)
	if updatedDNS.LastIP != "203.0.113.51" || updatedDNS.LastStatus != "ok" {
		t.Fatalf("DNS record not synced to new IP: %+v", updatedDNS)
	}

	// Starting another replacement while old_kept must be blocked.
	prevBlocked, _ := w.PreviewEIPReplacement(context.Background(), acc.ID)
	if prevBlocked.CanReplace {
		t.Fatal("expected preview blocked while old_kept is pending")
	}

	// 4. Rollback from old_kept -> restores old EIP, restores DNS to 203.0.113.10, removes new EIP from CBWP & releases new EIP!
	rbTask, err := w.RollbackEIPReplacement(context.Background(), acc.ID, true)
	if err != nil {
		t.Fatalf("RollbackEIPReplacement failed: %v", err)
	}
	if rbTask.State != "rolled_back" {
		t.Fatalf("expected rolled_back, got %+v", rbTask)
	}
	if len(mock.cbwpRemoved) != 1 || mock.cbwpRemoved[0] != "cbwp-hk-1:eip-new-1" {
		t.Fatalf("expected new EIP removed from CBWP on rollback, got %v", mock.cbwpRemoved)
	}
	if len(mock.released) != 1 || mock.released[0] != "eip-new-1" {
		t.Fatalf("expected new EIP released on rollback, got %v", mock.released)
	}
	restoredAcc, _ := st.Account(acc.ID, false)
	if restoredAcc.PublicIP != "203.0.113.10" || restoredAcc.EIPAllocationID != "eip-old-1" {
		t.Fatalf("account network not restored on rollback: %+v", restoredAcc)
	}
	restoredDNS, _ := st.GetDNSRecord(dnsRec.ID)
	if restoredDNS.LastIP != "203.0.113.10" {
		t.Fatalf("DNS not restored to old IP on rollback: %+v", restoredDNS)
	}

	// 5. Replace again with keepOld=true, then confirm & ReleaseRetainedOldEIP!
	prev2, _ := w.PreviewEIPReplacement(context.Background(), acc.ID)
	task2, err := w.StartEIPReplacement(context.Background(), acc.ID, true, prev2.ConfirmToken, true)
	if err != nil || task2.State != "old_kept" {
		t.Fatalf("second replacement failed: %+v %v", task2, err)
	}
	relTask, err := w.ReleaseRetainedOldEIP(context.Background(), acc.ID, true)
	if err != nil || relTask.State != "completed" {
		t.Fatalf("ReleaseRetainedOldEIP failed: %+v %v", relTask, err)
	}
	if !strings.Contains(strings.Join(mock.cbwpRemoved, ","), "cbwp-hk-1:eip-old-1") || !strings.Contains(strings.Join(mock.released, ","), "eip-old-1") {
		t.Fatalf("expected old EIP removed from CBWP and released: cbwpRemoved=%v released=%v", mock.cbwpRemoved, mock.released)
	}
}

func TestKeepaliveWindowsYieldingAndPreferredStopFallback(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	_ = st.UpsertAccount(app.Account{
		AccessKeyID: "AK-KA", AccessKeySecret: "sec", RegionID: "cn-hongkong",
		InstanceID: "i-ka-1", InstanceName: "ka-node", GroupKey: "g-ka",
		MaxTraffic: 200, PublicIP: "198.51.100.1", InstanceStatus: "Running",
		PreferredStopMode: "StopCharging", CloudPresence: "present",
	})
	accs, _ := st.LoadAccounts(false)
	acc := accs[0]

	// Cross-midnight window 20:00..06:00 + month-day window 1..16 (and test clamping 31 in Feb).
	if !app.InMonthDayWindow(time.Date(2026, 2, 28, 12, 0, 0, 0, app.BeijingLocation), 28, 31) {
		t.Fatal("expected day 28..31 to clamp cleanly to Feb 28")
	}

	_, err = st.SaveKeepalive(app.KeepaliveRule{
		AccountID: acc.ID,
		Enabled:   true,
		StartTime: "20:00",
		EndTime:   "06:00",
		StartDay:  1,
		EndDay:    16,
	})
	if err != nil {
		t.Fatalf("SaveKeepalive: %v", err)
	}

	mock := newCDTMockCloud()
	mock.rejectStopCharging = true // Verify StopCharging -> KeepCharging fallback!
	w := &Worker{Store: st, Cloud: mock}

	// 1. Outside daily window (Day 10, 12:00) -> quiet stop with StopCharging->KeepCharging fallback!
	outside := time.Date(2026, 6, 10, 12, 0, 0, 0, app.BeijingLocation)
	handled := w.runInstanceKeepalive(context.Background(), mock, &acc, outside, false, "KeepCharging")
	if !handled || acc.InstanceStatus != "Stopping" || acc.StoppedMode != "KeepCharging" {
		t.Fatalf("expected quiet stop with KeepCharging fallback: handled=%v status=%s stoppedMode=%s", handled, acc.InstanceStatus, acc.StoppedMode)
	}
	if st.GetSetting(quietWindowKey(acc.ID), "") != "stop" {
		t.Fatal("expected quietWindowKey=stop")
	}

	// Transport timeout must NEVER replay StopInstance!
	timeoutMock := newCDTMockCloud()
	timeoutMock.stopErr = context.DeadlineExceeded
	_, fellBack, tErr := cloud.StopWithPreferredMode(context.Background(), timeoutMock, "cn-hongkong", "i-ka-1", "StopCharging", "KeepCharging", false)
	if fellBack || tErr == nil {
		t.Fatalf("DeadlineExceeded must never fall back / replay: fellBack=%v err=%v", fellBack, tErr)
	}

	// 2. Inside cross-midnight window (Day 10, 21:30) -> quiet start + dnsVerifyPendingKey!
	acc.InstanceStatus = "Stopped"
	insideNight := time.Date(2026, 6, 10, 21, 30, 0, 0, app.BeijingLocation)
	w.runInstanceKeepalive(context.Background(), mock, &acc, insideNight, false, "KeepCharging")
	if acc.InstanceStatus != "Starting" || len(mock.started) != 1 {
		t.Fatalf("expected start inside window: status=%s started=%v", acc.InstanceStatus, mock.started)
	}
	if st.GetSetting(dnsVerifyPendingKey(acc.ID), "") != "1" {
		t.Fatal("expected dnsVerifyPendingKey=1 after keepalive start")
	}

	// 3. AutoStartBlocked must NOT pull instance up.
	acc.InstanceStatus = "Stopped"
	acc.AutoStartBlocked = true
	w.runInstanceKeepalive(context.Background(), mock, &acc, insideNight, false, "KeepCharging")
	if len(mock.started) != 1 {
		t.Fatal("AutoStartBlocked instance must not be auto-started")
	}
	acc.AutoStartBlocked = false

	// 4. Adding instance to an enabled RotationGroup automatically yields single-instance keepalive!
	rgCreated, err := st.SaveRotationGroup(app.RotationGroup{
		Name:       "HK-Pool",
		Mode:       "shift",
		Enabled:    true,
		ShiftHours: 6,
		Members:    []app.RotationMember{{AccountID: acc.ID, Priority: 1}},
	})
	if err != nil {
		t.Fatalf("SaveRotationGroup: %v", err)
	}
	kaAfter, _ := st.GetKeepalive(acc.ID)
	if kaAfter != nil && kaAfter.Enabled {
		t.Fatalf("expected single-instance keepalive to auto-disable when joining enabled rotation group %d", rgCreated.ID)
	}
	// Attempting to re-enable keepalive while in enabled rotation group must return a clear conflict error.
	if _, err := st.SaveKeepalive(app.KeepaliveRule{AccountID: acc.ID, Enabled: true}); err == nil {
		t.Fatal("expected mutual-exclusion error when enabling keepalive on active rotation group member")
	}
}

func TestShiftTimetableMonthlyGapStallFailoverAndBalanceGrid(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	setupTestDDNS(t, st)

	for i := 1; i <= 2; i++ {
		_ = st.UpsertAccount(app.Account{
			AccessKeyID: fmt.Sprintf("AK-R%d", i), AccessKeySecret: "sec", RegionID: "cn-hongkong",
			InstanceID: fmt.Sprintf("i-rot-%d", i), InstanceName: fmt.Sprintf("node-%d", i),
			GroupKey: fmt.Sprintf("gr-%d", i), MaxTraffic: 200, TrafficUsed: float64(i * 10),
			PublicIP: fmt.Sprintf("203.0.113.%d", 10+i), InstanceStatus: "Running", CloudPresence: "present",
		})
	}
	accs, _ := st.LoadAccounts(false)
	a1, a2 := accs[0], accs[1]

	// Overlap validation on daily timetable must reject overlapping minutes!
	if _, err := st.SaveRotationGroup(app.RotationGroup{
		Name: "Overlap-Day", Mode: "shift", Cycle: "day", Enabled: true,
		Members: []app.RotationMember{
			{AccountID: a1.ID, StartTime: "00:00", EndTime: "13:00"},
			{AccountID: a2.ID, StartTime: "12:00", EndTime: "24:00"},
		},
	}); err == nil {
		t.Fatal("expected overlapping daily timetable to be rejected")
	}

	// Valid daily timetable with intentional gap 10:00..12:00!
	dayGroupCreated, err := st.SaveRotationGroup(app.RotationGroup{
		Name: "Daily-Shift", Mode: "shift", Cycle: "day", Enabled: true,
		Members: []app.RotationMember{
			{AccountID: a1.ID, SlotName: "早班", StartTime: "00:00", EndTime: "10:00"},
			{AccountID: a2.ID, SlotName: "晚班", StartTime: "12:00", EndTime: "24:00"},
		},
	})
	if err != nil {
		t.Fatalf("SaveRotationGroup daily: %v", err)
	}
	dayGroupID := dayGroupCreated.ID
	groupDNS, err := st.SaveDNSRecord(app.DNSRecord{
		Record: "shift", TargetKind: "group", TargetID: dayGroupID, TTL: 60,
	})
	if err != nil {
		t.Fatal(err)
	}

	mock := newCDTMockCloud()
	mock.instPublicIP[a1.InstanceID] = a1.PublicIP
	mock.instPublicIP[a2.InstanceID] = a2.PublicIP
	var syncedDNS []string
	w := &Worker{
		Store: st,
		Cloud: mock,
		SyncDNSFunc: func(ctx context.Context, name string, ips []string, proxy bool) error {
			syncedDNS = append(syncedDNS, name+"="+strings.Join(ips, ","))
			return nil
		},
	}

	reloadMap := func() (app.RotationGroup, map[int64]app.Account) {
		g, _ := st.GetRotationGroup(dayGroupID)
		list, _ := st.LoadAccounts(false)
		m := map[int64]app.Account{}
		for _, x := range list {
			m[x.ID] = x
		}
		return *g, m
	}

	// 1. At 08:00 -> a1 on duty, a2 stopped, DNS = a1.PublicIP.
	rg, am := reloadMap()
	t08 := time.Date(2026, 6, 15, 8, 0, 0, 0, app.BeijingLocation)
	if _, err := w.reconcileOneRotation(context.Background(), rg, am, t08, 95, "KeepCharging", false); err != nil {
		t.Fatalf("08:00 reconcile: %v", err)
	}
	rg, _ = reloadMap()
	if rg.ActiveAccountID != a1.ID {
		t.Fatalf("expected a1 active at 08:00, got %d", rg.ActiveAccountID)
	}
	recAfter08, _ := st.GetDNSRecord(groupDNS.ID)
	if recAfter08.LastIP != a1.PublicIP {
		t.Fatalf("expected DNS=%s, got %+v", a1.PublicIP, recAfter08)
	}

	// Settle stopping status via 10s fast poller!
	w.pollAwaitingRotationsAt(context.Background(), t08)
	a2After, _ := st.Account(a2.ID, false)
	if a2After.InstanceStatus != "Stopped" {
		t.Fatalf("expected pollAwaitingRotations to settle a2 to Stopped, got %s", a2After.InstanceStatus)
	}

	// 2. At 11:00 (intentional gap 10:00..12:00) -> all members stopped, Phase="gap", DNS LastIP preserved (never wiped)!
	rg, am = reloadMap()
	t11 := time.Date(2026, 6, 15, 11, 0, 0, 0, app.BeijingLocation)
	if _, err := w.reconcileOneRotation(context.Background(), rg, am, t11, 95, "KeepCharging", false); err != nil {
		t.Fatalf("11:00 gap reconcile: %v", err)
	}
	rg, _ = reloadMap()
	if rg.ActiveAccountID != 0 || rg.Phase != "gap" {
		t.Fatalf("expected gap phase with ActiveAccountID=0, got active=%d phase=%s", rg.ActiveAccountID, rg.Phase)
	}
	_, _ = w.SyncAllDNSRecords(context.Background(), false)
	recDuringGap, _ := st.GetDNSRecord(groupDNS.ID)
	if recDuringGap.LastIP != a1.PublicIP || recDuringGap.LastStatus != "held" {
		t.Fatalf("expected DNS held with preserved LastIP during gap, got %+v", recDuringGap)
	}

	// 3. Test 3-try + 180s stall failover at 12:05 when a2 fails to start!
	w.pollAwaitingRotationsAt(context.Background(), t11) // settles a1 to Stopped
	mock.startErrFor[a2.InstanceID] = fmt.Errorf("StockEmpty")

	for i, secOffset := range []int{0, 60, 185} {
		rg, am = reloadMap()
		ts := time.Date(2026, 6, 15, 12, 5, 0, 0, app.BeijingLocation).Add(time.Duration(secOffset) * time.Second)
		_, rErr := w.reconcileOneRotation(context.Background(), rg, am, ts, 95, "KeepCharging", false)
		if rErr == nil {
			t.Fatalf("attempt %d expected start error", i+1)
		}
	}
	// Now on 4th patrol (after 3 tries + >=180s), a2 is marked stalled -> automatically fails over to healthy standby a1!
	rg, am = reloadMap()
	tFailover := time.Date(2026, 6, 15, 12, 9, 0, 0, app.BeijingLocation)
	if _, err := w.reconcileOneRotation(context.Background(), rg, am, tFailover, 95, "KeepCharging", false); err != nil {
		t.Fatalf("expected stall failover to a1 to succeed, got %v", err)
	}
	rg, _ = reloadMap()
	if rg.ActiveAccountID != a1.ID {
		t.Fatalf("expected failover to a1 (%d), got %d", a1.ID, rg.ActiveAccountID)
	}
	delete(mock.startErrFor, a2.InstanceID)
	_ = st.SetSetting(fmt.Sprint("stock_", a2.ID), "0")

	// 4. Test Monthly schedule + daily running window + Balance top-of-hour grid & OffAction ("keep" vs "stop")!
	_ = st.DeleteRotationGroup(dayGroupID)
	_ = st.SetInstanceStatus(a1.ID, "Running")
	_ = st.SetInstanceStatus(a2.ID, "Running")
	mock.instStatus[a1.InstanceID] = "Running"
	mock.instStatus[a2.InstanceID] = "Running"
	// Set a1 traffic=80GB, a2 traffic=10GB so diff=70GB >= 10GB.
	_, _ = st.DB.Exec(`UPDATE accounts SET traffic_used=80 WHERE id=?`, a1.ID)
	_, _ = st.DB.Exec(`UPDATE accounts SET traffic_used=10 WHERE id=?`, a2.ID)

	balCreated, err := st.SaveRotationGroup(app.RotationGroup{
		Name: "Bal-Grid", Mode: "balance", Enabled: true,
		BalanceDiffGB: 10, EvalIntervalHours: 3,
		Members: []app.RotationMember{
			{AccountID: a1.ID, Priority: 1, OffAction: "keep"}, // "只停不拉" — stay Running when off-duty!
			{AccountID: a2.ID, Priority: 2, OffAction: "stop"},
		},
	})
	if err != nil {
		t.Fatalf("SaveRotationGroup balance: %v", err)
	}
	balID := balCreated.ID
	// Force active = a1 initially and mark current 3h bucket [09:00, 12:00) already evaluated.
	t0930 := time.Date(2026, 6, 15, 9, 30, 0, 0, app.BeijingLocation)
	bucketStart, _ := balanceGridWindow(t0930, 3)
	_ = st.UpdateRotationActive(balID, a1.ID, "init", t0930)
	_ = st.SetSetting(balEvalKey(balID), fmt.Sprint(bucketStart))

	balGroup, _ := st.GetRotationGroup(balID)
	list, _ := st.LoadAccounts(false)
	am = map[int64]app.Account{list[0].ID: list[0], list[1].ID: list[1]}

	// At 10:15 (still inside 09:00..12:00 bucket) -> grid skips re-eval, keeps a1 (and stops off-duty a2 since a2 has OffAction="stop")!
	t1015 := time.Date(2026, 6, 15, 10, 15, 0, 0, app.BeijingLocation)
	if _, err := w.reconcileOneRotation(context.Background(), *balGroup, am, t1015, 95, "KeepCharging", false); err != nil {
		t.Fatal(err)
	}
	balGroup, _ = st.GetRotationGroup(balID)
	if balGroup.ActiveAccountID != a1.ID {
		t.Fatalf("expected balance grid to hold a1 until 12:00, got %d", balGroup.ActiveAccountID)
	}
	// Settle a2's Stopping -> Stopped transition via 10s fast poller before manual balance!
	w.pollAwaitingRotationsAt(context.Background(), t1015)

	// BalanceRotationNow ("立即均衡") bypasses grid immediately -> starts & switches to a2, while keeping a1 Running (OffAction="keep")!
	mock.stopped = nil
	balNote, err := w.BalanceRotationNow(context.Background(), balID)
	if err != nil {
		t.Fatalf("BalanceRotationNow: %v", err)
	}
	balGroup, _ = st.GetRotationGroup(balID)
	if balGroup.ActiveAccountID != a2.ID {
		t.Fatalf("expected BalanceRotationNow to switch to lower-usage a2 (%d), got %d (note=%q)", a2.ID, balGroup.ActiveAccountID, balNote)
	}
	if len(mock.stopped) != 0 {
		t.Fatalf("expected a1 with OffAction=keep NOT to be stopped, but stopped=%v", mock.stopped)
	}

	// 5. Verify Monthly Shift (1..31 days + gap day + daily window 08:00..22:00)!
	_ = st.DeleteRotationGroup(balID)
	monthCreated, err := st.SaveRotationGroup(app.RotationGroup{
		Name: "Monthly-Shift", Mode: "shift", Cycle: "month",
		WindowStart: "08:00", WindowEnd: "22:00", Enabled: true,
		Members: []app.RotationMember{
			{AccountID: a1.ID, StartDay: 1, EndDay: 15},
			{AccountID: a2.ID, StartDay: 18, EndDay: 31},
		},
	})
	if err != nil {
		t.Fatalf("SaveRotationGroup monthly: %v", err)
	}
	// Day 10 at 23:00 (outside 08:00..22:00 daily window) -> Phase="window_off"
	mg, _ := st.GetRotationGroup(monthCreated.ID)
	list, _ = st.LoadAccounts(false)
	am = map[int64]app.Account{list[0].ID: list[0], list[1].ID: list[1]}
	if _, err := w.reconcileOneRotation(context.Background(), *mg, am, time.Date(2026, 6, 10, 23, 0, 0, 0, app.BeijingLocation), 95, "KeepCharging", false); err != nil {
		t.Fatal(err)
	}
	mg, _ = st.GetRotationGroup(monthCreated.ID)
	if mg.Phase != "window_off" || mg.ActiveAccountID != 0 {
		t.Fatalf("expected window_off phase at 23:00, got phase=%s active=%d", mg.Phase, mg.ActiveAccountID)
	}
	// Day 16 at 12:00 (inside daily window, but gap day 16..17) -> Phase="gap"
	w.pollAwaitingRotationsAt(context.Background(), time.Date(2026, 6, 10, 23, 0, 0, 0, app.BeijingLocation))
	list, _ = st.LoadAccounts(false)
	am = map[int64]app.Account{list[0].ID: list[0], list[1].ID: list[1]}
	if _, err := w.reconcileOneRotation(context.Background(), *mg, am, time.Date(2026, 6, 16, 12, 0, 0, 0, app.BeijingLocation), 95, "KeepCharging", false); err != nil {
		t.Fatal(err)
	}
	mg, _ = st.GetRotationGroup(monthCreated.ID)
	if mg.Phase != "gap" || mg.ActiveAccountID != 0 {
		t.Fatalf("expected gap phase on day 16, got phase=%s active=%d", mg.Phase, mg.ActiveAccountID)
	}
	// Day 20 at 12:00 -> a2 on duty!
	list, _ = st.LoadAccounts(false)
	am = map[int64]app.Account{list[0].ID: list[0], list[1].ID: list[1]}
	if _, err := w.reconcileOneRotation(context.Background(), *mg, am, time.Date(2026, 6, 20, 12, 0, 0, 0, app.BeijingLocation), 95, "KeepCharging", false); err != nil {
		t.Fatal(err)
	}
	mg, _ = st.GetRotationGroup(monthCreated.ID)
	if mg.Phase != "normal" || mg.ActiveAccountID != a2.ID {
		t.Fatalf("expected a2 active on day 20, got phase=%s active=%d", mg.Phase, mg.ActiveAccountID)
	}
}

func TestProbeSharedBWOutlierGuardAndBarkEncryptedBackup(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	_ = st.UpsertAccount(app.Account{
		AccessKeyID: "AK-P", AccessKeySecret: "sec-ak", RegionID: "cn-hongkong",
		InstanceID: "i-probe-1", GroupKey: "gp", MaxTraffic: 200,
		InstanceStatus: "Running", CloudPresence: "present",
	})
	accs, _ := st.LoadAccounts(false)
	acc := accs[0]

	// 1. Probe eip (tx only) vs shared_bw (max(rx, tx)).
	p, err := st.EnsureProbeWithMode(acc.ID, acc.InstanceID, false, "eip")
	if err != nil || p.NetMode != "eip" {
		t.Fatalf("EnsureProbeWithMode: %+v %v", p, err)
	}
	now := time.Now()
	month := app.BillingNow(now).Format("2006-01")
	p, err = st.RecordProbeReport(acc.ID, month, "eth0", "vm1", "vnstat", 10*(1<<30), 50*(1<<30), 1000, now)
	if err != nil || p.EffectiveGB < 9.9 || p.EffectiveGB > 10.1 {
		t.Fatalf("eip mode must count outbound tx only (10 GB), got %.2f GB (err=%v)", p.EffectiveGB, err)
	}
	p, err = st.SetProbeNetMode(acc.ID, "shared_bw")
	if err != nil || p.NetMode != "shared_bw" || p.EffectiveGB < 49.9 || p.EffectiveGB > 50.1 {
		t.Fatalf("shared_bw mode must count max(rx, tx) = 50 GB, got %+v (err=%v)", p, err)
	}

	// 2. ProbeGuardValid outlier guard.
	if ProbeGuardValid(310, 10, 200, true) {
		t.Fatal("expected >1.5x quota (310 > 300) to be rejected as outlier")
	}
	if ProbeGuardValid(160, 50, 200, true) {
		t.Fatal("expected >3.0x API when API >= 20% quota (160 > 150, 50 >= 40) to be rejected")
	}
	if !ProbeGuardValid(120, 10, 200, true) {
		t.Fatal("when API < 20% quota (10 < 40), 120 GB <= 1.5x quota should be accepted (CDT API lag)")
	}

	// 3. Bark notification delivery, Basic Auth, URL normalization, and secret redaction.
	var gotAuthUser, gotAuthPass string
	var gotPayload map[string]any
	barkSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/push" {
			http.NotFound(w, r)
			return
		}
		gotAuthUser, gotAuthPass, _ = r.BasicAuth()
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotPayload)
		if gotPayload["title"] == "TRIGGER_ERR" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":401,"message":"invalid key devkey-secret-999 or pass basic-secret-888"}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":200,"message":"success"}`))
	}))
	defer barkSrv.Close()

	uHost := strings.TrimPrefix(barkSrv.URL, "http://")
	if err := notify.Bark(context.Background(), "http://buser:basic-secret-888@"+uHost+"/devkey-secret-999", "", "告警组", "alarm", "", "", "测试标题", "测试内容"); err != nil {
		t.Fatalf("Bark push failed: %v", err)
	}
	if gotAuthUser != "buser" || gotAuthPass != "basic-secret-888" || gotPayload["device_key"] != "devkey-secret-999" || gotPayload["group"] != "告警组" || gotPayload["sound"] != "alarm" {
		t.Fatalf("unexpected Bark request: user=%s pass=%s payload=%+v", gotAuthUser, gotAuthPass, gotPayload)
	}
	errBark := notify.Bark(context.Background(), barkSrv.URL, "devkey-secret-999", "", "", "buser", "basic-secret-888", "TRIGGER_ERR", "body")
	if errBark == nil || strings.Contains(errBark.Error(), "devkey-secret-999") || strings.Contains(errBark.Error(), "basic-secret-888") {
		t.Fatalf("Bark error must redact deviceKey and basicPass, got: %v", errBark)
	}

	// 4. Cross-machine Snapshot & RestoreSnapshot re-encryption for Bark secrets + keepalives + dns_records!
	setupTestDDNS(t, st)
	sealedBarkKey, _ := st.Seal("bark-key-xyz")
	sealedBarkPass, _ := st.Seal("bark-pass-xyz")
	_ = st.SetSetting("notify_bark_device_key", sealedBarkKey)
	_ = st.SetSetting("notify_bark_basic_pass", sealedBarkPass)
	_, _ = st.SaveKeepalive(app.KeepaliveRule{AccountID: acc.ID, Enabled: true, StartTime: "09:00", EndTime: "21:00"})
	_, _ = st.SaveDNSRecord(app.DNSRecord{Record: "@", TargetKind: "account", TargetID: acc.ID, TTL: 120})
	_, _ = st.CreateEIPReplacement(app.EIPReplacement{AccountID: acc.ID, InstanceID: acc.InstanceID, RegionID: acc.RegionID, State: "old_kept"}, nil)

	snapPath := filepath.Join(t.TempDir(), "snap.db")
	if err := st.Snapshot(snapPath); err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	// Open a brand-new Store on another directory (different random 32-byte master key!).
	st2, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()

	if err := st2.RestoreSnapshot(snapPath, st.EncryptionKey()); err != nil {
		t.Fatalf("RestoreSnapshot across keys: %v", err)
	}
	openKey, err := st2.OpenSecret(st2.GetSetting("notify_bark_device_key", ""))
	if err != nil || openKey != "bark-key-xyz" {
		t.Fatalf("expected re-encrypted Bark device_key='bark-key-xyz', got %q (%v)", openKey, err)
	}
	openPass, err := st2.OpenSecret(st2.GetSetting("notify_bark_basic_pass", ""))
	if err != nil || openPass != "bark-pass-xyz" {
		t.Fatalf("expected re-encrypted Bark basic_pass='bark-pass-xyz', got %q (%v)", openPass, err)
	}
	kas, _ := st2.ListKeepalives()
	if len(kas) != 1 || kas[acc.ID].StartTime != "09:00" {
		t.Fatalf("expected keepalive restored, got %+v", kas)
	}
	dRecs, _ := st2.ListDNSRecords()
	if len(dRecs) != 1 || dRecs[0].Record != "example.com" {
		t.Fatalf("expected apex DNS record restored as example.com, got %+v", dRecs)
	}
	eipTasks, _ := st2.ListActiveOrKeptEIPReplacements()
	if len(eipTasks) != 0 {
		t.Fatalf("ephemeral eip_replacements must be cleared on restore, got %+v", eipTasks)
	}
}
