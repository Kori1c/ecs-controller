package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/nacl/secretbox"
)

// These tables contain durable user data. Runtime sessions, jobs and one-time
// challenges are intentionally excluded from backups and recreated empty.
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

var optionalBackupTables = []string{
	"eip_swaps",
	"dns_bindings",
	"api_keys",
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

// RestoreSnapshot replaces durable rows in the current database without
// replacing the open SQLite file. This keeps the running server consistent and
// lets the caller invalidate sessions in the same transaction.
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

	if _, err := s.DB.Exec(`ATTACH DATABASE ? AS restore_source`, path); err != nil {
		return fmt.Errorf("attach restore snapshot: %w", err)
	}
	detached := false
	defer func() {
		if !detached {
			_, _ = s.DB.Exec(`DETACH DATABASE restore_source`)
		}
	}()

	tableColLists := make(map[string]string, len(backupTables))
	for _, table := range backupTables {
		targetCols, err := tableColumns(s.DB, "main", table)
		if err != nil {
			return fmt.Errorf("restore database: %w", err)
		}
		sourceCols, err := tableColumns(s.DB, "restore_source", table)
		if err != nil {
			return fmt.Errorf("restore database: %w", err)
		}
		cols := commonColumns(targetCols, sourceCols)
		if len(cols) == 0 {
			return fmt.Errorf("restore database: table %s has no compatible columns", table)
		}
		quotedCols := make([]string, len(cols))
		for i, col := range cols {
			quotedCols[i] = quoteSQLiteIdentifier(col)
		}
		tableColLists[table] = strings.Join(quotedCols, ",")
	}
	optionalColLists := make(map[string]string, len(optionalBackupTables))
	for _, table := range optionalBackupTables {
		var count int
		if err := source.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&count); err != nil || count != 1 {
			continue
		}
		targetCols, err := tableColumns(s.DB, "main", table)
		if err != nil {
			continue
		}
		sourceCols, err := tableColumns(s.DB, "restore_source", table)
		if err != nil {
			continue
		}
		cols := commonColumns(targetCols, sourceCols)
		if len(cols) == 0 {
			continue
		}
		quotedCols := make([]string, len(cols))
		for i, col := range cols {
			quotedCols[i] = quoteSQLiteIdentifier(col)
		}
		optionalColLists[table] = strings.Join(quotedCols, ",")
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return fmt.Errorf("begin restore: %w", err)
	}
	rollback := func(cause error) error {
		_ = tx.Rollback()
		return fmt.Errorf("restore database: %w", cause)
	}
	for _, table := range backupTables {
		colList := tableColLists[table]
		if _, err := tx.Exec(`DELETE FROM ` + table); err != nil {
			return rollback(err)
		}
		if _, err := tx.Exec(`INSERT INTO ` + table + ` (` + colList + `) SELECT ` + colList + ` FROM restore_source.` + table); err != nil {
			return rollback(err)
		}
	}
	for _, table := range optionalBackupTables {
		if _, err := tx.Exec(`DELETE FROM ` + table); err != nil {
			return rollback(err)
		}
		if colList := optionalColLists[table]; colList != "" {
			if _, err := tx.Exec(`INSERT INTO ` + table + ` (` + colList + `) SELECT ` + colList + ` FROM restore_source.` + table); err != nil {
				return rollback(err)
			}
		}
	}
	// Never revive sessions or an in-flight operation from an old backup.
	for _, table := range []string{"sessions", "login_attempts", "passkey_challenges", "telegram_action_tokens", "jobs", "ecs_create_tasks", "telegram_bot_state"} {
		if _, err := tx.Exec(`DELETE FROM ` + table); err != nil {
			return rollback(err)
		}
	}
	localKey := s.EncryptionKey()
	if err := rekeyRestoredSecrets(tx, encryptionKey, localKey); err != nil {
		return rollback(err)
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

func quoteSQLiteIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func tableColumns(db *sql.DB, schema, table string) ([]string, error) {
	query := `PRAGMA ` + quoteSQLiteIdentifier(schema) + `.table_info(` + quoteSQLiteIdentifier(table) + `)`
	rows, err := db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("inspect columns for %s.%s: %w", schema, table, err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			return nil, fmt.Errorf("scan columns for %s.%s: %w", schema, table, err)
		}
		cols = append(cols, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate columns for %s.%s: %w", schema, table, err)
	}
	return cols, nil
}

func commonColumns(targetCols, sourceCols []string) []string {
	sourceSet := make(map[string]struct{}, len(sourceCols))
	for _, col := range sourceCols {
		sourceSet[col] = struct{}{}
	}
	common := make([]string, 0, len(targetCols))
	for _, col := range targetCols {
		if _, ok := sourceSet[col]; ok {
			common = append(common, col)
		}
	}
	return common
}

func rekeySecret(value string, oldKey, newKey [32]byte) (string, error) {
	if value == "" || !strings.HasPrefix(value, "ENC1") {
		return value, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, "ENC1"))
	if err != nil || len(raw) < 24 {
		return "", fmt.Errorf("invalid encrypted value")
	}
	var nonce [24]byte
	copy(nonce[:], raw[:24])
	plain, ok := secretbox.Open(nil, raw[24:], &nonce, &oldKey)
	if !ok {
		return "", fmt.Errorf("unable to decrypt restored secret")
	}
	var newNonce [24]byte
	if _, err := rand.Read(newNonce[:]); err != nil {
		return "", err
	}
	ciphertext := secretbox.Seal(nil, plain, &newNonce, &newKey)
	sealedRaw := append(newNonce[:], ciphertext...)
	return "ENC1" + base64.StdEncoding.EncodeToString(sealedRaw), nil
}

