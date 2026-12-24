package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/config"
	"github.com/qingyu-org/Share/internal/logger"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/security"
	"github.com/qingyu-org/Share/internal/storage"
)

func (a *App) FilePolicy() security.FilePolicy {
	return security.FilePolicy{AllowedFileTypes: config.NormalizeAllowedFileTypes(a.Cfg.Get("allowed_file_types"))}
}

func (a *App) ValidateFileType(name, contentType string) error {
	if st, msg := security.ValidateFileType(a.FilePolicy(), name, contentType); st != 0 {
		return apperr.New(st, msg)
	}
	return nil
}

func (a *App) ValidateFileMagic(name, contentType string, header []byte) error {
	if st, msg := security.ValidateFileMagic(a.FilePolicy(), name, contentType, header); st != 0 {
		return apperr.New(st, msg)
	}
	return nil
}

func (a *App) ValidateExpireStyle(style string) error {
	if style == "forever" {
		return apperr.BadRequest("已禁用永久分享，请选择有限有效期")
	}
	for _, s := range a.Cfg.EffectiveExpireStyles() {
		if s == style {
			return nil
		}
	}
	return apperr.BadRequest("过期时间类型错误")
}

func maxSaveTimesDesc(seconds int64) string {
	days := seconds / 86400
	rem := seconds % 86400
	hours := rem / 3600
	rem %= 3600
	minutes := rem / 60
	secs := rem % 60
	desc := "最长保存时间："
	if days > 0 {
		desc += fmt.Sprintf("%d天", days)
	}
	if hours > 0 {
		desc += fmt.Sprintf("%d小时", hours)
	}
	if minutes > 0 {
		desc += fmt.Sprintf("%d分钟", minutes)
	}
	if secs > 0 {
		desc += fmt.Sprintf("%d秒", secs)
	}
	return desc
}

// CodeGenerateType returns the normalized configured share-code style.
func (a *App) CodeGenerateType() string {
	return config.NormalizeCodeGenerateType(a.Cfg.String("code_generate_type"))
}

// NormalizeShareCode trims, uppercases and validates a retrieval code against the
// configured code style. Number mode accepts five digits; secret mode accepts
// five uppercase letters or digits.
func (a *App) NormalizeShareCode(raw string) (string, bool) {
	code := strings.ToUpper(strings.TrimSpace(raw))
	if len(code) != 5 {
		return "", false
	}
	allowLetters := a.CodeGenerateType() == "secret"
	for _, r := range code {
		if r >= '0' && r <= '9' {
			continue
		}
		if allowLetters && r >= 'A' && r <= 'Z' {
			continue
		}
		return "", false
	}
	return code, true
}

func (a *App) GenerateCode() (string, error) {
	style := a.CodeGenerateType()
	for attempt := 0; attempt < 100; attempt++ {
		var code string
		if style == "number" {
			code = security.RandomNumberCode()
		} else {
			code = security.RandomSecretCode()
		}
		exists, err := a.Store.FileCodeExists(code)
		if err != nil {
			return "", err
		}
		if !exists {
			return code, nil
		}
	}
	return "", errors.New("无法生成唯一取件码")
}

// GetExpireInfo validates expiry parameters and returns (expired_at, expired_count, used_count, code).
// Every share always receives a non-null bounded expiry and a finite positive
// remaining download counter; time-based shares use the configured default
// download limit while count-based shares use expireValue directly.
func (a *App) GetExpireInfo(expireValue int64, expireStyle string) (*time.Time, int, int, string, error) {
	usedCount := 0
	now := repo.Now()
	maxSave := a.Cfg.MaxSaveSeconds()
	maxDuration := time.Duration(maxSave) * time.Second
	if expireStyle == "forever" {
		return nil, 0, 0, "", apperr.BadRequest("已禁用永久分享，请选择有限有效期")
	}
	if err := a.ValidateExpireStyle(expireStyle); err != nil {
		return nil, 0, 0, "", err
	}
	if expireValue <= 0 {
		return nil, 0, 0, "", apperr.BadRequest("有效期数值必须大于 0")
	}
	var expiredAt time.Time
	expiredCount := a.Cfg.DefaultDownloadLimit()
	switch expireStyle {
	case "day":
		expiredAt = now.Add(time.Duration(expireValue) * 24 * time.Hour)
	case "hour":
		expiredAt = now.Add(time.Duration(expireValue) * time.Hour)
	case "minute":
		expiredAt = now.Add(time.Duration(expireValue) * time.Minute)
	case "count":
		maxCount := a.Cfg.MaxExpireCount()
		if expireValue > maxCount {
			return nil, 0, 0, "", apperr.BadRequest(fmt.Sprintf("单次分享的取件次数不能超过 %d 次", maxCount))
		}
		ttl := 24 * time.Hour
		if ttl > maxDuration {
			ttl = maxDuration
		}
		expiredAt = now.Add(ttl)
		expiredCount = int(expireValue)
	default:
		return nil, 0, 0, "", apperr.BadRequest("过期时间类型错误")
	}
	if expiredAt.Sub(now) > maxDuration {
		return nil, 0, 0, "", apperr.New(403, maxSaveTimesDesc(maxSave)+"，可换用其他方式")
	}
	expiredPtr := expiredAt
	code, err := a.GenerateCode()
	if err != nil {
		return nil, 0, 0, "", err
	}
	return &expiredPtr, expiredCount, usedCount, code, nil
}
func splitExt(name string) (string, string) {
	idx := strings.LastIndex(name, ".")
	if idx <= 0 {
		return name, ""
	}
	return name[:idx], name[idx:]
}

// BuildFilePath is the single source of storage path generation.
func (a *App) BuildFilePath(fileName, fileUUID string) (dir, suffix, prefix, safeName, savePath string) {
	now := repo.Now()
	storagePath := strings.Trim(a.Cfg.String("storage_path"), "/")
	safeName = security.SanitizeFilename(fileName)
	base := fmt.Sprintf("share/data/%s/%s", now.Format("2006/01/02"), fileUUID)
	if storagePath != "" {
		dir = storagePath + "/" + base
	} else {
		dir = base
	}
	prefix, suffix = splitExt(safeName)
	savePath = dir + "/" + prefix + suffix
	return
}

