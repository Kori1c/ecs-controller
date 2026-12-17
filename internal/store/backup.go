package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Core durable tables required in every backup (including legacy v1.x archives).
var backupTables = []string{
	"settings",
	"accounts",
	"logs",
	"traffic_hourly",
	"traffic_daily",
	"billing_cache",
	"instance_traffic_usage",
	"passkey_credentials",
}

// Optional newer durable tables included in backups and restored when present.
var optionalBackupTables = []string{
	"history_days", "cost_days", "cdt_live", "traffic_stops", "shared_billing_cache",
	"traffic_probes",
	"spot_templates",
	"rotation_groups",
	"rotation_members",
	"api_keys",
	"keepalives",
	"dns_records",
}

// Snapshot creates a consistent SQLite snapshot even while WAL mode is active.
func (s *Store) Snapshot(path string) error {
	if path == "" {
		return fmt.Errorf("snapshot path is empty")
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove old snapshot: %w", err)
	}
	if _, err := s.DB.Exec(`VACUUM INTO ?`, path); err != nil {
		return fmt.Errorf("create database snapshot: %w", err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		return fmt.Errorf("protect database snapshot: %w", err)
	}
	return nil
}

// RestoreSnapshot replaces durable rows in the current database and re-encrypts
// all restored secrets with this installation's on-disk encryption key inside
// the same SQLite transaction, making cross-machine restores restart-safe and
// backward-compatible with older backup schemas.
func (s *Store) RestoreSnapshot(path string, encryptionKey [32]byte) error {
	if path == "" {
		return fmt.Errorf("snapshot path is empty")
	}
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("snapshot is unavailable: %w", err)
	}

	source, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		return fmt.Errorf("open restore snapshot: %w", err)
	}
	source.SetMaxOpenConns(1)
	defer source.Close()
	var integrity string
	if err := source.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
		if err == nil {
			err = fmt.Errorf("integrity check returned %q", integrity)
		}
		return fmt.Errorf("invalid restore snapshot: %w", err)
	}
	for _, table := range backupTables {
		var count int
		if err := source.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&count); err != nil || count != 1 {
			if err == nil {
				err = fmt.Errorf("table %s is missing", table)
			}
			return fmt.Errorf("unsupported restore snapshot: %w", err)
		}
	}

	sourceTableExists := map[string]bool{}
	for _, table := range append(append([]string(nil), backupTables...), optionalBackupTables...) {
		var count int
		if err := source.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&count); err == nil && count == 1 {
			sourceTableExists[table] = true
		}
	}

	sourceCols := map[string][]string{}
	for table, exists := range sourceTableExists {
		if !exists {
			continue
		}
		cols, err := tableColumnIntersection(source, s.DB, table)
		if err != nil {
			return fmt.Errorf("inspect columns for %s: %w", table, err)
		}
		sourceCols[table] = cols
	}
	_ = source.Close()

	if _, err := s.DB.Exec(`ATTACH DATABASE ? AS restore_source`, path); err != nil {
		return fmt.Errorf("attach restore snapshot: %w", err)
	}
	detached := false
	defer func() {
		if !detached {
			_, _ = s.DB.Exec(`DETACH DATABASE restore_source`)
		}
	}()

	tx, err := s.DB.Begin()
	if err != nil {
		return fmt.Errorf("begin restore: %w", err)
	}
	rollback := func(cause error) error {
		_ = tx.Rollback()
		return fmt.Errorf("restore database: %w", cause)
	}

	allDurable := append(append([]string(nil), backupTables...), optionalBackupTables...)
	for _, table := range allDurable {
		if _, err := tx.Exec(`DELETE FROM ` + table); err != nil {
			return rollback(err)
		}
		if !sourceTableExists[table] || len(sourceCols[table]) == 0 {
			continue
		}
		colList := strings.Join(sourceCols[table], ",")
		if _, err := tx.Exec(`INSERT INTO ` + table + ` (` + colList + `) SELECT ` + colList + ` FROM restore_source.` + table); err != nil {
			return rollback(err)
		}
	}
	// Never revive runtime sessions or in-flight jobs from an old backup.
	for _, table := range []string{"sessions", "login_attempts", "passkey_challenges", "telegram_action_tokens", "jobs", "ecs_create_tasks", "eip_replacements", "telegram_bot_state", "deliveries", "handoff_members"} {
		if _, err := tx.Exec(`DELETE FROM ` + table); err != nil {
			return rollback(err)
		}
	}

	// Atomically re-encrypt all restored secrets from the backup key to this
	// installation's persistent disk encryption key.
	localKey := s.EncryptionKey()
	if localKey != encryptionKey {
		if err := reencryptRestoredSecrets(tx, encryptionKey, localKey); err != nil {
			return rollback(err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit restore: %w", err)
	}
	if _, err := s.DB.Exec(`DETACH DATABASE restore_source`); err != nil {
		return fmt.Errorf("detach restore snapshot: %w", err)
	}
	detached = true
	return nil
}

func tableColumnIntersection(srcDB, dstDB *sql.DB, table string) ([]string, error) {
	readCols := func(db *sql.DB) ([]string, error) {
		rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var cols []string
		for rows.Next() {
			var cid int
			var name, ctype string
			var notnull, pk int
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
				return nil, err
			}
			cols = append(cols, name)
		}
		return cols, rows.Err()
	}
	srcCols, err := readCols(srcDB)
	if err != nil {
		return nil, err
	}
	dstCols, err := readCols(dstDB)
	if err != nil {
		return nil, err
	}
	dstSet := make(map[string]bool, len(dstCols))
	for _, col := range dstCols {
		dstSet[col] = true
	}
	common := make([]string, 0, len(srcCols))
	for _, col := range srcCols {
		if dstSet[col] {
			common = append(common, col)
		}
	}
	return common, nil
}

