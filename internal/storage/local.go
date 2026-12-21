package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/security"
)

type Local struct {
	root     string
	proxyURL func(string) string
}

func NewLocal(dataRoot string, proxyURL func(string) string) *Local {
	abs, err := filepath.Abs(dataRoot)
	if err != nil {
		abs = dataRoot
	}
	return &Local{root: abs, proxyURL: proxyURL}
}

// resolveSafe resolves a relative path inside the storage root, rejecting
// traversal and absolute paths.
func (l *Local) resolveSafe(rel string) (string, error) {
	raw := strings.ReplaceAll(rel, "\\", "/")
	raw = strings.TrimLeft(raw, "/")
	for _, part := range strings.Split(raw, "/") {
		if part == ".." {
			return "", fmt.Errorf("非法文件路径")
		}
	}
	candidate := filepath.Join(l.root, filepath.FromSlash(raw))
	abs, err := filepath.Abs(candidate)
	if err != nil {
		return "", err
	}
	rootWithSep := l.root + string(os.PathSeparator)
	if abs != l.root && !strings.HasPrefix(abs, rootWithSep) {
		return "", fmt.Errorf("非法文件路径")
	}
	return abs, nil
}

func (l *Local) SaveFile(ctx context.Context, r io.Reader, savePath, contentType string) error {
	dir := parentDir(savePath)
	name := security.SanitizeFilename(baseName(savePath))
	target := name
	if dir != "" {
		target = dir + "/" + name
	}
	abs, err := l.resolveSafe(target)
	if err != nil {
		return apperr.BadRequest(err.Error())
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(abs), ".upload-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()
	buf := make([]byte, 256*1024)
	if _, err := io.CopyBuffer(tmp, readerWithContext(ctx, r), buf); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, abs)
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func readerWithContext(ctx context.Context, r io.Reader) io.Reader { return ctxReader{ctx: ctx, r: r} }

func (l *Local) DeleteFile(ctx context.Context, ref FileRef) error {
	abs, err := l.resolveSafe(ref.Key())
	if err != nil {
		return apperr.BadRequest(err.Error())
	}
	if err := os.Remove(abs); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (l *Local) GetFileURL(ctx context.Context, ref FileRef) (string, error) {
	return l.proxyURL(ref.Code), nil
}

func (l *Local) GetFileResponse(ctx context.Context, ref FileRef) (*Download, error) {
	abs, err := l.resolveSafe(ref.Key())
	if err != nil {
		return nil, apperr.NotFound("文件已过期删除")
	}
	st, err := os.Stat(abs)
	if err != nil || st.IsDir() {
		return nil, apperr.NotFound("文件已过期删除")
	}
	filename := ref.Prefix + ref.Suffix
	size := st.Size()
	headers := BuildAttachmentHeaders(filename, &size)
	return &Download{Filename: filename, Headers: headers, MediaType: "application/octet-stream", Path: abs}, nil
}

func (l *Local) SaveChunk(ctx context.Context, uploadID string, index int, data []byte, hash, savePath string) error {
	if _, err := l.resolveSafe(savePath); err != nil {
		return apperr.BadRequest(err.Error())
	}
	abs, err := l.resolveSafe(chunkPath(savePath, uploadID, index))
	if err != nil {
		return apperr.BadRequest(err.Error())
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(abs), fmt.Sprintf("%d-*.tmp", index))
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, abs)
}

func (l *Local) SaveChunkStream(ctx context.Context, uploadID string, index int, r io.Reader, size int64, hash, savePath string) error {
	if _, err := l.resolveSafe(savePath); err != nil {
		return apperr.BadRequest(err.Error())
	}
	abs, err := l.resolveSafe(chunkPath(savePath, uploadID, index))
	if err != nil {
		return apperr.BadRequest(err.Error())
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(abs), fmt.Sprintf("%d-*.tmp", index))
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()
	total, err := copyExact(ctx, tmp, r, size)
	if err != nil {
		return err
	}
	if total != size {
		return fmt.Errorf("分片大小不符: 预期 %d 字节，实际 %d 字节", size, total)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, abs)
}

func copyExact(ctx context.Context, dst io.Writer, src io.Reader, expected int64) (int64, error) {
	buf := make([]byte, 256*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, err := src.Read(buf)
		if n > 0 {
			total += int64(n)
			if total > expected {
				return total, fmt.Errorf("分片大小不符: 预期 %d 字节，实际超过预期", expected)
			}
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return total, werr
			}
		}
		if err == io.EOF {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
}

func (l *Local) MergeChunks(ctx context.Context, uploadID string, total int, chunkSize int64, savePath string, records map[int]ChunkRecord) (string, string, error) {
	outAbs, err := l.resolveSafe(savePath)
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(filepath.Dir(outAbs), 0o755); err != nil {
		return "", "", err
	}
	chunkBase, err := l.resolveSafe(chunkDir(savePath, uploadID))
	if err != nil {
		return "", "", err
	}
	tmp := outAbs + ".merging"
	out, err := os.Create(tmp)
	if err != nil {
		return "", "", err
	}
	cleanup := func() {
		_ = out.Close()
		_ = os.Remove(tmp)
	}
	whole := sha256.New()
	buf := make([]byte, 256*1024)
	for i := 0; i < total; i++ {
		rec, ok := records[i]
		if !ok {
			cleanup()
			return "", "", fmt.Errorf("分片%d记录不存在", i)
		}
		in, err := os.Open(filepath.Join(chunkBase, fmt.Sprintf("%d.part", i)))
		if err != nil {
			cleanup()
			if errors.Is(err, os.ErrNotExist) {
				return "", "", fmt.Errorf("分片%d文件不存在", i)
			}
			return "", "", err
		}
		chunkHasher := sha256.New()
		expected := ChunkByteCount(rec.FileSize, rec.ChunkSize, i)
		var count int64
		for {
			n, rerr := in.Read(buf)
			if n > 0 {
				count += int64(n)
				_, _ = chunkHasher.Write(buf[:n])
				_, _ = whole.Write(buf[:n])
				if count <= expected {
					if _, werr := out.Write(buf[:n]); werr != nil {
						_ = in.Close()
						cleanup()
						return "", "", werr
					}
				}
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				_ = in.Close()
				cleanup()
				return "", "", rerr
			}
		}
		_ = in.Close()
		actualHash := hex.EncodeToString(chunkHasher.Sum(nil))
		if actualHash != rec.ChunkHash {
			cleanup()
			return "", "", fmt.Errorf("分片%d哈希不匹配: 期望 %s, 实际 %s", i, rec.ChunkHash, actualHash)
		}
		if count != expected {
			cleanup()
			return "", "", fmt.Errorf("分片%d大小不符: 期望 %d, 实际 %d", i, expected, count)
		}
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", "", err
	}
	if err := os.Rename(tmp, outAbs); err != nil {
		_ = os.Remove(tmp)
		return "", "", err
	}
	return savePath, hex.EncodeToString(whole.Sum(nil)), nil
}

func (l *Local) CleanChunks(ctx context.Context, uploadID, savePath string) error {
	dir, err := l.resolveSafe(chunkDir(savePath, uploadID))
	if err != nil {
		return err
	}
	if _, err := os.Stat(dir); err == nil {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	parent := filepath.Dir(dir)
	if entries, err := os.ReadDir(parent); err == nil && len(entries) == 0 {
		_ = os.Remove(parent)
	}
	return nil
}

func (l *Local) FileExists(ctx context.Context, savePath string) (bool, error) {
	abs, err := l.resolveSafe(savePath)
	if err != nil {
		return false, nil
	}
	st, err := os.Stat(abs)
	if err != nil {
		return false, nil
	}
	return !st.IsDir(), nil
}

func (l *Local) GetFileSize(ctx context.Context, savePath string) (*int64, error) {
	abs, err := l.resolveSafe(savePath)
	if err != nil {
		return nil, nil
	}
	st, err := os.Stat(abs)
	if err != nil || st.IsDir() {
		return nil, nil
	}
	size := st.Size()
	return &size, nil
}

func (l *Local) GeneratePresignedUploadURL(ctx context.Context, savePath string, expiresIn int) (string, error) {
	return "", nil
}
