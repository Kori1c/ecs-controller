package cloud

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Kori1c/ecs-controller/internal/app"
)

type EIPAllocateOptions struct {
	RegionID           string
	Bandwidth          string
	ISP                string
	Netmode            string
	InternetChargeType string
	InstanceChargeType string
	ResourceGroupID    string
	Name               string
	ClientToken        string
}

type EIPReplacementClient interface {
	InspectEIPProfile(ctx context.Context, region, allocationID string) (*app.EIPProfile, error)
	AllocateEIPWithProfile(ctx context.Context, opts EIPAllocateOptions) (allocationID, ipAddress string, err error)
	AddCommonBandwidthPackageIP(ctx context.Context, region, packageID, allocationID string) error
	RemoveCommonBandwidthPackageIP(ctx context.Context, region, packageID, allocationID string) error
}

// IsStopChargingUnsupported reports whether a StopInstance failure came from
// Aliyun rejecting economical stop (StopCharging) on this instance, rather than
// a transport/network timeout where replaying would be unsafe.
func IsStopChargingUnsupported(err error) bool {
	if err == nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		code := strings.ToLower(apiErr.Code)
		msg := strings.ToLower(apiErr.Message)
		for _, kw := range []string{
			"nostock", "chargetypeviolation", "unsupportedfeature",
			"stopcharging", "economical", "stoppedmode",
			"operationdenied.nostock", "operationdenied.chargetype",
		} {
			if strings.Contains(code, kw) || strings.Contains(msg, kw) {
				return true
			}
		}
		return false
	}
	lower := strings.ToLower(err.Error())
	for _, kw := range []string{"stopcharging", "economicalmode", "operationdenied.nostock", "chargetypeviolation", "不支持节省停机"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// StopWithPreferredMode stops an instance with preferredMode (or globalFallback when empty).
// If preferredMode is StopCharging and Aliyun explicitly rejects StopCharging on this instance,
// it falls back once to KeepCharging and returns (actualMode, fellBack, err).
func StopWithPreferredMode(ctx context.Context, client Client, region, instanceID, preferredMode, globalFallback string, forceStop bool) (string, bool, error) {
	mode := strings.TrimSpace(preferredMode)
	if mode != "StopCharging" && mode != "KeepCharging" {
		mode = strings.TrimSpace(globalFallback)
	}
	if mode != "StopCharging" && mode != "KeepCharging" {
		mode = "KeepCharging"
	}
	callStop := func(m string) error {
		if adv, ok := client.(AdvancedInstanceClient); ok {
			return adv.StopInstanceWithOptions(ctx, region, instanceID, m, forceStop)
		}
		return client.StopInstance(ctx, region, instanceID, m)
	}
	err := callStop(mode)
	if err != nil && mode == "StopCharging" && IsStopChargingUnsupported(err) {
		fbErr := callStop("KeepCharging")
		if fbErr == nil {
			return "KeepCharging", true, nil
		}
		return "KeepCharging", true, fbErr
	}
	return mode, false, err
}

func boolField(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return strings.EqualFold(strings.TrimSpace(x), "true") || strings.TrimSpace(x) == "1"
	case float64:
		return x != 0
	default:
		return false
	}
}

func positiveMbpsOr(raw, fallback string) string {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return fallback
	}
	return strconv.Itoa(n)
}

func (s *Service) InspectEIPProfile(ctx context.Context, region, allocationID string) (*app.EIPProfile, error) {
	region = strings.TrimSpace(region)
	allocationID = strings.TrimSpace(allocationID)
	if region == "" || allocationID == "" {
		return nil, fmt.Errorf("缺少地域或 EIP AllocationId")
	}
	data, err := s.EIP.Call(ctx, "DescribeEipAddresses", map[string]string{
		"RegionId":     region,
		"AllocationId": allocationID,
	})
	if err != nil {
		return nil, err
	}
	var matched map[string]any
	for _, row := range mapsAt(data, "EipAddresses.EipAddress") {
		if firstString(row, "AllocationId") == allocationID {
			matched = row
			break
		}
	}
	if matched == nil {
		return nil, fmt.Errorf("云端未找到 EIP %s", allocationID)
	}

	isp := firstString(matched, "ISP", "Isp")
	if isp == "" {
		isp = "BGP"
	}
	netmode := firstString(matched, "Netmode")
	if netmode == "" {
		netmode = "public"
	}
	chargeType := firstString(matched, "ChargeType")
	if chargeType == "" {
		chargeType = "PostPaid"
	}
	internetCharge := firstString(matched, "InternetChargeType")
	if internetCharge == "" {
		internetCharge = "PayByTraffic"
	}
	bw := positiveMbpsOr(firstString(matched, "Bandwidth"), "100")
	eipBw := firstString(matched, "EipBandwidth")
	pkgID := firstString(matched, "BandwidthPackageId")

	allocBw := bw
	if pkgID != "" {
		// When an EIP is inside a CommonBandwidthPackage, Bandwidth reflects the package
		// ceiling whereas EipBandwidth holds its standalone allocation bandwidth.
		allocBw = positiveMbpsOr(eipBw, "5")
	}

	prof := &app.EIPProfile{
		AllocationID:              allocationID,
		IPAddress:                 firstString(matched, "IpAddress"),
		RegionID:                  firstString(matched, "RegionId"),
		ISP:                       isp,
		InternetChargeType:        internetCharge,
		ChargeType:                chargeType,
		Bandwidth:                 bw,
		AllocBandwidth:            allocBw,
		Netmode:                   netmode,
		Name:                      firstString(matched, "Name"),
		ResourceGroupID:           firstString(matched, "ResourceGroupId"),
		DeletionProtection:        boolField(matched["DeletionProtection"]),
		Status:                    firstString(matched, "Status"),
		InstanceID:                firstString(matched, "InstanceId"),
		InstanceType:              firstString(matched, "InstanceType"),
		BandwidthPackageID:        pkgID,
		BandwidthPackageBandwidth: firstString(matched, "BandwidthPackageBandwidth"),
		HasReservationData:        boolField(matched["HasReservationData"]),
	}
	if prof.RegionID == "" {
		prof.RegionID = region
	}

	if pkgID != "" && s.VPC != nil {
		if pkgData, pkgErr := s.VPC.Call(ctx, "DescribeCommonBandwidthPackages", map[string]string{
			"RegionId":           region,
			"BandwidthPackageId": pkgID,
		}); pkgErr == nil {
			pkgs := mapsAt(pkgData, "CommonBandwidthPackages.CommonBandwidthPackage")
			if len(pkgs) == 0 {
				pkgs = mapsAt(pkgData, "CommonBandwidthPackages")
			}
			for _, p := range pkgs {
				if firstString(p, "BandwidthPackageId") == pkgID {
					prof.BandwidthPackageName = firstString(p, "Name")
					if pbw := firstString(p, "Bandwidth"); pbw != "" {
						prof.BandwidthPackageBandwidth = pbw
					}
					prof.BandwidthPackageChargeType = firstString(p, "InternetChargeType")
					break
				}
			}
		}
	}
	return prof, nil
}

