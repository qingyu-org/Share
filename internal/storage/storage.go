// Package storage defines the backend-neutral file storage contract and its
// local, S3, WebDAV, OneDrive and OpenDAL-compatible implementations.
package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/config"
)

const S3MinMultipartPartSize = 5 * 1024 * 1024

// FileRef is the framework-free description of a stored file.
type FileRef struct {
	FilePath     string
	UUIDFileName string
	Code         string
	Prefix       string
	Suffix       string
	Text         string
}

func (f FileRef) Key() string {
	fp := strings.TrimRight(f.FilePath, "/")
	if fp == "" {
		return f.UUIDFileName
	}
	return fp + "/" + f.UUIDFileName
}

// Download describes how the HTTP layer should emit a stored file.
type Download struct {
	Filename  string
	Headers   map[string]string
	MediaType string
	Path      string
	// File is an already-opened regular file bound to a confined root. The HTTP
	// layer takes ownership and closes it after serving.
	File    *os.File
	Content []byte
	Stream  func() (io.ReadCloser, error)
}

// ChunkRecord is the persisted metadata used to verify a chunk while merging.
type ChunkRecord struct {
	ChunkHash string
	FileSize  int64
	ChunkSize int64
}

// Storage is the single abstraction every backend implements.
type Storage interface {
	SaveFile(ctx context.Context, r io.Reader, savePath, contentType string) error
	DeleteFile(ctx context.Context, ref FileRef) error
	GetFileURL(ctx context.Context, ref FileRef) (string, error)
	GetFileResponse(ctx context.Context, ref FileRef) (*Download, error)
	SaveChunk(ctx context.Context, uploadID string, index int, data []byte, hash, savePath string) error
	SaveChunkStream(ctx context.Context, uploadID string, index int, r io.Reader, size int64, hash, savePath string) error
	MergeChunks(ctx context.Context, uploadID string, total int, chunkSize int64, savePath string, records map[int]ChunkRecord) (string, string, error)
	CleanChunks(ctx context.Context, uploadID, savePath string) error
	FileExists(ctx context.Context, savePath string) (bool, error)
	GetFileSize(ctx context.Context, savePath string) (*int64, error)
	GeneratePresignedUploadURL(ctx context.Context, savePath string, expiresIn int) (string, error)
}

// ChunkByteCount returns bytes expected in chunk index.
func ChunkByteCount(fileSize, chunkSize int64, index int) int64 {
	remaining := fileSize - int64(index)*chunkSize
	if remaining < chunkSize {
		return remaining
	}
	return chunkSize
}

var fallbackUnsafe = regexp.MustCompile(`[^A-Za-z0-9._ -]`)

// BuildAttachmentHeaders is the single constructor for download headers.
func BuildAttachmentHeaders(filename string, contentLength *int64) map[string]string {
	fallback := strings.Trim(fallbackUnsafe.ReplaceAllString(filename, "_"), " .")
	if fallback == "" {
		fallback = "download"
	}
	encoded := strings.ReplaceAll(url.QueryEscape(filename), "+", "%20")
	headers := map[string]string{
		"Content-Disposition": `attachment; filename="` + fallback + `"; filename*=UTF-8''` + encoded,
	}
	if contentLength != nil {
		headers["Content-Length"] = strconv.FormatInt(*contentLength, 10)
	}
	return headers
}

// VerifyChunk verifies hash and expected size, updating the whole-file digest.
func VerifyChunk(index int, rec ChunkRecord, data []byte, fileHasher io.Writer) error {
	sum := sha256.Sum256(data)
	actual := hex.EncodeToString(sum[:])
	if actual != rec.ChunkHash {
		return fmt.Errorf("分片%d哈希不匹配: 期望 %s, 实际 %s", index, rec.ChunkHash, actual)
	}
	expected := ChunkByteCount(rec.FileSize, rec.ChunkSize, index)
	if int64(len(data)) != expected {
		return fmt.Errorf("分片%d大小不符: 期望 %d, 实际 %d", index, expected, len(data))
	}
	_, _ = fileHasher.Write(data)
	return nil
}

// IsMissingError reports whether a backend error means the object is absent.
func IsMissingError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errNotFound) {
		return true
	}
	var ae *apperr.Error
	if errors.As(err, &ae) && ae.Status == 404 {
		return true
	}
	text := strings.ToLower(err.Error())
	for _, marker := range []string{"notfound", "not found", "not_found", "nosuchkey", "no such key", "itemnotfound", "does not exist", "no such file", "404"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

var errNotFound = errors.New("not found")

// Factory builds the configured backend. proxyURL constructs the server
// download URL for backends that proxy downloads.
func Factory(settings *config.Settings, dataRoot string, proxyURL func(code string) string) (Storage, error) {
	backend := settings.String("file_storage")
	switch backend {
	case "", "local":
		return NewLocal(dataRoot, proxyURL), nil
	case "s3":
		return NewS3(settings, proxyURL), nil
	case "webdav":
		return NewWebDAV(settings, proxyURL), nil
	case "onedrive":
		return NewOneDrive(settings, proxyURL), nil
	case "opendal":
		return NewOpenDAL(settings, dataRoot, proxyURL)
	default:
		return nil, fmt.Errorf("不支持的存储后端: %s", backend)
	}
}

func parentDir(savePath string) string {
	d := path.Dir(strings.ReplaceAll(savePath, "\\", "/"))
	if d == "." {
		return ""
	}
	return d
}

func baseName(savePath string) string {
	return path.Base(strings.ReplaceAll(savePath, "\\", "/"))
}

func chunkPath(savePath, uploadID string, index int) string {
	p := parentDir(savePath)
	if p == "" {
		return path.Join("chunks", uploadID, fmt.Sprintf("%d.part", index))
	}
	return path.Join(p, "chunks", uploadID, fmt.Sprintf("%d.part", index))
}

func chunkDir(savePath, uploadID string) string {
	p := parentDir(savePath)
	if p == "" {
		return path.Join("chunks", uploadID)
	}
	return path.Join(p, "chunks", uploadID)
}
