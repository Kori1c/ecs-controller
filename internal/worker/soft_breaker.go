package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/notify"
	"github.com/Kori1c/ecs-controller/internal/store"
)

type softBreakerPayload struct {
	Kind            string `json:"kind"` // "eip_unbound" | "sg_blocked"
	EIPAllocationID string `json:"eipAllocationId,omitempty"`
	EIPAddress      string `json:"eipAddress,omitempty"`
	SecurityGroupID string `json:"securityGroupId,omitempty"`
	TriggeredAt     int64  `json:"triggeredAt"`
	Reason          string `json:"reason,omitempty"`
}

func (w *Worker) stopWithMode(ctx context.Context, client cloud.Client, region, instanceID, shutdownMode string, forceStop bool) error {
	if adv, ok := client.(cloud.AdvancedInstanceClient); ok {
		return adv.StopInstanceWithOptions(ctx, region, instanceID, shutdownMode, forceStop)
	}
	return client.StopInstance(ctx, region, instanceID, shutdownMode)
}

// A slow measurement cannot authorize an action after the operator changes
// the pool, quota or threshold while an API call is in flight.
type protectionRule struct {
	pool             string
	quota, threshold float64
}

func (w *Worker) ruleFor(a app.Account, quota, threshold float64) *protectionRule {
	return &protectionRule{pool: w.poolID(a), quota: quota, threshold: threshold}
}

// executeProtectionAction performs the configured circuit-breaker action:
// - stop_and_notify: stops the instance (honoring shutdownMode + optional ForceStop)
// - unbind_eip_and_notify: detaches EIP without shutting down ECS (falls back to Stop if no EIP)
// - block_sg_and_notify: require a dedicated group. No fallback to stopping.
// - notify_only: alerts only
func (w *Worker) executeProtectionAction(ctx context.Context, client cloud.Client, account *app.Account, now time.Time, thresholdAction, shutdownMode string, forceStop bool, reason string) (string, bool, error) {
	return w.executeAction(ctx, client, account, now, thresholdAction, shutdownMode, forceStop, reason, false, nil)
}

