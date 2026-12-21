package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"

	opendal "github.com/apache/opendal/bindings/go"
	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/config"
)

// OpenDAL wraps the official Apache OpenDAL Go binding so every storage
// service supported by the native library (including gcs, azblob, obs, oss,
// cos, hdfs, ftp and sftp) keeps working with existing opendal_<scheme>_*
// configuration keys and object paths.
type openDALStorage struct {
	op       *opendal.Operator
	proxyURL func(string) string
}

func openDALOptionValue(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case nil:
		return ""
	default:
		return fmt.Sprint(t)
	}
}

// openDALOptions maps legacy opendal_<scheme>_<key> settings to the operator
// options expected by OpenDAL.
func openDALOptions(settings *config.Settings, scheme string) opendal.OperatorOptions {
	prefix := "opendal_" + scheme + "_"
	opts := opendal.OperatorOptions{}
	for k, v := range settings.All() {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		key := strings.TrimPrefix(k, prefix)
		if key == "" {
			continue
		}
		opts[key] = openDALOptionValue(v)
	}
	return opts
}

func NewOpenDAL(settings *config.Settings, dataRoot string, proxyURL func(string) string) (Storage, error) {
	scheme := strings.ToLower(strings.TrimSpace(settings.String("opendal_scheme")))
	if scheme == "" {
		return nil, fmt.Errorf("openDAL scheme 未配置")
	}
	opts := openDALOptions(settings, scheme)
	if scheme == "fs" && opts["root"] == "" {
		opts["root"] = dataRoot
	}
	if scheme == "azblob" && opts["endpoint"] == "" && opts["account_name"] != "" {
		opts["endpoint"] = "https://" + opts["account_name"] + ".blob.core.windows.net"
	}
	op, err := opendal.NewOperator(scheme, opts)
	if err != nil {
		return nil, fmt.Errorf("openDAL 初始化失败 (%s): %w", scheme, err)
	}
	return &openDALStorage{op: op, proxyURL: proxyURL}, nil
}

func (o *openDALStorage) Close() error {
	if o.op != nil {
		o.op.Close()
		o.op = nil
	}
	return nil
}

func isOpenDALCode(err error, code opendal.ErrorCode) bool {
	var oe *opendal.Error
	return errors.As(err, &oe) && oe.Code() == code
}

func mapOpenDALError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var oe *opendal.Error
	if errors.As(err, &oe) {
		switch oe.Code() {
		case opendal.CodeNotFound:
			return apperr.NotFound("文件已过期删除")
		case opendal.CodePermissioDenied:
			return apperr.Forbidden("存储访问被拒绝")
		case opendal.CodeConfigInvalid:
			return apperr.Internal("存储配置无效: " + truncateString(oe.Message(), 200))
		case opendal.CodeUnsupported:
			return apperr.Internal("存储后端不支持该操作: " + truncateString(oe.Message(), 200))
		default:
			return apperr.Unavailable("OpenDAL 操作失败: " + truncateString(oe.Message(), 200))
		}
	}
	return apperr.Unavailable("OpenDAL 操作失败: " + truncateString(err.Error(), 200))
}

