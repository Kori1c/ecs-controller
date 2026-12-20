package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
)

type DNSConfig struct {
	Provider string
	Domain   string
	AccessID string
	Secret   string
	ZoneID   string
	Proxied  bool
	// Optional base URL override for unit tests.
	Endpoint string
}

// ValidatePublicIPv4 ensures DDNS providers never receive an empty, private, or
// invalid IP address (preventing stopped instances from clearing live DNS).
func ValidatePublicIPv4(ip string) error {
	ip = strings.TrimSpace(ip)
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is4() || addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsMulticast() || !addr.IsGlobalUnicast() {
		return fmt.Errorf("解析目标必须是有效的公网 IPv4 地址")
	}
	return nil
}

// SplitHostname resolves hostname ("@", "hk", or "hk.example.com") against root
// domain ("example.com") into (fqdn, rr).
func SplitHostname(domain, hostname string) (fqdn, rr string, err error) {
	domain = normalizeDomain(domain)
	hostname = strings.ToLower(strings.Trim(strings.TrimSpace(hostname), "."))
	if hostname == "" {
		return "", "", fmt.Errorf("主机记录不能为空")
	}
	if domain == "" {
		if !strings.Contains(hostname, ".") || hostname == "@" {
			return "", "", fmt.Errorf("请先配置根域名或填写完整域名")
		}
		parts := strings.SplitN(hostname, ".", 2)
		return hostname, parts[0], nil
	}
	if hostname == "@" || hostname == domain {
		return domain, "@", nil
	}
	suffix := "." + domain
	if strings.HasSuffix(hostname, suffix) {
		sub := strings.TrimSuffix(hostname, suffix)
		if sub == "" {
			return domain, "@", nil
		}
		return hostname, sub, nil
	}
	return hostname + "." + domain, hostname, nil
}

// SyncARecord updates or creates an A record for hostname across Cloudflare,
// Aliyun DNS, DNSPod, or HuaweiCloud DNS using Go standard library signing.
func SyncARecord(ctx context.Context, cfg DNSConfig, hostname, ip string) error {
	if err := ValidatePublicIPv4(ip); err != nil {
		return err
	}
	fqdn, rr, err := SplitHostname(cfg.Domain, hostname)
	if err != nil {
		return err
	}
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if provider == "" {
		provider = "cloudflare"
	}
	switch provider {
	case "cloudflare":
		c := NewCloudflareClient(cfg.Secret, cfg.ZoneID, cfg.Domain)
		if cfg.Endpoint != "" {
			c.BaseURL = strings.TrimRight(cfg.Endpoint, "/")
		}
		return c.Update(ctx, fqdn, ip, cfg.Proxied)
	case "alidns":
		return syncAliDNS(ctx, cfg, rr, ip)
	case "dnspod":
		return syncDNSPod(ctx, cfg, rr, ip)
	case "huawei":
		return syncHuaweiDNS(ctx, cfg, fqdn, ip)
	default:
		return fmt.Errorf("不支持的 DNS 服务商: %s", cfg.Provider)
	}
}

func syncAliDNS(ctx context.Context, cfg DNSConfig, rr, ip string) error {
	domain := normalizeDomain(cfg.Domain)
	if cfg.AccessID == "" || cfg.Secret == "" || domain == "" {
		return fmt.Errorf("阿里云 DNS 需填写根域名、AccessKey ID 与 AccessKey Secret")
	}
	endpoint := cfg.Endpoint
	if endpoint == "" {
		endpoint = "https://alidns.aliyuncs.com/"
	}
	res, err := callAliDNSRPC(ctx, endpoint, cfg.AccessID, cfg.Secret, "DescribeDomainRecords", map[string]string{
		"DomainName": domain,
		"RRKeyWord":  rr,
		"Type":       "A",
		"PageSize":   "100",
	})
	if err != nil {
		return fmt.Errorf("阿里云 DNS 查询失败: %w", err)
	}
	var existingID, existingValue string
	if recordsWrap, ok := res["DomainRecords"].(map[string]any); ok {
		if list, ok := recordsWrap["Record"].([]any); ok {
			for _, item := range list {
				rec, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if strings.EqualFold(fmt.Sprint(rec["RR"]), rr) && strings.EqualFold(fmt.Sprint(rec["Type"]), "A") {
					existingID = fmt.Sprint(rec["RecordId"])
					existingValue = fmt.Sprint(rec["Value"])
					break
				}
			}
		}
	}
	if existingID != "" {
		if existingValue == ip {
			return nil
		}
		_, err = callAliDNSRPC(ctx, endpoint, cfg.AccessID, cfg.Secret, "UpdateDomainRecord", map[string]string{
			"RecordId": existingID,
			"RR":       rr,
			"Type":     "A",
			"Value":    ip,
		})
		if err != nil {
			return fmt.Errorf("阿里云 DNS 更新失败: %w", err)
		}
		return nil
	}
	_, err = callAliDNSRPC(ctx, endpoint, cfg.AccessID, cfg.Secret, "AddDomainRecord", map[string]string{
		"DomainName": domain,
		"RR":         rr,
		"Type":       "A",
		"Value":      ip,
	})
	if err != nil {
		return fmt.Errorf("阿里云 DNS 添加失败: %w", err)
	}
	return nil
}