// Budget-only actions require a separate opt-in and never fall through to stopping.
func (w *Worker) executeAction(ctx context.Context, client cloud.Client, account *app.Account, now time.Time, thresholdAction, shutdownMode string, forceStop bool, reason string, budget bool, rule *protectionRule) (string, bool, error) {
	if w.Store != nil {
		w.Store.ActionMu.Lock()
		defer w.Store.ActionMu.Unlock()
		if w.passive(account.ID, now) || (!budget && w.Store.Fixed(account.ID)) {
			return "", false, nil
		}
		if account.ID > 0 && account.AccessKeyID != "" {
			current, err := w.Store.Account(account.ID, false)
			if err != nil || current.InstanceID != account.InstanceID || current.RegionID != account.RegionID || current.AccessKeyID != account.AccessKeyID || current.GroupKey != account.GroupKey || current.MaxTraffic != account.MaxTraffic || current.SoftBreakerState != "" || current.CloudPresence == "missing" || current.InstanceStatus == "Releasing" {
				return "", false, nil
			}
			if current.LastSeenAt > account.LastSeenAt || current.InstanceStatus == "Stopped" && account.InstanceStatus == "Running" && current.LastSeenAt == account.LastSeenAt {
				return "", false, nil
			}
			if rule != nil && (w.poolID(*current) != rule.pool || w.Store.PoolLimit(*current) != rule.quota || numberValue(w.Store.GetSetting("traffic_threshold", fmt.Sprint(rule.threshold))) != rule.threshold || app.BillingNow(time.Now()).Format("2006-01") != app.BillingNow(now).Format("2006-01")) {
				return "", false, nil
			}
			if current.InstanceStatus == "Stopping" && (account.LastSeenAt != now.Unix() || account.InstanceStatus != "Running" || current.LastSeenAt >= account.LastSeenAt) {
				return "", false, nil
			}
			if !budget && w.Store.GetSetting("threshold_action", thresholdAction) != thresholdAction {
				return "", false, nil
			}
		}
	}
	switch thresholdAction {
	case "notify_only":
		return "仅发送告警", false, nil

	case "unbind_eip_and_notify":
		if account.SoftBreakerState == "eip_unbound" {
			return "", false, nil
		}
		if account.PublicIPMode == "eip" && account.EIPAllocationID != "" {
			if err := client.UnassociateEIP(ctx, account.RegionID, account.EIPAllocationID); err != nil {
				return "", false, err
			}
			meta, _ := json.Marshal(softBreakerPayload{
				Kind:            "eip_unbound",
				EIPAllocationID: account.EIPAllocationID,
				EIPAddress:      account.EIPAddress,
				TriggeredAt:     now.Unix(),
				Reason:          reason,
			})
			account.SoftBreakerState = "eip_unbound"
			account.SoftBreakerMeta = string(meta)
			account.ScheduleBlockedByTraffic = true
			_ = w.Store.SetSoftBreaker(account.ID, account.SoftBreakerState, account.SoftBreakerMeta)
			_ = w.Store.SetGroupScheduleBlocked(account.GroupKey, true)
			w.Store.AddLog("warning", fmt.Sprintf("已执行软熔断（解绑 EIP %s）: %s", account.EIPAllocationID, account.InstanceID))
			return fmt.Sprintf("已解绑公网 EIP（%s）实现不断电断网", account.EIPAddress), true, nil
		}
		if budget {
			return "", false, fmt.Errorf("未绑定 EIP，未执行断网或停机")
		}
		// Fallback to StopInstance if instance does not use EIP.
		fallthrough

	case "block_sg_and_notify":
		if thresholdAction == "block_sg_and_notify" {
			if account.SoftBreakerState == "sg_blocked" {
				return "", false, nil
			}
			sgID := account.SecurityGroupID
			if sgID == "" {
				if inst, err := client.DescribeInstance(ctx, account.RegionID, account.InstanceID); err == nil && inst != nil {
					sgID = inst.SecurityGroupID
					account.SecurityGroupID = sgID
				}
			}
			if adv, ok := client.(cloud.AdvancedInstanceClient); ok && sgID != "" {
				check, verified := client.(interface {
					CheckDedicatedGroup(context.Context, string, string, string) error
				})
				if budget && !verified {
					return "", false, fmt.Errorf("无法核查安全组独占性，未变更")
				}
				if verified {
					if err := check.CheckDedicatedGroup(ctx, account.RegionID, sgID, account.InstanceID); err != nil {
						return "", false, err
					}
				}
				if err := adv.BlockSecurityGroupEgress(ctx, account.RegionID, sgID); err != nil {
					return "", false, err
				}
				meta, _ := json.Marshal(softBreakerPayload{
					Kind:            "sg_blocked",
					SecurityGroupID: sgID,
					TriggeredAt:     now.Unix(),
					Reason:          reason,
				})
				account.SoftBreakerState = "sg_blocked"
				account.SoftBreakerMeta = string(meta)
				account.ScheduleBlockedByTraffic = true
				_ = w.Store.SetSoftBreaker(account.ID, account.SoftBreakerState, account.SoftBreakerMeta)
				_ = w.Store.SetGroupScheduleBlocked(account.GroupKey, true)
				w.Store.AddLog("warning", fmt.Sprintf("已执行软熔断（安全组 %s 禁出网）: %s", sgID, account.InstanceID))
				return fmt.Sprintf("已添加安全组出网拦截规则（%s）实现不断电断网", sgID), true, nil
			}
		}
		if thresholdAction == "block_sg_and_notify" {
			return "", false, fmt.Errorf("未找到可独占的安全组，未断网或停机")
		}
		// Unbinding a missing EIP retains the explicitly documented stop fallback.
		fallthrough

	case "stop_and_notify":
		if account.InstanceStatus != "Running" {
			if (account.InstanceStatus == "Stopped" || account.InstanceStatus == "Stopping") && !account.ScheduleBlockedByTraffic && account.ID > 0 {
				if err := w.Store.BlockForTraffic(*account); err != nil {
					return "", false, err
				}
				account.ScheduleBlockedByTraffic = true
			}
			return "", false, nil
		}
		return w.stopAtLimit(ctx, client, account, now, shutdownMode, forceStop, reason)
	default:
		return "", false, fmt.Errorf("无法识别流量保护策略，已跳过云端操作")
	}
}

