package worker

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/notify"
	"github.com/Kori1c/ecs-controller/internal/store"
)

type EIPConfigItem struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
}

type EIPPreviewResult struct {
	AccountID    int64           `json:"accountId"`
	InstanceID   string          `json:"instanceId"`
	InstanceName string          `json:"instanceName"`
	Profile      app.EIPProfile  `json:"profile"`
	Items        []EIPConfigItem `json:"items"`
	BoundDomains []string        `json:"boundDomains"`
	Warnings     []string        `json:"warnings"`
	CanReplace   bool            `json:"canReplace"`
	BlockReason  string          `json:"blockReason,omitempty"`
	ConfirmToken string          `json:"confirmToken,omitempty"`
	ExpiresAt    int64           `json:"expiresAt,omitempty"`
}

var (
	eipWake   = make(chan struct{}, 1)
	eipTaskMu sync.Mutex
)

func signEIPPreview(key [32]byte, accountID int64, p app.EIPProfile, expiresAt int64) string {
	mac := hmac.New(sha256.New, key[:])
	payload := strings.Join([]string{
		strconv.FormatInt(accountID, 10),
		p.AllocationID,
		p.IPAddress,
		p.RegionID,
		p.ISP,
		p.InternetChargeType,
		p.ChargeType,
		p.Bandwidth,
		p.AllocBandwidth,
		p.BandwidthPackageID,
		p.ResourceGroupID,
		p.Netmode,
		strconv.FormatInt(expiresAt, 10),
	}, "|")
	_, _ = mac.Write([]byte(payload))
	return fmt.Sprintf("%d.%s", expiresAt, hex.EncodeToString(mac.Sum(nil)))
}

