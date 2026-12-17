package worker

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/notify"
)

var ddnsSlugPattern = regexp.MustCompile(`[^a-z0-9]+`)

func (w *Worker) SyncDDNSForAccount(ctx context.Context, account app.Account) {
	_ = w.syncDDNSAccount(ctx, account)
	_ = w.SyncBoundDNSForAccount(ctx, account, true, false)
}

func (w *Worker) syncDDNSAccount(ctx context.Context, account app.Account) error {
	if w.Store != nil && w.Store.AccountHasCriticalEIPSwitch(account.ID) {
		return nil
	}
	return w.syncDDNSAccountForce(ctx, account)
}

func (w *Worker) syncDDNSAccountForce(ctx context.Context, account app.Account) error {
	if w.passive(account.ID, time.Now()) || !w.ddnsEnabled() || account.InstanceID == "" || account.CloudPresence == "missing" {
		return nil
	}
	address := account.PublicIP
	if account.PublicIPMode == "eip" && account.EIPAddress != "" {
		address = account.EIPAddress
	}
	if address == "" {
		return nil
	}
	accounts, _ := w.Store.LoadAccounts(false)
	name := w.ddnsRecordName(account, accounts)
	err := w.syncDNS(ctx, name, []string{address}, w.Store.GetSetting("ddns_cf_proxied", "0") == "1")
	if err != nil {
		w.Store.AddLog("warning", "DDNS 同步失败: "+err.Error())
		return err
	}
	w.Store.AddLog("info", fmt.Sprintf("DDNS 已同步 [%s] %s -> %s", accountLabel(account), name, address))
	return nil
}

func (w *Worker) deleteDDNSAccount(ctx context.Context, account app.Account, before []app.Account) error {
	if !w.ddnsEnabled() || account.InstanceID == "" {
		return nil
	}
	name := w.ddnsRecordName(account, before)
	if err := w.syncDNS(ctx, name, nil, false); err != nil {
		w.Store.AddLog("warning", "DDNS 清理失败: "+err.Error())
		return err
	}
	w.Store.AddLog("info", "DDNS 已删除: "+name)
	return nil
}

func ddnsPayloadAccount(account app.Account) map[string]any {
	return map[string]any{"GroupKey": account.GroupKey, "AccessKeyID": account.AccessKeyID, "RegionID": account.RegionID, "InstanceID": account.InstanceID, "Remark": account.Remark, "InstanceName": account.InstanceName}
}

func ddnsPayloadAccounts(accounts []app.Account) []map[string]any {
	result := make([]map[string]any, 0, len(accounts))
	for _, account := range accounts {
		result = append(result, ddnsPayloadAccount(account))
	}
	return result
}

func (w *Worker) syncAllDDNS(ctx context.Context) {
	if w.ddnsProviderReady() {
		_, _ = w.SyncAllDNSRecords(ctx, false)
	}
	if !w.ddnsEnabled() {
		return
	}
	accounts, _ := w.Store.LoadAccounts(false)
	for _, account := range accounts {
		_ = w.syncDDNSAccount(ctx, account)
	}
}

func (w *Worker) ddnsEnabled() bool {
	return w.Store.GetSetting("ddns_enabled", "0") == "1" && w.Store.GetSetting("ddns_domain", "") != ""
}

func (w *Worker) ddnsProviderReady() bool {
	if w.Store == nil {
		return false
	}
	cfg := w.Store.Settings()
	if normalizeDDNSDomain(cfg["ddns_domain"]) == "" {
		return false
	}
	provider := cfg["ddns_provider"]
	if provider == "" || provider == "cloudflare" {
		tok, _ := w.Store.OpenSecret(cfg["ddns_cf_token"])
		return strings.TrimSpace(tok) != ""
	}
	sec, _ := w.Store.OpenSecret(cfg["ddns_secret_"+provider])
	return strings.TrimSpace(cfg["ddns_id_"+provider]) != "" && strings.TrimSpace(sec) != ""
}

func effectiveAccountIP(a app.Account) string {
	if a.PublicIPMode == "eip" && strings.TrimSpace(a.EIPAddress) != "" {
		return strings.TrimSpace(a.EIPAddress)
	}
	return strings.TrimSpace(a.PublicIP)
}

