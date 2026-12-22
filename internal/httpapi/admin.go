package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/service"
)

func (s *Server) registerAdmin(r chi.Router) {
	r.Post("/admin/login", s.wrap(s.handleAdminLogin))
	r.Get("/admin/verify", s.wrap(s.handleAdminVerify))
	r.Post("/admin/logout", s.wrap(s.handleAdminLogout))

	r.Get("/admin/dashboard", s.wrap(s.handleAdminDashboard))
	r.Get("/admin/activities", s.wrap(s.handleAdminActivities))

	r.Delete("/admin/file/delete", s.wrap(s.handleAdminFileDelete))
	r.Delete("/admin/file/batch-delete", s.wrap(s.handleAdminFileBatchDelete))
	r.Post("/admin/file/batch-delete", s.wrap(s.handleAdminFileBatchDelete))
	r.Patch("/admin/file/batch-update", s.wrap(s.handleAdminFileBatchUpdate))
	r.Post("/admin/file/batch-update", s.wrap(s.handleAdminFileBatchUpdate))
	r.Patch("/admin/file/policy-action", s.wrap(s.handleAdminFilePolicyAction))
	r.Post("/admin/file/policy-action", s.wrap(s.handleAdminFilePolicyAction))
	r.Patch("/admin/file/batch-policy-action", s.wrap(s.handleAdminFileBatchPolicyAction))
	r.Post("/admin/file/batch-policy-action", s.wrap(s.handleAdminFileBatchPolicyAction))
	r.Get("/admin/file/list", s.wrap(s.handleAdminFileList))
	r.Get("/admin/file/detail", s.wrap(s.handleAdminFileDetailGet))
	r.Post("/admin/file/detail", s.wrap(s.handleAdminFileDetailPost))
	r.Patch("/admin/file/metadata", s.wrap(s.handleAdminFileMetadata))
	r.Post("/admin/file/metadata", s.wrap(s.handleAdminFileMetadata))
	r.Get("/admin/file/view-presets", s.wrap(s.handleAdminViewPresetsList))
	r.Post("/admin/file/view-presets", s.wrap(s.handleAdminViewPresetSave))
	r.Patch("/admin/file/view-presets", s.wrap(s.handleAdminViewPresetSave))
	r.Delete("/admin/file/view-presets", s.wrap(s.handleAdminViewPresetDelete))
	r.Post("/admin/file/view-presets/delete", s.wrap(s.handleAdminViewPresetDelete))
	r.Get("/admin/config/get", s.wrap(s.handleAdminConfigGet))
	r.Patch("/admin/config/update", s.wrap(s.handleAdminConfigUpdate))
	r.Get("/admin/file/download", s.wrap(s.handleAdminFileDownload))
	r.Get("/admin/file/preview", s.wrap(s.handleAdminFilePreview))
	r.Get("/admin/local/lists", s.wrap(s.handleAdminLocalLists))
	r.Delete("/admin/local/delete", s.wrap(s.handleAdminLocalDelete))
	r.Post("/admin/local/share", s.wrap(s.handleAdminLocalShare))
	r.Patch("/admin/file/update", s.wrap(s.handleAdminFileUpdate))

	r.Get("/admin/console/overview", s.wrap(s.handleAdminConsoleOverview))
	r.Get("/admin/users", s.wrap(s.handleAdminUsersList))
	r.Post("/admin/users", s.wrap(s.handleAdminUserCreate))
	r.Get("/admin/users/{user_id}", s.wrap(s.handleAdminUserGet))
	r.Patch("/admin/users/{user_id}", s.wrap(s.handleAdminUserUpdate))
	r.Delete("/admin/users/{user_id}", s.wrap(s.handleAdminUserDelete))
	r.Post("/admin/users/{user_id}/reset-password", s.wrap(s.handleAdminUserResetPassword))
	r.Post("/admin/users/{user_id}/unlock", s.wrap(s.handleAdminUserUnlock))
	r.Post("/admin/users/{user_id}/renew", s.wrap(s.handleAdminUserRenew))
	r.Post("/admin/users/{user_id}/logout", s.wrap(s.handleAdminUserLogout))
	r.Get("/admin/ip-blacklist", s.wrap(s.handleAdminIPBlacklistList))
	r.Post("/admin/ip-blacklist", s.wrap(s.handleAdminIPBlacklistAdd))
	r.Delete("/admin/ip-blacklist/{rule_id}", s.wrap(s.handleAdminIPBlacklistDelete))
	r.Post("/admin/ip-blacklist/delete", s.wrap(s.handleAdminIPBlacklistDelete))
	r.Get("/admin/logs", s.wrap(s.handleAdminLogs))
	r.Get("/admin/auth-settings", s.wrap(s.handleAdminAuthSettingsGet))
	r.Patch("/admin/auth-settings", s.wrap(s.handleAdminAuthSettingsUpdate))
	r.Post("/admin/smtp/test", s.wrap(s.handleAdminSMTPTest))
	r.Get("/admin/oauth-providers", s.wrap(s.handleAdminProvidersList))
	r.Post("/admin/oauth-providers", s.wrap(s.handleAdminProviderCreate))
	r.Patch("/admin/oauth-providers/{provider_id}", s.wrap(s.handleAdminProviderUpdate))
	r.Delete("/admin/oauth-providers/{provider_id}", s.wrap(s.handleAdminProviderDelete))
	r.Post("/admin/username", s.wrap(s.handleAdminUsername))
	r.Get("/admin/ip2region/status", s.wrap(s.handleAdminIP2RegionStatus))
	r.Post("/admin/ip2region/update", s.wrap(s.handleAdminIP2RegionUpdate))
}

