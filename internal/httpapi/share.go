package httpapi

import (
	"context"
	"crypto/subtle"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/service"
	"github.com/qingyu-org/Share/internal/storage"
)

func (s *Server) registerShare(r chi.Router) {
	s.route(r, http.MethodPost, "/share/text/", s.handleShareText)
	s.route(r, http.MethodPost, "/share/file/", s.handleShareFile)
	s.route(r, http.MethodGet, "/share/metadata/", s.handleShareMetadataGet)
	s.route(r, http.MethodPost, "/share/metadata/", s.handleShareMetadataPost)
	s.route(r, http.MethodGet, "/share/select/", s.handleShareSelectGet)
	s.route(r, http.MethodHead, "/share/select/", s.handleShareSelectGet)
	s.route(r, http.MethodPost, "/share/select/", s.handleShareSelectPost)
	r.Get("/share/download", s.wrap(s.handleShareDownload))
	r.Head("/share/download", s.wrap(s.handleShareDownload))
}

func fileExpired(fc *repo.FileCode, now time.Time) bool {
	if fc == nil || fc.ExpiredAt == nil || fc.ExpiredCount <= 0 {
		return true
	}
	if fc.HardExpireAt != nil && !fc.HardExpireAt.After(now) {
		return true
	}
	return !fc.ExpiredAt.After(now)
}

func (s *Server) lookupShareCode(code string, checkExpired bool) (*repo.FileCode, string) {
	normalized, valid := s.App.NormalizeShareCode(code)
	if !valid {
		return nil, "文件不存在"
	}
	fc, err := s.App.Store.GetFileByCode(normalized)
	if err != nil || fc == nil {
		return nil, "文件不存在"
	}
	if fc.FilePath != nil && *fc.FilePath == "local-ref" {
		return nil, "本地文件分享功能已移除"
	}
	if checkExpired && fileExpired(fc, repo.Now()) {
		return nil, "文件已过期"
	}
	return fc, ""
}

func buildFileMetadata(fc *repo.FileCode) map[string]any {
	isText := fc.Text != nil
	var remaining any
	if fc.ExpiredCount > 0 {
		remaining = fc.ExpiredCount
	}
	return map[string]any{
		"code": fc.Code, "name": fc.Prefix + fc.Suffix, "size": fc.Size,
		"type":    map[bool]string{true: "text", false: "file"}[isText],
		"is_text": isText, "created_at": repo.FormatISOValue(fc.CreatedAt),
		"expired_at": repo.FormatISO(fc.ExpiredAt), "expired_count": fc.ExpiredCount,
		"used_count": fc.UsedCount, "remaining_downloads": remaining,
	}
}

func (s *Server) buildSelectDetail(fc *repo.FileCode, st storage.Storage) (map[string]any, error) {
	metadata := buildFileMetadata(fc)
	var downloadURL any
	if fc.Text != nil {
		downloadURL = nil
	} else if fc.ExpiredCount >= 0 {
		downloadURL = s.App.ProxyDownloadURL(fc.Code)
	} else {
		ref := storage.FileRef{Code: fc.Code, Prefix: fc.Prefix, Suffix: fc.Suffix}
		if fc.FilePath != nil {
			ref.FilePath = *fc.FilePath
		}
		if fc.UUIDFileName != nil {
			ref.UUIDFileName = *fc.UUIDFileName
		}
		u, err := st.GetFileURL(context.Background(), ref)
		if err != nil {
			return nil, err
		}
		downloadURL = u
	}
	var content any
	if fc.Text != nil {
		content = *fc.Text
	}
	textVal := downloadURL
	if fc.Text != nil {
		textVal = *fc.Text
	}
	detail := map[string]any{}
	for k, v := range metadata {
		detail[k] = v
	}
	detail["text"] = textVal
	detail["content"] = content
	detail["download_url"] = downloadURL
	return detail, nil
}

