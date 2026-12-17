package cloud

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

func (s *Service) OwnerID(ctx context.Context) (string, error) {
	rpc := *s.ECS
	rpc.Product = "Sts"
	rpc.Version = "2015-04-01"
	rpc.Endpoint = "https://sts.aliyuncs.com/"
	data, err := rpc.Call(ctx, "GetCallerIdentity", nil)
	if err != nil {
		return "", err
	}
	id := firstString(data, "AccountId")
	if len(id) < 8 || strings.Trim(id, "0123456789") != "" {
		return "", fmt.Errorf("未确认账号归属")
	}
	return id, nil
}

// PayByTraffic alone does not prove the account opted into CDT.
func (s *Service) NetworkMode(ctx context.Context, region, allocation, charge string) string {
	prefix := "普通公网 IP"
	if allocation != "" {
		prefix = "EIP"
		data, err := s.EIP.Call(ctx, "DescribeEipAddresses", map[string]string{"RegionId": region, "AllocationId": allocation})
		if err != nil {
			return "EIP · 待确认"
		}
		for _, row := range mapsAt(data, "EipAddresses.EipAddress") {
			if firstString(row, "AllocationId") != allocation {
				continue
			}
			if id := firstString(row, "BandwidthPackageId"); id != "" {
				return s.sharedMode(ctx, region, id)
			}
			if strings.EqualFold(firstString(row, "ISP", "Isp"), "BGP_PRO") {
				return "精品线路 · 无免费额度"
			}
			charge = firstString(row, "InternetChargeType")
			if charge == "PayByTraffic" && firstString(row, "ISP", "Isp") != "BGP" {
				return "EIP · 线路待确认"
			}
			return modeLabel(prefix, charge)
		}
		return "EIP · 待确认"
	}
	return modeLabel(prefix, charge)
}
func (s *Service) sharedMode(ctx context.Context, region, id string) string {
	data, err := s.VPC.Call(ctx, "DescribeCommonBandwidthPackages", map[string]string{"RegionId": region, "BandwidthPackageId": id})
	if err != nil {
		if IsPermissionError(err) {
			return "共享带宽 · 无查询权限"
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return "共享带宽 · 查询超时"
		}
		var apiErr *APIError
		if errors.As(err, &apiErr) && len(apiErr.Code) < 64 && strings.IndexFunc(apiErr.Code, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_')
		}) < 0 {
			return "共享带宽 · 查询失败 " + apiErr.Code
		}
		return "共享带宽 · 查询失败"
	}
	packages := mapsAt(data, "CommonBandwidthPackages.CommonBandwidthPackage")
	if len(packages) == 0 {
		packages = mapsAt(data, "CommonBandwidthPackages")
	}
	for _, pkg := range packages {
		if firstString(pkg, "BandwidthPackageId") != id {
			continue
		}
		switch firstString(pkg, "InternetChargeType") {
		case "PayByTraffic":
			return "共享带宽 · 按流量"
		case "PayByDominantTraffic":
			return "共享带宽 · 按小时主流量"
		case "PayByBandwidth":
			return "共享带宽 · 固定带宽"
		case "PayBy95":
			return "共享带宽 · 增强型 95"
		}
		return "共享带宽 · 计费待确认"
	}
	return "共享带宽 · 未匹配到带宽包"
}
func modeLabel(prefix, charge string) string {
	switch charge {
	case "PayByTraffic":
		return prefix + " · 按流量（需开通 CDT）"
	case "PayByBandwidth":
		return prefix + " · 固定带宽"
	}
	return "计费待确认"
}
func (b BillingDetail) Category() string {
	s := strings.ToLower(strings.Join([]string{b.ProductCode, b.ProductName, b.ProductDetail, b.BillingItemCode, b.BillingItem, b.ResourceType}, " "))
	switch {
	case strings.Contains(s, "cdt") || strings.Contains(s, "云数据传输") || strings.Contains(s, "internet_traffic"):
		if strings.Contains(s, "inter_region") || strings.Contains(s, "跨地域") || strings.Contains(s, "cdtir") {
			return "CDT 跨地域"
		}
		if strings.Contains(b.CostType, "免费额度") || strings.Contains(s, "月度免费公网流量") {
			return "CDT 免费"
		}
		if b.Amount > 0 || b.CostType == "云资源按量费用" {
			return "CDT 公网付费"
		}
		return "CDT 待核对"
	case strings.Contains(s, "disk") || strings.Contains(s, "云盘") || strings.Contains(s, "系统盘"):
		return "云盘"
	case strings.Contains(s, "eip") || strings.Contains(s, "弹性公网"):
		return "EIP"
	case strings.Contains(s, "ecs") || strings.Contains(s, "云服务器"):
		return "ECS"
	}
	return "其他"
}

func (s *Service) CostItems(ctx context.Context, site, day string) ([]BillingDetail, error) {
	if _, err := time.Parse("2006-01-02", day); err != nil {
		return nil, err
	}
	return s.getPagedBillingDetails(ctx, site, "DescribeInstanceBill", map[string]string{"BillingCycle": day[:7], "BillingDate": day, "Granularity": "DAILY", "IsBillingItem": "true", "IsHideZeroCharge": "false", "MaxResults": "300"}, day)
}

func boundEIPs(result map[string]any, id string) []map[string]any {
	var out []map[string]any
	for _, e := range mapsAt(result, "EipAddresses.EipAddress") {
		if firstString(e, "InstanceId", "AssociatedInstanceId") == id && id != "" {
			out = append(out, e)
		}
	}
	return out
}