func (o *openDALStorage) saveStream(ctx context.Context, path string, r io.Reader, contentType string) error {
	var opts []opendal.WithWriteFn
	if contentType != "" {
		opts = append(opts, opendal.WriteWithContentType(contentType))
	}
	writer, err := o.op.Writer(ctx, path, opts...)
	if err != nil {
		return mapOpenDALError(err)
	}
	buf := make([]byte, 256*1024)
	for {
		n, rerr := r.Read(buf)
		if n > 0 {
			if _, werr := writer.WriteContext(ctx, buf[:n]); werr != nil {
				_ = writer.Abort(context.Background())
				return mapOpenDALError(werr)
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			_ = writer.Abort(context.Background())
			return rerr
		}
	}
	if _, err := writer.Close(ctx); err != nil {
		return mapOpenDALError(err)
	}
	return nil
}

func (o *openDALStorage) SaveFile(ctx context.Context, r io.Reader, savePath, contentType string) error {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	return o.saveStream(ctx, savePath, readerWithContext(ctx, r), contentType)
}

func (o *openDALStorage) DeleteFile(ctx context.Context, ref FileRef) error {
	return mapOpenDALError(o.op.Delete(ctx, ref.Key()))
}

func (o *openDALStorage) GetFileURL(ctx context.Context, ref FileRef) (string, error) {
	if o.proxyURL == nil {
		return "", nil
	}
	return o.proxyURL(ref.Code), nil
}

func (o *openDALStorage) GetFileResponse(ctx context.Context, ref FileRef) (*Download, error) {
	key := ref.Key()
	filename := ref.Prefix + ref.Suffix
	var contentLength *int64
	meta, err := o.op.Stat(ctx, key)
	if err != nil {
		if isOpenDALCode(err, opendal.CodeNotFound) {
			return nil, apperr.NotFound("文件已过期删除")
		}
		return nil, mapOpenDALError(err)
	}
	if meta != nil && !meta.IsDir() {
		size := meta.ContentLength()
		if size <= math.MaxInt64 {
			n := int64(size)
			contentLength = &n
		}
	}
	headers := BuildAttachmentHeaders(filename, contentLength)
	stream := func() (io.ReadCloser, error) {
		reader, rerr := o.op.Reader(context.Background(), key)
		if rerr != nil {
			return nil, mapOpenDALError(rerr)
		}
		return reader, nil
	}
	return &Download{Filename: filename, Headers: headers, MediaType: "application/octet-stream", Stream: stream}, nil
}

func (o *openDALStorage) SaveChunk(ctx context.Context, uploadID string, index int, data []byte, hash, savePath string) error {
	key := chunkPath(savePath, uploadID, index)
	return o.saveStream(ctx, key, bytes.NewReader(data), "application/octet-stream")
}

func (o *openDALStorage) SaveChunkStream(ctx context.Context, uploadID string, index int, r io.Reader, size int64, hash, savePath string) error {
	key := chunkPath(savePath, uploadID, index)
	return o.saveStream(ctx, key, io.LimitReader(readerWithContext(ctx, r), size), "application/octet-stream")
}

func (o *openDALStorage) downloadBytes(ctx context.Context, key string) ([]byte, error) {
	data, err := o.op.Read(ctx, key)
	if err != nil {
		return nil, mapOpenDALError(err)
	}
	return data, nil
}

func (o *openDALStorage) MergeChunks(ctx context.Context, uploadID string, total int, chunkSize int64, savePath string, records map[int]ChunkRecord) (string, string, error) {
	tmp, err := os.CreateTemp("", "fcb-opendal-merge-*")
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
		data, err := o.downloadBytes(ctx, chunkPath(savePath, uploadID, i))
		if err != nil {
			return "", "", fmt.Errorf("分片%d文件不存在: %w", i, err)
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
	f, err := os.Open(tmpName)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	if err := o.saveStream(ctx, savePath, f, "application/octet-stream"); err != nil {
		return "", "", err
	}
	return savePath, hex.EncodeToString(whole.Sum(nil)), nil
}

func (o *openDALStorage) CleanChunks(ctx context.Context, uploadID, savePath string) error {
	path := chunkDir(savePath, uploadID) + "/"
	err := o.op.Delete(ctx, path, opendal.DeleteWithRecursive(true))
	if err != nil && !isOpenDALCode(err, opendal.CodeNotFound) {
		return mapOpenDALError(err)
	}
	return nil
}

func (o *openDALStorage) FileExists(ctx context.Context, savePath string) (bool, error) {
	_, err := o.op.Stat(ctx, savePath)
	if err == nil {
		return true, nil
	}
	if isOpenDALCode(err, opendal.CodeNotFound) {
		return false, nil
	}
	return false, mapOpenDALError(err)
}

func (o *openDALStorage) GetFileSize(ctx context.Context, savePath string) (*int64, error) {
	meta, err := o.op.Stat(ctx, savePath)
	if err != nil {
		if isOpenDALCode(err, opendal.CodeNotFound) {
			return nil, nil
		}
		return nil, mapOpenDALError(err)
	}
	if meta == nil || meta.IsDir() {
		return nil, nil
	}
	size := meta.ContentLength()
	if size > math.MaxInt64 {
		return nil, apperr.Internal("文件大小超出范围")
	}
	n := int64(size)
	return &n, nil
}

func (o *openDALStorage) GeneratePresignedUploadURL(ctx context.Context, savePath string, expiresIn int) (string, error) {
	return "", nil
}
