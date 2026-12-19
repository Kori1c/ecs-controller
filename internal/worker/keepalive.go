package worker

import (
	"context"
	"fmt"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
)

func quietWindowKey(accountID int64) string {
	return fmt.Sprintf("quiet_window_%d", accountID)
}

func dnsVerifyPendingKey(accountID int64) string {
	return fmt.Sprintf("dns_verify_pending_%d", accountID)
}

func (w *Worker) stopInstancePreferred(ctx context.Context, client cloud.Client, account *app.Account, globalShutdownMode string, forceStop bool) (string, error) {
	actualMode, fellBack, err := cloud.StopWithPreferredMode(ctx, client, account.RegionID, account.InstanceID, account.PreferredStopMode, globalShutdownMode, forceStop)
	if err == nil {
		account.StoppedMode = actualMode
		if fellBack && w.Store != nil {
			w.Store.AddLog("warning", fmt.Sprintf("实例 %s 不支持节省停机 (StopCharging)，已自动回退为普通停机 (KeepCharging)", account.InstanceID))
		}
	}
	return actualMode, err
}

// runInstanceKeepalive enforces per-instance KeepaliveRule (daily clock window + month-day window).
// Returns true when an explicit enabled KeepaliveRule exists on this instance (so caller skips legacy global keepalive).
func (w *Worker) runInstanceKeepalive(ctx context.Context, client cloud.Client, account *app.Account, now time.Time, requiresProtection bool, globalShutdownMode string) bool {
	if w.Store == nil || account == nil || account.ID <= 0 {
		return false
	}
	rule, err := w.Store.GetKeepalive(account.ID)
	if err != nil || rule == nil || !rule.Enabled {
		return false
	}
	if w.Store.AccountHasCriticalEIPSwitch(account.ID) {
		_ = w.Store.UpdateKeepaliveRuntime(account.ID, now.Unix(), 0, 0, "正在更换公网 IP，暂停保活巡检")
		return true
	}

	inWindow := app.InKeepaliveWindow(now, *rule)
	if !inWindow {
		account.ScheduleStopActive = true
		if account.InstanceStatus == "Running" && !w.passive(account.ID, now) {
			if _, stopErr := w.stopInstancePreferred(ctx, client, account, globalShutdownMode, false); stopErr == nil {
				account.InstanceStatus = "Stopping"
				_ = w.Store.SetSetting(quietWindowKey(account.ID), "stop")
				_ = w.Store.UpdateKeepaliveRuntime(account.ID, now.Unix(), 0, now.Unix(), "运行窗口外已自动静默停机")
				w.Store.AddLog("info", fmt.Sprintf("单机保活 [%s] 处于运行窗口外，已静默停机", accountLabel(*account)))
			} else {
				_ = w.Store.UpdateKeepaliveRuntime(account.ID, now.Unix(), 0, 0, "窗口外停机失败: "+stopErr.Error())
				w.Store.AddLog("warning", fmt.Sprintf("单机保活 [%s] 窗口外停机失败: %v", accountLabel(*account), stopErr))
			}
			return true
		}
		_ = w.Store.UpdateKeepaliveRuntime(account.ID, now.Unix(), 0, 0, "运行窗口外待机中")
		return true
	}

	// Inside running window.
	if !account.ScheduleEnabled {
		account.ScheduleStopActive = false
	}
	if requiresProtection || account.ScheduleBlockedByTraffic || account.SoftBreakerState != "" {
		_ = w.Store.UpdateKeepaliveRuntime(account.ID, now.Unix(), 0, 0, "流量或预算保护生效，暂停拉起")
		return true
	}
	if account.AutoStartBlocked {
		_ = w.Store.UpdateKeepaliveRuntime(account.ID, now.Unix(), 0, 0, "实例处于手动停机锁定状态，不自动拉起")
		return true
	}
	if w.passive(account.ID, now) {
		_ = w.Store.UpdateKeepaliveRuntime(account.ID, now.Unix(), 0, 0, "模拟或维护接管中，暂停拉起")
		return true
	}
	if account.InstanceStatus == "Stopped" {
		wasQuietStop := w.Store.GetSetting(quietWindowKey(account.ID), "") != ""
		if startErr := w.start(ctx, client, *account); startErr == nil {
			account.InstanceStatus = "Starting"
			account.LastKeepAliveAt = now.Unix()
			_ = w.Store.SetSetting(dnsVerifyPendingKey(account.ID), "1")
			if wasQuietStop {
				// Quietly enter window without spamming unexpected-shutdown notifications.
				_ = w.Store.SetSetting(quietWindowKey(account.ID), "start")
				_ = w.Store.UpdateKeepaliveRuntime(account.ID, now.Unix(), now.Unix(), 0, "进入运行窗口，已静默拉起")
				w.Store.AddLog("info", fmt.Sprintf("单机保活 [%s] 进入运行窗口，已自动开机", accountLabel(*account)))
			} else {
				_ = w.Store.UpdateKeepaliveRuntime(account.ID, now.Unix(), now.Unix(), 0, "检测到异常停机，保活已恢复开机")
				w.Store.AddLog("info", fmt.Sprintf("单机保活 [%s] 检测到停机，已提交恢复开机", accountLabel(*account)))
				w.dispatchEvent(ctx, statusEvent(*account, "Stopped", "Starting", "单机保活检测到实例停机，已自动提交开机。"))
			}
		} else {
			_ = w.Store.UpdateKeepaliveRuntime(account.ID, now.Unix(), 0, 0, "保活拉起失败: "+startErr.Error())
			w.Store.AddLog("warning", fmt.Sprintf("单机保活 [%s] 自动拉起失败: %v", accountLabel(*account), startErr))
		}
		return true
	}
	_ = w.Store.UpdateKeepaliveRuntime(account.ID, now.Unix(), 0, 0, "当班保活正常")
	return true
}
