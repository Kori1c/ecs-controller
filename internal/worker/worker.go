package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/inventory"
	"github.com/Kori1c/ecs-controller/internal/notify"
	"github.com/Kori1c/ecs-controller/internal/store"
)

type Worker struct {
	Store               *store.Store
	Cloud               cloud.Client
	CloudFactory        func(app.AccountGroup) cloud.Client
	SyncDNSFunc         func(ctx context.Context, name string, ips []string, proxy bool) error
	Log                 *log.Logger
	AsyncNotifications  bool
	deferSharedSchedule bool
}

const cloudInventoryInterval = 10 * time.Minute

var monitorWake = make(chan struct{}, 1)

// TriggerMonitorNow wakes the background Monitor loop to run an immediate patrol cycle.
func (w *Worker) TriggerMonitorNow() {
	select {
	case monitorWake <- struct{}{}:
	default:
	}
}

func nextMonitorWait(now time.Time, interval time.Duration, offsetSetting string) time.Duration {
	if offsetSetting == "" || interval < time.Minute {
		return interval
	}
	offsetSec, err := strconv.Atoi(strings.TrimSpace(offsetSetting))
	if err != nil || offsetSec < 0 || offsetSec > 59 {
		return interval
	}
	target := now.Add(interval).Truncate(time.Minute).Add(time.Duration(offsetSec) * time.Second)
	for target.Sub(now) < 5*time.Second {
		target = target.Add(time.Minute)
	}
	return target.Sub(now)
}

// ProbeGuardValid filters out distorted probe readings (e.g. docker0/LAN traffic or unit errors):
// 1. > 1.5x pool quota
// 2. > 3.0x cloud API reading when cloud API has already reached >= 20% of pool quota
func ProbeGuardValid(probeGB, apiGB, quotaGB float64, apiAvailable bool) bool {
	if !validTraffic(probeGB) {
		return false
	}
	if quotaGB > 0 && probeGB > quotaGB*1.5 {
		return false
	}
	if apiAvailable && quotaGB > 0 && apiGB >= quotaGB*0.2 && probeGB > apiGB*3.0 {
		return false
	}
	return true
}

func cmsTrafficErrorMessage(err error) string {
	if cloud.IsMetricNoDataError(err) {
		return "云端数据尚未更新，请稍后再试"
	}
	return "CMS 实例流量暂不可用: " + err.Error()
}

func (w *Worker) Monitor(ctx context.Context, interval time.Duration) {
	if interval < 30*time.Second {
		interval = 30 * time.Second
	}
	timer := time.NewTimer(nextMonitorWait(time.Now(), interval, w.Store.GetSetting("reconcile_offset", "")))
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-monitorWake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		}
		{
			_ = w.Store.SetSetting("monitor_started", fmt.Sprint(time.Now().Unix()))
			now := time.Now()
			if err := w.Store.ResetMonthlyTraffic(); err != nil {
				w.Store.AddLog("warning", "月度流量状态重置失败: "+err.Error())
			}
			maintenanceDay := app.BillingNow(now).Format("2006-01-02")
			if w.Store.GetSetting("maintenance_day", "") != maintenanceDay {
				if err := w.Store.PruneMaintenance(now); err != nil {
					w.Store.AddLog("warning", "数据库历史清理失败: "+err.Error())
				}
				_ = w.Store.SetSetting("maintenance_day", maintenanceDay)
			}
			if app.BillingNow(now).Hour() == 4 && w.Store.GetSetting("vacuum_day", "") != maintenanceDay {
				if err := w.Store.Vacuum(); err != nil {
					w.Store.AddLog("warning", "数据库 VACUUM 失败: "+err.Error())
				}
				_ = w.Store.SetSetting("vacuum_day", maintenanceDay)
			}
			if !w.DryRun() {
				w.autoRecoverSoftBreakers(ctx, now)
			}
			accounts, err := w.Store.LoadAccounts(false)
			if err != nil {
				w.Store.AddLog("error", "读取监控账号失败: "+err.Error())
				timer.Reset(nextMonitorWait(time.Now(), interval, w.Store.GetSetting("reconcile_offset", "")))
				continue
			}

			threshold, _ := strconv.ParseFloat(w.Store.GetSetting("traffic_threshold", "95"), 64)
			if threshold <= 0 || threshold > 100 {
				threshold = 95
			}
			thresholdAction := w.Store.GetSetting("threshold_action", "stop_and_notify")
			shutdownMode := w.Store.GetSetting("shutdown_mode", "KeepCharging")
			keepAlive := w.Store.GetSetting("keep_alive", "0") == "1"
			monthlyAutoStart := w.Store.GetSetting("monthly_auto_start", "0") == "1"
			enableBilling := w.Store.GetSetting("enable_billing", "0") == "1"
			apiInterval, _ := strconv.ParseInt(w.Store.GetSetting("api_interval", "600"), 10, 64)
			if apiInterval < 30 {
				apiInterval = 600
			}
			shared := w.sharedMembers(accounts)
			sem := make(chan struct{}, 6)
			var wg sync.WaitGroup
			for i := range accounts {
				account := accounts[i]
				if account.InstanceID == "" || account.CloudPresence == "missing" {
					continue
				}
				wg.Add(1)
				go func(acc app.Account) {
					defer wg.Done()
					select {
					case sem <- struct{}{}:
						defer func() { <-sem }()
					case <-ctx.Done():
						return
					}
					member := *w
					member.deferSharedSchedule = shared[acc.ID]
					member.processMonitorAccount(ctx, acc, now, threshold, thresholdAction, shutdownMode, keepAlive, monthlyAutoStart, apiInterval)
				}(account)
			}
			wg.Wait()
			w.completeSharedChecks(ctx, shared, now, threshold, thresholdAction, shutdownMode, keepAlive, monthlyAutoStart)
			// Reconcile multi-instance orchestration groups after fresh traffic checks.
			w.reconcileRotations(ctx, now, threshold, shutdownMode)
			// Billing is independent of CMS/ECS refresh failures and runs after
			// protection decisions so slow billing cannot delay this cycle's stops.
			if enableBilling {
				w.refreshBillingAccounts(ctx, accounts, now)
			}
			// Inventory and periodic DNS reconciliation can each take many
			// seconds. Existing instances get a protection decision first.
			w.reconcileCloudInventory(ctx, time.Now())
			if (w.ddnsEnabled() || w.ddnsProviderReady()) && !w.DryRun() {
				lastDDNS, _ := strconv.ParseInt(w.Store.GetSetting("last_ddns_reconcile", "0"), 10, 64)
				if now.Unix()-lastDDNS >= 6*60*60 {
					w.syncAllDDNS(ctx)
					_ = w.Store.SetSetting("last_ddns_reconcile", strconv.FormatInt(now.Unix(), 10))
				}
			}
			w.runDailyTrafficSummary(ctx, now)
			if ctx.Err() == nil {
				w.finishCycle(ctx, now, interval)
			}
		}
		timer.Reset(nextMonitorWait(time.Now(), interval, w.Store.GetSetting("reconcile_offset", "")))
	}
}

