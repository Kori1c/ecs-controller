package store

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/Kori1c/ecs-controller/internal/app"
)

func TestSnapshotAndRestoreKeepsDurableDataAndDropsRuntimeState(t *testing.T) {
	source, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if err := source.SetSetting("app_name", "示例控制台"); err != nil {
		t.Fatal(err)
	}
	if err := source.SaveGroups([]app.AccountGroup{{GroupKey: "group-a", AccessKeyID: "ak", AccessKeySecret: "secret", RegionID: "cn-hongkong", MaxTraffic: 200}}); err != nil {
		t.Fatal(err)
	}
	if err := source.UpsertAccount(app.Account{AccessKeyID: "ak", AccessKeySecret: "secret", RegionID: "cn-hongkong", GroupKey: "group-a", InstanceID: "i-source", InstanceStatus: "Running"}); err != nil {
		t.Fatal(err)
	}
	if err := source.SavePasskeyCredential("credential", `{"id":"credential"}`); err != nil {
		t.Fatal(err)
	}

	snapshot := filepath.Join(t.TempDir(), "snapshot.sqlite")
	if err := source.Snapshot(snapshot); err != nil {
		t.Fatal(err)
	}

	target, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	if err := target.SetSetting("app_name", "旧控制台"); err != nil {
		t.Fatal(err)
	}
	if err := target.CreateSession("runtime-session", "csrf", 0); err != nil {
		t.Fatal(err)
	}
	if err := target.RestoreSnapshot(snapshot, source.EncryptionKey()); err != nil {
		t.Fatal(err)
	}
	if got := target.GetSetting("app_name", ""); got != "示例控制台" {
		t.Fatalf("app name=%q, want restored value", got)
	}
	groups, err := target.LoadGroups()
	if err != nil || len(groups) != 1 || groups[0].AccessKeySecret != "secret" {
		t.Fatalf("groups=%#v err=%v", groups, err)
	}
	accounts, err := target.LoadAccounts(false)
	if err != nil || len(accounts) != 1 || accounts[0].InstanceID != "i-source" {
		t.Fatalf("accounts=%#v err=%v", accounts, err)
	}
	if target.PasskeyCount() != 1 {
		t.Fatalf("passkey count=%d, want 1", target.PasskeyCount())
	}
	if _, ok := target.Session("runtime-session"); ok {
		t.Fatal("runtime session was restored")
	}
}

func TestRestoreSnapshotSurvivesReopenAcrossDifferentKeys(t *testing.T) {
	source, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()

	if err := source.SaveGroups([]app.AccountGroup{{GroupKey: "group-a", AccessKeyID: "ak-1", AccessKeySecret: "group-secret-1", RegionID: "cn-hongkong", MaxTraffic: 200}}); err != nil {
		t.Fatal(err)
	}
	if err := source.UpsertAccount(app.Account{AccessKeyID: "ak-1", AccessKeySecret: "acc-secret-1", RegionID: "cn-hongkong", GroupKey: "group-a", InstanceID: "i-source", InstanceStatus: "Running"}); err != nil {
		t.Fatal(err)
	}
	sealedToken, err := source.Seal("tg-bot-token-123")
	if err != nil {
		t.Fatal(err)
	}
	if err := source.SetSetting("notify_tg_token", sealedToken); err != nil {
		t.Fatal(err)
	}
	if err := source.SavePasskeyCredential("cred-1", `{"id":"cred-1"}`); err != nil {
		t.Fatal(err)
	}

	snapshot := filepath.Join(t.TempDir(), "snapshot.sqlite")
	if err := source.Snapshot(snapshot); err != nil {
		t.Fatal(err)
	}

	targetDir := t.TempDir()
	target, err := Open(targetDir)
	if err != nil {
		t.Fatal(err)
	}
	targetOriginalKey := target.EncryptionKey()
	diskKeyBefore, err := os.ReadFile(filepath.Join(targetDir, ".secret_encryption.key"))
	if err != nil {
		t.Fatal(err)
	}

	if err := target.RestoreSnapshot(snapshot, source.EncryptionKey()); err != nil {
		target.Close()
		t.Fatal(err)
	}
	if target.EncryptionKey() != targetOriginalKey {
		target.Close()
		t.Fatal("target in-memory key should remain unchanged after rekeyed restore")
	}
	if err := target.Close(); err != nil {
		t.Fatal(err)
	}

	diskKeyAfter, err := os.ReadFile(filepath.Join(targetDir, ".secret_encryption.key"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(diskKeyBefore, diskKeyAfter) {
		t.Fatal("target .secret_encryption.key on disk changed unexpectedly")
	}

	reopened, err := Open(targetDir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	groups, err := reopened.LoadGroups()
	if err != nil || len(groups) != 1 || groups[0].AccessKeySecret != "group-secret-1" {
		t.Fatalf("reopened groups=%#v err=%v", groups, err)
	}
	accounts, err := reopened.LoadAccounts(false)
	if err != nil || len(accounts) != 1 || accounts[0].AccessKeySecret != "acc-secret-1" {
		t.Fatalf("reopened accounts=%#v err=%v", accounts, err)
	}
	openedToken, err := reopened.OpenSecret(reopened.GetSetting("notify_tg_token", ""))
	if err != nil || openedToken != "tg-bot-token-123" {
		t.Fatalf("reopened token=%q err=%v", openedToken, err)
	}
	creds, err := reopened.PasskeyCredentials()
	if err != nil || len(creds) != 1 || creds[0].Data != `{"id":"cred-1"}` {
		t.Fatalf("reopened passkey=%#v err=%v", creds, err)
	}
}

func TestRestoreSnapshotHandlesSubsetColumns(t *testing.T) {
	source, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := source.SetSetting("app_name", "旧版结构备份"); err != nil {
		source.Close()
		t.Fatal(err)
	}
	if err := source.UpsertAccount(app.Account{AccessKeyID: "ak-sub", AccessKeySecret: "sec-sub", RegionID: "cn-hongkong", GroupKey: "g-sub", InstanceID: "i-sub", InstanceStatus: "Running"}); err != nil {
		source.Close()
		t.Fatal(err)
	}
	snapshot := filepath.Join(t.TempDir(), "subset.sqlite")
	if err := source.Snapshot(snapshot); err != nil {
		source.Close()
		t.Fatal(err)
	}
	sourceKey := source.EncryptionKey()
	source.Close()

	// Simulate an older snapshot where accounts lacked newer columns like os_name.
	snapDB, err := sql.Open("sqlite", snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := snapDB.Exec(`ALTER TABLE accounts DROP COLUMN os_name`); err != nil {
		snapDB.Close()
		t.Fatal(err)
	}
	if err := snapDB.Close(); err != nil {
		t.Fatal(err)
	}

	target, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	if err := target.RestoreSnapshot(snapshot, sourceKey); err != nil {
		t.Fatalf("RestoreSnapshot with subset columns failed: %v", err)
	}
	accounts, err := target.LoadAccounts(false)
	if err != nil || len(accounts) != 1 || accounts[0].InstanceID != "i-sub" || accounts[0].AccessKeySecret != "sec-sub" {
		t.Fatalf("restored subset accounts=%#v err=%v", accounts, err)
	}
}
