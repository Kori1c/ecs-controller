package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
)

func IsActiveEIPState(state string) bool {
	switch state {
	case "preparing", "allocating", "switching", "sync_dns", "cleanup_old", "rolling_back", "releasing_old":
		return true
	default:
		return false
	}
}

func (s *Store) AccountHasCriticalEIPSwitch(accountID int64) bool {
	if accountID <= 0 {
		return false
	}
	var count int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM eip_replacements WHERE account_id=? AND state IN ('preparing','allocating','switching','sync_dns','cleanup_old','rolling_back','releasing_old')`, accountID).Scan(&count)
	return err == nil && count > 0
}

func (s *Store) CreateEIPReplacement(r app.EIPReplacement, dnsSnapshot map[string]string) (*app.EIPReplacement, error) {
	s.ActionMu.Lock()
	defer s.ActionMu.Unlock()
	var existingCount int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM eip_replacements WHERE account_id=? AND state NOT IN ('completed','rolled_back','failed')`, r.AccountID).Scan(&existingCount); err != nil {
		return nil, err
	}
	if existingCount > 0 {
		return nil, fmt.Errorf("该实例已有未完成的换 IP 任务或待处理的旧 IP，请先完成回退或释放")
	}
	now := time.Now().Unix()
	if r.CreatedAt == 0 {
		r.CreatedAt = now
	}
	r.UpdatedAt = now
	if r.State == "" {
		r.State = "preparing"
	}
	if r.ClientToken == "" {
		tok, _ := randomSecret("eip-", 16)
		r.ClientToken = tok
	}
	if len(r.Steps) == 0 {
		r.Steps = []app.EIPStep{{Time: now, Stage: r.State, Status: "info", Message: "已创建一键更换 IP 任务"}}
	}
	profileRaw, _ := json.Marshal(r.Profile)
	stepsRaw, _ := json.Marshal(r.Steps)
	if dnsSnapshot == nil {
		dnsSnapshot = map[string]string{}
	}
	snapRaw, _ := json.Marshal(dnsSnapshot)
	res, err := s.DB.Exec(`INSERT INTO eip_replacements(
		account_id,instance_id,region_id,state,keep_old,old_allocation_id,old_ip,new_allocation_id,new_ip,
		bandwidth_package_id,old_left_package,new_joined_package,client_token,profile_json,steps_json,dns_snapshot_json,
		last_error,attempts,retry_at,created_at,updated_at
	) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.AccountID, r.InstanceID, r.RegionID, r.State, boolInt(r.KeepOld), r.OldAllocationID, r.OldIP, r.NewAllocationID, r.NewIP,
		r.BandwidthPackageID, boolInt(r.OldLeftPackage), boolInt(r.NewJoinedPackage), r.ClientToken, string(profileRaw), string(stepsRaw), string(snapRaw),
		r.LastError, r.Attempts, r.RetryAt, r.CreatedAt, r.UpdatedAt)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	out, _, err := s.GetEIPReplacementByID(id)
	return out, err
}

const eipSelectCols = `id,account_id,instance_id,region_id,state,keep_old,COALESCE(old_allocation_id,''),COALESCE(old_ip,''),COALESCE(new_allocation_id,''),COALESCE(new_ip,''),COALESCE(bandwidth_package_id,''),COALESCE(old_left_package,0),COALESCE(new_joined_package,0),COALESCE(client_token,''),COALESCE(profile_json,'{}'),COALESCE(steps_json,'[]'),COALESCE(dns_snapshot_json,'{}'),COALESCE(last_error,''),COALESCE(attempts,0),COALESCE(retry_at,0),COALESCE(created_at,0),COALESCE(updated_at,0)`

func scanEIPReplacement(scanner interface{ Scan(...any) error }) (*app.EIPReplacement, map[string]string, error) {
	var r app.EIPReplacement
	var keepOld, oldLeft, newJoined int
	var profileRaw, stepsRaw, snapRaw string
	err := scanner.Scan(
		&r.ID, &r.AccountID, &r.InstanceID, &r.RegionID, &r.State, &keepOld, &r.OldAllocationID, &r.OldIP, &r.NewAllocationID, &r.NewIP,
		&r.BandwidthPackageID, &oldLeft, &newJoined, &r.ClientToken, &profileRaw, &stepsRaw, &snapRaw,
		&r.LastError, &r.Attempts, &r.RetryAt, &r.CreatedAt, &r.UpdatedAt,
	)
	if err != nil {
		return nil, nil, err
	}
	r.KeepOld = keepOld != 0
	r.OldLeftPackage = oldLeft != 0
	r.NewJoinedPackage = newJoined != 0
	_ = json.Unmarshal([]byte(profileRaw), &r.Profile)
	_ = json.Unmarshal([]byte(stepsRaw), &r.Steps)
	if r.Steps == nil {
		r.Steps = []app.EIPStep{}
	}
	snap := map[string]string{}
	_ = json.Unmarshal([]byte(snapRaw), &snap)
	return &r, snap, nil
}

func (s *Store) GetEIPReplacementByID(id int64) (*app.EIPReplacement, map[string]string, error) {
	row := s.DB.QueryRow(`SELECT `+eipSelectCols+` FROM eip_replacements WHERE id=? LIMIT 1`, id)
	r, snap, err := scanEIPReplacement(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	return r, snap, err
}

func (s *Store) GetLatestEIPReplacement(accountID int64) (*app.EIPReplacement, map[string]string, error) {
	row := s.DB.QueryRow(`SELECT `+eipSelectCols+` FROM eip_replacements WHERE account_id=? ORDER BY id DESC LIMIT 1`, accountID)
	r, snap, err := scanEIPReplacement(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	return r, snap, err
}

func (s *Store) ListActiveOrKeptEIPReplacements() (map[int64]app.EIPReplacement, error) {
	rows, err := s.DB.Query(`SELECT ` + eipSelectCols + ` FROM eip_replacements WHERE state NOT IN ('completed','rolled_back','failed') ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]app.EIPReplacement{}
	for rows.Next() {
		r, _, scanErr := scanEIPReplacement(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out[r.AccountID] = *r
	}
	return out, rows.Err()
}