func (w *Worker) processMonitorAccount(ctx context.Context, account app.Account, now time.Time, threshold float64, thresholdAction, shutdownMode string, keepAlive, monthlyAutoStart bool, apiInterval int64) {
	client := w.clientForAccount(account)
	if client == nil {
		return
	}
	transient := account.InstanceStatus == "Starting" || account.InstanceStatus == "Stopping" || account.InstanceStatus == "Pending" || account.InstanceStatus == "Unknown"
	if w.Store.GetSetting("spot_notice", "0") == "1" && strings.HasPrefix(account.SpotStrategy, "Spot") {
		apiInterval = min(apiInterval, int64(60))
	}
	if w.Store.GetSetting("burst_mbps", "0") != "0" {
		apiInterval = min(apiInterval, int64(60))
	}
	if w.Store.GetSetting(w.evidenceKey(account, now), "") != "" {
		apiInterval = min(apiInterval, 60)
	}
	if account.MaxTraffic > 0 && account.TrafficUsed/account.MaxTraffic*100 >= threshold-8 {
		apiInterval = min(apiInterval, int64(60))
	}
	last := w.Store.Observation(account.ID).Seen
	shouldRefresh := last <= 0 || now.Unix()-last >= apiInterval-2 || account.UpdatedAt <= 0 || now.Unix()-account.UpdatedAt >= apiInterval || transient || (now.Minute() == 0 && now.Unix()-account.UpdatedAt >= 55)
	if !shouldRefresh {
		w.runCachedAutomation(ctx, client, &account, now, threshold, thresholdAction, shutdownMode, keepAlive, monthlyAutoStart)
		return
	}
	oldPublicIP := account.PublicIP
	oldStatus := account.InstanceStatus
	describe, cancelDescribe := context.WithTimeout(ctx, 10*time.Second)
	instance, describeErr := client.DescribeInstance(describe, account.RegionID, account.InstanceID)
	cancelDescribe()
	if describeErr == nil && instance == nil {
		describeErr = fmt.Errorf("实例查询未返回有效信息")
	}
	if describeErr != nil {
		if removed, cleanupErr := w.cleanupMissingReleaseFailed(account, describeErr); cleanupErr != nil {
			w.Store.AddLog("warning", "清理释放失败残留记录失败: "+cleanupErr.Error())
		} else if removed {
			return
		}
		if cloud.IsNotFound(describeErr) {
			if w.passive(account.ID, now) {
				w.preview(account, false, now)
				return
			}
			if purgeErr := w.purgeMissingAccount(ctx, account); purgeErr != nil {
				w.Store.AddLog("warning", "清理云端不存在实例失败: "+purgeErr.Error())
			}
			return
		}
		metadata := map[string]any{"health_status": "error", "traffic_api_status": "unknown", "traffic_api_message": describeErr.Error()}
		previousReason := account.ProtectionSuspendReason
		account.ProtectionSuspended = true
		account.ProtectionSuspendReason = protectionErrorReason(describeErr)
		if account.ProtectionSuspendReason != previousReason || account.ProtectionSuspendReason == "traffic_api_error" {
			account.ProtectionNotifiedAt = 0
		}
		w.notifyProtectionError(ctx, &account, describeErr, now)
		metadata["protection_suspended"] = account.ProtectionSuspended
		metadata["protection_suspend_reason"] = account.ProtectionSuspendReason
		metadata["protection_suspend_notified_at"] = account.ProtectionNotifiedAt
		_ = w.Store.UpdateAccountStatus(account.ID, account.TrafficUsed, account.InstanceStatus, now.Unix(), metadata)
		return
	}
	account.InstanceStatus, account.PublicIP, account.PrivateIP, account.InstanceType = instance.Status, instance.PublicIP, instance.PrivateIP, instance.InstanceType
	if instance.StoppedMode != "" {
		account.StoppedMode = instance.StoppedMode
	}
	if instance.InstanceChargeType != "" {
		account.InstanceChargeType = instance.InstanceChargeType
	}
	if instance.SpotStrategy != "" {
		account.SpotStrategy = instance.SpotStrategy
	}
	if instance.SpotPriceLimit > 0 {
		account.SpotPriceLimit = instance.SpotPriceLimit
	}
	if instance.VPCID != "" {
		account.VPCID = instance.VPCID
	}
	if instance.VSwitchID != "" {
		account.VSwitchID = instance.VSwitchID
	}
	if instance.SecurityGroupID != "" {
		account.SecurityGroupID = instance.SecurityGroupID
	}
	if instance.ZoneID != "" {
		account.ZoneID = instance.ZoneID
	}
	account.LastSeenAt, account.MissingCount, account.MissingSince, account.CloudPresence = now.Unix(), 0, 0, "present"
	if account.PublicIPMode == "eip" && account.EIPAddress != "" {
		account.PublicIP = account.EIPAddress
	}
	account.HealthStatus, account.UpdatedAt = "ok", now.Unix()
	w.inspectNetwork(ctx, client, account, *instance, now)
	confirmed := w.observeStop(ctx, account, now)
	if !confirmed && oldStatus != "" && oldStatus != account.InstanceStatus {
		qk := w.Store.GetSetting(quietWindowKey(account.ID), "")
		isQuietTransition := (qk == "stop" && (account.InstanceStatus == "Stopping" || account.InstanceStatus == "Stopped")) ||
			(qk == "start" && (account.InstanceStatus == "Starting" || account.InstanceStatus == "Running"))
		if qk == "start" && account.InstanceStatus == "Running" {
			_ = w.Store.SetSetting(quietWindowKey(account.ID), "")
		}
		if !isQuietTransition {
			w.dispatchEvent(ctx, statusEvent(account, oldStatus, account.InstanceStatus, "系统监控检测到实例状态变化。"))
		}
	}
	if account.InstanceStatus == "Running" && w.Store.GetSetting(dnsVerifyPendingKey(account.ID), "") == "1" {
		_ = w.Store.SetSetting(dnsVerifyPendingKey(account.ID), "0")
		if !w.passive(account.ID, now) && account.SoftBreakerState == "" {
			_ = w.SyncBoundDNSForAccount(ctx, account, true, false)
		}
	}
	sampleCtx, cancelSample := context.WithTimeout(ctx, 18*time.Second)
	sample, trafficErr := w.SampleTraffic(sampleCtx, client, account, now)
	cancelSample()
	traffic := sample.GB
	if trafficErr != nil {
		if p, _ := w.Store.GetProbeByAccount(account.ID); p != nil && p.Online && p.Enabled && p.BillingMonth == app.BillingNow(now).Format("2006-01") {
			w.recordReading(ctx, account, TrafficReading{}, now)
		}
		w.handleTrafficError(ctx, client, &account, now, threshold, thresholdAction, shutdownMode, cmsTrafficErrorMessage(trafficErr), trafficErr, keepAlive, monthlyAutoStart)
		if err := w.Store.SaveObservation(account); err != nil {
			w.Store.AddLog("error", "保存流量保护状态失败: "+err.Error())
		}
		return
	}
	w.recordReading(ctx, account, sample, now)
	account.TrafficUsed = traffic
	account.TrafficBillingMonth = app.BillingNow(now).Format("2006-01")
	if account.ProtectionSuspended {
		account.ProtectionNotifiedAt = 0
	}
	account.TrafficAPIStatus, account.TrafficAPIMessage, account.ProtectionSuspended, account.ProtectionSuspendReason = "ok", "", false, ""
	_ = w.Store.AddTrafficHistory(account.ID, traffic, now)
	if limit := w.Store.PoolLimit(account); limit <= 0 || traffic < limit*threshold/100 {
		_ = w.Store.CalibrateProbe(account.ID, account.TrafficBillingMonth, sample.RawGB*(1<<30))
	}
	w.applyTrafficProtection(ctx, client, &account, now, threshold, thresholdAction, shutdownMode, traffic, true, keepAlive, monthlyAutoStart)
	if err := w.Store.SaveObservation(account); err != nil {
		w.Store.AddLog("error", "保存监控状态失败: "+err.Error())
	}
	if !w.passive(account.ID, now) && account.PublicIP != "" && account.PublicIP != oldPublicIP && account.SoftBreakerState == "" && !w.Store.AccountHasCriticalEIPSwitch(account.ID) {
		_ = w.syncDDNSAccount(ctx, account)
		_ = w.SyncBoundDNSForAccount(ctx, account, true, false)
		w.dispatchEvent(ctx, notify.Event{Title: "公网 IP 已变化", Summary: fmt.Sprintf("%s 公网 IP 已从 %s 变为 %s", accountLabel(account), oldPublicIP, account.PublicIP), AccountID: accountLabel(account), Text: fmt.Sprintf("【ECS 控制台】公网 IP 已变化\n实例: %s\n实例 ID: %s\n旧 IP: %s\n新 IP: %s\n时间: %s", accountLabel(account), account.InstanceID, oldPublicIP, account.PublicIP, app.BillingNow(now).Format("2006-01-02 15:04:05")), Fields: map[string]string{"old_ip": oldPublicIP, "new_ip": account.PublicIP, "instance_id": account.InstanceID}})
	}
}