func (s *Server) handleAdminLogin(w http.ResponseWriter, r *http.Request) error {
	data, err := parseBodyModel(r)
	if err != nil {
		return err
	}
	password, err := requireString(data, "password")
	if err != nil {
		return err
	}
	ip, err := s.checkLimit(r, "login")
	if err != nil {
		return err
	}
	_, _, ua := s.requestMeta(r)
	result, err := s.App.AdminLogin(password, ip, ua)
	if err != nil {
		s.App.Limiter("login").Add(ip)
		s.recordIPFailure(r, "管理员登录失败", "管理员密码错误")
		return err
	}
	expiresIn := s.App.Cfg.AdminSessionExpireSeconds()
	setSessionCookie(w, r, result["token"].(string), expiresIn)
	return ok(w, result)
}

func (s *Server) handleAdminVerify(w http.ResponseWriter, r *http.Request) error {
	token := bearerToken(r)
	if token == "" {
		return apperr.Unauthorized("未授权或授权校验失败")
	}
	payload, err := s.App.VerifyToken(token)
	if err != nil {
		return apperr.Unauthorized(err.Error())
	}
	if isAdmin, _ := payload["is_admin"].(bool); !isAdmin {
		return apperr.Unauthorized("未授权或授权校验失败")
	}
	return ok(w, map[string]any{
		"id": "admin", "username": "admin", "token": token, "token_type": "Bearer",
		"expires_at": payload["exp"],
	})
}

func (s *Server) handleAdminLogout(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	clearSessionCookie(w, r)
	return ok(w, map[string]any{"ok": true})
}

func (s *Server) handleAdminDashboard(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	return ok(w, s.App.Dashboard())
}

func (s *Server) handleAdminActivities(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	q := r.URL.Query()
	limit := 20
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			return validationError("limit", "Input should be a valid integer", "int_parsing")
		}
		limit = n
	}
	targetType := q.Get("targetType")
	if targetType == "" {
		targetType = q.Get("target_type")
	}
	return ok(w, s.App.ListAdminActivities(limit, q.Get("action"), targetType, q.Get("keyword")))
}

func requireID(body map[string]any) (int64, error) {
	return requireInt64(body, "id")
}

func requireIDs(body map[string]any) ([]int64, error) {
	raw, ok := body["ids"]
	if !ok || raw == nil {
		return nil, validationError("ids", "Field required", "missing")
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil, validationError("ids", "Input should be a valid list", "list_type")
	}
	out := make([]int64, 0, len(arr))
	for i, item := range arr {
		n, err := requireInt64(map[string]any{"v": item}, "v")
		if err != nil {
			return nil, apperr.New(422, []map[string]any{{"loc": []string{"body", "ids", strconv.Itoa(i)}, "msg": "Input should be a valid integer", "type": "int_parsing"}})
		}
		out = append(out, n)
	}
	return out, nil
}

