package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/logger"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/security"
	"github.com/qingyu-org/Share/internal/service"
	"github.com/qingyu-org/Share/internal/storage"
)

func (s *Server) registerChunk(r chi.Router) {
	s.route(r, http.MethodPost, "/chunk/upload/init/", s.handleChunkInit)
	r.Post("/chunk/upload/chunk/{upload_id}/{chunk_index}", s.wrap(s.handleChunkUpload))
	r.Delete("/chunk/upload/{upload_id}", s.wrap(s.handleChunkCancel))
	r.Get("/chunk/upload/status/{upload_id}", s.wrap(s.handleChunkStatus))
	s.route(r, http.MethodPost, "/chunk/upload/complete/{upload_id}", s.handleChunkComplete)
}

func (s *Server) handleChunkInit(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.shareActor(r)
	if err != nil {
		return err
	}
	data, err := parseBodyModel(r)
	if err != nil {
		return err
	}
	fileName, err := requireString(data, "file_name")
	if err != nil {
		return err
	}
	fileSize, err := requireInt64(data, "file_size")
	if err != nil {
		return err
	}
	fileHash, err := requireString(data, "file_hash")
	if err != nil {
		return err
	}
	chunkSize := int64(5 * 1024 * 1024)
	if v, ok, err := optionalInt64(data, "chunk_size"); err != nil {
		return err
	} else if ok {
		chunkSize = v
	}
	rawName := fileName
	if unescaped, uerr := url.PathUnescape(fileName); uerr == nil {
		rawName = unescaped
	}
	safeFileName := security.SanitizeFilename(rawName)
	if err := s.App.ValidateFileType(safeFileName, ""); err != nil {
		return err
	}
	if fileSize <= 0 || chunkSize <= 0 {
		return apperr.BadRequest("文件大小和分片大小必须大于 0")
	}
	limit := s.App.Cfg.Int64("upload_size")
	if fileSize > limit {
		return apperr.New(403, fmt.Sprintf("文件大小超过限制，最大为 %.2f MB", float64(limit)/(1024*1024)))
	}
	maxChunkSize := s.App.Cfg.Int64("max_chunk_size")
	if maxChunkSize > 0 && chunkSize > maxChunkSize {
		return apperr.BadRequest(fmt.Sprintf("分片大小超过限制，单个分片最大为 %.2f MB", float64(maxChunkSize)/(1024*1024)))
	}
	totalChunks := int((fileSize + chunkSize - 1) / chunkSize)
	maxChunkCount := s.App.Cfg.Int64("max_chunk_count")
	if maxChunkCount > 0 && int64(totalChunks) > maxChunkCount {
		return apperr.BadRequest(fmt.Sprintf("分片数量超过限制，单次上传最多 %d 个分片，请增大分片大小", maxChunkCount))
	}
	ownerID := s.App.ActorOwnerID(actor)
	storageLimit := s.App.UploadStorageLimit(actor)
	if _, err := s.App.EnforceUploadQuota(actor, fileSize, false); err != nil {
		return err
	}
	// Guest uploads have no stable owner, so resuming by public file metadata
	// would let one guest take over another guest's upload session. Only
	// authenticated owners may resume their own sessions; guests get a fresh
	// upload_id each time.
	var existing *repo.UploadChunk
	if ownerID != nil {
		existing, err = s.App.Store.FindResumeSession(fileHash, fileSize, safeFileName, ownerID)
		if err != nil {
			return err
		}
	}
	if existing != nil {
		if existing.SavePath == nil || *existing.SavePath == "" {
			_ = s.App.Store.DeleteUploadChunks(existing.UploadID)
			s.App.ReleaseStorage("chunk:" + existing.UploadID)
		} else {
			if err := s.App.ReserveStorage("chunk:"+existing.UploadID, existing.FileSize, s.App.ChunkReservationTTL(), ownerID, storageLimit); err != nil {
				return err
			}
			uploaded, _ := s.App.Store.ListCompletedChunkIndexes(existing.UploadID)
			if uploaded == nil {
				uploaded = []int{}
			}
			return ok(w, map[string]any{
				"existed": false, "upload_id": existing.UploadID, "chunk_size": existing.ChunkSize,
				"total_chunks": existing.TotalChunks, "uploaded_chunks": uploaded,
			})
		}
	}
	uploadID := security.RandomHex(16)
	token := "chunk:" + uploadID
	ttl := s.App.ChunkReservationTTL()
	if err := s.App.ReserveStorage(token, fileSize, ttl, ownerID, storageLimit); err != nil {
		return err
	}
	_, _, _, sanitized, savePath := s.App.BuildFilePath(fileName, uploadID)
	session := &repo.UploadChunk{
		UploadID: uploadID, ChunkIndex: -1, TotalChunks: totalChunks, FileSize: fileSize,
		ChunkSize: chunkSize, ChunkHash: fileHash, FileName: sanitized, SavePath: &savePath,
		OwnerID: ownerID, Completed: false,
	}
	if err := s.App.Store.CreateUploadChunk(session); err != nil {
		s.App.ReleaseStorage(token)
		return err
	}
	return ok(w, map[string]any{
		"existed": false, "upload_id": uploadID, "chunk_size": chunkSize,
		"total_chunks": totalChunks, "uploaded_chunks": []int{},
	})
}