func (w *Worker) reconcileCloudInventory(ctx context.Context, now time.Time) {
	groups, err := w.Store.LoadGroups()
	if err != nil {
		w.Store.AddLog("warning", "读取云端对账账号失败: "+err.Error())
		return
	}
	for _, group := range groups {
		attemptKey := "inventory_reconcile_attempt_" + group.GroupKey
		lastAttempt, _ := strconv.ParseInt(w.Store.GetSetting(attemptKey, "0"), 10, 64)
		if lastAttempt > 0 && now.Unix()-lastAttempt < int64(cloudInventoryInterval.Seconds()) {
			continue
		}
		// Record attempts as well as successes so a temporary provider failure
		// cannot turn the once-per-ten-minute inventory call into a retry storm.
		_ = w.Store.SetSetting(attemptKey, strconv.FormatInt(now.Unix(), 10))
		client := w.Cloud
		if w.CloudFactory != nil {
			client = w.CloudFactory(group)
		}
		if client == nil {
			continue
		}
		syncCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		var logf func(string, ...any)
		if w.Log != nil {
			logf = w.Log.Printf
		}
		result, syncErr := inventory.SyncGroup(syncCtx, w.Store, group, client, now, logf)
		cancel()
		if syncErr != nil {
			w.Store.AddLog("warning", fmt.Sprintf("云端实例自动对账失败 [%s/%s]: %v", group.Remark, group.RegionID, syncErr))
			continue
		}
		_ = w.Store.SetSetting("inventory_reconcile_success_"+group.GroupKey, strconv.FormatInt(now.Unix(), 10))
		if result.Purged > 0 || result.Recovered > 0 {
			w.Store.AddLog("info", fmt.Sprintf("云端实例自动对账完成 [%s/%s]：云端 %d 台，清理 %d 台，恢复 %d 台", group.Remark, group.RegionID, result.RemoteCount, result.Purged, result.Recovered))
		}
	}
	w.purgeOrphanedRows(ctx, groups, now)
}

// purgeOrphanedRows cleans rows whose (account, region) pair is no longer
// described by any configured group. Such a row is invisible to the per-group
// inventory pass, so without this sweep it could keep showing an instance that
// was deleted in the Aliyun console.
func (w *Worker) purgeOrphanedRows(ctx context.Context, groups []app.AccountGroup, now time.Time) {
	orphans, err := inventory.OrphanGroups(w.Store, groups)
	if err != nil {
		w.Store.AddLog("warning", "读取待清理实例失败: "+err.Error())
		return
	}
	for _, group := range orphans {
		key := group.AccessKeyID + "|" + group.RegionID
		attemptKey := "inventory_orphan_attempt_" + key
		lastAttempt, _ := strconv.ParseInt(w.Store.GetSetting(attemptKey, "0"), 10, 64)
		if lastAttempt > 0 && now.Unix()-lastAttempt < int64(cloudInventoryInterval.Seconds()) {
			continue
		}
		_ = w.Store.SetSetting(attemptKey, strconv.FormatInt(now.Unix(), 10))
		client := w.Cloud
		if w.CloudFactory != nil {
			client = w.CloudFactory(group)
		}
		if client == nil {
			continue
		}
		syncCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		var logf func(string, ...any)
		if w.Log != nil {
			logf = w.Log.Printf
		}
		purged, purgeErr := inventory.PurgeAbsent(syncCtx, w.Store, group, client, now, logf)
		cancel()
		if purgeErr != nil {
			w.Store.AddLog("warning", fmt.Sprintf("清理账号组外的残留实例失败 [%s]: %v", group.RegionID, purgeErr))
			continue
		}
		if purged > 0 {
			w.Store.AddLog("info", fmt.Sprintf("已清理账号组配置之外的残留实例 %d 台 [%s]", purged, group.RegionID))
		}
	}
}

// cleanupMissingReleaseFailed removes a terminal local release failure after
// the per-instance API confirms that the exact cloud instance is gone. This
// deliberately does not touch EIPs or other resources because an address may
// already have been reused by a replacement instance.
func (w *Worker) cleanupMissingReleaseFailed(account app.Account, describeErr error) (bool, error) {
	if account.InstanceStatus != "ReleaseFailed" || !cloud.IsNotFound(describeErr) {
		return false, nil
	}
	removed, err := w.Store.PurgeCloudMissing(account.AccessKeyID, account.RegionID, account.InstanceID)
	if err == nil && removed {
		w.Store.AddLog("info", "已清理云端不存在的释放失败残留记录")
	}
	return removed, err
}

func (w *Worker) purgeMissingAccount(ctx context.Context, account app.Account) error {
	beforeAccounts, err := w.Store.LoadAccounts(false)
	if err != nil {
		return err
	}
	removed, err := w.Store.PurgeCloudMissing(account.AccessKeyID, account.RegionID, account.InstanceID)
	if err != nil {
		return err
	}
	if !removed {
		return nil
	}
	if !w.passive(account.ID, time.Now()) && !account.ScheduleBlockedByTraffic && !account.AutoStartBlocked {
		if tpl, tplErr := w.Store.FindSpotTemplateForInstance(account.GroupKey, account.InstanceID, account.ID); tplErr == nil && tpl != nil && tpl.Enabled {
			jobID := fmt.Sprintf("spot-rebuild-%d-%d", tpl.ID, time.Now().UnixNano())
			if err := w.Store.EnqueueJob(jobID, "rebuild_spot", strconv.FormatInt(tpl.ID, 10), map[string]any{"templateId": tpl.ID, "oldAccountId": account.ID, "reason": "监控检测到抢占式实例被回收"}); err != nil {
				w.Store.AddLog("warning", "抢占式实例自动重建入队失败: "+err.Error())
			} else {
				w.Store.AddLog("info", "检测到抢占式实例被回收，已加入自动重建队列: "+account.InstanceID)
			}
		}
	}
	if !w.passive(account.ID, time.Now()) && w.ddnsEnabled() {
		jobID := fmt.Sprintf("missing-ddns-%s-%d", account.InstanceID, time.Now().UnixNano())
		payload := map[string]any{"account": ddnsPayloadAccount(account), "before": ddnsPayloadAccounts(beforeAccounts)}
		if err := w.Store.EnqueueJob(jobID, "delete_ddns", strconv.FormatInt(account.ID, 10), payload); err != nil {
			return fmt.Errorf("enqueue DDNS cleanup: %w", err)
		}
		_ = w.Store.SetSetting("last_ddns_reconcile", "0")
	}
	w.Store.AddLog("info", "已彻底清理云端不存在的实例记录")
	return nil
}

func (w *Worker) protectionTraffic(ctx context.Context, client cloud.Client, account app.Account, cmsTraffic float64) (float64, string) {
	traffic, source, _ := w.protectionTrafficStatus(ctx, client, account, cmsTraffic, true)
	return traffic, source
}

