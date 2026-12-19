package worker

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/notify"
)

func WarningLevels(raw string, limit float64) ([]int, error) {
	var levels []int
	prev := 0
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	for _, v := range strings.Split(strings.ReplaceAll(raw, "，", ","), ",") {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || n <= prev || float64(n) >= limit || len(levels) >= 5 {
			return nil, fmt.Errorf("请按升序填写最多 5 个整数预警值，均须大于 0 且低于保护阈值")
		}
		levels = append(levels, n)
		prev = n
	}
	return levels, nil
}

// Notifications never mutate resources. Claim one alert per pool, month and level.
func (w *Worker) checkWarnings(ctx context.Context, a app.Account, now time.Time, pct, limit float64) {
	if w.Store == nil || a.MaxTraffic <= 0 {
		return
	}
	levels, err := WarningLevels(w.Store.GetSetting("traffic_warnings", ""), limit)
	if err != nil {
		return
	}
	if len(levels) == 0 {
		return
	}
	scope := w.poolID(a)
	key := "warn_" + shortHash(scope) + "_" + app.BillingNow(now).Format("2006-01")
	for i := len(levels) - 1; i >= 0; i-- {
		n := levels[i]
		if pct < float64(n) {
			continue
		}
		res, err := w.Store.DB.Exec(`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value WHERE CAST(settings.value AS INTEGER) < ?`, key, strconv.Itoa(n), n)
		if err != nil {
			return
		}
		updated, _ := res.RowsAffected()
		if updated == 0 {
			return
		}
		text := fmt.Sprintf("%s 流量已用 %.1f%%，达到 %d%% 预警线，保护阈值 %.1f%%", accountLabel(a), pct, n, limit)
		w.Store.AddLog("warning", text+" ["+a.InstanceID+"]")
		if err := w.dispatchEvent(ctx, notify.Event{Title: "流量预警", Summary: text, Text: text, AccountID: accountLabel(a)}); err != nil {
			_, _ = w.Store.DB.Exec("DELETE FROM settings WHERE key=? AND value=?", key, strconv.Itoa(n))
			w.Store.AddLog("warning", "流量预警未入队，将在下一轮重试")
		}
		return
	}
}

func ValidateWindows(windows []app.ScheduleWindow) error {
	if len(windows) < 1 || len(windows) > 16 {
		return fmt.Errorf("请设置 1 至 16 个开机时段")
	}
	for _, v := range windows {
		for _, tm := range []string{v.Start, v.End} {
			if _, err := time.Parse("15:04", tm); err != nil || len(tm) != 5 {
				return fmt.Errorf("时段时间必须为 HH:MM")
			}
		}
		if v.Start == v.End {
			return fmt.Errorf("时段开始与结束不能相同")
		}
		for _, d := range strings.Split(v.Days, ",") {
			if len(d) != 1 || d[0] < '0' || d[0] > '6' {
				return fmt.Errorf("每个时段至少选择一个星期")
			}
		}
	}
	return nil
}

func withinWindows(windows []app.ScheduleWindow, t time.Time) bool {
	t = app.BillingNow(t)
	tm := t.Format("15:04")
	for _, v := range windows {
		today := weekdayAllowed(v.Days, t.Weekday())
		if v.Start < v.End {
			if today && tm >= v.Start && tm < v.End {
				return true
			}
		} else if today && tm >= v.Start || tm < v.End && weekdayAllowed(v.Days, t.AddDate(0, 0, -1).Weekday()) {
			return true
		}
	}
	return false
}

func (w *Worker) runWindows(ctx context.Context, c cloud.Client, a *app.Account, now time.Time, mode string) {
	// On an invalid configuration never stop a machine or start a blocked one.
	g, ok := w.groupFor(*a)
	if !ok || ValidateWindows(g.Windows) != nil {
		a.ScheduleStopActive = true
		return
	}
	active := withinWindows(g.Windows, now)
	a.ScheduleStopActive = !active
	if a.AutoStartBlocked || a.SoftBreakerState != "" {
		return
	}
	from := a.InstanceStatus
	var err error
	switch {
	case active && from == "Stopped":
		err = w.start(ctx, c, *a)
		if err == nil {
			a.InstanceStatus = "Starting"
		}
	case !active && from == "Running":
		_, err = w.stopInstancePreferred(ctx, c, a, mode, false)
		if err == nil {
			a.InstanceStatus = "Stopping"
		}
	default:
		return
	}
	if err != nil {
		w.Store.AddLog("error", "执行时段计划失败 "+a.InstanceID+": "+err.Error())
		return
	}
	w.dispatchEvent(ctx, statusEvent(*a, from, a.InstanceStatus, "按北京时间执行开机时段计划"))
}
func (w *Worker) groupFor(a app.Account) (app.AccountGroup, bool) {
	if w.Store != nil {
		groups, err := w.Store.LoadGroups()
		if err == nil {
			for _, g := range groups {
				if g.GroupKey == a.GroupKey {
					return g, true
				}
			}
		}
	}
	return app.AccountGroup{}, false
}
func (w *Worker) poolID(a app.Account) string {
	if g, ok := w.groupFor(a); ok {
		return g.PoolID()
	}
	return app.PoolKey(a.AccessKeyID, a.RegionID)
}