func reencryptRestoredSecrets(tx *sql.Tx, fromKey, toKey [32]byte) error {
	reencryptValue := func(val string) (string, bool, error) {
		if val == "" || !strings.HasPrefix(val, "ENC1") {
			return val, false, nil
		}
		plain, err := OpenSecretWithKey(val, fromKey)
		if err != nil {
			return "", false, err
		}
		sealed, err := SealWithKey(plain, toKey)
		if err != nil {
			return "", false, err
		}
		return sealed, true, nil
	}

	reencryptColumn := func(table, idCol, secretCol string) error {
		rows, err := tx.Query(`SELECT ` + idCol + `,` + secretCol + ` FROM ` + table + ` WHERE ` + secretCol + ` LIKE 'ENC1%'`)
		if err != nil {
			return err
		}
		type item struct {
			id  any
			val string
		}
		var list []item
		for rows.Next() {
			var id any
			var val string
			if err := rows.Scan(&id, &val); err != nil {
				rows.Close()
				return err
			}
			list = append(list, item{id: id, val: val})
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, it := range list {
			sealed, changed, err := reencryptValue(it.val)
			if err != nil {
				return fmt.Errorf("re-encrypt %s.%s: %w", table, secretCol, err)
			}
			if changed {
				if _, err := tx.Exec(`UPDATE `+table+` SET `+secretCol+`=? WHERE `+idCol+`=?`, sealed, it.id); err != nil {
					return err
				}
			}
		}
		return nil
	}

	if err := reencryptColumn("accounts", "id", "access_key_secret"); err != nil {
		return err
	}
	if err := reencryptColumn("passkey_credentials", "id", "credential_data"); err != nil {
		return err
	}
	if err := reencryptColumn("traffic_probes", "id", "token_encrypted"); err != nil {
		return err
	}
	if err := reencryptColumn("spot_templates", "id", "login_password"); err != nil {
		return err
	}

	// Re-encrypt scalar secret settings.
	if err := reencryptColumn("settings", "key", "value"); err != nil {
		return err
	}

	// Re-encrypt JSON map values inside settings.account_group_secrets.
	var rawGroupSecrets string
	err := tx.QueryRow(`SELECT value FROM settings WHERE key='account_group_secrets'`).Scan(&rawGroupSecrets)
	if err == nil && strings.TrimSpace(rawGroupSecrets) != "" {
		var secretMap map[string]string
		if json.Unmarshal([]byte(rawGroupSecrets), &secretMap) == nil && len(secretMap) > 0 {
			changed := false
			for k, v := range secretMap {
				sealed, c, err := reencryptValue(v)
				if err != nil {
					return fmt.Errorf("re-encrypt account_group_secrets[%s]: %w", k, err)
				}
				if c {
					secretMap[k] = sealed
					changed = true
				}
			}
			if changed {
				encoded, err := json.Marshal(secretMap)
				if err != nil {
					return err
				}
				if _, err := tx.Exec(`UPDATE settings SET value=? WHERE key='account_group_secrets'`, string(encoded)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// BackupTables returns a copy for manifest and compatibility checks outside the
// store package.
func BackupTables() []string {
	return append(append([]string(nil), backupTables...), optionalBackupTables...)
}