// protectionTrafficStatus combines three independent traffic signals:
// 1) Group-aggregated CMS instance traffic (summing all active instances in the same group),
// 2) Local vnstat/interface probe traffic (60s real-time reporting, calibrated with cloud),
// 3) Account-level CDT traffic pool (cached per AccessKey + mainland/overseas scope).
// Taking the maximum guards against both multi-instance split usage and Aliyun API delay.
func (w *Worker) protectionTrafficStatus(ctx context.Context, client cloud.Client, account app.Account, cmsTraffic float64, cmsAvailable bool) (float64, string, bool) {
	return w.protectionTrafficAt(ctx, client, account, cmsTraffic, cmsAvailable, time.Now())
}
func (w *Worker) protectionTrafficAt(ctx context.Context, client cloud.Client, account app.Account, cmsTraffic float64, cmsAvailable bool, now time.Time) (float64, string, bool) {
	cycle := app.BillingNow(now).Format("2006-01")
	if !validTraffic(cmsTraffic) || account.TrafficBillingMonth != "" && account.TrafficBillingMonth != cycle {
		cmsAvailable = false
	}

	bestTraffic := 0.0
	bestSource := ""
	anyAvailable := false

	// Determine the shared billing scope without editing group configuration.
	groupKeys := map[string]bool{account.GroupKey: true}
	if w.Store != nil && account.GroupKey != "" {
		groups, _ := w.Store.LoadGroups()
		key := w.Store.PoolKeyForAccount(account)
		for _, g := range groups {
			if g.GroupKey == account.GroupKey {
				key = g.PoolID()
				break
			}
		}
		for _, g := range groups {
			if key != "" && g.PoolID() == key {
				groupKeys[g.GroupKey] = true
			}
		}
	}
	// 1. Group-summed CMS traffic.
	if cmsAvailable {
		groupCMS := cmsTraffic
		if w.Store != nil && w.Store.Fixed(account.ID) {
			groupCMS = 0
		}
		if w.Store != nil && account.GroupKey != "" {
			if siblings, err := w.Store.LoadAccounts(false); err == nil {
				sum := 0.0
				seen := map[string]bool{}
				matched := false
				for _, sib := range siblings {
					if !groupKeys[sib.GroupKey] || sib.CloudPresence == "missing" || sib.InstanceID == "" || !validTraffic(sib.TrafficUsed) {
						continue
					}
					if w.Store.Fixed(sib.ID) {
						continue
					}
					id := sib.RegionID + "|" + sib.InstanceID
					if sib.ID != account.ID && (seen[id] || id == account.RegionID+"|"+account.InstanceID) {
						continue
					}
					seen[id] = true
					if sib.ID == account.ID {
						sum += cmsTraffic
						matched = true
					} else if sib.TrafficAPIStatus != "fallback_cdt" && sib.TrafficAPIStatus != "error" && sib.TrafficAPIStatus != "unknown" && (sib.TrafficBillingMonth == "" || sib.TrafficBillingMonth == cycle) {
						sum += sib.TrafficUsed
					}
				}
				if matched && sum > groupCMS {
					groupCMS = sum
				}
			}
		}
		bestTraffic = groupCMS
		bestSource = "CMS"
		anyAvailable = true
	}

	// 2. Local real-time traffic probe (group-summed if multiple members have probes).
	if w.Store != nil {
		if probes, err := w.Store.ListProbes(); err == nil && len(probes) > 0 {
			groupProbe := 0.0
			probeHit := false
			seenProbe := map[string]bool{}
			siblingIDs := map[int64]bool{account.ID: true}
			if account.GroupKey != "" {
				if siblings, sErr := w.Store.LoadAccounts(false); sErr == nil {
					for _, sib := range siblings {
						if groupKeys[sib.GroupKey] && sib.CloudPresence != "missing" {
							siblingIDs[sib.ID] = true
						}
					}
				}
			}
			poolLimit := w.Store.PoolLimit(account)
			for _, p := range probes {
				if !p.Enabled || !p.Online || p.BillingMonth != cycle || p.LastReportAt == 0 || now.Unix()-p.LastReportAt > 300 {
					continue
				}
				if app.BillingNow(time.Unix(p.LastReportAt, 0)).Format("2006-01") != cycle {
					continue
				}
				if siblingIDs[p.AccountID] && !w.Store.Fixed(p.AccountID) && !seenProbe[p.InstanceID] {
					if !ProbeGuardValid(p.EffectiveGB, bestTraffic, poolLimit, cmsAvailable) {
						continue
					}
					seenProbe[p.InstanceID] = true
					groupProbe += p.EffectiveGB
					probeHit = true
				}
			}
			if probeHit && ProbeGuardValid(groupProbe, bestTraffic, poolLimit, cmsAvailable) {
				if !anyAvailable || groupProbe > bestTraffic {
					bestTraffic = groupProbe
					bestSource = "探针"
					anyAvailable = true
				}
			}
		}
	}

	// 3. Account-level CDT traffic pool (shared across same AK + mainland/overseas).
	cdtScope := w.Store.PoolKeyForAccount(account)
	cdtTraffic := 0.0
	ttl := w.cdtTTL()
	hasCDT := false
	if w.Store != nil {
		if cdtScope != "" {
			if cached, ok := w.Store.GetSharedBillingCache(cdtScope, "cdt_traffic", cycle, ttl); ok {
				cdtTraffic, hasCDT = cacheTraffic(cached)
			}
		}
		if !hasCDT && cdtScope == "" && account.ID > 0 {
			if cached, ok := w.Store.GetBillingCache(account.ID, "cdt_protection", cycle, ttl); ok {
				cdtTraffic, hasCDT = cacheTraffic(cached)
			}
		}
	}
	if !hasCDT && client != nil {
		read, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		if fetched, err := client.GetTraffic(read, account.RegionID); err == nil && validTraffic(fetched) {
			cdtTraffic = fetched
			hasCDT = true
			if w.Store != nil {
				if cdtScope != "" {
					_ = w.Store.SetSharedBillingCache(cdtScope, "cdt_traffic", cycle, map[string]any{"traffic": fetched})
				}
				if account.ID > 0 {
					_ = w.Store.SetBillingCache(account.ID, "cdt_protection", cycle, map[string]any{"traffic": fetched})
					_ = w.Store.SetBillingCache(account.ID, "cdt_traffic", cycle, map[string]any{"traffic": fetched})
				}
			}
		}
	}
	if hasCDT {
		if !anyAvailable || cdtTraffic >= bestTraffic {
			bestTraffic = cdtTraffic
			bestSource = "CDT"
			anyAvailable = true
		}
	}

	return bestTraffic, bestSource, anyAvailable
}

// Use a TTL slightly shorter than the requested cadence. A poll at
// exactly 60 s must not reuse a cache populated seconds into the last poll.
func (w *Worker) cdtTTL() time.Duration {
	if w.Store == nil {
		return 5 * time.Minute
	}
	return time.Duration(min(300, w.Store.Interval()-5)) * time.Second
}
func cacheTraffic(data map[string]any) (float64, bool) {
	n, err := strconv.ParseFloat(fmt.Sprint(data["traffic"]), 64)
	return n, err == nil && validTraffic(n)
}

func (w *Worker) runCachedAutomation(ctx context.Context, client cloud.Client, account *app.Account, now time.Time, threshold float64, thresholdAction, shutdownMode string, keepAlive, monthlyAutoStart bool) {
	// Cached and fresh checks must enforce identical protection and interlocks.
	month := app.BillingNow(now).Format("2006-01")
	cmsOK := !account.ProtectionSuspended && account.TrafficAPIStatus != "error" && account.TrafficAPIStatus != "unknown" && account.TrafficAPIStatus != "fallback_cdt" && (account.TrafficBillingMonth == month || account.TrafficBillingMonth == "")
	w.applyTrafficProtection(ctx, client, account, now, threshold, thresholdAction, shutdownMode, account.TrafficUsed, cmsOK, keepAlive, monthlyAutoStart)
	if err := w.Store.SaveObservation(*account); err != nil {
		w.Store.AddLog("error", "保存缓存自动化状态失败: "+err.Error())
	}
}

