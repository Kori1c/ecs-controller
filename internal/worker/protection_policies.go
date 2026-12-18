package worker

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/notify"
)

// ParseWarningLevels validates up to 5 ascending integer percentages strictly
// within (0, threshold).
func ParseWarningLevels(raw string, threshold float64) ([]int, error) {
	return app.ParseWarningLevels(raw, threshold)
}

func stopInstanceWithFallback(ctx context.Context, client cloud.Client, account app.Account, shutdownMode string) (string, error) {
	mode := strings.TrimSpace(shutdownMode)
	if mode == "" {
		mode = "KeepCharging"
	}
	err := client.StopInstance(ctx, account.RegionID, account.InstanceID, mode)
	if err == nil {
		return mode, nil
	}
	if mode == "StopCharging" && cloud.IsStopChargingUnsupported(err) {
		if fallbackErr := client.StopInstance(ctx, account.RegionID, account.InstanceID, "KeepCharging"); fallbackErr == nil {
			return "KeepCharging", nil
		} else {
			return mode, fallbackErr
		}
	}
	return mode, err
}

func warningPoolScope(account app.Account) string {
	if account.GroupKey != "" {
		return account.GroupKey
	}
	return account.AccessKeyID + "|" + account.RegionID
}

func warningHash(scope string) string {
	sum := sha1.Sum([]byte(scope))
	return hex.EncodeToString(sum[:])[:10]
}

// checkTrafficWarnings dispatches at most one notification per pool, month and
// warning level without mutating the ECS instance.
func (w *Worker) checkTrafficWarnings(ctx context.Context, account app.Account, now time.Time, usagePercent, threshold, traffic float64, source string) {
	if w.Store == nil || account.MaxTraffic <= 0 {
		return
	}
	levels, err := ParseWarningLevels(w.Store.GetSetting("traffic_warnings", ""), threshold)
	if err != nil || len(levels) == 0 {
		return
	}
	key := "warn_" + warningHash(warningPoolScope(account)) + "_" + now.Format("2006-01")
	for i := len(levels) - 1; i >= 0; i-- {
		lvl := levels[i]
		if usagePercent < float64(lvl) {
			continue
		}
		res, err := w.Store.DB.Exec(
			`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value WHERE CAST(settings.value AS INTEGER) < ?`,
			key, strconv.Itoa(lvl), lvl,
		)
		if err != nil {
			return
		}
		rows, _ := res.RowsAffected()
		if rows > 0 {
			msg := fmt.Sprintf("%s 流量已达 %d%% 预警线（当前 %.2f%% / %.2f GB，来源：%s）", accountLabel(account), lvl, usagePercent, traffic, source)
			w.Store.AddLog("info", msg)
			_ = w.dispatchEvent(ctx, notify.Event{
				Title:     fmt.Sprintf("流量达到 %d%% 预警线", lvl),
				Summary:   msg,
				AccountID: accountLabel(account),
				Text: fmt.Sprintf("【ECS 控制台】流量预警通知\n账号/实例: %s\n预警档位: %d%%\n当前使用率: %.2f%%\n当前流量: %.2f GB / %.0f GB\n保护阈值: %.0f%%\n数据来源: %s\n时间: %s",
					accountLabel(account), lvl, usagePercent, traffic, account.MaxTraffic, threshold, source, now.Format("2006-01-02 15:04:05")),
				Fields: map[string]string{
					"traffic":     fmt.Sprintf("%.2f GB", traffic),
					"max_traffic": fmt.Sprintf("%.0f GB", account.MaxTraffic),
					"percentage":  fmt.Sprintf("%.2f%%", usagePercent),
					"instance_id": account.InstanceID,
				},
			})
		}
		break
	}
}

type highSampleEvidence struct {
	CheckedAt int64   `json:"checked_at"`
	Percent   float64 `json:"percent"`
	Traffic   float64 `json:"traffic"`
	Source    string  `json:"source"`
}

func highSampleKey(accountID int64, now time.Time) string {
	return fmt.Sprintf("high_confirm_%d_%s", accountID, now.Format("2006-01"))
}

func (w *Worker) hasPendingHighSample(accountID int64, now time.Time) bool {
	if w.Store == nil || accountID <= 0 {
		return false
	}
	raw := w.Store.GetSetting(highSampleKey(accountID, now), "")
	if raw == "" {
		return false
	}
	var ev highSampleEvidence
	if json.Unmarshal([]byte(raw), &ev) != nil || ev.CheckedAt <= 0 {
		return false
	}
	age := now.Unix() - ev.CheckedAt
	return age >= 0 && age < 15*60
}

