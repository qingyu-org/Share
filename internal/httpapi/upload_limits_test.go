package httpapi_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"testing"
)

type trackingBody struct {
	r      io.Reader
	read   int64
	closed bool
}

func (b *trackingBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.read += int64(n)
	return n, err
}

func (b *trackingBody) Close() error {
	b.closed = true
	return nil
}

type interruptedBody struct {
	r      io.Reader
	read   int64
	failAt int64
}

func (b *interruptedBody) Read(p []byte) (int, error) {
	if b.read >= b.failAt {
		return 0, errors.New("client interrupted upload")
	}
	remaining := b.failAt - b.read
	if int64(len(p)) > remaining {
		p = p[:remaining]
	}
	n, err := b.r.Read(p)
	b.read += int64(n)
	return n, err
}

func (b *interruptedBody) Close() error { return nil }

func buildMultipartFile(t *testing.T, field, filename string, data []byte, fields map[string]string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	fw, err := mw.CreateFormFile(field, filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), mw.FormDataContentType()
}

func uploadTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("TMP", dir)
	t.Setenv("TEMP", dir)
	return dir
}

func assertTempDirEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("multipart temp files leaked in %s: %v", dir, names)
	}
}

func TestMultipartUploadBodyCapAndTempCleanup(t *testing.T) {
	env := newEnv(t)
	env.setup()
	admin := env.loginAdmin()
	auth := map[string]string{"Authorization": "Bearer " + admin}
	patch, out := env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{"upload_size": 1024}, auth)
	if patch.StatusCode != 200 {
		t.Fatalf("config update: %d %v", patch.StatusCode, out)
	}
	tmpDir := uploadTempDir(t)

	// Total multipart body is capped during parsing, including without
	// Content-Length. Size limit = upload_size + 1 MiB multipart allowance.
	body, contentType := buildMultipartFile(t, "file", "huge.bin", bytes.Repeat([]byte("A"), 2*1024*1024), map[string]string{
		"expire_value": "1", "expire_style": "day",
	})
	tb := &trackingBody{r: bytes.NewReader(body)}
	req, err := http.NewRequest(http.MethodPost, env.baseURL+"/share/file/", tb)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = -1 // no Content-Length, exercise streaming cap
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+admin)
	resp, err := env.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge || !bytes.Contains(raw, []byte("大小限制")) {
		t.Fatalf("oversized streamed upload: %d %s", resp.StatusCode, raw)
	}
	if tb.read >= int64(len(body)) {
		t.Fatalf("server read whole oversized body (%d/%d bytes)", tb.read, len(body))
	}
	assertTempDirEmpty(t, tmpDir)

	// A body under the request cap but above maxMemory spills to a temp file;
	// post-parse validation rejects it and deferred cleanup removes the file.
	if patch, out = env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{"upload_size": 1200 * 1024}, auth); patch.StatusCode != 200 {
		t.Fatalf("config update 2: %d %v", patch.StatusCode, out)
	}
	largeData := bytes.Repeat([]byte("B"), 1500*1024)
	resp2, out2 := env.multipartShareFile(admin, "too-big-for-declared-size.bin", largeData, map[string]string{
		"expire_value": "1", "expire_style": "day",
	})
	if resp2.StatusCode != http.StatusForbidden {
		t.Fatalf("post-parse over-limit upload: %d %v", resp2.StatusCode, out2)
	}
	assertTempDirEmpty(t, tmpDir)

	// A body interrupted after spilling to a temp file must clean up the
	// partial multipart form and return a parse error.
	body, contentType = buildMultipartFile(t, "file", "interrupted.bin", bytes.Repeat([]byte("F"), 1400*1024), map[string]string{
		"expire_value": "1", "expire_style": "day",
	})
	ib := &interruptedBody{r: bytes.NewReader(body), failAt: 1200 * 1024}
	req, err = http.NewRequest(http.MethodPost, env.baseURL+"/share/file/", ib)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = int64(len(body))
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+admin)
	resp, err = env.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("interrupted multipart upload: %d %s", resp.StatusCode, raw)
	}
	assertTempDirEmpty(t, tmpDir)
}