// applyTrafficProtection runs the same threshold and auto-start decisions
// after a fresh CMS sample or after CMS failed and CDT supplied the fallback.
func (w *Worker) applyTrafficProtection(ctx context.Context, client cloud.Client, account *app.Account, now time.Time, threshold float64, thresholdAction, shutdownMode string, cmsTraffic float64, cmsAvailable, keepAlive, monthlyAutoStart bool) bool {
	protectionTraffic, protectionSource, available := w.protectionTrafficAt(ctx, client, *account, cmsTraffic, cmsAvailable, now)
	if !available {
		account.ProtectionSuspended = true
		if account.ProtectionSuspendReason == "" {
			account.ProtectionSuspendReason = "traffic_api_error"
		}
		return false
	}
	account.ProtectionSuspended, account.ProtectionSuspendReason = false, ""
	usagePercent := 0.0
	limitGB := w.Store.PoolLimit(*account)
	if limitGB > 0 {
		usagePercent = protectionTraffic / limitGB * 100
	}
	forceStop := w.Store != nil && w.Store.GetSetting("force_stop", "0") == "1"
	requiresProtection := limitGB > 0 && threshold > 0 && threshold <= 100 && protectionTraffic >= limitGB*threshold/100 && !w.Store.Fixed(account.ID)
	if w.passive(account.ID, now) {
		w.preview(*account, requiresProtection, now)
		return true
	}
	var rule *protectionRule
	if requiresProtection && thresholdAction != "notify_only" {
		rule = w.ruleFor(*account, limitGB, threshold)
		if !w.confirm(ctx, *account, client, protectionTraffic, limitGB*threshold/100, protectionSource, now) {
			return false
		}
	}
	if w.Store.Fixed(account.ID) {
		usagePercent = 0
	}
	if t := int64(numberValue(w.Store.GetSetting(fmt.Sprint("probe_notified_", account.ID), "0"))); t > account.ProtectionNotifiedAt {
		account.ProtectionNotifiedAt = t
	}
	if !requiresProtection {
		account.ProtectionNotifiedAt = 0
		w.checkWarnings(ctx, *account, now, usagePercent, threshold)
	}
	protectionAction := ""
	if requiresProtection {
		if thresholdAction == "notify_only" {
			protectionAction = fmt.Sprintf("仅发送告警（来源：%s）", protectionSource)
		} else {
			reason := fmt.Sprintf("%s 流量达到保护阈值 (%.2f%%)", protectionSource, usagePercent)
			actionSummary, acted, actErr := w.executeAction(ctx, client, account, now, thresholdAction, shutdownMode, forceStop, reason, false, rule)
			if actErr != nil {
				w.Store.AddLog("error", "流量保护动作执行失败: "+actErr.Error())
			} else if acted {
				w.Store.AddLog("warning", fmt.Sprintf("实例已达到流量保护阈值，已执行保护: %s (%.2f%%, 来源: %s, 动作: %s)", account.InstanceID, usagePercent, protectionSource, actionSummary))
				protectionAction = fmt.Sprintf("已达到阈值，%s（来源：%s）", actionSummary, protectionSource)
			}
		}
	}
	if protectionAction != "" && (account.ProtectionNotifiedAt == 0 || now.Unix()-account.ProtectionNotifiedAt >= 6*60*60) {
		w.dispatchEvent(ctx, trafficEvent(*account, protectionTraffic, usagePercent, threshold, protectionAction))
		account.ProtectionNotifiedAt = now.Unix()
	}
	if !w.deferSharedSchedule && cmsAvailable && !requiresProtection && !account.ScheduleBlockedByTraffic {
		if w.Store != nil && w.Store.AccountHasCriticalEIPSwitch(account.ID) {
			return true
		}
		inRotation := false
		if w.Store != nil && account.ID > 0 {
			inRotation, _ = w.Store.AccountInEnabledRotation(account.ID)
		}
		if !inRotation {
			if w.runInstanceKeepalive(ctx, client, account, now, requiresProtection, shutdownMode) {
				return true
			}
			w.runSchedule(ctx, client, account, now, shutdownMode)
			bjNow := app.BillingNow(now)
			if monthlyAutoStart && account.SoftBreakerState == "" && bjNow.Day() == 1 && account.InstanceStatus == "Stopped" && !account.AutoStartBlocked && !scheduledStopBlocksAutomaticStart(*account) && !sameMonth(account.LastKeepAliveAt, now) {
				if err := w.start(ctx, client, *account); err == nil {
					account.InstanceStatus = "Starting"
					account.LastKeepAliveAt = now.Unix()
					_ = w.Store.SetSetting(dnsVerifyPendingKey(account.ID), "1")
					w.dispatchEvent(ctx, statusEvent(*account, "Stopped", "Starting", "每月 1 号自动开机。"))
				} else {
					w.Store.AddLog("error", "月初自动开机失败: "+err.Error())
				}
			}
			if keepAlive && account.InstanceStatus == "Stopped" && canKeepAlive(*account, requiresProtection) {
				if err := w.start(ctx, client, *account); err == nil {
					account.InstanceStatus = "Starting"
					account.LastKeepAliveAt = now.Unix()
					_ = w.Store.SetSetting(dnsVerifyPendingKey(account.ID), "1")
					w.Store.AddLog("info", "保活已启动实例: "+account.InstanceID)
					w.dispatchEvent(ctx, statusEvent(*account, "Stopped", "Starting", "检测到实例停机，保活已提交开机。"))
				} else {
					w.Store.AddLog("error", "保活启动失败: "+err.Error())
				}
			}
		}
	}
	return true
}

func (w *Worker) refreshTraffic(ctx context.Context, client cloud.Client, a app.Account, now time.Time) (float64, string, string, error) {
	reading, err := w.SampleTraffic(ctx, client, a, now)
	if err != nil {
		return 0, "error", cmsTrafficErrorMessage(err), err
	}
	return reading.GB, "ok", "", nil
}

func (w *Worker) runSchedule(ctx context.Context, client cloud.Client, account *app.Account, now time.Time, shutdownMode string) {
	if !account.ScheduleEnabled || account.AutoStartBlocked || w.passive(account.ID, now) {
		return
	}

	if account.ScheduleMode == "windows" {
		w.runWindows(ctx, client, account, now, shutdownMode)
		return
	}
	if account.ScheduleMode == "cron" {
		w.runCronSchedule(ctx, client, account, now, shutdownMode)
		return
	}

	if !weekdayAllowed(account.ScheduleWeekdays, now.Weekday()) {
		return
	}

	today := now.Format("2006-01-02")
	stopHandled := false
	if account.ScheduleStopEnabled && scheduleDue(now, account.StopTime, account.ScheduleLastStopDate) {
		if account.InstanceStatus == "Running" {
			if _, err := w.stopInstancePreferred(ctx, client, account, shutdownMode, false); err == nil {
				account.InstanceStatus = "Stopping"
				account.ScheduleStopActive = true
				account.ScheduleLastStopDate = today
				stopHandled = true
				_ = w.Store.UpdateScheduleExecutionState(account.ID, "stop", today)
				w.Store.AddLog("info", "执行定时停机: "+account.InstanceID)
				w.dispatchEvent(ctx, statusEvent(*account, "Running", "Stopping", "已按计划时间执行定时停机。"))
			}
		} else if account.InstanceStatus == "Stopped" || account.InstanceStatus == "Stopping" {
			account.ScheduleStopActive = true
			account.ScheduleLastStopDate = today
			stopHandled = true
			_ = w.Store.UpdateScheduleExecutionState(account.ID, "stop", today)
		}
	}
	// If today's stop just ran, mark an earlier missed start for today handled
	// so it won't unexpectedly fire later.
	if stopHandled && account.ScheduleStartEnabled && account.StartTime != "" && account.ScheduleLastStartDate != today && dailyTimePassed(now, account.StartTime) {
		account.ScheduleLastStartDate = today
		_ = w.Store.UpdateScheduleExecutionState(account.ID, "start", today)
	}
	if account.ScheduleStartEnabled && scheduleDue(now, account.StartTime, account.ScheduleLastStartDate) {
		if account.InstanceStatus == "Stopped" {
			if err := w.start(ctx, client, *account); err == nil {
				account.InstanceStatus = "Starting"
				account.ScheduleStopActive = false
				account.ScheduleLastStartDate = today
				_ = w.Store.UpdateScheduleExecutionState(account.ID, "start", today)
				w.Store.AddLog("info", "执行定时开机: "+account.InstanceID)
				w.dispatchEvent(ctx, statusEvent(*account, "Stopped", "Starting", "已按计划时间执行定时开机。"))
			}
		} else if account.InstanceStatus == "Running" {
			account.ScheduleStopActive = false
			account.ScheduleLastStartDate = today
			_ = w.Store.UpdateScheduleExecutionState(account.ID, "start", today)
		}
	}
}