func optionalIntField(body map[string]any, key string) (*int, error) {
	v, ok := body[key]
	if !ok || v == nil {
		return nil, nil
	}
	n, err := requireInt64(map[string]any{key: v}, key)
	if err != nil {
		return nil, err
	}
	val := int(n)
	return &val, nil
}

func parseExpiredAtValue(v any) (time.Time, bool, error) {
	if v == nil {
		return time.Time{}, false, nil
	}
	if s, ok := v.(string); ok {
		if s == "" {
			return time.Time{}, false, nil
		}
	}
	var str string
	switch t := v.(type) {
	case string:
		str = strings.TrimSpace(t)
	default:
		str = fmt.Sprint(v)
	}
	str = strings.ReplaceAll(str, "Z", "+00:00")
	layouts := []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999999", "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02"}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, str, repo.CST); err == nil {
			return t.In(repo.CST), true, nil
		}
	}
	return time.Time{}, false, apperr.New(422, []map[string]any{{"loc": []string{"body", "expired_at"}, "msg": "Input should be a valid datetime or string", "type": "datetime_parsing"}})
}

func (s *Server) handleAdminFileDelete(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	id, err := requireID(body)
	if err != nil {
		return err
	}
	if err := s.App.DeleteAdminFile(id); err != nil {
		return err
	}
	return ok(w, nil)
}

func (s *Server) handleAdminFileBatchDelete(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	ids, err := requireIDs(body)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return apperr.BadRequest("请选择要删除的文件")
	}
	return ok(w, s.App.DeleteAdminFiles(ids))
}

func (s *Server) handleAdminFileBatchUpdate(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	ids, err := requireIDs(body)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return apperr.BadRequest("请选择要更新的文件")
	}
	update := map[string]any{}
	if v, ok := body["clear_expired_at"]; ok {
		if clear, _ := v.(bool); clear {
			return apperr.BadRequest("已禁用永久分享，不能清空到期时间")
		}
	}
	if v, ok := body["expired_at"]; ok {
		if v == nil {
			return apperr.BadRequest("分享必须有明确的到期时间，不允许永久分享")
		}
		t, present, terr := parseExpiredAtValue(v)
		if terr != nil {
			return terr
		}
		if !present {
			return apperr.BadRequest("分享必须有明确的到期时间，不允许永久分享")
		}
		update["expired_at"] = t
	}
	if v, ok := body["expired_count"]; ok {
		if v == nil {
			return apperr.BadRequest("取件次数不能为空，且不再支持无限次数")
		}
		n, nerr := requireInt64(map[string]any{"expired_count": v}, "expired_count")
		if nerr != nil {
			return nerr
		}
		if n < 1 {
			return apperr.BadRequest("取件次数必须大于 0，且不再支持无限次数")
		}
		update["expired_count"] = int(n)
	}
	if len(update) == 0 {
		return apperr.BadRequest("请选择要更新的字段")
	}
	result, err := s.App.UpdateAdminFiles(ids, update)
	if err != nil {
		return err
	}
	return ok(w, result)
}

func (s *Server) handleAdminFilePolicyAction(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	id, err := requireID(body)
	if err != nil {
		return err
	}
	action, err := requireString(body, "action")
	if err != nil {
		return err
	}
	limit, err := optionalIntField(body, "download_limit")
	if err != nil {
		return err
	}
	detail, err := s.App.ApplyFilePolicyAction(id, action, limit)
	if err != nil {
		return err
	}
	return ok(w, detail)
}

func (s *Server) handleAdminFileBatchPolicyAction(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	ids, err := requireIDs(body)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return apperr.BadRequest("请选择要更新的文件")
	}
	action, err := requireString(body, "action")
	if err != nil {
		return err
	}
	limit, err := optionalIntField(body, "download_limit")
	if err != nil {
		return err
	}
	result, err := s.App.ApplyFilesPolicyAction(ids, action, limit)
	if err != nil {
		return err
	}
	return ok(w, result)
}

func (s *Server) handleAdminFileList(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	q := r.URL.Query()
	page, err := queryInt(r, "page", 1)
	if err != nil {
		return err
	}
	size, err := queryInt(r, "size", 10)
	if err != nil {
		return err
	}
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 1
	}
	if size > 100 {
		size = 100
	}
	sortBy := q.Get("sort_by")
	if sortBy == "" {
		sortBy = "created_at"
	}
	sortOrder := q.Get("sort_order")
	if sortOrder == "" {
		sortOrder = "desc"
	}
	data, total, summary, err := s.App.ListAdminFiles(page, size, q.Get("keyword"), q.Get("status"), q.Get("type"), q.Get("health"), sortBy, sortOrder)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"page": page, "size": size, "data": data, "total": total, "summary": summary})
}