func verifyEIPPreviewToken(key [32]byte, token string, accountID int64, p app.EIPProfile, now time.Time) error {
	parts := strings.SplitN(strings.TrimSpace(token), ".", 2)
	if len(parts) != 2 {
		return fmt.Errorf("确认凭证格式无效，请重新核对配置")
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || now.Unix() > exp {
		return fmt.Errorf("配置核对已过期，请刷新预览后重新确认")
	}
	expected := signEIPPreview(key, accountID, p, exp)
	if subtle.ConstantTimeCompare([]byte(token), []byte(expected)) != 1 {
		return fmt.Errorf("云端 EIP 配置已变化，请重新刷新核对后再执行")
	}
	return nil
}

func buildEIPConfigItems(p app.EIPProfile) []EIPConfigItem {
	chargeLabel := p.ChargeType
	switch p.ChargeType {
	case "PostPaid":
		chargeLabel = "按量付费 (PostPaid)"
	case "PrePaid":
		chargeLabel = "包年包月 (PrePaid)"
	}
	netCharge := p.InternetChargeType
	switch p.InternetChargeType {
	case "PayByTraffic":
		netCharge = "按使用流量 (PayByTraffic)"
	case "PayByBandwidth":
		netCharge = "按固定带宽 (PayByBandwidth)"
	}
	pkgVal := "未加入（独立 EIP）"
	pkgBw := "—"
	if p.BandwidthPackageID != "" {
		pkgVal = p.BandwidthPackageID
		if p.BandwidthPackageName != "" {
			pkgVal = p.BandwidthPackageName + " (" + p.BandwidthPackageID + ")"
		}
		if p.BandwidthPackageBandwidth != "" {
			pkgBw = p.BandwidthPackageBandwidth + " Mbps"
		}
	}
	rg := p.ResourceGroupID
	if rg == "" {
		rg = "默认资源组"
	}
	delProt := "未开启"
	if p.DeletionProtection {
		delProt = "已开启"
	}
	return []EIPConfigItem{
		{Key: "ipAddress", Label: "当前公网 IP", Value: firstNonEmpty(p.IPAddress, "—")},
		{Key: "allocationId", Label: "EIP 实例 ID", Value: firstNonEmpty(p.AllocationID, "—")},
		{Key: "regionId", Label: "所属地域", Value: firstNonEmpty(p.RegionID, "—")},
		{Key: "isp", Label: "线路类型 (ISP)", Value: firstNonEmpty(p.ISP, "BGP")},
		{Key: "netmode", Label: "网络类型", Value: firstNonEmpty(p.Netmode, "public")},
		{Key: "chargeType", Label: "实例付费方式", Value: firstNonEmpty(chargeLabel, "PostPaid")},
		{Key: "internetChargeType", Label: "流量计费方式", Value: firstNonEmpty(netCharge, "PayByTraffic")},
		{Key: "bandwidth", Label: "当前生效峰值带宽", Value: firstNonEmpty(p.Bandwidth, "100") + " Mbps"},
		{Key: "allocBandwidth", Label: "新建分配基准带宽", Value: firstNonEmpty(p.AllocBandwidth, p.Bandwidth) + " Mbps"},
		{Key: "bandwidthPackageId", Label: "共享带宽包", Value: pkgVal},
		{Key: "bandwidthPackageBw", Label: "共享带宽包峰值", Value: pkgBw},
		{Key: "resourceGroupId", Label: "资源组 / 删除保护", Value: rg + " · " + delProt},
	}
}

func (w *Worker) inspectAccountEIP(ctx context.Context, a app.Account) (*app.EIPProfile, error) {
	client := w.clientForAccount(a)
	if client == nil {
		return nil, fmt.Errorf("云客户端未配置")
	}
	allocID := strings.TrimSpace(a.EIPAllocationID)
	ipAddr := strings.TrimSpace(a.EIPAddress)
	if ipAddr == "" {
		ipAddr = strings.TrimSpace(a.PublicIP)
	}
	if allocID == "" {
		if netCli, ok := client.(cloud.InstancePublicNetworkClient); ok {
			if nets, err := netCli.DescribeInstancePublicNetworks(ctx, a.RegionID, []string{a.InstanceID}); err == nil {
				if n, exists := nets[a.InstanceID]; exists && n.AllocationID != "" {
					allocID = n.AllocationID
					if n.Address != "" {
						ipAddr = n.Address
					}
				}
			}
		}
	}
	if allocID == "" && a.PublicIPMode != "eip" {
		return nil, nil
	}
	if eipCli, ok := client.(cloud.EIPReplacementClient); ok && allocID != "" {
		prof, err := eipCli.InspectEIPProfile(ctx, a.RegionID, allocID)
		if err != nil {
			return nil, err
		}
		if prof.IPAddress == "" {
			prof.IPAddress = ipAddr
		}
		return prof, nil
	}
	bw := strconv.Itoa(max(a.InternetBandwidth, 1))
	return &app.EIPProfile{
		AllocationID:       allocID,
		IPAddress:          ipAddr,
		RegionID:           a.RegionID,
		ISP:                "BGP",
		InternetChargeType: "PayByTraffic",
		ChargeType:         "PostPaid",
		Bandwidth:          bw,
		AllocBandwidth:     bw,
		Netmode:            "public",
		Status:             "InUse",
		InstanceID:         a.InstanceID,
		InstanceType:       "EcsInstance",
	}, nil
}

func (w *Worker) boundDomainsForAccount(accountID int64) []string {
	seen := map[string]bool{}
	var out []string
	add := func(d string) {
		d = strings.TrimSpace(strings.ToLower(d))
		if d != "" && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	if recs, err := w.Store.ListDNSRecordsForTarget("account", accountID); err == nil {
		for _, r := range recs {
			add(r.Record)
		}
	}
	if groups, err := w.Store.ListRotationGroups(); err == nil {
		for _, g := range groups {
			if g.Enabled && g.ActiveAccountID == accountID {
				for _, d := range g.BoundDomains {
					add(d)
				}
			}
		}
	}
	if w.ddnsEnabled() {
		if a, err := w.Store.Account(accountID, false); err == nil && a != nil {
			all, _ := w.Store.LoadAccounts(false)
			add(w.ddnsRecordName(*a, all))
		}
	}
	return out
}

func (w *Worker) PreviewEIPReplacement(ctx context.Context, accountID int64) (*EIPPreviewResult, error) {
	a, err := w.Store.Account(accountID, false)
	if err != nil || a == nil {
		return nil, fmt.Errorf("实例不存在")
	}
	res := &EIPPreviewResult{
		AccountID:    a.ID,
		InstanceID:   a.InstanceID,
		InstanceName: firstNonEmpty(a.InstanceName, a.Remark, a.InstanceID),
		BoundDomains: w.boundDomainsForAccount(a.ID),
		Warnings:     []string{},
	}
	if a.CloudPresence == "missing" || a.InstanceStatus == "Releasing" {
		res.BlockReason = "实例不存在或正在释放中，无法更换公网 IP"
		return res, nil
	}
	if a.SoftBreakerState != "" {
		res.BlockReason = "实例当前处于预算软熔断保护中，请先恢复后再更换 IP"
		return res, nil
	}
	if existing, _, _ := w.Store.GetLatestEIPReplacement(a.ID); existing != nil && existing.State != "completed" && existing.State != "rolled_back" && existing.State != "failed" {
		if existing.State == "old_kept" {
			res.BlockReason = fmt.Sprintf("该实例有保留中的旧 IP (%s)，请先执行「回退 IP」或「释放旧 IP」", existing.OldIP)
		} else {
			res.BlockReason = "该实例正在执行更换 IP 任务，请等待当前任务完成"
		}
		return res, nil
	}
	prof, err := w.inspectAccountEIP(ctx, *a)
	if err != nil {
		return nil, fmt.Errorf("读取云端 EIP 配置失败: %w", err)
	}
	if prof == nil || prof.AllocationID == "" {
		res.BlockReason = "仅绑定弹性公网 IP (EIP) 的实例支持无损一键更换 IP（当前为实例固定公网 IP）"
		return res, nil
	}
	res.Profile = *prof
	res.Items = buildEIPConfigItems(*prof)

	if strings.EqualFold(prof.ChargeType, "PrePaid") {
		res.BlockReason = "当前 EIP 为包年包月 (PrePaid)，不支持自动换新释放"
		return res, nil
	}
	if prof.HasReservationData {
		res.BlockReason = "当前 EIP 存在未生效变配或续费订单，暂不支持更换"
		return res, nil
	}
	if prof.InstanceID != "" && prof.InstanceID != a.InstanceID {
		res.BlockReason = fmt.Sprintf("云端 EIP 当前绑定实例 (%s) 与本地记录 (%s) 不一致，请先同步实例", prof.InstanceID, a.InstanceID)
		return res, nil
	}
	if prof.DeletionProtection {
		res.Warnings = append(res.Warnings, "当前 EIP 开启了删除保护：若选择「换完立即释放旧 IP」释放步骤将无法删除旧 EIP，建议选择「先保留旧 IP」或先关闭删除保护。")
	}
	if strings.EqualFold(prof.ISP, "BGP_PRO") {
		res.Warnings = append(res.Warnings, "当前线路为 BGP_PRO（精品线路），新购 EIP 同样按 BGP_PRO 申请，不计入普通 BGP 免费 CDT 额度。")
	}
	if prof.BandwidthPackageID != "" {
		res.Warnings = append(res.Warnings, fmt.Sprintf("检测到共享带宽包 %s：新 EIP 绑定后将自动加入同一共享带宽包，旧 EIP 释放前将自动移出带宽包。", prof.BandwidthPackageID))
	}
	if !a.EIPManaged {
		res.Warnings = append(res.Warnings, "当前 EIP 为存量非面板创建的弹性公网 IP，更换后将接管新 EIP。")
	}

	exp := time.Now().Add(5 * time.Minute).Unix()
	res.CanReplace = true
	res.ExpiresAt = exp
	res.ConfirmToken = signEIPPreview(w.Store.EncryptionKey(), a.ID, *prof, exp)
	return res, nil
}

func (w *Worker) StartEIPReplacement(ctx context.Context, accountID int64, keepOld bool, confirmToken string, runImmediate bool) (*app.EIPReplacement, error) {
	if w.DryRun() {
		return nil, fmt.Errorf("当前处于全局模拟演练模式 (Dry-Run)，已拦截云端 EIP 更换操作")
	}
	a, err := w.Store.Account(accountID, false)
	if err != nil || a == nil {
		return nil, fmt.Errorf("实例不存在")
	}
	prof, err := w.inspectAccountEIP(ctx, *a)
	if err != nil {
		return nil, fmt.Errorf("核对云端 EIP 失败: %w", err)
	}
	if prof == nil || prof.AllocationID == "" {
		return nil, fmt.Errorf("实例未绑定弹性公网 IP (EIP)")
	}
	if strings.EqualFold(prof.ChargeType, "PrePaid") {
		return nil, fmt.Errorf("包年包月 EIP 不支持一键更换")
	}
	if err := verifyEIPPreviewToken(w.Store.EncryptionKey(), confirmToken, a.ID, *prof, time.Now()); err != nil {
		return nil, err
	}
	if !keepOld && prof.DeletionProtection {
		return nil, fmt.Errorf("原 EIP 开启了删除保护，请选择「先保留旧 IP」或先在阿里云控制台关闭删除保护")
	}

	dnsSnapshot := map[string]string{}
	if recs, rErr := w.Store.ListDNSRecordsForTarget("account", a.ID); rErr == nil {
		for _, r := range recs {
			dnsSnapshot[strconv.FormatInt(r.ID, 10)] = firstNonEmpty(r.LastIP, prof.IPAddress)
		}
	}

	modeText := "换完自动释放旧 IP"
	if keepOld {
		modeText = "先保留旧 IP（支持一键回退）"
	}
	now := time.Now().Unix()
	task, err := w.Store.CreateEIPReplacement(app.EIPReplacement{
		AccountID:          a.ID,
		InstanceID:         a.InstanceID,
		RegionID:           a.RegionID,
		State:              "preparing",
		KeepOld:            keepOld,
		OldAllocationID:    prof.AllocationID,
		OldIP:              prof.IPAddress,
		BandwidthPackageID: prof.BandwidthPackageID,
		Profile:            *prof,
		Steps: []app.EIPStep{
			{Time: now, Stage: "preparing", Status: "info", Message: fmt.Sprintf("已核对原 EIP %s (%s)，模式：%s", prof.IPAddress, prof.AllocationID, modeText)},
		},
	}, dnsSnapshot)
	if err != nil {
		return nil, err
	}

	if runImmediate {
		w.driveEIPReplacement(ctx, task.ID)
		updated, _, _ := w.Store.GetEIPReplacementByID(task.ID)
		if updated != nil {
			return updated, nil
		}
	} else {
		w.wakeEIPRunner()
	}
	return task, nil
}

func (w *Worker) RollbackEIPReplacement(ctx context.Context, accountID int64, runImmediate bool) (*app.EIPReplacement, error) {
	if w.DryRun() {
		return nil, fmt.Errorf("当前处于全局模拟演练模式 (Dry-Run)，已拦截回退操作")
	}
	task, snap, err := w.Store.GetLatestEIPReplacement(accountID)
	if err != nil || task == nil {
		return nil, fmt.Errorf("未找到可回退的换 IP 记录")
	}
	if task.State != "old_kept" {
		return nil, fmt.Errorf("仅处于「旧 IP 已保留」状态的任务可回退（当前状态：%s）", task.State)
	}
	task.State = "rolling_back"
	task.Attempts = 0
	task.RetryAt = 0
	task.LastError = ""
	task.Steps = append(task.Steps, app.EIPStep{
		Time:    time.Now().Unix(),
		Stage:   "rolling_back",
		Status:  "info",
		Message: fmt.Sprintf("开始回退至旧 EIP %s (%s)，并释放新 EIP %s", task.OldIP, task.OldAllocationID, task.NewIP),
	})
	if err := w.Store.SaveEIPReplacement(*task, snap); err != nil {
		return nil, err
	}
	if runImmediate {
		w.driveEIPReplacement(ctx, task.ID)
		updated, _, _ := w.Store.GetEIPReplacementByID(task.ID)
		if updated != nil {
			return updated, nil
		}
	} else {
		w.wakeEIPRunner()
	}
	return task, nil
}

func (w *Worker) ReleaseRetainedOldEIP(ctx context.Context, accountID int64, runImmediate bool) (*app.EIPReplacement, error) {
	if w.DryRun() {
		return nil, fmt.Errorf("当前处于全局模拟演练模式 (Dry-Run)，已拦截释放操作")
	}
	task, snap, err := w.Store.GetLatestEIPReplacement(accountID)
	if err != nil || task == nil {
		return nil, fmt.Errorf("未找到待释放旧 IP 的记录")
	}
	if task.State != "old_kept" {
		return nil, fmt.Errorf("当前状态 (%s) 无待释放的保留旧 IP", task.State)
	}
	task.State = "releasing_old"
	task.Attempts = 0
	task.RetryAt = 0
	task.LastError = ""
	task.Steps = append(task.Steps, app.EIPStep{
		Time:    time.Now().Unix(),
		Stage:   "releasing_old",
		Status:  "info",
		Message: fmt.Sprintf("确认新 IP 正常，开始释放保留的旧 EIP %s (%s)", task.OldIP, task.OldAllocationID),
	})
	if err := w.Store.SaveEIPReplacement(*task, snap); err != nil {
		return nil, err
	}
	if runImmediate {
		w.driveEIPReplacement(ctx, task.ID)
		updated, _, _ := w.Store.GetEIPReplacementByID(task.ID)
		if updated != nil {
			return updated, nil
		}
	} else {
		w.wakeEIPRunner()
	}
	return task, nil
}

func (w *Worker) wakeEIPRunner() {
	select {
	case eipWake <- struct{}{}:
	default:
	}
}

func (w *Worker) watchEIPReplacements(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	// Run once on startup to resume any interrupted replacement state machine!
	w.processDueEIPReplacements(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-eipWake:
		}
		w.processDueEIPReplacements(ctx)
	}
}

func (w *Worker) processDueEIPReplacements(ctx context.Context) {
	if w.Store == nil || w.DryRun() {
		return
	}
	due, err := w.Store.ListDueEIPReplacements(time.Now().Unix())
	if err != nil || len(due) == 0 {
		return
	}
	for _, item := range due {
		if ctx.Err() != nil {
			return
		}
		w.driveEIPReplacement(ctx, item.ID)
	}
}

func (w *Worker) DriveEIPReplacement(ctx context.Context, id int64) {
	w.driveEIPReplacement(ctx, id)
}

func (w *Worker) driveEIPReplacement(ctx context.Context, id int64) {
	eipTaskMu.Lock()
	defer eipTaskMu.Unlock()
	for step := 0; step < 8; step++ {
		if ctx.Err() != nil {
			return
		}
		task, snap, err := w.Store.GetEIPReplacementByID(id)
		if err != nil || task == nil || !store.IsActiveEIPState(task.State) {
			return
		}
		if task.RetryAt > time.Now().Unix() {
			return
		}
		stepErr := w.executeEIPStep(ctx, task, snap)
		if stepErr != nil {
			task.Attempts++
			task.LastError = stepErr.Error()
			if task.Attempts >= 5 {
				prevStage := task.State
				task.State = "failed"
				task.RetryAt = 0
				task.Steps = append(task.Steps, app.EIPStep{
					Time:    time.Now().Unix(),
					Stage:   prevStage,
					Status:  "error",
					Message: fmt.Sprintf("连续重试 %d 次失败，任务已中止：%s（请核对阿里云控制台 EIP 绑定状态）", task.Attempts, stepErr.Error()),
				})
				_ = w.Store.SaveEIPReplacement(*task, snap)
				w.Store.AddLog("error", fmt.Sprintf("实例 %s 更换 IP 失败 (%s): %v", task.InstanceID, prevStage, stepErr))
				w.signal(ctx, "公网 IP 更换未完成", fmt.Sprintf("实例 %s 在 %s 阶段失败：%v", task.InstanceID, prevStage, stepErr))
				return
			}
			backoff := int64(10 * task.Attempts)
			task.RetryAt = time.Now().Unix() + backoff
			task.Steps = append(task.Steps, app.EIPStep{
				Time:    time.Now().Unix(),
				Stage:   task.State,
				Status:  "warn",
				Message: fmt.Sprintf("步骤异常（%d/5），%d 秒后自动重试：%s", task.Attempts, backoff, stepErr.Error()),
			})
			_ = w.Store.SaveEIPReplacement(*task, snap)
			return
		}
		task.Attempts = 0
		task.RetryAt = 0
		task.LastError = ""
		_ = w.Store.SaveEIPReplacement(*task, snap)
		if !store.IsActiveEIPState(task.State) {
			return
		}
	}
}

func (w *Worker) executeEIPStep(ctx context.Context, task *app.EIPReplacement, snap map[string]string) error {
	a, err := w.Store.Account(task.AccountID, false)
	if err != nil || a == nil {
		return fmt.Errorf("本地实例记录不存在")
	}
	client := w.clientForAccount(*a)
	if client == nil {
		return fmt.Errorf("云客户端未配置")
	}

	addStep := func(stage, status, msg string) {
		task.Steps = append(task.Steps, app.EIPStep{
			Time:    time.Now().Unix(),
			Stage:   stage,
			Status:  status,
			Message: msg,
		})
	}

	switch task.State {
	case "preparing":
		addStep("preparing", "ok", fmt.Sprintf("环境就绪，暂停单机自动策略，准备按原模板 (%s / %s Mbps) 申请新 EIP", firstNonEmpty(task.Profile.ISP, "BGP"), firstNonEmpty(task.Profile.AllocBandwidth, task.Profile.Bandwidth)))
		task.State = "allocating"
		return nil

	case "allocating":
		if task.NewAllocationID == "" {
			var newAlloc, newIP string
			if eipCli, ok := client.(cloud.EIPReplacementClient); ok {
				newAlloc, newIP, err = eipCli.AllocateEIPWithProfile(ctx, cloud.EIPAllocateOptions{
					RegionID:           task.RegionID,
					Bandwidth:          firstNonEmpty(task.Profile.AllocBandwidth, task.Profile.Bandwidth, "5"),
					ISP:                task.Profile.ISP,
					Netmode:            task.Profile.Netmode,
					InternetChargeType: "PayByTraffic",
					InstanceChargeType: "PostPaid",
					ResourceGroupID:    task.Profile.ResourceGroupID,
					Name:               task.Profile.Name,
					ClientToken:        task.ClientToken,
				})
			} else {
				bw, _ := strconv.Atoi(firstNonEmpty(task.Profile.AllocBandwidth, task.Profile.Bandwidth, "100"))
				newAlloc, newIP, err = allocateEIP(ctx, client, task.RegionID, max(bw, 1))
			}
			if err != nil {
				return fmt.Errorf("申请新 EIP 失败: %w", err)
			}
			task.NewAllocationID = newAlloc
			task.NewIP = newIP
		}
		if adv, ok := client.(cloud.AdvancedInstanceClient); ok {
			_ = adv.WaitEIPStatus(ctx, task.RegionID, task.NewAllocationID, "Available", 20*time.Second)
		}
		addStep("allocating", "ok", fmt.Sprintf("已分配新 EIP：%s (%s)", task.NewIP, task.NewAllocationID))
		task.State = "switching"
		return nil

	case "switching":
		// 1. Unassociate old EIP (ignore NotFound / already Available).
		if task.OldAllocationID != "" {
			if uErr := client.UnassociateEIP(ctx, task.RegionID, task.OldAllocationID); uErr != nil && !cloud.IsNotFound(uErr) {
				lower := strings.ToLower(uErr.Error())
				if !strings.Contains(lower, "incorrecteipstatus") && !strings.Contains(lower, "available") {
					return fmt.Errorf("解绑旧 EIP 失败: %w", uErr)
				}
			}
			if adv, ok := client.(cloud.AdvancedInstanceClient); ok {
				if wErr := adv.WaitEIPStatus(ctx, task.RegionID, task.OldAllocationID, "Available", 25*time.Second); wErr != nil {
					return fmt.Errorf("等待旧 EIP 解绑完成超时: %w", wErr)
				}
			}
			// If Keeping Old IP and it was in a Shared Bandwidth Package, keep or remove?
			// Note: Leaving old EIP in CBWP while idle costs 0 extra traffic, or removing on release;
			// we only remove from CBWP right before ReleaseEipAddress so rollback remains instant!
		}

		// 2. Associate new EIP to ECS instance.
		if aErr := client.AssociateEIP(ctx, task.RegionID, task.NewAllocationID, task.InstanceID); aErr != nil {
			lower := strings.ToLower(aErr.Error())
			if !strings.Contains(lower, "alreadyassociated") && !strings.Contains(lower, "inuse") {
				return fmt.Errorf("绑定新 EIP 到实例失败: %w", aErr)
			}
		}
		if adv, ok := client.(cloud.AdvancedInstanceClient); ok {
			if wErr := adv.WaitEIPStatus(ctx, task.RegionID, task.NewAllocationID, "InUse", 25*time.Second); wErr != nil {
				return fmt.Errorf("等待新 EIP 绑定生效超时: %w", wErr)
			}
		}

		// 3. Join Shared Bandwidth Package if old EIP belonged to one.
		if task.BandwidthPackageID != "" && !task.NewJoinedPackage {
			if eipCli, ok := client.(cloud.EIPReplacementClient); ok {
				if jErr := eipCli.AddCommonBandwidthPackageIP(ctx, task.RegionID, task.BandwidthPackageID, task.NewAllocationID); jErr != nil {
					return fmt.Errorf("将新 EIP 加入共享带宽包 %s 失败: %w", task.BandwidthPackageID, jErr)
				}
				task.NewJoinedPackage = true
				addStep("switching", "ok", fmt.Sprintf("新 EIP 已加入共享带宽包 %s", task.BandwidthPackageID))
			}
		}

		// 4. Update local account network record.
		if err := w.Store.UpdateNetwork(a.ID, map[string]any{
			"public_ip":         task.NewIP,
			"public_ip_mode":    "eip",
			"eip_allocation_id": task.NewAllocationID,
			"eip_address":       task.NewIP,
			"eip_managed":       true,
		}); err != nil {
			return fmt.Errorf("更新本地网络记录失败: %w", err)
		}
		addStep("switching", "ok", fmt.Sprintf("实例 %s 已切换绑定至新 IP %s", task.InstanceID, task.NewIP))
		task.State = "sync_dns"
		return nil

	case "sync_dns":
		updatedAcc, _ := w.Store.Account(task.AccountID, false)
		if updatedAcc != nil {
			_ = w.syncDDNSAccountForce(ctx, *updatedAcc)
			_ = w.SyncBoundDNSForAccount(ctx, *updatedAcc, true, true)
		}
		addStep("sync_dns", "ok", fmt.Sprintf("已完成关联域名解析校验与同步 -> %s", task.NewIP))
		if task.KeepOld {
			task.State = "old_kept"
			addStep("old_kept", "ok", fmt.Sprintf("新 IP %s 已生效；旧 IP %s (%s) 已按要求保留，可随时回退或释放", task.NewIP, task.OldIP, task.OldAllocationID))
			w.Store.AddLog("info", fmt.Sprintf("实例 %s 已更换公网 IP：%s -> %s（旧 IP 已保留）", task.InstanceID, task.OldIP, task.NewIP))
			w.dispatchEvent(ctx, notify.Event{
				Title:     "公网 IP 已更换（旧 IP 保留）",
				Summary:   fmt.Sprintf("%s 公网 IP 已更换为 %s，旧 IP %s 已保留待确认", accountLabel(*a), task.NewIP, task.OldIP),
				AccountID: accountLabel(*a),
				Text:      fmt.Sprintf("【ECS 控制台】公网 IP 已更换\n实例: %s (%s)\n旧 IP: %s (已保留，注意空置占压费)\n新 IP: %s\n区域: %s", accountLabel(*a), task.InstanceID, task.OldIP, task.NewIP, task.RegionID),
				Fields:    map[string]string{"old_ip": task.OldIP, "new_ip": task.NewIP, "instance_id": task.InstanceID},
			})
			return nil
		}
		task.State = "cleanup_old"
		return nil

	case "cleanup_old", "releasing_old":
		if task.OldAllocationID != "" {
			if task.BandwidthPackageID != "" && !task.OldLeftPackage {
				if eipCli, ok := client.(cloud.EIPReplacementClient); ok {
					if rErr := eipCli.RemoveCommonBandwidthPackageIP(ctx, task.RegionID, task.BandwidthPackageID, task.OldAllocationID); rErr != nil {
						return fmt.Errorf("从共享带宽包移出旧 EIP 失败: %w", rErr)
					}
				}
				task.OldLeftPackage = true
			}
			if rErr := client.ReleaseEIP(ctx, task.RegionID, task.OldAllocationID); rErr != nil && !cloud.IsNotFound(rErr) {
				return fmt.Errorf("释放旧 EIP (%s) 失败: %w", task.OldAllocationID, rErr)
			}
		}
		addStep("completed", "ok", fmt.Sprintf("旧 EIP %s (%s) 已安全释放，全部流程完成", task.OldIP, task.OldAllocationID))
		wasDelayedRelease := task.State == "releasing_old"
		task.State = "completed"
		w.Store.AddLog("info", fmt.Sprintf("实例 %s 更换公网 IP 完成：%s -> %s（旧 EIP 已释放）", task.InstanceID, task.OldIP, task.NewIP))
		if !wasDelayedRelease {
			w.dispatchEvent(ctx, notify.Event{
				Title:     "公网 IP 已更换",
				Summary:   fmt.Sprintf("%s 公网 IP 已更换为 %s，旧 EIP 已释放", accountLabel(*a), task.NewIP),
				AccountID: accountLabel(*a),
				Text:      fmt.Sprintf("【ECS 控制台】公网 IP 已更换\n实例: %s (%s)\n旧 IP: %s (已释放)\n新 IP: %s\n区域: %s", accountLabel(*a), task.InstanceID, task.OldIP, task.NewIP, task.RegionID),
				Fields:    map[string]string{"old_ip": task.OldIP, "new_ip": task.NewIP, "instance_id": task.InstanceID},
			})
		}
		return nil

	case "rolling_back":
		// 1. Detach new EIP.
		if task.NewAllocationID != "" {
			if uErr := client.UnassociateEIP(ctx, task.RegionID, task.NewAllocationID); uErr != nil && !cloud.IsNotFound(uErr) {
				lower := strings.ToLower(uErr.Error())
				if !strings.Contains(lower, "incorrecteipstatus") && !strings.Contains(lower, "available") {
					return fmt.Errorf("解绑新 EIP 失败: %w", uErr)
				}
			}
			if adv, ok := client.(cloud.AdvancedInstanceClient); ok {
				if wErr := adv.WaitEIPStatus(ctx, task.RegionID, task.NewAllocationID, "Available", 25*time.Second); wErr != nil {
					return fmt.Errorf("等待新 EIP 解绑超时: %w", wErr)
				}
			}
		}
		// 2. Re-attach old EIP.
		if aErr := client.AssociateEIP(ctx, task.RegionID, task.OldAllocationID, task.InstanceID); aErr != nil {
			lower := strings.ToLower(aErr.Error())
			if !strings.Contains(lower, "alreadyassociated") && !strings.Contains(lower, "inuse") {
				return fmt.Errorf("重新绑定旧 EIP 失败: %w", aErr)
			}
		}
		if adv, ok := client.(cloud.AdvancedInstanceClient); ok {
			if wErr := adv.WaitEIPStatus(ctx, task.RegionID, task.OldAllocationID, "InUse", 25*time.Second); wErr != nil {
				return fmt.Errorf("等待旧 EIP 重新绑定生效超时: %w", wErr)
			}
		}
		if task.BandwidthPackageID != "" && task.OldLeftPackage {
			if eipCli, ok := client.(cloud.EIPReplacementClient); ok {
				if jErr := eipCli.AddCommonBandwidthPackageIP(ctx, task.RegionID, task.BandwidthPackageID, task.OldAllocationID); jErr != nil {
					return fmt.Errorf("恢复旧 EIP 至共享带宽包失败: %w", jErr)
				}
				task.OldLeftPackage = false
			}
		}
		// 3. Restore local account network fields.
		if err := w.Store.UpdateNetwork(a.ID, map[string]any{
			"public_ip":         task.OldIP,
			"public_ip_mode":    "eip",
			"eip_allocation_id": task.OldAllocationID,
			"eip_address":       task.OldIP,
		}); err != nil {
			return fmt.Errorf("恢复本地网络状态失败: %w", err)
		}
		// 4. Sync DNS back to old IP.
		if updatedAcc, _ := w.Store.Account(task.AccountID, false); updatedAcc != nil {
			_ = w.syncDDNSAccountForce(ctx, *updatedAcc)
			_ = w.SyncBoundDNSForAccount(ctx, *updatedAcc, true, true)
		}
		_ = snap
		// 5. Remove new EIP from CBWP (if joined) and release new EIP.
		if task.NewAllocationID != "" {
			if task.BandwidthPackageID != "" && task.NewJoinedPackage {
				if eipCli, ok := client.(cloud.EIPReplacementClient); ok {
					if rErr := eipCli.RemoveCommonBandwidthPackageIP(ctx, task.RegionID, task.BandwidthPackageID, task.NewAllocationID); rErr != nil {
						return fmt.Errorf("从共享带宽包移出新 EIP 失败: %w", rErr)
					}
					task.NewJoinedPackage = false
				}
			}
			if rErr := client.ReleaseEIP(ctx, task.RegionID, task.NewAllocationID); rErr != nil && !cloud.IsNotFound(rErr) {
				return fmt.Errorf("释放新 EIP (%s) 失败: %w", task.NewAllocationID, rErr)
			}
		}
		addStep("rolled_back", "ok", fmt.Sprintf("已成功回退至原 EIP %s (%s)，新 EIP %s 已释放", task.OldIP, task.OldAllocationID, task.NewIP))
		task.State = "rolled_back"
		w.Store.AddLog("info", fmt.Sprintf("实例 %s 已回退公网 IP 至 %s（新 EIP %s 已释放）", task.InstanceID, task.OldIP, task.NewIP))
		w.dispatchEvent(ctx, notify.Event{
			Title:     "公网 IP 已回退",
			Summary:   fmt.Sprintf("%s 已回退至原公网 IP %s", accountLabel(*a), task.OldIP),
			AccountID: accountLabel(*a),
			Text:      fmt.Sprintf("【ECS 控制台】公网 IP 已回退\n实例: %s (%s)\n当前恢复 IP: %s\n已释放新 IP: %s", accountLabel(*a), task.InstanceID, task.OldIP, task.NewIP),
			Fields:    map[string]string{"old_ip": task.OldIP, "new_ip": task.NewIP, "instance_id": task.InstanceID},
		})
		return nil
	}
	return nil
}
