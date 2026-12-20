package server

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/notify"
)

func (s *Server) inspectEIP(w http.ResponseWriter, data map[string]any) {
	id := int64(number(data["accountId"], 0))
	a, err := s.Store.Account(id, false)
	if err != nil {
		s.error(w, 404, "实例不存在")
		return
	}
	if a.PublicIPMode != "eip" || !a.EIPManaged || a.EIPAllocationID == "" {
		s.error(w, 400, "当前实例不是系统托管 EIP")
		return
	}
	client := s.Cloud
	if s.CloudFactory != nil {
		client = s.CloudFactory(*a)
	}
	if client == nil {
		s.cloudUnavailable(w)
		return
	}
	var profile *app.EIPProfile
	if pClient, ok := client.(cloud.EIPProfileClient); ok {
		profile, err = pClient.InspectEIPProfile(rctx(), a.RegionID, a.EIPAllocationID)
		if err != nil {
			s.error(w, 400, "读取 EIP 配置失败: "+err.Error())
			return
		}
	} else {
		profile = &app.EIPProfile{
			AllocationID:       a.EIPAllocationID,
			IPAddress:          a.PublicIP,
			RegionID:           a.RegionID,
			InternetChargeType: "PayByTraffic",
			Bandwidth:          a.InternetBandwidth,
		}
	}
	pending, _ := s.Store.PendingEIPSwapByAccount(a.ID)
	s.json(w, 200, map[string]any{
		"success": true,
		"profile": profile,
		"pending": pending,
	})
}

func (s *Server) confirmEIPSwap(w http.ResponseWriter, data map[string]any) {
	swapID := int64(number(data["swapId"], 0))
	accountID := int64(number(data["accountId"], 0))
	var sw *app.EIPSwap
	var err error
	if swapID > 0 {
		sw, err = s.Store.GetEIPSwap(swapID)
	} else if accountID > 0 {
		sw, err = s.Store.PendingEIPSwapByAccount(accountID)
	}
	if err != nil || sw == nil || sw.Status != "pending_confirm" {
		s.error(w, 404, "没有待确认的换 IP 记录")
		return
	}
	a, err := s.Store.Account(sw.AccountID, false)
	if err != nil {
		s.error(w, 404, "实例不存在")
		return
	}
	client := s.Cloud
	if s.CloudFactory != nil {
		client = s.CloudFactory(*a)
	}
	if client == nil {
		s.cloudUnavailable(w)
		return
	}
	if sw.BandwidthPackageID != "" {
		if pClient, ok := client.(cloud.EIPProfileClient); ok {
			if remErr := pClient.RemoveCommonBandwidthPackageIP(rctx(), sw.RegionID, sw.BandwidthPackageID, sw.OldAllocationID); remErr != nil && !cloud.IsNotFound(remErr) {
				s.Store.AddLog("warning", "从共享带宽包移除旧 EIP 失败: "+remErr.Error())
			}
		}
	}
	if err := client.ReleaseEIP(rctx(), sw.RegionID, sw.OldAllocationID); err != nil && !cloud.IsNotFound(err) {
		s.error(w, 400, "释放旧 EIP 失败: "+err.Error())
		return
	}
	_ = s.Store.UpdateEIPSwapStatus(sw.ID, "completed")
	s.Store.AddLog("info", fmt.Sprintf("已确认释放旧 EIP %s（实例 %s）", fallback(sw.OldIP, sw.OldAllocationID), accountDisplay(*a)))
	s.json(w, 200, map[string]any{"success": true, "message": "旧 EIP 已确认释放"})
}

