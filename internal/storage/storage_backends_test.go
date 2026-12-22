package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/qingyu-org/Share/internal/config"
)

type storageRoundTripFunc func(*http.Request) (*http.Response, error)

func TestS3TextShareURLDoesNotDependOnDisplayName(t *testing.T) {
	store := &S3{}
	url, err := store.GetFileURL(context.Background(), FileRef{Code: "c1", Prefix: "renamed", Suffix: ".txt", Text: "<p>text share</p>"})
	if err != nil || url != "<p>text share</p>" {
		t.Fatalf("text share URL = %q, %v; want inline text", url, err)
	}
}

func (f storageRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fakeJSONResp(status int, payload any) *http.Response {
	body := []byte("{}")
	if payload != nil {
		if b, err := json.Marshal(payload); err == nil {
			body = b
		}
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(body))}
}

func TestOneDrivePathsUseRootExactlyOnce(t *testing.T) {
	cfg := map[string]any{
		"onedrive_domain":    "tenant",
		"onedrive_client_id": "client",
		"onedrive_username":  "user@example.com",
		"onedrive_password":  "secret",
		"onedrive_root_path": "filebox_storage",
	}
	od := NewOneDrive(config.NewSettings(cfg), func(code string) string { return "/download?code=" + code })
	var mu sync.Mutex
	var paths []string
	uploads := 0
	od.client = &http.Client{Transport: storageRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.String())
		switch {
		case strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token"):
			return fakeJSONResp(200, map[string]any{"access_token": "tok", "expires_in": 3600}), nil
		case strings.HasSuffix(r.URL.Path, "/createUploadSession"):
			return fakeJSONResp(200, map[string]any{"uploadUrl": "https://upload.invalid/session/1"}), nil
		case r.URL.Host == "upload.invalid":
			uploads++
			_, _ = io.Copy(io.Discard, r.Body)
			return fakeJSONResp(201, map[string]any{}), nil
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/chunks/up1/0.part:/content"):
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("abcd"))}, nil
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/chunks/up1/1.part:/content"):
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("efgh"))}, nil
		case r.Method == http.MethodDelete:
			return fakeJSONResp(204, nil), nil
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, ":/content"):
			_, _ = io.Copy(io.Discard, r.Body)
			return fakeJSONResp(201, map[string]any{}), nil
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/children"):
			return fakeJSONResp(201, map[string]any{}), nil
		default:
			t.Errorf("unexpected OneDrive request %s %s", r.Method, r.URL.String())
			return fakeJSONResp(404, nil), nil
		}
	})}
	ctx := context.Background()

	if err := od.SaveFile(ctx, strings.NewReader(""), "share/data/2026/01/01/uuid-empty/empty.bin", "text/plain"); err != nil {
		t.Fatalf("zero-byte upload: %v", err)
	}
	if err := od.SaveFile(ctx, strings.NewReader("hello"), "share/data/2026/01/01/uuid-normal/normal.txt", "text/plain"); err != nil {
		t.Fatalf("normal upload: %v", err)
	}
	if err := od.SaveChunk(ctx, "up1", 0, []byte("abcd"), "", "share/data/2026/01/01/uuid-final/final.bin"); err != nil {
		t.Fatalf("save chunk: %v", err)
	}
	sum0 := sha256.Sum256([]byte("abcd"))
	sum1 := sha256.Sum256([]byte("efgh"))
	merged, hash, err := od.MergeChunks(ctx, "up1", 2, 4, "share/data/2026/01/01/uuid-final/final.bin", map[int]ChunkRecord{
		0: {ChunkHash: hex.EncodeToString(sum0[:]), FileSize: 8, ChunkSize: 4},
		1: {ChunkHash: hex.EncodeToString(sum1[:]), FileSize: 8, ChunkSize: 4},
	})
	if err != nil {
		t.Fatalf("merge chunks: %v", err)
	}
	whole := sha256.Sum256([]byte("abcdefgh"))
	if merged != "share/data/2026/01/01/uuid-final/final.bin" || hash != hex.EncodeToString(whole[:]) {
		t.Fatalf("merge result = %q %q", merged, hash)
	}
	if err := od.CleanChunks(ctx, "up1", "share/data/2026/01/01/uuid-final/final.bin"); err != nil {
		t.Fatalf("clean chunks: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if uploads != 3 {
		t.Fatalf("upload session PUTs = %d, want 3 (normal, chunk, merge)", uploads)
	}
	for _, raw := range paths {
		if strings.Contains(raw, "filebox_storage/filebox_storage") {
			t.Fatalf("root path duplicated in request %s", raw)
		}
	}
	wantPaths := []string{
		"/v1.0/me/drive/root:/filebox_storage/share/data/2026/01/01/uuid-empty/empty.bin:/content",
		"/v1.0/me/drive/root:/filebox_storage/share/data/2026/01/01/uuid-normal/normal.txt:/createUploadSession",
		"/v1.0/me/drive/root:/filebox_storage/share/data/2026/01/01/uuid-final/chunks/up1/0.part:/createUploadSession",
		"/v1.0/me/drive/root:/filebox_storage/share/data/2026/01/01/uuid-final/final.bin:/createUploadSession",
		"/v1.0/me/drive/root:/filebox_storage/share/data/2026/01/01/uuid-final/chunks/up1:",
	}
	joined := "\n" + strings.Join(paths, "\n") + "\n"
	for _, want := range wantPaths {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing OneDrive request path %q in:\n%s", want, joined)
		}
	}
}

