package worker

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/notify"
	"github.com/Kori1c/ecs-controller/internal/store"
)

var errSpotCooldown = fmt.Errorf("抢占式重建冷却中，稍后重试")

func (w *Worker) rebuildSpot(ctx context.Context, job *store.Job) error {
	var payload struct {
		OldAccountID int64  `json:"oldAccountId"`
		TemplateID   int64  `json:"templateId"`
		Reason       string `json:"reason"`
		Manual       bool   `json:"manual"`
	}
	if err := json.Unmarshal([]byte(job.Payload), &payload); err != nil {
		return err
	}
	tpl, err := w.Store.GetSpotTemplate(payload.TemplateID)
	if err != nil {
		return err
	}
	if tpl == nil {
		return fmt.Errorf("抢占式重建模板 #%d 不存在", payload.TemplateID)
	}
	if payload.OldAccountID == 0 {
		payload.OldAccountID = tpl.AccountID
	}
	if !payload.Manual && w.Store.Paused(payload.OldAccountID, time.Now()) {
		return nil
	}
	if !payload.Manual && (!tpl.Enabled || w.Store.Paused(tpl.AccountID, time.Now()) || w.DryRun()) {
		return nil
	}

	now := time.Now()
	today := app.BillingNow(now).Format("2006-01-02")
	if !payload.Manual {
		if tpl.LastRebuildDate == today && tpl.RebuildsToday >= tpl.MaxRebuildsPerDay {
			w.Store.AddLog("warning", fmt.Sprintf("抢占式模板 #%d 已达今日最大重建次数 (%d)，跳过自动重建", tpl.ID, tpl.MaxRebuildsPerDay))
			return nil
		}
		if tpl.LastRebuildAt > 0 && now.Unix()-tpl.LastRebuildAt < int64(tpl.CooldownSeconds) {
			return errSpotCooldown
		}
	}

	groups, err := w.Store.LoadGroups()
	if err != nil {
		return err
	}
	var group *app.AccountGroup
	for i := range groups {
		if groups[i].GroupKey == tpl.GroupKey {
			group = &groups[i]
			break
		}
	}
	if group == nil {
		return fmt.Errorf("抢占式重建模板关联的账号组 %s 不存在", tpl.GroupKey)
	}
	if group.ScheduleBlockedByTraffic && !payload.Manual {
		w.Store.AddLog("warning", fmt.Sprintf("账号组 %s 处于流量保护封锁中，已取消抢占式自动重建", group.Remark))
		return nil
	}

	client := w.Cloud
	if w.CloudFactory != nil {
		client = w.CloudFactory(*group)
	}
	if client == nil {
		return fmt.Errorf("云客户端未配置")
	}

	region := tpl.RegionID
	if region == "" {
		region = group.RegionID
	}

	if tpl.PublicIPMode != "eip" && tpl.Bandwidth > 100 {
		return fmt.Errorf("普通公网新建带宽超过文档上限，未修改原配置，请核对模板")
	}
	zoneID := tpl.ZoneID
	if zoneID == "" {
		if spotPreflight, ok := client.(cloud.SpotPreflightClient); ok {
			if zones, zErr := spotPreflight.DescribeAvailableZonesWithSpot(ctx, region, tpl.InstanceType, tpl.DiskCategory, tpl.SpotStrategy); zErr == nil && len(zones) > 0 {
				zoneID = stringOr(zones[0], "ZoneId", stringOr(zones[0], "zoneId", ""))
			}
		}
		if zoneID == "" {
			zones, zErr := client.DescribeZones(ctx, region)
			if zErr != nil || len(zones) == 0 {
				_ = w.Store.RecordSpotRebuildAttempt(tpl.ID, 0, "", "", "无可用区库存", now)
				return fmt.Errorf("抢占式重建选择可用区失败: %v", zErr)
			}
			zoneID = stringOr(zones[0], "ZoneId", stringOr(zones[0], "zoneId", ""))
		}
	}

	vpcID, vswitchID, sgID := tpl.VPCID, tpl.VSwitchID, tpl.SecurityGroupID
	if vpcID == "" || vswitchID == "" || sgID == "" {
		if networkClient, ok := client.(cloud.NetworkClient); ok {
			vpcID, vswitchID, sgID, err = networkClient.PrepareNetworkForPort(ctx, region, "192.168.0.0/16", zoneID, tpl.ClientCIDR, tpl.LoginPort)
		} else {
			vpcID, vswitchID, sgID, err = client.PrepareNetwork(ctx, region, "192.168.0.0/16", zoneID, tpl.ClientCIDR)
		}
		if err != nil {
			_ = w.Store.RecordSpotRebuildAttempt(tpl.ID, 0, "", "", err.Error(), now)
			return fmt.Errorf("抢占式重建准备网络失败: %w", err)
		}
	}

	imageID := tpl.ImageID
	if imageID == "" {
		if preflight, ok := client.(cloud.PreflightClient); ok {
			if imgs, iErr := preflight.DescribeImagesForArchitecture(ctx, region, tpl.OSKey, ""); iErr == nil && len(imgs) > 0 {
				imageID = stringOr(imgs[0], "ImageId", stringOr(imgs[0], "imageId", ""))
			}
		}
	}
	if imageID == "" {
		_ = w.Store.RecordSpotRebuildAttempt(tpl.ID, 0, "", "", "未配置可用镜像 ID", now)
		return fmt.Errorf("抢占式重建缺少有效镜像 ID")
	}

	password := tpl.LoginPassword
	if password == "" {
		password = generateSpotPassword()
	}
	instName := tpl.InstanceName
	if instName == "" {
		instName = "spot-" + app.BillingNow(now).Format("0102-1504")
	}

	run, err := client.RunInstances(ctx, cloud.RunRequest{
		RegionID:        region,
		ZoneID:          zoneID,
		InstanceType:    tpl.InstanceType,
		ImageID:         imageID,
		InstanceName:    instName,
		VPCID:           vpcID,
		VSwitchID:       vswitchID,
		SecurityGroupID: sgID,
		Bandwidth:       tpl.Bandwidth,
		DiskSize:        tpl.DiskSize,
		DiskCategory:    tpl.DiskCategory,
		PublicIPMode:    tpl.PublicIPMode,
		Password:        password,
		LoginPort:       tpl.LoginPort,
		ClientToken:     job.JobID,
		SpotStrategy:    tpl.SpotStrategy,
		SpotPriceLimit:  tpl.SpotPriceLimit,
		SpotDuration:    tpl.SpotDuration,
	})
	if err != nil {
		_ = w.Store.RecordSpotRebuildAttempt(tpl.ID, 0, "", "", err.Error(), now)
		return fmt.Errorf("抢占式实例重建失败: %w", err)
	}

	if adv, ok := client.(cloud.AdvancedInstanceClient); ok {
		if waitErr := adv.WaitInstanceReady(ctx, region, run.InstanceID, 45*time.Second); waitErr != nil {
			_ = w.Store.RecordSpotRebuildAttempt(tpl.ID, 0, run.InstanceID, "", waitErr.Error(), now)
			return fmt.Errorf("已创建 %s，但未确认就绪，请核对云端: %w", run.InstanceID, waitErr)
		}
	}

	publicIP := run.PublicIP
	allocID := ""
	eipManaged := false
	if tpl.PublicIPMode == "eip" {
		// Try to re-associate the template's previous EIP if it became Available first.
		rebound := false
		if tpl.EIPAllocationID != "" {
			if adv, ok := client.(cloud.AdvancedInstanceClient); ok {
				if waitErr := adv.WaitEIPStatus(ctx, region, tpl.EIPAllocationID, "Available", 20*time.Second); waitErr != nil {
					w.Store.AddLog("warning", "原 EIP 不可用，跳过复用: "+waitErr.Error())
					tpl.EIPAllocationID = ""
				}
			}
			if tpl.EIPAllocationID != "" && client.AssociateEIP(ctx, region, tpl.EIPAllocationID, run.InstanceID) == nil {
				allocID = tpl.EIPAllocationID
				rebound = true
				if netClient, ok := client.(cloud.InstancePublicNetworkClient); ok {
					if nets, nErr := netClient.DescribeInstancePublicNetworks(ctx, region, []string{run.InstanceID}); nErr == nil {
						if netInfo, exists := nets[run.InstanceID]; exists && netInfo.Address != "" {
							publicIP = netInfo.Address
						}
					}
				}
			}
		}
		if !rebound {
			newAlloc, newIP, allocErr := allocateEIP(ctx, client, region, tpl.Bandwidth)
			if allocErr != nil {
				w.Store.AddLog("warning", "抢占式重建实例成功但分配 EIP 失败: "+allocErr.Error())
			} else if assocErr := client.AssociateEIP(ctx, region, newAlloc, run.InstanceID); assocErr != nil {
				_ = client.ReleaseEIP(ctx, region, newAlloc)
				w.Store.AddLog("warning", "抢占式重建实例成功但绑定 EIP 失败: "+assocErr.Error())
			} else {
				allocID, publicIP, eipManaged = newAlloc, newIP, true
			}
		}
	}

	if publicIP == "" {
		if inst, dErr := client.DescribeInstance(ctx, region, run.InstanceID); dErr == nil && inst != nil && inst.PublicIP != "" {
			publicIP = inst.PublicIP
		}
	}

	account := app.Account{
		AccessKeyID: group.AccessKeyID, AccessKeySecret: group.AccessKeySecret,
		RegionID: region, InstanceID: run.InstanceID, MaxTraffic: group.MaxTraffic,
		ScheduleEnabled: group.ScheduleEnabled, ScheduleMode: group.ScheduleMode,
		ScheduleStartEnabled: group.ScheduleStartEnabled, ScheduleStopEnabled: group.ScheduleStopEnabled,
		StartTime: group.StartTime, StopTime: group.StopTime,
		ScheduleWeekdays: group.ScheduleWeekdays, StartCron: group.StartCron, StopCron: group.StopCron,
		Remark: group.Remark, SiteType: group.SiteType, GroupKey: group.GroupKey,
		InstanceName: instName, InstanceType: tpl.InstanceType,
		InstanceChargeType: "PostPaid", SpotStrategy: tpl.SpotStrategy, SpotPriceLimit: tpl.SpotPriceLimit,
		InternetBandwidth: tpl.Bandwidth, PublicIP: publicIP, PublicIPMode: tpl.PublicIPMode,
		EIPAllocationID: allocID, EIPAddress: map[bool]string{true: publicIP}[tpl.PublicIPMode == "eip"], EIPManaged: eipManaged,
		VPCID: vpcID, VSwitchID: vswitchID, SecurityGroupID: sgID, ZoneID: zoneID,
		InstanceStatus: "Running", HealthStatus: "ok", CloudPresence: "present",
		UpdatedAt: now.Unix(), LastSeenAt: now.Unix(),
	}
	if tpl.PublicIPMode == "eip" && allocID != "" {
		if adv, ok := client.(cloud.AdvancedInstanceClient); ok {
			if err := adv.WaitEIPStatus(ctx, region, allocID, "InUse", 25*time.Second); err != nil {
				publicIP = ""
			}
		}
		if api, ok := client.(cloud.InstancePublicNetworkClient); ok {
			nets, err := api.DescribeInstancePublicNetworks(ctx, region, []string{run.InstanceID})
			if err != nil || nets[run.InstanceID].AllocationID != allocID {
				publicIP = ""
			} else {
				publicIP = nets[run.InstanceID].Address
			}
		}
		account.PublicIP = publicIP
		account.EIPAddress = publicIP
	}
	if (tpl.PublicIPMode == "eip" && allocID == "") || publicIP == "" {
		account.HealthStatus = "error"
		account.AutoStartBlocked = true
		_ = w.Store.UpsertAccount(account)
		reason := "实例已创建，公网地址未确认，请核对绑定。不会重复创建"
		_ = w.Store.RecordSpotRebuildAttempt(tpl.ID, 0, run.InstanceID, allocID, reason, now)
		w.dispatchEvent(ctx, notify.Event{Title: "重建未完成", Summary: reason, Text: run.InstanceID + " " + reason})
		return fmt.Errorf("%s", reason)
	}
	if err := w.Store.UpsertAccount(account); err != nil {
		return err
	}

	// Look up the inserted account ID to re-bind the Spot template cleanly.
	var newAccountID int64
	if loaded, lErr := w.Store.LoadAccounts(false); lErr == nil {
		for _, item := range loaded {
			if item.InstanceID == run.InstanceID && item.GroupKey == group.GroupKey {
				newAccountID = item.ID
				account = item
				break
			}
		}
	}

	if newAccountID == 0 {
		return fmt.Errorf("已创建实例，本地绑定尚未确认")
	}
	if err := w.Store.Rebind(payload.OldAccountID, newAccountID); err != nil {
		_ = w.Store.RecordSpotRebuildAttempt(tpl.ID, newAccountID, run.InstanceID, allocID, err.Error(), now)
		return err
	}
	if err := w.Store.RecordSpotRebuildAttempt(tpl.ID, newAccountID, run.InstanceID, allocID, "", now); err != nil {
		return err
	}
	if err := w.syncDDNSAccount(ctx, account); err != nil {
		return fmt.Errorf("实例已创建，域名未同步: %w", err)
	}
	w.Store.AddLog("info", fmt.Sprintf("抢占式实例已自动重建成功：%s（IP: %s）", run.InstanceID, publicIP))
	reason := strings.TrimSpace(payload.Reason)
	if reason == "" {
		reason = "抢占式实例回收自动重建"
	}
	w.dispatchEvent(ctx, notify.Event{
		Title:     "抢占式实例已自动重建",
		Summary:   fmt.Sprintf("%s 已自动重建为 %s (%s)", group.Remark, run.InstanceID, publicIP),
		AccountID: group.Remark,
		Text: fmt.Sprintf("【ECS 控制台】抢占式实例已自动重建\n原因: %s\n账号组: %s\n新实例 ID: %s\n区域/可用区: %s / %s\n规格: %s\n公网 IP: %s\n时间: %s",
			reason, group.Remark, run.InstanceID, region, zoneID, tpl.InstanceType, publicIP, app.BillingNow(now).Format("2006-01-02 15:04:05")),
		Fields: map[string]string{"instance_id": run.InstanceID, "region": region, "public_ip": publicIP},
	})
	return nil
}

func generateSpotPassword() string {
	var raw [12]byte
	_, _ = rand.Read(raw[:])
	return base64.RawURLEncoding.EncodeToString(raw[:]) + "Aa1!"
}
