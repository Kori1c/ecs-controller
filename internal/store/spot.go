package store

import (
	"database/sql"
	"errors"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
)

func (s *Store) SaveSpotTemplate(t app.SpotTemplate) (*app.SpotTemplate, error) {
	now := time.Now().Unix()
	if t.CooldownSeconds < 60 {
		t.CooldownSeconds = 300
	}
	if t.MaxRebuildsPerDay < 1 {
		t.MaxRebuildsPerDay = 3
	}
	if t.SpotStrategy == "" {
		t.SpotStrategy = "SpotAsPriceGo"
	}
	if t.DiskCategory == "" {
		t.DiskCategory = "cloud_essd_entry"
	}
	if t.DiskSize < 20 {
		t.DiskSize = 20
	}
	if t.Bandwidth < 1 {
		t.Bandwidth = 100
	}
	if t.PublicIPMode == "" {
		t.PublicIPMode = "eip"
	}
	if t.LoginPort <= 0 {
		t.LoginPort = 22
	}
	if t.ClientCIDR == "" {
		t.ClientCIDR = "0.0.0.0/0"
	}
	sealedPass := ""
	if t.LoginPassword != "" {
		var err error
		sealedPass, err = s.Seal(t.LoginPassword)
		if err != nil {
			return nil, err
		}
	} else if t.ID > 0 {
		if existing, err := s.GetSpotTemplate(t.ID); err == nil && existing != nil && existing.LoginPassword != "" {
			sealedPass, _ = s.Seal(existing.LoginPassword)
		}
	}

	if t.ID > 0 {
		_, err := s.DB.Exec(`UPDATE spot_templates SET account_id=?,group_key=?,instance_id=?,enabled=?,region_id=?,zone_id=?,instance_type=?,image_id=?,os_key=?,instance_name=?,vpc_id=?,vswitch_id=?,security_group_id=?,disk_category=?,disk_size=?,bandwidth=?,public_ip_mode=?,eip_allocation_id=?,spot_strategy=?,spot_price_limit=?,spot_duration=?,login_port=?,client_cidr=?,login_password=?,cooldown_seconds=?,max_rebuilds_per_day=?,updated_at=? WHERE id=?`,
			t.AccountID, t.GroupKey, t.InstanceID, boolInt(t.Enabled), t.RegionID, t.ZoneID, t.InstanceType, t.ImageID, t.OSKey, t.InstanceName,
			t.VPCID, t.VSwitchID, t.SecurityGroupID, t.DiskCategory, t.DiskSize, t.Bandwidth, t.PublicIPMode, t.EIPAllocationID,
			t.SpotStrategy, t.SpotPriceLimit, t.SpotDuration, t.LoginPort, t.ClientCIDR, sealedPass, t.CooldownSeconds, t.MaxRebuildsPerDay, now, t.ID)
		if err != nil {
			return nil, err
		}
		return s.GetSpotTemplate(t.ID)
	}
	res, err := s.DB.Exec(`INSERT INTO spot_templates(account_id,group_key,instance_id,enabled,region_id,zone_id,instance_type,image_id,os_key,instance_name,vpc_id,vswitch_id,security_group_id,disk_category,disk_size,bandwidth,public_ip_mode,eip_allocation_id,spot_strategy,spot_price_limit,spot_duration,login_port,client_cidr,login_password,cooldown_seconds,max_rebuilds_per_day,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.AccountID, t.GroupKey, t.InstanceID, boolInt(t.Enabled), t.RegionID, t.ZoneID, t.InstanceType, t.ImageID, t.OSKey, t.InstanceName,
		t.VPCID, t.VSwitchID, t.SecurityGroupID, t.DiskCategory, t.DiskSize, t.Bandwidth, t.PublicIPMode, t.EIPAllocationID,
		t.SpotStrategy, t.SpotPriceLimit, t.SpotDuration, t.LoginPort, t.ClientCIDR, sealedPass, t.CooldownSeconds, t.MaxRebuildsPerDay, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.GetSpotTemplate(id)
}

func (s *Store) GetSpotTemplate(id int64) (*app.SpotTemplate, error) {
	row := s.DB.QueryRow(`SELECT id,account_id,group_key,instance_id,enabled,region_id,zone_id,instance_type,image_id,os_key,instance_name,vpc_id,vswitch_id,security_group_id,disk_category,disk_size,bandwidth,public_ip_mode,eip_allocation_id,spot_strategy,spot_price_limit,spot_duration,login_port,client_cidr,login_password,cooldown_seconds,max_rebuilds_per_day,rebuilds_today,last_rebuild_date,last_rebuild_at,last_error,created_at,updated_at FROM spot_templates WHERE id=? LIMIT 1`, id)
	item, err := s.scanSpotTemplate(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return item, err
}

func (s *Store) FindSpotTemplateForInstance(groupKey, instanceID string, accountID int64) (*app.SpotTemplate, error) {
	row := s.DB.QueryRow(`SELECT id,account_id,group_key,instance_id,enabled,region_id,zone_id,instance_type,image_id,os_key,instance_name,vpc_id,vswitch_id,security_group_id,disk_category,disk_size,bandwidth,public_ip_mode,eip_allocation_id,spot_strategy,spot_price_limit,spot_duration,login_port,client_cidr,login_password,cooldown_seconds,max_rebuilds_per_day,rebuilds_today,last_rebuild_date,last_rebuild_at,last_error,created_at,updated_at FROM spot_templates WHERE enabled=1 AND ((instance_id<>'' AND instance_id=?) OR (account_id>0 AND account_id=?) OR (group_key=? AND instance_id='')) ORDER BY CASE WHEN instance_id=? THEN 0 WHEN account_id=? THEN 1 ELSE 2 END, id DESC LIMIT 1`,
		instanceID, accountID, groupKey, instanceID, accountID)
	item, err := s.scanSpotTemplate(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return item, err
}

func (s *Store) ListSpotTemplates() ([]app.SpotTemplate, error) {
	rows, err := s.DB.Query(`SELECT id,account_id,group_key,instance_id,enabled,region_id,zone_id,instance_type,image_id,os_key,instance_name,vpc_id,vswitch_id,security_group_id,disk_category,disk_size,bandwidth,public_ip_mode,eip_allocation_id,spot_strategy,spot_price_limit,spot_duration,login_port,client_cidr,login_password,cooldown_seconds,max_rebuilds_per_day,rebuilds_today,last_rebuild_date,last_rebuild_at,last_error,created_at,updated_at FROM spot_templates ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]app.SpotTemplate, 0)
	for rows.Next() {
		item, err := s.scanSpotTemplate(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, *item)
	}
	return list, rows.Err()
}