func (s *Server) discardSavedChunk(uploadID string, idx int, savePath string) {
	_ = s.App.Store.DeleteChunk(uploadID, idx)
	if savePath != "" {
		if st, err := s.App.Storage(); err == nil {
			if cerr := st.CleanChunks(context.Background(), uploadID, savePath); cerr != nil {
				logger.Warnf("取消/完成竞态：清理迟到分片文件失败 upload_id=%s: %v", uploadID, cerr)
			}
		}
	}
}

func (s *Server) handleChunkUpload(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.shareActor(r)
	if err != nil {
		return err
	}
	uploadID := chi.URLParam(r, "upload_id")
	idx, perr := strconv.Atoi(chi.URLParam(r, "chunk_index"))
	if perr != nil {
		return apperr.New(422, []map[string]any{{"loc": []string{"path", "chunk_index"}, "msg": "Input should be a valid integer", "type": "int_parsing"}})
	}
	session, err := s.App.Store.GetUploadSession(uploadID)
	if err != nil {
		return err
	}
	if session == nil {
		return apperr.NotFound("上传会话不存在")
	}
	if err := s.App.AssertUploadOwner(session.OwnerID, actor); err != nil {
		return err
	}
	if session.Completed {
		return apperr.Conflict("上传会话已完成，仅待清理")
	}
	if s.App.Upload.IsCancelling(uploadID) {
		return apperr.Conflict("上传会话正在取消")
	}
	if s.App.Upload.IsCompletionActive(uploadID) {
		return apperr.Conflict("上传正在完成合并，请稍后再试")
	}
	if idx < 0 || idx >= session.TotalChunks {
		return apperr.BadRequest("无效的分片索引")
	}
	limit := s.App.Cfg.Int64("upload_size")
	if session.FileSize > limit {
		return apperr.New(403, fmt.Sprintf("文件大小超过限制，最大为 %.2f MB", float64(limit)/(1024*1024)))
	}
	maxChunkSize := s.App.Cfg.Int64("max_chunk_size")
	if maxChunkSize > 0 && session.ChunkSize > maxChunkSize {
		return apperr.BadRequest(fmt.Sprintf("分片大小超过限制，单个分片最大为 %.2f MB", float64(maxChunkSize)/(1024*1024)))
	}
	existingChunk, err := s.App.Store.GetChunk(uploadID, idx, true)
	if err != nil {
		return err
	}
	if existingChunk != nil {
		return ok(w, map[string]any{"chunk_hash": existingChunk.ChunkHash, "skipped": true})
	}
	expectedSize := storage.ChunkByteCount(session.FileSize, session.ChunkSize, idx)
	st, err := s.App.Storage()
	if err != nil {
		return err
	}
	savePath := ""
	if session.SavePath != nil {
		savePath = *session.SavePath
	}
	s.App.Upload.BeginChunkUpload(uploadID)
	defer func() {
		s.App.Upload.EndChunkUpload(uploadID)
		if s.App.Upload.IsCancelling(uploadID) && !s.App.Upload.HasActiveChunkUploads(uploadID) && s.App.Upload.ClaimCancelFinalization(uploadID) {
			s.App.FinalizeCancelledUpload(uploadID, session.SavePath)
			s.App.Upload.ReleaseCancelFinalization(uploadID)
		}
	}()
	if err := s.App.ReserveStorage("chunk:"+uploadID, session.FileSize, s.App.ChunkReservationTTL(), session.OwnerID, s.App.UploadStorageLimit(actor)); err != nil {
		return err
	}
	maxConcurrent := s.App.Cfg.Int("max_concurrent_chunk_uploads")
	if !s.App.Upload.TryBeginChunkRequest(maxConcurrent) {
		return apperr.New(503, map[string]any{
			"code": "CHUNK_UPLOAD_BUSY", "message": "服务器分片上传并发已满，请稍后点击“继续上传”",
		})
	}
	defer s.App.Upload.EndChunkRequest()

	form, err := s.parseMultipartForm(w, r, 1<<20, multipartBodyLimit(expectedSize))
	if err != nil {
		return err
	}
	defer func() { _ = form.RemoveAll() }()
	chunkFile, _, err := formFile(form, "chunk")
	if err != nil {
		return err
	}
	defer chunkFile.Close()

	hasher := sha256.New()
	var header []byte
	total := int64(0)
	buf := make([]byte, 256*1024)
	for total <= expectedSize {
		remaining := expectedSize + 1 - total
		toRead := int64(len(buf))
		if remaining < toRead {
			toRead = remaining
		}
		n, rerr := chunkFile.Read(buf[:toRead])
		if n > 0 {
			block := buf[:n]
			if header == nil {
				headerLen := n
				if headerLen > 64 {
					headerLen = 64
				}
				header = append([]byte(nil), block[:headerLen]...)
			}
			hasher.Write(block)
			total += int64(n)
			if total > expectedSize {
				break
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return rerr
		}
		if n == 0 {
			break
		}
	}
	if total != expectedSize {
		return apperr.BadRequest(fmt.Sprintf("分片大小不符: 分片%d 预期 %d 字节，实际 %d 字节", idx, expectedSize, total))
	}
	if idx == 0 {
		if err := s.App.ValidateFileMagic(session.FileName, "", header); err != nil {
			return err
		}
	}
	chunkHash := hex.EncodeToString(hasher.Sum(nil))
	if _, err := chunkFile.Seek(0, io.SeekStart); err != nil {
		return apperr.Internal("分片保存失败: " + err.Error())
	}
	if err := st.SaveChunkStream(r.Context(), uploadID, idx, chunkFile, expectedSize, chunkHash, savePath); err != nil {
		return apperr.Internal("分片保存失败: " + err.Error())
	}

	fresh, err := s.App.Store.GetUploadSession(uploadID)
	if err != nil {
		return err
	}
	if fresh == nil || s.App.Upload.IsCancelling(uploadID) {
		s.discardSavedChunk(uploadID, idx, savePath)
		return apperr.Conflict("上传会话已取消或已完成")
	}
	if fresh.Completed {
		return apperr.Conflict("上传会话已完成，仅待清理")
	}
	record := &repo.UploadChunk{
		UploadID: uploadID, ChunkIndex: idx, ChunkHash: chunkHash, Completed: true,
		FileSize: session.FileSize, TotalChunks: session.TotalChunks, ChunkSize: session.ChunkSize,
		FileName: session.FileName, SavePath: session.SavePath,
	}
	if err := s.App.Store.UpsertChunk(record); err != nil {
		return err
	}
	finalSession, err := s.App.Store.GetUploadSession(uploadID)
	if err != nil {
		return err
	}
	if finalSession == nil || s.App.Upload.IsCancelling(uploadID) {
		s.discardSavedChunk(uploadID, idx, savePath)
		return apperr.Conflict("上传会话已取消或已完成")
	}
	if finalSession.Completed {
		_ = s.App.Store.DeleteChunk(uploadID, idx)
		return apperr.Conflict("上传会话已完成，仅待清理")
	}
	return ok(w, map[string]any{"chunk_hash": chunkHash})
}

func (s *Server) handleChunkCancel(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.shareActor(r)
	if err != nil {
		return err
	}
	uploadID := chi.URLParam(r, "upload_id")
	session, err := s.App.Store.GetUploadSession(uploadID)
	if err != nil {
		return err
	}
	if session == nil {
		return apperr.NotFound("上传会话不存在")
	}
	if err := s.App.AssertUploadOwner(session.OwnerID, actor); err != nil {
		return err
	}
	if session.Completed {
		return apperr.Conflict("上传会话已完成，仅待清理")
	}
	if s.App.Upload.IsCompletionActive(uploadID) {
		return apperr.Conflict("上传正在完成，无法取消")
	}
	s.App.Upload.MarkCancelling(uploadID)
	fresh, err := s.App.Store.GetUploadSession(uploadID)
	if err != nil {
		return err
	}
	if fresh == nil {
		s.App.Upload.ClearCancelling(uploadID)
		return apperr.NotFound("上传会话不存在")
	}
	if fresh.Completed {
		s.App.Upload.ClearCancelling(uploadID)
		return apperr.Conflict("上传会话已完成，仅待清理")
	}
	savePath := fresh.SavePath
	st, err := s.App.Storage()
	if err != nil {
		return err
	}
	if s.App.Upload.HasActiveChunkUploads(uploadID) {
		if !s.App.DeleteUnpublishedFinalObject(uploadID, savePath, st) {
			return apperr.Unavailable("分片清理失败，请稍后重试")
		}
		if savePath != nil && *savePath != "" {
			if err := st.CleanChunks(r.Context(), uploadID, *savePath); err != nil {
				logger.Warnf("取消分片上传：清理分片文件失败 upload_id=%s: %v", uploadID, err)
				return apperr.Unavailable("分片清理失败，请稍后重试")
			}
		}
		return ok(w, map[string]any{"message": "上传正在取消，迟到分片将自动清理"})
	}
	if !s.App.Upload.ClaimCancelFinalization(uploadID) {
		return ok(w, map[string]any{"message": "上传正在取消"})
	}
	finalized := s.App.FinalizeCancelledUpload(uploadID, savePath)
	s.App.Upload.ReleaseCancelFinalization(uploadID)
	if !finalized {
		return apperr.Unavailable("分片清理失败，请稍后重试")
	}
	return ok(w, map[string]any{"message": "上传已取消"})
}

func (s *Server) completedShareForUpload(uploadID string, actor *service.Actor) *repo.FileCode {
	existing, err := s.App.Store.GetFileByUploadID(uploadID)
	if err != nil || existing == nil {
		return nil
	}
	actual := int64(-1)
	if existing.OwnerID != nil {
		actual = *existing.OwnerID
	}
	expected := int64(-1)
	if owner := s.App.ActorOwnerID(actor); owner != nil {
		expected = *owner
	}
	if actual != expected {
		return nil
	}
	return existing
}

func completedShareDetail(fc *repo.FileCode) map[string]string {
	name := fc.Prefix + fc.Suffix
	if name == "" && fc.UUIDFileName != nil && *fc.UUIDFileName != "" {
		name = *fc.UUIDFileName
	}
	return map[string]string{"code": fc.Code, "name": name}
}

func (s *Server) handleChunkStatus(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.shareActor(r)
	if err != nil {
		return err
	}
	uploadID := chi.URLParam(r, "upload_id")
	session, err := s.App.Store.GetUploadSession(uploadID)
	if err != nil {
		return err
	}
	if session == nil {
		if existing := s.completedShareForUpload(uploadID, actor); existing != nil {
			detail := completedShareDetail(existing)
			return ok(w, map[string]any{
				"upload_id": uploadID, "file_name": detail["name"], "file_size": existing.Size,
				"chunk_size": 0, "total_chunks": 0, "uploaded_chunks": []int{}, "progress": 100,
				"completed": true, "share_code": detail["code"], "share_name": detail["name"],
			})
		}
		return apperr.NotFound("上传会话不存在")
	}
	if err := s.App.AssertUploadOwner(session.OwnerID, actor); err != nil {
		return err
	}
	uploaded, err := s.App.Store.ListCompletedChunkIndexes(uploadID)
	if err != nil {
		return err
	}
	if uploaded == nil {
		uploaded = []int{}
	}
	progress := float64(0)
	if session.TotalChunks > 0 {
		progress = float64(len(uploaded)) / float64(session.TotalChunks) * 100
	}
	detail := map[string]any{
		"upload_id": uploadID, "file_name": session.FileName, "file_size": session.FileSize,
		"chunk_size": session.ChunkSize, "total_chunks": session.TotalChunks,
		"uploaded_chunks": uploaded, "progress": progress, "completed": session.Completed,
	}
	if session.Completed {
		if existing := s.completedShareForUpload(uploadID, actor); existing != nil {
			share := completedShareDetail(existing)
			detail["share_code"] = share["code"]
			detail["share_name"] = share["name"]
		}
	}
	return ok(w, detail)
}

func (s *Server) handleChunkComplete(w http.ResponseWriter, r *http.Request) error {
	data, err := parseBodyModel(r)
	if err != nil {
		return err
	}
	expireValue := s.App.Cfg.DefaultExpireValue()
	if v, ok, err := optionalInt64(data, "expire_value"); err != nil {
		return err
	} else if ok {
		expireValue = v
	}
	expireStyle := stringField(data, "expire_style", s.App.Cfg.DefaultExpireStyle())
	ip, err := s.checkLimit(r, "upload")
	if err != nil {
		return err
	}
	actor, err := s.shareActor(r)
	if err != nil {
		return err
	}
	uploadID := chi.URLParam(r, "upload_id")
	session, err := s.App.Store.GetUploadSession(uploadID)
	if err != nil {
		return err
	}
	if session == nil {
		return apperr.NotFound("上传会话不存在")
	}
	if err := s.App.AssertUploadOwner(session.OwnerID, actor); err != nil {
		return err
	}
	if session.Completed {
		return apperr.Conflict("上传会话已完成，仅待清理")
	}
	if s.App.Upload.IsCancelling(uploadID) {
		return apperr.Conflict("上传会话正在取消")
	}
	if err := s.App.ValidateExpireStyle(expireStyle); err != nil {
		return err
	}
	res, err := s.App.EnforceUploadQuota(actor, session.FileSize, true)
	if err != nil {
		return err
	}
	detail, err := s.App.CompleteChunkedUpload(uploadID, session, expireValue, expireStyle, s.App.ActorOwnerID(actor), s.App.UploadStorageLimit(actor))
	if err != nil {
		s.App.ReleaseUploadQuota(res)
		return err
	}
	_, region, ua := s.requestMeta(r)
	s.App.RecordUpload(actor, detail["code"], detail["name"], session.FileSize, "file", res, ip, region, ua)
	s.App.Limiter("upload").Add(ip)
	return ok(w, detail)
}

var _ = strings.TrimSpace