// ActionMu is held for the check, durable lock and single RPC. Retries must
// have a later, fresh Running observation and a new threshold decision.
func (w *Worker) stopAtLimit(ctx context.Context, client cloud.Client, account *app.Account, now time.Time, shutdownMode string, forceStop bool, reason string) (string, bool, error) {
	if shutdownMode != "StopCharging" && shutdownMode != "KeepCharging" {
		return "", false, fmt.Errorf("无效的停机模式")
	}
	tracked := account.ID > 0 && account.AccessKeyID != "" && w.Store != nil
	if tracked {
		if w.Store.GetSetting("shutdown_mode", shutdownMode) != shutdownMode || (w.Store.GetSetting("force_stop", "0") == "1") != forceStop {
			return "", false, nil
		}
		last, err := w.Store.TrafficStop(*account, now)
		if err != nil {
			return "", false, err
		}
		if last.RequestedAt > 0 && (now.Unix()-last.RequestedAt < 20 || account.LastSeenAt != now.Unix()) {
			return "", false, nil
		}
		if err = w.Store.ArmTrafficStop(*account, now); err != nil {
			w.stopWarning(ctx, *account, now, "无法锁定自动开机，停机请求未发出，请立即检查")
			return "", false, err
		}
	}
	account.ScheduleBlockedByTraffic = true
	rpc, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := w.stopWithMode(rpc, client, account.RegionID, account.InstanceID, shutdownMode, forceStop); err != nil {
		advice := "请求结果不确定，正在复查云端状态"
		if cloud.IsPermissionError(err) {
			advice = "停机权限被拒绝，请立即检查 ecs:StopInstance 权限"
		} else if cloud.IsCredentialError(err) {
			advice = "凭据异常，停机未确认，请立即检查"
		}
		if tracked {
			if e := w.Store.SetTrafficStopPhase(*account, now, "failed"); e != nil {
				w.Store.AddLog("error", "停机失败状态保存失败")
			}
			w.stopWarning(ctx, *account, now, advice)
		}
		return "", false, fmt.Errorf("%s", advice)
	}
	old := account.InstanceStatus
	account.InstanceStatus = "Stopping"
	if tracked {
		if err := w.Store.SetTrafficStopPhase(*account, now, "submitted"); err != nil {
			w.Store.AddLog("error", "提交状态保存失败，继续复查停机")
		}
	}
	if err := w.Store.SetInstanceStatus(account.ID, "Stopping"); err != nil {
		w.Store.AddLog("error", "本地停机状态保存失败，继续复查停机")
	}
	modeNote := shutdownMode
	if forceStop {
		modeNote += "+强制停机"
	}
	w.dispatchEvent(ctx, statusEvent(*account, old, "Stopping", fmt.Sprintf("%s，已提交停机（%s）。", reason, modeNote)))
	return fmt.Sprintf("已提交停机（%s），等待云端确认", modeNote), true, nil
}

// RecoverSoftBreaker reverses a soft circuit-breaker action (re-associates the
// detached EIP or revokes the egress drop rule) so the instance can resume traffic.
func RecoverSoftBreaker(ctx context.Context, st *store.Store, client cloud.Client, account *app.Account) error {
	if account == nil || account.SoftBreakerState == "" {
		return nil
	}
	var meta softBreakerPayload
	_ = json.Unmarshal([]byte(account.SoftBreakerMeta), &meta)
	switch account.SoftBreakerState {
	case "eip_unbound":
		allocID := meta.EIPAllocationID
		if allocID == "" {
			allocID = account.EIPAllocationID
		}
		if allocID == "" {
			return fmt.Errorf("缺少原 EIP，无法恢复")
		}
		if err := client.AssociateEIP(ctx, account.RegionID, allocID, account.InstanceID); err != nil {
			return fmt.Errorf("重新绑定 EIP 失败: %w", err)
		}
		if adv, ok := client.(cloud.AdvancedInstanceClient); ok {
			if err := adv.WaitEIPStatus(ctx, account.RegionID, allocID, "InUse", 20*time.Second); err != nil {
				return fmt.Errorf("无法确认 EIP 已恢复: %w", err)
			}
		}
	case "sg_blocked":
		sgID := meta.SecurityGroupID
		if sgID == "" {
			sgID = account.SecurityGroupID
		}
		if adv, ok := client.(cloud.AdvancedInstanceClient); ok && sgID != "" {
			if err := adv.UnblockSecurityGroupEgress(ctx, account.RegionID, sgID); err != nil {
				return fmt.Errorf("解除安全组拦截规则失败: %w", err)
			}
		} else {
			return fmt.Errorf("缺少安全组或恢复接口")
		}
	default:
		return fmt.Errorf("未知的网络保护状态")
	}
	account.SoftBreakerState = ""
	account.SoftBreakerMeta = ""
	account.ScheduleBlockedByTraffic = false
	if err := st.SetSoftBreaker(account.ID, "", ""); err != nil {
		return err
	}
	_ = st.SetGroupScheduleBlocked(account.GroupKey, false)
	st.AddLog("info", "已解除实例软熔断恢复网络: "+account.InstanceID)
	return nil
}

