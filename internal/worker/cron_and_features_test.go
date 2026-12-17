package worker

import (
	"context"
	"testing"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/store"
)

func TestCronParserAndWindow(t *testing.T) {
	if err := ValidateCron("0 9 * * 1-5"); err != nil {
		t.Fatalf("expected valid weekday cron, got %v", err)
	}
	if err := ValidateCron("*/15 8-22 * * 0,6"); err != nil {
		t.Fatalf("expected valid step/list cron, got %v", err)
	}
	if err := ValidateCron("bad cron"); err == nil {
		t.Fatal("expected invalid cron error")
	}
	if err := ValidateCron("61 9 * * *"); err == nil {
		t.Fatal("expected minute out-of-range error")
	}

	// Monday 2026-06-01 09:12 should match "0 9 * * 1-5" within 30-min window
	mon := time.Date(2026, 6, 1, 9, 12, 0, 0, app.BeijingLocation)
	ok, slot := CronTriggeredInWindow("0 9 * * 1-5", mon, 30)
	if !ok || slot != "2026-06-01T09:00" {
		t.Fatalf("expected match at 09:00, got ok=%v slot=%q", ok, slot)
	}
	// Sunday 2026-05-31 09:05 should NOT match 1-5
	sun := time.Date(2026, 5, 31, 9, 5, 0, 0, app.BeijingLocation)
	if ok, _ := CronTriggeredInWindow("0 9 * * 1-5", sun, 30); ok {
		t.Fatal("weekday-only cron must not match Sunday")
	}
	if !weekdayAllowed("1,3,5", time.Wednesday) || weekdayAllowed("1,3,5", time.Thursday) {
		t.Fatal("weekdayAllowed mismatch")
	}
}

type advancedStubClient struct {
	cloud.Client
	unassociated []string
	associated   []string
	blockedSG    []string
	unblockedSG  []string
	started      []string
	stopped      []string
}

func (c *advancedStubClient) DescribeInstance(ctx context.Context, region, id string) (*cloud.Instance, error) {
	return &cloud.Instance{ID: id, Status: "Running", PublicIP: "192.0.2.10"}, nil
}

func (c *advancedStubClient) StartInstance(ctx context.Context, region, instanceID string) error {
	c.started = append(c.started, instanceID)
	return nil
}

func (c *advancedStubClient) StopInstance(ctx context.Context, region, instanceID, mode string) error {
	c.stopped = append(c.stopped, instanceID)
	return nil
}

func (c *advancedStubClient) StopInstanceWithOptions(ctx context.Context, region, instanceID, mode string, forceStop bool) error {
	c.stopped = append(c.stopped, instanceID)
	return nil
}

func (c *advancedStubClient) RebootInstance(ctx context.Context, region, instanceID string, forceStop bool) error {
	return nil
}

func (c *advancedStubClient) ModifyBandwidth(ctx context.Context, region, instanceID, publicIPMode, eipAllocID string, bandwidth int) error {
	return nil
}

func (c *advancedStubClient) DescribeInstanceVncURL(ctx context.Context, region, instanceID string) (string, error) {
	return "https://g.alicdn.com/aliyun/ecs-console-vnc2/index.html", nil
}

func (c *advancedStubClient) BlockSecurityGroupEgress(ctx context.Context, region, sgID string) error {
	c.blockedSG = append(c.blockedSG, sgID)
	return nil
}

func (c *advancedStubClient) UnblockSecurityGroupEgress(ctx context.Context, region, sgID string) error {
	c.unblockedSG = append(c.unblockedSG, sgID)
	return nil
}

func (c *advancedStubClient) WaitEIPStatus(ctx context.Context, region, allocID, targetStatus string, timeout time.Duration) error {
	return nil
}

func (c *advancedStubClient) WaitInstanceReady(ctx context.Context, region, instanceID string, timeout time.Duration) error {
	return nil
}

func (c *advancedStubClient) UnassociateEIP(ctx context.Context, region, allocID string) error {
	c.unassociated = append(c.unassociated, allocID)
	return nil
}

func (c *advancedStubClient) AssociateEIP(ctx context.Context, region, allocID, instanceID string) error {
	c.associated = append(c.associated, allocID+":"+instanceID)
	return nil
}