func callAliDNSRPC(ctx context.Context, endpoint, accessID, secret, action string, params map[string]string) (map[string]any, error) {
	nonceBuf := make([]byte, 8)
	_, _ = rand.Read(nonceBuf)
	values := url.Values{}
	values.Set("AccessKeyId", accessID)
	values.Set("Action", action)
	values.Set("Format", "JSON")
	values.Set("SignatureMethod", "HMAC-SHA1")
	values.Set("SignatureNonce", hex.EncodeToString(nonceBuf))
	values.Set("SignatureVersion", "1.0")
	values.Set("Timestamp", time.Now().UTC().Format("2006-01-02T15:04:05Z"))
	values.Set("Version", "2015-01-09")
	for k, v := range params {
		if v != "" {
			values.Set(k, v)
		}
	}
	canonical := aliCanonicalQuery(values)
	toSign := "GET&%2F&" + aliPercentEncode(canonical)
	mac := hmac.New(sha1.New, []byte(secret+"&"))
	_, _ = mac.Write([]byte(toSign))
	values.Set("Signature", base64.StdEncoding.EncodeToString(mac.Sum(nil)))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(endpoint, "/")+"/?"+values.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("HTTP %d: %w", resp.StatusCode, err)
	}
	if resp.StatusCode >= 400 || fmt.Sprint(out["Code"]) != "<nil>" && fmt.Sprint(out["Code"]) != "" {
		return out, fmt.Errorf("%v: %v", out["Code"], out["Message"])
	}
	return out, nil
}

func aliCanonicalQuery(values url.Values) string {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, aliPercentEncode(k)+"="+aliPercentEncode(values.Get(k)))
	}
	return strings.Join(parts, "&")
}

func aliPercentEncode(value string) string {
	encoded := url.QueryEscape(value)
	encoded = strings.ReplaceAll(encoded, "+", "%20")
	encoded = strings.ReplaceAll(encoded, "*", "%2A")
	encoded = strings.ReplaceAll(encoded, "%7E", "~")
	return encoded
}

func syncDNSPod(ctx context.Context, cfg DNSConfig, rr, ip string) error {
	domain := normalizeDomain(cfg.Domain)
	if cfg.AccessID == "" || cfg.Secret == "" || domain == "" {
		return fmt.Errorf("DNSPod 需填写根域名、SecretId 与 SecretKey")
	}
	endpoint := cfg.Endpoint
	if endpoint == "" {
		endpoint = "https://dnspod.tencentcloudapi.com"
	}
	listResp, err := callTC3(ctx, endpoint, cfg.AccessID, cfg.Secret, "DescribeRecordList", map[string]any{
		"Domain":     domain,
		"Subdomain":  rr,
		"RecordType": "A",
	})
	if err != nil && !strings.Contains(err.Error(), "ResourceNotFound") {
		return fmt.Errorf("DNSPod 查询失败: %w", err)
	}
	var existingID uint64
	var existingValue string
	if respObj, ok := listResp["Response"].(map[string]any); ok {
		if recs, ok := respObj["RecordList"].([]any); ok {
			for _, item := range recs {
				rec, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if strings.EqualFold(fmt.Sprint(rec["Name"]), rr) && strings.EqualFold(fmt.Sprint(rec["Type"]), "A") {
					switch v := rec["RecordId"].(type) {
					case float64:
						existingID = uint64(v)
					case int64:
						existingID = uint64(v)
					default:
						existingID, _ = strconv.ParseUint(fmt.Sprint(v), 10, 64)
					}
					existingValue = fmt.Sprint(rec["Value"])
					break
				}
			}
		}
	}
	if existingID > 0 {
		if existingValue == ip {
			return nil
		}
		_, err = callTC3(ctx, endpoint, cfg.AccessID, cfg.Secret, "ModifyRecord", map[string]any{
			"Domain":     domain,
			"RecordId":   existingID,
			"SubDomain":  rr,
			"RecordType": "A",
			"RecordLine": "默认",
			"Value":      ip,
		})
		if err != nil {
			return fmt.Errorf("DNSPod 更新失败: %w", err)
		}
		return nil
	}
	_, err = callTC3(ctx, endpoint, cfg.AccessID, cfg.Secret, "CreateRecord", map[string]any{
		"Domain":     domain,
		"SubDomain":  rr,
		"RecordType": "A",
		"RecordLine": "默认",
		"Value":      ip,
	})
	if err != nil {
		return fmt.Errorf("DNSPod 添加失败: %w", err)
	}
	return nil
}

