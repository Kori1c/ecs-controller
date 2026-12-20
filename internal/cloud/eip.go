package cloud

import (
	"context"
	"encoding/json"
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

type EIPProfileClient interface {
	InspectEIPProfile(ctx context.Context, region, allocationID string) (*app.EIPProfile, error)
	AllocateEIPWithProfile(ctx context.Context, opts EIPAllocateOptions) (allocationID, ipAddress string, err error)
	AddCommonBandwidthPackageIP(ctx context.Context, region, packageID, allocationID string) error
	RemoveCommonBandwidthPackageIP(ctx context.Context, region, packageID, allocationID string) error
}

type SoftFuseClient interface {
	DescribeInstanceSecurityGroups(ctx context.Context, region, instanceID string) (vpcID string, sgIDs []string, err error)
	EnsureBlockSecurityGroup(ctx context.Context, region, vpcID string) (sgID string, err error)
	ModifyInstanceSecurityGroups(ctx context.Context, region, instanceID string, sgIDs []string) error
}

type SoftFuseBackup struct {
	AllocationID string   `json:"allocation_id,omitempty"`
	IP           string   `json:"ip,omitempty"`
	VPCID        string   `json:"vpc_id,omitempty"`
	OrigSGs      []string `json:"orig_sgs,omitempty"`
	BlockSGID    string   `json:"block_sg_id,omitempty"`
}

// IsStopChargingUnsupported reports whether a StopInstance failure came from
// Aliyun rejecting economical stop (StopCharging) rather than a network timeout
// or cancellation where replaying would be unsafe.
func IsStopChargingUnsupported(err error) bool {
	if err == nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return false
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr == nil {
		return false
	}
	code := strings.ToLower(apiErr.Code)
	msg := strings.ToLower(apiErr.Message)
	for _, kw := range []string{
		"nostock", "chargetypeviolation", "unsupportedfeature",
		"stopcharging", "economical", "stoppedmode",
	} {
		if strings.Contains(code, kw) || strings.Contains(msg, kw) {
			return true
		}
	}
	return false
}

func (s *Service) InspectEIPProfile(ctx context.Context, region, allocationID string) (*app.EIPProfile, error) {
	if strings.TrimSpace(allocationID) == "" {
		return nil, fmt.Errorf("EIP AllocationId 不能为空")
	}
	data, err := s.EIP.Call(ctx, "DescribeEipAddresses", map[string]string{
		"RegionId":     region,
		"AllocationId": allocationID,
	})
	if err != nil {
		return nil, err
	}
	rows := mapsAt(data, "EipAddresses.EipAddress")
	for _, row := range rows {
		if id := firstString(row, "AllocationId"); id != "" && id != allocationID {
			continue
		}
		delProt := strings.EqualFold(firstString(row, "DeletionProtection"), "true")
		return &app.EIPProfile{
			AllocationID:       allocationID,
			IPAddress:          firstString(row, "IpAddress"),
			RegionID:           fallbackString(firstString(row, "RegionId"), region),
			ISP:                firstString(row, "ISP", "Isp"),
			Netmode:            firstString(row, "Netmode"),
			InternetChargeType: firstString(row, "InternetChargeType"),
			InstanceChargeType: firstString(row, "InstanceChargeType", "ChargeType"),
			Bandwidth:          firstInt(row, "Bandwidth"),
			ResourceGroupID:    firstString(row, "ResourceGroupId"),
			Name:               firstString(row, "Name"),
			BandwidthPackageID: firstString(row, "BandwidthPackageId"),
			DeletionProtection: delProt,
		}, nil
	}
	return nil, fmt.Errorf("未找到 EIP %s 信息", allocationID)
}

func (s *Service) AllocateEIPWithProfile(ctx context.Context, opts EIPAllocateOptions) (string, string, error) {
	params := map[string]string{
		"RegionId":           opts.RegionID,
		"InternetChargeType": fallbackString(opts.InternetChargeType, "PayByTraffic"),
		"Bandwidth":          fallbackString(opts.Bandwidth, "100"),
	}
	if opts.ISP != "" {
		params["ISP"] = opts.ISP
	}
	if opts.Netmode != "" {
		params["Netmode"] = opts.Netmode
	}
	if opts.InstanceChargeType != "" {
		params["InstanceChargeType"] = opts.InstanceChargeType
	}
	if opts.ResourceGroupID != "" {
		params["ResourceGroupId"] = opts.ResourceGroupID
	}
	if opts.Name != "" {
		params["Name"] = opts.Name
	}
	if opts.ClientToken != "" {
		params["ClientToken"] = opts.ClientToken
	}
	result, err := s.EIP.Call(ctx, "AllocateEipAddress", params)
	if err != nil {
		return "", "", err
	}
	return stringValue(result["AllocationId"]), stringValue(result["EipAddress"]), nil
}

func (s *Service) AddCommonBandwidthPackageIP(ctx context.Context, region, packageID, allocationID string) error {
	if packageID == "" || allocationID == "" {
		return nil
	}
	_, err := s.EIP.Call(ctx, "AddCommonBandwidthPackageIp", map[string]string{
		"RegionId":           region,
		"BandwidthPackageId": packageID,
		"IpInstanceId":       allocationID,
	})
	return err
}

func (s *Service) RemoveCommonBandwidthPackageIP(ctx context.Context, region, packageID, allocationID string) error {
	if packageID == "" || allocationID == "" {
		return nil
	}
	_, err := s.EIP.Call(ctx, "RemoveCommonBandwidthPackageIp", map[string]string{
		"RegionId":           region,
		"BandwidthPackageId": packageID,
		"IpInstanceId":       allocationID,
	})
	return err
}

func (s *Service) DescribeInstanceSecurityGroups(ctx context.Context, region, instanceID string) (string, []string, error) {
	data, err := s.ECS.Call(ctx, "DescribeInstances", map[string]string{
		"RegionId":    region,
		"InstanceIds": `["` + instanceID + `"]`,
	})
	if err != nil {
		return "", nil, err
	}
	rows := mapsAt(data, "Instances.Instance")
	if len(rows) == 0 {
		return "", nil, fmt.Errorf("未找到实例 %s", instanceID)
	}
	row := rows[0]
	vpcID := firstNestedString(row, "VpcAttributes", "VpcId")
	sgIDs := stringSliceAt(row, "SecurityGroupIds.SecurityGroupId")
	if len(sgIDs) == 0 {
		return vpcID, nil, fmt.Errorf("实例 %s 未绑定安全组", instanceID)
	}
	return vpcID, sgIDs, nil
}

const softFuseSecurityGroupName = "ecs-controller-soft-fuse"

func (s *Service) EnsureBlockSecurityGroup(ctx context.Context, region, vpcID string) (string, error) {
	if region == "" || vpcID == "" {
		return "", fmt.Errorf("缺少 VPC 或区域参数")
	}
	data, err := s.ECS.Call(ctx, "DescribeSecurityGroups", map[string]string{
		"RegionId":          region,
		"VpcId":             vpcID,
		"SecurityGroupName": softFuseSecurityGroupName,
	})
	if err == nil {
		for _, sg := range mapsAt(data, "SecurityGroups.SecurityGroup") {
			if firstString(sg, "SecurityGroupName") == softFuseSecurityGroupName {
				if id := firstString(sg, "SecurityGroupId"); id != "" {
					return id, nil
				}
			}
		}
	}
	created, err := s.ECS.Call(ctx, "CreateSecurityGroup", map[string]string{
		"RegionId":          region,
		"VpcId":             vpcID,
		"SecurityGroupName": softFuseSecurityGroupName,
		"Description":       "Auto created by ecs-controller for non-destructive outbound traffic fuse",
	})
	if err != nil {
		return "", err
	}
	sgID := stringValue(created["SecurityGroupId"])
	if sgID == "" {
		return "", fmt.Errorf("创建阻断安全组失败")
	}
	// Block all outbound IPv4/IPv6 traffic so traffic billing stops immediately
	// while keeping the ECS instance powered on.
	_, err = s.ECS.Call(ctx, "AuthorizeSecurityGroupEgress", map[string]string{
		"RegionId":        region,
		"SecurityGroupId": sgID,
		"IpProtocol":      "all",
		"PortRange":       "-1/-1",
		"DestCidrIp":      "0.0.0.0/0",
		"Policy":          "drop",
		"Priority":        "1",
		"NicType":         "intranet",
	})
	if err != nil {
		return "", fmt.Errorf("配置阻断安全组出站规则失败: %w", err)
	}
	_, _ = s.ECS.Call(ctx, "AuthorizeSecurityGroupEgress", map[string]string{
		"RegionId":        region,
		"SecurityGroupId": sgID,
		"IpProtocol":      "all",
		"PortRange":       "-1/-1",
		"Ipv6DestCidrIp":  "::/0",
		"Policy":          "drop",
		"Priority":        "1",
		"NicType":         "intranet",
	})
	return sgID, nil
}

func (s *Service) ModifyInstanceSecurityGroups(ctx context.Context, region, instanceID string, sgIDs []string) error {
	if len(sgIDs) == 0 {
		return fmt.Errorf("安全组列表不能为空")
	}
	params := map[string]string{
		"RegionId":   region,
		"InstanceId": instanceID,
	}
	for i, sg := range sgIDs {
		params["SecurityGroupIds."+strconv.Itoa(i+1)] = sg
	}
	_, err := s.ECS.Call(ctx, "ModifyInstanceAttribute", params)
	return err
}

// RestoreSoftFuse undoes an EIP or SecurityGroup soft-fuse on an instance and
// returns the restored public IP (when EIP was re-associated) or "".
func RestoreSoftFuse(ctx context.Context, client Client, account app.Account) (restoredIP string, summary string, err error) {
	var backup SoftFuseBackup
	if account.SoftFusePayload != "" {
		_ = json.Unmarshal([]byte(account.SoftFusePayload), &backup)
	}
	switch account.SoftFuseState {
	case "eip":
		allocID := backup.AllocationID
		if allocID == "" {
			allocID = account.EIPAllocationID
		}
		if allocID == "" {
			return "", "", fmt.Errorf("缺少软熔断前记录的 EIP AllocationId")
		}
		if err := client.AssociateEIP(ctx, account.RegionID, allocID, account.InstanceID); err != nil {
			return "", "", err
		}
		restoredIP = backup.IP
		if restoredIP == "" {
			restoredIP = account.EIPAddress
		}
		return restoredIP, fmt.Sprintf("已重新绑定 EIP %s", fallbackString(restoredIP, allocID)), nil
	case "sg":
		sgClient, ok := client.(SoftFuseClient)
		if !ok {
			return "", "", fmt.Errorf("当前云客户端不支持安全组恢复")
		}
		if len(backup.OrigSGs) == 0 {
			return "", "", fmt.Errorf("缺少软熔断前记录的原始安全组列表")
		}
		if err := sgClient.ModifyInstanceSecurityGroups(ctx, account.RegionID, account.InstanceID, backup.OrigSGs); err != nil {
			return "", "", err
		}
		return "", fmt.Sprintf("已恢复原始安全组 (%d 个)", len(backup.OrigSGs)), nil
	default:
		return "", "", nil
	}
}

func fallbackString(val, fallback string) string {
	if strings.TrimSpace(val) != "" {
		return val
	}
	return fallback
}

func firstNestedString(root map[string]any, parent, key string) string {
	nested, ok := root[parent].(map[string]any)
	if !ok {
		return ""
	}
	return firstString(nested, key)
}

func stringSliceAt(root map[string]any, path string) []string {
	parts := strings.Split(path, ".")
	var cur any = root
	for _, p := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[p]
	}
	items, ok := cur.([]any)
	if !ok {
		if s := stringValue(cur); s != "" && s != "<nil>" {
			return []string{s}
		}
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s := stringValue(item); s != "" && s != "<nil>" {
			out = append(out, s)
		}
	}
	return out
}
