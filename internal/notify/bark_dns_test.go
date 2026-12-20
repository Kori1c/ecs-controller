package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestBarkNormalizationAndSend(t *testing.T) {
	base, key := NormalizeBarkEndpoint("", "https://bark.example.com/mykey123")
	if base != "https://bark.example.com" || key != "mykey123" {
		t.Fatalf("NormalizeBarkEndpoint got (%q, %q)", base, key)
	}

	var gotPath, gotAuth string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":200,"message":"success"}`))
	}))
	defer srv.Close()

	err := SendBark(context.Background(), BarkConfig{
		Enabled:   true,
		ServerURL: srv.URL,
		DeviceKey: "dk999",
		Group:     "ECS",
		Sound:     "bell",
		BasicUser: "alice",
		BasicPass: "s3cr3t",
	}, "测试标题", "测试内容")
	if err != nil {
		t.Fatalf("SendBark: %v", err)
	}
	if gotPath != "/dk999" || !strings.HasPrefix(gotAuth, "Basic ") || gotBody["group"] != "ECS" || gotBody["sound"] != "bell" {
		t.Fatalf("unexpected Bark request: path=%q auth=%q body=%+v", gotPath, gotAuth, gotBody)
	}
}

func TestSplitChatIDsAndMultiChannelDispatch(t *testing.T) {
	ids := SplitChatIDs("1001, 1002，1003\n1002")
	if len(ids) != 3 || ids[0] != "1001" || ids[1] != "1002" || ids[2] != "1003" {
		t.Fatalf("unexpected SplitChatIDs: %v", ids)
	}

	var mu sync.Mutex
	var barkHits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		barkHits++
		mu.Unlock()
		_, _ = w.Write([]byte(`{"code":200,"message":"success"}`))
	}))
	defer srv.Close()

	d := Dispatcher{Config: EventConfig{
		BarkEnabled:   true,
		BarkServerURL: srv.URL,
		BarkDeviceKey: "dev-key",
	}}
	if err := d.Dispatch(context.Background(), Event{Title: "Hi", Summary: "Body"}); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if barkHits != 1 {
		t.Fatalf("barkHits=%d, want 1", barkHits)
	}
}

func TestMultiProviderDNSValidationAndSync(t *testing.T) {
	ctx := context.Background()
	if err := SyncARecord(ctx, DNSConfig{Provider: "alidns", Domain: "example.com", AccessID: "id", Secret: "sk"}, "@", ""); err == nil {
		t.Fatal("empty IP must be rejected")
	}
	if err := SyncARecord(ctx, DNSConfig{Provider: "alidns", Domain: "example.com", AccessID: "id", Secret: "sk"}, "@", "192.168.1.10"); err == nil {
		t.Fatal("private IP must be rejected")
	}

	fqdn, rr, err := SplitHostname("example.com", "@")
	if err != nil || fqdn != "example.com" || rr != "@" {
		t.Fatalf("SplitHostname root=(%q,%q,%v)", fqdn, rr, err)
	}

	var aliActions []string
	aliSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		act := r.URL.Query().Get("Action")
		aliActions = append(aliActions, act)
		switch act {
		case "DescribeDomainRecords":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"DomainRecords": map[string]any{
					"Record": []map[string]any{{"RecordId": "rec-1", "RR": "@", "Type": "A", "Value": "1.1.1.1"}},
				},
			})
		case "UpdateDomainRecord":
			_ = json.NewEncoder(w).Encode(map[string]any{"RecordId": "rec-1"})
		}
	}))
	defer aliSrv.Close()

	if err := SyncARecord(ctx, DNSConfig{
		Provider: "alidns",
		Domain:   "example.com",
		AccessID: "ak",
		Secret:   "sk",
		Endpoint: aliSrv.URL,
	}, "@", "47.242.10.20"); err != nil {
		t.Fatalf("SyncARecord alidns: %v", err)
	}
	if len(aliActions) != 2 || aliActions[0] != "DescribeDomainRecords" || aliActions[1] != "UpdateDomainRecord" {
		t.Fatalf("unexpected AliDNS actions: %v", aliActions)
	}

	var dpActions []string
	dpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		act := r.Header.Get("X-TC-Action")
		dpActions = append(dpActions, act)
		if act == "DescribeRecordList" {
			_ = json.NewEncoder(w).Encode(map[string]any{"Response": map[string]any{"RecordList": []any{}}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"Response": map[string]any{"RecordId": 42}})
	}))
	defer dpSrv.Close()

	if err := SyncARecord(ctx, DNSConfig{
		Provider: "dnspod",
		Domain:   "example.com",
		AccessID: "id",
		Secret:   "key",
		Endpoint: dpSrv.URL,
	}, "hk", "47.242.10.21"); err != nil {
		t.Fatalf("SyncARecord dnspod: %v", err)
	}
	if len(dpActions) != 2 || dpActions[0] != "DescribeRecordList" || dpActions[1] != "CreateRecord" {
		t.Fatalf("unexpected DNSPod actions: %v", dpActions)
	}

	var hwMethod string
	hwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v2/zones") && !strings.Contains(r.URL.Path, "recordsets"):
			_ = json.NewEncoder(w).Encode(map[string]any{"zones": []map[string]any{{"id": "z-1", "name": "example.com."}}})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "recordsets"):
			_ = json.NewEncoder(w).Encode(map[string]any{"recordsets": []map[string]any{{"id": "rs-1", "name": "hk.example.com.", "type": "A"}}})
		default:
			hwMethod = r.Method
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "rs-1"})
		}
	}))
	defer hwSrv.Close()

	if err := SyncARecord(ctx, DNSConfig{
		Provider: "huawei",
		Domain:   "example.com",
		AccessID: "ak",
		Secret:   "sk",
		Endpoint: hwSrv.URL,
	}, "hk", "47.242.10.22"); err != nil {
		t.Fatalf("SyncARecord huawei: %v", err)
	}
	if hwMethod != http.MethodPut {
		t.Fatalf("hwMethod=%q, want PUT", hwMethod)
	}
}