func (w *Worker) runCronSchedule(ctx context.Context, client cloud.Client, account *app.Account, now time.Time, shutdownMode string) {
	bjNow := app.BillingNow(now)
	if account.ScheduleStopEnabled && strings.TrimSpace(account.StopCron) != "" {
		if matched, slot := CronTriggeredInWindow(account.StopCron, bjNow, 15); matched && account.ScheduleLastStopDate != slot {
			if account.InstanceStatus == "Running" {
				if _, err := w.stopInstancePreferred(ctx, client, account, shutdownMode, false); err == nil {
					account.InstanceStatus = "Stopping"
					account.ScheduleStopActive = true
					account.ScheduleLastStopDate = slot
					_ = w.Store.UpdateScheduleExecutionState(account.ID, "stop", slot)
					w.Store.AddLog("info", "执行 Cron 定时停机: "+account.InstanceID)
					w.dispatchEvent(ctx, statusEvent(*account, "Running", "Stopping", "已按 Cron 计划执行定时停机。"))
				}
			} else {
				account.ScheduleStopActive = true
				account.ScheduleLastStopDate = slot
				_ = w.Store.UpdateScheduleExecutionState(account.ID, "stop", slot)
			}
			return
		}
	}
	if !account.AutoStartBlocked && account.ScheduleStartEnabled && strings.TrimSpace(account.StartCron) != "" {
		if matched, slot := CronTriggeredInWindow(account.StartCron, bjNow, 15); matched && account.ScheduleLastStartDate != slot {
			if account.InstanceStatus == "Stopped" {
				if err := w.start(ctx, client, *account); err == nil {
					account.InstanceStatus = "Starting"
					account.ScheduleStopActive = false
					account.ScheduleLastStartDate = slot
					_ = w.Store.UpdateScheduleExecutionState(account.ID, "start", slot)
					w.Store.AddLog("info", "执行 Cron 定时开机: "+account.InstanceID)
					w.dispatchEvent(ctx, statusEvent(*account, "Stopped", "Starting", "已按 Cron 计划执行定时开机。"))
				}
			} else {
				account.ScheduleStopActive = false
				account.ScheduleLastStartDate = slot
				_ = w.Store.UpdateScheduleExecutionState(account.ID, "start", slot)
			}
		}
	}
}

func dailyTimePassed(now time.Time, configured string) bool {
	t, err := time.ParseInLocation("15:04", configured, now.Location())
	if err != nil {
		return false
	}
	return now.Hour()*60+now.Minute() >= t.Hour()*60+t.Minute()
}

// scheduleDue triggers within a 30-minute catch-up window after the configured
// time, avoiding missed runs on brief restarts while preventing daytime config
// changes or overnight restarts from falsely triggering hours-old stops.
func scheduleDue(now time.Time, configured, lastDate string) bool {
	if configured == "" || lastDate == now.Format("2006-01-02") {
		return false
	}
	t, err := time.ParseInLocation("15:04", configured, now.Location())
	if err != nil {
		return false
	}
	nowMin := now.Hour()*60 + now.Minute()
	targetMin := t.Hour()*60 + t.Minute()
	diff := nowMin - targetMin
	return diff >= 0 && diff <= 30
}

func scheduledStopBlocksAutomaticStart(account app.Account) bool {
	return account.ScheduleEnabled && (account.ScheduleStopEnabled || account.ScheduleMode == "windows") && account.ScheduleStopActive
}

// canKeepAlive is intentionally independent of instance billing type. An
// externally stopped instance is recoverable unless a local safety rule says
// that the stop was intentional or traffic protection is active.
func canKeepAlive(account app.Account, requiresProtection bool) bool {
	return !requiresProtection && account.SoftBreakerState == "" && !account.ScheduleBlockedByTraffic && !account.AutoStartBlocked && !scheduledStopBlocksAutomaticStart(account)
}

func sameMonth(unix int64, now time.Time) bool {
	if unix <= 0 {
		return false
	}
	t := time.Unix(unix, 0)
	return app.BillingNow(t).Format("2006-01") == app.BillingNow(now).Format("2006-01")
}

func (w *Worker) Run(ctx context.Context) {
	if w.Log == nil {
		w.Log = log.Default()
	}
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		job, err := w.Store.ClaimJob(2 * time.Minute)
		if err != nil {
			w.Log.Printf("claim job: %v", err)
			sleep(ctx, 2*time.Second)
			continue
		}
		if job == nil {
			sleep(ctx, time.Second)
			continue
		}
		if err := w.execute(ctx, job); err != nil {
			w.Log.Printf("job %s: %v", job.JobID, err)
			maxAttempts := 5
			if job.Kind == "create_ecs" || (job.Kind == "rebuild_spot" && !errors.Is(err, errSpotCooldown)) {
				// Never automatically replay an ambiguous paid creation.
				maxAttempts = 1
				if job.Kind == "create_ecs" {
					_ = w.Store.UpdateTask(job.EntityKey, map[string]any{"status": "failed", "step": "请核对云资源及任务结果", "error_message": err.Error()})
				}
			}
			if job.Kind == "rebuild_spot" && !errors.Is(err, errSpotCooldown) {
				w.signal(ctx, "抢占式重建未完成", "请核对实例、库存和公网状态，详见任务日志")
			}
			if job.Kind == "delete_instance" {
				maxAttempts = 20
			}
			if errors.Is(err, errSpotCooldown) {
				_ = w.Store.RetryJob(job.JobID, 60*time.Second, err.Error())
				continue
			}
			if job.Attempts < maxAttempts {
				_ = w.Store.RetryJob(job.JobID, retryDelay(job.Attempts), err.Error())
			} else {
				if job.Kind == "delete_instance" {
					if id, parseErr := strconv.ParseInt(job.EntityKey, 10, 64); parseErr == nil {
						_ = w.Store.SetInstanceStatus(id, "ReleaseFailed")
					}
				}
				_ = w.Store.FailJob(job.JobID, err.Error())
			}
			continue
		}
		_ = w.Store.FinishJob(job.JobID)
	}
}

func (w *Worker) execute(ctx context.Context, job *store.Job) error {
	switch job.Kind {
	case "create_ecs":
		return w.createECS(ctx, job)
	case "delete_instance":
		return w.deleteInstance(ctx, job)
	case "delete_ddns":
		return w.deleteDDNSJob(ctx, job)
	case "rebuild_spot":
		return w.rebuildSpot(ctx, job)
	default:
		return fmt.Errorf("unknown job kind %q", job.Kind)
	}
}

func (w *Worker) deleteDDNSJob(ctx context.Context, job *store.Job) error {
	var payload struct {
		Account app.Account   `json:"account"`
		Before  []app.Account `json:"before"`
	}
	if err := json.Unmarshal([]byte(job.Payload), &payload); err != nil {
		return err
	}
	if payload.Account.InstanceID == "" {
		return fmt.Errorf("DDNS cleanup payload has no instance")
	}
	if len(payload.Before) == 0 {
		payload.Before = []app.Account{payload.Account}
	}
	if w.DryRun() {
		return nil
	}
	return w.deleteDDNSAccount(ctx, payload.Account, payload.Before)
}