func (s *Server) rollbackEIPSwap(w http.ResponseWriter, data map[string]any) {
	swapID := int64(number(data["swapId"], 0))
	accountID := int64(number(data["accountId"], 0))
	var sw *app.EIPSwap
	var err error
	if swapID > 0 {
		sw, err = s.Store.GetEIPSwap(swapID)
	} else if accountID > 0 {
		sw, err = s.Store.PendingEIPSwapByAccount(accountID)
	}
	if err != nil || sw == nil || sw.Status != "pending_confirm" {
		s.error(w, 404, "没有可回退的换 IP 记录")
		return
	}
	a, err := s.Store.Account(sw.AccountID, false)
	if err != nil {
		s.error(w, 404, "实例不存在")
		return
	}
	client := s.Cloud
	if s.CloudFactory != nil {
		client = s.CloudFactory(*a)
	}
	if client == nil {
		s.cloudUnavailable(w)
		return
	}
	if err := client.UnassociateEIP(rctx(), sw.RegionID, sw.NewAllocationID); err != nil && !cloud.IsNotFound(err) {
		s.error(w, 400, "解绑新 EIP 失败: "+err.Error())
		return
	}
	if err := client.AssociateEIP(rctx(), sw.RegionID, sw.OldAllocationID, sw.InstanceID); err != nil {
		_ = client.AssociateEIP(rctx(), sw.RegionID, sw.NewAllocationID, sw.InstanceID)
		s.error(w, 400, "回退绑定旧 EIP 失败: "+err.Error())
		return
	}
	if sw.BandwidthPackageID != "" {
		if pClient, ok := client.(cloud.EIPProfileClient); ok {
			_ = pClient.RemoveCommonBandwidthPackageIP(rctx(), sw.RegionID, sw.BandwidthPackageID, sw.NewAllocationID)
		}
	}
	if err := client.ReleaseEIP(rctx(), sw.RegionID, sw.NewAllocationID); err != nil && !cloud.IsNotFound(err) {
		s.Store.AddLog("warning", "回退后释放新 EIP 失败: "+err.Error())
	}
	if err := s.Store.UpdateNetwork(a.ID, map[string]any{
		"eip_allocation_id": sw.OldAllocationID,
		"eip_address":       sw.OldIP,
		"public_ip":         sw.OldIP,
		"public_ip_mode":    "eip",
		"eip_managed":       true,
	}); err != nil {
		s.error(w, 500, "回退绑定已执行，但本地状态保存失败: "+err.Error())
		return
	}
	_ = s.Store.UpdateEIPSwapStatus(sw.ID, "rolled_back")
	if updated, loadErr := s.Store.Account(a.ID, false); loadErr == nil && updated != nil {
		s.syncAccountDNS(rctx(), *updated)
	}
	s.Store.AddLog("info", fmt.Sprintf("已无损回退公网 IP 至 %s（实例 %s）", sw.OldIP, accountDisplay(*a)))
	s.json(w, 200, map[string]any{
		"success": true,
		"message": "已回退至原 EIP " + sw.OldIP,
		"data": map[string]any{
			"publicIp":                sw.OldIP,
			"publicIpMode":            "eip",
			"eipAllocationId":         sw.OldAllocationID,
			"eipAddress":              sw.OldIP,
			"internetMaxBandwidthOut": a.InternetBandwidth,
		},
	})
}

func (s *Server) recoverSoftFuse(w http.ResponseWriter, data map[string]any) {
	id := int64(number(data["accountId"], 0))
	a, err := s.Store.Account(id, false)
	if err != nil {
		s.error(w, 404, "实例不存在")
		return
	}
	if a.SoftFuseState == "" {
		s.error(w, 400, "当前实例未处于软熔断状态")
		return
	}
	client := s.Cloud
	if s.CloudFactory != nil {
		client = s.CloudFactory(*a)
	}
	if client == nil {
		s.cloudUnavailable(w)
		return
	}
	restoredIP, summary, err := cloud.RestoreSoftFuse(rctx(), client, *a)
	if err != nil {
		s.error(w, 400, "解除软熔断失败: "+err.Error())
		return
	}
	if restoredIP != "" {
		_ = s.Store.UpdateNetwork(a.ID, map[string]any{"public_ip": restoredIP, "eip_address": restoredIP})
	}
	if err := s.Store.UpdateSoftFuse(a.ID, "", ""); err != nil {
		s.error(w, 500, "云端已解除熔断，但本地状态保存失败: "+err.Error())
		return
	}
	if updated, loadErr := s.Store.Account(a.ID, false); loadErr == nil && updated != nil {
		s.syncAccountDNS(rctx(), *updated)
	}
	s.Store.AddLog("info", fmt.Sprintf("已解除 %s 软熔断: %s", accountDisplay(*a), summary))
	s.dispatchEvent(rctx(), notify.Event{
		Title:     "已解除实例软熔断",
		Summary:   fmt.Sprintf("%s：%s", accountDisplay(*a), summary),
		AccountID: accountDisplay(*a),
		Text:      fmt.Sprintf("【ECS 控制台】已解除软熔断\n实例: %s\n结果: %s\n时间: %s", accountDisplay(*a), summary, time.Now().Format("2006-01-02 15:04:05")),
	})
	s.json(w, 200, map[string]any{"success": true, "message": summary, "publicIp": restoredIP})
}

