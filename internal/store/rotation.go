package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
)

func validateShiftSchedule(cycle string, windowStart, windowEnd string, members []app.RotationMember) error {
	if cycle == "month" {
		if windowStart != "" || windowEnd != "" {
			ws := windowStart
			we := windowEnd
			if ws == "" {
				ws = "00:00"
			}
			if we == "" {
				we = "24:00"
			}
			if _, err := app.ParseClockMinutes(ws, false); err != nil {
				return fmt.Errorf("每日运行窗口起始时间无效: %w", err)
			}
			if _, err := app.ParseClockMinutes(we, true); err != nil {
				return fmt.Errorf("每日运行窗口结束时间无效: %w", err)
			}
		}
		var dayOwner [32]int64
		hasDaySlots := false
		for _, m := range members {
			if m.Disabled {
				continue
			}
			if m.StartDay == 0 && m.EndDay == 0 {
				continue
			}
			hasDaySlots = true
			if m.StartDay < 1 || m.StartDay > 31 || m.EndDay < 1 || m.EndDay > 31 || m.StartDay > m.EndDay {
				return fmt.Errorf("成员按月排班日期应在 1–31 日之间且起始日不大于结束日")
			}
			for d := m.StartDay; d <= m.EndDay; d++ {
				if dayOwner[d] != 0 {
					return fmt.Errorf("按月排班日期重叠：第 %d 日存在多个值班成员", d)
				}
				dayOwner[d] = m.AccountID
			}
		}
		if !hasDaySlots {
			return fmt.Errorf("按月换班模式下请至少为一名启用成员配置值班日期范围（1–31 日）")
		}
		return nil
	}

	// Daily mode: check if explicit HH:MM timetable slots are configured.
	var minuteOwner [1440]int64
	hasClockSlots := false
	for _, m := range members {
		if m.Disabled {
			continue
		}
		st := strings.TrimSpace(m.StartTime)
		et := strings.TrimSpace(m.EndTime)
		if st == "" && et == "" {
			continue
		}
		hasClockSlots = true
		if st == "" || et == "" {
			return fmt.Errorf("成员值班时段需同时填写开始时间与结束时间")
		}
		sm, err1 := app.ParseClockMinutes(st, false)
		em, err2 := app.ParseClockMinutes(et, true)
		if err1 != nil || err2 != nil {
			return fmt.Errorf("成员值班时段格式错误（应为 HH:MM）")
		}
		if sm == em && !(sm == 0 && em == 1440) {
			return fmt.Errorf("成员值班时段长度不能为 0 分钟 (%s–%s)", st, et)
		}
		mark := func(from, to int) error {
			for min := from; min < to; min++ {
				if minuteOwner[min] != 0 {
					return fmt.Errorf("成员值班时段存在重叠（%02d:%02d）", min/60, min%60)
				}
				minuteOwner[min] = m.AccountID
			}
			return nil
		}
		if sm < em {
			if err := mark(sm, em); err != nil {
				return err
			}
		} else {
			if err := mark(sm, 1440); err != nil {
				return err
			}
			if err := mark(0, em); err != nil {
				return err
			}
		}
	}
	_ = hasClockSlots
	return nil
}