func (s *Server) handleAdminFileDetailGet(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	raw := r.URL.Query().Get("id")
	if raw == "" {
		return validationError("id", "Field required", "missing")
	}
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return validationError("id", "Input should be a valid integer", "int_parsing")
	}
	detail, err := s.App.GetFileDetail(id)
	if err != nil {
		return err
	}
	return ok(w, detail)
}

func (s *Server) handleAdminFileDetailPost(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	id, err := requireID(body)
	if err != nil {
		return err
	}
	detail, err := s.App.GetFileDetail(id)
	if err != nil {
		return err
	}
	return ok(w, detail)
}

func (s *Server) handleAdminFileMetadata(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	id, err := requireID(body)
	if err != nil {
		return err
	}
	_, updateNote := body["note"]
	_, updateTags := body["tags"]
	if !updateNote && !updateTags {
		return apperr.BadRequest("请选择要更新的元数据")
	}
	var note *string
	if updateNote && body["note"] != nil {
		s := fmt.Sprint(body["note"])
		note = &s
	}
	detail, err := s.App.UpdateFileMetadata(id, note, body["tags"], updateNote, updateTags)
	if err != nil {
		return err
	}
	return ok(w, detail)
}

func (s *Server) handleAdminViewPresetsList(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	return ok(w, s.App.ListFileViewPresets())
}

func (s *Server) handleAdminViewPresetSave(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	name, err := requireString(body, "name")
	if err != nil {
		return err
	}
	var presetID *string
	if v, ok := body["id"]; ok && v != nil {
		s := fmt.Sprint(v)
		presetID = &s
	}
	filters := body["filters"]
	if filters == nil {
		filters = body["params"]
	}
	if filters == nil {
		filters = map[string]any{}
	}
	preset, err := s.App.SaveFileViewPreset(presetID, name, filters)
	if err != nil {
		return err
	}
	return ok(w, preset)
}

func (s *Server) handleAdminViewPresetDelete(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	id, err := requireString(body, "id")
	if err != nil {
		return err
	}
	result, err := s.App.DeleteFileViewPreset(id)
	if err != nil {
		return err
	}
	return ok(w, result)
}

func (s *Server) handleAdminConfigGet(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	return ok(w, s.App.GetAdminConfig())
}

func (s *Server) handleAdminConfigUpdate(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	delete(body, "themes_choices")
	if err := s.App.UpdateAdminConfig(r.Context(), body); err != nil {
		return err
	}
	keys := make([]string, 0, len(body))
	for k := range body {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	_ = s.App.RecordAdminActivity("config.update", "config", nil, "system", 1, map[string]any{"fields": keys})
	return ok(w, nil)
}

func (s *Server) handleAdminFileDownload(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	raw := r.URL.Query().Get("id")
	if raw == "" {
		return validationError("id", "Field required", "missing")
	}
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return validationError("id", "Input should be a valid integer", "int_parsing")
	}
	dl, text, err := s.App.AdminDownload(id)
	if err != nil {
		return err
	}
	if text != nil {
		closeDownload(dl)
		return ok(w, *text)
	}
	defer closeDownload(dl)
	return serveDownload(w, r, dl)
}

func (s *Server) handleAdminFilePreview(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	raw := r.URL.Query().Get("id")
	if raw == "" {
		return validationError("id", "Field required", "missing")
	}
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return validationError("id", "Input should be a valid integer", "int_parsing")
	}
	maxChars, err := queryInt(r, "max_chars", 4000)
	if err != nil {
		return err
	}
	preview, err := s.App.PreviewFile(id, maxChars)
	if err != nil {
		return err
	}
	return ok(w, preview)
}

func (s *Server) handleAdminLocalLists(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	result, err := s.App.ListLocalFiles(r.URL.Query().Get("path"))
	if err != nil {
		return err
	}
	return ok(w, result)
}

func (s *Server) handleAdminLocalDelete(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	filename, err := requireString(body, "filename")
	if err != nil {
		return err
	}
	result, err := s.App.DeleteLocalFile(filename)
	if err != nil {
		return err
	}
	_ = s.App.RecordAdminActivity("local_file.delete", "local_file", nil, filename, 1, map[string]any{"success": result != ""})
	return ok(w, result)
}