func TestSoftBreakerExecuteAndRecover(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	_ = st.UpsertAccount(app.Account{
		AccessKeyID:     "LTAI-SB",
		AccessKeySecret: "sec",
		RegionID:        "cn-hongkong",
		InstanceID:      "i-sb-1",
		GroupKey:        "grp-sb",
		MaxTraffic:      200,
		PublicIPMode:    "eip",
		EIPAllocationID: "eip-123",
		EIPAddress:      "203.0.113.8",
		SecurityGroupID: "sg-123",
		InstanceStatus:  "Running",
		CloudPresence:   "present",
	})
	accs, _ := st.LoadAccounts(false)
	acc := accs[0]
	cli := &advancedStubClient{}
	w := &Worker{Store: st, Cloud: cli}

	// Test EIP unbind soft breaker + recovery
	_, acted, err := w.executeProtectionAction(context.Background(), cli, &acc, time.Now(), "unbind_eip_and_notify", "KeepCharging", false, "test")
	if err != nil || !acted || acc.SoftBreakerState != "eip_unbound" || len(cli.unassociated) != 1 {
		t.Fatalf("unbind_eip failed: acted=%v state=%q unassoc=%v err=%v", acted, acc.SoftBreakerState, cli.unassociated, err)
	}
	if err := RecoverSoftBreaker(context.Background(), st, cli, &acc); err != nil {
		t.Fatalf("RecoverSoftBreaker eip failed: %v", err)
	}
	if acc.SoftBreakerState != "" || len(cli.associated) != 1 {
		t.Fatalf("expected eip re-associated, state=%q assoc=%v", acc.SoftBreakerState, cli.associated)
	}

	// Test Security Group egress block + recovery
	_, acted, err = w.executeProtectionAction(context.Background(), cli, &acc, time.Now(), "block_sg_and_notify", "KeepCharging", false, "test")
	if err != nil || !acted || acc.SoftBreakerState != "sg_blocked" || len(cli.blockedSG) != 1 {
		t.Fatalf("block_sg failed: acted=%v state=%q blocked=%v err=%v", acted, acc.SoftBreakerState, cli.blockedSG, err)
	}
	if err := RecoverSoftBreaker(context.Background(), st, cli, &acc); err != nil {
		t.Fatalf("RecoverSoftBreaker sg failed: %v", err)
	}
	if acc.SoftBreakerState != "" || len(cli.unblockedSG) != 1 {
		t.Fatalf("expected sg unblocked, state=%q unblocked=%v", acc.SoftBreakerState, cli.unblockedSG)
	}
}

func TestRotationGroupShiftAndFailover(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	_ = st.UpsertAccount(app.Account{
		AccessKeyID: "AK1", AccessKeySecret: "S1", RegionID: "cn-hongkong", InstanceID: "i-rot-1",
		GroupKey: "g1", MaxTraffic: 200, TrafficUsed: 50, PublicIP: "198.51.100.1", InstanceStatus: "Running", CloudPresence: "present",
	})
	_ = st.UpsertAccount(app.Account{
		AccessKeyID: "AK2", AccessKeySecret: "S2", RegionID: "cn-hongkong", InstanceID: "i-rot-2",
		GroupKey: "g2", MaxTraffic: 200, TrafficUsed: 10, PublicIP: "198.51.100.2", InstanceStatus: "Stopped", CloudPresence: "present",
	})
	accs, _ := st.LoadAccounts(false)
	var id1, id2 int64
	for _, a := range accs {
		if a.InstanceID == "i-rot-1" {
			id1 = a.ID
		} else {
			id2 = a.ID
		}
	}

	rg, err := st.SaveRotationGroup(app.RotationGroup{
		Name:       "HK Shift",
		Mode:       "shift",
		Enabled:    true,
		ShiftHours: 4,
		Members: []app.RotationMember{
			{AccountID: id1, Priority: 1},
			{AccountID: id2, Priority: 2},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = st.UpdateRotationActive(rg.ID, id1, "init", time.Now().Add(-5*time.Hour))

	cli := &advancedStubClient{}
	w := &Worker{Store: st, Cloud: cli}
	w.reconcileRotations(context.Background(), time.Now(), 95, "KeepCharging")

	updated, _ := st.GetRotationGroup(rg.ID)
	if updated.ActiveAccountID != id2 {
		t.Fatalf("expected shift to rotate active from %d to %d, got %d", id1, id2, updated.ActiveAccountID)
	}
	if len(cli.started) != 1 || cli.started[0] != "i-rot-2" {
		t.Fatalf("expected i-rot-2 started, got %v", cli.started)
	}
	if len(cli.stopped) != 1 || cli.stopped[0] != "i-rot-1" {
		t.Fatalf("expected i-rot-1 stopped, got %v", cli.stopped)
	}
}
