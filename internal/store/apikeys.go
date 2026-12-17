package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
)

func (s *Store) CreateAPIKey(name, scopes string) (string, *app.APIKeyRecord, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil, fmt.Errorf("API 密钥名称不能为空")
	}
	if len([]rune(name)) > 64 {
		return "", nil, fmt.Errorf("API 密钥名称不能超过 64 个字符")
	}
	normalizedScopes := normalizeScopes(scopes)
	rawKey, err := randomSecret("ecsk_", 24)
	if err != nil {
		return "", nil, err
	}
	prefix := rawKey
	if len(prefix) > 12 {
		prefix = prefix[:12] + "..."
	}
	now := time.Now().Unix()
	res, err := s.DB.Exec(`INSERT INTO api_keys(name,key_prefix,key_hash,scopes,last_used_at,created_at,revoked_at) VALUES(?,?,?,?,0,?,0)`,
		name, prefix, hashToken(rawKey), normalizedScopes, now)
	if err != nil {
		return "", nil, err
	}
	id, _ := res.LastInsertId()
	return rawKey, &app.APIKeyRecord{
		ID:        id,
		Name:      name,
		KeyPrefix: prefix,
		Scopes:    normalizedScopes,
		CreatedAt: now,
	}, nil
}

func normalizeScopes(scopes string) string {
	if scopes == "widget" {
		return "widget"
	}
	hasControl := false
	for _, part := range strings.Split(strings.ToLower(scopes), ",") {
		if strings.TrimSpace(part) == "control" {
			hasControl = true
		}
	}
	if hasControl {
		return "read,control"
	}
	return "read"
}

func (s *Store) VerifyAPIKey(rawKey, requiredScope string) (*app.APIKeyRecord, bool) {
	rawKey = strings.TrimSpace(rawKey)
	if rawKey == "" {
		return nil, false
	}
	var rec app.APIKeyRecord
	err := s.DB.QueryRow(`SELECT id,name,key_prefix,scopes,last_used_at,created_at,revoked_at FROM api_keys WHERE key_hash=? AND revoked_at=0 LIMIT 1`, hashToken(rawKey)).Scan(
		&rec.ID, &rec.Name, &rec.KeyPrefix, &rec.Scopes, &rec.LastUsedAt, &rec.CreatedAt, &rec.RevokedAt,
	)
	if errors.Is(err, sql.ErrNoRows) || err != nil {
		return nil, false
	}
	if requiredScope != "" && !scopeAllowed(rec.Scopes, requiredScope) {
		return nil, false
	}
	_, _ = s.DB.Exec(`UPDATE api_keys SET last_used_at=? WHERE id=?`, time.Now().Unix(), rec.ID)
	return &rec, true
}

func scopeAllowed(scopes, required string) bool {
	for _, part := range strings.Split(strings.ToLower(scopes), ",") {
		if strings.TrimSpace(part) == strings.ToLower(required) {
			return true
		}
	}
	return false
}

func (s *Store) ListAPIKeys() ([]app.APIKeyRecord, error) {
	rows, err := s.DB.Query(`SELECT id,name,key_prefix,scopes,last_used_at,created_at,revoked_at FROM api_keys ORDER BY revoked_at ASC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]app.APIKeyRecord, 0)
	for rows.Next() {
		var rec app.APIKeyRecord
		if err := rows.Scan(&rec.ID, &rec.Name, &rec.KeyPrefix, &rec.Scopes, &rec.LastUsedAt, &rec.CreatedAt, &rec.RevokedAt); err != nil {
			return nil, err
		}
		items = append(items, rec)
	}
	return items, rows.Err()
}

func (s *Store) RevokeAPIKey(id int64) error {
	_, err := s.DB.Exec(`UPDATE api_keys SET revoked_at=? WHERE id=?`, time.Now().Unix(), id)
	return err
}
