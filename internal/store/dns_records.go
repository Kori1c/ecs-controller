package store

import (
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
)

var dnsHostLabelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func NormalizeDNSRecordName(raw, rootDomain string) (string, error) {
	rec := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	root := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(rootDomain)), ".")
	if rec == "" {
		return "", fmt.Errorf("域名记录不能为空")
	}
	if rec == "@" {
		if root == "" {
			return "", fmt.Errorf("请先配置根域名或输入完整域名")
		}
		rec = root
	} else if !strings.Contains(rec, ".") {
		if root == "" {
			return "", fmt.Errorf("未配置默认根域名时请输入完整域名（如 node1.example.com）")
		}
		rec = rec + "." + root
	} else if root != "" && rec != root && !strings.HasSuffix(rec, "."+root) {
		// Allow full FQDN when it matches root domain, or if no root restriction is needed;
		// validate labels strictly either way.
	}
	parts := strings.Split(rec, ".")
	if len(parts) < 2 {
		return "", fmt.Errorf("无效域名格式: %s", rec)
	}
	for _, p := range parts {
		if !dnsHostLabelRe.MatchString(p) {
			return "", fmt.Errorf("域名包含无效字符: %s", rec)
		}
	}
	return rec, nil
}

func (s *Store) SaveDNSRecord(rec app.DNSRecord) (*app.DNSRecord, error) {
	normalized, err := NormalizeDNSRecordName(rec.Record, s.GetSetting("ddns_domain", ""))
	if err != nil {
		return nil, err
	}
	rec.Record = normalized
	rec.TargetKind = strings.TrimSpace(rec.TargetKind)
	switch rec.TargetKind {
	case "":
		rec.TargetID = 0
	case "account":
		if rec.TargetID <= 0 {
			rec.TargetKind = ""
		} else if a, aErr := s.Account(rec.TargetID, false); aErr != nil || a == nil {
			return nil, fmt.Errorf("绑定的实例不存在")
		}
	case "group":
		if rec.TargetID <= 0 {
			rec.TargetKind = ""
		} else if g, gErr := s.GetRotationGroup(rec.TargetID); gErr != nil || g == nil {
			return nil, fmt.Errorf("绑定的编排组不存在")
		}
	default:
		return nil, fmt.Errorf("无效的绑定类型: %s", rec.TargetKind)
	}
	if rec.TTL <= 0 {
		rec.TTL = 120
	}
	if rec.TTL != 1 && rec.TTL < 60 {
		rec.TTL = 60
	}
	if rec.TTL > 86400 {
		rec.TTL = 86400
	}
	var conflictID int64
	err = s.DB.QueryRow(`SELECT id FROM dns_records WHERE record=? AND id<>? LIMIT 1`, rec.Record, rec.ID).Scan(&conflictID)
	if err == nil && conflictID > 0 {
		return nil, fmt.Errorf("域名记录 %s 已存在", rec.Record)
	}
	now := time.Now().Unix()
	if rec.ID > 0 {
		_, err = s.DB.Exec(`UPDATE dns_records SET record=?,target_kind=?,target_id=?,proxied=?,ttl=?,updated_at=? WHERE id=?`,
			rec.Record, rec.TargetKind, rec.TargetID, boolInt(rec.Proxied), rec.TTL, now, rec.ID)
		if err != nil {
			return nil, err
		}
	} else {
		var maxSort int
		_ = s.DB.QueryRow(`SELECT COALESCE(MAX(sort_order),0) FROM dns_records`).Scan(&maxSort)
		res, insErr := s.DB.Exec(`INSERT INTO dns_records(record,target_kind,target_id,proxied,ttl,sort_order,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
			rec.Record, rec.TargetKind, rec.TargetID, boolInt(rec.Proxied), rec.TTL, maxSort+1, now, now)
		if insErr != nil {
			return nil, insErr
		}
		rec.ID, _ = res.LastInsertId()
	}
	return s.GetDNSRecord(rec.ID)
}

func (s *Store) BindDNSRecord(id int64, targetKind string, targetID int64) (*app.DNSRecord, error) {
	existing, err := s.GetDNSRecord(id)
	if err != nil || existing == nil {
		return nil, fmt.Errorf("域名记录不存在")
	}
	existing.TargetKind = targetKind
	existing.TargetID = targetID
	return s.SaveDNSRecord(*existing)
}

func (s *Store) DeleteDNSRecord(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM dns_records WHERE id=?`, id)
	return err
}

func (s *Store) GetDNSRecord(id int64) (*app.DNSRecord, error) {
	list, err := s.ListDNSRecords()
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, sql.ErrNoRows
}

func (s *Store) ListDNSRecords() ([]app.DNSRecord, error) {
	rows, err := s.DB.Query(`SELECT id,record,COALESCE(target_kind,''),COALESCE(target_id,0),COALESCE(proxied,0),COALESCE(ttl,120),COALESCE(last_ip,''),COALESCE(last_status,''),COALESCE(last_error,''),COALESCE(last_at,0),COALESCE(sort_order,0),COALESCE(created_at,0),COALESCE(updated_at,0) FROM dns_records ORDER BY CASE WHEN COALESCE(sort_order,0)>0 THEN 0 ELSE 1 END,COALESCE(sort_order,0),id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]app.DNSRecord, 0)
	for rows.Next() {
		var r app.DNSRecord
		var proxied int
		if err := rows.Scan(&r.ID, &r.Record, &r.TargetKind, &r.TargetID, &proxied, &r.TTL, &r.LastIP, &r.LastStatus, &r.LastError, &r.LastAt, &r.SortOrder, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.Proxied = proxied != 0
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	accounts, _ := s.LoadAccounts(false)
	accNames := make(map[int64]string, len(accounts))
	for _, a := range accounts {
		label := strings.TrimSpace(a.InstanceName)
		if label == "" {
			label = strings.TrimSpace(a.Remark)
		}
		if label == "" {
			label = a.InstanceID
		}
		accNames[a.ID] = label
	}
	groupNames := map[int64]string{}
	if gRows, gErr := s.DB.Query(`SELECT id,name FROM rotation_groups`); gErr == nil {
		for gRows.Next() {
			var gid int64
			var gname string
			if gRows.Scan(&gid, &gname) == nil {
				groupNames[gid] = gname
			}
		}
		gRows.Close()
	}
	for i := range out {
		switch out[i].TargetKind {
		case "account":
			out[i].TargetName = accNames[out[i].TargetID]
		case "group":
			out[i].TargetName = groupNames[out[i].TargetID]
		}
	}
	return out, nil
}

func (s *Store) ListDNSRecordsForTarget(targetKind string, targetID int64) ([]app.DNSRecord, error) {
	all, err := s.ListDNSRecords()
	if err != nil {
		return nil, err
	}
	out := make([]app.DNSRecord, 0)
	for _, r := range all {
		if r.TargetKind == targetKind && r.TargetID == targetID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *Store) ReorderDNSRecords(orderedIDs []int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, id := range orderedIDs {
		if id <= 0 {
			continue
		}
		if _, err := tx.Exec(`UPDATE dns_records SET sort_order=? WHERE id=?`, i+1, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) UpdateDNSRecordSync(id int64, lastIP, status, errMsg string, at int64, touchTime bool) error {
	if touchTime {
		_, err := s.DB.Exec(`UPDATE dns_records SET last_ip=CASE WHEN ?<>'' THEN ? ELSE last_ip END,last_status=?,last_error=?,last_at=?,updated_at=? WHERE id=?`,
			lastIP, lastIP, status, errMsg, at, at, id)
		return err
	}
	_, err := s.DB.Exec(`UPDATE dns_records SET last_ip=CASE WHEN ?<>'' THEN ? ELSE last_ip END,last_status=?,last_error=?,last_at=CASE WHEN last_at=0 THEN ? ELSE last_at END WHERE id=?`,
		lastIP, lastIP, status, errMsg, at, id)
	return err
}