func (s *Server) handleShareText(w http.ResponseWriter, r *http.Request) error {
	ip, err := s.checkLimit(r, "upload")
	if err != nil {
		return err
	}
	actor, err := s.shareActor(r)
	if err != nil {
		return err
	}
	data, err := parseBodyModel(r)
	if err != nil {
		return err
	}
	text, err := requireString(data, "text")
	if err != nil {
		return err
	}
	expireValue := s.App.Cfg.DefaultExpireValue()
	if v, ok, err := optionalInt64(data, "expire_value"); err != nil {
		return err
	} else if ok {
		expireValue = v
	}
	if expireValue <= 0 {
		return validationError("expire_value", "Input should be greater than 0", "greater_than")
	}
	expireStyle := stringField(data, "expire_style", s.App.Cfg.DefaultExpireStyle())
	if err := s.App.ValidateExpireStyle(expireStyle); err != nil {
		return err
	}
	textSize := int64(len([]byte(text)))
	limit := s.App.Cfg.Int64("upload_size")
	if textSize > limit {
		return apperr.New(403, fmt.Sprintf("内容超过限制，最大为 %.2f MB", float64(limit)/(1024*1024)))
	}
	res, err := s.App.EnforceUploadQuota(actor, textSize, true)
	if err != nil {
		return err
	}
	code, err := s.App.CreateTextShare(text, expireValue, expireStyle, s.App.ActorOwnerID(actor), s.App.UploadStorageLimit(actor))
	if err != nil {
		s.App.ReleaseUploadQuota(res)
		return err
	}
	_, region, ua := s.requestMeta(r)
	s.App.RecordUpload(actor, code, "Text", textSize, "text", res, ip, region, ua)
	s.App.Limiter("upload").Add(ip)
	return ok(w, map[string]any{"code": code})
}

func (s *Server) handleShareFile(w http.ResponseWriter, r *http.Request) error {
	ip, err := s.checkLimit(r, "upload")
	if err != nil {
		return err
	}
	actor, err := s.shareActor(r)
	if err != nil {
		return err
	}
	limit := s.App.Cfg.Int64("upload_size")
	form, err := s.parseMultipartForm(w, r, 1<<20, multipartBodyLimit(limit))
	if err != nil {
		return err
	}
	defer func() { _ = form.RemoveAll() }()
	expireValue := s.App.Cfg.DefaultExpireValue()
	if raw := formString(form, "expire_value", strconv.FormatInt(expireValue, 10)); raw != "" {
		n, perr := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if perr != nil {
			return validationError("expire_value", "Input should be a valid integer", "int_parsing")
		}
		expireValue = n
	}
	if expireValue <= 0 {
		return validationError("expire_value", "Input should be greater than 0", "greater_than")
	}
	expireStyle := formString(form, "expire_style", s.App.Cfg.DefaultExpireStyle())
	f, fh, err := formFile(form, "file")
	if err != nil {
		return err
	}
	defer f.Close()
	if fh.Size > limit {
		return apperr.New(403, fmt.Sprintf("大小超过限制,最大为%.2f MB", float64(limit)/(1024*1024)))
	}
	header := make([]byte, 64)
	n, _ := io.ReadFull(f, header)
	header = header[:n]
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return apperr.BadRequest("请求体格式错误")
	}
	contentType := fh.Header.Get("Content-Type")
	if err := s.App.ValidateFileMagic(fh.Filename, contentType, header); err != nil {
		return err
	}
	if err := s.App.ValidateExpireStyle(expireStyle); err != nil {
		return err
	}
	size := fh.Size
	res, err := s.App.EnforceUploadQuota(actor, size, true)
	if err != nil {
		return err
	}
	detail, err := s.App.CreateFileShare(service.UploadInput{
		Reader: f, Name: fh.Filename, Size: size, ContentType: contentType, Header: header,
	}, expireValue, expireStyle, s.App.ActorOwnerID(actor), s.App.UploadStorageLimit(actor))
	if err != nil {
		s.App.ReleaseUploadQuota(res)
		return err
	}
	_, region, ua := s.requestMeta(r)
	s.App.RecordUpload(actor, detail["code"], detail["name"], size, "file", res, ip, region, ua)
	s.App.Limiter("upload").Add(ip)
	return ok(w, detail)
}

func (s *Server) handleShareMetadataGet(w http.ResponseWriter, r *http.Request) error {
	ip, err := s.checkLimit(r, "metadata")
	if err != nil {
		return err
	}
	code := r.URL.Query().Get("code")
	fc, msg := s.lookupShareCode(code, true)
	if fc == nil {
		s.App.Limiter("metadata").Add(ip)
		s.recordIPFailure(r, "取件失败", "取件码不存在或已过期")
		return okCode(w, 404, msg)
	}
	return ok(w, buildFileMetadata(fc))
}

