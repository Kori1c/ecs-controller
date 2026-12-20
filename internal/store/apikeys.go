package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
)

func hashAPIKey(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func (s *Store) CreateAPIKey(name, scope string) (app.APIKey, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return app.APIKey{}, "", fmt.Errorf("API Key 名称不能为空")
	}
	if scope == "" {
		scope = "readonly"
	}
	if scope != "readonly" {
		return app.APIKey{}, "", fmt.Errorf("仅支持 readonly 只读权限")
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return app.APIKey{}, "", err
	}
	raw := "ecs_ro_" + base64.RawURLEncoding.EncodeToString(buf)
	prefix := raw
	if len(prefix) > 14 {
		prefix = prefix[:14] + "..."
	}
	now := time.Now().Unix()
	res, err := s.DB.Exec(
		`INSERT INTO api_keys(name,key_prefix,key_hash,scope,last_used_at,created_at) VALUES(?,?,?,?,0,?)`,
		name, prefix, hashAPIKey(raw), scope, now,
	)
	if err != nil {
		return app.APIKey{}, "", err
	}
	id, _ := res.LastInsertId()
	return app.APIKey{
		ID:        id,
		Name:      name,
		KeyPrefix: prefix,
		Scope:     scope,
		CreatedAt: now,
	}, raw, nil
}

func (s *Store) ListAPIKeys() ([]app.APIKey, error) {
	rows, err := s.DB.Query(`SELECT id,name,key_prefix,scope,COALESCE(last_used_at,0),created_at FROM api_keys ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []app.APIKey{}
	for rows.Next() {
		var k app.APIKey
		if err := rows.Scan(&k.ID, &k.Name, &k.KeyPrefix, &k.Scope, &k.LastUsedAt, &k.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) DeleteAPIKey(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM api_keys WHERE id=?`, id)
	return err
}

func (s *Store) VerifyAPIKey(raw string) (*app.APIKey, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false
	}
	var k app.APIKey
	err := s.DB.QueryRow(
		`SELECT id,name,key_prefix,scope,COALESCE(last_used_at,0),created_at FROM api_keys WHERE key_hash=? LIMIT 1`,
		hashAPIKey(raw),
	).Scan(&k.ID, &k.Name, &k.KeyPrefix, &k.Scope, &k.LastUsedAt, &k.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) || err != nil {
		return nil, false
	}
	now := time.Now().Unix()
	if now-k.LastUsedAt >= 30 {
		_, _ = s.DB.Exec(`UPDATE api_keys SET last_used_at=? WHERE id=?`, now, k.ID)
	}
	k.LastUsedAt = now
	return &k, true
}
