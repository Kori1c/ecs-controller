package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
)

// During the first minute after a lone high CMS reading, check for a new
// point before the next full monitor pass. Only the normal stop policy is
// eligible. No per-instance changes, ledger increments or scheduler actions
// are made for an inconclusive reading.
func (w *Worker) watchHighSamples(ctx context.Context) {
	ticker := time.NewTicker(12 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.recheckHighSamples(ctx, time.Now())
		}
	}
}
func (w *Worker) recheckHighSamples(ctx context.Context, now time.Time) {
	if w.DryRun() || w.Store.GetSetting("threshold_action", "stop_and_notify") != "stop_and_notify" {
		return
	}
	month := app.BillingNow(now).Format("2006-01")
	rows, err := w.Store.DB.Query("SELECT value FROM settings WHERE key GLOB ?", "confirm_*_"+month)
	if err != nil {
		return
	}
	var pending []thresholdEvidence
	for rows.Next() {
		var raw string
		var e thresholdEvidence
		if rows.Scan(&raw) != nil || json.Unmarshal([]byte(raw), &e) != nil {
			continue
		}
		age := now.Unix() - e.CheckedAt
		if !e.Verified && e.Source == "CMS" && e.SampleAt > 0 && age >= 6 && age < 60 {
			pending = append(pending, e)
		}
	}
	rows.Close()
	if rows.Err() != nil {
		return
	}
	for _, e := range pending {
		if ctx.Err() != nil {
			return
		}
		w.recheckHighSample(ctx, now, e)
	}
}
func (w *Worker) recheckHighSample(ctx context.Context, now time.Time, e thresholdEvidence) {
	a, err := w.Store.Account(e.AccountID, false)
	if err != nil || a.InstanceStatus != "Running" || a.CloudPresence == "missing" || a.SoftBreakerState != "" || a.TrafficAPIStatus != "ok" || a.TrafficUsed < e.Line || w.passive(a.ID, now) || w.Store.Fixed(a.ID) {
		return
	}
	if p, err := w.Store.TrafficStop(*a, now); err != nil || p.RequestedAt != 0 {
		return
	}
	o := w.Store.Observation(a.ID)
	if o.CMSAt != e.SampleAt || o.CMSGB < e.Line || o.Month != app.BillingNow(now).Format("2006-01") {
		return
	}
	quota := w.Store.PoolLimit(*a)
	threshold := numberValue(w.Store.GetSetting("traffic_threshold", "95"))
	if quota <= 0 || threshold <= 0 || threshold > 100 || e.Line != quota*threshold/100 {
		return
	}
	rule := w.ruleFor(*a, quota, threshold)
	key := w.evidenceKey(*a, now)
	evidence := w.Store.GetSetting(key, "")
	var active thresholdEvidence
	if json.Unmarshal([]byte(evidence), &active) != nil || active != e {
		return
	}
	c := w.clientForAccount(*a)
	m, ok := c.(measuredMonth)
	if !ok {
		return
	}
	read, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	bj := app.BillingNow(now)
	start := time.Date(bj.Year(), bj.Month(), 1, 0, 0, 0, 0, bj.Location()).UnixMilli()
	raw, at, points, err := m.CurrentMonthTraffic(read, a.InstanceID, a.PublicIP, start, now.UnixMilli())
	gb := raw / (1 << 30)
	if err != nil || points <= 0 || at/1000 <= e.SampleAt || at > now.UnixMilli() || !validTraffic(gb) || gb < e.Line {
		return
	}
	inst, err := c.DescribeInstance(read, a.RegionID, a.InstanceID)
	if err != nil || inst == nil || inst.Status != "Running" || inst.ID != a.InstanceID || w.Store.GetSetting(key, "") != evidence {
		return
	}
	a.LastSeenAt = now.Unix()
	mode := w.Store.GetSetting("shutdown_mode", "KeepCharging")
	force := w.Store.GetSetting("force_stop", "0") == "1"
	text, acted, err := w.executeAction(ctx, c, a, now, "stop_and_notify", mode, force, fmt.Sprintf("CMS 新采样复核达线 %.2f GB", gb), false, rule)
	if err != nil {
		w.Store.AddLog("error", "流量快速复核停机未确认: "+err.Error())
		return
	}
	if acted {
		w.dispatchEvent(ctx, trafficEvent(*a, gb, gb/quota*100, threshold, text+"（CMS 新采样复核）"))
	}
}
