package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
)

var rotationFastWake = make(chan struct{}, 1)

type rotationStallState struct {
	SlotKey    string          `json:"slotKey"`
	AccountID  int64           `json:"accountId"`
	Tries      int             `json:"tries"`
	FirstAt    int64           `json:"firstAt"`
	StalledIDs map[int64]bool  `json:"stalledIds"`
}

func rotStallKey(groupID int64) string { return fmt.Sprintf("rot_stall_%d", groupID) }
func rotAwaitKey(groupID int64) string { return fmt.Sprintf("rot_await_%d", groupID) }
func balEvalKey(groupID int64) string  { return fmt.Sprintf("bal_eval_%d", groupID) }

func hasShiftTimetable(rg app.RotationGroup) bool {
	if rg.Cycle == "month" || rg.Plan.Cycle == "month" {
		return true
	}
	for _, m := range rg.Members {
		if !m.Disabled && (m.StartTime != "" || m.EndTime != "") {
			return true
		}
	}
	return false
}

func shiftFailoverAllowed(rg app.RotationGroup) bool {
	if rg.Plan.FailoverEnabled == nil {
		return true
	}
	return *rg.Plan.FailoverEnabled
}

// computeDailyShiftSlot returns (scheduledAccountID, slotKey, nextSwitchUnix, isGap).
func computeDailyShiftSlot(rg app.RotationGroup, now time.Time) (int64, string, int64, bool) {
	bj := app.BillingNow(now)
	curMin := bj.Hour()*60 + bj.Minute()
	dayBase := time.Date(bj.Year(), bj.Month(), bj.Day(), 0, 0, 0, 0, app.BeijingLocation)

	var owner [1440]int64
	boundaries := map[int]bool{0: true, 1440: true}
	for _, m := range rg.Members {
		if m.Disabled || (m.StartTime == "" && m.EndTime == "") {
			continue
		}
		sm, err1 := app.ParseClockMinutes(m.StartTime, false)
		em, err2 := app.ParseClockMinutes(m.EndTime, true)
		if err1 != nil || err2 != nil {
			continue
		}
		boundaries[sm] = true
		if em < 1440 {
			boundaries[em] = true
		}
		if sm < em {
			for k := sm; k < em; k++ {
				owner[k] = m.AccountID
			}
		} else {
			for k := sm; k < 1440; k++ {
				owner[k] = m.AccountID
			}
			for k := 0; k < em; k++ {
				owner[k] = m.AccountID
			}
		}
	}

	curOwner := owner[curMin]
	// Find the next minute where owner changes (scanning up to 2880 minutes = 48h).
	nextOffsetMin := 1440 - curMin
	for step := 1; step <= 2880; step++ {
		idx := (curMin + step) % 1440
		if owner[idx] != curOwner {
			nextOffsetMin = step
			break
		}
	}
	nextSwitch := dayBase.Add(time.Duration(curMin+nextOffsetMin) * time.Minute).Unix()
	// Build a deterministic slotKey that resets each slot transition.
	slotStartSteps := 0
	for back := 1; back <= 1440; back++ {
		prev := (curMin - back + 1440) % 1440
		if owner[prev] != curOwner {
			slotStartSteps = back - 1
			break
		}
	}
	slotStartTime := dayBase.Add(time.Duration(curMin-slotStartSteps) * time.Minute)
	slotKey := fmt.Sprintf("day:%s:%d", slotStartTime.Format("2006-01-02T15:04"), curOwner)
	return curOwner, slotKey, nextSwitch, curOwner == 0
}

func nextClockBoundaryUnix(now time.Time, clockStr string, allow24 bool) int64 {
	bj := app.BillingNow(now)
	mins, err := app.ParseClockMinutes(clockStr, allow24)
	if err != nil || mins < 0 {
		return bj.Add(time.Hour).Unix()
	}
	dayBase := time.Date(bj.Year(), bj.Month(), bj.Day(), 0, 0, 0, 0, app.BeijingLocation)
	candidate := dayBase.Add(time.Duration(mins) * time.Minute)
	if !candidate.After(bj) {
		candidate = candidate.Add(24 * time.Hour)
	}
	return candidate.Unix()
}

