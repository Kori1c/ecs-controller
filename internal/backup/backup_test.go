package backup

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Kori1c/ecs-controller/internal/store"
)

func TestCreateAndExtractEncryptedRoundTrip(t *testing.T) {
	dataDir := t.TempDir()
	st, err := store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SetSetting("app_name", "BackupTest"); err != nil {
		t.Fatal(err)
	}
	encrypted, filename, err := CreateEncrypted(st, dataDir, "secret-123")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(filename, ".ecsbkp") || len(encrypted) == 0 {
		t.Fatalf("unexpected backup filename=%q len=%d", filename, len(encrypted))
	}
	restored, err := ExtractEncrypted(encrypted, "secret-123", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if restored.EncryptionKey != st.EncryptionKey() {
		t.Fatalf("key mismatch")
	}
}

func TestWebDAVAndS3RemoteUploadAndDelete(t *testing.T) {
	var mu sync.Mutex
	methods := []string{}
	paths := []string{}
	authHeaders := []string{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		methods = append(methods, r.Method)
		paths = append(paths, r.URL.Path)
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		mu.Unlock()
		if r.Method == http.MethodPut && len(methods) == 1 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctx := context.Background()
	davCfg := RemoteConfig{
		Type:     "webdav",
		URL:      srv.URL + "/dav",
		Username: "u",
		Password: "p",
		Prefix:   "ecs/sub",
	}
	key, err := Upload(ctx, davCfg, "test.ecsbkp", []byte("cipher-bytes"))
	if err != nil {
		t.Fatalf("webdav upload: %v", err)
	}
	if key != "ecs/sub/test.ecsbkp" {
		t.Fatalf("unexpected dav key=%q", key)
	}
	if err := Delete(ctx, davCfg, key); err != nil {
		t.Fatalf("webdav delete: %v", err)
	}

	s3Cfg := RemoteConfig{
		Type:      "s3",
		Endpoint:  srv.URL,
		Region:    "auto",
		Bucket:    "my-bucket",
		Prefix:    "backups",
		AccessKey: "AKID",
		SecretKey: "SECRET",
	}
	s3Key, err := Upload(ctx, s3Cfg, "test.ecsbkp", []byte("s3-bytes"))
	if err != nil {
		t.Fatalf("s3 upload: %v", err)
	}
	if s3Key != "backups/test.ecsbkp" {
		t.Fatalf("unexpected s3 key=%q", s3Key)
	}
	if !strings.HasPrefix(authHeaders[len(authHeaders)-1], "AWS4-HMAC-SHA256 ") {
		t.Fatalf("expected SigV4 auth header, got %q", authHeaders[len(authHeaders)-1])
	}
	if err := Delete(ctx, s3Cfg, s3Key); err != nil {
		t.Fatalf("s3 delete: %v", err)
	}
	if len(methods) < 6 {
		t.Fatalf("expected MKCOL retry + PUT + DELETE for DAV and PUT + DELETE for S3, got %v", methods)
	}
}
