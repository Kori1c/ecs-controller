package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/notify"
	"github.com/Kori1c/ecs-controller/internal/store"
	"strings"
	"time"
)

func (w *Worker) DryRun() bool { return w.Store != nil && w.Store.GetSetting("dry_run", "0") == "1" }
func (w *Worker) passive(id int64, now time.Time) bool {
	return w.DryRun() || w.Store != nil && w.Store.Paused(id, now)
}
func (w *Worker) preview(a app.Account, over bool, now time.Time) {
	if !w.DryRun() {
		return
	}
	action := "保持当前状态"
	if over {
		action = "触发流量保护 " + w.Store.GetSetting("threshold_action", "stop_and_notify")
	} else if a.AutoStartBlocked || a.ScheduleBlockedByTraffic || w.Store.Paused(a.ID, now) {
		action = "暂停自动控制"
	} else if a.ScheduleEnabled {
		on, off := false, false
		switch a.ScheduleMode {
		case "windows":
			if g, ok := w.groupFor(a); ok {
				on = withinWindows(g.Windows, now)
				off = !on
			}
		case "cron":
			on, _ = CronTriggeredInWindow(a.StartCron, app.BillingNow(now), 15)
			off, _ = CronTriggeredInWindow(a.StopCron, app.BillingNow(now), 15)
			on = on && a.ScheduleStartEnabled
			off = off && a.ScheduleStopEnabled
		default:
			if weekdayAllowed(a.ScheduleWeekdays, now.Weekday()) {
				on = a.ScheduleStartEnabled && scheduleDue(now, a.StartTime, a.ScheduleLastStartDate)
				off = a.ScheduleStopEnabled && scheduleDue(now, a.StopTime, a.ScheduleLastStopDate)
			}
		}
		if off && a.InstanceStatus == "Running" {
			action = "计划停机"
		} else if on && a.InstanceStatus == "Stopped" {
			action = "计划开机"
		}
	} else if a.InstanceStatus == "Stopped" && w.Store.GetSetting("keep_alive", "0") == "1" {
		action = "保活开机"
	}
	_ = w.Store.SetSetting(fmt.Sprint("preview_", a.ID), action)
}
func (w *Worker) signal(ctx context.Context, title, text string) {
	w.Store.AddLog("warning", title+" · "+text)
	_ = w.dispatchEvent(ctx, notify.Event{Title: title, Summary: text, Text: title + "\n" + text})
}
func (w *Worker) start(ctx context.Context, c cloud.Client, a app.Account) error {
	if w.Store == nil {
		return c.StartInstance(ctx, a.RegionID, a.InstanceID)
	}
	w.Store.ActionMu.Lock()
	defer w.Store.ActionMu.Unlock()
	if a.AutoStartBlocked || a.ScheduleBlockedByTraffic || a.SoftBreakerState != "" || w.Store.StopBlocked(a.ID) || w.passive(a.ID, time.Now()) {
		return fmt.Errorf("已设置停机保护、维护或模拟状态，取消自动开机")
	}
	key := fmt.Sprint("stock_", a.ID)
	var since int64
	fmt.Sscan(w.Store.GetSetting(key, "0"), &since)
	if since > time.Now().Unix()-300 {
		return fmt.Errorf("等待库存恢复，五分钟后重试")
	}
	err := c.StartInstance(ctx, a.RegionID, a.InstanceID)
	if err != nil {
		reason := strings.ToLower(err.Error())
		if strings.Contains(reason, "stock") || strings.Contains(reason, "insufficient") && strings.Contains(reason, "resource") || strings.Contains(reason, "库存") {
			if since == 0 {
				w.signal(ctx, "库存不足", accountLabel(a)+" 暂时无法开机，已降低重试频率")
			}
			_ = w.Store.SetSetting(key, fmt.Sprint(time.Now().Unix()))
		}
	} else if since > 0 {
		_ = w.Store.SetSetting(key, "0")
		w.signal(ctx, "库存已恢复", accountLabel(a)+" 开机请求已受理")
	}
	return err
}
func (w *Worker) inspectNetwork(ctx context.Context, c cloud.Client, a app.Account, i cloud.Instance, now time.Time) {
	o := w.Store.Observation(a.ID)
	if api, ok := c.(*cloud.Service); ok {
		key := store.Fingerprint(a.AccessKeyID)
		inner, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		if w.Store.Owner(a.AccessKeyID) == "" && w.Store.AlertOnce("sts_try_"+key, 1800, now) {
			if uid, err := api.OwnerID(inner); err == nil {
				_ = w.Store.SetOwner(a.AccessKeyID, uid)
			}
		}
		allocation := i.Allocation
		if allocation == "" {
			allocation = a.EIPAllocationID
		}
		ttl := int64(1800)
		if strings.Contains(o.Mode, "失败") || strings.Contains(o.Mode, "超时") || strings.Contains(o.Mode, "待确认") {
			ttl = 300
		}
		if allocation == "" || w.Store.AlertOnce(fmt.Sprintf("package_mode_%d_%s", a.ID, store.Fingerprint(allocation)), ttl, now) || o.Mode == "" {
			o.Mode = api.NetworkMode(inner, a.RegionID, allocation, i.Charge)
		}
	}
	if i.Reclaim && !o.Reclaim && w.Store.GetSetting("spot_notice", "0") == "1" {
		w.signal(ctx, "抢占式实例待回收", accountLabel(a)+" 已进入 Recycling，请检查备用实例。实际回收时间以云端为准")
	}
	if i.Reclaim && !o.Reclaim {
		o.ReclaimSeen = now.Unix()
	} else if !i.Reclaim {
		o.ReclaimSeen = 0
	}
	o.Reclaim = i.Reclaim
	if err := w.Store.Observe(a, now, o); err != nil {
		w.Store.AddLog("warning", "运行时长记录失败")
	}
}
func (w *Worker) recordSample(ctx context.Context, a app.Account, gb float64, now time.Time) {
	w.recordReading(ctx, a, TrafficReading{GB: gb, RawGB: gb, At: now.Unix()}, now)
}
func (w *Worker) recordReading(ctx context.Context, a app.Account, reading TrafficReading, now time.Time) {
	o := w.Store.Observation(a.ID)
	if o.Month != app.BillingNow(now).Format("2006-01") {
		_ = w.Store.Observe(a, now, o)
		o = w.Store.Observation(a.ID)
	}
	source := "CMS"
	at := reading.At
	gb := reading.RawGB
	if at > 0 {
		o.CMSAt, o.CMSGB = at, gb
	}
	rate := float64(0)
	curMonth := app.BillingNow(now).Format("2006-01")
	if p, _ := w.Store.GetProbeByAccount(a.ID); p != nil && p.Enabled && p.Online && p.BillingMonth == curMonth && p.LastReportAt > 0 && now.Unix()-p.LastReportAt <= 300 && app.BillingNow(time.Unix(p.LastReportAt, 0)).Format("2006-01") == curMonth {
		if ProbeGuardValid(p.EffectiveGB, reading.RawGB, w.Store.PoolLimit(a), reading.At > 0) {
			source = "探针"
			gb = p.EffectiveGB
			at = p.LastReportAt
			rate = p.LastRateBps / 1e6
		}
	}
	o.LastGood = at
	var last store.Point
	if len(o.Window) > 0 {
		last = o.Window[len(o.Window)-1]
	}
	if at > last.At {
		if last.Source != source || gb < last.GB || at-last.At > 1200 {
			o.Window = nil
			o.Streak = 0
			o.Average = 0
		} else if source == "CMS" {
			rate = (gb - last.GB) * (8 * 1073741824.0 / 1e6) / float64(at-last.At)
		}
		for len(o.Window) > 0 && at-o.Window[0].At > 1050 {
			o.Window = o.Window[1:]
		}
		o.Window = append(o.Window, store.Point{At: at, GB: gb, Source: source})
		o.Rate = rate
		threshold := numberValue(w.Store.GetSetting("burst_mbps", "0"))
		if threshold > 0 && a.InstanceStatus == "Running" && (rate >= threshold || o.Average > 0 && rate > 5*o.Average && rate >= threshold/3) {
			o.Streak++
		} else {
			o.Streak = 0
		}
		if o.Streak >= 2 && !o.Burst {
			o.Burst = true
			w.signal(ctx, "出站流量突增", fmt.Sprintf("%s 持续出站 %.1f Mbps，来源 %s", accountLabel(a), rate, source))
		} else if o.Burst && o.Streak == 0 {
			o.Burst = false
			if threshold > 0 {
				w.signal(ctx, "出站速率恢复", accountLabel(a)+" 已恢复")
			}
		}
		if o.Average == 0 {
			o.Average = rate
		} else {
			o.Average = .8*o.Average + .2*rate
		}
	}
	_ = w.Store.Observe(a, now, o)
}
func (w *Worker) finishCycle(ctx context.Context, now time.Time, interval time.Duration) {
	all, err := w.Store.LoadAccounts(false)
	if err != nil {
		return
	}
	bad := 0
	for _, a := range all {
		if a.InstanceID == "" || a.CloudPresence == "missing" {
			continue
		}
		o := w.Store.Observation(a.ID)
		attempt, attemptErr := w.Store.TrafficStop(a, now)
		if attemptErr != nil || attempt.Phase == "failed" || (attempt.FirstAt > 0 && now.Unix()-attempt.FirstAt >= 90) || a.HealthStatus == "error" || a.ProtectionSuspended || (a.InstanceStatus == "Running" && (o.LastGood == 0 || now.Unix()-o.LastGood > max(w.Store.Interval()*2, 180))) || o.Seen == 0 || now.Unix()-o.Seen > max(w.Store.Interval()*2, 180) {
			bad++
		}
	}
	w.Store.SetLastRun()
	_ = w.Store.SetSetting("cycle_interval", fmt.Sprint(int64(interval.Seconds())))
	_ = w.Store.SetSetting("cycle_bad", fmt.Sprint(bad))
	w.Store.AddLog("heartbeat", fmt.Sprintf("监控已完成，共 %d 台，异常 %d 台", len(all), bad))
	if bad == 0 && w.Store.GetSetting("cycle_alert", "0") == "1" {
		w.signal(ctx, "监控恢复", "运行中的实例已恢复采集")
		_ = w.Store.SetSetting("cycle_alert", "0")
	}
	if bad > 0 && w.Store.GetSetting("monitor_alerts", "0") == "1" {
		count := int(numberValue(w.Store.GetSetting("cycle_fails", "0"))) + 1
		if count >= 3 && w.Store.GetSetting("cycle_alert", "0") != "1" {
			w.signal(ctx, "监控异常", fmt.Sprintf("连续采集异常，当前 %d 台需要检查", bad))
			_ = w.Store.SetSetting("cycle_alert", "1")
		}
		_ = w.Store.SetSetting("cycle_fails", fmt.Sprint(count))
	} else {
		_ = w.Store.SetSetting("cycle_fails", "0")
	}
	if bad == 0 {
		_ = w.Store.SetSetting("cycle_good", fmt.Sprint(time.Now().Unix()))
	}
}