// computeMonthlyShiftSlot evaluates monthly shift schedule (1..31 day slots + optional daily window).
// phase is one of "normal", "gap", "window_off".
func computeMonthlyShiftSlot(rg app.RotationGroup, now time.Time) (accountID int64, slotKey string, nextSwitchAt int64, phase string) {
	bj := app.BillingNow(now)
	ws := rg.WindowStart
	if ws == "" {
		ws = rg.Plan.WindowStart
	}
	we := rg.WindowEnd
	if we == "" {
		we = rg.Plan.WindowEnd
	}
	hasDailyWin := ws != "" || we != ""
	if hasDailyWin && !app.InClockWindow(now, ws, we) {
		startClock := ws
		if startClock == "" {
			startClock = "00:00"
		}
		return 0, fmt.Sprintf("win_off:%s", bj.Format("2006-01-02")), nextClockBoundaryUnix(now, startClock, false), "window_off"
	}

	totalDays := app.DaysInBeijingMonth(now)
	var dayOwner [32]int64
	for _, m := range rg.Members {
		if m.Disabled || m.StartDay <= 0 || m.EndDay <= 0 {
			continue
		}
		sd := min(m.StartDay, totalDays)
		ed := min(m.EndDay, totalDays)
		for d := sd; d <= ed; d++ {
			dayOwner[d] = m.AccountID
		}
	}

	curDay := bj.Day()
	curOwner := dayOwner[curDay]
	// Find next switch timestamp: if daily window has an explicit end (< 24h), next switch is today's window end;
	// otherwise midnight of the first future day whose owner differs!
	var nextSwitch time.Time
	if hasDailyWin {
		endClock := we
		if endClock == "" {
			endClock = "24:00"
		}
		sm, _ := app.ParseClockMinutes(firstNonEmpty(ws, "00:00"), false)
		em, _ := app.ParseClockMinutes(endClock, true)
		if !(sm == 0 && em == 1440) && sm != em {
			nextSwitch = time.Unix(nextClockBoundaryUnix(now, endClock, true), 0).In(app.BeijingLocation)
		}
	}
	if nextSwitch.IsZero() {
		dayStart := time.Date(bj.Year(), bj.Month(), bj.Day(), 0, 0, 0, 0, app.BeijingLocation)
		switched := false
		for d := curDay + 1; d <= totalDays; d++ {
			if dayOwner[d] != curOwner {
				nextSwitch = time.Date(bj.Year(), bj.Month(), d, 0, 0, 0, 0, app.BeijingLocation)
				switched = true
				break
			}
		}
		if !switched {
			nextSwitch = time.Date(bj.Year(), bj.Month()+1, 1, 0, 0, 0, 0, app.BeijingLocation)
		}
		_ = dayStart
	}

	// Daily reset of stall failover: slotKey embeds YYYY-MM-DD!
	slotKey = fmt.Sprintf("month:%s:%d", bj.Format("2006-01-02"), curOwner)
	if curOwner == 0 {
		return 0, slotKey, nextSwitch.Unix(), "gap"
	}
	return curOwner, slotKey, nextSwitch.Unix(), "normal"
}

// balanceGridWindow aligns evaluation to top-of-hour Beijing grid (1/3/6/12/24h).
func balanceGridWindow(now time.Time, intervalHours int) (bucketStartUnix int64, nextEvalUnix int64) {
	if intervalHours <= 0 {
		return 0, 0
	}
	bj := app.BillingNow(now)
	dayStart := time.Date(bj.Year(), bj.Month(), bj.Day(), 0, 0, 0, 0, app.BeijingLocation)
	slotIdx := bj.Hour() / intervalHours
	start := dayStart.Add(time.Duration(slotIdx*intervalHours) * time.Hour)
	next := start.Add(time.Duration(intervalHours) * time.Hour)
	return start.Unix(), next.Unix()
}

func (w *Worker) loadStallState(groupID int64, slotKey string) rotationStallState {
	var st rotationStallState
	raw := w.Store.GetSetting(rotStallKey(groupID), "")
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &st)
	}
	if st.SlotKey != slotKey {
		return rotationStallState{SlotKey: slotKey, StalledIDs: map[int64]bool{}}
	}
	if st.StalledIDs == nil {
		st.StalledIDs = map[int64]bool{}
	}
	return st
}

func (w *Worker) recordRotationStartFailure(groupID int64, slotKey string, accountID int64, now time.Time) bool {
	if slotKey == "" || w.Store == nil {
		return false
	}
	st := w.loadStallState(groupID, slotKey)
	if st.AccountID != accountID {
		st.AccountID = accountID
		st.Tries = 1
		st.FirstAt = now.Unix()
	} else {
		st.Tries++
		if st.FirstAt <= 0 {
			st.FirstAt = now.Unix()
		}
	}
	stalled := false
	if st.Tries >= 3 && now.Unix()-st.FirstAt >= 180 {
		st.StalledIDs[accountID] = true
		stalled = true
	}
	raw, _ := json.Marshal(st)
	_ = w.Store.SetSetting(rotStallKey(groupID), string(raw))
	return stalled
}

