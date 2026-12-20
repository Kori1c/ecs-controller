package worker

import (
	"context"
	"testing"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/store"
)

type stopFallbackCloud struct {
	fakeCloud
	modes []string
}

func (f *stopFallbackCloud) StopInstance(_ context.Context, _ string, _ string, mode string) error {
	f.modes = append(f.modes, mode)
	if mode == "StopCharging" {
		return &cloud.APIError{Code: "UnsupportedFeature.StoppedMode", Message: "StopCharging not supported"}
	}
	f.stopped++
	return nil
}

func TestStopChargingAutoFallbackToKeepCharging(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := &stopFallbackCloud{}
	w := &Worker{Store: s, Cloud: c}
	acc := app.Account{ID: 1, RegionID: "cn-hongkong", InstanceID: "i-1", InstanceStatus: "Running", MaxTraffic: 100}

	ok := w.applyTrafficProtection(context.Background(), c, &acc, time.Now(), 95, "stop_and_notify", "StopCharging", 98, true, false, false)
	if !ok {
		t.Fatal("applyTrafficProtection returned false")
	}
	if len(c.modes) != 2 || c.modes[0] != "StopCharging" || c.modes[1] != "KeepCharging" || c.stopped != 1 {
		t.Fatalf("expected fallback from StopCharging to KeepCharging, modes=%v stopped=%d", c.modes, c.stopped)
	}
	if acc.InstanceStatus != "Stopping" {
		t.Fatalf("expected Stopping status, got %q", acc.InstanceStatus)
	}
}

func TestParseWarningLevelsAndHighSampleConfirmation(t *testing.T) {
	if _, err := ParseWarningLevels("80,60", 95); err == nil {
		t.Fatal("unsorted warning levels must fail")
	}
	if _, err := ParseWarningLevels("50,95", 95); err == nil {
		t.Fatal("warning level >= threshold must fail")
	}
	levels, err := ParseWarningLevels("50, 75，85", 95)
	if err != nil || len(levels) != 3 {
		t.Fatalf("ParseWarningLevels=(%v,%v)", levels, err)
	}

	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_ = s.SetSetting("high_sample_confirm", "1")
	_ = s.SetSetting("traffic_warnings", "50,75,85")

	c := &fakeCloud{}
	w := &Worker{Store: s, Cloud: c}
	acc := app.Account{ID: 7, AccessKeyID: "ak", RegionID: "cn-hk", GroupKey: "g1", InstanceID: "i-7", InstanceStatus: "Running", MaxTraffic: 100}

	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	// First CMS spike above 95% records evidence and defers stop.
	w.applyTrafficProtection(context.Background(), c, &acc, t0, 95, "stop_and_notify", "KeepCharging", 96, true, false, false)
	if c.stopped != 0 || !w.hasPendingHighSample(acc.ID, t0.Add(30*time.Second)) {
		t.Fatalf("expected first CMS spike to wait for confirmation (stopped=%d)", c.stopped)
	}
	// Second CMS reading 30s later confirms and triggers stop.
	w.applyTrafficProtection(context.Background(), c, &acc, t0.Add(30*time.Second), 95, "stop_and_notify", "KeepCharging", 96, true, false, false)
	if c.stopped != 1 || w.hasPendingHighSample(acc.ID, t0.Add(40*time.Second)) {
		t.Fatalf("expected second CMS reading to confirm stop (stopped=%d)", c.stopped)
	}
}

func TestEvaluateRunWindow(t *testing.T) {
	// Overnight window 20:00 - 06:00 on day 15: active on day 15 22:00 and day 16 02:00, inactive day 16 10:00.
	in1, active1 := EvaluateRunWindow(time.Date(2026, 2, 15, 22, 0, 0, 0, time.UTC), true, "20:00", "06:00", "15")
	in2, _ := EvaluateRunWindow(time.Date(2026, 2, 16, 2, 0, 0, 0, time.UTC), true, "20:00", "06:00", "15")
	in3, _ := EvaluateRunWindow(time.Date(2026, 2, 16, 10, 0, 0, 0, time.UTC), true, "20:00", "06:00", "15")
	if !active1 || !in1 || !in2 || in3 {
		t.Fatalf("overnight window mismatch: in1=%v in2=%v in3=%v active=%v", in1, in2, in3, active1)
	}

	// Short month (Feb 28) aligns configured day 31 to month-end, and supports 24:00 end time.
	inFebEnd, _ := EvaluateRunWindow(time.Date(2026, 2, 28, 23, 30, 0, 0, time.UTC), true, "08:00", "24:00", "31")
	if !inFebEnd {
		t.Fatal("expected day 31 to align with Feb 28 and 24:00")
	}

	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := &fakeCloud{}
	w := &Worker{Store: s, Cloud: c}
	acc := app.Account{ID: 1, RegionID: "cn-hk", InstanceID: "i-win", InstanceStatus: "Running", WindowEnabled: true, WindowDailyStart: "08:00", WindowDailyEnd: "18:00"}
	if outside := w.runInstanceWindow(context.Background(), c, &acc, time.Date(2026, 12, 18, 23, 0, 0, 0, time.UTC), "KeepCharging"); !outside || c.stopped != 1 {
		t.Fatalf("expected silent stop outside window (outside=%v stopped=%d)", outside, c.stopped)
	}
}

func TestSoftFuseEIPAndRecovery(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := &fakeCloud{}
	w := &Worker{Store: s, Cloud: c}
	acc := app.Account{
		ID:              10,
		AccessKeyID:     "ak",
		RegionID:        "cn-hongkong",
		GroupKey:        "gk",
		InstanceID:      "i-fuse",
		InstanceStatus:  "Running",
		MaxTraffic:      100,
		PublicIPMode:    "eip",
		EIPAllocationID: "eip-123",
		EIPAddress:      "47.242.9.9",
		PublicIP:        "47.242.9.9",
		EIPManaged:      true,
	}
	_ = s.UpsertAccount(acc)

	w.applyTrafficProtection(context.Background(), c, &acc, time.Now(), 95, "soft_fuse_eip", "KeepCharging", 97, true, false, false)
	if c.stopped != 0 || c.unassociated != 1 || c.released != 0 || acc.SoftFuseState != "eip" {
		t.Fatalf("expected EIP unassociate without stopping or releasing: stopped=%d unassoc=%d released=%d state=%q", c.stopped, c.unassociated, c.released, acc.SoftFuseState)
	}
	restoredIP, _, err := cloud.RestoreSoftFuse(context.Background(), c, acc)
	if err != nil || restoredIP != "47.242.9.9" {
		t.Fatalf("RestoreSoftFuse=(%q,%v)", restoredIP, err)
	}
}