func (w *Worker) deleteInstance(ctx context.Context, job *store.Job) error {
	id, err := strconv.ParseInt(job.EntityKey, 10, 64)
	if err != nil {
		return err
	}
	account, err := w.Store.Account(id, true)
	if err != nil {
		return err
	}
	client := w.Cloud
	if w.CloudFactory != nil {
		client = w.CloudFactory(app.AccountGroup{AccessKeyID: account.AccessKeyID, AccessKeySecret: account.AccessKeySecret, RegionID: account.RegionID, SiteType: account.SiteType})
	}
	if client == nil {
		return fmt.Errorf("cloud client is not configured")
	}
	// Capture the pre-delete group membership. Multi-instance DDNS names use
	// the group count, so recomputing after the row is marked deleted would
	// derive a different record name and leave the old record behind.
	beforeAccounts, _ := w.Store.LoadAccounts(false)
	status := account.InstanceStatus
	notFound := false
	if account.CloudPresence == "missing" || (status != "Stopped" && status != "Released") {
		describe, cancelDescribe := context.WithTimeout(ctx, 10*time.Second)
		instance, describeErr := client.DescribeInstance(describe, account.RegionID, account.InstanceID)
		cancelDescribe()
		if cloud.IsNotFound(describeErr) {
			notFound = true
		} else if describeErr != nil {
			return describeErr
		} else if instance == nil {
			return fmt.Errorf("云端未返回实例状态，暂缓释放")
		} else {
			status = instance.Status
		}
	}
	if !notFound && status != "Stopped" && status != "Released" {
		if status != "Stopping" {
			if err := client.StopInstance(ctx, account.RegionID, account.InstanceID, w.Store.GetSetting("shutdown_mode", "KeepCharging")); err != nil {
				return err
			}
			_ = w.Store.SetInstanceStatus(id, "Stopping")
		}
		return fmt.Errorf("实例当前状态为 %s，等待停机后继续释放", status)
	}
	if account.EIPManaged && account.EIPAllocationID != "" {
		if err := client.UnassociateEIP(ctx, account.RegionID, account.EIPAllocationID); err != nil && !cloud.IsNotFound(err) {
			return err
		}
		if err := client.ReleaseEIP(ctx, account.RegionID, account.EIPAllocationID); err != nil && !cloud.IsNotFound(err) {
			return err
		}
	}
	if !notFound {
		if err := client.DeleteInstance(ctx, account.RegionID, account.InstanceID); err != nil && !cloud.IsNotFound(err) {
			return err
		}
	}
	// Keep the local row in Releasing until the external DNS record is also
	// gone, so a transient Cloudflare failure remains retryable.
	if err := w.deleteDDNSAccount(ctx, *account, beforeAccounts); err != nil {
		return err
	}
	if err := w.Store.PhysicallyDelete(id); err != nil {
		return err
	}
	before := beforeAccounts
	if len(before) == 0 {
		before = []app.Account{*account}
	}
	w.syncAllDDNS(ctx)
	w.dispatchEvent(ctx, notify.Event{Title: "实例已释放", Summary: "实例已从云端释放，本地记录和 DDNS 已清理。", AccountID: accountLabel(*account), Text: fmt.Sprintf("【ECS 控制台】实例已释放\n实例: %s\n实例 ID: %s\n区域: %s\n公网 IP: %s\n时间: %s", accountLabel(*account), account.InstanceID, account.RegionID, account.PublicIP, time.Now().Format("2006-01-02 15:04:05")), Fields: map[string]string{"instance_id": account.InstanceID, "region": account.RegionID, "public_ip": account.PublicIP}})
	w.Store.AddLog("info", "实例已异步释放: "+account.InstanceID)
	return nil
}

