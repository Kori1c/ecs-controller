package worker

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/Kori1c/ecs-controller/internal/backup"
	"github.com/Kori1c/ecs-controller/internal/notify"
)

func (w *Worker) runScheduledRemoteBackup(ctx context.Context, now time.Time) {
	if w.Store == nil || w.DataDir == "" || w.Store.GetSetting("remote_backup_enabled", "0") != "1" {
		return
	}
	hours, _ := strconv.Atoi(w.Store.GetSetting("remote_backup_interval_hours", "24"))
	if hours < 1 {
		hours = 24
	}
	lastAt, _ := strconv.ParseInt(w.Store.GetSetting("remote_backup_last_at", "0"), 10, 64)
	if lastAt > 0 && now.Unix()-lastAt < int64(hours*3600) {
		return
	}
	_ = w.Store.SetSetting("remote_backup_last_at", strconv.FormatInt(now.Unix(), 10))
	backupCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	filename, remoteKey, err := backup.ExecuteRemoteBackup(backupCtx, w.Store, w.DataDir)
	if err != nil {
		_ = w.Store.SetSetting("remote_backup_last_status", "error")
		_ = w.Store.SetSetting("remote_backup_last_error", err.Error())
		w.Store.AddLog("error", "定时远程备份失败: "+err.Error())
		_ = w.dispatchEvent(ctx, notify.Event{
			Title:   "定时远程备份失败",
			Summary: err.Error(),
			Text:    fmt.Sprintf("【ECS 控制台】定时远程备份失败\n错误: %s\n时间: %s", err.Error(), now.Format("2006-01-02 15:04:05")),
		})
		return
	}
	_ = w.Store.SetSetting("remote_backup_last_status", "ok")
	_ = w.Store.SetSetting("remote_backup_last_error", "")
	w.Store.AddLog("info", fmt.Sprintf("定时远程备份完成: %s (%s)", filename, remoteKey))
}
