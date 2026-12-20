package worker

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/notify"
)

var ddnsSlugPattern = regexp.MustCompile(`[^a-z0-9]+`)

func (w *Worker) ddnsConfig() notify.DNSConfig {
	open := func(key string) string {
		plain, err := w.Store.OpenSecret(w.Store.GetSetting(key, ""))
		if err != nil {
			return ""
		}
		return plain
	}
	provider := strings.ToLower(strings.TrimSpace(w.Store.GetSetting("ddns_provider", "cloudflare")))
	if provider == "" {
		provider = "cloudflare"
	}
	secret := open("ddns_secret")
	if provider == "cloudflare" {
		secret = open("ddns_cf_token")
	}
	return notify.DNSConfig{
		Provider: provider,
		Domain:   normalizeDDNSDomain(w.Store.GetSetting("ddns_domain", "")),
		AccessID: strings.TrimSpace(w.Store.GetSetting("ddns_access_id", "")),
		Secret:   strings.TrimSpace(secret),
		ZoneID:   strings.TrimSpace(w.Store.GetSetting("ddns_cf_zone_id", "")),
		Proxied:  w.Store.GetSetting("ddns_cf_proxied", "0") == "1",
	}
}

func (w *Worker) syncDDNSAccount(ctx context.Context, account app.Account) {
	if account.InstanceID == "" || account.CloudPresence == "missing" {
		return
	}
	// Never overwrite live DNS records when the instance is stopped or stopping,
	// or before a valid public IPv4 is assigned.
	if account.InstanceStatus == "Stopped" || account.InstanceStatus == "Stopping" || account.SoftFuseState == "eip" {
		return
	}
	address := account.PublicIP
	if account.PublicIPMode == "eip" && account.EIPAddress != "" {
		address = account.EIPAddress
	}
	if err := notify.ValidatePublicIPv4(address); err != nil {
		return
	}
	cfg := w.ddnsConfig()
	if cfg.Secret == "" || cfg.Domain == "" {
		return
	}

	bindings, err := w.Store.ListDNSBindingsByAccount(account.ID)
	hasExplicit := err == nil && len(bindings) > 0
	if hasExplicit {
		for _, binding := range bindings {
			if !binding.Enabled {
				continue
			}
			bCfg := cfg
			bCfg.Proxied = binding.Proxied
			syncErr := notify.SyncARecord(ctx, bCfg, binding.Hostname, address)
			if syncErr != nil {
				_ = w.Store.UpdateDNSBindingSync(binding.ID, "", syncErr.Error())
				w.Store.AddLog("warning", fmt.Sprintf("DNS 绑定同步失败 [%s -> %s]: %v", accountLabel(account), binding.Hostname, syncErr))
			} else {
				_ = w.Store.UpdateDNSBindingSync(binding.ID, address, "")
				w.Store.AddLog("info", fmt.Sprintf("DNS 绑定已同步 [%s] %s -> %s", accountLabel(account), binding.Hostname, address))
			}
		}
	}

	if !w.ddnsEnabled() {
		return
	}
	accounts, _ := w.Store.LoadAccounts(false)
	name := w.ddnsRecordName(account, accounts)
	if err := notify.SyncARecord(ctx, cfg, name, address); err != nil {
		w.Store.AddLog("warning", fmt.Sprintf("%s DDNS 同步失败: %v", cfg.Provider, err))
		return
	}
	w.Store.AddLog("info", fmt.Sprintf("DDNS 已同步 [%s] %s -> %s", accountLabel(account), name, address))
}

func (w *Worker) deleteDDNSAccount(ctx context.Context, account app.Account, before []app.Account) error {
	if !w.ddnsEnabled() || account.InstanceID == "" {
		return nil
	}
	cfg := w.ddnsConfig()
	if cfg.Provider != "cloudflare" {
		return nil
	}
	name := w.ddnsRecordName(account, before)
	if err := notify.CloudflareDeleteRecord(ctx, cfg.Secret, cfg.ZoneID, cfg.Domain, name); err != nil {
		w.Store.AddLog("warning", "Cloudflare DDNS 清理失败: "+err.Error())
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
	accounts, _ := w.Store.LoadAccounts(false)
	for _, account := range accounts {
		w.syncDDNSAccount(ctx, account)
	}
}

func (w *Worker) ddnsEnabled() bool {
	if w.Store.GetSetting("ddns_enabled", "0") != "1" || normalizeDDNSDomain(w.Store.GetSetting("ddns_domain", "")) == "" {
		return false
	}
	provider := strings.ToLower(strings.TrimSpace(w.Store.GetSetting("ddns_provider", "cloudflare")))
	switch provider {
	case "", "cloudflare", "alidns", "dnspod", "huawei":
		return true
	default:
		return false
	}
}

func (w *Worker) hasEnabledDNSBindings() bool {
	bindings, err := w.Store.ListDNSBindings()
	if err != nil {
		return false
	}
	for _, b := range bindings {
		if b.Enabled {
			return true
		}
	}
	return false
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
