package server

import (
	"fmt"
	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/worker"
	"net/http"
	"strings"
	"time"
)

type quotaPool struct {
	GroupKey        string   `json:"groupKey"`
	Members         []string `json:"members"`
	Name            string   `json:"name"`
	Region          string   `json:"regionId"`
	Used            float64  `json:"used"`
	CMS             float64  `json:"cms"`
	CDT             float64  `json:"cdt"`
	Probe           float64  `json:"probe"`
	Max             float64  `json:"max"`
	Remaining       float64  `json:"remaining"`
	Percent         float64  `json:"percent"`
	Available       bool     `json:"available"`
	Mixed           bool     `json:"mixed"`
	Unposted        *float64 `json:"unposted"`
	Rate            float64  `json:"rate"`
	ETA             *float64 `json:"eta"`
	SharedBandwidth bool     `json:"sharedBandwidth"`
	Confirmed       bool     `json:"confirmed"`
	DailyBudget     float64  `json:"dailyBudget"`
	ThresholdGB     float64  `json:"thresholdGB"`
	Headroom        float64  `json:"headroom"`
	Today           *float64 `json:"today"`
	Yesterday       *float64 `json:"yesterday"`
}

func (s *Server) pools(groups []app.AccountGroup, accounts []app.Account, probes map[int64]app.TrafficProbe, now time.Time) []*quotaPool {
	now = app.BillingNow(now)
	month := now.Format("2006-01")
	days := time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, now.Location()).Day() - now.Day() + 1
	limit := numberFloat(s.Store.GetSetting("traffic_threshold", "95"))
	byKey := map[string]*quotaPool{}
	byGroup := map[string]*quotaPool{}
	out := make([]*quotaPool, 0)
	for _, g := range groups {
		key := g.PoolID()
		p := byKey[key]
		if p == nil {
			p = &quotaPool{GroupKey: g.GroupKey, Max: g.MaxTraffic, Name: fallback(g.PoolAlias, fallback(g.Remark, g.RegionID)), Region: g.RegionID}
			byKey[key] = p
			out = append(out, p)
		} else {
			p.Region += " / " + g.RegionID
			if p.Max != g.MaxTraffic {
				p.Mixed = true
				p.Max = min(p.Max, g.MaxTraffic)
			}
		}
		p.Members = append(p.Members, g.GroupKey)
		byGroup[g.GroupKey] = p
		if c, ok := s.Store.GetSharedBillingCache(g.PoolID(), "cdt_traffic", month, 5*time.Minute); ok {
			p.Confirmed = true
			p.CDT = max(p.CDT, numberFloat(c["traffic"]))
			p.Available = true
		}
	}
	fixed := map[int64]bool{}
	seen := map[string]bool{}
	for _, a := range accounts {
		p := byGroup[a.GroupKey]
		if p == nil || a.CloudPresence == "missing" || a.InstanceID == "" {
			continue
		}
		identity := p.GroupKey + "|" + a.RegionID + "|" + a.InstanceID
		if s.Store.Fixed(a.ID) || seen[identity] {
			fixed[a.ID] = true
			continue
		}
		seen[identity] = true
		o := s.Store.Observation(a.ID)
		if strings.HasPrefix(o.Mode, "共享带宽") {
			p.SharedBandwidth = true
		}
		if now.Unix()-o.LastGood < 180 && a.InstanceStatus == "Running" {
			p.Rate += o.Rate
		}
		if a.TrafficBillingMonth == month || a.TrafficBillingMonth == "" {
			if a.TrafficAPIStatus == "fallback_cdt" {
				p.CDT = max(p.CDT, a.TrafficUsed)
				p.Available = true
			} else if a.TrafficAPIStatus == "ok" || (a.TrafficAPIStatus == "" && a.TrafficUsed > 0) {
				p.CMS += a.TrafficUsed
				p.Available = true
			}
		}
		if pr, ok := probes[a.ID]; ok && pr.Enabled && pr.Online && pr.BillingMonth == month && pr.LastReportAt > 0 && now.Unix()-pr.LastReportAt <= 300 && app.BillingNow(time.Unix(pr.LastReportAt, 0)).Format("2006-01") == month {
			apiAvail := (a.TrafficBillingMonth == month || a.TrafficBillingMonth == "") && (a.TrafficAPIStatus == "ok" || a.TrafficAPIStatus == "fallback_cdt")
			if worker.ProbeGuardValid(pr.EffectiveGB, max(p.CMS, p.CDT, a.TrafficUsed), p.Max, apiAvail) {
				p.Probe += pr.EffectiveGB
				p.Available = true
			}
		}
	}
	for _, p := range out {
		p.Used = max(p.CMS, p.CDT, p.Probe)
		p.Remaining = max(0, p.Max-p.Used)
		p.Percent = mapPercent(p.Used, p.Max)
		p.ThresholdGB = p.Max * limit / 100
		p.Headroom = max(0, p.ThresholdGB-p.Used)
		p.DailyBudget = p.Headroom / float64(days)
		if p.Confirmed && (p.Probe > 0 || p.CMS > 0) {
			delta := max(0, p.Used-p.CDT)
			p.Unposted = &delta
		}
		if p.Rate > 0 {
			eta := p.Headroom * 8 * 1073741824 / (p.Rate * 1e6 * 60)
			p.ETA = &eta
		}
	}
	// Compare consecutive daily CMS snapshots only. A missing day is unknown.
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	rows, err := s.Store.DB.Query("SELECT account_id,traffic,recorded_at FROM traffic_daily WHERE recorded_at>=? AND recorded_at<? ORDER BY recorded_at", midnight.AddDate(0, 0, -2).Unix(), midnight.AddDate(0, 0, 1).Unix())
	if err != nil {
		return out
	}
	defer rows.Close()
	samples := map[int64]map[int]float64{}
	for rows.Next() {
		var id, ts int64
		var v float64
		if rows.Scan(&id, &v, &ts) != nil {
			return out
		}
		slot := int(midnight.Unix()-ts) / 86400
		if samples[id] == nil {
			samples[id] = map[int]float64{}
		}
		samples[id][slot] = v
	}
	if rows.Err() != nil {
		return out
	}
	for i := 0; i < 2; i++ {
		sums := map[*quotaPool]float64{}
		incomplete := map[*quotaPool]bool{}
		for _, a := range accounts {
			p := byGroup[a.GroupKey]
			if p == nil || a.CloudPresence == "missing" || a.InstanceID == "" {
				continue
			}
			if fixed[a.ID] {
				continue
			}
			cur, ok := samples[a.ID][i]
			prev, prior := samples[a.ID][i+1]
			if midnight.AddDate(0, 0, -i).Day() == 1 {
				prior = true
				prev = 0
			}
			if !ok || !prior || cur < prev || a.TrafficAPIStatus == "fallback_cdt" {
				incomplete[p] = true
				continue
			}
			sums[p] += cur - prev
		}
		for p, v := range sums {
			if !incomplete[p] {
				if i == 0 {
					p.Today = &v
				} else {
					p.Yesterday = &v
				}
			}
		}
	}
	return out
}