func (a *App) DeleteStoredObject(st storage.Storage, ref storage.FileRef) error {
	if err := st.DeleteFile(context.Background(), ref); err != nil {
		if storage.IsMissingError(err) {
			return nil
		}
		return err
	}
	return nil
}

func storedFileOf(fc *repo.FileCode) storage.FileRef {
	ref := storage.FileRef{Code: fc.Code, Prefix: fc.Prefix, Suffix: fc.Suffix}
	if fc.FilePath != nil {
		ref.FilePath = *fc.FilePath
	}
	if fc.UUIDFileName != nil {
		ref.UUIDFileName = *fc.UUIDFileName
	}
	if fc.Text != nil {
		ref.Text = *fc.Text
	}
	return ref
}

func isLocalRef(fc *repo.FileCode) bool {
	return fc != nil && fc.FilePath != nil && *fc.FilePath == "local-ref"
}

func shouldSkipStorageDelete(fc *repo.FileCode) bool {
	return fc != nil && (isLocalRef(fc) || fc.Text != nil)
}

func isUploadPlaceholder(fc *repo.FileCode, now time.Time) bool {
	return fc != nil && fc.ExpiredCount == 0 && fc.ExpiredAt != nil && fc.ExpiredAt.After(now)
}

// CreateTextShare reserves capacity, creates the text share row and returns code.
func (a *App) CreateTextShare(text string, expireValue int64, expireStyle string, ownerID *int64, storageLimit int64) (string, error) {
	textSize := int64(len([]byte(text)))
	token := "text:" + security.RandomHex(16)
	if err := a.ReserveStorage(token, textSize, 300, ownerID, storageLimit); err != nil {
		return "", err
	}
	defer a.ReleaseStorage(token)
	expiredAt, expiredCount, usedCount, code, err := a.GetExpireInfo(expireValue, expireStyle)
	if err != nil {
		return "", err
	}
	fc := &repo.FileCode{
		Code: code, Text: &text, Size: textSize, Prefix: "Text", ExpiredAt: expiredAt,
		ExpiredCount: expiredCount, UsedCount: usedCount, OwnerID: ownerID,
	}
	if err := a.Store.CreateFileCode(fc); err != nil {
		return "", err
	}
	return code, nil
}

type UploadInput struct {
	Reader      io.Reader
	Name        string
	Size        int64
	ContentType string
	Header      []byte
}

type hashingReader struct {
	r io.Reader
	h hash.Hash
	n int64
}

func newHashingReader(r io.Reader) *hashingReader {
	return &hashingReader{r: r, h: sha256.New()}
}

func (hr *hashingReader) Read(p []byte) (int, error) {
	n, err := hr.r.Read(p)
	if n > 0 {
		_, _ = hr.h.Write(p[:n])
		hr.n += int64(n)
	}
	return n, err
}

func (hr *hashingReader) sumHex() string { return hex.EncodeToString(hr.h.Sum(nil)) }

// DeleteFileRecord removes one share row and only deletes the physically
// stored object when this row held the last reference to it.
func (a *App) DeleteFileRecord(fc *repo.FileCode, st storage.Storage) error {
	if fc == nil {
		return nil
	}
	if shouldSkipStorageDelete(fc) {
		return a.Store.DeleteFileCode(fc.ID)
	}
	claimed, deleteObject, err := a.Store.ClaimFileDeletion(fc.ID)
	if err != nil {
		return err
	}
	if claimed == nil || !deleteObject {
		return nil
	}
	if err := a.DeleteStoredObject(st, storedFileOf(claimed)); err != nil {
		logger.Warnf("删除存储对象失败 code=%s: %v", claimed.Code, err)
		return apperr.Unavailable("存储文件删除失败，请稍后重试")
	}
	return a.Store.DeleteClaimedFileCode(claimed.ID)
}

// discardDuplicateObject removes a freshly written object that was replaced by
// an existing deduplicated object. If deletion fails temporarily, retain a
// short-lived expired row so the cleanup task can remove the orphan later.
func (a *App) discardDuplicateObject(st storage.Storage, dir, name string, size int64, ownerID *int64) {
	if err := a.DeleteStoredObject(st, storage.FileRef{FilePath: dir, UUIDFileName: name}); err == nil {
		return
	} else {
		logger.Warnf("去重后清理冗余文件失败 file_path=%s uuid=%s: %v", dir, name, err)
	}
	now := repo.Now()
	dirPtr, namePtr := dir, name
	_ = a.Store.CreateFileCode(&repo.FileCode{
		Code: "dedup-" + security.RandomHex(16), Prefix: name, UUIDFileName: &namePtr, FilePath: &dirPtr,
		Size: size, ExpiredAt: &now, ExpiredCount: 0, UsedCount: 0, OwnerID: ownerID,
	})
}