func (s *Store) SaveRotationGroup(g app.RotationGroup) (*app.RotationGroup, error) {
	s.RotationMu.Lock()
	defer s.RotationMu.Unlock()

	if g.Cycle != "" && g.Plan.Cycle == "" {
		g.Plan.Cycle = g.Cycle
	}
	if g.WindowStart != "" && g.Plan.WindowStart == "" {
		g.Plan.WindowStart = g.WindowStart
	}
	if g.WindowEnd != "" && g.Plan.WindowEnd == "" {
		g.Plan.WindowEnd = g.WindowEnd
	}
	if g.EvalIntervalHours > 0 && g.Plan.EvalIntervalHours == 0 {
		g.Plan.EvalIntervalHours = g.EvalIntervalHours
	}

	p := g.Plan
	if p.Port < 0 || p.Port > 65535 || p.Grace < 0 || p.Grace > 1800 || p.Warm < 0 || p.Warm > 1800 || p.Cooldown < 0 || p.Cooldown > 86400 || len(p.Hours) != 0 && len(p.Hours) != 24 {
		return nil, fmt.Errorf("请检查端口、时间及排班设置")
	}
	if p.Cycle != "" && p.Cycle != "day" && p.Cycle != "month" {
		return nil, fmt.Errorf("无效的换班周期: %s", p.Cycle)
	}
	if p.EvalIntervalHours != 0 && p.EvalIntervalHours != 1 && p.EvalIntervalHours != 3 && p.EvalIntervalHours != 6 && p.EvalIntervalHours != 12 && p.EvalIntervalHours != 24 {
		return nil, fmt.Errorf("均衡评估间隔仅支持 1 / 3 / 6 / 12 / 24 小时")
	}

	for i := range g.Members {
		if g.Members[i].Enabled != nil {
			g.Members[i].Disabled = !*g.Members[i].Enabled
		}
		g.Members[i].SlotName = strings.TrimSpace(g.Members[i].SlotName)
		g.Members[i].StartTime = strings.TrimSpace(g.Members[i].StartTime)
		g.Members[i].EndTime = strings.TrimSpace(g.Members[i].EndTime)
		switch strings.ToLower(strings.TrimSpace(g.Members[i].OffAction)) {
		case "stop":
			g.Members[i].OffAction = "stop"
		default:
			g.Members[i].OffAction = "keep"
		}
	}

	ids := map[int64]bool{}
	activeIds := map[int64]bool{}
	for _, m := range g.Members {
		ids[m.AccountID] = true
		if !m.Disabled {
			activeIds[m.AccountID] = true
		}
	}
	for _, id := range p.Hours {
		if id != 0 && !ids[id] {
			return nil, fmt.Errorf("排班含已移除的成员")
		}
	}
	if len(g.Members) == 0 {
		return nil, fmt.Errorf("请选择编排成员")
	}

	g.Name = strings.TrimSpace(g.Name)
	if g.Name == "" {
		return nil, fmt.Errorf("编排组名称不能为空")
	}
	switch g.Mode {
	case "shift", "balance", "failover", "runtime":
	default:
		g.Mode = "shift"
	}
	if g.Mode == "shift" {
		cycle := p.Cycle
		if cycle == "" {
			cycle = "day"
		}
		if err := validateShiftSchedule(cycle, p.WindowStart, p.WindowEnd, g.Members); err != nil {
			return nil, err
		}
	}

	plan, _ := json.Marshal(p)
	g.DomainRecord = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(g.DomainRecord)), ".")
	if g.Enabled {
		groups, err := s.ListRotationGroups()
		if err != nil {
			return nil, err
		}
		full := func(name string) string {
			name = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
			if name != "" && !strings.Contains(name, ".") {
				name += "." + strings.ToLower(strings.Trim(s.GetSetting("ddns_domain", ""), "."))
			}
			return name
		}
		for _, other := range groups {
			if !other.Enabled || other.ID == g.ID {
				continue
			}
			if g.DomainRecord != "" && full(g.DomainRecord) == full(other.DomainRecord) {
				return nil, fmt.Errorf("域名已由 %s 管理", other.Name)
			}
			for _, m := range other.Members {
				if !m.Disabled && activeIds[m.AccountID] {
					return nil, fmt.Errorf("成员已由 %s 管理", other.Name)
				}
			}
		}
	}
	g.FallbackIP = strings.TrimSpace(g.FallbackIP)
	if g.FallbackIP != "" {
		ip := net.ParseIP(g.FallbackIP)
		if ip.To4() == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || strings.TrimSpace(g.DomainRecord) == "" {
			return nil, fmt.Errorf("备用地址需要有效的公网 IPv4 和共享域名")
		}
	}
	switch g.DNSMode {
	case "single_active", "round_robin":
	default:
		g.DNSMode = "single_active"
	}
	if g.ShiftHours < 1 {
		g.ShiftHours = 12
	}
	if g.BalanceDiffGB <= 0 {
		g.BalanceDiffGB = 5
	}
	now := time.Now().Unix()

	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if g.ID > 0 {
		if _, err = tx.Exec("DELETE FROM settings WHERE key IN (?,?)", fmt.Sprint("cut_", g.ID), fmt.Sprint("plan_", g.ID)); err != nil {
			return nil, err
		}
		_, err = tx.Exec(`UPDATE rotation_groups SET name=?,mode=?,enabled=?,shift_hours=?,balance_diff_gb=?,domain_record=?,dns_mode=?,dns_proxied=?,updated_at=? WHERE id=?`,
			g.Name, g.Mode, boolInt(g.Enabled), g.ShiftHours, g.BalanceDiffGB, strings.TrimSpace(g.DomainRecord), g.DNSMode, boolInt(g.DNSProxied), now, g.ID)
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`DELETE FROM rotation_members WHERE rotation_id=?`, g.ID); err != nil {
			return nil, err
		}
	} else {
		res, err := tx.Exec(`INSERT INTO rotation_groups(name,mode,enabled,shift_hours,balance_diff_gb,domain_record,dns_mode,dns_proxied,active_account_id,last_switch_at,last_switch_note,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,0,0,'',?,?)`,
			g.Name, g.Mode, boolInt(g.Enabled), g.ShiftHours, g.BalanceDiffGB, strings.TrimSpace(g.DomainRecord), g.DNSMode, boolInt(g.DNSProxied), now, now)
		if err != nil {
			return nil, err
		}
		g.ID, _ = res.LastInsertId()
	}

	if _, err := tx.Exec("UPDATE rotation_groups SET fallback_ip=?,plan=? WHERE id=?", g.FallbackIP, string(plan), g.ID); err != nil {
		return nil, err
	}
	seen := map[int64]bool{}
	for idx, m := range g.Members {
		if m.AccountID <= 0 || seen[m.AccountID] {
			continue
		}
		seen[m.AccountID] = true
		priority := m.Priority
		if priority == 0 {
			priority = idx + 1
		}
		memberEnabled := 1
		if m.Disabled {
			memberEnabled = 0
		}
		if _, err := tx.Exec(`INSERT INTO rotation_members(rotation_id,account_id,priority,slot_name,hours,start_time,end_time,start_day,end_day,off_action,member_enabled) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			g.ID, m.AccountID, priority, m.SlotName, m.Hours, m.StartTime, m.EndTime, m.StartDay, m.EndDay, m.OffAction, memberEnabled); err != nil {
			return nil, err
		}
		// Automatically yield single-instance keepalive when member joins an enabled group.
		if g.Enabled && memberEnabled == 1 {
			_, _ = tx.Exec(`UPDATE keepalives SET enabled=0,last_note=?,updated_at=? WHERE account_id=? AND enabled=1`,
				"已自动让位于编排组 "+g.Name, now, m.AccountID)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetRotationGroup(g.ID)
}

func (s *Store) GetRotationGroup(id int64) (*app.RotationGroup, error) {
	groups, err := s.ListRotationGroups()
	if err != nil {
		return nil, err
	}
	for i := range groups {
		if groups[i].ID == id {
			return &groups[i], nil
		}
	}
	return nil, sql.ErrNoRows
}

func (s *Store) ListRotationGroups() ([]app.RotationGroup, error) {
	rows, err := s.DB.Query(`SELECT id,name,mode,enabled,shift_hours,balance_diff_gb,domain_record,dns_mode,dns_proxied,active_account_id,last_switch_at,last_switch_note,created_at,updated_at,COALESCE(fallback_ip,''),COALESCE(plan,'{}'),COALESCE(next_switch_at,0),COALESCE(next_eval_at,0),COALESCE(phase,'normal') FROM rotation_groups ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := make([]app.RotationGroup, 0)
	for rows.Next() {
		var g app.RotationGroup
		var enabled, proxied int
		var plan string
		if err := rows.Scan(&g.ID, &g.Name, &g.Mode, &enabled, &g.ShiftHours, &g.BalanceDiffGB, &g.DomainRecord, &g.DNSMode, &proxied, &g.ActiveAccountID, &g.LastSwitchAt, &g.LastSwitchNote, &g.CreatedAt, &g.UpdatedAt, &g.FallbackIP, &plan, &g.NextSwitchAt, &g.NextEvalAt, &g.Phase); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(plan), &g.Plan); err != nil {
			return nil, err
		}
		g.Enabled = enabled != 0
		g.DNSProxied = proxied != 0
		g.Cycle = g.Plan.Cycle
		if g.Cycle == "" {
			g.Cycle = "day"
		}
		g.WindowStart = g.Plan.WindowStart
		g.WindowEnd = g.Plan.WindowEnd
		g.EvalIntervalHours = g.Plan.EvalIntervalHours
		g.Members = []app.RotationMember{}
		g.BoundDomains = []string{}
		if g.DomainRecord != "" {
			g.BoundDomains = append(g.BoundDomains, g.DomainRecord)
		}
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	accounts, _ := s.LoadAccounts(false)
	accMap := make(map[int64]app.Account, len(accounts))
	for _, a := range accounts {
		accMap[a.ID] = a
	}

	boundByGroup := map[int64][]string{}
	if dRows, dErr := s.DB.Query(`SELECT target_id,record FROM dns_records WHERE target_kind='group' ORDER BY sort_order,id`); dErr == nil {
		for dRows.Next() {
			var gid int64
			var rec string
			if dRows.Scan(&gid, &rec) == nil && rec != "" {
				boundByGroup[gid] = append(boundByGroup[gid], rec)
			}
		}
		dRows.Close()
	}

	for i := range groups {
		for _, rec := range boundByGroup[groups[i].ID] {
			exists := false
			for _, cur := range groups[i].BoundDomains {
				if strings.EqualFold(cur, rec) {
					exists = true
					break
				}
			}
			if !exists {
				groups[i].BoundDomains = append(groups[i].BoundDomains, rec)
			}
		}
		mrows, err := s.DB.Query(`SELECT id,rotation_id,account_id,priority,COALESCE(slot_name,''),COALESCE(hours,0),COALESCE(start_time,''),COALESCE(end_time,''),COALESCE(start_day,0),COALESCE(end_day,0),COALESCE(off_action,'keep'),COALESCE(member_enabled,1) FROM rotation_members WHERE rotation_id=? ORDER BY priority,id`, groups[i].ID)
		if err != nil {
			return nil, err
		}
		for mrows.Next() {
			var m app.RotationMember
			var memberEnabled int
			if err := mrows.Scan(&m.ID, &m.RotationID, &m.AccountID, &m.Priority, &m.SlotName, &m.Hours, &m.StartTime, &m.EndTime, &m.StartDay, &m.EndDay, &m.OffAction, &memberEnabled); err != nil {
				mrows.Close()
				return nil, err
			}
			m.Disabled = memberEnabled == 0
			en := !m.Disabled
			m.Enabled = &en
			if a, ok := accMap[m.AccountID]; ok {
				m.InstanceID = a.InstanceID
				m.InstanceName = a.InstanceName
				m.Remark = a.Remark
				m.RegionID = a.RegionID
				m.PublicIP = a.PublicIP
				m.Status = a.InstanceStatus
				m.TrafficUsed = a.TrafficUsed
				m.MaxTraffic = a.MaxTraffic
				m.TrafficLocked = a.ScheduleBlockedByTraffic
			}
			groups[i].Members = append(groups[i].Members, m)
		}
		mrows.Close()
	}
	return groups, nil
}

func (s *Store) UpdateRotationActive(id, activeAccountID int64, note string, at time.Time) error {
	_, err := s.DB.Exec(`UPDATE rotation_groups SET active_account_id=?,last_switch_at=?,last_switch_note=? WHERE id=?`,
		activeAccountID, at.Unix(), note, id)
	return err
}

func (s *Store) UpdateRotationRuntimeMeta(id int64, nextSwitchAt, nextEvalAt int64, phase string) error {
	_, err := s.DB.Exec(`UPDATE rotation_groups SET next_switch_at=?,next_eval_at=?,phase=? WHERE id=?`,
		nextSwitchAt, nextEvalAt, phase, id)
	return err
}

func (s *Store) DeleteRotationGroup(id int64) error {
	s.RotationMu.Lock()
	defer s.RotationMu.Unlock()
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM settings WHERE key IN (?,?,?,?,?)`,
		fmt.Sprint("cut_", id), fmt.Sprint("plan_", id), fmt.Sprint("rot_stall_", id), fmt.Sprint("rot_await_", id), fmt.Sprint("bal_eval_", id)); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE dns_records SET target_kind='',target_id=0,last_status='unbound' WHERE target_kind='group' AND target_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM rotation_members WHERE rotation_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM rotation_groups WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) AccountInEnabledRotation(accountID int64) (bool, error) {
	var count int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM rotation_members m JOIN rotation_groups g ON g.id=m.rotation_id WHERE m.account_id=? AND COALESCE(m.member_enabled,1)=1 AND g.enabled=1`, accountID).Scan(&count)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return count > 0, err
}
