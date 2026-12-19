package worker

import (
	"context"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
)

// Defer scheduled work for multi-instance pools until every member has
// published this cycle's measurements. Independent pools stay on the fast path.
func (w *Worker) sharedMembers(accounts []app.Account) map[int64]bool {
	groups, err := w.Store.LoadGroups()
	if err != nil {
		return nil
	}
	keys := map[string]string{}
	for _, g := range groups {
		keys[g.GroupKey] = g.PoolID()
	}
	first := map[string]int64{}
	shared := map[int64]bool{}
	for _, a := range accounts {
		key := keys[a.GroupKey]
		if key == "" || a.InstanceID == "" || a.CloudPresence == "missing" {
			continue
		}
		if id, ok := first[key]; ok {
			shared[id], shared[a.ID] = true, true
		} else {
			first[key] = a.ID
		}
	}
	return shared
}

func (w *Worker) completeSharedChecks(ctx context.Context, shared map[int64]bool, now time.Time, threshold float64, action, mode string, keep, monthly bool) {
	if len(shared) == 0 || ctx.Err() != nil {
		return
	}
	all, err := w.Store.LoadAccounts(false)
	if err != nil {
		return
	}
	for _, a := range all {
		if !shared[a.ID] || a.CloudPresence == "missing" || a.InstanceStatus == "Releasing" || a.HealthStatus == "error" || a.InstanceStatus == "Stopping" {
			continue
		}
		client := w.clientForAccount(a)
		if client == nil {
			continue
		}
		w.runCachedAutomation(ctx, client, &a, now, threshold, action, mode, keep, monthly)
	}
}

// Accept a normal shared-pool crossing from two consecutive sets of raw CMS
// measurements. Duplicate credentials for an ECS cannot add a second copy.
func (w *Worker) sharedCrossing(a app.Account, now time.Time, line float64) bool {
	all, err := w.Store.LoadAccounts(false)
	if err != nil {
		return false
	}
	key := w.poolID(a)
	if key == "" {
		return false
	}
	seen := map[string]bool{}
	var prev, total float64
	month := app.BillingNow(now).Format("2006-01")
	maxAge := max(w.Store.Interval()*2, 180)
	for _, m := range all {
		if m.CloudPresence == "missing" || m.InstanceID == "" || w.poolID(m) != key || w.Store.Fixed(m.ID) {
			continue
		}
		id := m.RegionID + "|" + m.InstanceID
		if seen[id] {
			continue
		}
		o := w.Store.Observation(m.ID)
		if o.Month != month || len(o.Window) < 2 || o.CMSAt > now.Unix() || now.Unix()-o.CMSAt > maxAge {
			continue
		}
		p, q := o.Window[len(o.Window)-2], o.Window[len(o.Window)-1]
		if p.Source != "CMS" || q.Source != "CMS" || p.At >= q.At || q.At != o.CMSAt || q.GB != o.CMSGB || q.GB < p.GB {
			continue
		}
		seen[id] = true
		prev += p.GB
		total += q.GB
	}
	return len(seen) >= 2 && total >= line && prev >= .90*line && total-prev < .15*line
}
