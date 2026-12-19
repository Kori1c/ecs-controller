package server

import (
	"context"
	"github.com/Kori1c/ecs-controller/internal/app"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRemoteDestinations(t *testing.T) {
	for _, provider := range []string{"webdav", "s3"} {
		t.Run(provider, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "PUT" || r.URL.Path != "/bucket/archive.ecsbkp" || r.Header.Get("If-None-Match") != "*" {
					t.Error("incorrect upload")
				}
				if provider == "webdav" {
					u, p, ok := r.BasicAuth()
					if !ok || u != "demo" || p != "example" {
						t.Error("webdav credentials")
					}
				} else if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") || r.Header.Get("X-Amz-Content-Sha256") == "" {
					t.Error("missing signature")
				}
				data, _ := io.ReadAll(r.Body)
				if string(data) != "encrypted" {
					t.Error("body changed")
				}
				w.WriteHeader(201)
			}))
			defer server.Close()
			dest := backupDestination{Provider: provider, URL: server.URL + "/bucket/", Region: "us-east-1", User: "demo", Secret: "example", Password: "example-test", Time: "03:00"}
			if err := dest.upload(context.Background(), server.Client(), "archive.ecsbkp", []byte("encrypted"), time.Now()); err != nil {
				t.Fatal(err)
			}
			dest.URL = "http://example.org"
			if dest.validate() == nil {
				t.Fatal("plain HTTP accepted")
			}
		})
	}
}
func TestSavedIntegrationsAndSimulation(t *testing.T) {
	srv, st := logsTestServer(t)
	data := map[string]any{"RemoteBackup": map[string]any{"provider": "webdav", "user": "demo", "secret": "fixture-only", "password": "example-only", "url": "https://example.invalid/backups", "time": "06:00"}, "Ddns": map[string]any{"provider": "dnspod", "dnspod": map[string]any{"id": "test", "secret": "fixture-only"}}}
	if err := srv.saveConfig(data); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"backup_secret", "backup_password", "ddns_secret_dnspod"} {
		if !strings.HasPrefix(st.GetSetting(k, ""), "ENC1") {
			t.Fatal(k)
		}
	}
	if st.GetSetting("backup_enabled", "") != "0" || st.GetSetting("ddns_enabled", "") != "0" {
		t.Fatal("unexpected opt-in")
	}
	if err := st.SaveGroups([]app.AccountGroup{{GroupKey: "g", AccessKeyID: "a", RegionID: "cn-hongkong", MaxTraffic: 200}}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertAccount(app.Account{GroupKey: "g", AccessKeyID: "a", InstanceID: "i-test", RegionID: "cn-hongkong", InstanceStatus: "Running", MaxTraffic: 200}); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, logsRequest("POST", "/?action=simulate_traffic", `{"groupKey":"g","used":190}`, true))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "停机并通知") {
		t.Fatal(w.Body.String())
	}
	list, _ := st.LoadAccounts(false)
	if len(list) != 1 || list[0].InstanceStatus != "Running" || list[0].ScheduleBlockedByTraffic {
		t.Fatal("preview changed state")
	}
	w = httptest.NewRecorder()
	srv.config(w)
	if strings.Contains(w.Body.String(), "fixture-only") || strings.Contains(w.Body.String(), "example-only") {
		t.Fatal("not masked")
	}
}