func callTC3(ctx context.Context, endpoint, secretID, secretKey, action string, payload any) (map[string]any, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	host := parsed.Host
	service := "dnspod"
	now := time.Now().UTC()
	ts := now.Unix()
	date := now.Format("2006-01-02")

	canonicalHeaders := "content-type:application/json; charset=utf-8\nhost:" + host + "\nx-tc-action:" + strings.ToLower(action) + "\n"
	signedHeaders := "content-type;host;x-tc-action"
	hashedPayload := sha256HexString(bodyBytes)
	canonicalRequest := "POST\n/\n\n" + canonicalHeaders + "\n" + signedHeaders + "\n" + hashedPayload

	scope := date + "/" + service + "/tc3_request"
	stringToSign := "TC3-HMAC-SHA256\n" + strconv.FormatInt(ts, 10) + "\n" + scope + "\n" + sha256HexString([]byte(canonicalRequest))

	kDate := hmacSHA256Bytes([]byte("TC3"+secretKey), date)
	kService := hmacSHA256Bytes(kDate, service)
	kSigning := hmacSHA256Bytes(kService, "tc3_request")
	signature := hex.EncodeToString(hmacSHA256Bytes(kSigning, stringToSign))
	auth := fmt.Sprintf("TC3-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s", secretID, scope, signedHeaders, signature)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Host", host)
	req.Header.Set("X-TC-Action", action)
	req.Header.Set("X-TC-Version", "2021-03-23")
	req.Header.Set("X-TC-Timestamp", strconv.FormatInt(ts, 10))

	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("HTTP %d: %w", resp.StatusCode, err)
	}
	if respObj, ok := out["Response"].(map[string]any); ok {
		if errObj, ok := respObj["Error"].(map[string]any); ok {
			return out, fmt.Errorf("%v: %v", errObj["Code"], errObj["Message"])
		}
	}
	if resp.StatusCode >= 400 {
		return out, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return out, nil
}

func syncHuaweiDNS(ctx context.Context, cfg DNSConfig, fqdn, ip string) error {
	domain := normalizeDomain(cfg.Domain)
	if cfg.AccessID == "" || cfg.Secret == "" || domain == "" {
		return fmt.Errorf("华为云 DNS 需填写根域名、AK 与 SK")
	}
	baseURL := cfg.Endpoint
	if baseURL == "" {
		baseURL = "https://dns.myhuaweicloud.com"
	}
	baseURL = strings.TrimRight(baseURL, "/")

	zoneID := strings.TrimSpace(cfg.ZoneID)
	if zoneID == "" {
		zonesResp, err := callHuaweiSigned(ctx, http.MethodGet, baseURL+"/v2/zones?name="+url.QueryEscape(domain+"."), cfg.AccessID, cfg.Secret, nil)
		if err != nil {
			return fmt.Errorf("华为云 DNS 查询 Zone 失败: %w", err)
		}
		if zones, ok := zonesResp["zones"].([]any); ok {
			for _, item := range zones {
				z, ok := item.(map[string]any)
				if !ok {
					continue
				}
				zName := strings.TrimSuffix(strings.ToLower(fmt.Sprint(z["name"])), ".")
				if zName == domain {
					zoneID = fmt.Sprint(z["id"])
					break
				}
			}
		}
		if zoneID == "" {
			return fmt.Errorf("华为云 DNS 未找到域名 %s 的 Zone", domain)
		}
	}

	targetName := strings.TrimSuffix(strings.ToLower(fqdn), ".") + "."
	rsResp, err := callHuaweiSigned(ctx, http.MethodGet, baseURL+"/v2/zones/"+url.PathEscape(zoneID)+"/recordsets?type=A&name="+url.QueryEscape(targetName), cfg.AccessID, cfg.Secret, nil)
	if err != nil {
		return fmt.Errorf("华为云 DNS 查询记录失败: %w", err)
	}
	var recordsetID string
	if list, ok := rsResp["recordsets"].([]any); ok {
		for _, item := range list {
			rs, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if strings.EqualFold(fmt.Sprint(rs["name"]), targetName) && strings.EqualFold(fmt.Sprint(rs["type"]), "A") {
				recordsetID = fmt.Sprint(rs["id"])
				break
			}
		}
	}

	payload := map[string]any{
		"name":    targetName,
		"type":    "A",
		"ttl":     300,
		"records": []string{ip},
	}
	if recordsetID != "" {
		_, err = callHuaweiSigned(ctx, http.MethodPut, baseURL+"/v2/zones/"+url.PathEscape(zoneID)+"/recordsets/"+url.PathEscape(recordsetID), cfg.AccessID, cfg.Secret, payload)
		if err != nil {
			return fmt.Errorf("华为云 DNS 更新失败: %w", err)
		}
		return nil
	}
	_, err = callHuaweiSigned(ctx, http.MethodPost, baseURL+"/v2/zones/"+url.PathEscape(zoneID)+"/recordsets", cfg.AccessID, cfg.Secret, payload)
	if err != nil {
		return fmt.Errorf("华为云 DNS 创建失败: %w", err)
	}
	return nil
}

