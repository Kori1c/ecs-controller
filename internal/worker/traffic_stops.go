package worker

import (
	"context"
	"fmt"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/store"
)

func (w *Worker) stopWarning(ctx context.Context, a app.Account, now time.Time, advice string) {
	key := "stop_alert_" + store.Fingerprint(a.RegionID+"|"+a.InstanceID+"|"+advice)
	if w.Store.AlertOnce(key, 900, now) {
		w.signal(ctx, "流量保护停机未确认", accountLabel(a)+" · "+advice+"。流量可能仍在产生。")
	}
}

// Called only after a successful read of the exact instance. Neither a
// successful write nor an intermediate Stopping response is a completion.
func (w *Worker) observeStop(ctx context.Context, a app.Account, now time.Time) bool {
	if a.InstanceStatus != "Stopped" {
		return false
	}
	w.Store.ActionMu.Lock()
	pending, err := w.Store.TrafficStop(a, now)
	resolved := false
	if err == nil && pending.RequestedAt > 0 && pending.RequestedAt < now.Unix() {
		resolved, err = w.Store.ResolveTrafficStop(a, now, pending.RequestedAt)
	}
	w.Store.ActionMu.Unlock()
	if err != nil {
		w.Store.AddLog("error", "保存云端停机确认失败")
		return false
	}
	if resolved {
		w.Store.AddLog("info", fmt.Sprintf("%s 流量保护已确认云端停机（Stopped）", a.InstanceID))
		event := statusEvent(a, "Stopping", "Stopped", "已查询到云端 Stopped。自动开机仍受流量保护锁限制。")
		event.Title = "流量保护已确认停机"
		w.dispatchEvent(ctx, event)
	}
	return resolved
}

func (w *Worker) watchTrafficStops(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.checkTrafficStops(ctx, time.Now())
		}
	}
}

// Poll only outstanding stops. A retry is never based on this record alone:
// read the cloud, reload the policy, and repeat the decision with valid usage.
// A paused, deleted, reassigned or simulated instance cannot be acted on.
func (w *Worker) checkTrafficStops(ctx context.Context, now time.Time) {
	ids, err := w.Store.PendingTrafficStops(now)
	if err != nil {
		w.Store.AddLog("error", "待确认停机列表读取失败")
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		a, err := w.Store.Account(id, false)
		if err != nil {
			continue
		}
		attempt, err := w.Store.TrafficStop(*a, now)
		if err != nil || attempt.RequestedAt == 0 || attempt.RequestedAt >= now.Unix() {
			continue
		}
		if now.Unix()-attempt.FirstAt >= 90 && !w.Store.AlertOnce(fmt.Sprintf("stop_read_%d", id), 30, now) {
			continue
		}
		c := w.clientForAccount(*a)
		if c == nil {
			continue
		}
		query, cancel := context.WithTimeout(ctx, 6*time.Second)
		instance, err := c.DescribeInstance(query, a.RegionID, a.InstanceID)
		cancel()
		if err == nil && instance != nil && (instance.ID == "" || instance.ID == a.InstanceID) {
			a.InstanceStatus = instance.Status
			a.LastSeenAt = now.Unix()
			if a.InstanceStatus == "Stopped" {
				w.observeStop(ctx, *a, now)
				continue
			}
			if a.InstanceStatus == "Running" && now.Unix()-attempt.RequestedAt >= 20 && a.ScheduleBlockedByTraffic && !w.passive(id, now) && !w.Store.Fixed(id) && w.Store.GetSetting("threshold_action", "stop_and_notify") == "stop_and_notify" {
				// A lower or unavailable reading is never a reason to run keep-alive here.
				limit := w.Store.PoolLimit(*a)
				threshold := numberValue(w.Store.GetSetting("traffic_threshold", "95"))
				month := app.BillingNow(now).Format("2006-01")
				cmsOK := a.TrafficAPIStatus == "ok" && a.TrafficBillingMonth == month && now.Unix()-w.Store.Observation(id).LastGood <= 120
				if limit > 0 && threshold > 0 && threshold <= 100 {
					w.applyTrafficProtection(ctx, c, a, now, threshold, "stop_and_notify", w.Store.GetSetting("shutdown_mode", "KeepCharging"), a.TrafficUsed, cmsOK, false, false)
				}
			}
		}
		if now.Unix()-attempt.FirstAt >= 90 {
			w.stopWarning(ctx, *a, now, "超过 90 秒仍未查到 Stopped，请立即核对控制台")
		}
	}
}
