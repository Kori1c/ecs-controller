package worker

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/notify"
)

// reconcileRotations evaluates all enabled multi-instance orchestration groups:
// - shift: supports uniform ShiftHours, 24h pin array, Daily HH:MM timetable (with gap all-stop), and Monthly 1..31 schedule (+ daily running window)
// - balance: switches active instance to the lowest-usage healthy member when lead >= BalanceDiffGB (supports top-of-hour grid & per-member off_action keep/stop)
// - failover: keeps highest-priority healthy member active; fails over if over-quota/stopped/missing
// - runtime: equalizes cumulative runtime hours across members
func (w *Worker) reconcileRotations(ctx context.Context, now time.Time, threshold float64, shutdownMode string) {
	w.Store.RotationMu.Lock()
	defer w.Store.RotationMu.Unlock()
	groups, err := w.Store.ListRotationGroups()
	if err != nil || len(groups) == 0 {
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

	for _, rg := range groups {
		if !rg.Enabled || len(rg.Members) == 0 {
			continue
		}
		if _, err := w.reconcileOneRotation(ctx, rg, accMap, now, threshold, shutdownMode, false); err != nil {
			w.Store.AddLog("warning", "编排组 "+rg.Name+" 切换失败: "+err.Error())
		}
	}
}

// SwitchRotationNow forces an immediate shift to the next healthy member in a rotation group.
func (w *Worker) SwitchRotationNow(ctx context.Context, groupID int64) (string, error) {
	return w.runManualRotationAction(ctx, groupID, true, false)
}

// BalanceRotationNow triggers an immediate traffic balance evaluation (bypassing grid wait).
func (w *Worker) BalanceRotationNow(ctx context.Context, groupID int64) (string, error) {
	return w.runManualRotationAction(ctx, groupID, false, true)
}

func (w *Worker) runManualRotationAction(ctx context.Context, groupID int64, forceNext, forceBalance bool) (string, error) {
	w.Store.RotationMu.Lock()
	defer w.Store.RotationMu.Unlock()
	rg, err := w.Store.GetRotationGroup(groupID)
	if err != nil || rg == nil {
		return "", fmt.Errorf("编排组不存在")
	}
	if len(rg.Members) == 0 {
		return "", fmt.Errorf("编排组没有成员实例")
	}
	if forceBalance {
		_ = w.Store.SetSetting(balEvalKey(rg.ID), "0")
	}
	accounts, err := w.Store.LoadAccounts(false)
	if err != nil {
		return "", err
	}
	accMap := make(map[int64]app.Account, len(accounts))
	for _, a := range accounts {
		accMap[a.ID] = a
	}
	threshold := numberValue(w.Store.GetSetting("traffic_threshold", "95"))
	if threshold <= 0 || threshold > 100 {
		threshold = 95
	}
	shutdownMode := w.Store.GetSetting("shutdown_mode", "KeepCharging")
	return w.reconcileOneRotationWithOptions(ctx, *rg, accMap, time.Now(), threshold, shutdownMode, forceNext, forceBalance)
}

func (w *Worker) reconcileOneRotation(ctx context.Context, rg app.RotationGroup, accMap map[int64]app.Account, now time.Time, threshold float64, shutdownMode string, forceNext bool) (string, error) {
	return w.reconcileOneRotationWithOptions(ctx, rg, accMap, now, threshold, shutdownMode, forceNext, false)
}

func (w *Worker) stopGroupIdleMembers(ctx context.Context, rg app.RotationGroup, members []app.Account, now time.Time, shutdownMode string, reason string) error {
	anyStopped := false
	for _, member := range members {
		if w.passive(member.ID, now) || member.InstanceStatus != "Running" {
			continue
		}
		if client := w.clientForAccount(member); client != nil {
			mCopy := member
			if _, err := w.stopInstancePreferred(ctx, client, &mCopy, shutdownMode, false); err != nil {
				return fmt.Errorf("排班停机失败 (%s): %w", member.InstanceID, err)
			}
			_ = w.Store.SetInstanceStatus(member.ID, "Stopping")
			_ = w.Store.SetSetting(quietWindowKey(member.ID), "stop")
			anyStopped = true
			w.Store.AddLog("info", fmt.Sprintf("编排组 [%s] %s，已停机实例: %s", rg.Name, reason, member.InstanceID))
		}
	}
	if anyStopped {
		w.markRotationAwaiting(rg.ID, now)
	}
	return nil
}

func (w *Worker) reconcileOneRotationWithOptions(ctx context.Context, rg app.RotationGroup, accMap map[int64]app.Account, now time.Time, threshold float64, shutdownMode string, forceNext, forceBalance bool) (string, error) {
	if err := w.conflict(rg); err != nil {
		return "", err
	}
	for _, m := range rg.Members {
		if !m.Disabled && w.Store != nil && w.Store.AccountHasCriticalEIPSwitch(m.AccountID) {
			return "组内实例正在更换公网 IP，暂停编排切换", nil
		}
	}
	sim := w.DryRun() || rg.Plan.Simulate
	if !sim {
		if msg, handled, err := w.resumeCut(ctx, rg, accMap, now, shutdownMode); handled {
			return msg, err
		}
	}

	offActionByAcc := make(map[int64]string, len(rg.Members))
	eligible := make([]app.Account, 0, len(rg.Members))
	allMembers := make([]app.Account, 0, len(rg.Members))
	for _, m := range rg.Members {
		if m.Disabled {
			continue
		}
		offAct := m.OffAction
		if offAct == "" {
			offAct = "keep"
		}
		offActionByAcc[m.AccountID] = offAct
		a, ok := accMap[m.AccountID]
		if !ok || a.InstanceID == "" || a.CloudPresence == "missing" {
			continue
		}
		if w.Store.Paused(a.ID, now) {
			if a.ID == rg.ActiveAccountID {
				return "当班实例维护中，暂停轮班", nil
			}
			continue
		}
		if a.AutoStartBlocked {
			continue
		}
		allMembers = append(allMembers, a)
		if w.Store.Observation(a.ID).Reclaim && w.Store.GetSetting("spot_notice", "0") == "1" && w.Store.GetSetting("spot_failover", "0") == "1" {
			continue
		}
		if !w.Store.Fixed(a.ID) {
			limit := w.Store.PoolLimit(a)
			if limit > 0 {
				a.MaxTraffic = limit
			}
			if pool, source, ok := w.protectionTrafficAt(ctx, nil, a, a.TrafficUsed, a.TrafficAPIStatus != "error" && a.TrafficAPIStatus != "fallback_cdt" && a.TrafficAPIStatus != "unknown", now); ok && pool >= a.MaxTraffic*threshold/100 && a.MaxTraffic > 0 {
				if !sim && !a.ScheduleBlockedByTraffic && a.SoftBreakerState == "" && !w.confirm(ctx, a, w.clientForAccount(a), pool, a.MaxTraffic*threshold/100, source, now) {
					return "用量待复核，保持原调度", nil
				}
				continue
			}
		}
		overQuota := a.ScheduleBlockedByTraffic || a.SoftBreakerState != "" || (!w.Store.Fixed(a.ID) && a.MaxTraffic > 0 && (a.TrafficUsed/a.MaxTraffic*100) >= threshold)
		if !overQuota && !a.ProtectionSuspended && a.HealthStatus != "error" && (a.InstanceStatus == "Running" || a.InstanceStatus == "Stopped" || a.InstanceStatus == "Starting") {
			eligible = append(eligible, a)
		}
	}

	// Evaluate intentional off-duty gap / daily window BEFORE reporting "all exhausted"!
	var nextSwitchAt, nextEvalAt int64
	var slotKey string
	if rg.Mode == "shift" && !forceNext && hasShiftTimetable(rg) {
		cycle := rg.Cycle
		if cycle == "" {
			cycle = rg.Plan.Cycle
		}
		if cycle == "month" {
			schedID, sKey, nSwitch, phase := computeMonthlyShiftSlot(rg, now)
			slotKey, nextSwitchAt = sKey, nSwitch
			if phase == "window_off" || phase == "gap" {
				reason := "进入按月排班空档日，全组停机待命"
				if phase == "window_off" {
					reason = "每日运行窗口外，全组停机待命"
				}
				if sim {
					return w.simulateGroup(rg, reason)
				}
				if err := w.stopGroupIdleMembers(ctx, rg, allMembers, now, shutdownMode, reason); err != nil {
					return "", err
				}
				_ = w.Store.UpdateRotationRuntimeMeta(rg.ID, nextSwitchAt, 0, phase)
				if rg.ActiveAccountID != 0 || rg.LastSwitchNote != reason {
					_ = w.Store.UpdateRotationActive(rg.ID, 0, reason, now)
				}
				return reason, nil
			}
			_ = schedID
		} else {
			_, sKey, nSwitch, isGap := computeDailyShiftSlot(rg, now)
			slotKey, nextSwitchAt = sKey, nSwitch
			if isGap {
				reason := "进入排班空档时段，全组停机待命"
				if sim {
					return w.simulateGroup(rg, reason)
				}
				if err := w.stopGroupIdleMembers(ctx, rg, allMembers, now, shutdownMode, reason); err != nil {
					return "", err
				}
				_ = w.Store.UpdateRotationRuntimeMeta(rg.ID, nextSwitchAt, 0, "gap")
				if rg.ActiveAccountID != 0 || rg.LastSwitchNote != reason {
					_ = w.Store.UpdateRotationRuntimeMeta(rg.ID, nextSwitchAt, 0, "gap")
					_ = w.Store.UpdateRotationActive(rg.ID, 0, reason, now)
				}
				return reason, nil
			}
		}
	}

	if len(eligible) == 0 {
		if sim {
			return w.simulateGroup(rg, "没有可用实例")
		}
		if len(allMembers) == 0 {
			return "成员均处于维护或手动停机状态", nil
		}
		for _, a := range allMembers {
			if a.HealthStatus == "error" || a.ProtectionSuspended {
				return "", fmt.Errorf("成员状态未确认，保持原解析")
			}
		}
		note := "组内没有可用实例"
		_ = w.Store.UpdateRotationRuntimeMeta(rg.ID, nextSwitchAt, nextEvalAt, "all_exhausted")
		if rg.DomainRecord != "" {
			var ips []string
			if rg.FallbackIP != "" {
				ips = []string{rg.FallbackIP}
				note += "，已切换到备用 IP"
			} else {
				note += "，已清空共享解析"
			}
			if err := w.syncRotationDNS(ctx, rg, ips); err != nil {
				return "", err
			}
		}
		if rg.LastSwitchNote != note {
			_ = w.Store.UpdateRotationActive(rg.ID, 0, note, now)
			w.Store.AddLog("warning", fmt.Sprintf("编排组 [%s] %s", rg.Name, note))
			w.dispatchEvent(ctx, notify.Event{
				Title:   "编排组全员熔断",
				Summary: fmt.Sprintf("编排组 %s 无可用成员实例", rg.Name),
				Text:    fmt.Sprintf("【ECS 控制台】编排组全员熔断\n编排组: %s\n状态: %s\n时间: %s", rg.Name, note, app.BillingNow(now).Format("2006-01-02 15:04:05")),
			})
		}
		return note, nil
	}

	// Pick target active member based on mode.
	currentIdx := -1
	for i, a := range eligible {
		if a.ID == rg.ActiveAccountID {
			currentIdx = i
			break
		}
	}
	target := eligible[0]
	switchReason := ""

	switch rg.Mode {
	case "shift":
		if !forceNext && hasShiftTimetable(rg) {
			cycle := rg.Cycle
			if cycle == "" {
				cycle = rg.Plan.Cycle
			}
			var schedID int64
			if cycle == "month" {
				schedID, slotKey, nextSwitchAt, _ = computeMonthlyShiftSlot(rg, now)
			} else {
				schedID, slotKey, nextSwitchAt, _ = computeDailyShiftSlot(rg, now)
			}
			stalled := w.loadStallState(rg.ID, slotKey).StalledIDs
			foundScheduled := false
			for _, a := range eligible {
				if a.ID == schedID && !stalled[a.ID] {
					target = a
					foundScheduled = true
					if target.ID != rg.ActiveAccountID {
						switchReason = "按排班表切换至 " + accountLabel(target)
					}
					break
				}
			}
			if !foundScheduled {
				if !shiftFailoverAllowed(rg) {
					note := "当前排班成员不可用，且已关闭自动顺延接替"
					_ = w.Store.UpdateRotationRuntimeMeta(rg.ID, nextSwitchAt, 0, "normal")
					return note, nil
				}
				picked := false
				for _, a := range eligible {
					if !stalled[a.ID] {
						target = a
						picked = true
						break
					}
				}
				if !picked {
					target = eligible[0]
				}
				if target.ID != rg.ActiveAccountID {
					switchReason = "排班成员不可用或卡死超时，自动接替至 " + accountLabel(target)
				}
			}
		} else {
			if rg.ShiftHours > 0 && rg.LastSwitchAt > 0 {
				nextSwitchAt = rg.LastSwitchAt + int64(rg.ShiftHours)*3600
			}
			if currentIdx < 0 {
				target = eligible[0]
				switchReason = "初始化/原值班实例不可用，自动切换至 " + accountLabel(target)
			} else if forceNext {
				target = eligible[(currentIdx+1)%len(eligible)]
				switchReason = "手动换班切换至 " + accountLabel(target)
			} else if rg.ShiftHours > 0 && rg.LastSwitchAt > 0 && now.Unix()-rg.LastSwitchAt >= int64(rg.ShiftHours)*3600 {
				target = eligible[(currentIdx+1)%len(eligible)]
				switchReason = fmt.Sprintf("已达 %d 小时轮班周期，自动换班至 %s", rg.ShiftHours, accountLabel(target))
			} else {
				target = eligible[currentIdx]
			}
		}

	case "runtime":
		if currentIdx >= 0 {
			target = eligible[currentIdx]
		}
		if forceNext {
			target = eligible[(currentIdx+1)%len(eligible)]
		} else {
			for _, a := range eligible {
				if w.Store.Observation(a.ID).Runtime+int64(rg.ShiftHours)*3600 <= w.Store.Observation(target.ID).Runtime {
					target = a
				}
			}
		}

	case "balance":
		evalHours := rg.EvalIntervalHours
		if evalHours == 0 {
			evalHours = rg.Plan.EvalIntervalHours
		}
		bucketStart, nEval := balanceGridWindow(now, evalHours)
		nextEvalAt = nEval
		slotKey = fmt.Sprintf("bal:%s", app.BillingNow(now).Format("2006-01-02"))
		stalled := w.loadStallState(rg.ID, slotKey).StalledIDs

		ranked := sortEligibleByLeastTraffic(eligible)
		lowest := ranked[0]
		for _, cand := range ranked {
			if !stalled[cand.ID] {
				lowest = cand
				break
			}
		}

		if currentIdx < 0 {
			target = lowest
			switchReason = "流量均衡选定低用量实例 " + accountLabel(target)
			if bucketStart > 0 {
				_ = w.Store.SetSetting(balEvalKey(rg.ID), fmt.Sprint(bucketStart))
			}
		} else if forceNext {
			target = eligible[(currentIdx+1)%len(eligible)]
			switchReason = "手动切换均衡目标至 " + accountLabel(target)
		} else if forceBalance {
			cur := eligible[currentIdx]
			target = lowest
			if target.ID != cur.ID {
				switchReason = fmt.Sprintf("立即均衡：切换至最低用量实例 %s（差值 %.2f GB）", accountLabel(target), cur.TrafficUsed-target.TrafficUsed)
			}
			if bucketStart > 0 {
				_ = w.Store.SetSetting(balEvalKey(rg.ID), fmt.Sprint(bucketStart))
			}
		} else {
			cur := eligible[currentIdx]
			shouldEval := true
			if evalHours > 0 && !stalled[cur.ID] {
				lastBucket := int64(numberValue(w.Store.GetSetting(balEvalKey(rg.ID), "0")))
				if lastBucket >= bucketStart {
					shouldEval = false
				}
			}
			if !shouldEval {
				target = cur
			} else {
				if bucketStart > 0 {
					_ = w.Store.SetSetting(balEvalKey(rg.ID), fmt.Sprint(bucketStart))
				}
				if lowest.ID != cur.ID && cur.TrafficUsed-lowest.TrafficUsed >= rg.BalanceDiffGB {
					target = lowest
					switchReason = fmt.Sprintf("流量差值达到 %.2f GB（≥%.2f GB），自动均衡切换至 %s", cur.TrafficUsed-lowest.TrafficUsed, rg.BalanceDiffGB, accountLabel(target))
				} else {
					target = cur
				}
			}
		}

	case "failover":
		if forceNext && currentIdx >= 0 {
			target = eligible[(currentIdx+1)%len(eligible)]
			switchReason = "手动主备切换至 " + accountLabel(target)
		} else if currentIdx >= 0 && eligible[currentIdx].InstanceStatus == "Running" {
			target = eligible[currentIdx]
		} else {
			target = eligible[0]
			for _, candidate := range eligible {
				if candidate.InstanceStatus == "Running" {
					target = candidate
					break
				}
			}
			if target.ID != rg.ActiveAccountID {
				switchReason = "主实例不可用/超限，故障转移至 " + accountLabel(target)
			}
		}
	}

	if !forceNext && !hasShiftTimetable(rg) && len(rg.Plan.Hours) == 24 {
		b := app.BillingNow(now)
		nextSwitchAt = b.Truncate(time.Hour).Add(time.Hour).Unix()
		pinned := rg.Plan.Hours[b.Hour()]
		if pinned != 0 {
			for _, a := range eligible {
				if a.ID == pinned {
					target = a
					switchReason = "按小时排班"
					break
				}
			}
		}
	}
	if !forceNext && !forceBalance && currentIdx >= 0 && eligible[currentIdx].InstanceStatus == "Running" && now.Unix()-rg.LastSwitchAt < int64(rg.Plan.Cooldown) && target.ID != rg.ActiveAccountID {
		if sim {
			return w.simulateGroup(rg, "冷却中，保留当前节点")
		}
		return "切换冷却中，保留当前节点", nil
	}
	if sim {
		return w.simulateGroup(rg, "拟由 "+accountLabel(target)+" 当班")
	}
	_ = w.Store.UpdateRotationRuntimeMeta(rg.ID, nextSwitchAt, nextEvalAt, "normal")
	if target.ID == rg.ActiveAccountID {
		switchReason = ""
	}
	warmID := int64(0)
	if !forceNext && target.ID == rg.ActiveAccountID && rg.Mode == "shift" && !hasShiftTimetable(rg) && rg.Plan.Warm > 0 && currentIdx >= 0 && len(eligible) > 1 {
		next := eligible[(currentIdx+1)%len(eligible)]
		due := rg.LastSwitchAt + int64(rg.ShiftHours)*3600
		if len(rg.Plan.Hours) == 24 {
			b := app.BillingNow(now)
			due = b.Truncate(time.Hour).Add(time.Hour).Unix()
			pinned := rg.Plan.Hours[(b.Hour()+1)%24]
			if pinned == 0 {
				due = 0
			} else {
				next = target
				for _, v := range eligible {
					if v.ID == pinned {
						next = v
					}
				}
			}
		}
		if next.ID != target.ID && due > now.Unix() && due-now.Unix() <= int64(rg.Plan.Warm) {
			warmID = next.ID
			if next.InstanceStatus == "Stopped" {
				if client := w.clientForAccount(next); client != nil {
					if err := w.start(ctx, client, next); err != nil {
						return "", err
					}
					_ = w.Store.SetInstanceStatus(next.ID, "Starting")
					w.markRotationAwaiting(rg.ID, now)
				}
			}
		}
	}

	// Keep the previous serving instance until the replacement and DNS are ready.
	if target.InstanceStatus != "Running" {
		client := w.clientForAccount(target)
		if client == nil {
			return "", fmt.Errorf("无法连接目标实例")
		}
		if target.InstanceStatus == "Stopped" {
			if err := w.start(ctx, client, target); err != nil {
				if w.recordRotationStartFailure(rg.ID, slotKey, target.ID, now) {
					w.Store.AddLog("warning", fmt.Sprintf("编排组 [%s] 实例 %s 连续启动失败满 3 次且超 180 秒，标记顺延切换", rg.Name, target.InstanceID))
					w.markRotationAwaiting(rg.ID, now)
				}
				return "", fmt.Errorf("启动 %s 失败，保留原实例: %w", target.InstanceID, err)
			}
			if err := w.Store.SetInstanceStatus(target.ID, "Starting"); err != nil {
				return "", err
			}
			w.markRotationAwaiting(rg.ID, now)
		}
		readyCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
		defer cancel()
		if adv, ok := client.(cloud.AdvancedInstanceClient); ok {
			if err := adv.WaitInstanceReady(readyCtx, target.RegionID, target.InstanceID, 35*time.Second); err != nil {
				w.recordRotationStartFailure(rg.ID, slotKey, target.ID, now)
				w.markRotationAwaiting(rg.ID, now)
				return "", fmt.Errorf("目标尚未就绪: %w", err)
			}
		}
		inst, err := client.DescribeInstance(readyCtx, target.RegionID, target.InstanceID)
		if err != nil || inst == nil || inst.Status != "Running" {
			w.recordRotationStartFailure(rg.ID, slotKey, target.ID, now)
			w.markRotationAwaiting(rg.ID, now)
			return "", fmt.Errorf("目标未确认运行，原实例继续服务")
		}
		if inst.PublicIP != "" || target.PublicIPMode != "eip" {
			target.PublicIP = inst.PublicIP
		}
		target.InstanceStatus = "Running"
		if err := w.Store.SetInstanceStatus(target.ID, "Running"); err != nil {
			return "", err
		}
	}
	w.clearRotationStartFailure(rg.ID, slotKey, target.ID)

	if w.Store.StopBlocked(target.ID) || w.passive(target.ID, time.Now()) {
		return "", fmt.Errorf("目标已暂停")
	}
	targetIP := effectiveAccountIP(target)
	if err := probeService(ctx, targetIP, rg.Plan.Port); err != nil {
		return "", err
	}

	if strings.TrimSpace(rg.DomainRecord) != "" {
		if targetIP == "" {
			return "", fmt.Errorf("目标没有公网 IP，保留原解析")
		}
		ips := []string{targetIP}
		if rg.DNSMode == "round_robin" {
			for _, a := range eligible {
				ip := effectiveAccountIP(a)
				if a.ID != target.ID && a.InstanceStatus == "Running" && ip != "" && probeService(ctx, ip, rg.Plan.Port) == nil {
					ips = append(ips, ip)
				}
			}
		}
		if err := w.syncRotationDNS(ctx, rg, ips); err != nil {
			return "", err
		}
	} else if targetIP != "" && w.ddnsProviderReady() {
		// Sync any explicit dns_records bound to this group.
		ips := []string{targetIP}
		if rg.DNSMode == "round_robin" {
			for _, a := range eligible {
				ip := effectiveAccountIP(a)
				if a.ID != target.ID && a.InstanceStatus == "Running" && ip != "" && probeService(ctx, ip, rg.Plan.Port) == nil {
					ips = append(ips, ip)
				}
			}
		}
		_ = w.SyncBoundDNSForGroup(ctx, rg, ips, target.ID != rg.ActiveAccountID)
	}

	if rg.DNSMode != "round_robin" && rg.Plan.Grace > 0 && target.ID != rg.ActiveAccountID {
		if old, ok := accMap[rg.ActiveAccountID]; ok && old.InstanceStatus == "Running" && !old.AutoStartBlocked && !old.ScheduleBlockedByTraffic && old.SoftBreakerState == "" {
			return w.beginCut(rg, old, target, now)
		}
	}

	// Never stop a standby reserved for an imminent shift.
	// In balance mode, honor per-member OffAction ("stop" vs "keep" — "只停不拉").
	if (rg.Mode == "shift" || rg.Mode == "runtime" || rg.Mode == "balance") && rg.DNSMode != "round_robin" {
		for _, member := range allMembers {
			if member.ID == warmID || w.passive(member.ID, time.Now()) || member.ID == target.ID || member.InstanceStatus != "Running" {
				continue
			}
			if rg.Mode == "balance" && offActionByAcc[member.ID] != "stop" {
				continue
			}
			if client := w.clientForAccount(member); client != nil {
				mCopy := member
				if _, err := w.stopInstancePreferred(ctx, client, &mCopy, shutdownMode, false); err != nil {
					return "", fmt.Errorf("目标已就绪，旧实例停机失败: %w", err)
				} else {
					_ = w.Store.SetInstanceStatus(member.ID, "Stopping")
					_ = w.Store.SetSetting(quietWindowKey(member.ID), "stop")
					w.markRotationAwaiting(rg.ID, now)
					w.Store.AddLog("info", fmt.Sprintf("编排组 [%s] 下班停机实例: %s", rg.Name, member.InstanceID))
				}
			}
		}
	}

	if target.ID != rg.ActiveAccountID || switchReason != "" {
		if switchReason == "" {
			switchReason = "当前值班实例: " + accountLabel(target)
		}
		if err := w.Store.UpdateRotationActive(rg.ID, target.ID, switchReason, now); err != nil {
			return "", err
		}
		if targetIP != "" && strings.TrimSpace(rg.DomainRecord) != "" && w.ddnsProviderReady() {
			// Also sync any extra explicit dns_records bound to this group.
			_ = w.SyncBoundDNSForGroup(ctx, rg, []string{targetIP}, true)
		}
		domainLabel := firstNonEmpty(strings.Join(rg.BoundDomains, ", "), rg.DomainRecord, "未绑定")
		w.Store.AddLog("info", fmt.Sprintf("编排组 [%s] %s", rg.Name, switchReason))
		w.dispatchEvent(ctx, notify.Event{
			Title:   "编排组切换通知",
			Summary: fmt.Sprintf("[%s] %s", rg.Name, switchReason),
			Text: fmt.Sprintf("【ECS 控制台】编排组切换通知\n编排组: %s (%s)\n当前值班: %s (%s)\n公网 IP: %s\n绑定域名: %s\n说明: %s",
				rg.Name, rg.Mode, accountLabel(target), target.InstanceID, targetIP, domainLabel, switchReason),
		})
		return switchReason, nil
	}
	return "当前值班实例未变化: " + accountLabel(target), nil
}

func (w *Worker) syncRotationDNS(ctx context.Context, rg app.RotationGroup, ips []string) error {
	if !w.ddnsEnabled() {
		return fmt.Errorf("请先启用域名解析并配置凭据")
	}
	if err := w.syncDNS(ctx, rg.DomainRecord, ips, rg.DNSProxied); err != nil {
		return err
	}
	if len(ips) > 0 && w.ddnsProviderReady() {
		if recs, rErr := w.Store.ListDNSRecordsForTarget("group", rg.ID); rErr == nil && len(recs) > 0 {
			now := time.Now().Unix()
			joined := strings.Join(ips, ",")
			for _, r := range recs {
				if strings.EqualFold(r.Record, rg.DomainRecord) {
					_ = w.Store.UpdateDNSRecordSync(r.ID, joined, "ok", "", now, r.LastIP != joined || r.LastAt == 0)
					continue
				}
				if err := w.syncDNS(ctx, r.Record, ips, r.Proxied); err == nil {
					_ = w.Store.UpdateDNSRecordSync(r.ID, joined, "ok", "", now, r.LastIP != joined || r.LastAt == 0)
				}
			}
		}
	}
	return nil
}