// confirmHighSample guards against single-point CMS traffic spikes when
// high_sample_confirm is enabled. CDT is billing-grade and confirms at once.
func (w *Worker) confirmHighSample(account app.Account, now time.Time, usagePercent, traffic float64, source string) bool {
	if w.Store == nil || account.ID <= 0 || w.Store.GetSetting("high_sample_confirm", "0") != "1" || source != "CMS" {
		return true
	}
	key := highSampleKey(account.ID, now)
	raw := w.Store.GetSetting(key, "")
	if raw != "" {
		var prev highSampleEvidence
		if json.Unmarshal([]byte(raw), &prev) == nil && prev.CheckedAt > 0 {
			age := now.Unix() - prev.CheckedAt
			if age >= 10 && age < 15*60 {
				_ = w.Store.SetSetting(key, "")
				return true
			}
			if age >= 0 && age < 10 {
				return false
			}
		}
	}
	evRaw, _ := json.Marshal(highSampleEvidence{
		CheckedAt: now.Unix(),
		Percent:   usagePercent,
		Traffic:   traffic,
		Source:    source,
	})
	_ = w.Store.SetSetting(key, string(evRaw))
	w.Store.AddLog("info", fmt.Sprintf("检测到 %s CMS 流量单点超限（%.2f%%），等待下次采样复核后执行保护", accountLabel(account), usagePercent))
	return false
}

func (w *Worker) clearHighSample(accountID int64, now time.Time) {
	if w.Store == nil || accountID <= 0 {
		return
	}
	if w.Store.GetSetting(highSampleKey(accountID, now), "") != "" {
		_ = w.Store.SetSetting(highSampleKey(accountID, now), "")
	}
}

func (w *Worker) executeSoftFuse(ctx context.Context, client cloud.Client, account *app.Account, action, shutdownMode string) (string, error) {
	switch action {
	case "soft_fuse_eip":
		if account.PublicIPMode == "eip" && account.EIPAllocationID != "" {
			if err := client.UnassociateEIP(ctx, account.RegionID, account.EIPAllocationID); err != nil {
				return "", err
			}
			payloadRaw, _ := json.Marshal(cloud.SoftFuseBackup{
				AllocationID: account.EIPAllocationID,
				IP:           account.PublicIP,
			})
			account.SoftFuseState = "eip"
			account.SoftFusePayload = string(payloadRaw)
			account.PublicIP = ""
			account.ScheduleBlockedByTraffic = true
			_ = w.Store.SetGroupScheduleBlocked(account.GroupKey, true)
			_ = w.Store.UpdateNetwork(account.ID, map[string]any{"public_ip": ""})
			_ = w.Store.UpdateSoftFuse(account.ID, account.SoftFuseState, account.SoftFusePayload)
			return "已触发不断电软熔断（已解绑 EIP，实例保持运行）", nil
		}
		if _, ok := client.(cloud.SoftFuseClient); ok {
			return w.executeSoftFuseSG(ctx, client, account)
		}
	case "soft_fuse_sg":
		if _, ok := client.(cloud.SoftFuseClient); ok {
			return w.executeSoftFuseSG(ctx, client, account)
		}
	}
	actualMode, err := stopInstanceWithFallback(ctx, client, *account, shutdownMode)
	if err != nil {
		return "", err
	}
	account.InstanceStatus = "Stopping"
	account.ScheduleBlockedByTraffic = true
	_ = w.Store.SetGroupScheduleBlocked(account.GroupKey, true)
	return fmt.Sprintf("软熔断不可用，已兜底停机（%s）", actualMode), nil
}

func (w *Worker) executeSoftFuseSG(ctx context.Context, client cloud.Client, account *app.Account) (string, error) {
	sgClient := client.(cloud.SoftFuseClient)
	vpcID, origSGs, err := sgClient.DescribeInstanceSecurityGroups(ctx, account.RegionID, account.InstanceID)
	if err != nil {
		return "", err
	}
	blockSGID, err := sgClient.EnsureBlockSecurityGroup(ctx, account.RegionID, vpcID)
	if err != nil {
		return "", err
	}
	if err := sgClient.ModifyInstanceSecurityGroups(ctx, account.RegionID, account.InstanceID, []string{blockSGID}); err != nil {
		return "", err
	}
	payloadRaw, _ := json.Marshal(cloud.SoftFuseBackup{
		VPCID:     vpcID,
		OrigSGs:   origSGs,
		BlockSGID: blockSGID,
	})
	account.SoftFuseState = "sg"
	account.SoftFusePayload = string(payloadRaw)
	account.ScheduleBlockedByTraffic = true
	_ = w.Store.SetGroupScheduleBlocked(account.GroupKey, true)
	_ = w.Store.UpdateSoftFuse(account.ID, account.SoftFuseState, account.SoftFusePayload)
	return "已触发不断电软熔断（已切换出站阻断安全组）", nil
}