func (w *Worker) clearRotationStartFailure(groupID int64, slotKey string, accountID int64) {
	if slotKey == "" || w.Store == nil {
		return
	}
	st := w.loadStallState(groupID, slotKey)
	if st.AccountID == accountID {
		st.AccountID = 0
		st.Tries = 0
		st.FirstAt = 0
		raw, _ := json.Marshal(st)
		_ = w.Store.SetSetting(rotStallKey(groupID), string(raw))
	}
}

func (w *Worker) markRotationAwaiting(groupID int64, now time.Time) {
	if w.Store == nil || groupID <= 0 {
		return
	}
	_ = w.Store.SetSetting(rotAwaitKey(groupID), fmt.Sprint(now.Unix()+300))
	select {
	case rotationFastWake <- struct{}{}:
	default:
	}
}

// watchAwaitingRotations polls DescribeInstance every 10 seconds for groups with
// in-flight start/stop transitions (status-only, zero CDT/CMS API cost).
func (w *Worker) watchAwaitingRotations(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-rotationFastWake:
		}
		w.pollAwaitingRotations(ctx)
	}
}

func (w *Worker) pollAwaitingRotations(ctx context.Context) {
	w.pollAwaitingRotationsAt(ctx, time.Now())
}

func (w *Worker) pollAwaitingRotationsAt(ctx context.Context, now time.Time) {
	if w.Store == nil || w.DryRun() {
		return
	}
	if !w.Store.RotationMu.TryLock() {
		return
	}
	defer w.Store.RotationMu.Unlock()
	groups, err := w.Store.ListRotationGroups()
	if err != nil || len(groups) == 0 {
		return
	}
	var dueGroups []app.RotationGroup
	for _, rg := range groups {
		if !rg.Enabled {
			continue
		}
		exp := int64(numberValue(w.Store.GetSetting(rotAwaitKey(rg.ID), "0")))
		if exp > now.Unix() {
			dueGroups = append(dueGroups, rg)
		}
	}
	if len(dueGroups) == 0 {
		return
	}
	accounts, err := w.Store.LoadAccounts(false)
	if err != nil {
		return
	}
	accMap := make(map[int64]app.Account, len(accounts))
	for _, a := range accounts {
		accMap[a.ID] = a
	}

	for _, rg := range dueGroups {
		if ctx.Err() != nil {
			return
		}
		stillTransient := false
		changed := false
		for _, m := range rg.Members {
			a, ok := accMap[m.AccountID]
			if !ok || a.InstanceID == "" || a.CloudPresence == "missing" {
				continue
			}
			if a.InstanceStatus != "Starting" && a.InstanceStatus != "Stopping" {
				continue
			}
			cli := w.clientForAccount(a)
			if cli == nil {
				continue
			}
			descCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			inst, dErr := cli.DescribeInstance(descCtx, a.RegionID, a.InstanceID)
			cancel()
			if dErr != nil || inst == nil {
				stillTransient = true
				continue
			}
			if inst.Status != a.InstanceStatus {
				a.InstanceStatus = inst.Status
				if inst.StoppedMode != "" {
					a.StoppedMode = inst.StoppedMode
				}
				if inst.PublicIP != "" && a.PublicIPMode != "eip" {
					a.PublicIP = inst.PublicIP
				}
				_ = w.Store.SetInstanceStatus(a.ID, inst.Status)
				accMap[a.ID] = a
				changed = true
			}
			if inst.Status == "Starting" || inst.Status == "Stopping" {
				stillTransient = true
			}
		}
		if !stillTransient {
			_ = w.Store.SetSetting(rotAwaitKey(rg.ID), "0")
			if rg.ActiveAccountID > 0 {
				if activeAcc, ok := accMap[rg.ActiveAccountID]; ok && activeAcc.InstanceStatus == "Running" {
					if ip := effectiveAccountIP(activeAcc); ip != "" {
						_ = w.SyncBoundDNSForGroup(ctx, rg, []string{ip}, true)
					}
				}
			}
			if changed {
				w.Store.AddLog("info", fmt.Sprintf("编排组 [%s] 成员启停状态已全部收敛确认", rg.Name))
			}
		}
	}
}

func sortEligibleByLeastTraffic(eligible []app.Account) []app.Account {
	cp := make([]app.Account, len(eligible))
	copy(cp, eligible)
	sort.SliceStable(cp, func(i, j int) bool {
		return cp[i].TrafficUsed < cp[j].TrafficUsed
	})
	return cp
}
