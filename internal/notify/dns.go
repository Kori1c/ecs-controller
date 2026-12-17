package notify

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/libdns/alidns"
	"github.com/libdns/huaweicloud"
	"github.com/libdns/libdns"
	"github.com/libdns/tencentcloud"
)

type dnsAPI interface {
	libdns.RecordGetter
	libdns.RecordAppender
	libdns.RecordDeleter
}

// SyncA manages only the selected hostname's A set. Preserve TXT, AAAA and other hosts.
func SyncA(ctx context.Context, provider, id, secret, zoneID, zone, host string, ips []string, proxied bool) error {
	if secret == "" || zone == "" || (host != zone && !strings.HasSuffix(host, "."+zone)) {
		return fmt.Errorf("请检查解析域名和凭据")
	}
	unique := []string{}
	for _, ip := range ips {
		addr, e := netip.ParseAddr(ip)
		if e != nil || !addr.Is4() || addr.IsPrivate() || !addr.IsGlobalUnicast() {
			return fmt.Errorf("解析目标必须是公网 IPv4")
		}
		if !slices.Contains(unique, ip) {
			unique = append(unique, ip)
		}
	}
	if provider == "" || provider == "cloudflare" {
		return CloudflareSyncMultiA(ctx, secret, zoneID, zone, host, unique, proxied)
	}
	if id == "" {
		return fmt.Errorf("缺少 DNS 服务商账号")
	}
	var client dnsAPI
	switch provider {
	case "alidns":
		client = &alidns.Provider{CredentialInfo: alidns.CredentialInfo{AccessKeyID: id, AccessKeySecret: secret}}
	case "dnspod":
		client = &tencentcloud.Provider{SecretId: id, SecretKey: secret}
	case "huawei":
		return syncHuawei(ctx, huaweicloud.NewClient(id, secret, ""), zone, host, unique)
	default:
		return fmt.Errorf("不支持该解析服务商")
	}
	sub := strings.TrimSuffix(host, "."+zone)
	if host == zone {
		sub = "@"
	}
	return syncRecords(ctx, client, zone+".", sub, unique)
}

func syncRecords(ctx context.Context, c dnsAPI, zone, sub string, ips []string) error {
	current, err := c.GetRecords(ctx, zone)
	if err != nil {
		return fmt.Errorf("DNS 查询失败，请检查域名和权限")
	}
	present := map[string]bool{}
	var add, remove []libdns.Record
	for _, rec := range current {
		rr := rec.RR()
		if rr.Type != "A" || !strings.EqualFold(rr.Name, sub) {
			continue
		}
		if slices.Contains(ips, rr.Data) {
			present[rr.Data] = true
		} else {
			remove = append(remove, rec)
		}
	}
	for _, v := range ips {
		if !present[v] {
			add = append(add, libdns.RR{Type: "A", Name: sub, TTL: 600 * time.Second, Data: v})
		}
	}
	if len(add) > 0 {
		if items, err := c.AppendRecords(ctx, zone, add); err != nil || len(items) != len(add) {
			return fmt.Errorf("添加解析未成功，已保留旧地址")
		}
	}
	if len(remove) > 0 {
		if items, err := c.DeleteRecords(ctx, zone, remove); err != nil || len(items) != len(remove) {
			return fmt.Errorf("清理旧解析失败，请检查记录")
		}
	}
	return nil
}

type hwDNS interface {
	GetRecords(context.Context, string) ([]huaweicloud.RecordSet, error)
	AppendRecord(context.Context, string, huaweicloud.RecordSet) (*huaweicloud.RecordSet, error)
	UpdateRecord(context.Context, string, huaweicloud.RecordSet) (*huaweicloud.RecordSet, error)
	DeleteRecord(context.Context, string, string) (*huaweicloud.RecordSet, error)
}

func syncHuawei(ctx context.Context, c hwDNS, zone, host string, ips []string) error {
	records, err := c.GetRecords(ctx, zone)
	if err != nil {
		return fmt.Errorf("华为云查询失败，请检查域名和权限")
	}
	item := huaweicloud.RecordSet{Name: host + ".", Type: "A", Ttl: 300, Records: ips}
	for _, r := range records {
		if r.Type != "A" || !strings.EqualFold(strings.TrimSuffix(r.Name, "."), host) {
			continue
		}
		if item.Id != "" || r.Id == "" {
			return fmt.Errorf("该主机的解析记录不唯一")
		}
		item.Id = r.Id
		if slices.Equal(r.Records, ips) {
			return nil
		}
	}
	switch {
	case item.Id != "" && len(ips) == 0:
		_, err = c.DeleteRecord(ctx, zone, item.Id)
	case item.Id != "":
		_, err = c.UpdateRecord(ctx, zone, item)
	case len(ips) > 0:
		_, err = c.AppendRecord(ctx, zone, item)
	}
	if err != nil {
		return fmt.Errorf("华为云解析变更失败，请核对记录与权限")
	}
	return nil
}