func (s *Store) ListDueEIPReplacements(now int64) ([]app.EIPReplacement, error) {
	rows, err := s.DB.Query(`SELECT `+eipSelectCols+` FROM eip_replacements WHERE state IN ('preparing','allocating','switching','sync_dns','cleanup_old','rolling_back','releasing_old') AND COALESCE(retry_at,0)<=? ORDER BY id ASC`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]app.EIPReplacement, 0)
	for rows.Next() {
		r, _, scanErr := scanEIPReplacement(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func (s *Store) SaveEIPReplacement(r app.EIPReplacement, dnsSnapshot map[string]string) error {
	r.UpdatedAt = time.Now().Unix()
	profileRaw, _ := json.Marshal(r.Profile)
	stepsRaw, _ := json.Marshal(r.Steps)
	if dnsSnapshot == nil {
		_, prevSnap, _ := s.GetEIPReplacementByID(r.ID)
		dnsSnapshot = prevSnap
		if dnsSnapshot == nil {
			dnsSnapshot = map[string]string{}
		}
	}
	snapRaw, _ := json.Marshal(dnsSnapshot)
	_, err := s.DB.Exec(`UPDATE eip_replacements SET
		state=?,keep_old=?,old_allocation_id=?,old_ip=?,new_allocation_id=?,new_ip=?,
		bandwidth_package_id=?,old_left_package=?,new_joined_package=?,profile_json=?,steps_json=?,dns_snapshot_json=?,
		last_error=?,attempts=?,retry_at=?,updated_at=?
		WHERE id=?`,
		r.State, boolInt(r.KeepOld), r.OldAllocationID, r.OldIP, r.NewAllocationID, r.NewIP,
		r.BandwidthPackageID, boolInt(r.OldLeftPackage), boolInt(r.NewJoinedPackage), string(profileRaw), string(stepsRaw), string(snapRaw),
		r.LastError, r.Attempts, r.RetryAt, r.UpdatedAt, r.ID)
	return err
}