func (s *Server) saveInstanceWindow(w http.ResponseWriter, data map[string]any) {
	id := int64(number(data["accountId"], 0))
	a, err := s.Store.Account(id, false)
	if err != nil {
		s.error(w, 404, "实例不存在")
		return
	}
	enabled := truthy(data["enabled"])
	dailyStart := strings.TrimSpace(stringValue(data["dailyStart"]))
	dailyEnd := strings.TrimSpace(stringValue(data["dailyEnd"]))
	monthDays := strings.TrimSpace(stringValue(data["monthDays"]))
	if enabled {
		if err := app.ValidateRunWindow(dailyStart, dailyEnd, monthDays); err != nil {
			s.error(w, 400, err.Error())
			return
		}
		if dailyStart == "" && dailyEnd == "" && monthDays == "" {
			s.error(w, 400, "请填写每日时间窗或每月运行日期")
			return
		}
	}
	if err := s.Store.UpdateInstanceWindow(a.ID, enabled, dailyStart, dailyEnd, monthDays); err != nil {
		s.error(w, 500, "保存单机运行时间窗失败: "+err.Error())
		return
	}
	s.json(w, 200, map[string]any{
		"success": true,
		"message": "运行时间窗已保存",
		"runWindow": map[string]any{
			"enabled":    enabled,
			"dailyStart": dailyStart,
			"dailyEnd":   dailyEnd,
			"monthDays":  monthDays,
		},
	})
}

func (s *Server) listDNSBindings(w http.ResponseWriter) {
	bindings, err := s.Store.ListDNSBindings()
	if err != nil {
		s.error(w, 500, "读取域名绑定失败: "+err.Error())
		return
	}
	s.json(w, 200, map[string]any{"success": true, "data": bindings})
}

func (s *Server) saveDNSBinding(w http.ResponseWriter, data map[string]any) {
	b := app.DNSBinding{
		ID:         int64(number(data["id"], 0)),
		AccountID:  int64(number(data["accountId"], 0)),
		Hostname:   strings.TrimSpace(stringValue(data["hostname"])),
		RecordType: fallback(stringValue(data["recordType"]), "A"),
		Proxied:    truthy(data["proxied"]),
		Enabled:    true,
	}
	if _, ok := data["enabled"]; ok {
		b.Enabled = truthy(data["enabled"])
	}
	if _, err := s.Store.Account(b.AccountID, false); err != nil {
		s.error(w, 404, "关联实例不存在")
		return
	}
	saved, err := s.Store.UpsertDNSBinding(b)
	if err != nil {
		s.error(w, 400, err.Error())
		return
	}
	s.json(w, 200, map[string]any{"success": true, "data": saved})
}

func (s *Server) deleteDNSBinding(w http.ResponseWriter, data map[string]any) {
	id := int64(number(data["id"], 0))
	if id <= 0 {
		s.error(w, 400, "无效的绑定 ID")
		return
	}
	if err := s.Store.DeleteDNSBinding(id); err != nil {
		s.error(w, 500, "删除域名绑定失败: "+err.Error())
		return
	}
	s.json(w, 200, map[string]any{"success": true})
}

func (s *Server) syncDNSBindings(w http.ResponseWriter, data map[string]any) {
	accountID := int64(number(data["accountId"], 0))
	cfg := s.dnsConfigFromSettings()
	if cfg.Secret == "" || cfg.Domain == "" {
		s.error(w, 400, "请先在 DDNS 配置中填写根域名与 DNS 凭据")
		return
	}
	bindings, err := s.Store.ListDNSBindings()
	if err != nil {
		s.error(w, 500, err.Error())
		return
	}
	synced := 0
	var errs []string
	for _, b := range bindings {
		if !b.Enabled || (accountID > 0 && b.AccountID != accountID) {
			continue
		}
		a, accErr := s.Store.Account(b.AccountID, false)
		if accErr != nil || a == nil {
			continue
		}
		if a.InstanceStatus == "Stopped" || a.InstanceStatus == "Stopping" || a.SoftFuseState == "eip" {
			errs = append(errs, b.Hostname+": 实例已停机或未联网，保留原解析未覆写")
			continue
		}
		ip := a.PublicIP
		if a.PublicIPMode == "eip" && a.EIPAddress != "" {
			ip = a.EIPAddress
		}
		if err := notify.ValidatePublicIPv4(ip); err != nil {
			errs = append(errs, b.Hostname+": 无有效公网 IP")
			continue
		}
		bCfg := cfg
		bCfg.Proxied = b.Proxied
		if syncErr := notify.SyncARecord(rctx(), bCfg, b.Hostname, ip); syncErr != nil {
			_ = s.Store.UpdateDNSBindingSync(b.ID, "", syncErr.Error())
			errs = append(errs, b.Hostname+": "+syncErr.Error())
		} else {
			_ = s.Store.UpdateDNSBindingSync(b.ID, ip, "")
			synced++
		}
	}
	if len(errs) > 0 && synced == 0 {
		s.error(w, 400, strings.Join(errs, "；"))
		return
	}
	msg := fmt.Sprintf("已同步 %d 条 DNS 绑定", synced)
	if len(errs) > 0 {
		msg += "（部分跳过：" + strings.Join(errs, "；") + "）"
	}
	s.json(w, 200, map[string]any{"success": true, "synced": synced, "warnings": errs, "message": msg})
}

