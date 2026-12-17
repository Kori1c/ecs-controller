package server

import (
	"fmt"
	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/store"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestInsightsControlsAndWidget(t *testing.T) {
	st, e := store.Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	s := New(st, t.TempDir(), "", "token", nil)
	if err := st.UpsertAccount(app.Account{AccessKeyID: "ak-secret", RegionID: "cn-hongkong", InstanceID: "i-secret", PublicIP: "192.0.2.2", InstanceStatus: "Running", InternetBandwidth: 200, GroupKey: "group", MaxTraffic: 200}); err != nil {
		t.Fatal(err)
	}
	all, _ := st.LoadAccounts(false)
	a := all[0]
	key, _, err := st.CreateAPIKey("summary", "widget")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []struct {
		path string
		want int
	}{{"widget/summary", 200}, {"summary", 401}, {"instances", 401}} {
		r := httptest.NewRequest("GET", "/api/v1/"+p.path, nil)
		r.Header.Set("Authorization", "Bearer "+key)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, r)
		if rec.Code != p.want || strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), "192.0.2.") {
			t.Fatal(p.path, rec.Code, rec.Body.String())
		}
	}
	for _, n := range []int{30, 120, 1440, -1, 0} {
		rec := httptest.NewRecorder()
		s.maintenance(rec, map[string]any{"id": float64(a.ID), "minutes": float64(n)})
		if rec.Code != 200 || st.Paused(a.ID, time.Now()) != (n != 0) {
			t.Fatal(n, rec.Body.String())
		}
	}
	for _, n := range []int{30, 90, 180, 365} {
		rec := httptest.NewRecorder()
		s.insights(rec, httptest.NewRequest("GET", "/?days="+fmt.Sprint(n), nil))
		if rec.Code != 200 {
			t.Fatal(n, rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	s.saveInsights(rec, map[string]any{"spot_failover": "1", "dry_run": "1"})
	if rec.Code != 400 || st.GetSetting("dry_run", "0") != "0" {
		t.Fatal("invalid save mutated data")
	}
	rec = httptest.NewRecorder()
	s.saveInsights(rec, map[string]any{"usd_rate": "6.88", "route_traffic": "", "dry_run": "1"})
	if rec.Code != 200 || st.GetSetting("route_traffic", "") != "off" || st.GetSetting("dry_run", "") != "1" {
		t.Fatal("settings")
	}
	rec = httptest.NewRecorder()
	s.ready(rec)
	if rec.Code != 503 {
		t.Fatal("stale health")
	}
	st.SetLastRun()
	st.SetSetting("cycle_bad", "0")
	rec = httptest.NewRecorder()
	s.ready(rec)
	if rec.Code != 200 {
		t.Fatal("fresh health")
	}
}

func TestUnpostedLowerBound(t *testing.T) {
	st, e := store.Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	s := New(st, t.TempDir(), "", "token", nil)
	now := app.BillingNow(time.Now())
	g := app.AccountGroup{GroupKey: "group", AccessKeyID: "key", MaxTraffic: 200, RegionID: "cn-hongkong"}
	a := app.Account{ID: 1, GroupKey: "group", TrafficAPIStatus: "ok", TrafficUsed: 173, InstanceID: "demo", InstanceStatus: "Running"}
	st.SetSetting("traffic_threshold", "95")
	st.SetSharedBillingCache(g.PoolID(), "cdt_traffic", now.Format("2006-01"), map[string]any{"traffic": 165})
	st.Observe(a, now, store.Observation{Mode: "共享带宽 · 按小时主流量", LastGood: now.Unix(), Rate: 10})
	p := s.pools([]app.AccountGroup{g}, []app.Account{a}, nil, now)[0]
	if p.Unposted == nil || *p.Unposted != 8 || p.Used != 173 || p.Headroom != 17 || p.ETA == nil || !p.SharedBandwidth {
		t.Fatalf("%+v", p)
	}
}