// ApplyImmediateProtection triggers immediate traffic circuit-breaking when
// a real-time local probe reports usage exceeding the threshold.
func (w *Worker) ApplyImmediateProtection(ctx context.Context, client cloud.Client, account *app.Account, probeGB, threshold float64, thresholdAction, shutdownMode string) error {
	if account == nil || account.MaxTraffic <= 0 {
		return nil
	}
	if w.passive(account.ID, time.Now()) || w.Store.Fixed(account.ID) {
		return nil
	}
	total, _, poolErr := w.Store.ProbePool(*account)
	if poolErr != nil {
		return poolErr
	}
	if total > 0 {
		probeGB = total
	}
	limit := w.Store.PoolLimit(*account)
	percent := probeGB / limit * 100
	if !validTraffic(probeGB) || limit <= 0 || threshold <= 0 || threshold > 100 || probeGB < limit*threshold/100 {
		return nil
	}
	now := time.Now()
	forceStop := w.Store != nil && w.Store.GetSetting("force_stop", "0") == "1"
	if thresholdAction == "notify_only" {
		if w.Store.AlertOnce(fmt.Sprint("immediate_", w.poolID(*account)), 21600, now) {
			w.dispatchEvent(ctx, trafficEvent(*account, probeGB, percent, threshold, "仅告警（共享探针）"))
			_ = w.Store.SetSetting(fmt.Sprint("probe_notified_", account.ID), fmt.Sprint(now.Unix()))
		}
		return nil
	}
	rule := w.ruleFor(*account, limit, threshold)
	if !w.confirm(ctx, *account, client, probeGB, limit*threshold/100, "探针", now) {
		return nil
	}
	reason := fmt.Sprintf("实时探针流量达到保护阈值 (%.2f%%)", percent)
	actionSummary, acted, err := w.executeAction(ctx, client, account, now, thresholdAction, shutdownMode, forceStop, reason, false, rule)
	if err != nil {
		w.Store.AddLog("error", "探针实时保护执行失败: "+err.Error())
		return err
	}
	if acted {
		w.Store.AddLog("warning", fmt.Sprintf("探针实时保护已触发: %s (%.2f%%, 动作: %s)", account.InstanceID, percent, actionSummary))
		w.dispatchEvent(ctx, trafficEvent(*account, probeGB, percent, threshold, actionSummary+"（来源：实时探针）"))
		account.ProtectionNotifiedAt = now.Unix()
		_ = w.Store.SaveObservation(*account)
	}
	return nil
}

func (w *Worker) autoRecoverSoftBreakers(ctx context.Context, now time.Time) {
	bjNow := app.BillingNow(now)
	if bjNow.Day() != 1 || w.Store.GetSetting("monthly_auto_start", "0") != "1" {
		return
	}
	accounts, err := w.Store.LoadAccounts(false)
	if err != nil {
		return
	}
	for i := range accounts {
		a := &accounts[i]
		if w.passive(a.ID, now) || a.SoftBreakerState == "" || a.ScheduleBlockedByTraffic {
			continue
		}
		client := w.clientForAccount(*a)
		if client == nil {
			continue
		}
		if err := RecoverSoftBreaker(ctx, w.Store, client, a); err != nil {
			w.Store.AddLog("warning", fmt.Sprintf("月初自动解除软熔断失败 [%s]: %v", a.InstanceID, err))
		} else {
			w.dispatchEvent(ctx, notify.Event{
				Title:     "月初自动恢复网络",
				Summary:   fmt.Sprintf("%s 已于月初自动解除软熔断", accountLabel(*a)),
				AccountID: accountLabel(*a),
				Text:      fmt.Sprintf("【ECS 控制台】月初自动恢复网络\n实例: %s (%s)\n区域: %s\n时间: %s", accountLabel(*a), a.InstanceID, a.RegionID, bjNow.Format("2006-01-02 15:04:05")),
			})
		}
	}
}