func (s *Server) dnsConfigFromSettings() notify.DNSConfig {
	settings := s.Store.Settings()
	provider := strings.ToLower(strings.TrimSpace(fallback(settings["ddns_provider"], "cloudflare")))
	secret := ""
	if provider == "cloudflare" {
		secret, _ = s.Store.OpenSecret(settings["ddns_cf_token"])
	} else {
		secret, _ = s.Store.OpenSecret(settings["ddns_secret"])
	}
	return notify.DNSConfig{
		Provider: provider,
		Domain:   strings.Trim(strings.ToLower(strings.TrimSpace(settings["ddns_domain"])), "."),
		AccessID: strings.TrimSpace(settings["ddns_access_id"]),
		Secret:   strings.TrimSpace(secret),
		ZoneID:   strings.TrimSpace(settings["ddns_cf_zone_id"]),
		Proxied:  settings["ddns_cf_proxied"] == "1",
	}
}

func (s *Server) syncAccountDNS(ctx context.Context, a app.Account) {
	if a.InstanceStatus == "Stopped" || a.InstanceStatus == "Stopping" || a.SoftFuseState == "eip" {
		return
	}
	ip := a.PublicIP
	if a.PublicIPMode == "eip" && a.EIPAddress != "" {
		ip = a.EIPAddress
	}
	if notify.ValidatePublicIPv4(ip) != nil {
		return
	}
	cfg := s.dnsConfigFromSettings()
	if cfg.Secret == "" || cfg.Domain == "" {
		return
	}
	bindings, err := s.Store.ListDNSBindingsByAccount(a.ID)
	if err == nil {
		for _, b := range bindings {
			if !b.Enabled {
				continue
			}
			bCfg := cfg
			bCfg.Proxied = b.Proxied
			if syncErr := notify.SyncARecord(ctx, bCfg, b.Hostname, ip); syncErr != nil {
				_ = s.Store.UpdateDNSBindingSync(b.ID, "", syncErr.Error())
			} else {
				_ = s.Store.UpdateDNSBindingSync(b.ID, ip, "")
			}
		}
	}
	if s.Store.GetSetting("ddns_enabled", "0") == "1" {
		accounts, _ := s.Store.LoadAccounts(false)
		groups, _ := s.Store.LoadGroups()
		groupRemark := ""
		for _, g := range groups {
			if g.GroupKey == a.GroupKey {
				groupRemark = g.Remark
				break
			}
		}
		fqdn := notify.AutoDDNSRecordName(cfg.Domain, groupRemark, a, accounts)
		if syncErr := notify.SyncARecord(ctx, cfg, fqdn, ip); syncErr != nil {
			s.Store.AddLog("warning", "DDNS 同步失败: "+syncErr.Error())
		}
	}
}

func (s *Server) listAPIKeys(w http.ResponseWriter) {
	keys, err := s.Store.ListAPIKeys()
	if err != nil {
		s.error(w, 500, "读取 API Key 列表失败: "+err.Error())
		return
	}
	s.json(w, 200, map[string]any{"success": true, "data": keys})
}

func (s *Server) createAPIKey(w http.ResponseWriter, data map[string]any) {
	key, raw, err := s.Store.CreateAPIKey(stringValue(data["name"]), fallback(stringValue(data["scope"]), "readonly"))
	if err != nil {
		s.error(w, 400, err.Error())
		return
	}
	s.Store.AddLog("info", fmt.Sprintf("创建只读 API Key: %s (%s)", key.Name, key.KeyPrefix))
	s.json(w, 200, map[string]any{"success": true, "key": key, "token": raw})
}

