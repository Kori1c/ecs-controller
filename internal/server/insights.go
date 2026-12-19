package server

import (
	"encoding/json"
	"fmt"
	"github.com/Kori1c/ecs-controller/internal/app"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (s *Server) fx() map[string]any {
	return map[string]any{"usd": numberFloat(s.Store.GetSetting("usd_rate", "6.7088")), "date": s.Store.GetSetting("fx_date", "2026-12-11"), "source": s.Store.GetSetting("fx_source", "参考中间价")}
}

var preferenceDefaults = map[string]string{
	"monitor_alerts": "0", "auto_rate": "0", "dry_run": "0", "burst_mbps": "0", "spot_notice": "0", "spot_failover": "0", "cost_history": "0", "cost_alerts": "0", "usd_rate": "6.7088", "hour_price": "0", "event_format": "", "tg_extra": "",
	"route_traffic": "mail,tg,web,bark", "route_ops": "mail,tg,web,bark", "route_cost": "mail,tg,web,bark", "route_spot": "mail,tg,web,bark",
}

func (s *Server) saveInsights(w http.ResponseWriter, data map[string]any) {
	updates := map[string]string{}
	for k := range preferenceDefaults {
		val, ok := data[k]
		if !ok {
			continue
		}
		v := strings.TrimSpace(fmt.Sprint(val))
		switch k {
		case "burst_mbps", "usd_rate", "hour_price":
			x, err := strconv.ParseFloat(v, 64)
			if err != nil || !(x >= 0 && x <= 1000000) || k == "usd_rate" && (x < 1 || x > 20) {
				s.error(w, 400, "请检查速率、汇率或单价")
				return
			}
		case "event_format":
			if len([]rune(v)) > 1000 {
				s.error(w, 400, "模板最多 1000 字")
				return
			}
		case "tg_extra":
			v = strings.ReplaceAll(v, "，", ",")
			if len(v) > 255 {
				s.error(w, 400, "接收人过多")
				return
			}
			for _, id := range strings.Split(v, ",") {
				if id != "" {
					if _, e := strconv.ParseInt(strings.TrimSpace(id), 10, 64); e != nil {
						s.error(w, 400, "请输入数字聊天 ID，以逗号分隔")
						return
					}
				}
			}
		case "route_traffic", "route_ops", "route_cost", "route_spot":
			if v == "" {
				updates[k] = "off"
				continue
			}
			if v == "off" {
				updates[k] = "off"
				continue
			}
			for _, ch := range strings.Split(v, ",") {
				if ch != "" && ch != "mail" && ch != "web" && ch != "tg" && ch != "bark" {
					s.error(w, 400, "无效通知渠道")
					return
				}
			}
		default:
			if v != "0" && v != "1" {
				s.error(w, 400, "设置无效")
				return
			}
		}
		updates[k] = v
	}
	if updates["auto_rate"] == "1" {
		delete(updates, "usd_rate")
	} else if v, ok := updates["usd_rate"]; ok && v != s.Store.GetSetting("usd_rate", "6.7088") {
		updates["fx_date"] = app.BillingNow(time.Now()).Format("2006-01-02")
		updates["fx_source"] = "手动"
	}
	if updates["spot_failover"] == "1" && updates["spot_notice"] != "1" {
		s.error(w, 400, "请先开启回收预警")
		return
	}
	if updates["auto_rate"] == "1" && s.Store.GetSetting("auto_rate", "0") == "0" {
		updates["fx_try"] = "0"
	}
	s.Store.ActionMu.Lock()
	defer s.Store.ActionMu.Unlock()
	if err := s.Store.SetSettings(updates); err != nil {
		s.error(w, 500, "保存未完成")
		return
	}
	s.json(w, 200, map[string]any{"success": true})
}
func (s *Server) maintenance(w http.ResponseWriter, data map[string]any) {
	id := int64(number(data["id"], 0))
	minutes := number(data["minutes"], -99)
	if _, err := s.Store.Account(id, false); err != nil {
		s.error(w, 404, "实例已移除")
		return
	}
	var until int64
	switch minutes {
	case -1:
		until = -1
	case 0:
	case 30, 120:
		until = time.Now().Unix() + int64(minutes*60)
	case 1440:
		now := app.BillingNow(time.Now())
		until = time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location()).Unix()
	default:
		s.error(w, 400, "请选择接管时长")
		return
	}
	s.Store.ActionMu.Lock()
	defer s.Store.ActionMu.Unlock()
	if err := s.Store.SetSetting(fmt.Sprint("paused_", id), fmt.Sprint(until)); err != nil {
		s.error(w, 500, "未能更新维护状态")
		return
	}
	s.Store.AddLog("info", fmt.Sprintf("实例 #%d 已修改手动接管时长（%d 分钟，-1 为长期）", id, minutes))
	s.json(w, 200, map[string]any{"success": true, "until": until})
}
func (s *Server) ready(w http.ResponseWriter) {
	age := time.Now().Unix() - s.Store.LastRun()
	interval := int64(numberFloat(s.Store.GetSetting("cycle_interval", "60")))
	ok := age >= 0 && age <= max(180, 3*interval) && s.Store.GetSetting("cycle_bad", "-1") == "0" && s.Store.DB.Ping() == nil
	status := 503
	if ok {
		status = 200
	}
	s.json(w, status, map[string]any{"ok": ok})
}
func (s *Server) widget(w http.ResponseWriter) {
	groups, err := s.Store.LoadGroups()
	if err != nil {
		s.error(w, 503, "数据不可用")
		return
	}
	accounts, err := s.Store.LoadAccounts(false)
	if err != nil {
		s.error(w, 503, "数据不可用")
		return
	}
	probes, err := s.Store.ListProbes()
	if err != nil {
		s.error(w, 503, "数据不可用")
		return
	}
	idx := map[int64]app.TrafficProbe{}
	for _, p := range probes {
		idx[p.AccountID] = p
	}
	data := []map[string]any{}
	for i, p := range s.pools(groups, accounts, idx, time.Now()) {
		data = append(data, map[string]any{"pool": i + 1, "available": p.Available, "used": p.Used, "quota": p.Max, "remaining": p.Remaining, "today": p.Today})
	}
	rows := []map[string]any{}
	for i, a := range accounts {
		if a.InstanceID == "" || a.CloudPresence == "missing" {
			continue
		}
		rows = append(rows, map[string]any{"node": i + 1, "status": a.InstanceStatus, "bandwidth": a.InternetBandwidth, "outbound": a.TrafficUsed})
	}
	s.json(w, 200, map[string]any{"pools": data, "nodes": rows, "updated": s.Store.LastRun()})
}
func (s *Server) insights(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days != 90 && days != 180 && days != 365 {
		days = 30
	}
	now := app.BillingNow(time.Now())
	from := now.AddDate(0, 0, 1-days).Format("2006-01-02")
	opts := map[string]string{}
	for k, d := range preferenceDefaults {
		opts[k] = s.Store.GetSetting(k, d)
	}
	var pending, failed int
	_ = s.Store.DB.QueryRow("SELECT count(*) FROM deliveries WHERE done=0").Scan(&pending)
	_ = s.Store.DB.QueryRow("SELECT count(*) FROM deliveries WHERE done=-1").Scan(&failed)
	rows, err := s.Store.DB.Query(`SELECT t.day,t.account_id,t.region,t.archived,t.runtime,t.observed,t.stopped,CASE WHEN substr(t.day,9)='01' THEN t.total WHEN t.total>=p.total THEN t.total-p.total END,t.total FROM history_days t LEFT JOIN history_days p ON p.account_id=t.account_id AND p.day=date(t.day,'-1 day') WHERE t.day>=? ORDER BY t.day DESC,t.account_id`, from)
	if err != nil {
		s.error(w, 500, "历史读取失败")
		return
	}
	traffic := []map[string]any{}
	for rows.Next() {
		var day, region string
		var id, archived, run, obs, stopped int64
		var gb, total *float64
		if rows.Scan(&day, &id, &region, &archived, &run, &obs, &stopped, &gb, &total) != nil {
			rows.Close()
			s.error(w, 500, "用量记录异常")
			return
		}
		traffic = append(traffic, map[string]any{"day": day, "node": id, "region": region, "archived": archived, "runtime": run, "observed": obs, "stopped": stopped, "gb": gb, "total": total})
	}
	rows.Close()
	costs := []map[string]any{}
	rows, err = s.Store.DB.Query("SELECT day,owner,currency,cost,details FROM cost_days WHERE day>=? ORDER BY day DESC,owner", from)
	if err != nil {
		s.error(w, 500, "费用历史不可用")
		return
	}
	for rows.Next() {
		var day, owner, code, raw string
		var amount float64
		if rows.Scan(&day, &owner, &code, &amount, &raw) == nil {
			var parts map[string]float64
			_ = json.Unmarshal([]byte(raw), &parts)
			costs = append(costs, map[string]any{"day": day, "owner": owner, "currency": code, "amount": amount, "parts": parts})
		}
	}
	rows.Close()

	s.json(w, 200, map[string]any{"options": opts, "rate": s.fx(), "costs": costs, "traffic": traffic, "pending": pending, "failed": failed, "lastRun": s.Store.LastRun(), "good": s.Store.GetSetting("cycle_good", "0"), "bad": s.Store.GetSetting("cycle_bad", "-1")})
}