func rekeyRestoredSecrets(tx *sql.Tx, oldKey, newKey [32]byte) error {
	if oldKey == newKey {
		return nil
	}

	type idValue struct {
		id    int64
		value string
	}
	type keyValue struct {
		key   string
		value string
	}

	// 1. accounts.access_key_secret
	rows, err := tx.Query(`SELECT id, access_key_secret FROM accounts WHERE access_key_secret LIKE 'ENC1%'`)
	if err != nil {
		return fmt.Errorf("query restored account secrets: %w", err)
	}
	var accountRows []idValue
	for rows.Next() {
		var item idValue
		if err := rows.Scan(&item.id, &item.value); err != nil {
			rows.Close()
			return fmt.Errorf("scan restored account secret: %w", err)
		}
		accountRows = append(accountRows, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate restored account secrets: %w", err)
	}
	rows.Close()
	for _, item := range accountRows {
		rekeyed, err := rekeySecret(item.value, oldKey, newKey)
		if err != nil {
			return fmt.Errorf("rekey account %d secret: %w", item.id, err)
		}
		if _, err := tx.Exec(`UPDATE accounts SET access_key_secret=? WHERE id=?`, rekeyed, item.id); err != nil {
			return fmt.Errorf("update rekeyed account %d secret: %w", item.id, err)
		}
	}

	// 2. settings.value (direct ENC1 values)
	rows, err = tx.Query(`SELECT key, value FROM settings WHERE value LIKE 'ENC1%'`)
	if err != nil {
		return fmt.Errorf("query restored secret settings: %w", err)
	}
	var settingRows []keyValue
	for rows.Next() {
		var item keyValue
		if err := rows.Scan(&item.key, &item.value); err != nil {
			rows.Close()
			return fmt.Errorf("scan restored secret setting: %w", err)
		}
		settingRows = append(settingRows, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate restored secret settings: %w", err)
	}
	rows.Close()
	for _, item := range settingRows {
		rekeyed, err := rekeySecret(item.value, oldKey, newKey)
		if err != nil {
			return fmt.Errorf("rekey setting %s: %w", item.key, err)
		}
		if _, err := tx.Exec(`UPDATE settings SET value=? WHERE key=?`, rekeyed, item.key); err != nil {
			return fmt.Errorf("update rekeyed setting %s: %w", item.key, err)
		}
	}

	// 3. settings.value for key = 'account_group_secrets'
	var groupSecretsRaw string
	err = tx.QueryRow(`SELECT value FROM settings WHERE key='account_group_secrets'`).Scan(&groupSecretsRaw)
	if err != nil && err != sql.ErrNoRows {
		return fmt.Errorf("read restored account_group_secrets: %w", err)
	}
	if err == nil && strings.TrimSpace(groupSecretsRaw) != "" {
		var groupSecrets map[string]string
		if unmarshalErr := json.Unmarshal([]byte(groupSecretsRaw), &groupSecrets); unmarshalErr != nil {
			return fmt.Errorf("decode restored account_group_secrets: %w", unmarshalErr)
		}
		changed := false
		for k, v := range groupSecrets {
			if strings.HasPrefix(v, "ENC1") {
				rekeyed, rekeyErr := rekeySecret(v, oldKey, newKey)
				if rekeyErr != nil {
					return fmt.Errorf("rekey group secret %s: %w", k, rekeyErr)
				}
				groupSecrets[k] = rekeyed
				changed = true
			}
		}
		if changed {
			updatedRaw, marshalErr := json.Marshal(groupSecrets)
			if marshalErr != nil {
				return fmt.Errorf("encode rekeyed account_group_secrets: %w", marshalErr)
			}
			if _, execErr := tx.Exec(`UPDATE settings SET value=? WHERE key='account_group_secrets'`, string(updatedRaw)); execErr != nil {
				return fmt.Errorf("update rekeyed account_group_secrets: %w", execErr)
			}
		}
	}

	// 4. passkey_credentials.credential_data
	rows, err = tx.Query(`SELECT id, credential_data FROM passkey_credentials WHERE credential_data LIKE 'ENC1%'`)
	if err != nil {
		return fmt.Errorf("query restored passkey credentials: %w", err)
	}
	var passkeyRows []idValue
	for rows.Next() {
		var item idValue
		if err := rows.Scan(&item.id, &item.value); err != nil {
			rows.Close()
			return fmt.Errorf("scan restored passkey credential: %w", err)
		}
		passkeyRows = append(passkeyRows, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate restored passkey credentials: %w", err)
	}
	rows.Close()
	for _, item := range passkeyRows {
		rekeyed, err := rekeySecret(item.value, oldKey, newKey)
		if err != nil {
			return fmt.Errorf("rekey passkey credential %d: %w", item.id, err)
		}
		if _, err := tx.Exec(`UPDATE passkey_credentials SET credential_data=? WHERE id=?`, rekeyed, item.id); err != nil {
			return fmt.Errorf("update rekeyed passkey credential %d: %w", item.id, err)
		}
	}

	return nil
}

// BackupTables returns a copy for manifest and compatibility checks outside the
// store package.
func BackupTables() []string {
	return append([]string(nil), backupTables...)
}