func (s *Server) handleShareMetadataPost(w http.ResponseWriter, r *http.Request) error {
	ip, err := s.checkLimit(r, "metadata")
	if err != nil {
		return err
	}
	data, err := parseBodyModel(r)
	if err != nil {
		return err
	}
	code, err := requireString(data, "code")
	if err != nil {
		return err
	}
	fc, msg := s.lookupShareCode(code, true)
	if fc == nil {
		s.App.Limiter("metadata").Add(ip)
		s.recordIPFailure(r, "取件失败", "取件码不存在或已过期")
		return okCode(w, 404, msg)
	}
	return ok(w, buildFileMetadata(fc))
}

func (s *Server) handleShareSelectGet(w http.ResponseWriter, r *http.Request) error {
	ip, err := s.checkLimit(r, "error")
	if err != nil {
		return err
	}
	actor, err := s.downloadActor(r)
	if err != nil {
		return err
	}
	code := r.URL.Query().Get("code")
	fc, msg := s.lookupShareCode(code, true)
	if fc == nil {
		s.App.Limiter("error").Add(ip)
		s.recordIPFailure(r, "取件失败", "取件码不存在或已过期")
		return okCode(w, 404, msg)
	}
	st, err := s.App.Storage()
	if err != nil {
		return err
	}
	size := fc.Size
	if fc.Text != nil {
		size = int64(len([]byte(*fc.Text)))
	}
	res, err := s.App.EnforceDownloadQuota(actor, size)
	if err != nil {
		return err
	}
	_, region, ua := s.requestMeta(r)
	if fc.Text != nil {
		if r.Method == http.MethodHead {
			s.App.ReleaseDownloadQuota(res)
			prefix := fc.Prefix
			if prefix == "" {
				prefix = "Text"
			}
			suffix := fc.Suffix
			if suffix == "" {
				suffix = ".txt"
			}
			return writeTextAttachment(w, r, *fc.Text, prefix+suffix)
		}
		consumedFC, consumed, cerr := s.App.Store.ConsumeFileUsage(fc.ID, repo.Now())
		if cerr != nil {
			s.App.ReleaseDownloadQuota(res)
			return cerr
		}
		if !consumed {
			s.App.ReleaseDownloadQuota(res)
			return okCode(w, 404, "文件已过期")
		}
		s.App.RecordDownload(actor, fc.Code, fc.Prefix+fc.Suffix, size, "text", "ok", res, ip, region, ua)
		_ = consumedFC
		prefix := fc.Prefix
		if prefix == "" {
			prefix = "Text"
		}
		suffix := fc.Suffix
		if suffix == "" {
			suffix = ".txt"
		}
		return writeTextAttachment(w, r, *fc.Text, prefix+suffix)
	}
	dl, err := s.App.GetStoredDownload(fc, st)
	if err != nil {
		s.App.ReleaseDownloadQuota(res)
		return err
	}
	defer closeDownload(dl)
	if r.Method == http.MethodHead {
		s.App.ReleaseDownloadQuota(res)
		return serveDownload(w, r, dl)
	}
	_, consumed, cerr := s.App.Store.ConsumeFileUsage(fc.ID, repo.Now())
	if cerr != nil {
		s.App.ReleaseDownloadQuota(res)
		return cerr
	}
	if !consumed {
		s.App.ReleaseDownloadQuota(res)
		return okCode(w, 404, "文件已过期")
	}
	s.App.RecordDownload(actor, fc.Code, fc.Prefix+fc.Suffix, size, "file", "ok", res, ip, region, ua)
	return serveDownload(w, r, dl)
}

