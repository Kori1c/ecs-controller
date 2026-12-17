package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
)

func TestRestoreSnapshotReencryptsToLocalKeyAcrossRestart(t *testing.T) {
	srcDir := t.TempDir()
	src, err := Open(srcDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := src.SetAdminPassword("backup-admin-pass"); err != nil {
		t.Fatal(err)
	}
	sealed, err := src.Seal("super-secret-ak")
	if err != nil {
		t.Fatal(err)
	}
	if err := src.SetSetting("ddns_cf_token", sealed); err != nil {
		t.Fatal(err)
	}
	if err := src.SaveGroups([]app.AccountGroup{{
		AccessKeyID:     "LTAI-SRC",
		AccessKeySecret: "src-secret-value",
		RegionID:        "cn-hongkong",
		MaxTraffic:      200,
		Remark:          "HK",
		SiteType:        "china",
	}}); err != nil {
		t.Fatal(err)
	}
	snapPath := filepath.Join(t.TempDir(), "snap.sqlite")
	if err := src.Snapshot(snapPath); err != nil {
		t.Fatal(err)
	}
	srcKey := src.EncryptionKey()
	src.Close()

	// Restore onto a brand-new machine with a DIFFERENT local disk key.
	dstDir := t.TempDir()
	dst, err := Open(dstDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := dst.RestoreSnapshot(snapPath, srcKey); err != nil {
		t.Fatalf("RestoreSnapshot failed: %v", err)
	}
	// Close and REOPEN using only the destination directory's disk key!
	dst.Close()

	reopened, err := Open(dstDir)
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	defer reopened.Close()

	gotToken, err := reopened.OpenSecret(reopened.GetSetting("ddns_cf_token", ""))
	if err != nil || gotToken != "super-secret-ak" {
		t.Fatalf("expected re-encrypted secret to survive restart, got %q err=%v", gotToken, err)
	}
	groups, err := reopened.LoadGroups()
	if err != nil || len(groups) != 1 || groups[0].AccessKeySecret != "src-secret-value" {
		t.Fatalf("expected restored group secret to survive restart, got %+v err=%v", groups, err)
	}
}

func TestLoadGroupsDoesNotWriteOnRead(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SaveGroups([]app.AccountGroup{{
		AccessKeyID:     "LTAI-NO-WRITE",
		AccessKeySecret: "secret-123",
		RegionID:        "cn-shanghai",
		MaxTraffic:      100,
	}}); err != nil {
		t.Fatal(err)
	}
	var rawBefore string
	if err := st.DB.QueryRow(`SELECT value FROM settings WHERE key='account_groups'`).Scan(&rawBefore); err != nil {
		t.Fatal(err)
	}
	if _, err := st.LoadGroups(); err != nil {
		t.Fatal(err)
	}
	var rawAfter string
	if err := st.DB.QueryRow(`SELECT value FROM settings WHERE key='account_groups'`).Scan(&rawAfter); err != nil {
		t.Fatal(err)
	}
	if rawBefore != rawAfter {
		t.Fatal("LoadGroups rewrote settings.account_groups on read")
	}
}

func TestTrafficProbeSpotRotationAPIKeysAndSessions(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if err := st.UpsertAccount(app.Account{
		AccessKeyID:     "LTAI-1",
		AccessKeySecret: "sec-1",
		RegionID:        "cn-hongkong",
		InstanceID:      "i-probe-1",
		MaxTraffic:      200,
		GroupKey:        "grp-1",
		InstanceStatus:  "Running",
		CloudPresence:   "present",
		PublicIP:        "203.0.113.4",
	}); err != nil {
		t.Fatal(err)
	}
	accounts, _ := st.LoadAccounts(false)
	accID := accounts[0].ID

	// 1. Traffic Probe
	probe, err := st.EnsureProbe(accID, "i-probe-1", false)
	if err != nil || probe.Token == "" {
		t.Fatalf("EnsureProbe failed: %+v err=%v", probe, err)
	}
	found, err := st.GetProbeByToken(probe.Token)
	if err != nil || found == nil || found.AccountID != accID {
		t.Fatalf("GetProbeByToken mismatch: %+v err=%v", found, err)
	}
	now := time.Now()
	month := app.BillingNow(now).Format("2006-01")
	updated, err := st.RecordProbeReport(accID, month, "eth0", "node1", "procfs", 10*(1024*1024*1024), 5*(1024*1024*1024), 1_000_000, now)
	if err != nil {
		t.Fatal(err)
	}
	if updated.EffectiveGB < 9.9 || updated.EffectiveGB > 10.1 || !updated.Online {
		t.Fatalf("unexpected probe report: %+v", updated)
	}
	if err := st.CalibrateProbe(accID, month, 15.0*1024*1024*1024); err != nil {
		t.Fatal(err)
	}
	cal, _ := st.GetProbeByAccount(accID)
	if cal.EffectiveGB < 14.9 || cal.EffectiveGB > 15.1 {
		t.Fatalf("expected calibrated effectiveGB ~15, got %v", cal.EffectiveGB)
	}

	// 2. Spot Template (preserves encrypted password on update)
	tpl, err := st.SaveSpotTemplate(app.SpotTemplate{
		AccountID:     accID,
		GroupKey:      "grp-1",
		InstanceID:    "i-probe-1",
		Enabled:       true,
		RegionID:      "cn-hongkong",
		InstanceType:  "ecs.e-c1m1.large",
		ImageID:       "debian_12",
		SpotStrategy:  "SpotAsPriceGo",
		LoginPassword: "SpotPass123!",
	})
	if err != nil || tpl.ID == 0 || tpl.LoginPassword != "SpotPass123!" {
		t.Fatalf("SaveSpotTemplate failed: %+v err=%v", tpl, err)
	}
	tpl.LoginPassword = ""
	tpl.Bandwidth = 200
	tpl2, err := st.SaveSpotTemplate(*tpl)
	if err != nil || tpl2.LoginPassword != "SpotPass123!" || tpl2.Bandwidth != 200 {
		t.Fatalf("expected SpotTemplate update to preserve password: %+v err=%v", tpl2, err)
	}

	// 3. Rotation Group
	rg, err := st.SaveRotationGroup(app.RotationGroup{
		Name:         "HK Pool",
		Mode:         "shift",
		Enabled:      true,
		ShiftHours:   6,
		DomainRecord: "hk.example.com",
		DNSMode:      "single_active",
		Members:      []app.RotationMember{{AccountID: accID, Priority: 1}},
	})
	if err != nil || rg.ID == 0 || len(rg.Members) != 1 {
		t.Fatalf("SaveRotationGroup failed: %+v err=%v", rg, err)
	}

	// 4. API Keys
	rawRead, recRead, err := st.CreateAPIKey("Widget", "read")
	if err != nil || rawRead == "" || recRead.ID == 0 {
		t.Fatalf("CreateAPIKey failed: %v", err)
	}
	if _, ok := st.VerifyAPIKey(rawRead, "read"); !ok {
		t.Fatal("read key should pass read scope")
	}
	if _, ok := st.VerifyAPIKey(rawRead, "control"); ok {
		t.Fatal("read-only key must not pass control scope")
	}
	if err := st.RevokeAPIKey(recRead.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.VerifyAPIKey(rawRead, "read"); ok {
		t.Fatal("revoked key must be rejected")
	}

	// 5. Multi-device Sessions
	_ = st.CreateSessionWithMeta("sess-aaa-11111111", "csrf-1", "198.51.100.1", "Safari", time.Hour)
	_ = st.CreateSessionWithMeta("sess-bbb-22222222", "csrf-2", "198.51.100.2", "Chrome", time.Hour)
	list, err := st.ListSessions("sess-aaa-11111111")
	if err != nil || len(list) != 2 {
		t.Fatalf("expected 2 sessions, got %+v err=%v", list, err)
	}
	if err := st.DeleteOtherSessions("sess-aaa-11111111"); err != nil {
		t.Fatal(err)
	}
	list, _ = st.ListSessions("sess-aaa-11111111")
	if len(list) != 1 || !list[0].Current {
		t.Fatalf("expected only current session left, got %+v", list)
	}

	// 6. Monotonic SetInstanceTraffic within same month
	if _, err := st.SetInstanceTraffic(accID, "i-probe-1", month, 20*(1024*1024*1024), now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	rec, err := st.SetInstanceTraffic(accID, "i-probe-1", month, 12*(1024*1024*1024), now.UnixMilli()+1000)
	if err != nil {
		t.Fatal(err)
	}
	if rec.TrafficBytes < 20*(1024*1024*1024) {
		t.Fatalf("expected SetInstanceTraffic to keep monotonic max in same month, got %v", rec.TrafficBytes)
	}
}