// SyncBoundDNSForAccount synchronizes all explicit dns_records bound directly to account,
// plus any enabled group records where account is currently the ActiveAccountID.
func (w *Worker) SyncBoundDNSForAccount(ctx context.Context, account app.Account, verify, allowDuringEIPSwitch bool) error {
	if w.Store == nil || !w.ddnsProviderReady() {
		return nil
	}
	if !allowDuringEIPSwitch && w.Store.AccountHasCriticalEIPSwitch(account.ID) {
		return nil
	}
	records, err := w.Store.ListDNSRecords()
	if err != nil || len(records) == 0 {
		return err
	}
	groups, _ := w.Store.ListRotationGroups()
	activeGroupIDs := map[int64]app.RotationGroup{}
	for _, g := range groups {
		if g.Enabled && g.ActiveAccountID == account.ID {
			activeGroupIDs[g.ID] = g
		}
	}
	var firstErr error
	for _, rec := range records {
		match := rec.TargetKind == "account" && rec.TargetID == account.ID
		if !match && rec.TargetKind == "group" {
			if _, ok := activeGroupIDs[rec.TargetID]; ok {
				match = true
			}
		}
		if !match {
			continue
		}
		if err := w.syncSingleDNSRecord(ctx, rec, verify, allowDuringEIPSwitch); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// SyncBoundDNSForGroup synchronizes both rg.DomainRecord (if set) and all explicit dns_records bound to rg.ID.
func (w *Worker) SyncBoundDNSForGroup(ctx context.Context, rg app.RotationGroup, ips []string, verify bool) error {
	var firstErr error
	if strings.TrimSpace(rg.DomainRecord) != "" && w.ddnsEnabled() {
		if err := w.syncDNS(ctx, rg.DomainRecord, ips, rg.DNSProxied); err != nil {
			firstErr = err
		}
	}
	if w.Store == nil || !w.ddnsProviderReady() {
		return firstErr
	}
	recs, err := w.Store.ListDNSRecordsForTarget("group", rg.ID)
	if err != nil || len(recs) == 0 {
		return firstErr
	}
	// Never wipe explicit bound records to empty unless ips is non-empty!
	if len(ips) == 0 {
		now := time.Now().Unix()
		for _, r := range recs {
			_ = w.Store.UpdateDNSRecordSync(r.ID, "", "held", "目标暂无可用 IP，保留原解析记录", now, false)
		}
		return firstErr
	}
	now := time.Now().Unix()
	joined := strings.Join(ips, ",")
	for _, r := range recs {
		if !verify && r.LastStatus == "ok" && r.LastIP == joined {
			continue
		}
		changed := r.LastIP != joined
		if err := w.syncDNS(ctx, r.Record, ips, r.Proxied); err != nil {
			_ = w.Store.UpdateDNSRecordSync(r.ID, "", "error", err.Error(), now, true)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		_ = w.Store.UpdateDNSRecordSync(r.ID, joined, "ok", "", now, changed || r.LastAt == 0)
	}
	return firstErr
}

func (w *Worker) SyncDNSRecordByID(ctx context.Context, id int64, verify bool) (*app.DNSRecord, error) {
	if w.Store == nil {
		return nil, fmt.Errorf("存储未初始化")
	}
	if !w.ddnsProviderReady() {
		return nil, fmt.Errorf("请先在「系统设置 -> 域名解析」中配置根域名与 DNS 服务商凭据")
	}
	rec, err := w.Store.GetDNSRecord(id)
	if err != nil || rec == nil {
		return nil, fmt.Errorf("域名记录不存在")
	}
	if err := w.syncSingleDNSRecord(ctx, *rec, verify, false); err != nil {
		updated, _ := w.Store.GetDNSRecord(id)
		return updated, err
	}
	return w.Store.GetDNSRecord(id)
}

func (w *Worker) SyncAllDNSRecords(ctx context.Context, verify bool) (int, error) {
	if w.Store == nil {
		return 0, fmt.Errorf("存储未初始化")
	}
	if !w.ddnsProviderReady() {
		return 0, fmt.Errorf("请先在「系统设置 -> 域名解析」中配置根域名与 DNS 服务商凭据")
	}
	records, err := w.Store.ListDNSRecords()
	if err != nil {
		return 0, err
	}
	synced := 0
	var firstErr error
	for _, r := range records {
		if r.TargetKind == "" || r.TargetID <= 0 {
			continue
		}
		if err := w.syncSingleDNSRecord(ctx, r, verify, false); err != nil {
			if firstErr == nil {
				firstErr = err
			}
		} else {
			synced++
		}
	}
	return synced, firstErr
}

func (w *Worker) syncSingleDNSRecord(ctx context.Context, rec app.DNSRecord, verify, allowDuringEIPSwitch bool) error {
	now := time.Now().Unix()
	if rec.TargetKind == "" || rec.TargetID <= 0 {
		_ = w.Store.UpdateDNSRecordSync(rec.ID, "", "unbound", "", now, false)
		return nil
	}
	if w.DryRun() {
		_ = w.Store.UpdateDNSRecordSync(rec.ID, "", "held", "模拟演练模式，未写入服务商", now, false)
		return nil
	}

	var ips []string
	switch rec.TargetKind {
	case "account":
		if !allowDuringEIPSwitch && w.Store.AccountHasCriticalEIPSwitch(rec.TargetID) {
			_ = w.Store.UpdateDNSRecordSync(rec.ID, "", "held", "目标实例正在更换 EIP，暂缓解析巡检", now, false)
			return nil
		}
		acc, err := w.Store.Account(rec.TargetID, false)
		if err != nil || acc == nil {
			_ = w.Store.UpdateDNSRecordSync(rec.ID, "", "held", "绑定的实例不存在", now, false)
			return nil
		}
		ip := effectiveAccountIP(*acc)
		// Never overwrite DNS with empty IP when instance is Stopped or lacks IP!
		if ip == "" {
			_ = w.Store.UpdateDNSRecordSync(rec.ID, "", "held", "实例暂无公网 IP（可能已停机），保留原解析", now, false)
			return nil
		}
		ips = []string{ip}

	case "group":
		rg, err := w.Store.GetRotationGroup(rec.TargetID)
		if err != nil || rg == nil {
			_ = w.Store.UpdateDNSRecordSync(rec.ID, "", "held", "绑定的编排组不存在", now, false)
			return nil
		}
		if w.Store.GetSetting(cutKey(rg.ID), "") != "" {
			_ = w.Store.UpdateDNSRecordSync(rec.ID, "", "held", "编排组正在缓冲交接中，暂缓覆盖", now, false)
			return nil
		}
		if rg.ActiveAccountID <= 0 {
			_ = w.Store.UpdateDNSRecordSync(rec.ID, "", "held", "编排组当前处于空档或无当班节点，保留原解析", now, false)
			return nil
		}
		if !allowDuringEIPSwitch && w.Store.AccountHasCriticalEIPSwitch(rg.ActiveAccountID) {
			_ = w.Store.UpdateDNSRecordSync(rec.ID, "", "held", "当班实例正在更换 EIP，暂缓覆盖", now, false)
			return nil
		}
		acc, err := w.Store.Account(rg.ActiveAccountID, false)
		if err != nil || acc == nil {
			_ = w.Store.UpdateDNSRecordSync(rec.ID, "", "held", "当班实例未就绪", now, false)
			return nil
		}
		ip := effectiveAccountIP(*acc)
		if ip == "" {
			_ = w.Store.UpdateDNSRecordSync(rec.ID, "", "held", "当班实例暂无公网 IP，保留原解析", now, false)
			return nil
		}
		ips = []string{ip}
		if rg.DNSMode == "round_robin" {
			accounts, _ := w.Store.LoadAccounts(false)
			accMap := map[int64]app.Account{}
			for _, item := range accounts {
				accMap[item.ID] = item
			}
			for _, m := range rg.Members {
				if m.Disabled || m.AccountID == rg.ActiveAccountID {
					continue
				}
				if peer, ok := accMap[m.AccountID]; ok && peer.InstanceStatus == "Running" {
					if peerIP := effectiveAccountIP(peer); peerIP != "" {
						ips = append(ips, peerIP)
					}
				}
			}
		}
	default:
		return fmt.Errorf("未知的绑定类型: %s", rec.TargetKind)
	}

	joined := strings.Join(ips, ",")
	if !verify && rec.LastStatus == "ok" && rec.LastIP == joined {
		return nil
	}
	changed := rec.LastIP != joined
	if err := w.syncDNS(ctx, rec.Record, ips, rec.Proxied); err != nil {
		_ = w.Store.UpdateDNSRecordSync(rec.ID, "", "error", err.Error(), now, true)
		return err
	}
	_ = w.Store.UpdateDNSRecordSync(rec.ID, joined, "ok", "", now, changed || rec.LastAt == 0)
	if changed {
		w.Store.AddLog("info", fmt.Sprintf("DNS 记录已同步：%s -> %s", rec.Record, joined))
	}
	return nil
}

func (w *Worker) ddnsRecordName(account app.Account, accounts []app.Account) string {
	domain := normalizeDDNSDomain(w.Store.GetSetting("ddns_domain", ""))
	groupKey := account.GroupKey
	if groupKey == "" {
		groupKey = account.AccessKeyID + "|" + account.RegionID
	}
	count := 0
	for _, item := range accounts {
		key := item.GroupKey
		if key == "" {
			key = item.AccessKeyID + "|" + item.RegionID
		}
		if key == groupKey && item.InstanceID != "" && item.CloudPresence != "missing" {
			count++
		}
	}
	base := ""
	if groups, err := w.Store.LoadGroups(); err == nil {
		for _, group := range groups {
			if group.GroupKey == groupKey {
				base = group.Remark
				break
			}
		}
	}
	if base == "" {
		base = account.Remark
	}
	if base == "" {
		base = account.InstanceName
	}
	if base == "" {
		base = strings.TrimPrefix(account.InstanceID, "i-")
	}
	base = slugDDNS(base)
	if base == "" {
		base = shortHash(account.InstanceID)
	}
	if count > 1 {
		suffix := slugDDNS(account.InstanceName)
		if suffix == "" {
			suffix = slugDDNS(strings.TrimPrefix(account.InstanceID, "i-"))
		}
		if suffix != "" && suffix != base {
			base += "-" + suffix
		}
	}
	if domain == "" {
		return base
	}
	return base + "." + domain
}

func normalizeDDNSDomain(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.TrimPrefix(strings.TrimPrefix(value, "https://"), "http://")
	if index := strings.IndexByte(value, '/'); index >= 0 {
		value = value[:index]
	}
	return strings.Trim(value, ".")
}

func slugDDNS(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = ddnsSlugPattern.ReplaceAllString(value, "-")
	return strings.Trim(strings.TrimSpace(value), "-")
}

func shortHash(value string) string {
	hash := sha1.Sum([]byte(value))
	return hex.EncodeToString(hash[:])[:8]
}

func (w *Worker) syncDNS(ctx context.Context, name string, ips []string, proxy bool) error {
	cfg := w.Store.Settings()
	root := normalizeDDNSDomain(cfg["ddns_domain"])
	name = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	if name == "@" && root != "" {
		name = root
	} else if !strings.Contains(name, ".") {
		name += "." + root
	}
	if root == "" || (name != root && !strings.HasSuffix(name, "."+root)) {
		return fmt.Errorf("仅支持根域名 (%s) 下的记录", root)
	}
	if w.SyncDNSFunc != nil {
		return w.SyncDNSFunc(ctx, name, ips, proxy)
	}
	provider := cfg["ddns_provider"]
	key := "ddns_secret_" + provider
	if provider == "" || provider == "cloudflare" {
		key = "ddns_cf_token"
	}
	secret, err := w.Store.OpenSecret(cfg[key])
	if err != nil {
		return err
	}
	c, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	return notify.SyncA(c, provider, cfg["ddns_id_"+provider], secret, cfg["ddns_cf_zone_id"], root, name, ips, proxy)
}