func (s *Service) AllocateEIPWithProfile(ctx context.Context, opts EIPAllocateOptions) (string, string, error) {
	bw := positiveMbpsOr(opts.Bandwidth, "5")
	charge := strings.TrimSpace(opts.InternetChargeType)
	if charge == "" {
		charge = "PayByTraffic"
	}
	instCharge := strings.TrimSpace(opts.InstanceChargeType)
	if instCharge == "" {
		instCharge = "PostPaid"
	}
	params := map[string]string{
		"RegionId":           strings.TrimSpace(opts.RegionID),
		"Bandwidth":          bw,
		"InternetChargeType": charge,
		"InstanceChargeType": instCharge,
	}
	if strings.TrimSpace(opts.ISP) != "" {
		params["ISP"] = strings.TrimSpace(opts.ISP)
	}
	if strings.TrimSpace(opts.Netmode) != "" {
		params["Netmode"] = strings.TrimSpace(opts.Netmode)
	}
	if strings.TrimSpace(opts.ResourceGroupID) != "" {
		params["ResourceGroupId"] = strings.TrimSpace(opts.ResourceGroupID)
	}
	if strings.TrimSpace(opts.Name) != "" {
		params["Name"] = strings.TrimSpace(opts.Name)
	}
	if strings.TrimSpace(opts.ClientToken) != "" {
		params["ClientToken"] = strings.TrimSpace(opts.ClientToken)
	}
	result, err := s.EIP.Call(ctx, "AllocateEipAddress", params)
	if err != nil {
		return "", "", err
	}
	allocID := stringValue(result["AllocationId"])
	ip := stringValue(result["EipAddress"])
	if allocID == "" {
		return "", "", fmt.Errorf("AllocateEipAddress 未返回 AllocationId")
	}
	return allocID, ip, nil
}

func (s *Service) AddCommonBandwidthPackageIP(ctx context.Context, region, packageID, allocationID string) error {
	if packageID == "" || allocationID == "" {
		return nil
	}
	rpc := s.VPC
	if rpc == nil {
		rpc = s.EIP
	}
	_, err := rpc.Call(ctx, "AddCommonBandwidthPackageIp", map[string]string{
		"RegionId":           strings.TrimSpace(region),
		"BandwidthPackageId": strings.TrimSpace(packageID),
		"IpInstanceId":       strings.TrimSpace(allocationID),
		"IpType":             "EIP",
	})
	if err != nil {
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "already") || strings.Contains(lower, "exist") {
			return nil
		}
		return err
	}
	return nil
}

func (s *Service) RemoveCommonBandwidthPackageIP(ctx context.Context, region, packageID, allocationID string) error {
	if packageID == "" || allocationID == "" {
		return nil
	}
	rpc := s.VPC
	if rpc == nil {
		rpc = s.EIP
	}
	_, err := rpc.Call(ctx, "RemoveCommonBandwidthPackageIp", map[string]string{
		"RegionId":           strings.TrimSpace(region),
		"BandwidthPackageId": strings.TrimSpace(packageID),
		"IpInstanceId":       strings.TrimSpace(allocationID),
	})
	if err != nil {
		if IsNotFound(err) {
			return nil
		}
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "notfound") || strings.Contains(lower, "not exist") || strings.Contains(lower, "not in") {
			return nil
		}
		return err
	}
	return nil
}
