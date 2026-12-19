package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
)

func (s *Store) SaveKeepalive(rule app.KeepaliveRule) (*app.KeepaliveRule, error) {
	if rule.AccountID <= 0 {
		return nil, fmt.Errorf("请选择有效实例")
	}
	acc, err := s.Account(rule.AccountID, false)
	if err != nil || acc == nil {
		return nil, fmt.Errorf("实例不存在")
	}
	rule.StartTime = strings.TrimSpace(rule.StartTime)
	rule.EndTime = strings.TrimSpace(rule.EndTime)
	if rule.StartTime != "" || rule.EndTime != "" {
		if rule.StartTime == "" {
			rule.StartTime = "00:00"
		}
		if rule.EndTime == "" {
			rule.EndTime = "24:00"
		}
		if _, err := app.ParseClockMinutes(rule.StartTime, false); err != nil {
			return nil, fmt.Errorf("起始时间无效: %w", err)
		}
		if _, err := app.ParseClockMinutes(rule.EndTime, true); err != nil {
			return nil, fmt.Errorf("结束时间无效: %w", err)
		}
	}
	if rule.StartDay < 0 || rule.StartDay > 31 || rule.EndDay < 0 || rule.EndDay > 31 {
		return nil, fmt.Errorf("每月运行日期范围应在 1–31 日之间")
	}
	if rule.StartDay > 0 || rule.EndDay > 0 {
		if rule.StartDay == 0 {
			rule.StartDay = 1
		}
		if rule.EndDay == 0 {
			rule.EndDay = 31
		}
		if rule.StartDay > rule.EndDay {
			return nil, fmt.Errorf("每月运行窗口起始日不能大于结束日")
		}
	}
	if rule.Enabled {
		inRot, rotErr := s.AccountInEnabledRotation(rule.AccountID)
		if rotErr != nil {
			return nil, rotErr
		}
		if inRot {
			return nil, fmt.Errorf("该实例已在启用的编排组中，无法同时开启单机保活")
		}
	}
	now := time.Now().Unix()
	_, err = s.DB.Exec(`INSERT INTO keepalives(account_id,enabled,start_time,end_time,start_day,end_day,updated_at)
		VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(account_id) DO UPDATE SET enabled=excluded.enabled,start_time=excluded.start_time,end_time=excluded.end_time,start_day=excluded.start_day,end_day=excluded.end_day,updated_at=excluded.updated_at`,
		rule.AccountID, boolInt(rule.Enabled), rule.StartTime, rule.EndTime, rule.StartDay, rule.EndDay, now)
	if err != nil {
		return nil, err
	}
	return s.GetKeepalive(rule.AccountID)
}

func (s *Store) GetKeepalive(accountID int64) (*app.KeepaliveRule, error) {
	var r app.KeepaliveRule
	var enabled int
	err := s.DB.QueryRow(`SELECT account_id,enabled,COALESCE(start_time,''),COALESCE(end_time,''),COALESCE(start_day,0),COALESCE(end_day,0),COALESCE(last_check_at,0),COALESCE(last_start_at,0),COALESCE(last_stop_at,0),COALESCE(last_note,''),COALESCE(updated_at,0) FROM keepalives WHERE account_id=?`, accountID).
		Scan(&r.AccountID, &enabled, &r.StartTime, &r.EndTime, &r.StartDay, &r.EndDay, &r.LastCheckAt, &r.LastStartAt, &r.LastStopAt, &r.LastNote, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.Enabled = enabled != 0
	r.InWindow = app.InKeepaliveWindow(time.Now(), r)
	return &r, nil
}

func (s *Store) ListKeepalives() (map[int64]app.KeepaliveRule, error) {
	rows, err := s.DB.Query(`SELECT account_id,enabled,COALESCE(start_time,''),COALESCE(end_time,''),COALESCE(start_day,0),COALESCE(end_day,0),COALESCE(last_check_at,0),COALESCE(last_start_at,0),COALESCE(last_stop_at,0),COALESCE(last_note,''),COALESCE(updated_at,0) FROM keepalives`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]app.KeepaliveRule{}
	now := time.Now()
	for rows.Next() {
		var r app.KeepaliveRule
		var enabled int
		if err := rows.Scan(&r.AccountID, &enabled, &r.StartTime, &r.EndTime, &r.StartDay, &r.EndDay, &r.LastCheckAt, &r.LastStartAt, &r.LastStopAt, &r.LastNote, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.Enabled = enabled != 0
		r.InWindow = app.InKeepaliveWindow(now, r)
		out[r.AccountID] = r
	}
	return out, rows.Err()
}

func (s *Store) DeleteKeepalive(accountID int64) error {
	_, err := s.DB.Exec(`DELETE FROM keepalives WHERE account_id=?`, accountID)
	return err
}

func (s *Store) UpdateKeepaliveRuntime(accountID int64, checkAt, startAt, stopAt int64, note string) error {
	_, err := s.DB.Exec(`UPDATE keepalives SET
		last_check_at=CASE WHEN ?>0 THEN ? ELSE last_check_at END,
		last_start_at=CASE WHEN ?>0 THEN ? ELSE last_start_at END,
		last_stop_at=CASE WHEN ?>0 THEN ? ELSE last_stop_at END,
		last_note=CASE WHEN ?<>'' THEN ? ELSE last_note END
		WHERE account_id=?`,
		checkAt, checkAt, startAt, startAt, stopAt, stopAt, note, note, accountID)
	return err
}

func (s *Store) SetPreferredStopMode(accountID int64, mode string) error {
	mode = strings.TrimSpace(mode)
	switch mode {
	case "", "StopCharging", "KeepCharging":
	default:
		return fmt.Errorf("无效的停机模式: %s", mode)
	}
	_, err := s.DB.Exec(`UPDATE accounts SET preferred_stop_mode=? WHERE id=?`, mode, accountID)
	return err
}

func (s *Store) ReorderAccounts(orderedIDs []int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range orderedIDs {
		if id <= 0 {
			continue
		}
		if _, err := tx.Exec(`UPDATE accounts SET sort_order=? WHERE id=?`, i+1, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