func callHuaweiSigned(ctx context.Context, method, fullURL, ak, sk string, payload any) (map[string]any, error) {
	var bodyBytes []byte
	var err error
	if payload != nil {
		bodyBytes, err = json.Marshal(payload)
		if err != nil {
			return nil, err
		}
	}
	parsed, err := url.Parse(fullURL)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	sdkDate := now.Format("20060102T150405Z")

	canonicalURI := parsed.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	if !strings.HasSuffix(canonicalURI, "/") {
		canonicalURI += "/"
	}
	canonicalQuery := hwCanonicalQuery(parsed.Query())
	canonicalHeaders := "content-type:application/json\nhost:" + parsed.Host + "\nx-sdk-date:" + sdkDate + "\n"
	signedHeaders := "content-type;host;x-sdk-date"
	payloadHash := sha256HexString(bodyBytes)
	canonicalRequest := strings.Join([]string{
		method,
		canonicalURI,
		canonicalQuery,
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")
	stringToSign := "SDK-HMAC-SHA256\n" + sdkDate + "\n" + sha256HexString([]byte(canonicalRequest))
	sig := hex.EncodeToString(hmacSHA256Bytes([]byte(sk), stringToSign))
	authHeader := fmt.Sprintf("SDK-HMAC-SHA256 Access=%s, SignedHeaders=%s, Signature=%s", ak, signedHeaders, sig)

	var bodyReader io.Reader
	if bodyBytes != nil {
		bodyReader = bytes.NewReader(bodyBytes)
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Host", parsed.Host)
	req.Header.Set("X-Sdk-Date", sdkDate)
	req.Header.Set("Authorization", authHeader)

	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode >= 400 {
		return out, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return out, nil
}

func hwCanonicalQuery(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			parts = append(parts, aliPercentEncode(k)+"="+aliPercentEncode(v))
		}
	}
	return strings.Join(parts, "&")
}

func sha256HexString(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256Bytes(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(data))
	return mac.Sum(nil)
}

// AutoDDNSRecordName computes the deterministic A-record hostname for an ECS
// instance under a root domain when no explicit DNS binding overrides it.
func AutoDDNSRecordName(domain, groupRemark string, account app.Account, accounts []app.Account) string {
	domain = normalizeDomain(domain)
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
	base := groupRemark
	if base == "" {
		base = account.Remark
	}
	if base == "" {
		base = account.InstanceName
	}
	if base == "" {
		base = strings.TrimPrefix(account.InstanceID, "i-")
	}
	base = slugDNS(base)
	if base == "" {
		sum := sha256.Sum256([]byte(account.InstanceID))
		base = hex.EncodeToString(sum[:4])
	}
	if count > 1 {
		suffix := slugDNS(account.InstanceName)
		if suffix == "" {
			suffix = slugDNS(strings.TrimPrefix(account.InstanceID, "i-"))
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

func slugDNS(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	prevDash := false
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}