func (s *Server) deleteAPIKey(w http.ResponseWriter, data map[string]any) {
	id := int64(number(data["id"], 0))
	if id <= 0 {
		s.error(w, 400, "无效的 Key ID")
		return
	}
	if err := s.Store.DeleteAPIKey(id); err != nil {
		s.error(w, 500, "删除 API Key 失败: "+err.Error())
		return
	}
	s.json(w, 200, map[string]any{"success": true})
}

func (s *Server) widgetSummary(w http.ResponseWriter, r *http.Request) {
	rawKey := strings.TrimSpace(r.Header.Get("X-API-Key"))
	if rawKey == "" {
		authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
		if strings.HasPrefix(strings.ToLower(authHeader), "bearer ") {
			rawKey = strings.TrimSpace(authHeader[7:])
		}
	}
	if _, ok := s.Store.VerifyAPIKey(rawKey); !ok {
		s.error(w, http.StatusUnauthorized, "API Key 无效或已吊销")
		return
	}
	includeIP := r.URL.Query().Get("include_ip") == "1"
	accounts, _ := s.Store.LoadAccounts(false)
	groups, _ := s.Store.LoadGroups()
	threshold := float64(numberString(s.Store.GetSetting("traffic_threshold", ""), 95))

	totalTraffic := 0.0
	totalQuota := 0.0
	running := 0
	stopped := 0
	instances := make([]map[string]any, 0, len(accounts))
	groupTotals := map[string]float64{}
	for _, g := range groups {
		groupTotals[g.GroupKey] = g.MaxTraffic
		totalQuota += g.MaxTraffic
	}
	for _, a := range accounts {
		if a.InstanceID == "" {
			continue
		}
		if a.InstanceStatus == "Running" {
			running++
		} else if a.InstanceStatus == "Stopped" {
			stopped++
		}
		totalTraffic += a.TrafficUsed
		pct := 0.0
		if a.MaxTraffic > 0 {
			pct = a.TrafficUsed / a.MaxTraffic * 100
		}
		item := map[string]any{
			"id":            a.ID,
			"name":          accountDisplay(a),
			"instanceId":    a.InstanceID,
			"regionId":      a.RegionID,
			"status":        a.InstanceStatus,
			"trafficUsed":   a.TrafficUsed,
			"maxTraffic":    a.MaxTraffic,
			"usagePercent":  pct,
			"softFuseState": a.SoftFuseState,
		}
		if includeIP {
			item["publicIp"] = a.PublicIP
		}
		instances = append(instances, item)
	}
	overallPercent := 0.0
	if totalQuota > 0 {
		overallPercent = totalTraffic / totalQuota * 100
	}
	s.json(w, http.StatusOK, map[string]any{
		"success":        true,
		"generatedAt":    time.Now().Unix(),
		"lastRun":        s.Store.LastRun(),
		"threshold":      threshold,
		"instanceCount":  len(instances),
		"runningCount":   running,
		"stoppedCount":   stopped,
		"accountGroups":  len(groups),
		"totalTrafficGb": totalTraffic,
		"totalQuotaGb":   totalQuota,
		"usagePercent":   overallPercent,
		"instances":      instances,
	})
}

func remoteBackupSettings(m map[string]string) map[string]any {
	lastAt, _ := strconv.ParseInt(m["remote_backup_last_at"], 10, 64)
	return map[string]any{
		"enabled":       settingBool(m["remote_backup_enabled"], false),
		"type":          fallback(m["remote_backup_type"], "webdav"),
		"interval_hours": numberString(m["remote_backup_interval_hours"], 24),
		"retain":        numberString(m["remote_backup_retain"], 7),
		"password":      masked(m["remote_backup_password"]),
		"webdav_url":    m["remote_backup_webdav_url"],
		"webdav_user":   m["remote_backup_webdav_user"],
		"webdav_pass":   masked(m["remote_backup_webdav_pass"]),
		"s3_endpoint":   m["remote_backup_s3_endpoint"],
		"s3_region":     fallback(m["remote_backup_s3_region"], "us-east-1"),
		"s3_bucket":     m["remote_backup_s3_bucket"],
		"s3_prefix":     m["remote_backup_prefix"],
		"s3_access_key": m["remote_backup_s3_access_key"],
		"s3_secret_key": masked(m["remote_backup_s3_secret_key"]),
		"last_at":       lastAt,
		"last_status":   m["remote_backup_last_status"],
		"last_error":    m["remote_backup_last_error"],
	}
}
