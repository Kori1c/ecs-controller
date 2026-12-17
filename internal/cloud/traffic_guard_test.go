package cloud

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestGuardMetricAverageAndDuplicates(t *testing.T) {
	start := int64(1765213200000)
	end := start + 60000
	point := func(ts int64, n any) map[string]any {
		return map[string]any{"timestamp": float64(ts), "Average": n, "Maximum": 1e11}
	}
	good := point(end, 8)
	total, last, n, err := metricTotal([]map[string]any{point(start, 1000), good, good, point(end+1, 1000)}, start, end, 60)
	if err != nil || n != 1 || last != end || total != 60 {
		t.Fatal("wrong delta", total, last, n, err)
	}
	for _, bad := range []any{nil, -1, "NaN", "+Inf", "n/a", 1e20} {
		if _, _, _, err := metricTotal([]map[string]any{point(end, bad)}, start, end, 60); err == nil {
			t.Errorf("accepted invalid average %v", bad)
		}
	}
	if _, _, _, err := metricTotal([]map[string]any{good, point(end, 80)}, start, end, 60); err == nil {
		t.Error("conflicting duplicate")
	}
	if total, _, _, err := metricTotal([]map[string]any{point(end, 0)}, start, end, 60); err != nil || total != 0 {
		t.Error("idle period used spike")
	}
}

func TestGuardHourlyAndMinuteHandoff(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.FixedZone("CST", 8*3600)).UnixMilli()
	hour := time.Hour.Milliseconds()
	for _, tc := range []struct {
		name        string
		end, latest int64
		want        float64
	}{
		{"first hour", minuteMS * 32, 0, 60},
		{"delayed hour", 2*hour + minuteMS, hour, 3660},
		{"complete hour", hour, hour, 3600},
		{"fresh minute", hour + minuteMS, hour, 3660},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := permissionService(func(req *http.Request) (*http.Response, error) {
				q := req.URL.Query()
				left, _ := strconv.ParseInt(q.Get("StartTime"), 10, 64)
				right, _ := strconv.ParseInt(q.Get("EndTime"), 10, 64)
				if q.Get("Namespace") != "acs_ecs_dashboard" || q.Get("Action") != "DescribeMetricList" {
					t.Error("wrong CMS API")
				}
				at := start + tc.end
				if q.Get("Period") == "3600" {
					if left != start || right != start+tc.end/hour*hour || right == left {
						t.Error("incomplete hourly window")
					}
					at = start + tc.latest
				} else if q.Get("Period") != "60" || left != start+tc.latest || right != start+tc.end {
					t.Errorf("gap or overlap: %d / %d", left-start, right-start)
				}
				return permissionResponse(200, map[string]any{"Datapoints": []map[string]any{{"timestamp": at, "Average": 8}}})
			})
			gb, last, _, err := srv.CurrentMonthTraffic(t.Context(), "i-test", "192.0.2.1", start, start+tc.end)
			if gb != tc.want || last != start+tc.end || err != nil {
				t.Error(gb, last, err)
			}
		})
	}
}

const minuteMS int64 = 60 * 1000

func TestGuardUnknownStopAndSignedURL(t *testing.T) {
	calls := 0
	svc := permissionService(func(r *http.Request) (*http.Response, error) {
		calls++
		return nil, context.DeadlineExceeded
	})
	err := svc.StopInstanceWithOptions(t.Context(), "cn-hongkong", "i-test", "StopCharging", false)
	if calls != 1 || !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "Signature") || strings.Contains(err.Error(), "test-key") {
		t.Error("transport leaked signed query or replayed write")
	}
	for _, v := range []any{nil, "", "  ", false, 3} {
		svc = permissionService(func(*http.Request) (*http.Response, error) {
			return permissionResponse(200, map[string]any{"RequestId": v})
		})
		if err := svc.StopInstance(t.Context(), "cn-hongkong", "i-test", "KeepCharging"); err == nil {
			t.Errorf("invalid receipt %v accepted", v)
		}
	}
}
