package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

func OwnerLabel(kind string) string {
	switch kind {
	case "shift":
		return "联合换班"
	case "balance":
		return "流量均衡"
	case "failover":
		return "主备切换"
	case "runtime":
		return "时长均衡"
	case "keepalive":
		return "单机保活"
	default:
		return "闲散手动"
	}
}

// ComputeInstanceOwners classifies every instance's automation ownership.
// Rotation groups take precedence over single-instance keepalive so an instance
// inside a group never experiences start/stop oscillation.
func ComputeInstanceOwners(accounts []Account, groups []RotationGroup, keepalives map[int64]KeepaliveRule, globalKeepAlive bool) map[int64]InstanceOwner {
	owners := make(map[int64]InstanceOwner, len(accounts))
	for _, a := range accounts {
		owners[a.ID] = InstanceOwner{Kind: "free", Label: OwnerLabel("free")}
	}
	// First apply single-instance keepalive (or global keepalive when not blocked).
	for _, a := range accounts {
		if rule, ok := keepalives[a.ID]; ok && rule.Enabled {
			owners[a.ID] = InstanceOwner{Kind: "keepalive", Label: OwnerLabel("keepalive"), GroupEnabled: true, Duty: true}
		} else if globalKeepAlive && !a.AutoStartBlocked {
			owners[a.ID] = InstanceOwner{Kind: "keepalive", Label: OwnerLabel("keepalive"), GroupEnabled: true, Duty: true}
		}
	}
	// Rotation groups override single-instance keepalive (prefer enabled groups over disabled groups).
	for pass := 0; pass < 2; pass++ {
		wantEnabled := pass == 1
		for _, g := range groups {
			if g.Enabled != wantEnabled {
				continue
			}
			mode := g.Mode
			switch mode {
			case "shift", "balance", "failover", "runtime":
			default:
				mode = "shift"
			}
			for _, m := range g.Members {
				if m.Disabled {
					continue
				}
				owners[m.AccountID] = InstanceOwner{
					Kind:         mode,
					GroupID:      g.ID,
					GroupName:    g.Name,
					GroupEnabled: g.Enabled,
					Duty:         g.Enabled && g.ActiveAccountID == m.AccountID,
					Label:        OwnerLabel(mode),
				}
			}
		}
	}
	return owners
}

// ParseClockMinutes parses "HH:MM" into [0, 1440]. "24:00" is valid as end-of-day (1440).
func ParseClockMinutes(clock string, allow24 bool) (int, error) {
	clock = strings.TrimSpace(clock)
	if clock == "" {
		return -1, nil
	}
	if allow24 && clock == "24:00" {
		return 24 * 60, nil
	}
	parts := strings.Split(clock, ":")
	if len(parts) != 2 {
		return 0, fmt.Errorf("时间格式应为 HH:MM: %s", clock)
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, fmt.Errorf("无效时间: %s", clock)
	}
	return h*60 + m, nil
}

// InClockWindow evaluates [start, end) in Beijing time.
// Empty start & end means all day (true). Cross-midnight (start > end, e.g. 20:00–06:00)
// is active when cur >= start || cur < end. Equal start == end (or 00:00–24:00) means all day.
func InClockWindow(now time.Time, start, end string) bool {
	start = strings.TrimSpace(start)
	end = strings.TrimSpace(end)
	if start == "" && end == "" {
		return true
	}
	if start == "" {
		start = "00:00"
	}
	if end == "" {
		end = "24:00"
	}
	sm, err1 := ParseClockMinutes(start, false)
	em, err2 := ParseClockMinutes(end, true)
	if err1 != nil || err2 != nil {
		return true
	}
	if sm == em || (sm == 0 && em == 1440) {
		return true
	}
	bj := BillingNow(now)
	cur := bj.Hour()*60 + bj.Minute()
	if sm < em {
		return cur >= sm && cur < em
	}
	return cur >= sm || cur < em
}

// DaysInBeijingMonth returns the total number of calendar days (28..31) in now's Beijing month.
func DaysInBeijingMonth(now time.Time) int {
	bj := BillingNow(now)
	firstNext := time.Date(bj.Year(), bj.Month()+1, 1, 0, 0, 0, 0, BeijingLocation)
	return firstNext.AddDate(0, 0, -1).Day()
}

// InMonthDayWindow evaluates [startDay, endDay] inclusive in Beijing time.
// 0/0 means all month. Values > month days are clamped to the last day of the month.
func InMonthDayWindow(now time.Time, startDay, endDay int) bool {
	if startDay <= 0 && endDay <= 0 {
		return true
	}
	totalDays := DaysInBeijingMonth(now)
	s := startDay
	if s <= 0 {
		s = 1
	}
	if s > totalDays {
		s = totalDays
	}
	e := endDay
	if e <= 0 || e > totalDays {
		e = totalDays
	}
	day := BillingNow(now).Day()
	if s <= e {
		return day >= s && day <= e
	}
	return day >= s || day <= e
}

// InKeepaliveWindow returns true when both the daily clock window and month-day window match.
func InKeepaliveWindow(now time.Time, rule KeepaliveRule) bool {
	return InMonthDayWindow(now, rule.StartDay, rule.EndDay) && InClockWindow(now, rule.StartTime, rule.EndTime)
}