func (s *Store) DeleteSpotTemplate(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM spot_templates WHERE id=?`, id)
	return err
}

func (s *Store) RecordSpotRebuildAttempt(id int64, newAccountID int64, newInstanceID, eipAllocID, lastErr string, now time.Time) error {
	today := app.BillingNow(now).Format("2006-01-02")
	existing, err := s.GetSpotTemplate(id)
	if err != nil || existing == nil {
		return err
	}
	rebuilds := existing.RebuildsToday
	if existing.LastRebuildDate != today {
		rebuilds = 0
	}
	rebuilds++
	if newInstanceID == "" {
		newInstanceID = existing.InstanceID
	}
	if newAccountID == 0 {
		newAccountID = existing.AccountID
	}
	if eipAllocID == "" {
		eipAllocID = existing.EIPAllocationID
	}
	_, err = s.DB.Exec(`UPDATE spot_templates SET account_id=?,instance_id=?,eip_allocation_id=?,rebuilds_today=?,last_rebuild_date=?,last_rebuild_at=?,last_error=?,updated_at=? WHERE id=?`,
		newAccountID, newInstanceID, eipAllocID, rebuilds, today, now.Unix(), lastErr, now.Unix(), id)
	return err
}

func (s *Store) scanSpotTemplate(scanner interface{ Scan(...any) error }) (*app.SpotTemplate, error) {
	var t app.SpotTemplate
	var enabled int
	var sealedPass string
	err := scanner.Scan(&t.ID, &t.AccountID, &t.GroupKey, &t.InstanceID, &enabled, &t.RegionID, &t.ZoneID, &t.InstanceType, &t.ImageID, &t.OSKey, &t.InstanceName, &t.VPCID, &t.VSwitchID, &t.SecurityGroupID, &t.DiskCategory, &t.DiskSize, &t.Bandwidth, &t.PublicIPMode, &t.EIPAllocationID, &t.SpotStrategy, &t.SpotPriceLimit, &t.SpotDuration, &t.LoginPort, &t.ClientCIDR, &sealedPass, &t.CooldownSeconds, &t.MaxRebuildsPerDay, &t.RebuildsToday, &t.LastRebuildDate, &t.LastRebuildAt, &t.LastError, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return nil, err
	}
	t.Enabled = enabled != 0
	if sealedPass != "" {
		if plain, decErr := s.OpenSecret(sealedPass); decErr == nil {
			t.LoginPassword = plain
		}
	}
	return &t, nil
}