func (s *Server) handleAdminLocalShare(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.adminActor(r)
	if err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	filename, err := requireString(body, "filename")
	if err != nil {
		return err
	}
	expireValue := s.App.Cfg.DefaultExpireValue()
	if v, ok, err := optionalInt64(body, "expire_value"); err != nil {
		return err
	} else if ok {
		expireValue = v
	}
	expireStyle := stringField(body, "expire_style", s.App.Cfg.DefaultExpireStyle())
	shareInfo, err := s.App.ShareLocalFileOwned(filename, expireValue, expireStyle, s.App.ActorOwnerID(actor))
	if err != nil {
		return err
	}
	_ = s.App.RecordAdminActivity("local_file.share", "file", shareInfo["id"], filename, 1, map[string]any{
		"expire_value": expireValue, "expire_style": expireStyle,
	})
	return ok(w, shareInfo)
}

func (s *Server) handleAdminFileUpdate(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	id, err := requireID(body)
	if err != nil {
		return err
	}
	var code, prefix, suffix *string
	if v, ok := body["code"]; ok && v != nil {
		s := fmt.Sprint(v)
		code = &s
	}
	if v, ok := body["prefix"]; ok && v != nil {
		s := fmt.Sprint(v)
		prefix = &s
	}
	if v, ok := body["suffix"]; ok && v != nil {
		s := fmt.Sprint(v)
		suffix = &s
	}
	var expiredAt any
	if v, ok := body["expired_at"]; ok {
		if v == nil {
			return apperr.BadRequest("分享必须有明确的到期时间，不允许永久分享")
		}
		t, present, terr := parseExpiredAtValue(v)
		if terr != nil {
			return terr
		}
		if !present {
			return apperr.BadRequest("分享必须有明确的到期时间，不允许永久分享")
		}
		expiredAt = t
	}
	expiredCount, err := optionalIntField(body, "expired_count")
	if err != nil {
		return err
	}
	if _, exists := body["expired_count"]; exists && body["expired_count"] == nil {
		return apperr.BadRequest("取件次数不能为空")
	}
	if _, err := s.App.UpdateAdminFile(id, code, prefix, suffix, expiredAt, expiredCount); err != nil {
		return err
	}
	return ok(w, "更新成功")
}

// ---- admin accounts --------------------------------------------------------

func (s *Server) handleAdminConsoleOverview(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	return ok(w, s.App.ConsoleOverview())
}

func (s *Server) handleAdminUsersList(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	q := r.URL.Query()
	page, err := queryInt(r, "page", 1)
	if err != nil {
		return err
	}
	size, err := queryInt(r, "size", 20)
	if err != nil {
		return err
	}
	return ok(w, s.App.AdminListUsers(page, size, q.Get("keyword"), q.Get("status"), q.Get("role")))
}

func (s *Server) handleAdminUserCreate(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	if _, err := requireString(body, "username"); err != nil {
		return err
	}
	if _, err := requireString(body, "password"); err != nil {
		return err
	}
	result, err := s.App.AdminCreateUser(r.Context(), body)
	if err != nil {
		return err
	}
	return ok(w, result)
}

func (s *Server) handleAdminUserGet(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	id, err := pathInt(r, "user_id")
	if err != nil {
		return err
	}
	result, err := s.App.AdminGetUser(id)
	if err != nil {
		return err
	}
	return ok(w, result)
}

func (s *Server) handleAdminUserUpdate(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	id, err := pathInt(r, "user_id")
	if err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	result, err := s.App.AdminUpdateUser(id, body)
	if err != nil {
		return err
	}
	return ok(w, result)
}

func (s *Server) handleAdminUserDelete(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	id, err := pathInt(r, "user_id")
	if err != nil {
		return err
	}
	if err := s.App.AdminDeleteUser(id); err != nil {
		return err
	}
	return ok(w, map[string]any{"ok": true})
}

func (s *Server) handleAdminUserResetPassword(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	id, err := pathInt(r, "user_id")
	if err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	password, err := requireString(body, "password")
	if err != nil {
		return err
	}
	forceChange := true
	if v, ok := body["force_change"]; ok && v != nil {
		if b, ok := v.(bool); ok {
			forceChange = b
		}
	}
	if err := s.App.AdminResetPassword(id, password, forceChange); err != nil {
		return err
	}
	return ok(w, map[string]any{"ok": true})
}

