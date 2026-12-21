package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/security"
)

type WebDAV struct {
	baseURL  string
	username string
	password string
	client   *http.Client
	proxyURL func(string) string
}

func NewWebDAV(settings *config.Settings, proxyURL func(string) string) *WebDAV {
	return &WebDAV{
		baseURL:  strings.TrimRight(settings.String("webdav_url"), "/") + "/",
		username: settings.String("webdav_username"),
		password: settings.String("webdav_password"),
		client:   &http.Client{Timeout: 120 * time.Second},
		proxyURL: proxyURL,
	}
}

func (w *WebDAV) buildURL(rel string) string {
	rel = strings.TrimLeft(strings.ReplaceAll(rel, "\\", "/"), "/")
	if decoded, err := url.PathUnescape(rel); err == nil {
		rel = decoded
	}
	parts := strings.Split(rel, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return w.baseURL + strings.Join(parts, "/")
}

func (w *WebDAV) do(ctx context.Context, method, target string, body io.Reader, headers map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	if w.username != "" || w.password != "" {
		req.SetBasicAuth(w.username, w.password)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return nil, apperr.New(503, "WebDAV连接异常: "+err.Error())
	}
	return resp, nil
}

func (w *WebDAV) mkdirP(ctx context.Context, dir string) error {
	dir = strings.Trim(strings.ReplaceAll(dir, "\\", "/"), "/")
	if dir == "" {
		return nil
	}
	current := ""
	for _, part := range strings.Split(dir, "/") {
		if part == "" {
			continue
		}
		if current == "" {
			current = part
		} else {
			current += "/" + part
		}
		target := w.buildURL(current)
		resp, err := w.do(ctx, http.MethodHead, target, nil, nil)
		if err != nil {
			return err
		}
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			mresp, err := w.do(ctx, "MKCOL", target, nil, nil)
			if err != nil {
				return err
			}
			body, _ := io.ReadAll(io.LimitReader(mresp.Body, 1024))
			_ = mresp.Body.Close()
			if mresp.StatusCode != 200 && mresp.StatusCode != 201 && mresp.StatusCode != 409 {
				return apperr.New(mresp.StatusCode, "目录创建失败: "+truncateString(string(body), 200))
			}
		}
	}
	return nil
}

func (w *WebDAV) SaveFile(ctx context.Context, r io.Reader, savePath, contentType string) error {
	savePath = strings.ReplaceAll(savePath, "\\", "/")
	dir := parentDir(savePath)
	name := security.SanitizeFilename(baseName(savePath))
	safe := name
	if dir != "" {
		safe = dir + "/" + name
	}
	if err := w.mkdirP(ctx, dir); err != nil {
		return err
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	resp, err := w.do(ctx, http.MethodPut, w.buildURL(safe), r, map[string]string{"Content-Type": contentType})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 201 && resp.StatusCode != 204 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return apperr.New(resp.StatusCode, "文件上传失败: "+truncateString(string(body), 200))
	}
	return nil
}

