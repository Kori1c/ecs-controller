package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
)

// A stop request only records intent. A subsequent DescribeInstances read
// must see Stopped before we acknowledge completion. Multiple RAM keys for
// the same physical ECS share this record. It is never a queue of cloud writes.
type TrafficStop struct {
	FirstAt, RequestedAt int64
	Phase                string
}

func (s *Store) TrafficStop(a app.Account, now time.Time) (v TrafficStop, err error) {
	err = s.DB.QueryRow(`SELECT first_at,requested_at,phase FROM traffic_stops WHERE region=? AND instance=? AND month=?`, a.RegionID, a.InstanceID, app.BillingNow(now).Format("2006-01")).Scan(&v.FirstAt, &v.RequestedAt, &v.Phase)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

// ArmTrafficStop commits the automatic-start interlock *before* the RPC.
// Callers serialize all changes to the record with ActionMu.
func (s *Store) ArmTrafficStop(a app.Account, now time.Time) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	month := app.BillingNow(now).Format("2006-01")
	res, err := tx.Exec(blockTrafficSQL, a.RegionID, a.InstanceID, a.GroupKey)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return fmt.Errorf("无法锁定目标实例")
	}
	_, err = tx.Exec(`INSERT INTO traffic_stops(region,instance,month,first_at,requested_at,phase) VALUES(?,?,?,?,?,'pending')
 ON CONFLICT(region,instance) DO UPDATE SET first_at=CASE WHEN month=excluded.month THEN first_at ELSE excluded.first_at END, month=excluded.month,requested_at=excluded.requested_at,phase='pending'`, a.RegionID, a.InstanceID, month, now.Unix(), now.Unix())
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SetTrafficStopPhase(a app.Account, now time.Time, phase string) error {
	_, err := s.DB.Exec(`UPDATE traffic_stops SET phase=? WHERE region=? AND instance=? AND month=?`, phase, a.RegionID, a.InstanceID, app.BillingNow(now).Format("2006-01"))
	return err
}

// ResolveTrafficStop updates only the status and the matching attempt, never
// a newer manual action or any quota, account credentials or network settings.
func (s *Store) ResolveTrafficStop(a app.Account, now time.Time, requestedAt int64) (bool, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM traffic_stops WHERE region=? AND instance=? AND month=? AND requested_at=?`, a.RegionID, a.InstanceID, app.BillingNow(now).Format("2006-01"), requestedAt)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	if _, err = tx.Exec(`UPDATE accounts SET instance_status='Stopped',last_seen_at=MAX(COALESCE(last_seen_at,0),?) WHERE region_id=? AND instance_id=? AND is_deleted=0 AND instance_status NOT IN ('Starting','Releasing') AND COALESCE(last_seen_at,0)<=?`, now.Unix(), a.RegionID, a.InstanceID, now.Unix()); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *Store) PendingTrafficStops(now time.Time) ([]int64, error) {
	rows, err := s.DB.Query(`SELECT MIN(a.id) FROM traffic_stops t JOIN accounts a ON a.region_id=t.region AND a.instance_id=t.instance
 WHERE t.month=? AND a.is_deleted=0 AND a.cloud_presence<>'missing' AND a.instance_status<>'Releasing' GROUP BY t.region,t.instance`, app.BillingNow(now).Format("2006-01"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

const blockTrafficSQL = `UPDATE accounts SET schedule_blocked_by_traffic=1
 WHERE is_deleted=0 AND ((region_id=? AND instance_id=?) OR (group_key<>'' AND group_key=?))`

func (s *Store) BlockForTraffic(a app.Account) error {
	_, err := s.DB.Exec(blockTrafficSQL, a.RegionID, a.InstanceID, a.GroupKey)
	return err
}