func (s *Server) handleAdminUserUnlock(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	id, err := pathInt(r, "user_id")
	if err != nil {
		return err
	}
	if err := s.App.AdminUnlockUser(id); err != nil {
		return err
	}
	return ok(w, map[string]any{"ok": true})
}

func (s *Server) handleAdminUserRenew(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	id, err := pathInt(r, "user_id")
	if err != nil {
		return err
	}
	days := int64(30)
	if r.Body != nil && r.ContentLength != 0 {
		body, berr := decodeBodyMap(r)
		if berr != nil {
			return berr
		}
		if v, ok := body["days"]; ok && v != nil {
			n, nerr := requireInt64(map[string]any{"days": v}, "days")
			if nerr != nil {
				return nerr
			}
			days = n
		}
	}
	result, err := s.App.AdminRenewUser(id, int(days))
	if err != nil {
		return err
	}
	return ok(w, result)
}

func (s *Server) handleAdminUserLogout(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	id, err := pathInt(r, "user_id")
	if err != nil {
		return err
	}
	if err := s.App.AdminForceLogout(id); err != nil {
		return err
	}
	return ok(w, map[string]any{"ok": true})
}

func (s *Server) handleAdminLogs(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	q := r.URL.Query()
	page, err := queryInt(r, "page", 1)
	if err != nil {
		return err
	}
	size, err := queryInt(r, "size", 20)
	if err != nil {
		return err
	}
	result, err := s.App.AdminLogs(page, size, q.Get("kind"), q.Get("user_id"), q.Get("keyword"), q.Get("ip"), q.Get("region"), q.Get("date_from"), q.Get("date_to"))
	if err != nil {
		return err
	}
	return ok(w, result)
}

func (s *Server) handleAdminAuthSettingsGet(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	return ok(w, s.App.GetAuthSettings())
}