func (w *WebDAV) isDirEmpty(ctx context.Context, dir string) bool {
	resp, err := w.do(ctx, "PROPFIND", w.buildURL(dir), nil, map[string]string{"Depth": "1"})
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != 207 {
		return false
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	return strings.Count(string(body), "<D:response>") <= 1 && strings.Count(string(body), "<d:response>") <= 1
}

func (w *WebDAV) deleteEmptyDirs(ctx context.Context, filePath string) {
	current := parentDir(filePath)
	for current != "" && current != "." && current != "/" {
		if !w.isDirEmpty(ctx, current) {
			break
		}
		resp, err := w.do(ctx, http.MethodDelete, w.buildURL(current), nil, nil)
		if err != nil {
			return
		}
		_ = resp.Body.Close()
		if resp.StatusCode != 200 && resp.StatusCode != 204 && resp.StatusCode != 404 {
			return
		}
		current = parentDir(current)
	}
}

func (w *WebDAV) DeleteFile(ctx context.Context, ref FileRef) error {
	filePath := ref.Key()
	resp, err := w.do(ctx, http.MethodDelete, w.buildURL(filePath), nil, nil)
	if err != nil {
		return err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	_ = resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 204 && resp.StatusCode != 404 {
		return apperr.New(resp.StatusCode, "WebDAV删除失败: "+truncateString(string(body), 200))
	}
	w.deleteEmptyDirs(ctx, filePath)
	return nil
}

func (w *WebDAV) GetFileURL(ctx context.Context, ref FileRef) (string, error) {
	return w.proxyURL(ref.Code), nil
}

func (w *WebDAV) GetFileResponse(ctx context.Context, ref FileRef) (*Download, error) {
	filename := ref.Prefix + ref.Suffix
	target := w.buildURL(ref.Key())
	var contentLength *int64
	resp, err := w.do(ctx, http.MethodHead, target, nil, nil)
	if err != nil {
		return nil, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode == 404 {
		return nil, apperr.NotFound("文件已过期删除")
	}
	if resp.StatusCode == 200 {
		if cl := resp.Header.Get("Content-Length"); cl != "" {
			if n, err := strconv.ParseInt(cl, 10, 64); err == nil {
				contentLength = &n
			}
		}
	}
	headers := BuildAttachmentHeaders(filename, contentLength)
	stream := func() (io.ReadCloser, error) {
		gresp, err := w.do(context.Background(), http.MethodGet, target, nil, nil)
		if err != nil {
			return nil, err
		}
		if gresp.StatusCode != 200 {
			body, _ := io.ReadAll(io.LimitReader(gresp.Body, 1024))
			_ = gresp.Body.Close()
			return nil, apperr.New(gresp.StatusCode, fmt.Sprintf("文件获取失败%d: %s", gresp.StatusCode, string(body)))
		}
		return gresp.Body, nil
	}
	return &Download{Filename: filename, Headers: headers, MediaType: "application/octet-stream", Stream: stream}, nil
}

func (w *WebDAV) putBytes(ctx context.Context, target string, data []byte) error {
	resp, err := w.do(ctx, http.MethodPut, target, bytes.NewReader(data), nil)
	if err != nil {
		return err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	_ = resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 201 && resp.StatusCode != 204 {
		return apperr.New(resp.StatusCode, "分片上传失败: "+truncateString(string(body), 200))
	}
	return nil
}

func (w *WebDAV) SaveChunk(ctx context.Context, uploadID string, index int, data []byte, hash, savePath string) error {
	dir := chunkDir(savePath, uploadID)
	if err := w.mkdirP(ctx, dir); err != nil {
		return err
	}
	return w.putBytes(ctx, w.buildURL(fmt.Sprintf("%s/%d.part", dir, index)), data)
}

func (w *WebDAV) SaveChunkStream(ctx context.Context, uploadID string, index int, r io.Reader, size int64, hash, savePath string) error {
	dir := chunkDir(savePath, uploadID)
	if err := w.mkdirP(ctx, dir); err != nil {
		return err
	}
	target := w.buildURL(fmt.Sprintf("%s/%d.part", dir, index))
	resp, err := w.do(ctx, http.MethodPut, target, r, nil)
	if err != nil {
		return err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	_ = resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 201 && resp.StatusCode != 204 {
		return apperr.New(resp.StatusCode, "分片上传失败: "+truncateString(string(body), 200))
	}
	return nil
}

func (w *WebDAV) MergeChunks(ctx context.Context, uploadID string, total int, chunkSize int64, savePath string, records map[int]ChunkRecord) (string, string, error) {
	dir := chunkDir(savePath, uploadID)
	tmp, err := os.CreateTemp("", "fcb-webdav-merge-*")
	if err != nil {
		return "", "", err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()
	whole := sha256.New()
	for i := 0; i < total; i++ {
		rec, ok := records[i]
		if !ok {
			return "", "", fmt.Errorf("分片%d记录不存在", i)
		}
		target := w.buildURL(fmt.Sprintf("%s/%d.part", dir, i))
		resp, err := w.do(ctx, http.MethodGet, target, nil, nil)
		if err != nil {
			return "", "", err
		}
		data, rerr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 {
			return "", "", fmt.Errorf("分片%d文件不存在或无法访问", i)
		}
		if rerr != nil {
			return "", "", rerr
		}
		if err := VerifyChunk(i, rec, data, whole); err != nil {
			return "", "", err
		}
		if _, err := tmp.Write(data); err != nil {
			return "", "", err
		}
	}
	if err := tmp.Close(); err != nil {
		return "", "", err
	}
	outDir := parentDir(savePath)
	if err := w.mkdirP(ctx, outDir); err != nil {
		return "", "", err
	}
	f, err := os.Open(tmpName)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	resp, err := w.do(ctx, http.MethodPut, w.buildURL(savePath), f, nil)
	if err != nil {
		return "", "", err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	_ = resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 201 && resp.StatusCode != 204 {
		return "", "", apperr.New(resp.StatusCode, "合并文件上传失败: "+truncateString(string(body), 200))
	}
	return savePath, hex.EncodeToString(whole.Sum(nil)), nil
}

var hrefRe = regexp.MustCompile(`(?i)<[a-z0-9]*:?href>(.*?)</[a-z0-9]*:?href>`)

func (w *WebDAV) CleanChunks(ctx context.Context, uploadID, savePath string) error {
	dir := chunkDir(savePath, uploadID)
	dirURL := w.buildURL(dir)
	resp, err := w.do(ctx, "PROPFIND", dirURL, nil, map[string]string{"Depth": "1"})
	if err != nil {
		return err
	}
	if resp.StatusCode == 404 {
		_ = resp.Body.Close()
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	_ = resp.Body.Close()
	if resp.StatusCode != 207 {
		return apperr.New(statusOrBadGateway(resp.StatusCode), "WebDAV 列分片失败: "+truncateString(string(body), 200))
	}
	var failedStatus int
	for _, m := range hrefRe.FindAllStringSubmatch(string(body), -1) {
		href := m[1]
		if !strings.HasSuffix(href, ".part") {
			continue
		}
		dresp, err := w.do(ctx, http.MethodDelete, w.buildURL(href), nil, nil)
		if err != nil {
			return err
		}
		_ = dresp.Body.Close()
		if dresp.StatusCode != 200 && dresp.StatusCode != 204 && dresp.StatusCode != 404 {
			failedStatus = dresp.StatusCode
		}
	}
	dresp, err := w.do(ctx, http.MethodDelete, dirURL, nil, nil)
	if err != nil {
		return err
	}
	_ = dresp.Body.Close()
	if dresp.StatusCode != 200 && dresp.StatusCode != 204 && dresp.StatusCode != 404 {
		failedStatus = dresp.StatusCode
	}
	if failedStatus != 0 {
		return apperr.New(statusOrBadGateway(failedStatus), "WebDAV 删除分片失败")
	}
	return nil
}

func (w *WebDAV) FileExists(ctx context.Context, savePath string) (bool, error) {
	resp, err := w.do(ctx, http.MethodHead, w.buildURL(savePath), nil, nil)
	if err != nil {
		return false, err
	}
	_ = resp.Body.Close()
	return resp.StatusCode == 200, nil
}

func (w *WebDAV) GetFileSize(ctx context.Context, savePath string) (*int64, error) {
	resp, err := w.do(ctx, http.MethodHead, w.buildURL(savePath), nil, nil)
	if err != nil {
		return nil, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, nil
	}
	cl := resp.Header.Get("Content-Length")
	if cl == "" {
		return nil, nil
	}
	n, err := strconv.ParseInt(cl, 10, 64)
	if err != nil {
		return nil, nil
	}
	return &n, nil
}

func (w *WebDAV) GeneratePresignedUploadURL(ctx context.Context, savePath string, expiresIn int) (string, error) {
	return "", nil
}

func statusOrBadGateway(status int) int {
	if status >= 400 {
		return status
	}
	return 502
}

func truncateString(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

var _ = errors.Is
var _ = path.Join
