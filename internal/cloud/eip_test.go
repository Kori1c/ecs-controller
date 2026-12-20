package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Kori1c/ecs-controller/internal/app"
)

func TestIsStopChargingUnsupported(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"deadline", context.DeadlineExceeded, false},
		{"canceled", context.Canceled, false},
		{"network-err", errors.New("connection reset by peer"), false},
		{"api-nostock", &APIError{Code: "OperationDenied.NoStock", Message: "no stock"}, true},
		{"api-chargetype", &APIError{Code: "ChargeTypeViolation", Message: "not allowed"}, true},
		{"api-unsupported", &APIError{Code: "UnsupportedFeature", Message: "StopCharging not supported"}, true},
		{"api-other", &APIError{Code: "InternalError", Message: "try again"}, false},
	}
	for _, tc := range cases {
		if got := IsStopChargingUnsupported(tc.err); got != tc.want {
			t.Fatalf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestInspectAllocateAndSoftFuseRPCs(t *testing.T) {
	var actions []string
	var allocParams map[string]string
	var modifyParams map[string]string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		act := q.Get("Action")
		actions = append(actions, act)
		w.Header().Set("Content-Type", "application/json")
		switch act {
		case "DescribeEipAddresses":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"EipAddresses": map[string]any{
					"EipAddress": []map[string]any{{
						"AllocationId":       "eip-old",
						"IpAddress":          "47.242.1.10",
						"RegionId":           "cn-hongkong",
						"ISP":                "BGP_PRO",
						"Netmode":            "public",
						"InternetChargeType": "PayByTraffic",
						"InstanceChargeType": "PostPaid",
						"Bandwidth":          200,
						"ResourceGroupId":    "rg-123",
						"BandwidthPackageId": "cbwp-999",
					}},
				},
			})
		case "AllocateEipAddress":
			allocParams = map[string]string{
				"ISP":             q.Get("ISP"),
				"Bandwidth":       q.Get("Bandwidth"),
				"ResourceGroupId": q.Get("ResourceGroupId"),
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"AllocationId": "eip-new",
				"EipAddress":   "47.242.1.20",
			})
		case "AddCommonBandwidthPackageIp", "RemoveCommonBandwidthPackageIp", "AuthorizeSecurityGroupEgress":
			_ = json.NewEncoder(w).Encode(map[string]any{"RequestId": "req-ok"})
		case "DescribeInstances":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Instances": map[string]any{
					"Instance": []map[string]any{{
						"InstanceId":       "i-abc",
						"VpcAttributes":    map[string]any{"VpcId": "vpc-1"},
						"SecurityGroupIds": map[string]any{"SecurityGroupId": []string{"sg-orig-1", "sg-orig-2"}},
					}},
				},
			})
		case "DescribeSecurityGroups":
			_ = json.NewEncoder(w).Encode(map[string]any{"SecurityGroups": map[string]any{"SecurityGroup": []any{}}})
		case "CreateSecurityGroup":
			_ = json.NewEncoder(w).Encode(map[string]any{"SecurityGroupId": "sg-block"})
		case "ModifyInstanceAttribute":
			modifyParams = map[string]string{
				"SecurityGroupIds.1": q.Get("SecurityGroupIds.1"),
				"SecurityGroupIds.2": q.Get("SecurityGroupIds.2"),
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"RequestId": "req-mod"})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	}))
	defer srv.Close()

	svc := &Service{
		ECS: &RPCClient{Endpoint: srv.URL, AccessKey: "ak", Secret: "sk", Version: "2014-05-26", Product: "Ecs"},
		EIP: &RPCClient{Endpoint: srv.URL, AccessKey: "ak", Secret: "sk", Version: "2016-04-28", Product: "Vpc"},
	}

	ctx := context.Background()
	prof, err := svc.InspectEIPProfile(ctx, "cn-hongkong", "eip-old")
	if err != nil {
		t.Fatalf("InspectEIPProfile: %v", err)
	}
	if prof.ISP != "BGP_PRO" || prof.Bandwidth != 200 || prof.BandwidthPackageID != "cbwp-999" {
		t.Fatalf("unexpected profile: %+v", prof)
	}

	allocID, ip, err := svc.AllocateEIPWithProfile(ctx, EIPAllocateOptions{
		RegionID:        "cn-hongkong",
		ISP:             prof.ISP,
		Bandwidth:       "200",
		ResourceGroupID: prof.ResourceGroupID,
	})
	if err != nil || allocID != "eip-new" || ip != "47.242.1.20" {
		t.Fatalf("AllocateEIPWithProfile=(%q,%q,%v)", allocID, ip, err)
	}
	if allocParams["ISP"] != "BGP_PRO" || allocParams["Bandwidth"] != "200" || allocParams["ResourceGroupId"] != "rg-123" {
		t.Fatalf("expected profile fields preserved, got %+v", allocParams)
	}

	if err := svc.AddCommonBandwidthPackageIP(ctx, "cn-hongkong", "cbwp-999", allocID); err != nil {
		t.Fatal(err)
	}
	if err := svc.RemoveCommonBandwidthPackageIP(ctx, "cn-hongkong", "cbwp-999", "eip-old"); err != nil {
		t.Fatal(err)
	}

	vpcID, origSGs, err := svc.DescribeInstanceSecurityGroups(ctx, "cn-hongkong", "i-abc")
	if err != nil || vpcID != "vpc-1" || len(origSGs) != 2 {
		t.Fatalf("DescribeInstanceSecurityGroups=(%q,%v,%v)", vpcID, origSGs, err)
	}
	blockSG, err := svc.EnsureBlockSecurityGroup(ctx, "cn-hongkong", vpcID)
	if err != nil || blockSG != "sg-block" {
		t.Fatalf("EnsureBlockSecurityGroup=(%q,%v)", blockSG, err)
	}
	payloadRaw, _ := json.Marshal(SoftFuseBackup{VPCID: vpcID, OrigSGs: origSGs, BlockSGID: blockSG})
	restoredIP, summary, err := RestoreSoftFuse(ctx, svc, app.Account{
		RegionID:        "cn-hongkong",
		InstanceID:      "i-abc",
		SoftFuseState:   "sg",
		SoftFusePayload: string(payloadRaw),
	})
	if err != nil || restoredIP != "" || !strings.Contains(summary, "2 个") {
		t.Fatalf("RestoreSoftFuse=(%q,%q,%v)", restoredIP, summary, err)
	}
	if modifyParams["SecurityGroupIds.1"] != "sg-orig-1" || modifyParams["SecurityGroupIds.2"] != "sg-orig-2" {
		t.Fatalf("unexpected restored SGs: %+v", modifyParams)
	}
}
