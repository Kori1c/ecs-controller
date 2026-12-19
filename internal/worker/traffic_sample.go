package worker

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
)

// GB is the monotonic ledger. RawGB and At are the latest independent
// measurement, used for confirmation so a saved peak cannot confirm itself.
type TrafficReading struct {
	GB, RawGB float64
	At        int64
}
type measuredMonth interface {
	CurrentMonthTraffic(context.Context, string, string, int64, int64) (float64, int64, int, error)
}

func validTraffic(n float64) bool { return n >= 0 && !math.IsNaN(n) && !math.IsInf(n, 0) }

// SampleTraffic is shared by the monitor and the manual refresh endpoint.
// It only reads CMS and updates the ledger. It cannot issue a cloud write.
func (w *Worker) SampleTraffic(ctx context.Context, c cloud.Client, a app.Account, now time.Time) (TrafficReading, error) {
	var empty TrafficReading
	bj := app.BillingNow(now)
	month := bj.Format("2006-01")
	monthStart := time.Date(bj.Year(), bj.Month(), 1, 0, 0, 0, 0, bj.Location()).UnixMilli()
	end := now.UnixMilli()
	sample, err := w.Store.InstanceTrafficUsage(a.ID, a.InstanceID, month)
	if err != nil {
		return empty, err
	}
	var raw float64
	var at int64
	var n int
	if m, ok := c.(measuredMonth); ok {
		raw, at, n, err = m.CurrentMonthTraffic(ctx, a.InstanceID, a.PublicIP, monthStart, end)
	} else if m, ok := c.(cloud.MonthlyTrafficClient); ok {
		raw, n, err = m.GetInstanceMonthlyTraffic(ctx, a.RegionID, a.InstanceID, a.PublicIP, monthStart, end)
		at = end
	}
	if n > 0 && err == nil {
		if !validTraffic(raw) || at <= monthStart || at > end {
			return empty, fmt.Errorf("CMS 月流量或时间无效")
		}
		sample, err = w.Store.SetInstanceTraffic(a.ID, a.InstanceID, month, raw, at)
	} else {
		// On a failed monthly read, append only buckets after the last real point.
		start := sample.LastSampleMS
		if start >= end {
			return empty, cloud.ErrMetricNoData
		}
		if start <= 0 {
			start = max(monthStart, end-10*time.Minute.Milliseconds())
		}
		delta, last, count, _, deltaErr := c.GetOutboundTrafficDelta(ctx, a.RegionID, a.InstanceID, a.PublicIP, start, end)
		if deltaErr != nil {
			return empty, deltaErr
		}
		if count <= 0 || last <= start || last > end || !validTraffic(delta) {
			return empty, cloud.ErrMetricNoData
		}
		sample, err = w.Store.AddInstanceTraffic(a.ID, a.InstanceID, month, delta, last)
		raw, at = sample.TrafficBytes, last
	}
	if err != nil {
		return empty, err
	}
	return TrafficReading{GB: sample.TrafficBytes / (1 << 30), RawGB: raw / (1 << 30), At: at / 1000}, nil
}
