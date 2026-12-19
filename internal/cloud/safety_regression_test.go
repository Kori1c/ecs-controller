package cloud

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type fakeProvider func(*http.Request) (*http.Response, error)

func (f fakeProvider) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestRunInstancesProviderResponse(t *testing.T) {
	httpClient := &http.Client{Transport: fakeProvider(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"RequestId":"r-1","InstanceIdSets":{"InstanceIdSet":["i-test"]}}`))}, nil
	})}
	s := Service{ECS: &RPCClient{Endpoint: "https://example.invalid", AccessKey: "test", Secret: "test", HTTPClient: httpClient}}
	out, err := s.RunInstances(context.Background(), RunRequest{InstanceName: "t"})
	if err != nil || out.InstanceID != "i-test" {
		t.Errorf("official response: got id=%q err=%v, want i-test", out.InstanceID, err)
	}
}
