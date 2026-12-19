package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/store"
	"io"
	"net/http"
	"time"
)

func (w *Worker) refreshCosts(ctx context.Context, now time.Time) {
	now = app.BillingNow(now)
	if w.Store.GetSetting("auto_rate", "0") == "1" && w.Store.AlertOnce("fx_try", 21600, now) {
		if err := w.fetchRate(ctx, now); err != nil {
			w.Store.AddLog("warning", "参考汇率未更新，沿用上一次有效值")
		}
	}
	if w.Store.GetSetting("enable_billing", "0") != "1" || w.Store.GetSetting("cost_history", "0") != "1" && w.Store.GetSetting("cost_alerts", "0") != "1" {
		return
	}
	all, err := w.Store.LoadAccounts(false)
	if err != nil {
		return
	}
	for _, a := range all {
		if ctx.Err() != nil {
			return
		}
		owner := w.Store.Owner(a.AccessKeyID)
		if owner == "" {
			owner = store.Fingerprint("key:" + a.AccessKeyID)
		}
		if !w.Store.AlertOnce("bill_sync_"+owner, 21600, now) {
			continue
		}
		api, ok := w.clientForAccount(a).(interface {
			CostItems(context.Context, string, string) ([]cloud.BillingDetail, error)
		})
		if !ok {
			continue
		}
		for d := 0; d <= 3; d++ {
			day := now.AddDate(0, 0, -d).Format("2006-01-02")
			inner, cancel := context.WithTimeout(ctx, 12*time.Second)
			rows, err := api.CostItems(inner, a.SiteType, day)
			cancel()
			if err != nil {
				w.Store.AddLog("warning", "每日费用未更新，请检查实例账单读取权限")
				break
			}
			if len(rows) > 0 {
				if err := w.SaveCostDay(ctx, day, owner, rows); err != nil {
					w.Store.AddLog("warning", "日账单保存失败")
				}
			}
		}
	}
}
func (w *Worker) fetchRate(ctx context.Context, now time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "https://api.frankfurter.dev/v2/rates?base=USD&quotes=CNY", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var data []struct {
		Date, Base, Quote string
		Rate              float64
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&data) != nil || len(data) != 1 {
		return fmt.Errorf("汇率响应无效")
	}
	d := data[0]
	at, err := time.ParseInLocation("2006-01-02", d.Date, app.BeijingLocation)
	if err != nil || at.After(now) || now.Sub(at) > 14*24*time.Hour || d.Base != "USD" || d.Quote != "CNY" || d.Rate < 1 || d.Rate > 20 {
		return fmt.Errorf("汇率或日期异常")
	}
	if w.Store.GetSetting("auto_rate", "0") != "1" {
		return nil
	}
	return w.Store.SetSettings(map[string]string{"usd_rate": fmt.Sprintf("%.6f", d.Rate), "fx_date": d.Date, "fx_source": "Frankfurter"})
}
func (w *Worker) SaveCostDay(ctx context.Context, day, owner string, items []cloud.BillingDetail) error {
	sums := map[string]map[string]float64{}
	for _, b := range items {
		if b.Date != "" && b.Date != day {
			continue
		}
		if b.Currency != "USD" && b.Currency != "CNY" {
			return fmt.Errorf("币种未知")
		}
		if sums[b.Currency] == nil {
			sums[b.Currency] = map[string]float64{}
		}
		sums[b.Currency][b.Category()] += b.Amount
	}
	for code, parts := range sums {
		total := 0.0
		for _, v := range parts {
			total += v
		}
		raw, _ := json.Marshal(parts)
		_, err := w.Store.DB.Exec("INSERT OR REPLACE INTO cost_days VALUES(?,?,?,?,?,?)", day, owner, code, total, string(raw), time.Now().Unix())
		if err != nil {
			return err
		}
		if w.Store.GetSetting("cost_alerts", "0") != "1" || day < app.BillingNow(time.Now()).AddDate(0, 0, -3).Format("2006-01-02") {
			continue
		}
		if amount := parts["CDT 公网付费"]; amount > 0 && w.Store.AlertOnce("paid_"+owner+day+code, 7*86400, time.Now()) {
			w.signal(ctx, "CDT 费用提醒", fmt.Sprintf("%s 公网已出账 %.4f %s", day, amount, code))
		}
		var count int
		var avg float64
		if w.Store.DB.QueryRow("SELECT COUNT(*),coalesce(avg(cost),0) FROM cost_days WHERE owner=? AND currency=? AND day>=date(?,'-7 days') AND day<?", owner, code, day, day).Scan(&count, &avg) == nil && count >= 3 && avg > 0 && total > avg*2 && w.Store.AlertOnce("anomaly_"+owner+day+code, 7*86400, time.Now()) {
			w.signal(ctx, "日费用异常", fmt.Sprintf("%s 消费 %.2f %s，超过近期日均两倍", day, total, code))
		}
	}
	return nil
}
