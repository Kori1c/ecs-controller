package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Kori1c/ecs-controller/internal/app"
	"net"
	"strconv"
	"strings"
	"time"
)

func (w *Worker) conflict(g app.RotationGroup) error {
	var n int
	if err := w.Store.DB.QueryRow(`SELECT count(*) FROM rotation_members m JOIN rotation_members x ON m.account_id=x.account_id AND m.rotation_id<>x.rotation_id JOIN rotation_groups g ON x.rotation_id=g.id WHERE g.enabled=1 AND m.rotation_id=?`, g.ID).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("同一成员被多个调度组占用，已暂停换班")
	}
	if g.DomainRecord != "" {
		root := strings.Trim(w.Store.GetSetting("ddns_domain", ""), ".")
		normalize := func(v string) string {
			v = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(v), "."))
			if !strings.Contains(v, ".") {
				v += "." + strings.ToLower(root)
			}
			return v
		}
		groups, err := w.Store.ListRotationGroups()
		if err != nil {
			return err
		}
		for _, other := range groups {
			if other.ID != g.ID && other.Enabled && other.DomainRecord != "" && normalize(g.DomainRecord) == normalize(other.DomainRecord) {
				return fmt.Errorf("共享域名有多个调度组，暂停切换")
			}
		}
	}
	return nil
}
func (w *Worker) simulateGroup(g app.RotationGroup, note string) (string, error) {
	_ = w.Store.SetSetting(fmt.Sprint("plan_", g.ID), note)
	return "模拟 · " + note, nil
}
func probeService(ctx context.Context, addr string, port int) error {
	if port == 0 {
		return nil
	}
	ip := net.ParseIP(addr)
	if ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || port < 1 || port > 65535 {
		return fmt.Errorf("业务检查需要实例的公网地址及有效端口")
	}
	d := net.Dialer{Timeout: 3 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(port)))
	if err != nil {
		return fmt.Errorf("业务端口 %d 未就绪，保留旧机", port)
	}
	return conn.Close()
}

type cut struct {
	From, To, Due, Revision int64
	IP, OldIP               string
}

func cutKey(id int64) string { return fmt.Sprint("cut_", id) }
func (w *Worker) beginCut(g app.RotationGroup, old, target app.Account, now time.Time) (string, error) {
	data, _ := json.Marshal(cut{old.ID, target.ID, now.Unix() + int64(g.Plan.Grace), g.UpdatedAt, target.PublicIP, old.PublicIP})
	err := w.Store.SetSetting(cutKey(g.ID), string(data))
	return "已切换，等待缓冲后复核", err
}
func (w *Worker) resumeCut(ctx context.Context, g app.RotationGroup, all map[int64]app.Account, now time.Time, mode string) (string, bool, error) {
	var p cut
	raw := w.Store.GetSetting(cutKey(g.ID), "")
	if raw == "" {
		return "", false, nil
	}
	if json.Unmarshal([]byte(raw), &p) != nil || g.UpdatedAt != p.Revision {
		return "", true, fmt.Errorf("缓冲期间配置已变更，请确认后重新保存")
	}
	if now.Unix() < p.Due {
		return "等待交接复核", true, nil
	}
	a, ok := all[p.To]
	old, prev := all[p.From]
	if !prev || w.passive(p.From, now) || w.passive(p.To, now) {
		return "", true, fmt.Errorf("交接成员已变更或暂停，保留现状")
	}
	good := ok && !w.Store.StopBlocked(a.ID) && !a.AutoStartBlocked && !a.ProtectionSuspended && !a.ScheduleBlockedByTraffic && a.SoftBreakerState == ""
	if good {
		c := w.clientForAccount(a)
		if c == nil {
			return "", true, fmt.Errorf("无法复核目标")
		}
		v, err := c.DescribeInstance(ctx, a.RegionID, a.InstanceID)
		good = err == nil && v != nil && v.Status == "Running" && (p.IP == "" || v.PublicIP == p.IP) && probeService(ctx, p.IP, g.Plan.Port) == nil
	}
	if !good {
		if w.Store.StopBlocked(old.ID) || old.InstanceStatus != "Running" || old.AutoStartBlocked || old.PublicIP != p.OldIP || old.ScheduleBlockedByTraffic || old.SoftBreakerState != "" || probeService(ctx, p.OldIP, g.Plan.Port) != nil {
			return "", true, fmt.Errorf("新旧服务均无法确认，保留现状，请人工接管")
		}
		if g.DomainRecord != "" {
			if p.OldIP == "" {
				return "", true, fmt.Errorf("回滚缺少原地址")
			}
			if err := w.syncRotationDNS(ctx, g, []string{p.OldIP}); err != nil {
				return "", true, err
			}
		}
		if err := w.Store.UpdateRotationActive(g.ID, old.ID, "复核失败，已退回原节点", now); err != nil {
			return "", true, err
		}
		_ = w.Store.SetSetting(cutKey(g.ID), "")
		w.signal(ctx, "换班已回滚", g.Name+" 请检查接班服务")
		return "已回滚", true, nil
	}
	shouldStopOld := g.Mode == "shift" || g.Mode == "runtime"
	if g.Mode == "balance" {
		for _, m := range g.Members {
			if m.AccountID == old.ID && m.OffAction == "stop" {
				shouldStopOld = true
				break
			}
		}
	}
	if shouldStopOld && old.InstanceStatus == "Running" && !old.AutoStartBlocked {
		c := w.clientForAccount(old)
		if c == nil {
			return "", true, fmt.Errorf("原节点无法确认")
		}
		oldCopy := old
		if _, err := w.stopInstancePreferred(ctx, c, &oldCopy, mode, false); err != nil {
			return "", true, err
		}
		_ = w.Store.SetInstanceStatus(old.ID, "Stopping")
		w.markRotationAwaiting(g.ID, now)
	}
	if err := w.Store.UpdateRotationActive(g.ID, a.ID, "业务复核通过", now); err != nil {
		return "", true, err
	}
	return "交接完成", true, w.Store.SetSetting(cutKey(g.ID), "")
}