func (s *Server) discoverRegions(w http.ResponseWriter, r *http.Request, data map[string]any) {
	a := app.Account{AccessKeyID: stringValue(data["AccessKeyId"]), AccessKeySecret: stringValue(data["AccessKeySecret"]), RegionID: fallback(stringValue(data["regionId"]), "cn-hangzhou")}
	if a.AccessKeySecret == "********" {
		groups, err := s.Store.LoadGroups()
		if err != nil {
			s.error(w, 500, "账号读取失败")
			return
		}
		for _, g := range groups {
			if g.GroupKey == stringValue(data["groupKey"]) && g.AccessKeyID == a.AccessKeyID {
				a.AccessKeySecret = g.AccessKeySecret
				break
			}
		}
	}
	if a.AccessKeyID == "" || a.AccessKeySecret == "" || a.AccessKeySecret == "********" || strings.Trim(a.RegionID, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		s.error(w, 400, "请检查凭据与地域")
		return
	}
	c := s.clientForAccount(a)
	if c == nil {
		s.cloudUnavailable(w)
		return
	}
	regions, err := c.DescribeRegions(r.Context())
	if err != nil {
		s.error(w, 400, "地域查询失败，请核对账号和查询权限")
		return
	}
	list := []map[string]any{}
	for _, v := range regions {
		if id := stringValue(v["RegionId"]); id != "" {
			list = append(list, map[string]any{"id": id, "name": fallback(stringValue(v["LocalName"]), id), "quota": app.DefaultLimit(id)})
		}
	}
	if len(list) == 0 {
		s.error(w, 400, "未返回可用地域")
		return
	}
	s.json(w, 200, map[string]any{"data": list})
}
func (s *Server) simulate(w http.ResponseWriter, data map[string]any) {
	groups, err := s.Store.LoadGroups()
	if err != nil {
		s.error(w, 500, "账号读取失败")
		return
	}
	accounts, err := s.Store.LoadAccounts(false)
	if err != nil {
		s.error(w, 500, "实例读取失败")
		return
	}
	key := ""
	for _, g := range groups {
		if g.GroupKey == stringValue(data["groupKey"]) {
			key = g.PoolID()
		}
	}
	used, ok := data["used"].(float64)
	if !ok || used < 0 || key == "" {
		s.error(w, 400, "请选择流量池并填写有效用量")
		return
	}
	limit := numberFloat(s.Store.GetSetting("traffic_threshold", "95"))
	levels, _ := worker.WarningLevels(s.Store.GetSetting("traffic_warnings", ""), limit)
	policy := s.Store.GetSetting("threshold_action", "stop_and_notify")
	result := []map[string]any{}
	for _, g := range groups {
		if g.PoolID() != key {
			continue
		}
		quota := s.Store.PoolLimit(app.Account{GroupKey: g.GroupKey, MaxTraffic: g.MaxTraffic})
		pct := mapPercent(used, quota)
		for _, a := range accounts {
			if a.GroupKey != g.GroupKey || a.InstanceID == "" {
				continue
			}
			action := "无需操作"
			for _, n := range levels {
				if pct >= float64(n) {
					action = fmt.Sprintf("发送 %d%% 预警（同一流量池每月一次）", n)
				}
			}
			if quota > 0 && used >= quota*limit/100 {
				switch {
				case s.Store.Paused(a.ID, time.Now()) || s.Store.Fixed(a.ID):
					action = "维护或固定带宽，跳过"
				case a.CloudPresence == "missing":
					action = "云端缺失，跳过"
				case policy == "notify_only":
					action = "仅告警"
				case a.SoftBreakerState != "":
					action = "已断网保护"
				case policy == "unbind_eip_and_notify" && a.PublicIPMode == "eip" && a.EIPAllocationID != "":
					action = "解绑 EIP 并通知"
				case policy == "block_sg_and_notify":
					action = "验证安全组独占后拦截出站并通知，无法确认则中止"
				case a.InstanceStatus != "Running":
					action = "非运行中，无需停机"
				default:
					action = "停机并通知"
				}
			}
			result = append(result, map[string]any{"instance": fallback(a.InstanceName, a.InstanceID), "id": a.InstanceID, "action": action, "percent": pct})
		}
	}
	s.json(w, 200, map[string]any{"data": result, "threshold": limit})
}
func (s *Server) recentTasks(w http.ResponseWriter) {
	rows, err := s.Store.DB.Query("SELECT task_id,instance_id,instance_type,region_id,status,step,updated_at FROM ecs_create_tasks ORDER BY updated_at DESC LIMIT 30")
	if err != nil {
		s.error(w, 500, "读取任务失败")
		return
	}
	defer rows.Close()
	list := []map[string]any{}
	for rows.Next() {
		var task, id, kind, region, status, step string
		var ts int64
		if rows.Scan(&task, &id, &kind, &region, &status, &step, &ts) != nil {
			s.error(w, 500, "读取任务失败")
			return
		}
		list = append(list, map[string]any{"taskId": task, "instanceId": id, "instanceType": kind, "regionId": region, "status": status, "step": step, "updatedAt": ts})
	}
	if rows.Err() != nil {
		s.error(w, 500, "读取任务失败")
		return
	}
	s.json(w, 200, map[string]any{"data": list})
}
