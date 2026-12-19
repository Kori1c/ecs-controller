package notify

import (
	"context"
	"fmt"
	"github.com/libdns/libdns"
	"testing"
)

type testDNS struct {
	added, removed []libdns.Record
	fail           bool
}

func (d *testDNS) GetRecords(context.Context, string) ([]libdns.Record, error) {
	return []libdns.Record{libdns.RR{Name: "node", Type: "A", Data: "192.0.2.1"}, libdns.RR{Name: "node", Type: "TXT", Data: "old"}, libdns.RR{Name: "other", Type: "A", Data: "192.0.2.2"}}, nil
}
func (d *testDNS) AppendRecords(_ context.Context, _ string, r []libdns.Record) ([]libdns.Record, error) {
	if d.fail {
		return nil, fmt.Errorf("temporary")
	}
	d.added = r
	return r, nil
}
func (d *testDNS) DeleteRecords(_ context.Context, _ string, r []libdns.Record) ([]libdns.Record, error) {
	d.removed = r
	return r, nil
}
func TestDNSChangeIsScopedAndOrdered(t *testing.T) {
	d := &testDNS{fail: true}
	sync := func() error { return syncRecords(t.Context(), d, "example.org.", "node", []string{"192.0.2.3"}) }
	if sync() == nil || len(d.removed) > 0 {
		t.Fatal("old address lost on failure")
	}
	d.fail = false
	if sync() != nil || len(d.added) != 1 || len(d.removed) != 1 || d.removed[0].RR().Data != "192.0.2.1" {
		t.Fatal("unexpected record set")
	}
}
