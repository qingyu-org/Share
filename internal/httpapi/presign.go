package httpapi

import (
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/service"
)

func (s *Server) registerPresign(r chi.Router, prefix string) {
	s.route(r, http.MethodPost, prefix+"/upload/init", s.handlePresignInit)
	r.Put(prefix+"/upload/proxy/{upload_id}", s.wrap(s.handlePresignProxy))
	r.Post(prefix+"/upload/confirm/{upload_id}", s.wrap(s.handlePresignConfirm))
	r.Get(prefix+"/upload/status/{upload_id}", s.wrap(s.handlePresignStatus))
	r.Delete(prefix+"/upload/{upload_id}", s.wrap(s.handlePresignCancel))
}

func (s *Server) handlePresignInit(w http.ResponseWriter, r *http.Request) error {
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
	detail, err := s.App.PresignUploadInit(fileName, fileSize, expireValue, expireStyle, actor)
	if err != nil {
		return err
	}
	// Count one upload at init, where the presign session (and its storage
	// reservation) is created. The proxy PUT / confirm that follows for that same
	// session must not charge or re-check the limiter: charging twice halved the
	// effective upload allowance and made the commit request trigger a captcha
	// mid-upload after the file bytes had already been sent.
	s.App.Limiter("upload").Add(ip)
	return ok(w, detail)
}

func (s *Server) handlePresignProxy(w http.ResponseWriter, r *http.Request) error {
	ip := s.clientIP(r)
	actor, err := s.shareActor(r)
	if err != nil {
		return err
	}
	uploadID := chi.URLParam(r, "upload_id")
	session, err := s.App.GetValidPresignSession(uploadID, "proxy")
	if err != nil {
		return err
	}
	if err := s.App.AssertUploadOwner(session.OwnerID, actor); err != nil {
		return err
	}
	form, err := s.parseMultipartForm(w, r, 1<<20, multipartBodyLimit(session.FileSize))
	if err != nil {
		return err
	}
	defer func() { _ = form.RemoveAll() }()
	f, fh, err := formFile(form, "file")
	if err != nil {
		return err
	}
	defer f.Close()
	header := make([]byte, 64)
	n, _ := io.ReadFull(f, header)
	header = header[:n]
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return apperr.BadRequest("请求体格式错误")
	}
	res, err := s.App.EnforceUploadQuota(actor, session.FileSize, true)
	if err != nil {
		return err
	}
	code, err := s.App.CommitProxyUpload(session, service.UploadInput{
		Reader: f, Name: session.FileName, Size: fh.Size, ContentType: fh.Header.Get("Content-Type"), Header: header,
	}, s.App.UploadStorageLimit(actor))
	if err != nil {
		s.App.ReleaseUploadQuota(res)
		return err
	}
	_, region, ua := s.requestMeta(r)
	s.App.RecordUpload(actor, code, session.FileName, session.FileSize, "file", res, ip, region, ua)
	return ok(w, map[string]any{"code": code, "name": session.FileName})
}

func (s *Server) handlePresignConfirm(w http.ResponseWriter, r *http.Request) error {
	ip := s.clientIP(r)
	actor, err := s.shareActor(r)
	if err != nil {
		return err
	}
	uploadID := chi.URLParam(r, "upload_id")
	session, err := s.App.GetValidPresignSession(uploadID, "direct")
	if err != nil {
		return err
	}
	if err := s.App.AssertUploadOwner(session.OwnerID, actor); err != nil {
		return err
	}
	res, err := s.App.EnforceUploadQuota(actor, session.FileSize, true)
	if err != nil {
		return err
	}
	code, err := s.App.ConfirmDirectUpload(session, s.App.UploadStorageLimit(actor))
	if err != nil {
		s.App.ReleaseUploadQuota(res)
		return err
	}
	_, region, ua := s.requestMeta(r)
	s.App.RecordUpload(actor, code, session.FileName, session.FileSize, "file", res, ip, region, ua)
	return ok(w, map[string]any{"code": code, "name": session.FileName})
}

func (s *Server) handlePresignStatus(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.shareActor(r)
	if err != nil {
		return err
	}
	uploadID := chi.URLParam(r, "upload_id")
	session, err := s.App.Store.GetPresignSession(uploadID)
	if err != nil {
		return err
	}
	if session == nil {
		return apperr.NotFound("上传会话不存在")
	}
	if err := s.App.AssertUploadOwner(session.OwnerID, actor); err != nil {
		return err
	}
	return ok(w, map[string]any{
		"upload_id": session.UploadID, "file_name": session.FileName, "file_size": session.FileSize,
		"mode": session.Mode, "created_at": repo.FormatISOValue(session.CreatedAt),
		"expires_at": repo.FormatISOValue(session.ExpiresAt), "is_expired": session.ExpiresAt.Before(repo.Now()),
	})
}

func (s *Server) handlePresignCancel(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.shareActor(r)
	if err != nil {
		return err
	}
	uploadID := chi.URLParam(r, "upload_id")
	session, err := s.App.Store.GetPresignSession(uploadID)
	if err != nil {
		return err
	}
	if session == nil {
		return apperr.NotFound("上传会话不存在")
	}
	if err := s.App.AssertUploadOwner(session.OwnerID, actor); err != nil {
		return err
	}
	if err := s.App.CancelPresignSession(session); err != nil {
		return err
	}
	return ok(w, map[string]any{"message": "上传会话已取消"})
}
