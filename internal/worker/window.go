package worker

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
)

func ParseMonthDays(raw string) ([]int, error) {
	return app.ParseMonthDays(raw)
}

func ValidateRunWindow(dailyStart, dailyEnd, monthDays string) error {
	return app.ValidateRunWindow(dailyStart, dailyEnd, monthDays)
}

func matchMonthDay(days []int, target time.Time) bool {
	if len(days) == 0 {
		return true
	}
	lastDay := time.Date(target.Year(), target.Month()+1, 0, 0, 0, 0, 0, target.Location()).Day()
	day := target.Day()
	for _, configured := range days {
		effective := configured
		if effective > lastDay {
			effective = lastDay
		}
		if effective == day {
			return true
		}
	}
	return false
}

// EvaluateRunWindow returns (inWindow, active). When enabled is false or the
// window configuration is empty/invalid, active is false and inWindow is true.
func EvaluateRunWindow(now time.Time, enabled bool, dailyStart, dailyEnd, monthDays string) (inWindow bool, active bool) {
	if !enabled {
		return true, false
	}
	days, err := app.ParseMonthDays(monthDays)
	if err != nil {
		return true, false
	}
	ds := strings.TrimSpace(dailyStart)
	de := strings.TrimSpace(dailyEnd)
	if ds == "" || de == "" {
		if len(days) == 0 {
			return true, false
		}
		return matchMonthDay(days, now), true
	}
	startMin, err1 := app.ParseWindowClockMinutes(ds)
	endMin, err2 := app.ParseWindowClockMinutes(de)
	if err1 != nil || err2 != nil || startMin == endMin {
		return true, false
	}
	curMin := now.Hour()*60 + now.Minute()
	if startMin < endMin {
		return matchMonthDay(days, now) && curMin >= startMin && curMin < endMin, true
	}
	// Overnight window (e.g. 20:00 - 06:00).
	if curMin >= startMin {
		return matchMonthDay(days, now), true
	}
	if curMin < endMin {
		return matchMonthDay(days, now.AddDate(0, 0, -1)), true
	}
	return false, true
}

// runInstanceWindow enforces the per-instance run window when active. Returns
// true when the instance is outside its run window so keepAlive won't fight it.
func (w *Worker) runInstanceWindow(ctx context.Context, client cloud.Client, account *app.Account, now time.Time, shutdownMode string) bool {
	inWindow, active := EvaluateRunWindow(now, account.WindowEnabled, account.WindowDailyStart, account.WindowDailyEnd, account.WindowMonthDays)
	if !active {
		return false
	}
	if !inWindow {
		if account.InstanceStatus == "Running" {
			if _, err := stopInstanceWithFallback(ctx, client, *account, shutdownMode); err == nil {
				account.InstanceStatus = "Stopping"
				account.ScheduleStopActive = true
				w.Store.AddLog("info", fmt.Sprintf("实例 %s 当前处于运行时间窗外，已静默停机", accountLabel(*account)))
			} else {
				w.Store.AddLog("warning", fmt.Sprintf("实例 %s 时间窗外停机失败: %v", accountLabel(*account), err))
			}
		} else {
			account.ScheduleStopActive = true
		}
		return true
	}
	// Inside window: ensure intentional window stop flag is cleared and wake if stopped.
	account.ScheduleStopActive = false
	if account.InstanceStatus == "Stopped" && !account.AutoStartBlocked && account.SoftFuseState == "" {
		if err := client.StartInstance(ctx, account.RegionID, account.InstanceID); err == nil {
			account.InstanceStatus = "Starting"
			w.Store.AddLog("info", fmt.Sprintf("实例 %s 进入运行时间窗，已自动开机", accountLabel(*account)))
			_ = w.dispatchEvent(ctx, statusEvent(*account, "Stopped", "Starting", "已进入单机运行时间窗，自动提交开机。"))
		} else {
			w.Store.AddLog("warning", fmt.Sprintf("实例 %s 进入运行时间窗开机失败: %v", accountLabel(*account), err))
		}
	}
	return false
}