func TestOpenDALOfficialBindingFileLifecycle(t *testing.T) {
	root := t.TempDir()
	cfg := config.NewSettings(map[string]any{
		"opendal_scheme":  "fs",
		"opendal_fs_root": root,
	})
	store, err := NewOpenDAL(cfg, root, func(code string) string { return "/share/download?code=" + code })
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if c, ok := store.(interface{ Close() error }); ok {
			_ = c.Close()
		}
	}()
	ctx := context.Background()
	savePath := "share/data/2026/01/01/uuid-op/final.bin"

	// Zero-byte and regular files, rooted object paths and download metadata.
	if err := store.SaveFile(ctx, strings.NewReader(""), "share/data/2026/01/01/uuid-empty/empty.bin", "text/plain"); err != nil {
		t.Fatalf("zero-byte SaveFile: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "share/data/2026/01/01/uuid-empty/empty.bin")); err != nil {
		t.Fatalf("zero-byte object not under OpenDAL root: %v", err)
	}
	if err := store.SaveFile(ctx, strings.NewReader("hello"), savePath, "text/plain"); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(savePath))); err != nil {
		t.Fatalf("object not under OpenDAL root: %v", err)
	}
	exists, err := store.FileExists(ctx, savePath)
	if err != nil || !exists {
		t.Fatalf("FileExists = %v %v", exists, err)
	}
	size, err := store.GetFileSize(ctx, savePath)
	if err != nil || size == nil || *size != 5 {
		t.Fatalf("GetFileSize = %v %v", size, err)
	}
	dl, err := store.GetFileResponse(ctx, FileRef{FilePath: "share/data/2026/01/01/uuid-op", UUIDFileName: "final.bin", Code: "c1", Prefix: "final", Suffix: ".bin"})
	if err != nil {
		t.Fatal(err)
	}
	rc, err := dl.Stream()
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(body) != "hello" {
		t.Fatalf("download body = %q", body)
	}
	if url, _ := store.GetFileURL(ctx, FileRef{Code: "c1"}); url != "/share/download?code=c1" {
		t.Fatalf("GetFileURL = %q", url)
	}

	// Chunked upload, merge, then clean chunks and delete the merged object.
	chunkSave := "share/data/2026/01/01/uuid-chunk/merged.bin"
	if err := store.SaveChunk(ctx, "up2", 0, []byte("abc"), "", chunkSave); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChunkStream(ctx, "up2", 1, strings.NewReader("def"), 3, "", chunkSave); err != nil {
		t.Fatal(err)
	}
	sumA := sha256.Sum256([]byte("abc"))
	sumB := sha256.Sum256([]byte("def"))
	_, hash, err := store.MergeChunks(ctx, "up2", 2, 3, chunkSave, map[int]ChunkRecord{
		0: {ChunkHash: hex.EncodeToString(sumA[:]), FileSize: 6, ChunkSize: 3},
		1: {ChunkHash: hex.EncodeToString(sumB[:]), FileSize: 6, ChunkSize: 3},
	})
	if err != nil {
		t.Fatalf("MergeChunks: %v", err)
	}
	wantHash := sha256.Sum256([]byte("abcdef"))
	if hash != hex.EncodeToString(wantHash[:]) {
		t.Fatalf("merge hash = %s", hash)
	}
	if err := store.CleanChunks(ctx, "up2", chunkSave); err != nil {
		t.Fatalf("CleanChunks: %v", err)
	}
	if exists, _ := store.FileExists(ctx, chunkPath(chunkSave, "up2", 0)); exists {
		t.Fatal("chunk still exists after CleanChunks")
	}
	if err := store.DeleteFile(ctx, FileRef{FilePath: "share/data/2026/01/01/uuid-chunk", UUIDFileName: "merged.bin"}); err != nil {
		t.Fatal(err)
	}
	if exists, _ := store.FileExists(ctx, chunkSave); exists {
		t.Fatal("merged object still exists after DeleteFile")
	}
}