func hashDownload(dl *storage.Download) (string, error) {
	if dl == nil {
		return "", errors.New("empty download")
	}
	h := sha256.New()
	switch {
	case dl.Content != nil:
		_, _ = h.Write(dl.Content)
	case dl.File != nil:
		defer func() { _ = dl.File.Close() }()
		if _, err := io.Copy(h, dl.File); err != nil {
			return "", err
		}
	case dl.Stream != nil:
		rc, err := dl.Stream()
		if err != nil {
			return "", err
		}
		defer func() { _ = rc.Close() }()
		if _, err := io.Copy(h, rc); err != nil {
			return "", err
		}
	case dl.Path != "":
		f, err := os.Open(dl.Path)
		if err != nil {
			return "", err
		}
		defer func() { _ = f.Close() }()
		if _, err := io.Copy(h, f); err != nil {
			return "", err
		}
	default:
		return "", errors.New("download has no readable content")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (a *App) hashStoredObject(ctx context.Context, st storage.Storage, savePath string) (string, error) {
	ref := storage.FileRef{FilePath: parentDirPosix(savePath), UUIDFileName: pathBasePosix(savePath)}
	dl, err := st.GetFileResponse(ctx, ref)
	if err != nil {
		return "", err
	}
	return hashDownload(dl)
}

func (a *App) rollbackFile(st storage.Storage, path, uuidName, context string, uploadID string) bool {
	err := a.DeleteStoredObject(st, storage.FileRef{FilePath: path, UUIDFileName: uuidName})
	if err != nil {
		logger.Warnf("%s：回滚删除已保存文件失败 upload_id=%s: %v", context, uploadID, err)
		return false
	}
	return true
}

// CreateFileShare writes a file into storage and publishes the share record
// with a placeholder row that makes partial uploads inaccessible.
func (a *App) CreateFileShare(in UploadInput, expireValue int64, expireStyle string, ownerID *int64, storageLimit int64) (map[string]string, error) {
	if err := a.ValidateFileMagic(in.Name, in.ContentType, in.Header); err != nil {
		return nil, err
	}
	uploadID := security.RandomHex(16)
	dir, suffix, prefix, safeName, savePath := a.BuildFilePath(in.Name, uploadID)
	_ = safeName
	token := "file:" + security.RandomHex(16)
	if err := a.ReserveStorage(token, in.Size, 3600, ownerID, storageLimit); err != nil {
		return nil, err
	}
	st, err := a.Storage()
	if err != nil {
		a.ReleaseStorage(token)
		return nil, err
	}
	var record *repo.FileCode
	tokenReleased := false
	code := ""
	defer func() {
		if !tokenReleased {
			a.ReleaseStorage(token)
		}
	}()
	expiredAt, expiredCount, usedCount, generatedCode, err := a.GetExpireInfo(expireValue, expireStyle)
	if err != nil {
		return nil, err
	}
	code = generatedCode
	placeholderExpiry := repo.Now().Add(time.Hour)
	namePtr := safeName
	dirPtr := dir
	record = &repo.FileCode{
		Code: code, Prefix: prefix, Suffix: suffix, UUIDFileName: &namePtr, FilePath: &dirPtr,
		Size: in.Size, ExpiredAt: &placeholderExpiry, ExpiredCount: 0, UsedCount: 0, OwnerID: ownerID,
	}
	if err := a.Store.CreateFileCode(record); err != nil {
		return nil, err
	}
	a.ReleaseStorage(token)
	tokenReleased = true
	hr := newHashingReader(in.Reader)
	if err := st.SaveFile(context.Background(), hr, savePath, in.ContentType); err != nil {
		a.cleanupFailedPlaceholder(st, record, dir, namePtr, code, prefix, suffix, in.Size, ownerID)
		return nil, err
	}
	if hr.n != in.Size {
		a.cleanupFailedPlaceholder(st, record, dir, namePtr, code, prefix, suffix, in.Size, ownerID)
		return nil, apperr.BadRequest("文件大小与声明不符")
	}
	fileHash := hr.sumHex()
	updated, reused, err := a.Store.FinalizeFileCodePlaceholder(record.ID, map[string]any{
		"expired_at": expiredAt, "expired_count": expiredCount, "used_count": usedCount,
		"file_hash": fileHash,
	}, repo.Now())
	if err != nil || !updated {
		// Placeholder was deleted concurrently; avoid leaving an untracked object.
		if derr := a.DeleteStoredObject(st, storage.FileRef{FilePath: dir, UUIDFileName: namePtr}); derr != nil {
			logger.Warnf("分享上传：占位记录已删除且清理已存文件失败，重建追踪记录 file_path=%s uuid=%s: %v", dir, namePtr, derr)
			now := repo.Now()
			_ = a.Store.CreateFileCode(&repo.FileCode{
				Code: code, Prefix: prefix, Suffix: suffix, UUIDFileName: &namePtr, FilePath: &dirPtr,
				Size: in.Size, ExpiredAt: &now, ExpiredCount: 0, UsedCount: 0, OwnerID: ownerID,
			})
		}
		if err != nil {
			return nil, err
		}
		return nil, apperr.Conflict("分享记录已失效，上传已取消")
	}
	if reused {
		a.discardDuplicateObject(st, dir, namePtr, in.Size, ownerID)
	}
	return map[string]string{"code": code, "name": in.Name}, nil
}

func (a *App) cleanupFailedPlaceholder(st storage.Storage, record *repo.FileCode, dir, name, code, prefix, suffix string, size int64, ownerID *int64) {
	if err := a.DeleteStoredObject(st, storage.FileRef{FilePath: dir, UUIDFileName: name}); err != nil {
		logger.Warnf("分享上传：清理失败的已存文件失败，保留占位记录等待过期任务 file_path=%s uuid=%s: %v", dir, name, err)
		now := repo.Now()
		marked, merr := a.Store.UpdateFileFields(record.ID, map[string]any{"expired_at": now, "expired_count": 0})
		if merr != nil || marked == 0 {
			dirPtr, namePtr := dir, name
			_ = a.Store.CreateFileCode(&repo.FileCode{
				Code: code, Prefix: prefix, Suffix: suffix, UUIDFileName: &namePtr, FilePath: &dirPtr,
				Size: size, ExpiredAt: &now, ExpiredCount: 0, UsedCount: 0, OwnerID: ownerID,
			})
		}
		return
	}
	if err := a.Store.DeleteFileCode(record.ID); err != nil {
		logger.Warnf("分享上传：清理占位记录失败，交给过期任务处理 record_id=%d: %v", record.ID, err)
	}
}

// CompleteChunkedUpload merges chunks and publishes the share record.
func (a *App) CompleteChunkedUpload(uploadID string, session *repo.UploadChunk, expireValue int64, expireStyle string, ownerID *int64, storageLimit int64) (map[string]string, error) {
	if session.Completed {
		return nil, apperr.Conflict("上传会话已完成，仅待清理")
	}
	if a.Upload.IsCancelling(uploadID) {
		return nil, apperr.Conflict("上传会话正在取消")
	}
	if a.Upload.HasActiveChunkUploads(uploadID) {
		return nil, apperr.Conflict("分片正在写入，请稍后再完成上传")
	}
	if !a.Upload.ClaimCompletion(uploadID) {
		return nil, apperr.Conflict("上传会话正在完成")
	}
	defer a.Upload.ReleaseCompletion(uploadID)
	if session.Completed {
		return nil, apperr.Conflict("上传会话已完成，仅待清理")
	}
	st, err := a.Storage()
	if err != nil {
		return nil, err
	}
	effectiveOwner := ownerID
	if effectiveOwner == nil {
		effectiveOwner = session.OwnerID
	}
	if err := a.ReserveStorage("chunk:"+uploadID, session.FileSize, a.ChunkReservationTTL(), effectiveOwner, storageLimit); err != nil {
		return nil, err
	}
	chunks, err := a.Store.ListCompletedChunks(uploadID)
	if err != nil {
		return nil, err
	}
	indexSet := map[int]bool{}
	for _, c := range chunks {
		indexSet[c.ChunkIndex] = true
	}
	complete := len(chunks) == session.TotalChunks
	if complete {
		for i := 0; i < session.TotalChunks; i++ {
			if !indexSet[i] {
				complete = false
				break
			}
		}
	}
	if !complete {
		return nil, apperr.BadRequest("分片不完整")
	}
	if session.FileSize > a.Cfg.Int64("upload_size") {
		cleanupSucceeded := true
		if session.SavePath != nil && *session.SavePath != "" {
			if err := st.CleanChunks(context.Background(), uploadID, *session.SavePath); err != nil {
				cleanupSucceeded = false
				logger.Warnf("分片超限中止：清理分片文件失败 upload_id=%s: %v", uploadID, err)
			}
		}
		if cleanupSucceeded {
			_ = a.Store.DeleteUploadChunks(uploadID)
			_ = a.Store.ReleaseStorage("chunk:" + uploadID)
		}
		return nil, apperr.New(403, fmt.Sprintf("实际上传大小超过限制，最大为 %.2f MB", float64(a.Cfg.Int64("upload_size"))/(1024*1024)))
	}
	savePath := ""
	if session.SavePath != nil {
		savePath = *session.SavePath
	}
	pathDir := ""
	safeName := ""
	if savePath != "" {
		pathDir = parentDirPosix(savePath)
		safeName = pathBasePosix(savePath)
	}
	prefix, suffix := splitExt(safeName)
	expiredAt, expiredCount, usedCount, code, err := a.GetExpireInfo(expireValue, expireStyle)
	if err != nil {
		return nil, err
	}
	claimed, err := a.Store.MarkSessionCompleted(session.ID)
	if err != nil {
		return nil, err
	}
	if !claimed {
		return nil, apperr.Conflict("上传会话已完成，仅待清理")
	}
	resetClaim := func() {
		if err := a.Store.ResetSessionCompleted(session.ID); err != nil {
			logger.Warnf("分片合并失败：恢复会话未完成状态失败 upload_id=%s: %v", uploadID, err)
		}
	}
	records := make(map[int]storage.ChunkRecord, len(chunks))
	for _, c := range chunks {
		records[c.ChunkIndex] = storage.ChunkRecord{ChunkHash: c.ChunkHash, FileSize: c.FileSize, ChunkSize: c.ChunkSize}
	}
	_, fileHash, mergeErr := st.MergeChunks(context.Background(), uploadID, session.TotalChunks, session.ChunkSize, savePath, records)
	mergedCreated := mergeErr == nil
	if mergeErr == nil {
		// If the backend reports a size, it must match the declared size.
		if size, serr := st.GetFileSize(context.Background(), savePath); serr == nil && size != nil && *size != session.FileSize {
			if derr := a.DeleteStoredObject(st, storage.FileRef{FilePath: pathDir, UUIDFileName: safeName}); derr == nil {
				mergedCreated = false
			}
			mergeErr = fmt.Errorf("合并文件大小与声明不符: 期望 %d, 实际 %d", session.FileSize, *size)
		} else if serr != nil {
			logger.Warnf("分片合并后读取文件大小失败 upload_id=%s: %v", uploadID, serr)
		}
	}
	reused := false
	if mergeErr == nil {
		tx, err := a.Store.DB.Begin()
		if err != nil {
			mergeErr = err
		} else {
			var n int
			if err = tx.QueryRow(`SELECT COUNT(1) FROM filecodes WHERE upload_id = ?`, uploadID).Scan(&n); err == nil && n > 0 {
				err = apperr.Conflict("上传会话已完成，仅待清理")
			}
			txDeduped := false
			if err == nil {
				dirPtr, namePtr := pathDir, safeName
				record := &repo.FileCode{
					Code: code, Prefix: prefix, Suffix: suffix, UUIDFileName: &namePtr, FilePath: &dirPtr,
					OwnerID: effectiveOwner, Size: session.FileSize, ExpiredAt: expiredAt, ExpiredCount: expiredCount,
					UsedCount: usedCount, FileHash: &fileHash, IsChunked: true, UploadID: &uploadID,
				}
				if txDeduped, err = a.Store.CreateFileCodeWithDedupTx(tx, record, repo.Now()); err != nil {
					_ = tx.Rollback()
				} else if err = tx.Commit(); err != nil {
					_ = tx.Rollback()
				} else {
					reused = txDeduped
				}
			} else {
				_ = tx.Rollback()
			}
			if err != nil {
				mergeErr = err
			}
		}
	}
	if mergeErr != nil {
		if mergedCreated {
			if derr := a.DeleteStoredObject(st, storage.FileRef{FilePath: pathDir, UUIDFileName: safeName}); derr != nil {
				logger.Warnf("分片合并失败：清理合并文件失败 upload_id=%s: %v", uploadID, derr)
			}
		}
		resetClaim()
		var ae *apperr.Error
		if errors.As(mergeErr, &ae) {
			return nil, ae
		}
		if savePath != "" {
			if cerr := st.CleanChunks(context.Background(), uploadID, savePath); cerr != nil {
				logger.Warnf("分片合并失败：清理临时分片文件失败 upload_id=%s: %v", uploadID, cerr)
			}
		}
		return nil, apperr.Internal("文件合并失败: " + mergeErr.Error())
	}
	if reused {
		a.discardDuplicateObject(st, pathDir, safeName, session.FileSize, effectiveOwner)
	}
	session.Completed = true
	cleanupFailed := false
	chunksCleaned := false
	if savePath != "" {
		if err := st.CleanChunks(context.Background(), uploadID, savePath); err != nil {
			logger.Warnf("分片合并完成：清理临时分片文件失败 upload_id=%s: %v", uploadID, err)
		} else {
			chunksCleaned = true
		}
	} else {
		chunksCleaned = true
	}
	if chunksCleaned {
		if err := a.Store.DeleteUploadChunks(uploadID); err != nil {
			logger.Warnf("分片合并完成：删除上传会话失败 upload_id=%s: %v", uploadID, err)
		}
	}
	if err := a.Store.ReleaseStorage("chunk:" + uploadID); err != nil {
		cleanupFailed = true
		logger.Warnf("分片合并完成：释放分片预留失败 upload_id=%s: %v", uploadID, err)
	}
	if cleanupFailed {
		return nil, apperr.Internal("分享已创建，但清理临时文件失败，请稍后重试")
	}
	return map[string]string{"code": code, "name": safeName}, nil
}

func parentDirPosix(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	idx := strings.LastIndex(p, "/")
	if idx < 0 {
		return ""
	}
	return p[:idx]
}

func pathBasePosix(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if idx := strings.LastIndex(p, "/"); idx >= 0 {
		return p[idx+1:]
	}
	return p
}

// GetStoredDownload returns the download descriptor for a share record.
func (a *App) GetStoredDownload(fc *repo.FileCode, st storage.Storage) (*storage.Download, error) {
	if isLocalRef(fc) {
		return a.buildLocalRefDownload(fc)
	}
	if st == nil {
		var err error
		st, err = a.Storage()
		if err != nil {
			return nil, err
		}
	}
	return st.GetFileResponse(context.Background(), storedFileOf(fc))
}

// Local NAS refs -------------------------------------------------------------

func normalizeLocalRelpath(raw string, allowEmpty bool) (string, error) {
	text := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if text == "" {
		if allowEmpty {
			return "", nil
		}
		return "", apperr.BadRequest("非法文件名")
	}
	if text == "." || text == ".." || strings.HasPrefix(text, "/") || strings.HasPrefix(text, "~") || strings.ContainsRune(text, 0) {
		return "", apperr.BadRequest("非法文件名")
	}
	if first := strings.SplitN(text, "/", 2)[0]; strings.Contains(first, ":") {
		return "", apperr.BadRequest("非法文件名")
	}
	parts := []string{}
	for _, p := range strings.Split(text, "/") {
		if p == "" || p == "." {
			continue
		}
		if p == ".." {
			return "", apperr.BadRequest("非法文件名")
		}
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		return "", apperr.BadRequest("非法文件名")
	}
	rel := strings.Join(parts, "/")
	if len(rel) > 255 {
		return "", apperr.BadRequest("路径过长")
	}
	return rel, nil
}

func (a *App) LocalRoot() string {
	root := filepath.Join(a.DataRoot, "local")
	_ = os.MkdirAll(root, 0o755)
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = root
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return abs
}

// openLocalRoot returns a handle-confined view of data/local. Every local
// share operation resolves paths relative to this directory handle, so a
// concurrent symlink/reparent swap cannot redirect opens or deletes outside
// the root between validation and the actual filesystem operation.
func (a *App) openLocalRoot() (*os.Root, error) {
	root, err := os.OpenRoot(a.LocalRoot())
	if err != nil {
		return nil, apperr.NotFound("目录不存在")
	}
	return root, nil
}

func localRootName(rel string) string {
	if rel == "" {
		return "."
	}
	return filepath.FromSlash(rel)
}

// openLocalRegular opens rel through the confined root and verifies it is a
// regular file. The caller owns the returned file handle.
func (a *App) openLocalRegular(rel, notFound string) (*os.File, os.FileInfo, error) {
	root, err := a.openLocalRoot()
	if err != nil {
		return nil, nil, apperr.NotFound(notFound)
	}
	defer root.Close()
	f, err := root.Open(localRootName(rel))
	if err != nil {
		return nil, nil, apperr.NotFound(notFound)
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, apperr.NotFound(notFound)
	}
	return f, st, nil
}

func (a *App) buildLocalRefDownload(fc *repo.FileCode) (*storage.Download, error) {
	relRaw := ""
	if fc.UUIDFileName != nil {
		relRaw = *fc.UUIDFileName
	}
	rel, err := normalizeLocalRelpath(relRaw, false)
	if err != nil {
		return nil, apperr.NotFound("文件已过期删除")
	}
	f, st, err := a.openLocalRegular(rel, "文件已过期删除")
	if err != nil {
		return nil, err
	}
	filename := fc.Prefix + fc.Suffix
	if filename == "" {
		filename = filepath.Base(rel)
	}
	size := st.Size()
	dl := &storage.Download{Filename: filename, Headers: storage.BuildAttachmentHeaders(filename, &size), MediaType: "application/octet-stream", File: f}
	if dl.Headers == nil {
		dl.Headers = map[string]string{}
	}
	return dl, nil
}

// Presign uploads ------------------------------------------------------------

func (a *App) buildProxyUploadURLs(uploadID string) map[string]any {
	proxy := "/presign/upload/proxy/" + uploadID
	return map[string]any{"proxy_upload_url": proxy, "legacy_proxy_upload_url": "/api" + proxy}
}

func (a *App) PresignUploadInit(fileName string, fileSize int64, expireValue int64, expireStyle string, actor *Actor) (map[string]any, error) {
	if err := a.ValidateFileType(fileName, ""); err != nil {
		return nil, err
	}
	if fileSize > a.Cfg.Int64("upload_size") {
		return nil, apperr.New(403, fmt.Sprintf("文件大小超过限制，最大为 %.2f MB", float64(a.Cfg.Int64("upload_size"))/(1024*1024)))
	}
	if err := a.ValidateExpireStyle(expireStyle); err != nil {
		return nil, err
	}
	if _, err := a.EnforceUploadQuota(actor, fileSize, false); err != nil {
		return nil, err
	}
	uploadID := security.RandomHex(16)
	token := "presign:" + uploadID
	ownerID := actor.EffectiveUserID()
	ttl := a.ChunkReservationTTL()
	if err := a.ReserveStorage(token, fileSize, ttl, ownerID, a.UploadStorageLimit(actor)); err != nil {
		return nil, err
	}
	dir, _, _, filename, savePath := a.BuildFilePath(fileName, uploadID)
	_ = dir
	st, err := a.Storage()
	if err != nil {
		a.ReleaseStorage(token)
		return nil, err
	}
	presigned, err := st.GeneratePresignedUploadURL(context.Background(), savePath, int(ttl))
	if err != nil {
		a.ReleaseStorage(token)
		return nil, err
	}
	mode := "proxy"
	if presigned != "" {
		mode = "direct"
	}
	now := repo.Now()
	session := &repo.PresignSession{
		UploadID: uploadID, FileName: filename, FileSize: fileSize, SavePath: savePath, Mode: mode,
		OwnerID: ownerID, ExpireValue: int(expireValue), ExpireStyle: expireStyle,
		CreatedAt: now, ExpiresAt: now.Add(time.Duration(ttl) * time.Second),
	}
	if err := a.Store.CreatePresignSession(session); err != nil {
		a.ReleaseStorage(token)
		return nil, err
	}
	uploadURL := presigned
	if mode == "proxy" {
		uploadURL = "/presign/upload/proxy/" + uploadID
	}
	detail := map[string]any{
		"upload_id": uploadID, "upload_url": uploadURL, "mode": mode, "expires_in": ttl,
	}
	if mode == "proxy" {
		for k, v := range a.buildProxyUploadURLs(uploadID) {
			detail[k] = v
		}
	}
	return detail, nil
}

func (a *App) GetValidPresignSession(uploadID, expectedMode string) (*repo.PresignSession, error) {
	session, err := a.Store.GetPresignSession(uploadID)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, apperr.NotFound("上传会话不存在")
	}
	if session.Mode == "claiming" || session.Mode == "cleanup" {
		return nil, apperr.Conflict("上传会话已处理或正在处理")
	}
	if session.ExpiresAt.Before(repo.Now()) {
		// Take cleanup ownership through the same guard/transition used by the
		// background task before touching any object, session row or reservation.
		claimed, err := a.claimPresignForCleanup(uploadID, session.Mode)
		if err != nil {
			logger.Warnf("过期预签名会话：接管失败 upload_id=%s: %v", uploadID, err)
			return nil, apperr.NotFound("上传会话已过期")
		}
		if claimed {
			defer a.untrackPresignClaim(uploadID)
			st, serr := a.Storage()
			if serr != nil {
				logger.Warnf("清理过期预签名临时文件失败 upload_id=%s: %v", uploadID, serr)
				return nil, apperr.NotFound("上传会话已过期")
			}
			a.cleanupClaimedPresignSession(st, session)
		}
		return nil, apperr.NotFound("上传会话已过期")
	}
	if expectedMode != "" && session.Mode != expectedMode {
		return nil, apperr.BadRequest("此会话不支持" + expectedMode + "模式")
	}
	return session, nil
}

// cleanupClaimedPresignSession completes cleanup for a session whose row has
// already been atomically moved to cleanup ownership. It refuses to delete a
// staged object once a published file record exists for the upload id.
func (a *App) cleanupClaimedPresignSession(st storage.Storage, session *repo.PresignSession) bool {
	published, err := a.Store.GetFileByUploadID(session.UploadID)
	if err != nil {
		logger.Warnf("清理预签名会话：查询发布记录失败 upload_id=%s: %v", session.UploadID, err)
		return false
	}
	needsObjectCleanup := session.Mode == "direct" || session.Mode == "claiming" || session.Mode == "cleanup"
	if needsObjectCleanup && published == nil {
		if err := a.DeleteStoredObject(st, storage.FileRef{
			FilePath: parentDirPosix(session.SavePath), UUIDFileName: pathBasePosix(session.SavePath),
		}); err != nil {
			logger.Warnf("清理预签名临时文件失败 upload_id=%s: %v", session.UploadID, err)
			return false
		}
	}
	if err := a.Store.DeletePresignSession(session.UploadID); err != nil {
		logger.Warnf("删除预签名会话失败 upload_id=%s: %v", session.UploadID, err)
		return false
	}
	a.ReleaseStorage("presign:" + session.UploadID)
	return true
}

func (a *App) markPresignCleanup(uploadID string) {
	if err := a.Store.MarkPresignCleanup(uploadID); err != nil {
		logger.Warnf("预签名上传：标记待清理失败 upload_id=%s: %v", uploadID, err)
	}
}

func (a *App) trackPresignClaim(uploadID string) {
	a.presignClaimMu.Lock()
	if a.presignClaims == nil {
		a.presignClaims = map[string]int{}
	}
	a.presignClaims[uploadID]++
	a.presignClaimMu.Unlock()
}

func (a *App) untrackPresignClaim(uploadID string) {
	a.presignClaimMu.Lock()
	if n := a.presignClaims[uploadID]; n <= 1 {
		delete(a.presignClaims, uploadID)
	} else {
		a.presignClaims[uploadID] = n - 1
	}
	a.presignClaimMu.Unlock()
}

// claimPresignSession marks the caller as a live owner before performing the
// atomic DB claim. Callers must untrackPresignClaim when work finishes.
func (a *App) claimPresignSession(uploadID, mode string) (bool, error) {
	a.trackPresignClaim(uploadID)
	claimed, err := a.Store.ClaimPresignSession(uploadID, mode)
	if err != nil || !claimed {
		a.untrackPresignClaim(uploadID)
		return claimed, err
	}
	return true, nil
}

// claimPresignForCleanup serializes cleanup state transitions with claim
// registration and refuses to touch sessions owned by a live claimant, even
// when their recorded expiry has already passed.
func (a *App) claimPresignForCleanup(uploadID, mode string) (bool, error) {
	a.presignClaimMu.Lock()
	defer a.presignClaimMu.Unlock()
	if a.presignClaims[uploadID] > 0 {
		return false, nil
	}
	claimed, err := a.Store.ReclaimPresignSession(uploadID, mode)
	if err != nil || !claimed {
		return claimed, err
	}
	if a.presignClaims == nil {
		a.presignClaims = map[string]int{}
	}
	a.presignClaims[uploadID]++
	return true, nil
}

func (a *App) DiscardPresignedUpload(session *repo.PresignSession, st storage.Storage) bool {
	// Keep the session row as cleanup metadata until the staged object and row
	// are actually gone, so transient storage failures can be retried by tasks.
	a.markPresignCleanup(session.UploadID)
	if err := a.DeleteStoredObject(st, storage.FileRef{FilePath: parentDirPosix(session.SavePath), UUIDFileName: pathBasePosix(session.SavePath)}); err != nil {
		logger.Warnf("预签名上传清理：删除临时文件失败 upload_id=%s: %v", session.UploadID, err)
		return false
	}
	if err := a.Store.DeletePresignSession(session.UploadID); err != nil {
		logger.Warnf("预签名上传清理：删除会话记录失败 upload_id=%s: %v", session.UploadID, err)
		return false
	}
	a.ReleaseStorage("presign:" + session.UploadID)
	return true
}

func (a *App) createFileRecord(fileName string, fileSize int64, dir string, expireValue int64, expireStyle string, ownerID *int64, extra map[string]any) (string, bool, error) {
	expiredAt, expiredCount, usedCount, code, err := a.GetExpireInfo(expireValue, expireStyle)
	if err != nil {
		return "", false, err
	}
	prefix, suffix := splitExt(fileName)
	dirPtr, namePtr := dir, fileName
	fc := &repo.FileCode{
		Code: code, Prefix: prefix, Suffix: suffix, UUIDFileName: &namePtr, FilePath: &dirPtr,
		Size: fileSize, ExpiredAt: expiredAt, ExpiredCount: expiredCount, UsedCount: usedCount, OwnerID: ownerID,
	}
	if extra != nil {
		if v, ok := extra["file_hash"].(string); ok {
			fc.FileHash = &v
		}
		if v, ok := extra["is_chunked"].(bool); ok {
			fc.IsChunked = v
		}
		if v, ok := extra["upload_id"].(string); ok {
			fc.UploadID = &v
		}
	}
	reused := false
	if fc.Text == nil && fc.FileHash != nil && *fc.FileHash != "" {
		reused, err = a.Store.CreateFileCodeWithDedup(fc, repo.Now())
	} else {
		err = a.Store.CreateFileCode(fc)
	}
	if err != nil {
		return "", false, err
	}
	return code, reused, nil
}

func (a *App) CommitProxyUpload(session *repo.PresignSession, in UploadInput, storageLimit int64) (string, error) {
	if in.Size > a.Cfg.Int64("upload_size") {
		return "", apperr.New(403, fmt.Sprintf("大小超过限制,最大为%.2f MB", float64(a.Cfg.Int64("upload_size"))/(1024*1024)))
	}
	if err := a.ValidateFileMagic(in.Name, in.ContentType, in.Header); err != nil {
		return "", err
	}
	if in.Size != session.FileSize {
		return "", apperr.BadRequest("文件大小与声明不符")
	}
	st, err := a.Storage()
	if err != nil {
		return "", err
	}
	claimed, err := a.claimPresignSession(session.UploadID, "proxy")
	if err != nil {
		return "", err
	}
	if !claimed {
		return "", apperr.Conflict("上传会话已处理或正在处理")
	}
	defer a.untrackPresignClaim(session.UploadID)
	restore := func() {
		if rerr := a.Store.ReleasePresignClaim(session.UploadID, "proxy"); rerr != nil {
			logger.Warnf("预签名代理上传：恢复会话失败 upload_id=%s: %v", session.UploadID, rerr)
			a.markPresignCleanup(session.UploadID)
		}
	}
	if err := a.ReserveStorage("presign:"+session.UploadID, session.FileSize, a.ChunkReservationTTL(), session.OwnerID, storageLimit); err != nil {
		restore()
		return "", err
	}
	dir := parentDirPosix(session.SavePath)
	base := pathBasePosix(session.SavePath)
	hr := newHashingReader(in.Reader)
	if err := st.SaveFile(context.Background(), hr, session.SavePath, in.ContentType); err != nil {
		if a.rollbackFile(st, dir, base, "预签名代理上传：保存失败", session.UploadID) {
			restore()
		} else {
			a.markPresignCleanup(session.UploadID)
		}
		return "", apperr.Internal("文件保存失败: " + err.Error())
	}
	if hr.n != in.Size {
		if a.rollbackFile(st, dir, base, "预签名代理上传：大小不一致", session.UploadID) {
			restore()
		} else {
			a.markPresignCleanup(session.UploadID)
		}
		return "", apperr.BadRequest("文件大小与声明不符")
	}
	code, reused, err := a.createFileRecord(session.FileName, in.Size, dir, int64(session.ExpireValue), session.ExpireStyle, session.OwnerID, map[string]any{
		"upload_id": session.UploadID, "file_hash": hr.sumHex(),
	})
	if err != nil {
		if a.rollbackFile(st, dir, base, "预签名代理上传：记录创建失败", session.UploadID) {
			restore()
		} else {
			a.markPresignCleanup(session.UploadID)
		}
		return "", err
	}
	if reused {
		a.discardDuplicateObject(st, dir, base, in.Size, session.OwnerID)
	}
	if err := a.Store.DeletePresignSession(session.UploadID); err != nil {
		logger.Warnf("预签名代理上传：删除会话记录失败 upload_id=%s: %v", session.UploadID, err)
		a.markPresignCleanup(session.UploadID)
	}
	a.ReleaseStorage("presign:" + session.UploadID)
	return code, nil
}

func (a *App) ConfirmDirectUpload(session *repo.PresignSession, storageLimit int64) (string, error) {
	st, err := a.Storage()
	if err != nil {
		return "", err
	}
	// Consume the session before doing any publish work. Only one overlapping
	// confirm can win; later callers see no session and receive 404/409.
	claimed, err := a.claimPresignSession(session.UploadID, "direct")
	if err != nil {
		return "", err
	}
	if !claimed {
		return "", apperr.Conflict("上传会话已处理或正在处理")
	}
	defer a.untrackPresignClaim(session.UploadID)
	if err := a.ReserveStorage("presign:"+session.UploadID, session.FileSize, a.ChunkReservationTTL(), session.OwnerID, storageLimit); err != nil {
		a.DiscardPresignedUpload(session, st)
		return "", err
	}
	exists, err := st.FileExists(context.Background(), session.SavePath)
	if err != nil || !exists {
		a.DiscardPresignedUpload(session, st)
		return "", apperr.NotFound("文件未上传或上传失败")
	}
	actual, err := st.GetFileSize(context.Background(), session.SavePath)
	if err != nil || actual == nil {
		a.DiscardPresignedUpload(session, st)
		logger.Warnf("预签名确认：无法读取对象大小 upload_id=%s: %v", session.UploadID, err)
		return "", apperr.Unavailable("无法确认上传对象大小，请稍后重试")
	}
	limit := a.Cfg.Int64("upload_size")
	if *actual > limit {
		a.DiscardPresignedUpload(session, st)
		return "", apperr.New(403, fmt.Sprintf("文件大小超过限制，最大为 %.2f MB", float64(limit)/(1024*1024)))
	}
	if *actual != session.FileSize {
		a.DiscardPresignedUpload(session, st)
		return "", apperr.BadRequest("文件大小与声明不符")
	}
	session.FileSize = *actual
	dir := parentDirPosix(session.SavePath)
	extra := map[string]any{"upload_id": session.UploadID}
	if hash, herr := a.hashStoredObject(context.Background(), st, session.SavePath); herr == nil && hash != "" {
		extra["file_hash"] = hash
	} else if herr != nil {
		logger.Warnf("预签名确认：无法计算对象哈希，跳过去重 upload_id=%s: %v", session.UploadID, herr)
	}
	code, reused, err := a.createFileRecord(session.FileName, session.FileSize, dir, int64(session.ExpireValue), session.ExpireStyle, session.OwnerID, extra)
	if err != nil {
		a.DiscardPresignedUpload(session, st)
		return "", err
	}
	if reused {
		a.discardDuplicateObject(st, dir, pathBasePosix(session.SavePath), session.FileSize, session.OwnerID)
	}
	if err := a.Store.DeletePresignSession(session.UploadID); err != nil {
		logger.Warnf("预签名确认：删除会话记录失败 upload_id=%s: %v", session.UploadID, err)
		a.markPresignCleanup(session.UploadID)
	}
	a.ReleaseStorage("presign:" + session.UploadID)
	return code, nil
}

// CancelPresignSession atomically claims a presign session and deletes its
// temporary object so it cannot race with an in-flight confirm/proxy upload.
func (a *App) CancelPresignSession(session *repo.PresignSession) error {
	mode := session.Mode
	if mode != "direct" && mode != "proxy" {
		return apperr.Conflict("上传会话已处理或正在处理")
	}
	claimed, err := a.claimPresignSession(session.UploadID, mode)
	if err != nil {
		return err
	}
	if !claimed {
		return apperr.Conflict("上传会话已处理或正在处理")
	}
	defer a.untrackPresignClaim(session.UploadID)
	if mode == "direct" {
		st, err := a.Storage()
		if err != nil {
			if rerr := a.Store.ReleasePresignClaim(session.UploadID, mode); rerr != nil {
				logger.Warnf("取消预签名会话：恢复会话失败 upload_id=%s: %v", session.UploadID, rerr)
				a.markPresignCleanup(session.UploadID)
			}
			return err
		}
		if err := a.DeleteStoredObject(st, storage.FileRef{FilePath: parentDirPosix(session.SavePath), UUIDFileName: pathBasePosix(session.SavePath)}); err != nil {
			logger.Warnf("取消预签名会话：清理临时文件失败 upload_id=%s: %v", session.UploadID, err)
			if rerr := a.Store.ReleasePresignClaim(session.UploadID, mode); rerr != nil {
				logger.Warnf("取消预签名会话：恢复会话失败 upload_id=%s: %v", session.UploadID, rerr)
				a.markPresignCleanup(session.UploadID)
			}
			return apperr.Unavailable("临时文件清理失败，请稍后重试")
		}
	}
	if err := a.Store.DeletePresignSession(session.UploadID); err != nil {
		logger.Warnf("取消预签名会话：删除会话记录失败 upload_id=%s: %v", session.UploadID, err)
		a.markPresignCleanup(session.UploadID)
	}
	a.ReleaseStorage("presign:" + session.UploadID)
	return nil
}

// Chunk helpers --------------------------------------------------------------

func (a *App) ActorOwnerID(actor *Actor) *int64 {
	if actor == nil || actor.IsGuest {
		return nil
	}
	return actor.EffectiveUserID()
}

func (a *App) AssertUploadOwner(ownerID *int64, actor *Actor) error {
	actual := int64(-1)
	if ownerID != nil {
		actual = *ownerID
	}
	expected := int64(-1)
	if actorOwner := a.ActorOwnerID(actor); actorOwner != nil {
		expected = *actorOwner
	}
	if actual != expected {
		return apperr.Forbidden("无权操作该上传会话")
	}
	return nil
}

func (a *App) DeleteUnpublishedFinalObject(uploadID string, savePath *string, st storage.Storage) bool {
	if savePath == nil || *savePath == "" {
		return true
	}
	existing, err := a.Store.GetFileByUploadID(uploadID)
	if err == nil && existing != nil {
		return true
	}
	finalName := pathBasePosix(*savePath)
	if finalName == "" {
		return true
	}
	if err := a.DeleteStoredObject(st, storage.FileRef{FilePath: parentDirPosix(*savePath), UUIDFileName: finalName}); err != nil {
		logger.Warnf("取消分片上传：清理未发布成品失败 upload_id=%s: %v", uploadID, err)
		return false
	}
	return true
}

func (a *App) FinalizeCancelledUpload(uploadID string, savePath *string) bool {
	st, err := a.Storage()
	if err != nil {
		return false
	}
	if !a.DeleteUnpublishedFinalObject(uploadID, savePath, st) {
		return false
	}
	if savePath != nil && *savePath != "" {
		if err := st.CleanChunks(context.Background(), uploadID, *savePath); err != nil {
			logger.Warnf("取消分片上传：清理分片文件失败 upload_id=%s: %v", uploadID, err)
			return false
		}
	}
	if err := a.Store.DeleteUploadChunks(uploadID); err != nil {
		logger.Warnf("取消分片上传：删除上传会话失败 upload_id=%s: %v", uploadID, err)
		return false
	}
	a.Upload.ClearCancelling(uploadID)
	if err := a.Store.ReleaseStorage("chunk:" + uploadID); err != nil {
		logger.Warnf("取消分片上传：释放容量预留失败 upload_id=%s: %v", uploadID, err)
	}
	return true
}

var _ = json.Marshal
var _ = sql.ErrNoRows