func (s *Server) handleShareSelectPost(w http.ResponseWriter, r *http.Request) error {
	ip, err := s.checkLimit(r, "error")
	if err != nil {
		return err
	}
	actor, err := s.downloadActor(r)
	if err != nil {
		return err
	}
	data, err := parseBodyModel(r)
	if err != nil {
		return err
	}
	code, err := requireString(data, "code")
	if err != nil {
		return err
	}
	fc, msg := s.lookupShareCode(code, true)
	if fc == nil {
		s.App.Limiter("error").Add(ip)
		s.recordIPFailure(r, "取件失败", "取件码不存在或已过期")
		return okCode(w, 404, msg)
	}
	st, err := s.App.Storage()
	if err != nil {
		return err
	}
	detail, err := s.buildSelectDetail(fc, st)
	if err != nil {
		return err
	}
	downloadURL, _ := detail["download_url"].(string)
	consumesOnDownload := strings.HasPrefix(downloadURL, "/share/download?")
	if !consumesOnDownload {
		size := fc.Size
		if fc.Text != nil {
			size = int64(len([]byte(*fc.Text)))
		}
		res, err := s.App.EnforceDownloadQuota(actor, size)
		if err != nil {
			return err
		}
		_, region, ua := s.requestMeta(r)
		consumedFC, consumed, cerr := s.App.Store.ConsumeFileUsage(fc.ID, repo.Now())
		if cerr != nil {
			s.App.ReleaseDownloadQuota(res)
			return cerr
		}
		if !consumed {
			s.App.ReleaseDownloadQuota(res)
			return okCode(w, 404, "文件已过期")
		}
		fileType := "file"
		if fc.Text != nil {
			fileType = "text"
		}
		s.App.RecordDownload(actor, fc.Code, fc.Prefix+fc.Suffix, size, fileType, "ok", res, ip, region, ua)
		for k, v := range buildFileMetadata(consumedFC) {
			detail[k] = v
		}
	}
	return ok(w, detail)
}

func (s *Server) handleShareDownload(w http.ResponseWriter, r *http.Request) error {
	ip, err := s.checkLimit(r, "error")
	if err != nil {
		return err
	}
	actor, err := s.downloadActor(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	if !q.Has("key") {
		return validationError("key", "Field required", "missing")
	}
	if !q.Has("code") {
		return validationError("code", "Field required", "missing")
	}
	key := q.Get("key")
	normalizedCode := strings.TrimSpace(q.Get("code"))
	current, _ := s.App.SelectToken(normalizedCode, 0)
	previous, _ := s.App.SelectToken(normalizedCode, 1)
	valid := subtle.ConstantTimeCompare([]byte(key), []byte(current)) == 1 ||
		subtle.ConstantTimeCompare([]byte(key), []byte(previous)) == 1
	if !valid {
		s.App.Limiter("error").Add(ip)
		s.recordIPFailure(r, "取件鉴权失败", "下载密钥错误")
		return apperr.Forbidden("下载鉴权失败")
	}
	fc, msg := s.lookupShareCode(normalizedCode, true)
	if fc == nil {
		s.recordIPFailure(r, "取件失败", "取件码不存在或已过期")
		return okCode(w, 404, msg)
	}
	st, err := s.App.Storage()
	if err != nil {
		return err
	}
	size := fc.Size
	if fc.Text != nil {
		size = int64(len([]byte(*fc.Text)))
	}
	res, err := s.App.EnforceDownloadQuota(actor, size)
	if err != nil {
		return err
	}
	_, region, ua := s.requestMeta(r)
	if fc.Text != nil && *fc.Text != "" {
		if r.Method == http.MethodHead {
			s.App.ReleaseDownloadQuota(res)
			return ok(w, *fc.Text)
		}
		_, consumed, cerr := s.App.Store.ConsumeFileUsage(fc.ID, repo.Now())
		if cerr != nil {
			s.App.ReleaseDownloadQuota(res)
			return cerr
		}
		if !consumed {
			s.App.ReleaseDownloadQuota(res)
			return okCode(w, 404, "文件已过期")
		}
		s.App.RecordDownload(actor, fc.Code, fc.Prefix+fc.Suffix, size, "text", "ok", res, ip, region, ua)
		return ok(w, *fc.Text)
	}
	dl, err := s.App.GetStoredDownload(fc, st)
	if err != nil {
		s.App.ReleaseDownloadQuota(res)
		return err
	}
	defer closeDownload(dl)
	if r.Method == http.MethodHead {
		s.App.ReleaseDownloadQuota(res)
		return serveDownload(w, r, dl)
	}
	_, consumed, cerr := s.App.Store.ConsumeFileUsage(fc.ID, repo.Now())
	if cerr != nil {
		s.App.ReleaseDownloadQuota(res)
		return cerr
	}
	if !consumed {
		s.App.ReleaseDownloadQuota(res)
		return okCode(w, 404, "文件已过期")
	}
	s.App.RecordDownload(actor, fc.Code, fc.Prefix+fc.Suffix, size, "file", "ok", res, ip, region, ua)
	return serveDownload(w, r, dl)
}