// Evidence belongs to one billing pool, month, threshold and source.
// SampleAt is the provider's data timestamp. CheckedAt is only for expiry.
type thresholdEvidence struct {
	AccountID           int64
	Source              string
	CheckedAt, SampleAt int64
	Amount, Line        float64
	Verified            bool
}

func (w *Worker) evidenceKey(a app.Account, now time.Time) string {
	return "confirm_" + store.Fingerprint(w.poolID(a)) + "_" + app.BillingNow(now).Format("2006-01")
}

func (w *Worker) confirm(ctx context.Context, a app.Account, c cloud.Client, used, line float64, source string, now time.Time) bool {
	if !validTraffic(used) || !validTraffic(line) || line <= 0 || used < line {
		return false
	}
	verifyOfficial := func() (float64, bool) {
		if c == nil {
			return 0, false
		}
		verify, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		n, err := c.GetTraffic(verify, a.RegionID)
		return n, err == nil && validTraffic(n)
	}
	if a.ID == 0 || a.AccessKeyID == "" {
		if source != "CDT" {
			return false
		}
		n, ok := verifyOfficial()
		return ok && n >= line
	}
	bj := app.BillingNow(now)
	month := bj.Format("2006-01")
	early := bj.Day() == 1 && bj.Hour() < 2
	o := w.Store.Observation(a.ID)
	recent := func(at int64) bool {
		return at > 0 && at <= now.Unix() && now.Unix()-at <= max(w.Store.Interval()*2, 180) && app.BillingNow(time.Unix(at, 0)).Format("2006-01") == month
	}
	cmsFresh := o.Month == month && recent(o.CMSAt)
	cmsHigh := cmsFresh && o.CMSGB >= line
	// A real, current-month crossing near the line remains actionable even
	// just after midnight. An uncorroborated previous-month CDT value does not.
	if cmsHigh && source == "CDT" {
		return true
	}
	if cmsHigh && source == "CMS" && len(o.Window) > 1 {
		prev, last := o.Window[len(o.Window)-2], o.Window[len(o.Window)-1]
		if prev.Source == "CMS" && last.Source == "CMS" && last.At == o.CMSAt && last.At > prev.At && prev.GB >= line*.90 && last.GB-prev.GB < line*.15 {
			return true
		}
	}
	if source == "CMS" && used > a.TrafficUsed && w.sharedCrossing(a, now, line) {
		return true
	}
	key := w.evidenceKey(a, now)
	var prev thresholdEvidence
	_ = json.Unmarshal([]byte(w.Store.GetSetting(key, "")), &prev)
	age := now.Unix() - prev.CheckedAt
	same := prev.CheckedAt > 0 && age >= 0 && age < 900 && prev.Line == line
	sampleAt := o.CMSAt
	verifiedSample := cmsFresh
	if source == "CMS" && a.TrafficUsed > o.CMSGB && used-(a.TrafficUsed-o.CMSGB) < line {
		// A lower raw monthly sample contradicts an earlier spike. The
		// monotonic ledger alone is not independent evidence for a stop.
		verifiedSample = false
	}
	if source == "探针" {
		sampleAt = 0
		if p, _ := w.Store.GetProbeByAccount(a.ID); p != nil && p.Enabled && p.Online && p.BillingMonth == month {
			sampleAt = p.LastReportAt
		}
		verifiedSample = recent(sampleAt)
	}
	if source == "CDT" {
		sampleAt = 0
		verifiedSample = false
	}
	if same && prev.Verified && age < 20 && used >= line && (source == "CDT" || verifiedSample) {
		return true
	}
	remember := func(verified bool) {
		raw, _ := json.Marshal(thresholdEvidence{AccountID: a.ID, Source: source, CheckedAt: now.Unix(), SampleAt: sampleAt, Amount: used, Line: line, Verified: verified})
		_ = w.Store.SetSetting(key, string(raw))
	}
	if same && !prev.Verified && prev.Source == source && verifiedSample && prev.SampleAt > 0 && sampleAt > prev.SampleAt && prev.Amount >= line && used >= prev.Amount {
		remember(true)
		return true
	}
	scope := w.Store.PoolKeyForAccount(a)
	cdtHigh := false
	if data, ok := w.Store.GetSharedBillingCache(scope, "cdt_traffic", month, w.cdtTTL()); ok {
		n, valid := cacheTraffic(data)
		cdtHigh = valid && n >= line
	}
	if source != "CDT" && verifiedSample && (!early || cmsHigh) && cdtHigh {
		remember(true)
		return true
	}
	// Never use a second cached read as corroboration.
	if same && age < 5 {
		return false
	}
	if verifiedSample || source == "CDT" {
		remember(false)
	}
	if official, ok := verifyOfficial(); ok && (!early || cmsHigh || official < line) {
		_ = w.Store.SetSharedBillingCache(scope, "cdt_traffic", month, map[string]any{"traffic": official})
		if official >= line && (!early || cmsHigh) && (source == "CDT" || verifiedSample || source == "探针" || cdtHigh) {
			remember(true)
			return true
		}
	}
	if w.Store.AlertOnce(key+"_pending", 900, now) {
		w.signal(ctx, "流量待复核", fmt.Sprintf("%s %s 已达 %.2f GB，等待独立样本，尚未执行保护", accountLabel(a), source, used))
	}
	return false
}
