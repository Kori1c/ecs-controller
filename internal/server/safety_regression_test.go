package server

import (
	"encoding/json"
	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/store"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSharedCDTDisplay(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err = st.SaveGroups([]app.AccountGroup{{GroupKey: "hk", RegionID: "cn-hongkong", MaxTraffic: 200, AccessKeyID: "test", AccessKeySecret: "test"}, {GroupKey: "sg", RegionID: "ap-southeast-1", MaxTraffic: 200, AccessKeyID: "test", AccessKeySecret: "test"}}); err != nil {
		t.Fatal(err)
	}
	cycle := app.BillingNow(time.Now()).Format("2006-01")
	if err = st.SetSharedBillingCache(cdtScopeKey("test", "cn-hongkong"), "cdt_traffic", cycle, map[string]any{"traffic": 120}); err != nil {
		t.Fatal(err)
	}
	s := New(st, t.TempDir(), "", "test", nil)
	rec := httptest.NewRecorder()
	s.overviewCharts(rec)
	var out struct {
		Bars []struct{ Used, Max float64 } `json:"account_bars"`
	}
	if err = json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	var u, m float64
	for _, b := range out.Bars {
		u += b.Used
		m += b.Max
	}
	if u != 120 || m != 200 {
		t.Errorf("two regions, one pool, additive dashboard data: %g/%g (want 120/200)", u, m)
	}
}
