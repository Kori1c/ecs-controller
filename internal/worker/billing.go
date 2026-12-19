package worker

import (
	"context"
	"fmt"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/notify"
)

// refreshBillingAccounts refreshes balance and monthly cost with account-level
// deduplication (so multiple instances under the same AccessKey only query BSS once),
// and enforces per-group balance alerts and monthly budget circuit-breaking.
func (w *Worker) refreshBillingAccounts(ctx context.Context, accounts []app.Account, now time.Time) {
	groups, _ := w.Store.LoadGroups()
	groupMap := make(map[string]app.AccountGroup, len(groups))
	for _, g := range groups {
		groupMap[g.GroupKey] = g
	}

	bjNow := app.BillingNow(now)
	cycle := bjNow.Format("2006-01")
	daysInMonth := float64(time.Date(bjNow.Year(), bjNow.Month()+1, 0, 0, 0, 0, 0, bjNow.Location()).Day())
	elapsedDays := float64(bjNow.Day()-1) + float64(bjNow.Hour())/24.0
	if elapsedDays < 1 {
		elapsedDays = 1
	}

	// Track fetched account-level BSS results during this pass to avoid duplicate calls.
	type bssSnapshot struct {
		balance      float64
		hasBalance   bool
		monthlyCost  float64
		hasCost      bool
		currency     string
		costCurrency string
	}
	fetched := map[string]*bssSnapshot{}

	for _, snapshot := range accounts {
		if ctx.Err() != nil {
			return
		}
		account, err := w.Store.Account(snapshot.ID, false)
		if err != nil || account.InstanceID == "" || account.CloudPresence == "missing" {
			continue
		}
		client := w.clientForAccount(*account)
		if client == nil {
			continue
		}

		scopeKey := account.AccessKeyID + "|" + account.SiteType
		snap, alreadyFetched := fetched[scopeKey]
		if !alreadyFetched {
			snap = &bssSnapshot{}
			if billingClient, ok := client.(cloud.BillingClient); ok {
				if cached, valid := w.Store.GetSharedBillingCache(scopeKey, "balance", "", 15*time.Minute); valid {
					snap.balance = numberValue(cached["balance"])
					snap.currency = stringValue(cached["currency"])
					snap.hasBalance = true
				} else if cached, valid := w.Store.GetBillingCache(account.ID, "balance", "", 15*time.Minute); valid {
					snap.balance = numberValue(cached["balance"])
					snap.currency = stringValue(cached["currency"])
					snap.hasBalance = true
				} else {
					if balance, currency, bErr := billingClient.GetAccountBalance(ctx, account.SiteType); bErr == nil {
						snap.balance, snap.currency, snap.hasBalance = balance, currency, true
						_ = w.Store.SetSharedBillingCache(scopeKey, "balance", "", map[string]any{"balance": balance, "currency": currency})
						_ = w.Store.SetBillingCache(account.ID, "balance", "", map[string]any{"balance": balance, "currency": currency})
					} else {
						_ = w.Store.SetBillingCache(account.ID, "balance", "", map[string]any{"error": bErr.Error()})
					}
				}

				cached, valid := w.Store.GetSharedBillingCache(scopeKey, "bill_overview", cycle, 15*time.Minute)
				if !valid {
					cached, valid = w.Store.GetBillingCache(account.ID, "bill_overview", cycle, 15*time.Minute)
				}
				// Older international rows may carry an incorrect CNY default.
				if valid && cached["monthly_cost"] != nil && !(account.SiteType == "international" && cached["currency"] == "CNY" && cached["cost_currency"] == nil) {
					snap.monthlyCost = numberValue(cached["monthly_cost"])
					snap.costCurrency = stringValue(cached["currency"])
					snap.hasCost = true
				} else if total, currency, oErr := billingClient.GetBillOverview(ctx, account.SiteType, cycle); oErr == nil {
					snap.monthlyCost, snap.hasCost, snap.costCurrency = total, true, currency
					item := map[string]any{"monthly_cost": total, "currency": currency, "cost_currency": currency}
					_ = w.Store.SetSharedBillingCache(scopeKey, "bill_overview", cycle, item)
					_ = w.Store.SetBillingCache(account.ID, "bill_overview", cycle, item)
				} else {
					_ = w.Store.SetBillingCache(account.ID, "bill_overview", cycle, map[string]any{"error": oErr.Error()})
				}
			} else {
				if _, valid := w.Store.GetBillingCache(account.ID, "instance_bill", cycle, 15*time.Minute); !valid {
					balance, cost, currency, bErr := client.GetBilling(ctx, account.SiteType, account.InstanceID, cycle)
					if bErr != nil {
						_ = w.Store.SetBillingCache(account.ID, "instance_bill", cycle, map[string]any{"error": bErr.Error()})
					} else {
						snap.balance, snap.monthlyCost, snap.currency, snap.costCurrency = balance, cost, currency, currency
						snap.hasBalance, snap.hasCost = true, true
						_ = w.Store.SetBillingCache(account.ID, "instance_bill", cycle, map[string]any{"balance": balance, "monthly_cost": cost, "currency": currency})
					}
				}
			}
			fetched[scopeKey] = snap
		} else {
			// Mirror shared account-level data into per-account cache for legacy readers.
			if snap.hasBalance {
				_ = w.Store.SetBillingCache(account.ID, "balance", "", map[string]any{"balance": snap.balance, "currency": snap.currency})
			}
			if snap.hasCost {
				_ = w.Store.SetBillingCache(account.ID, "bill_overview", cycle, map[string]any{"monthly_cost": snap.monthlyCost, "currency": snap.costCurrency, "cost_currency": snap.costCurrency})
			}
		}

		// Evaluate per-group balance low alert & monthly budget breaker.
		group, hasGroup := groupMap[account.GroupKey]
		if !hasGroup {
			continue
		}
		if snap.hasBalance && group.BalanceAlertThreshold > 0 && snap.balance <= group.BalanceAlertThreshold {
			if account.BalanceAlertedAt == 0 || now.Unix()-account.BalanceAlertedAt >= 24*3600 {
				w.Store.AddLog("warning", fmt.Sprintf("账户余额预警 [%s]：当前余额 %.2f %s ≤ 阈值 %.2f", accountLabel(*account), snap.balance, snap.currency, group.BalanceAlertThreshold))
				w.dispatchEvent(ctx, notify.Event{
					Title:     "账户余额不足预警",
					Summary:   fmt.Sprintf("%s 余额 %.2f %s（低于预警线 %.2f）", accountLabel(*account), snap.balance, snap.currency, group.BalanceAlertThreshold),
					AccountID: accountLabel(*account),
					Text:      fmt.Sprintf("【ECS 控制台】账户余额预警\n账号: %s\n当前可用余额: %.2f %s\n预警阈值: %.2f %s\n时间: %s", accountLabel(*account), snap.balance, snap.currency, group.BalanceAlertThreshold, snap.currency, bjNow.Format("2006-01-02 15:04:05")),
				})
				account.BalanceAlertedAt = now.Unix()
				_ = w.Store.SetAlertTimestamps(account.ID, account.BalanceAlertedAt, account.BudgetAlertedAt)
			}
		}

		if snap.hasCost && group.MonthlyBudgetLimit > 0 {
			evaluatedCost := snap.monthlyCost
			costLabel := fmt.Sprintf("本月已消费 %.2f %s", snap.monthlyCost, snap.costCurrency)
			if group.BudgetExtrapolate && elapsedDays >= 2 {
				projected := snap.monthlyCost / elapsedDays * daysInMonth
				if projected > evaluatedCost {
					evaluatedCost = projected
					costLabel = fmt.Sprintf("本月已消费 %.2f %s（外推月费约 %.2f %s）", snap.monthlyCost, snap.costCurrency, projected, snap.costCurrency)
				}
			}
			if evaluatedCost >= group.MonthlyBudgetLimit {
				budgetAction := group.BudgetAction
				if budgetAction == "" {
					budgetAction = "notify_only"
				}
				if budgetAction == "unbind_eip_and_notify" || budgetAction == "block_sg_and_notify" {
					// Older builds exposed these values without implementing them. Do not turn them on during an upgrade.
					budgetAction = "仅提醒（旧网络策略需重新选择）"
				}
				if budgetAction == "budget_unbind_eip" || budgetAction == "budget_block_sg" {
					budgetAction = w.budgetNetwork(ctx, client, account, budgetAction, now)
				}
				if budgetAction == "stop_and_notify" && account.InstanceStatus == "Running" && !w.passive(account.ID, now) {
					shutdownMode := w.Store.GetSetting("shutdown_mode", "KeepCharging")
					forceStop := w.Store.GetSetting("force_stop", "0") == "1"
					if stopErr := w.stopWithMode(ctx, client, account.RegionID, account.InstanceID, shutdownMode, forceStop); stopErr != nil {
						w.Store.AddLog("error", "月费预算熔断停机失败: "+stopErr.Error())
					} else {
						account.InstanceStatus = "Stopping"
						account.ScheduleBlockedByTraffic = true
						_ = w.Store.SetInstanceStatus(account.ID, "Stopping")
						_ = w.Store.SetGroupScheduleBlocked(account.GroupKey, true)
						w.Store.AddLog("warning", fmt.Sprintf("月费预算熔断已触发停机 [%s]：%s ≥ 上限 %.2f", account.InstanceID, costLabel, group.MonthlyBudgetLimit))
					}
				}
				if account.BudgetAlertedAt == 0 || now.Unix()-account.BudgetAlertedAt >= 12*3600 {
					w.dispatchEvent(ctx, notify.Event{
						Title:     "月费预算超限告警",
						Summary:   fmt.Sprintf("%s %s（预算上限 %.2f）", accountLabel(*account), costLabel, group.MonthlyBudgetLimit),
						AccountID: accountLabel(*account),
						Text:      fmt.Sprintf("【ECS 控制台】月费预算超限\n账号/实例: %s (%s)\n%s\n月费预算上限: %.2f %s\n执行策略: %s\n时间: %s", accountLabel(*account), account.InstanceID, costLabel, group.MonthlyBudgetLimit, snap.costCurrency, budgetAction, bjNow.Format("2006-01-02 15:04:05")),
					})
					account.BudgetAlertedAt = now.Unix()
					_ = w.Store.SetAlertTimestamps(account.ID, account.BalanceAlertedAt, account.BudgetAlertedAt)
				}
			}
		}
	}
}

