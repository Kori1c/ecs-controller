package store

import (
	"fmt"
	"strings"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
)

func (s *Store) ListDNSBindings() ([]app.DNSBinding, error) {
	rows, err := s.DB.Query(
		`SELECT id,account_id,hostname,COALESCE(record_type,'A'),COALESCE(proxied,0),COALESCE(enabled,1),COALESCE(last_ip,''),COALESCE(last_synced_at,0),COALESCE(last_error,''),created_at,updated_at
		 FROM dns_bindings ORDER BY account_id ASC, id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []app.DNSBinding{}
	for rows.Next() {
		var b app.DNSBinding
		var proxied, enabled int
		if err := rows.Scan(&b.ID, &b.AccountID, &b.Hostname, &b.RecordType, &proxied, &enabled, &b.LastIP, &b.LastSyncedAt, &b.LastError, &b.CreatedAt, &b.UpdatedAt); err != nil {
			return nil, err
		}
		b.Proxied = proxied != 0
		b.Enabled = enabled != 0
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) ListDNSBindingsByAccount(accountID int64) ([]app.DNSBinding, error) {
	all, err := s.ListDNSBindings()
	if err != nil {
		return nil, err
	}
	out := []app.DNSBinding{}
	for _, b := range all {
		if b.AccountID == accountID {
			out = append(out, b)
		}
	}
	return out, nil
}

func (s *Store) UpsertDNSBinding(b app.DNSBinding) (app.DNSBinding, error) {
	b.Hostname = strings.ToLower(strings.TrimSpace(b.Hostname))
	if b.Hostname == "" {
		return b, fmt.Errorf("域名或子域名不能为空")
	}
	if b.AccountID <= 0 {
		return b, fmt.Errorf("请选择有效的关联实例")
	}
	if b.RecordType == "" {
		b.RecordType = "A"
	}
	now := time.Now().Unix()
	if b.CreatedAt == 0 {
		b.CreatedAt = now
	}
	b.UpdatedAt = now
	if b.ID > 0 {
		_, err := s.DB.Exec(
			`UPDATE dns_bindings SET account_id=?,hostname=?,record_type=?,proxied=?,enabled=?,updated_at=? WHERE id=?`,
			b.AccountID, b.Hostname, b.RecordType, boolInt(b.Proxied), boolInt(b.Enabled), b.UpdatedAt, b.ID,
		)
		return b, err
	}
	res, err := s.DB.Exec(
		`INSERT INTO dns_bindings(account_id,hostname,record_type,proxied,enabled,last_ip,last_synced_at,last_error,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		b.AccountID, b.Hostname, b.RecordType, boolInt(b.Proxied), boolInt(b.Enabled), b.LastIP, b.LastSyncedAt, b.LastError, b.CreatedAt, b.UpdatedAt,
	)
	if err != nil {
		return b, err
	}
	if id, err := res.LastInsertId(); err == nil {
		b.ID = id
	}
	return b, nil
}

func (s *Store) DeleteDNSBinding(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM dns_bindings WHERE id=?`, id)
	return err
}

func (s *Store) UpdateDNSBindingSync(id int64, ip, syncErr string) error {
	now := time.Now().Unix()
	if syncErr == "" {
		_, err := s.DB.Exec(`UPDATE dns_bindings SET last_ip=?,last_synced_at=?,last_error='',updated_at=? WHERE id=?`, ip, now, now, id)
		return err
	}
	_, err := s.DB.Exec(`UPDATE dns_bindings SET last_error=?,updated_at=? WHERE id=?`, syncErr, now, id)
	return err
}