func TestChunkAndPresignRejectBeforeReadingBody(t *testing.T) {
	env := newEnv(t)
	env.setup()
	admin := env.loginAdmin()
	auth := map[string]string{"Authorization": "Bearer " + admin}
	tmpDir := uploadTempDir(t)

	// Missing chunk session returns 404 before parsing the multipart body.
	huge := bytes.Repeat([]byte("C"), 2*1024*1024)
	body, contentType := buildMultipartFile(t, "chunk", "0.part", huge, nil)
	tb := &trackingBody{r: bytes.NewReader(body)}
	req, err := http.NewRequest(http.MethodPost, env.baseURL+"/chunk/upload/chunk/missing-session/0", tb)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = -1
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+admin)
	resp, err := env.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing chunk session status: %d", resp.StatusCode)
	}
	if tb.read != 0 {
		t.Fatalf("missing session path read %d body bytes before rejecting", tb.read)
	}
	assertTempDirEmpty(t, tmpDir)

	// Missing proxy presign session likewise rejects before parsing.
	body, contentType = buildMultipartFile(t, "file", "pre.bin", huge, nil)
	tb = &trackingBody{r: bytes.NewReader(body)}
	req, err = http.NewRequest(http.MethodPut, env.baseURL+"/presign/upload/proxy/missing-session", tb)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = -1
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+admin)
	resp, err = env.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing presign session status: %d", resp.StatusCode)
	}
	if tb.read != 0 {
		t.Fatalf("missing presign session path read %d body bytes before rejecting", tb.read)
	}

	// A real chunk session rejects a body exceeding its expected chunk + cap.
	chunkPayload := bytes.Repeat([]byte("X"), 64)
	chunkSum := sha256.Sum256(chunkPayload)
	initResp, initOut := env.jsonReq(http.MethodPost, "/chunk/upload/init/", map[string]any{
		"file_name": "small.bin", "chunk_size": 64, "file_size": len(chunkPayload),
		"file_hash":    hex.EncodeToString(chunkSum[:]),
		"expire_value": 1, "expire_style": "day",
	}, auth)
	if initResp.StatusCode != 200 {
		t.Fatalf("chunk init: %d %v", initResp.StatusCode, initOut)
	}
	uploadID := initOut["detail"].(map[string]any)["upload_id"].(string)
	huge2 := bytes.Repeat([]byte("D"), 1024*1024+4096)
	body, contentType = buildMultipartFile(t, "chunk", "0.part", huge2, nil)
	tb = &trackingBody{r: bytes.NewReader(body)}
	req, err = http.NewRequest(http.MethodPost, env.baseURL+"/chunk/upload/chunk/"+uploadID+"/0", tb)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = -1
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+admin)
	resp, err = env.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge || !bytes.Contains(raw, []byte("大小限制")) {
		t.Fatalf("oversized chunk body: %d %s", resp.StatusCode, raw)
	}
	assertTempDirEmpty(t, tmpDir)

	// Extra file fields still count toward the total request ceiling.
	if patch, out := env.jsonReq(http.MethodPatch, "/admin/config/update", map[string]any{"upload_size": 1024}, auth); patch.StatusCode != 200 {
		t.Fatalf("config update 3: %d %v", patch.StatusCode, out)
	}
	var multi bytes.Buffer
	mw := multipart.NewWriter(&multi)
	_ = mw.WriteField("expire_value", "1")
	_ = mw.WriteField("expire_style", "day")
	for i := 0; i < 2; i++ {
		fw, err := mw.CreateFormFile("file", "extra.bin")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(bytes.Repeat([]byte("E"), 700*1024)); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	resp3 := env.req(http.MethodPost, "/share/file/", &multi, map[string]string{
		"Content-Type":  mw.FormDataContentType(),
		"Authorization": "Bearer " + admin,
	})
	raw3, _ := io.ReadAll(resp3.Body)
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusRequestEntityTooLarge || !bytes.Contains(raw3, []byte("大小限制")) {
		t.Fatalf("extra oversized file fields upload: %d %s", resp3.StatusCode, raw3)
	}
}