func (w *Worker) budgetNetwork(ctx context.Context, c cloud.Client, a *app.Account, option string, now time.Time) string {
	if w.passive(a.ID, now) {
		return "模拟或维护中，未变更网络"
	}
	if a.InstanceStatus != "Running" || a.SoftBreakerState != "" {
		return "未运行或已保护，未重复操作"
	}
	var action string
	switch option {
	case "budget_unbind_eip":
		action = "unbind_eip_and_notify"
		// Never detach an address based on a cached binding.
		api, ok := c.(cloud.InstancePublicNetworkClient)
		if !ok || a.PublicIPMode != "eip" || a.EIPAllocationID == "" {
			return "未确认 EIP，未变更网络"
		}
		nets, err := api.DescribeInstancePublicNetworks(ctx, a.RegionID, []string{a.InstanceID})
		if err != nil || nets[a.InstanceID].AllocationID != a.EIPAllocationID {
			return "EIP 绑定已变化或无法确认，未变更网络"
		}
	case "budget_block_sg":
		action = "block_sg_and_notify"
	default:
		return "仅提醒"
	}
	text, changed, err := w.executeAction(ctx, c, a, now, action, "", false, "月费预算超限", true, nil)
	if err != nil {
		w.Store.AddLog("error", "预算网络保护未执行: "+err.Error())
		return "未执行，请查看日志"
	}
	if !changed {
		return "已暂停或已保护"
	}
	return text
}