func (w *Worker) createECS(ctx context.Context, job *store.Job) (err error) {
	if w.Cloud == nil && w.CloudFactory == nil {
		return fmt.Errorf("cloud client is not configured")
	}
	task, err := w.Store.GetTaskForWorker(job.EntityKey)
	if err != nil {
		return err
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(job.Payload), &payload); err != nil {
		return err
	}
	groups, err := w.Store.LoadGroups()
	if err != nil {
		return err
	}
	var group *app.AccountGroup
	for i := range groups {
		if groups[i].GroupKey == task.GroupKey {
			group = &groups[i]
			break
		}
	}
	if group == nil {
		return fmt.Errorf("account group %s not found", task.GroupKey)
	}
	client := w.Cloud
	if w.CloudFactory != nil {
		client = w.CloudFactory(*group)
	}
	if client == nil {
		return fmt.Errorf("cloud client is not configured")
	}
	zoneID := stringOr(payload, "zoneId", "")
	if zoneID == "" || zoneID == "待由云 API 选择" {
		zones, zoneErr := client.DescribeZones(ctx, task.RegionID)
		if zoneErr != nil || len(zones) == 0 {
			if zoneErr != nil {
				return fmt.Errorf("选择可用区失败: %w", zoneErr)
			}
			return fmt.Errorf("区域没有可用区")
		}
		zoneID = stringOr(zones[0], "ZoneId", stringOr(zones[0], "zoneId", ""))
		if zoneID == "" {
			return fmt.Errorf("云 API 未返回可用区")
		}
		payload["zoneId"] = zoneID
		_ = w.Store.UpdateTask(task.TaskID, map[string]any{"zone_id": zoneID})
	}

	var createdInstance, allocationID string
	var createdVPC, createdVSwitch, createdSecurityGroup string
	networkCreated := false
	defer func() {
		if err == nil {
			return
		}
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		// Every resource created by this task is tracked locally before moving on
		// to the next step, so retries can compensate known partial state.
		if allocationID != "" {
			_ = client.UnassociateEIP(rollbackCtx, task.RegionID, allocationID)
			_ = client.ReleaseEIP(rollbackCtx, task.RegionID, allocationID)
		}
		if createdInstance != "" {
			_ = client.DeleteInstance(rollbackCtx, task.RegionID, createdInstance)
		}
		if networkCreated {
			_ = client.CleanupNetwork(rollbackCtx, task.RegionID, createdVPC, createdVSwitch, createdSecurityGroup)
		}
		_ = w.Store.UpdateTask(task.TaskID, map[string]any{"status": "failed", "step": "已尝试清理，请核对云资源", "error_message": err.Error(), "instance_id": createdInstance, "eip_allocation_id": allocationID})
	}()

	_ = w.Store.UpdateTask(task.TaskID, map[string]any{"status": "running", "step": "准备网络"})
	vpcID := stringOr(payload, "vpcId", "")
	vswitchID := stringOr(payload, "vswitchId", "")
	securityGroupID := stringOr(payload, "securityGroupId", "")
	if vpcID == "" || vswitchID == "" || securityGroupID == "" {
		loginPort := intField(payload, "loginPort")
		if loginPort == 0 {
			loginPort = loginPortForOS(stringOr(payload, "osKey", ""))
		}
		if networkClient, ok := client.(cloud.NetworkClient); ok {
			vpcID, vswitchID, securityGroupID, err = networkClient.PrepareNetworkForPort(ctx, task.RegionID, stringOr(payload, "cidr", "192.168.0.0/16"), zoneID, stringOr(payload, "clientCidrIp", "127.0.0.1/32"), loginPort)
		} else {
			vpcID, vswitchID, securityGroupID, err = client.PrepareNetwork(ctx, task.RegionID, stringOr(payload, "cidr", "192.168.0.0/16"), zoneID, stringOr(payload, "clientCidrIp", "127.0.0.1/32"))
		}
		createdVPC, createdVSwitch, createdSecurityGroup = vpcID, vswitchID, securityGroupID
		networkCreated = true
		if err != nil {
			return err
		}
		_ = w.Store.UpdateTask(task.TaskID, map[string]any{"vpc_id": vpcID, "vswitch_id": vswitchID, "security_group_id": securityGroupID})
	}

	_ = w.Store.UpdateTask(task.TaskID, map[string]any{"status": "running", "step": "创建 ECS 实例"})
	password := stringOr(payload, "loginPassword", task.LoginPassword)
	if stringOr(payload, "imageId", "") == "" {
		return fmt.Errorf("预检未返回有效镜像 ID")
	}
	spotStrategy := stringOr(payload, "spotStrategy", "NoSpot")
	spotPriceLimit := numberValue(payload["spotPriceLimit"])
	spotDuration := intField(payload, "spotDuration")
	run, err := client.RunInstances(ctx, cloud.RunRequest{
		RegionID: task.RegionID, ZoneID: zoneID, InstanceType: task.InstanceType,
		ImageID: stringOr(payload, "imageId", ""), InstanceName: stringOr(payload, "instanceName", "ecs-controller"),
		VPCID: vpcID, VSwitchID: vswitchID, SecurityGroupID: securityGroupID,
		Bandwidth: intField(payload, "internetMaxBandwidthOut"), DiskSize: intField(payload, "systemDiskSize"),
		DiskCategory: stringOr(payload, "systemDiskCategory", "cloud_essd"), PublicIPMode: stringOr(payload, "publicIpMode", "ecs_public_ip"),
		Password: password, LoginPort: intField(payload, "loginPort"), ClientToken: task.TaskID,
		SpotStrategy: spotStrategy, SpotPriceLimit: spotPriceLimit, SpotDuration: spotDuration,
	})
	if err != nil {
		return err
	}
	createdInstance = run.InstanceID
	if createdInstance == "" {
		return fmt.Errorf("RunInstances returned no instance id")
	}
	_ = w.Store.UpdateTask(task.TaskID, map[string]any{"instance_id": createdInstance, "public_ip": run.PublicIP, "login_user": stringOr(payload, "loginUser", "root"), "login_password": password, "step": "等待实例网络就绪"})

	if adv, ok := client.(cloud.AdvancedInstanceClient); ok {
		if err = adv.WaitInstanceReady(ctx, task.RegionID, createdInstance, 45*time.Second); err != nil {
			return err
		}
	}

	publicIP := run.PublicIP
	publicIPMode := stringOr(payload, "publicIpMode", "ecs_public_ip")
	eipAddress := ""
	if publicIPMode == "eip" {
		allocationID, publicIP, err = allocateEIP(ctx, client, task.RegionID, intField(payload, "internetMaxBandwidthOut"))
		if err != nil {
			return err
		}
		if err = client.AssociateEIP(ctx, task.RegionID, allocationID, createdInstance); err != nil {
			return err
		}
		if adv, ok := client.(cloud.AdvancedInstanceClient); ok {
			if err = adv.WaitEIPStatus(ctx, task.RegionID, allocationID, "InUse", 30*time.Second); err != nil {
				return err
			}
		}
		eipAddress = publicIP
		_ = w.Store.UpdateTask(task.TaskID, map[string]any{"eip_allocation_id": allocationID, "eip_address": publicIP, "eip_managed": true, "public_ip": publicIP})
	}

	if publicIPMode != "eip" && publicIP == "" {
		if current, readErr := client.DescribeInstance(ctx, task.RegionID, createdInstance); readErr == nil && current != nil {
			publicIP = current.PublicIP
		}
	}
	a := app.Account{
		AccessKeyID: group.AccessKeyID, AccessKeySecret: group.AccessKeySecret, RegionID: group.RegionID,
		InstanceID: createdInstance, MaxTraffic: group.MaxTraffic,
		ScheduleEnabled: group.ScheduleEnabled, ScheduleMode: group.ScheduleMode,
		ScheduleStartEnabled: group.ScheduleStartEnabled, ScheduleStopEnabled: group.ScheduleStopEnabled,
		StartTime: group.StartTime, StopTime: group.StopTime,
		ScheduleWeekdays: group.ScheduleWeekdays, StartCron: group.StartCron, StopCron: group.StopCron,
		Remark: group.Remark, SiteType: group.SiteType, GroupKey: group.GroupKey,
		InstanceName: stringOr(payload, "instanceName", ""), InstanceType: task.InstanceType,
		InstanceChargeType: "PostPaid", SpotStrategy: spotStrategy, SpotPriceLimit: spotPriceLimit,
		InternetBandwidth: intField(payload, "internetMaxBandwidthOut"), PublicIP: publicIP, PublicIPMode: publicIPMode,
		EIPAllocationID: allocationID, EIPAddress: eipAddress, EIPManaged: allocationID != "",
		VPCID: vpcID, VSwitchID: vswitchID, SecurityGroupID: securityGroupID, ZoneID: zoneID,
		InstanceStatus: "Running", UpdatedAt: time.Now().Unix(), LastSeenAt: time.Now().Unix(), CloudPresence: "present",
	}
	if err = w.Store.UpsertAccount(a); err != nil {
		return err
	}
	// If user enabled auto-rebuild for this Spot instance, persist a SpotTemplate.
	if spotStrategy != "" && spotStrategy != "NoSpot" && boolField(payload["saveSpotTemplate"]) {
		var savedAccountID int64
		if loaded, lErr := w.Store.LoadAccounts(false); lErr == nil {
			for _, item := range loaded {
				if item.InstanceID == createdInstance && item.GroupKey == group.GroupKey {
					savedAccountID = item.ID
					break
				}
			}
		}
		_, _ = w.Store.SaveSpotTemplate(app.SpotTemplate{
			AccountID: savedAccountID, GroupKey: group.GroupKey, InstanceID: createdInstance, Enabled: true,
			RegionID: task.RegionID, ZoneID: zoneID, InstanceType: task.InstanceType,
			ImageID: stringOr(payload, "imageId", ""), OSKey: stringOr(payload, "osKey", "debian_12"),
			InstanceName: stringOr(payload, "instanceName", ""), VPCID: vpcID, VSwitchID: vswitchID, SecurityGroupID: securityGroupID,
			DiskCategory: stringOr(payload, "systemDiskCategory", "cloud_essd_entry"), DiskSize: intField(payload, "systemDiskSize"),
			Bandwidth: intField(payload, "internetMaxBandwidthOut"), PublicIPMode: publicIPMode, EIPAllocationID: allocationID,
			SpotStrategy: spotStrategy, SpotPriceLimit: spotPriceLimit, SpotDuration: spotDuration,
			LoginPort: intField(payload, "loginPort"), ClientCIDR: stringOr(payload, "clientCidrIp", "0.0.0.0/0"),
			LoginPassword: password, CooldownSeconds: 300, MaxRebuildsPerDay: 3,
		})
	}
	w.syncDDNSAccount(ctx, a)
	_ = w.Store.UpdateTask(task.TaskID, map[string]any{"status": "success", "step": "创建完成", "public_ip": publicIP, "login_user": stringOr(payload, "loginUser", "root"), "login_password": password, "error_message": ""})
	// Never transmit plaintext root passwords over external notification channels.
	w.dispatchEvent(ctx, notify.Event{
		Title:     "ECS 创建成功",
		Summary:   fmt.Sprintf("实例 %s 已创建并启动，请在控制台一次性查看登录密码。", createdInstance),
		AccountID: group.Remark,
		Text:      fmt.Sprintf("【ECS 控制台】ECS 创建成功\n账号: %s\n实例 ID: %s\n区域: %s\n规格: %s\n计费模式: %s\n公网 IP: %s\n登录用户: %s\n初始密码出于安全原因不通过外部消息发送，请在控制台弹窗中一次性保存。", group.Remark, createdInstance, task.RegionID, task.InstanceType, spotStrategy, publicIP, stringOr(payload, "loginUser", "root")),
		Fields:    map[string]string{"instance_id": createdInstance, "region": task.RegionID, "public_ip": publicIP},
	})
	return nil
}

func boolField(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x == "1" || strings.EqualFold(x, "true")
	}
	return false
}

func allocateEIP(ctx context.Context, client cloud.Client, region string, bandwidth int) (string, string, error) {
	if bandwidthClient, ok := client.(cloud.BandwidthEIPClient); ok {
		return bandwidthClient.AllocateEIPWithBandwidth(ctx, region, bandwidth)
	}
	return client.AllocateEIP(ctx, region)
}

func retryDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	d := time.Duration(1<<min(attempt, 5)) * time.Second
	return d
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
func stringField(m map[string]any, key string) (string, bool) {
	v, ok := m[key]
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}
func stringOr(m map[string]any, key, fallback string) string {
	if v, ok := stringField(m, key); ok && v != "" {
		return v
	}
	return fallback
}
func intField(m map[string]any, key string) int {
	switch v := m[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case string:
		var n int
		_, _ = fmt.Sscanf(v, "%d", &n)
		return n
	}
	return 0
}

func loginPortForOS(osKey string) int {
	if strings.HasPrefix(strings.ToLower(osKey), "windows") {
		return 3389
	}
	return 22
}
