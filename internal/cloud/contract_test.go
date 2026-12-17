package cloud

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestReadContracts(t *testing.T) {
	mode := "BGP"
	charge := "PayByTraffic"
	pkg := ""
	traffic := any([]any{map[string]any{"BusinessRegionId": "cn-hongkong", "Traffic": 1 << 30}, map[string]any{"BusinessRegionId": "cn-shanghai", "Traffic": "2147483648"}})
	svc := permissionService(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		switch q.Get("Action") {
		case "GetCallerIdentity":
			if r.URL.Host != "sts.aliyuncs.com" || q.Get("Version") != "2015-04-01" {
				t.Error("STS endpoint/version")
			}
			return permissionResponse(200, map[string]any{"AccountId": "1234567812345678"})
		case "DescribeCommonBandwidthPackages":
			if charge == "denied" {
				return permissionResponse(403, map[string]any{"Code": "Forbidden.RAM"})
			}
			if q.Get("BandwidthPackageId") != pkg || q.Get("RegionId") != "cn-hongkong" {
				t.Error("wrong package filter")
			}
			return permissionResponse(200, map[string]any{"CommonBandwidthPackages": map[string]any{"CommonBandwidthPackage": []any{map[string]any{"BandwidthPackageId": pkg, "InternetChargeType": charge}}}})
		case "DescribeEipAddresses":
			if q.Get("AllocationId") != "eip-test" {
				t.Error("missing allocation")
			}
			return permissionResponse(200, map[string]any{"EipAddresses": map[string]any{"EipAddress": []any{map[string]any{"ISP": mode, "InternetChargeType": charge, "BandwidthPackageId": pkg, "AllocationId": "eip-test"}}}})
		case "ListCdtInternetTraffic":
			return permissionResponse(200, map[string]any{"TrafficDetails": traffic})
		case "DescribeInstanceBill":
			if q.Get("IsHideZeroCharge") != "false" || q.Get("Granularity") != "DAILY" || q.Get("IsBillingItem") != "true" {
				t.Error("bill options")
			}
			return permissionResponse(200, map[string]any{"Data": map[string]any{"Items": []any{map[string]any{"ProductCode": "cdt", "BillingItemCode": "internet_traffic", "Currency": "USD", "Item": "PayAsYouGoBill", "PretaxAmount": 0.0}}}})
		default:
			return nil, fmt.Errorf("unexpected action")
		}
	})
	if id, e := svc.OwnerID(t.Context()); e != nil || id != "1234567812345678" {
		t.Fatal(e)
	}
	for _, c := range [][4]string{{"BGP", "PayByTraffic", "", "按流量"}, {"BGP", "PayByBandwidth", "", "固定带宽"}, {"BGP_PRO", "PayByTraffic", "", "精品"}, {"BGP", "PayByTraffic", "cbwp-intl", "共享带宽 · 按流量"}, {"BGP", "denied", "cbwp-denied", "无查询权限"}, {"BGP", "PayByDominantTraffic", "cbwp-1", "按小时主流量"}, {"BGP", "PayByBandwidth", "cbwp-2", "固定带宽"}, {"BGP", "PayBy95", "cbwp-3", "增强型 95"}, {"BGP", "Other", "cbwp-4", "计费待确认"}} {
		mode, charge, pkg = c[0], c[1], c[2]
		if !strings.Contains(svc.NetworkMode(t.Context(), "cn-hongkong", "eip-test", ""), c[3]) {
			t.Fatal(c)
		}
	}
	if v, e := svc.GetTraffic(t.Context(), "ap-southeast-1"); e != nil || v != 1 {
		t.Fatal(e, v)
	}
	if v, e := svc.GetTraffic(t.Context(), "cn-shanghai"); e != nil || v != 2 {
		t.Fatal(e, v)
	}
	for _, invalid := range []any{nil, []any{}, []any{map[string]any{"Traffic": 1}}, []any{map[string]any{"BusinessRegionId": "cn-hongkong", "Traffic": "bad"}}, []any{map[string]any{"BusinessRegionId": "cn-hongkong", "Traffic": -5}}} {
		traffic = invalid
		if _, e := svc.GetTraffic(t.Context(), "cn-hongkong"); e == nil {
			t.Fatalf("invalid CDT accepted: %v", traffic)
		}
	}
	rows, err := svc.CostItems(t.Context(), "international", "2026-12-12")
	if err != nil || len(rows) != 1 || rows[0].Category() != "CDT 待核对" {
		t.Fatal(rows, err)
	}
	if !instanceFromMap(map[string]any{"OperationLocks": map[string]any{"LockReason": []any{map[string]any{"LockReason": "Recycling"}}}}).Reclaim {
		t.Fatal("interruption ignored")
	}
}
