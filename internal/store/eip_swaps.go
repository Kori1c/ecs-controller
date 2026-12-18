package store

import (
	"database/sql"
	"errors"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
)

func (s *Store) CreateEIPSwap(swap app.EIPSwap) (app.EIPSwap, error) {
	now := time.Now().Unix()
	if swap.CreatedAt == 0 {
		swap.CreatedAt = now
	}
	if swap.UpdatedAt == 0 {
		swap.UpdatedAt = now
	}
	if swap.Status == "" {
		swap.Status = "pending_confirm"
	}
	res, err := s.DB.Exec(
		`INSERT INTO eip_swaps(account_id,instance_id,region_id,old_allocation_id,old_ip,new_allocation_id,new_ip,bandwidth_package_id,profile_json,status,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		swap.AccountID, swap.InstanceID, swap.RegionID, swap.OldAllocationID, swap.OldIP, swap.NewAllocationID, swap.NewIP, swap.BandwidthPackageID, swap.ProfileJSON, swap.Status, swap.CreatedAt, swap.UpdatedAt,
	)
	if err != nil {
		return swap, err
	}
	id, err := res.LastInsertId()
	if err == nil {
		swap.ID = id
	}
	return swap, nil
}

func (s *Store) PendingEIPSwapByAccount(accountID int64) (*app.EIPSwap, error) {
	var sw app.EIPSwap
	err := s.DB.QueryRow(
		`SELECT id,account_id,instance_id,region_id,old_allocation_id,COALESCE(old_ip,''),new_allocation_id,COALESCE(new_ip,''),COALESCE(bandwidth_package_id,''),COALESCE(profile_json,''),status,created_at,updated_at
		 FROM eip_swaps WHERE account_id=? AND status='pending_confirm' ORDER BY id DESC LIMIT 1`, accountID,
	).Scan(&sw.ID, &sw.AccountID, &sw.InstanceID, &sw.RegionID, &sw.OldAllocationID, &sw.OldIP, &sw.NewAllocationID, &sw.NewIP, &sw.BandwidthPackageID, &sw.ProfileJSON, &sw.Status, &sw.CreatedAt, &sw.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sw, nil
}

func (s *Store) ListPendingEIPSwaps() (map[int64]app.EIPSwap, error) {
	rows, err := s.DB.Query(
		`SELECT id,account_id,instance_id,region_id,old_allocation_id,COALESCE(old_ip,''),new_allocation_id,COALESCE(new_ip,''),COALESCE(bandwidth_package_id,''),COALESCE(profile_json,''),status,created_at,updated_at
		 FROM eip_swaps WHERE status='pending_confirm' ORDER BY id DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]app.EIPSwap{}
	for rows.Next() {
		var sw app.EIPSwap
		if err := rows.Scan(&sw.ID, &sw.AccountID, &sw.InstanceID, &sw.RegionID, &sw.OldAllocationID, &sw.OldIP, &sw.NewAllocationID, &sw.NewIP, &sw.BandwidthPackageID, &sw.ProfileJSON, &sw.Status, &sw.CreatedAt, &sw.UpdatedAt); err != nil {
			return nil, err
		}
		if _, exists := out[sw.AccountID]; !exists {
			out[sw.AccountID] = sw
		}
	}
	return out, rows.Err()
}

func (s *Store) GetEIPSwap(id int64) (*app.EIPSwap, error) {
	var sw app.EIPSwap
	err := s.DB.QueryRow(
		`SELECT id,account_id,instance_id,region_id,old_allocation_id,COALESCE(old_ip,''),new_allocation_id,COALESCE(new_ip,''),COALESCE(bandwidth_package_id,''),COALESCE(profile_json,''),status,created_at,updated_at
		 FROM eip_swaps WHERE id=? LIMIT 1`, id,
	).Scan(&sw.ID, &sw.AccountID, &sw.InstanceID, &sw.RegionID, &sw.OldAllocationID, &sw.OldIP, &sw.NewAllocationID, &sw.NewIP, &sw.BandwidthPackageID, &sw.ProfileJSON, &sw.Status, &sw.CreatedAt, &sw.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sw, nil
}

func (s *Store) UpdateEIPSwapStatus(id int64, status string) error {
	_, err := s.DB.Exec(`UPDATE eip_swaps SET status=?,updated_at=? WHERE id=?`, status, time.Now().Unix(), id)
	return err
}
