package worker

import (
	"testing"

	"github.com/Kori1c/ecs-controller/internal/notify"
)

func TestDailySummaryWithWxPusherOnly(t *testing.T) {
	cfg := notify.EventConfig{WxPusherEnabled: true}
	if hasConfiguredNotificationChannel(cfg) {
		t.Fatal("missing token should not enable daily summary")
	}
	cfg.WxPusherSPT = "SPT_example"
	if !hasConfiguredNotificationChannel(cfg) {
		t.Fatal("WxPusher alone should enable daily summary")
	}
	cfg.WxPusherEnabled = false
	if hasConfiguredNotificationChannel(cfg) {
		t.Fatal("disabled channel should not enable daily summary")
	}
}