func TestOpenDALOptionsPreserveLegacyConfigKeys(t *testing.T) {
	gcs := config.NewSettings(map[string]any{
		"opendal_scheme":         "gcs",
		"opendal_gcs_root":       "/filecodebox",
		"opendal_gcs_bucket":     "bucket",
		"opendal_gcs_credential": "base64credential",
	})
	got := openDALOptions(gcs, "gcs")
	want := map[string]string{"root": "/filecodebox", "bucket": "bucket", "credential": "base64credential"}
	if len(got) != len(want) {
		t.Fatalf("gcs options = %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("gcs option %s = %q, want %q", k, got[k], v)
		}
	}
	az := config.NewSettings(map[string]any{
		"opendal_scheme":              "azblob",
		"opendal_azblob_root":         "/filecodebox",
		"opendal_azblob_container":    "container",
		"opendal_azblob_account_name": "account",
		"opendal_azblob_account_key":  "key",
	})
	got = openDALOptions(az, "azblob")
	want = map[string]string{"root": "/filecodebox", "container": "container", "account_name": "account", "account_key": "key"}
	if len(got) != len(want) {
		t.Fatalf("azblob options = %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("azblob option %s = %q, want %q", k, got[k], v)
		}
	}
}

func TestOpenDALConstructsDocumentedCloudSchemes(t *testing.T) {
	cases := []map[string]any{
		{
			"opendal_scheme":                  "gcs",
			"opendal_gcs_root":                "/filecodebox",
			"opendal_gcs_bucket":              "bucket",
			"opendal_gcs_credential":          "e30=",
			"opendal_gcs_disable_vm_metadata": true,
		},
		{
			"opendal_scheme":              "azblob",
			"opendal_azblob_root":         "/filecodebox",
			"opendal_azblob_container":    "container",
			"opendal_azblob_account_name": "account",
			"opendal_azblob_account_key":  "a2V5",
		},
	}
	for _, cfg := range cases {
		store, err := NewOpenDAL(config.NewSettings(cfg), t.TempDir(), nil)
		if err != nil {
			t.Fatalf("construct %v: %v", cfg["opendal_scheme"], err)
		}
		if closer, ok := store.(interface{ Close() error }); ok {
			_ = closer.Close()
		}
	}
}