func (s *Server) handleAdminAuthSettingsUpdate(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.adminActor(r)
	if err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	valuesRaw, hasValues := body["values"]
	if !hasValues || valuesRaw == nil {
		return validationError("values", "Field required", "missing")
	}
	values, isMap := valuesRaw.(map[string]any)
	if !isMap {
		return validationError("values", "Input should be a valid dictionary", "dict_type")
	}
	if err := s.App.UpdateAuthSettings(r.Context(), values); err != nil {
		return err
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	s.App.WriteLog("admin_auth_settings", service.LogInput{Actor: actor, Detail: fmt.Sprintf("更新认证设置: %v", keys)})
	return ok(w, map[string]any{"ok": true})
}

func (s *Server) handleAdminSMTPTest(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	email, err := requireString(body, "email")
	if err != nil {
		return err
	}
	if err := s.App.SMTPTest(r.Context(), email); err != nil {
		return err
	}
	return ok(w, map[string]any{"ok": true})
}

func (s *Server) handleAdminProvidersList(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	rows, err := s.App.Store.ListOAuthProviders()
	if err != nil {
		return err
	}
	data := make([]map[string]any, 0, len(rows))
	for _, p := range rows {
		data = append(data, s.App.SerializeProvider(p))
	}
	return ok(w, map[string]any{"data": data})
}

func (s *Server) handleAdminProviderCreate(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.adminActor(r)
	if err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	provider, err := s.App.CreateOAuthProvider(r.Context(), service.ProviderInputFromMap(body))
	if err != nil {
		return err
	}
	s.App.WriteLog("admin_oauth_provider", service.LogInput{Actor: actor, Detail: "新增 OAuth 服务商 " + provider.Slug})
	return ok(w, map[string]any{"provider": s.App.SerializeProvider(provider)})
}

func (s *Server) handleAdminProviderUpdate(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.adminActor(r)
	if err != nil {
		return err
	}
	id, err := pathInt(r, "provider_id")
	if err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	provider, err := s.App.UpdateOAuthProvider(r.Context(), id, service.ProviderInputFromMap(body))
	if err != nil {
		return err
	}
	s.App.WriteLog("admin_oauth_provider", service.LogInput{Actor: actor, Detail: "更新 OAuth 服务商 " + provider.Slug})
	return ok(w, map[string]any{"provider": s.App.SerializeProvider(provider)})
}

func (s *Server) handleAdminProviderDelete(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.adminActor(r)
	if err != nil {
		return err
	}
	id, err := pathInt(r, "provider_id")
	if err != nil {
		return err
	}
	provider, _ := s.App.Store.GetOAuthProviderByID(id)
	if err := s.App.DeleteOAuthProvider(r.Context(), id); err != nil {
		return err
	}
	slug := ""
	if provider != nil {
		slug = provider.Slug
	}
	s.App.WriteLog("admin_oauth_provider", service.LogInput{Actor: actor, Detail: "删除 OAuth 服务商 " + slug})
	return ok(w, map[string]any{"ok": true})
}

func (s *Server) handleAdminUsername(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.adminActor(r)
	if err != nil {
		return err
	}
	if actor.ID != service.AdminUserID {
		return apperr.Forbidden("只有站点管理员可以修改管理员账号")
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	current, err := requireString(body, "current_password")
	if err != nil {
		return err
	}
	username, err := requireString(body, "username")
	if err != nil {
		return err
	}
	ip, err := s.checkLimit(r, "login")
	if err != nil {
		return err
	}
	_, _, ua := s.requestMeta(r)
	result, err := s.App.ChangeAdminUsername(current, username, ip, ua)
	if err != nil {
		var ae *apperr.Error
		if asAppErr(err, &ae) && ae.Status == 400 {
			if msg, ok := ae.Detail.(string); ok && msg == "当前密码不正确" {
				s.App.Limiter("login").Add(ip)
				s.recordIPFailure(r, "管理员验证失败", "修改管理员账号时当前密码错误")
			}
		}
		return err
	}
	if token, _ := result["token"].(string); token != "" {
		setSessionCookie(w, r, token, s.App.Cfg.AdminSessionExpireSeconds())
	}
	return ok(w, result)
}

func (s *Server) handleAdminIP2RegionStatus(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	return ok(w, s.App.IP.Status())
}

func (s *Server) handleAdminIP2RegionUpdate(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	result, err := s.App.IP2RegionUpdate(r.Context())
	if err != nil {
		return err
	}
	return ok(w, result)
}

func (s *Server) handleAdminIPBlacklistList(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.adminActor(r); err != nil {
		return err
	}
	q := r.URL.Query()
	page, err := queryInt(r, "page", 1)
	if err != nil {
		return err
	}
	size, err := queryInt(r, "size", 20)
	if err != nil {
		return err
	}
	return ok(w, s.App.ListIPBlacklist(page, size, q.Get("keyword"), q.Get("source")))
}

func (s *Server) handleAdminIPBlacklistAdd(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.adminActor(r)
	if err != nil {
		return err
	}
	body, err := decodeBodyMap(r)
	if err != nil {
		return err
	}
	rawIP := stringField(body, "ip", "")
	reason := stringField(body, "reason", "")
	var duration *int
	if raw, ok := body["duration_minutes"]; ok && raw != nil {
		n, nerr := requireInt64(map[string]any{"duration_minutes": raw}, "duration_minutes")
		if nerr != nil {
			return nerr
		}
		v := int(n)
		duration = &v
	}
	entry, err := s.App.AddIPBlacklist(actor, rawIP, reason, duration, s.clientIP(r))
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"entry": map[string]any{
		"id": entry.ID, "ip": entry.IP, "reason": entry.Reason, "source": entry.Source,
		"expires_at": repo.FormatISO(entry.ExpiresAt), "created_at": repo.FormatISOValue(entry.CreatedAt),
	}})
}

func (s *Server) handleAdminIPBlacklistDelete(w http.ResponseWriter, r *http.Request) error {
	actor, err := s.adminActor(r)
	if err != nil {
		return err
	}
	var id int64
	if raw := chi.URLParam(r, "rule_id"); raw != "" {
		id, err = strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return validationError("rule_id", "Input should be a valid integer", "int_parsing")
		}
	} else {
		body, berr := decodeBodyMap(r)
		if berr != nil {
			return berr
		}
		id, err = requireID(body)
		if err != nil {
			return err
		}
	}
	if err := s.App.RemoveIPBlacklist(actor, id); err != nil {
		return err
	}
	return ok(w, map[string]any{"ok": true})
}

var _ = json.Marshal
