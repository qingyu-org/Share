package service

import (
	"context"
	"crypto/sha1" //nolint:gosec // used only for stable legacy view preset IDs.
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/logger"
	"github.com/qingyu-org/Share/internal/repo"
	"github.com/qingyu-org/Share/internal/storage"
)

const (
	fileMetadataKeyPrefix = "admin_file_metadata:"
	fileViewPresetsKey    = "admin_file_view_presets"
	adminActivityKey      = "admin_activity_events"
	maxMetadataNoteLength = 2000
	maxMetadataTags       = 12
	maxMetadataTagLength  = 24
	maxViewPresets        = 24
	maxViewPresetNameLen  = 32
	maxViewPresetKeyword  = 80
	maxAdminActivities    = 80
	maxAdminActivityText  = 120
)

var policyActions = map[string]bool{
	"extend_24h": true, "extend_7d": true, "reset_download_limit": true,
}

func (a *App) fileIsExpired(fc *repo.FileCode, now time.Time) bool {
	return shareExpired(fc, now)
}

func nullableFileStrings(fc *repo.FileCode) map[string]any {
	return map[string]any{
		"uuid_file_name": nullableString(fc.UUIDFileName),
		"file_path":      nullableString(fc.FilePath),
		"text":           nullableString(fc.Text),
		"file_hash":      nullableString(fc.FileHash),
		"upload_id":      nullableString(fc.UploadID),
		"owner_id":       nullableInt(fc.OwnerID),
	}
}

func (a *App) secondsBetween(start, end *time.Time) *int64 {
	if start == nil || end == nil {
		return nil
	}
	v := int64(end.Sub(*start).Seconds())
	return &v
}

func (a *App) buildFileStatusInsights(fc *repo.FileCode, detail map[string]any, now time.Time, hasDownloadLimit, isPermanent, canDownload bool) map[string]any {
	var remaining *int64
	if r, ok := detail["remaining_downloads"].(*int64); ok {
		remaining = r
	}
	secUntil := a.secondsBetween(&now, fc.ExpiredAt)
	age := a.secondsBetween(&fc.CreatedAt, &now)
	reasons := []string{}
	if detail["is_expired"].(bool) {
		reasons = append(reasons, "expired")
	}
	if hasDownloadLimit && remaining != nil && *remaining == 0 {
		reasons = append(reasons, "download_limit_exhausted")
	}
	if secUntil != nil && *secUntil > 0 && *secUntil <= 86400 {
		reasons = append(reasons, "expires_soon")
	}
	if fc.UsedCount == 0 {
		reasons = append(reasons, "never_retrieved")
	}
	if !canDownload {
		reasons = append(reasons, "storage_metadata_incomplete")
	}
	if fc.IsChunked {
		reasons = append(reasons, "chunked_upload")
	}
	severity, state, nextAction := "success", "available", "monitor"
	if detail["is_expired"].(bool) || (hasDownloadLimit && remaining != nil && *remaining == 0) {
		severity, state, nextAction = "danger", "expired", "extend_or_delete"
	} else if !canDownload {
		severity, state, nextAction = "danger", "storage_incomplete", "inspect_storage"
	} else if containsString(reasons, "expires_soon") {
		severity, state, nextAction = "warning", "expiring_soon", "extend_expiration"
	} else if isPermanent {
		state, nextAction = "permanent", "monitor"
	}
	var ageVal int64
	if age != nil && *age > 0 {
		ageVal = *age
	}
	return map[string]any{
		"severity":    severity,
		"state":       state,
		"next_action": nextAction,
		"reasons":     reasons,
		"metrics": map[string]any{
			"age_seconds":              ageVal,
			"seconds_until_expiration": nullableInt(secUntil),
			"remaining_downloads":      nullableInt(remaining),
			"used_count":               fc.UsedCount,
		},
	}
}

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func (a *App) buildFileTimeline(fc *repo.FileCode, detail map[string]any, now time.Time, hasDownloadLimit, isPermanent, isText bool) []map[string]any {
	var remaining *int64
	if r, ok := detail["remaining_downloads"].(*int64); ok {
		remaining = r
	}
	secUntil := a.secondsBetween(&now, fc.ExpiredAt)
	createdISO := repo.FormatISOValue(fc.CreatedAt)
	contentType := "file"
	if isText {
		contentType = "text"
	}
	timeline := []map[string]any{
		{"key": "created", "status": "done", "severity": "success", "timestamp": createdISO},
		{"key": "content_ready", "status": "done", "severity": "success", "timestamp": createdISO, "detail": contentType},
	}
	if fc.UploadID != nil && *fc.UploadID != "" {
		timeline = append(timeline, map[string]any{"key": "upload_session", "status": "done", "severity": "info", "timestamp": createdISO, "detail": *fc.UploadID})
	}
	if isPermanent {
		timeline = append(timeline, map[string]any{"key": "expiration_policy", "status": "unlimited", "severity": "success", "timestamp": nil})
	} else if fc.ExpiredAt != nil {
		expired := secUntil != nil && *secUntil <= 0
		status, severity := "pending", "warning"
		if expired {
			status, severity = "expired", "danger"
		}
		timeline = append(timeline, map[string]any{"key": "expiration_policy", "status": status, "severity": severity, "timestamp": repo.FormatISO(fc.ExpiredAt), "value": nullableInt(secUntil)})
	}
	if hasDownloadLimit {
		exhausted := remaining != nil && *remaining == 0
		status, severity := "active", "info"
		if exhausted {
			status, severity = "exhausted", "danger"
		}
		timeline = append(timeline, map[string]any{"key": "download_limit", "status": status, "severity": severity, "timestamp": nil, "value": nullableInt(remaining)})
	} else {
		timeline = append(timeline, map[string]any{"key": "download_limit", "status": "unlimited", "severity": "success", "timestamp": nil, "value": nil})
	}
	retrievedStatus, retrievedSeverity := "pending", "neutral"
	if fc.UsedCount > 0 {
		retrievedStatus, retrievedSeverity = "done", "success"
	}
	timeline = append(timeline, map[string]any{"key": "retrieved", "status": retrievedStatus, "severity": retrievedSeverity, "timestamp": nil, "value": fc.UsedCount})
	return timeline
}

func (a *App) BuildAdminFileItem(fc *repo.FileCode, now time.Time) map[string]any {
	isText := fc.Text != nil
	isExpired := a.fileIsExpired(fc, now)
	name := fc.Prefix + fc.Suffix
	hasDownloadLimit := true
	isPermanent := false
	canDownload := isText || (fc.FilePath != nil && *fc.FilePath != "") || (fc.UUIDFileName != nil && *fc.UUIDFileName != "")
	remainingVal := int64(fc.ExpiredCount)
	if remainingVal < 0 {
		remainingVal = 0
	}
	remaining := &remainingVal
	status := "active"
	if isExpired {
		status = "expired"
	}
	typ := "file"
	if isText {
		typ = "text"
	}
	item := map[string]any{
		"id":                  fc.ID,
		"code":                fc.Code,
		"prefix":              fc.Prefix,
		"suffix":              fc.Suffix,
		"size":                fc.Size,
		"expired_at":          repo.FormatISO(fc.ExpiredAt),
		"expired_count":       fc.ExpiredCount,
		"used_count":          fc.UsedCount,
		"created_at":          repo.FormatISOValue(fc.CreatedAt),
		"is_chunked":          fc.IsChunked,
		"is_local_ref":        isLocalRef(fc),
		"name":                name,
		"type":                typ,
		"status":              status,
		"is_text":             isText,
		"is_expired":          isExpired,
		"remaining_downloads": nullableInt(remaining),
	}
	for k, v := range nullableFileStrings(fc) {
		item[k] = v
	}
	item["status_insights"] = a.buildFileStatusInsights(fc, item, now, hasDownloadLimit, isPermanent, canDownload)
	return item
}

func (a *App) GetFileDetail(id int64) (map[string]any, error) {
	fc, err := a.Store.GetFileByID(id)
	if err != nil {
		return nil, err
	}
	if fc == nil {
		return nil, apperr.NotFound("文件不存在")
	}
	now := repo.Now()
	detail := a.BuildAdminFileItem(fc, now)
	isText := fc.Text != nil
	hasDownloadLimit := true
	isPermanent := false
	textLength := 0
	if fc.Text != nil {
		textLength = len([]rune(*fc.Text))
	}
	canDownload := isText || (fc.FilePath != nil && *fc.FilePath != "") || (fc.UUIDFileName != nil && *fc.UUIDFileName != "")
	insights := a.buildFileStatusInsights(fc, detail, now, hasDownloadLimit, isPermanent, canDownload)
	timeline := a.buildFileTimeline(fc, detail, now, hasDownloadLimit, isPermanent, isText)
	name := detail["name"].(string)
	detail["filename"] = name
	detail["display_name"] = name
	detail["is_permanent"] = isPermanent
	detail["has_download_limit"] = hasDownloadLimit
	detail["has_expiration_time"] = fc.ExpiredAt != nil
	detail["text_length"] = textLength
	detail["can_preview_text"] = isText
	detail["can_download"] = canDownload
	detail["storage_backend"] = a.Cfg.String("file_storage")
	detail["policy"] = map[string]any{
		"expired_at": repo.FormatISO(fc.ExpiredAt), "expired_count": fc.ExpiredCount,
		"remaining_downloads": detail["remaining_downloads"], "is_expired": detail["is_expired"],
		"is_permanent": isPermanent,
	}
	detail["storage"] = map[string]any{
		"backend": a.Cfg.String("file_storage"), "file_path": nullableString(fc.FilePath),
		"uuid_file_name": nullableString(fc.UUIDFileName), "file_hash": nullableString(fc.FileHash),
		"is_chunked": fc.IsChunked, "upload_id": nullableString(fc.UploadID),
	}
	detail["status_insights"] = insights
	detail["timeline"] = timeline
	a.attachOwnerNames([]map[string]any{detail})
	metadata, _ := a.GetFileMetadata(id)
	detail["metadata"] = metadata
	detail["note"] = metadata["note"]
	detail["tags"] = metadata["tags"]
	detail["metadata_updated_at"] = metadata["updated_at"]
	return detail, nil
}

func (a *App) attachOwnerNames(items []map[string]any) {
	ids := map[int64]bool{}
	for _, item := range items {
		if id, ok := item["owner_id"].(int64); ok && id != 0 {
			ids[id] = true
		}
	}
	names := map[int64]string{}
	for id := range ids {
		if u, _ := a.Store.GetUserByID(id); u != nil {
			names[id] = u.Username
		}
	}
	for _, item := range items {
		raw := item["owner_id"]
		switch v := raw.(type) {
		case int64:
			if v == 0 {
				item["owner_name"] = "管理员"
			} else if name, ok := names[v]; ok {
				item["owner_name"] = name
			} else {
				item["owner_name"] = fmt.Sprintf("用户#%d", v)
			}
		default:
			item["owner_name"] = "游客"
		}
	}
}

func emptyHealthSummary() map[string]any {
	return map[string]any{
		"health_attention_count": 0, "health_danger_count": 0, "health_warning_count": 0,
		"expiring_soon_count": 0, "storage_issue_count": 0, "never_retrieved_count": 0,
		"healthy_count": 0, "permanent_count": 0,
	}
}

func accumulateHealthSummary(summary map[string]any, item map[string]any) {
	insights, _ := item["status_insights"].(map[string]any)
	if insights == nil {
		return
	}
	reasons, _ := insights["reasons"].([]string)
	severity, _ := insights["severity"].(string)
	state, _ := insights["state"].(string)
	inc := func(key string) { summary[key] = summary[key].(int) + 1 }
	if severity == "danger" || severity == "warning" {
		inc("health_attention_count")
	}
	if severity == "danger" {
		inc("health_danger_count")
	}
	if severity == "warning" {
		inc("health_warning_count")
	}
	if severity == "success" {
		inc("healthy_count")
	}
	if state == "permanent" {
		inc("permanent_count")
	}
	if containsString(reasons, "expires_soon") {
		inc("expiring_soon_count")
	}
	if containsString(reasons, "storage_metadata_incomplete") {
		inc("storage_issue_count")
	}
	if containsString(reasons, "never_retrieved") {
		inc("never_retrieved_count")
	}
}

func (a *App) BuildFileHealthSummary(files []*repo.FileCode, now time.Time) map[string]any {
	summary := emptyHealthSummary()
	for _, fc := range files {
		item := a.BuildAdminFileItem(fc, now)
		accumulateHealthSummary(summary, item)
	}
	return summary
}

func normalizeSortBy(v string) string {
	v = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(v, "-", "_")))
	switch v {
	case "created_at", "createdat":
		return "created_at"
	case "expired_at", "expiredat":
		return "expired_at"
	case "name", "size", "used_count", "usedcount", "code":
		if v == "usedcount" {
			return "used_count"
		}
		return v
	}
	return "created_at"
}

func sortValue(item map[string]any, field string) any {
	switch field {
	case "created_at":
		if s, ok := item["created_at"].(string); ok {
			return s
		}
		return ""
	case "expired_at":
		if s, ok := item["expired_at"].(string); ok {
			return s
		}
		return ""
	case "name":
		return item["name"].(string)
	case "size":
		return item["size"].(int64)
	case "used_count":
		return int64(item["used_count"].(int))
	case "code":
		return item["code"].(string)
	}
	return ""
}

func compareSortValues(a, b any) int {
	switch av := a.(type) {
	case string:
		bv, _ := b.(string)
		if av < bv {
			return -1
		}
		if av > bv {
			return 1
		}
		return 0
	case int64:
		bv, _ := b.(int64)
		if av < bv {
			return -1
		}
		if av > bv {
			return 1
		}
		return 0
	}
	return 0
}

func (a *App) matchFileHealth(item map[string]any, health string) bool {
	if health == "" || health == "all" {
		return true
	}
	insights, _ := item["status_insights"].(map[string]any)
	severity, _ := insights["severity"].(string)
	state, _ := insights["state"].(string)
	reasons, _ := insights["reasons"].([]string)
	switch health {
	case "attention":
		return severity == "danger" || severity == "warning"
	case "danger":
		return severity == "danger"
	case "warning":
		return severity == "warning"
	case "expired":
		return state == "expired" || item["is_expired"].(bool)
	case "expiring_soon":
		return containsString(reasons, "expires_soon")
	case "storage_issue":
		return state == "storage_incomplete" || containsString(reasons, "storage_metadata_incomplete")
	case "never_retrieved":
		return containsString(reasons, "never_retrieved")
	case "healthy":
		return severity == "success"
	case "permanent":
		return state == "permanent"
	}
	return true
}

func (a *App) ListAdminFiles(page, size int, keyword, status, fileType, health, sortBy, sortOrder string) ([]map[string]any, int, map[string]any, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 1
	}
	if size > 100 {
		size = 100
	}
	keyword = strings.ToLower(strings.TrimSpace(keyword))
	status = strings.ToLower(strings.TrimSpace(status))
	fileType = strings.ToLower(strings.TrimSpace(fileType))
	health = strings.ToLower(strings.TrimSpace(health))
	sortBy = normalizeSortBy(sortBy)
	reverse := strings.ToLower(strings.TrimSpace(sortOrder)) != "asc"
	all, err := a.Store.ListAllFiles()
	if err != nil {
		return nil, 0, nil, err
	}
	now := repo.Now()
	summary := emptyHealthSummary()
	summary["total_files"] = len(all)
	summary["active_count"] = 0
	summary["expired_count"] = 0
	summary["text_count"] = 0
	summary["file_count"] = 0
	summary["chunked_count"] = 0
	var storageUsed int64
	var usedCount int64
	items := make([]map[string]any, 0, len(all))
	for _, fc := range all {
		item := a.BuildAdminFileItem(fc, now)
		if item["is_expired"].(bool) {
			summary["expired_count"] = summary["expired_count"].(int) + 1
		} else {
			summary["active_count"] = summary["active_count"].(int) + 1
		}
		if item["is_text"].(bool) {
			summary["text_count"] = summary["text_count"].(int) + 1
		} else {
			summary["file_count"] = summary["file_count"].(int) + 1
		}
		if fc.IsChunked {
			summary["chunked_count"] = summary["chunked_count"].(int) + 1
		}
		accumulateHealthSummary(summary, item)
		if !isLocalRef(fc) {
			storageUsed += fc.Size
		}
		usedCount += int64(fc.UsedCount)
		items = append(items, item)
	}
	// Attach responsibility labels before filtering so admins can search by
	// responsible user (管理员 / 游客 / username).
	a.attachOwnerNames(items)
	enriched := make([]map[string]any, 0, len(items))
	for idx, fc := range all {
		item := items[idx]
		if status == "active" && item["is_expired"].(bool) {
			continue
		}
		if status == "expired" && !item["is_expired"].(bool) {
			continue
		}
		if fileType == "text" && !item["is_text"].(bool) {
			continue
		}
		if fileType == "file" && item["is_text"].(bool) {
			continue
		}
		if fileType == "chunked" && !fc.IsChunked {
			continue
		}
		if !a.matchFileHealth(item, health) {
			continue
		}
		if keyword != "" {
			matched := false
			for _, v := range []any{item["code"], item["name"], item["prefix"], item["suffix"], item["file_hash"], item["text"], item["owner_name"]} {
				if v != nil && strings.Contains(strings.ToLower(fmt.Sprint(v)), keyword) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		enriched = append(enriched, item)
	}
	summary["storage_used"] = storageUsed
	summary["used_count"] = usedCount
	sort.SliceStable(enriched, func(i, j int) bool {
		cmp := compareSortValues(sortValue(enriched[i], sortBy), sortValue(enriched[j], sortBy))
		if reverse {
			return cmp > 0
		}
		return cmp < 0
	})
	total := len(enriched)
	start := (page - 1) * size
	if start > total {
		start = total
	}
	end := start + size
	if end > total {
		end = total
	}
	return enriched[start:end], total, summary, nil
}

func (a *App) deleteFileCode(fc *repo.FileCode, st storage.Storage) error {
	if err := a.DeleteFileRecord(fc, st); err != nil {
		return err
	}
	_ = a.Store.DeleteKV(fmt.Sprintf("%s%d", fileMetadataKeyPrefix, fc.ID))
	return nil
}

func (a *App) fileActivityName(fc *repo.FileCode) string {
	name := fc.Prefix + fc.Suffix
	if name == "" {
		return fc.Code
	}
	return name
}

func (a *App) DeleteAdminFile(id int64) error {
	fc, err := a.Store.GetFileByID(id)
	if err != nil {
		return err
	}
	if fc == nil {
		return apperr.NotFound("FileCodes does not exist")
	}
	st, err := a.Storage()
	if err != nil {
		return err
	}
	targetName := a.fileActivityName(fc)
	if err := a.deleteFileCode(fc, st); err != nil {
		return err
	}
	_ = a.RecordAdminActivity("file.delete", "file", id, targetName, 1, nil)
	return nil
}

func (a *App) DeleteAdminFiles(ids []int64) map[string]any {
	unique := uniqueInt64s(ids)
	deleted := []int64{}
	missing := []int64{}
	failed := []map[string]any{}
	st, _ := a.Storage()
	for _, id := range unique {
		fc, err := a.Store.GetFileByID(id)
		if err != nil || fc == nil {
			missing = append(missing, id)
			continue
		}
		if err := a.deleteFileCode(fc, st); err != nil {
			failed = append(failed, map[string]any{"id": id, "reason": err.Error()})
			continue
		}
		deleted = append(deleted, id)
	}
	if len(deleted) > 0 {
		_ = a.RecordAdminActivity("files.batch_delete", "file", nil, "", len(deleted), map[string]any{
			"requested_count": len(ids), "unique_count": len(unique), "deleted": deleted, "missing": missing, "failed_count": len(failed),
		})
	}
	return map[string]any{
		"requested_count": len(ids), "unique_count": len(unique), "deleted_count": len(deleted),
		"missing_count": len(missing), "failed_count": len(failed),
		"deleted": deleted, "missing": missing, "failed": failed,
	}
}

func uniqueInt64s(ids []int64) []int64 {
	seen := map[int64]bool{}
	out := []int64{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (a *App) validateAdminFilePolicyFields(fields map[string]any, fc *repo.FileCode, now time.Time) error {
	if v, ok := fields["expired_at"]; ok {
		t, ok := v.(time.Time)
		if !ok {
			return apperr.BadRequest("分享必须有明确的到期时间，不允许永久分享")
		}
		if _, err := a.validateShareExpiry(&t, now); err != nil {
			return err
		}
		if fc != nil {
			capTime := a.shareMaxExpireFromCreation(fc, now)
			if t.After(capTime) {
				return apperr.BadRequest("到期时间不能超过该分享创建后的最长持有期限")
			}
		}
	}
	if v, ok := fields["expired_count"]; ok {
		n, ok := v.(int)
		if !ok {
			return apperr.BadRequest("取件次数必须是整数")
		}
		if err := a.validateShareRemaining(n); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) UpdateAdminFiles(ids []int64, fields map[string]any) (map[string]any, error) {
	now := repo.Now()
	if err := a.validateAdminFilePolicyFields(fields, nil, now); err != nil {
		return nil, err
	}
	unique := uniqueInt64s(ids)
	updated := []int64{}
	missing := []int64{}
	failed := []map[string]any{}
	for _, id := range unique {
		fc, err := a.Store.GetFileByID(id)
		if err != nil || fc == nil {
			missing = append(missing, id)
			continue
		}
		if err := a.validateAdminFilePolicyFields(fields, fc, now); err != nil {
			return nil, err
		}
		if _, err := a.Store.UpdateFileFields(id, fields); err != nil {
			failed = append(failed, map[string]any{"id": id, "reason": err.Error()})
			continue
		}
		updated = append(updated, id)
	}
	if len(updated) > 0 {
		fieldNames := make([]string, 0, len(fields))
		for k := range fields {
			fieldNames = append(fieldNames, k)
		}
		sort.Strings(fieldNames)
		_ = a.RecordAdminActivity("files.batch_update", "file", nil, "", len(updated), map[string]any{
			"fields": fieldNames, "requested_count": len(ids), "unique_count": len(unique),
			"updated": updated, "missing": missing, "failed_count": len(failed),
		})
	}
	return map[string]any{
		"requested_count": len(ids), "unique_count": len(unique), "updated_count": len(updated),
		"missing_count": len(missing), "failed_count": len(failed),
		"updated": updated, "missing": missing, "failed": failed,
	}, nil
}

func (a *App) UpdateAdminFile(id int64, code, prefix, suffix *string, expiredAt any, expiredCount *int) (map[string]any, error) {
	fc, err := a.Store.GetFileByID(id)
	if err != nil {
		return nil, err
	}
	if fc == nil {
		return nil, apperr.NotFound("文件不存在")
	}
	fields := map[string]any{}
	if code != nil && *code != fc.Code {
		exists, _ := a.Store.FileCodeExists(*code)
		if exists {
			return nil, apperr.BadRequest("code已存在")
		}
		fields["code"] = *code
	}
	if prefix != nil && *prefix != fc.Prefix {
		fields["prefix"] = *prefix
	}
	if suffix != nil && *suffix != fc.Suffix {
		fields["suffix"] = *suffix
	}
	if expiredAt != nil && fmt.Sprint(expiredAt) != "" {
		if t, ok := expiredAt.(time.Time); ok {
			if fc.ExpiredAt == nil || !fc.ExpiredAt.Equal(t) {
				fields["expired_at"] = t
			}
		}
	}
	if expiredCount != nil && *expiredCount != fc.ExpiredCount {
		fields["expired_count"] = *expiredCount
	}
	names := []string{}
	if len(fields) > 0 {
		targetName := a.fileActivityName(fc)
		if err := a.validateAdminFilePolicyFields(fields, fc, repo.Now()); err != nil {
			return nil, err
		}
		if _, err := a.Store.UpdateFileFields(id, fields); err != nil {
			return nil, err
		}
		for k := range fields {
			names = append(names, k)
		}
		sort.Strings(names)
		_ = a.RecordAdminActivity("file.update", "file", id, targetName, 1, map[string]any{"fields": names})
	}
	return map[string]any{"updated": len(fields) > 0, "fields": names}, nil
}

func (a *App) buildPolicyUpdate(fc *repo.FileCode, action string, now time.Time, downloadLimit *int) (map[string]any, error) {
	action = strings.ToLower(strings.TrimSpace(action))
	extend := func(d time.Duration) (map[string]any, error) {
		start := now
		if fc.ExpiredAt != nil && fc.ExpiredAt.After(now) {
			start = *fc.ExpiredAt
		}
		target := start.Add(d)
		capTime := a.shareMaxExpireFromCreation(fc, now)
		if target.After(capTime) {
			target = capTime
		}
		if !target.After(now) {
			return nil, apperr.Conflict("已达到最长保存时间上限")
		}
		return map[string]any{"expired_at": target}, nil
	}
	switch action {
	case "extend_24h":
		return extend(24 * time.Hour)
	case "extend_7d":
		return extend(7 * 24 * time.Hour)
	case "make_permanent":
		return nil, apperr.BadRequest("已禁用永久分享，请使用有限时间续期")
	case "reset_download_limit":
		next := 5
		if downloadLimit != nil {
			next = *downloadLimit
		}
		if err := a.validateShareRemaining(next); err != nil {
			return nil, err
		}
		update := map[string]any{"expired_count": next}
		if shareExpired(fc, now) {
			capTime := a.shareMaxExpireFromCreation(fc, now)
			if !capTime.After(now) {
				return nil, apperr.Conflict("该分享已超过最长持有期限，无法重置取件次数")
			}
			ttl := 24 * time.Hour
			if max := time.Duration(a.Cfg.MaxSaveSeconds()) * time.Second; ttl > max {
				ttl = max
			}
			target := now.Add(ttl)
			if target.After(capTime) {
				target = capTime
			}
			update["expired_at"] = target
		}
		return update, nil
	}
	return nil, apperr.BadRequest("不支持的策略动作")
}

func (a *App) ApplyFilePolicyAction(id int64, action string, downloadLimit *int) (map[string]any, error) {
	fc, err := a.Store.GetFileByID(id)
	if err != nil {
		return nil, err
	}
	if fc == nil {
		return nil, apperr.NotFound("文件不存在")
	}
	action = strings.ToLower(strings.TrimSpace(action))
	update, err := a.buildPolicyUpdate(fc, action, repo.Now(), downloadLimit)
	if err != nil {
		return nil, err
	}
	if _, err := a.Store.UpdateFileFields(id, update); err != nil {
		return nil, err
	}
	_ = a.RecordAdminActivity("file.policy_action", "file", id, a.fileActivityName(fc), 1, map[string]any{"policy_action": action})
	return a.GetFileDetail(id)
}

func (a *App) ApplyFilesPolicyAction(ids []int64, action string, downloadLimit *int) (map[string]any, error) {
	unique := uniqueInt64s(ids)
	action = strings.ToLower(strings.TrimSpace(action))
	if !policyActions[action] {
		return nil, apperr.BadRequest("不支持的策略动作")
	}
	if action == "reset_download_limit" {
		next := 5
		if downloadLimit != nil {
			next = *downloadLimit
		}
		if err := a.validateShareRemaining(next); err != nil {
			return nil, err
		}
	}
	now := repo.Now()
	updated := []int64{}
	missing := []int64{}
	failed := []map[string]any{}
	for _, id := range unique {
		fc, err := a.Store.GetFileByID(id)
		if err != nil || fc == nil {
			missing = append(missing, id)
			continue
		}
		update, err := a.buildPolicyUpdate(fc, action, now, downloadLimit)
		if err != nil {
			failed = append(failed, map[string]any{"id": id, "reason": err.Error()})
			continue
		}
		if _, err := a.Store.UpdateFileFields(id, update); err != nil {
			failed = append(failed, map[string]any{"id": id, "reason": err.Error()})
			continue
		}
		updated = append(updated, id)
	}
	if len(updated) > 0 {
		_ = a.RecordAdminActivity("files.batch_policy_action", "file", nil, "", len(updated), map[string]any{
			"policy_action": action, "requested_count": len(ids), "unique_count": len(unique),
			"updated": updated, "missing": missing, "failed_count": len(failed),
		})
	}
	return map[string]any{
		"requested_count": len(ids), "unique_count": len(unique), "updated_count": len(updated),
		"missing_count": len(missing), "failed_count": len(failed), "action": action,
		"updated": updated, "missing": missing, "failed": failed,
	}, nil
}

// Metadata / presets / activities --------------------------------------------

func normalizeMetadataNote(note *string) string {
	if note == nil {
		return ""
	}
	return truncateRunes(strings.TrimSpace(*note), maxMetadataNoteLength)
}

func normalizeMetadataTags(tags any) []string {
	var raw []string
	switch v := tags.(type) {
	case nil:
		return []string{}
	case string:
		raw = []string{v}
	case []string:
		raw = v
	case []any:
		for _, item := range v {
			raw = append(raw, fmt.Sprint(item))
		}
	default:
		return []string{}
	}
	out := []string{}
	seen := map[string]bool{}
	for _, t := range raw {
		tag := truncateRunes(strings.TrimSpace(t), maxMetadataTagLength)
		if tag == "" {
			continue
		}
		key := strings.ToLower(tag)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, tag)
		if len(out) >= maxMetadataTags {
			break
		}
	}
	return out
}

func (a *App) GetFileMetadata(fileID int64) (map[string]any, error) {
	raw, ok, err := a.Store.GetKV(fmt.Sprintf("%s%d", fileMetadataKeyPrefix, fileID))
	if err != nil {
		return nil, err
	}
	meta := map[string]any{}
	if ok && len(raw) > 0 {
		_ = json.Unmarshal(raw, &meta)
	}
	note := ""
	if v, ok := meta["note"]; ok && v != nil {
		s := fmt.Sprint(v)
		note = normalizeMetadataNote(&s)
	}
	updated := meta["updated_at"]
	if updated == nil {
		updated = meta["updatedAt"]
	}
	return map[string]any{"note": note, "tags": normalizeMetadataTags(meta["tags"]), "updated_at": updated}, nil
}

func (a *App) UpdateFileMetadata(id int64, note *string, tags any, updateNote, updateTags bool) (map[string]any, error) {
	fc, err := a.Store.GetFileByID(id)
	if err != nil {
		return nil, err
	}
	if fc == nil {
		return nil, apperr.NotFound("文件不存在")
	}
	current, _ := a.GetFileMetadata(id)
	if updateNote {
		current["note"] = normalizeMetadataNote(note)
	}
	if updateTags {
		current["tags"] = normalizeMetadataTags(tags)
	}
	current["updated_at"] = repo.Now().Format("2006-01-02T15:04:05.999999+08:00")
	if err := a.Store.SetKV(fmt.Sprintf("%s%d", fileMetadataKeyPrefix, id), current); err != nil {
		return nil, err
	}
	tagsCount := 0
	if t, ok := current["tags"].([]string); ok {
		tagsCount = len(t)
	}
	_ = a.RecordAdminActivity("file.metadata_update", "file", id, a.fileActivityName(fc), 1, map[string]any{
		"update_note": updateNote, "update_tags": updateTags, "tag_count": tagsCount,
	})
	return a.GetFileDetail(id)
}

func (a *App) getFileViewPresets() []map[string]any {
	raw, ok, _ := a.Store.GetKV(fileViewPresetsKey)
	if !ok || len(raw) == 0 {
		return []map[string]any{}
	}
	var wrapper map[string]any
	_ = json.Unmarshal(raw, &wrapper)
	var list []any
	if l, ok := wrapper["presets"].([]any); ok {
		list = l
	} else if l, ok := wrapper["items"].([]any); ok {
		list = l
	}
	out := []map[string]any{}
	seen := map[string]bool{}
	for _, rawPreset := range list {
		p, ok := rawPreset.(map[string]any)
		if !ok {
			continue
		}
		name := strings.TrimSpace(fmt.Sprint(p["name"]))
		if name == "" || name == "<nil>" {
			continue
		}
		id := strings.TrimSpace(fmt.Sprint(p["id"]))
		if id == "" || id == "<nil>" {
			id = a.buildViewPresetID(name, nil)
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		filters := p["filters"]
		if filters == nil {
			filters = p["params"]
		}
		updated := p["updated_at"]
		if updated == nil {
			updated = p["updatedAt"]
		}
		out = append(out, map[string]any{
			"id": id, "name": truncateRunes(name, maxViewPresetNameLen),
			"filters": normalizePresetFilters(filters), "created_at": p["created_at"], "updated_at": updated,
		})
		if len(out) >= maxViewPresets {
			break
		}
	}
	return out
}

func normalizePresetFilters(raw any) map[string]any {
	filters, _ := raw.(map[string]any)
	if filters == nil {
		filters = map[string]any{}
	}
	sortBy := fmt.Sprint(firstNonNil(filters["sortBy"], filters["sort_by"], "created_at"))
	sortBy = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(sortBy, "-", "_")))
	validSort := map[string]bool{"created_at": true, "expired_at": true, "name": true, "size": true, "used_count": true, "code": true}
	if !validSort[sortBy] {
		sortBy = "created_at"
	}
	sortOrder := strings.ToLower(strings.TrimSpace(fmt.Sprint(firstNonNil(filters["sortOrder"], filters["sort_order"], "desc"))))
	if sortOrder != "asc" && sortOrder != "desc" {
		sortOrder = "desc"
	}
	size := 10
	if n, ok := configInt(filters["size"]); ok {
		size = int(n)
	}
	if size < 1 {
		size = 1
	}
	if size > 100 {
		size = 100
	}
	choice := func(v any, allowed map[string]bool) string {
		s := strings.ToLower(strings.TrimSpace(fmt.Sprint(firstNonNil(v, "all"))))
		if allowed[s] {
			return s
		}
		return "all"
	}
	statusSet := map[string]bool{"all": true, "active": true, "expired": true}
	typeSet := map[string]bool{"all": true, "file": true, "text": true, "chunked": true}
	healthSet := map[string]bool{"all": true, "attention": true, "danger": true, "warning": true, "healthy": true, "expired": true, "expiring_soon": true, "storage_issue": true, "never_retrieved": true, "permanent": true}
	keyword := ""
	if v := filters["keyword"]; v != nil {
		keyword = truncateRunes(strings.TrimSpace(fmt.Sprint(v)), maxViewPresetKeyword)
	}
	return map[string]any{
		"keyword": keyword, "status": choice(filters["status"], statusSet), "type": choice(filters["type"], typeSet),
		"health": choice(filters["health"], healthSet), "sort_by": sortBy, "sort_order": sortOrder, "size": size,
	}
}

func firstNonNil(values ...any) any {
	for _, v := range values {
		if v != nil {
			return v
		}
	}
	return nil
}

func configInt(v any) (int64, bool) {
	switch t := v.(type) {
	case float64:
		return int64(t), true
	case int:
		return int64(t), true
	case int64:
		return t, true
	case string:
		var n int64
		_, err := fmt.Sscanf(strings.TrimSpace(t), "%d", &n)
		return n, err == nil
	}
	return 0, false
}

func sha1Hex(s string) string {
	sum := sha1.Sum([]byte(s)) //nolint:gosec // stable legacy view preset ID, not security.
	return hex.EncodeToString(sum[:])
}

func (a *App) buildViewPresetID(name string, ts *time.Time) string {
	seed := "saved"
	if ts != nil {
		seed = fmt.Sprintf("%d", ts.UnixMilli())
	}
	return fmt.Sprintf("view_%s_%s", seed, sha1Hex(name)[:8])
}

func (a *App) saveViewPresets(presets []map[string]any) error {
	return a.Store.SetKV(fileViewPresetsKey, map[string]any{"presets": presets})
}

func (a *App) ListFileViewPresets() map[string]any {
	presets := a.getFileViewPresets()
	return map[string]any{"presets": presets, "total": len(presets)}
}

func (a *App) SaveFileViewPreset(presetID *string, name string, filters any) (map[string]any, error) {
	normalizedName := strings.TrimSpace(name)
	if normalizedName == "" {
		return nil, apperr.BadRequest("请输入视图名称")
	}
	normalizedName = truncateRunes(normalizedName, maxViewPresetNameLen)
	normalizedFilters := normalizePresetFilters(filters)
	a.ConfigMu.Lock()
	presets := a.getFileViewPresets()
	now := repo.Now()
	updatedAt := now.Format("2006-01-02T15:04:05.999999+08:00")
	target := -1
	if presetID != nil {
		for i, p := range presets {
			if p["id"] == *presetID {
				target = i
				break
			}
		}
	}
	isUpdate := target >= 0
	var nextPreset map[string]any
	if isUpdate {
		preset := presets[target]
		nextPreset = map[string]any{
			"id": preset["id"], "name": normalizedName, "filters": normalizedFilters,
			"created_at": preset["created_at"], "updated_at": updatedAt,
		}
		presets[target] = nextPreset
	} else {
		if len(presets) >= maxViewPresets {
			a.ConfigMu.Unlock()
			return nil, apperr.BadRequest("视图预设数量已达上限")
		}
		id := ""
		if presetID != nil && *presetID != "" {
			id = *presetID
		} else {
			id = a.buildViewPresetID(normalizedName, &now)
		}
		nextPreset = map[string]any{
			"id": id, "name": normalizedName, "filters": normalizedFilters,
			"created_at": updatedAt, "updated_at": updatedAt,
		}
		presets = append(presets, nextPreset)
	}
	err := a.saveViewPresets(presets)
	a.ConfigMu.Unlock()
	if err != nil {
		return nil, err
	}
	action := "file.view_preset_create"
	if isUpdate {
		action = "file.view_preset_update"
	}
	_ = a.RecordAdminActivity(action, "view_preset", nextPreset["id"], normalizedName, 1, map[string]any{"filters": normalizedFilters})
	return nextPreset, nil
}

func (a *App) DeleteFileViewPreset(presetID string) (map[string]any, error) {
	presetID = strings.TrimSpace(presetID)
	if presetID == "" {
		return nil, apperr.BadRequest("请选择要删除的视图预设")
	}
	a.ConfigMu.Lock()
	presets := a.getFileViewPresets()
	deletedName := ""
	next := []map[string]any{}
	for _, p := range presets {
		if p["id"] == presetID {
			deletedName = fmt.Sprint(p["name"])
			continue
		}
		next = append(next, p)
	}
	if len(next) == len(presets) {
		a.ConfigMu.Unlock()
		return nil, apperr.NotFound("视图预设不存在")
	}
	err := a.saveViewPresets(next)
	a.ConfigMu.Unlock()
	if err != nil {
		return nil, err
	}
	_ = a.RecordAdminActivity("file.view_preset_delete", "view_preset", presetID, deletedName, 1, nil)
	return map[string]any{"deleted_preset_id": presetID, "total": len(next)}, nil
}

func (a *App) getAdminActivities() []map[string]any {
	raw, ok, _ := a.Store.GetKV(adminActivityKey)
	if !ok || len(raw) == 0 {
		return []map[string]any{}
	}
	var wrapper map[string]any
	_ = json.Unmarshal(raw, &wrapper)
	var list []any
	if l, ok := wrapper["activities"].([]any); ok {
		list = l
	} else if l, ok := wrapper["items"].([]any); ok {
		list = l
	}
	out := []map[string]any{}
	seen := map[string]bool{}
	for _, item := range list {
		activity := normalizeAdminActivity(item)
		if activity == nil {
			continue
		}
		id := activity["id"].(string)
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, activity)
		if len(out) >= maxAdminActivities {
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return fmt.Sprint(out[i]["created_at"]) > fmt.Sprint(out[j]["created_at"])
	})
	return out
}

func normalizeAdminActivityText(v any) string {
	if v == nil {
		return ""
	}
	return truncateRunes(strings.TrimSpace(fmt.Sprint(v)), maxAdminActivityText)
}

func normalizeAdminActivity(raw any) map[string]any {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	action := normalizeAdminActivityText(m["action"])
	if action == "" {
		return nil
	}
	targetType := normalizeAdminActivityText(firstNonNil(m["target_type"], m["targetType"], "system"))
	targetName := normalizeAdminActivityText(firstNonNil(m["target_name"], m["targetName"]))
	createdAt := firstNonNil(m["created_at"], m["createdAt"])
	if createdAt == nil || fmt.Sprint(createdAt) == "" {
		return nil
	}
	targetID := firstNonNil(m["target_id"], m["targetId"])
	count := 1
	if n, ok := configInt(firstNonNil(m["count"], 1)); ok && n >= 1 {
		count = int(n)
	}
	meta, _ := m["meta"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
	}
	id := normalizeAdminActivityText(m["id"])
	if id == "" {
		id = buildActivityID(action, targetType, targetID, targetName, nil, fmt.Sprint(createdAt))
	}
	return map[string]any{
		"id": id, "action": action, "target_type": targetType, "target_id": targetID,
		"target_name": targetName, "count": count, "meta": meta, "created_at": fmt.Sprint(createdAt),
	}
}

func buildActivityID(action, targetType string, targetID any, targetName string, ts *time.Time, seed string) string {
	timestampSeed := seed
	if timestampSeed == "" {
		timestampSeed = "activity"
	}
	if ts != nil {
		timestampSeed = fmt.Sprintf("%d", ts.UnixMilli())
	}
	targetIDStr := ""
	if targetID != nil {
		targetIDStr = fmt.Sprint(targetID)
	}
	digest := sha1Hex(fmt.Sprintf("%s:%s:%s:%s:%s", timestampSeed, action, targetType, targetIDStr, targetName))[:10]
	return "act_" + timestampSeed + "_" + digest
}

func (a *App) RecordAdminActivity(action, targetType string, targetID any, targetName string, count int, meta map[string]any) error {
	now := repo.Now()
	if count < 1 {
		count = 1
	}
	if meta == nil {
		meta = map[string]any{}
	}
	activity := normalizeAdminActivity(map[string]any{
		"id": buildActivityID(action, targetType, targetID, targetName, &now, ""), "action": action,
		"target_type": targetType, "target_id": targetID, "target_name": targetName, "count": count,
		"meta": meta, "created_at": now.Format("2006-01-02T15:04:05.999999+08:00"),
	})
	if activity == nil {
		return nil
	}
	a.ConfigMu.Lock()
	activities := a.getAdminActivities()
	next := []map[string]any{activity}
	for _, item := range activities {
		if item["id"] != activity["id"] {
			next = append(next, item)
		}
	}
	if len(next) > maxAdminActivities {
		next = next[:maxAdminActivities]
	}
	err := a.Store.SetKV(adminActivityKey, map[string]any{"activities": next})
	a.ConfigMu.Unlock()
	return err
}

func activityMatchesKeyword(activity map[string]any, keyword string) bool {
	values := []any{activity["action"], activity["target_type"], activity["target_id"], activity["target_name"]}
	if meta, ok := activity["meta"].(map[string]any); ok {
		for _, v := range meta {
			values = append(values, v)
		}
	}
	for _, v := range values {
		if v != nil && strings.Contains(strings.ToLower(fmt.Sprint(v)), keyword) {
			return true
		}
	}
	return false
}

func activityOptions(activities []map[string]any, field string) []map[string]any {
	type opt struct {
		label string
		count int
	}
	counters := map[string]*opt{}
	for _, activity := range activities {
		raw := normalizeAdminActivityText(activity[field])
		if raw == "" {
			continue
		}
		key := strings.ToLower(raw)
		if counters[key] == nil {
			counters[key] = &opt{label: raw}
		}
		counters[key].count++
	}
	keys := make([]string, 0, len(counters))
	for k := range counters {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		ci, cj := counters[keys[i]].count, counters[keys[j]].count
		if ci != cj {
			return ci > cj
		}
		return keys[i] < keys[j]
	})
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		out = append(out, map[string]any{"value": k, "label": counters[k].label, "count": counters[k].count})
	}
	return out
}

func (a *App) ListAdminActivities(limit int, action, targetType, keyword string) map[string]any {
	if limit < 1 {
		limit = 8
	}
	if limit > maxAdminActivities {
		limit = maxAdminActivities
	}
	activities := a.getAdminActivities()
	normAction := strings.ToLower(normalizeAdminActivityText(action))
	normTarget := strings.ToLower(normalizeAdminActivityText(targetType))
	normKeyword := strings.ToLower(normalizeAdminActivityText(keyword))
	filtered := []map[string]any{}
	for _, activity := range activities {
		if normAction != "" && strings.ToLower(fmt.Sprint(activity["action"])) != normAction {
			continue
		}
		if normTarget != "" && strings.ToLower(fmt.Sprint(activity["target_type"])) != normTarget {
			continue
		}
		if normKeyword != "" && !activityMatchesKeyword(activity, normKeyword) {
			continue
		}
		filtered = append(filtered, activity)
	}
	visible := filtered
	if len(visible) > limit {
		visible = visible[:limit]
	}
	return map[string]any{
		"activities": visible, "total": len(filtered), "stored_total": len(activities), "limit": limit,
		"filters":        map[string]any{"action": normAction, "target_type": normTarget, "keyword": normKeyword},
		"action_options": activityOptions(activities, "action"), "target_type_options": activityOptions(activities, "target_type"),
	}
}

// Admin download/preview/local ------------------------------------------------

func (a *App) AdminDownload(id int64) (*storage.Download, *string, error) {
	fc, err := a.Store.GetFileByID(id)
	if err != nil {
		return nil, nil, err
	}
	if fc == nil {
		return nil, nil, apperr.NotFound("文件不存在")
	}
	if fc.Text != nil && *fc.Text != "" {
		return nil, fc.Text, nil
	}
	st, err := a.Storage()
	if err != nil {
		return nil, nil, err
	}
	dl, err := a.GetStoredDownload(fc, st)
	if err != nil {
		return nil, nil, err
	}
	return dl, nil, nil
}

func (a *App) PreviewFile(id int64, maxChars int) (map[string]any, error) {
	if maxChars < 1 {
		maxChars = 1
	}
	if maxChars > 20000 {
		maxChars = 20000
	}
	fc, err := a.Store.GetFileByID(id)
	if err != nil {
		return nil, err
	}
	if fc == nil {
		return nil, apperr.NotFound("文件不存在")
	}
	if fc.Text == nil {
		return nil, apperr.BadRequest("仅文本分享支持预览")
	}
	content := []rune(*fc.Text)
	preview := content
	if len(preview) > maxChars {
		preview = preview[:maxChars]
	}
	return map[string]any{
		"id": fc.ID, "code": fc.Code, "name": fc.Prefix + fc.Suffix, "type": "text",
		"content": string(preview), "length": len(content), "preview_length": len(preview),
		"truncated": len(content) > maxChars, "max_chars": maxChars,
		"created_at": repo.FormatISOValue(fc.CreatedAt), "expired_at": repo.FormatISO(fc.ExpiredAt),
	}, nil
}

// Local files ----------------------------------------------------------------

func formatLocalCtime(info os.FileInfo) any {
	if info == nil {
		return nil
	}
	return info.ModTime().Format("2006-01-02 15:04:05")
}

func (a *App) ListLocalFiles(path string) (map[string]any, error) {
	rel, err := normalizeLocalRelpath(path, true)
	if err != nil {
		return nil, err
	}
	root, err := a.openLocalRoot()
	if err != nil {
		return nil, apperr.NotFound("目录不存在")
	}
	defer root.Close()
	dir, err := root.Open(localRootName(rel))
	if err != nil {
		return nil, apperr.NotFound("目录不存在")
	}
	defer dir.Close()
	if st, err := dir.Stat(); err != nil || !st.IsDir() {
		return nil, apperr.NotFound("目录不存在")
	}
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, apperr.Internal("无法读取目录")
	}
	sort.SliceStable(entries, func(i, j int) bool {
		di, dj := entries[i].IsDir(), entries[j].IsDir()
		if di != dj {
			return di
		}
		return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
	})
	items := []map[string]any{}
	truncated := false
	for _, entry := range entries {
		if len(items) >= 500 {
			truncated = true
			break
		}
		childRel := entry.Name()
		if rel != "" {
			childRel = rel + "/" + entry.Name()
		}
		info, err := root.Stat(localRootName(childRel))
		if err != nil {
			continue
		}
		if !info.Mode().IsRegular() && !info.IsDir() {
			continue
		}
		isDir := info.IsDir()
		var size any = nil
		if !isDir {
			size = info.Size()
		}
		typ := "file"
		if isDir {
			typ = "dir"
		}
		items = append(items, map[string]any{
			"file": entry.Name(), "name": entry.Name(), "path": childRel, "type": typ,
			"ctime": formatLocalCtime(info), "size": size,
		})
	}
	parent := ""
	if rel != "" {
		parent = parentDirPosix(rel)
	}
	return map[string]any{"path": rel, "parent": parent, "truncated": truncated, "items": items}, nil
}

func (a *App) DeleteLocalFile(filename string) (string, error) {
	rel, err := normalizeLocalRelpath(filename, false)
	if err != nil {
		return "", err
	}
	root, err := a.openLocalRoot()
	if err != nil {
		return "", apperr.NotFound("文件不存在")
	}
	defer root.Close()
	name := localRootName(rel)
	f, err := root.Open(name)
	if err != nil {
		return "", apperr.NotFound("文件不存在")
	}
	st, err := f.Stat()
	_ = f.Close()
	if err != nil || !st.Mode().IsRegular() {
		return "", apperr.NotFound("文件不存在")
	}
	if err := root.Remove(name); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", apperr.NotFound("文件不存在")
		}
		return "", apperr.Internal("删除失败")
	}
	return "删除成功", nil
}

func (a *App) ShareLocalFile(filename string, expireValue int64, expireStyle string) (map[string]any, error) {
	return a.ShareLocalFileOwned(filename, expireValue, expireStyle, nil)
}

func (a *App) ShareLocalFileOwned(filename string, expireValue int64, expireStyle string, ownerID *int64) (map[string]any, error) {
	rel, err := normalizeLocalRelpath(filename, false)
	if err != nil {
		return nil, err
	}
	f, st, err := a.openLocalRegular(rel, "文件不存在")
	if err != nil {
		return nil, err
	}
	_ = f.Close()
	expiredAt, expiredCount, usedCount, code, err := a.GetExpireInfo(expireValue, expireStyle)
	if err != nil {
		return nil, err
	}
	name := filepath.Base(rel)
	prefix, suffix := splitExt(name)
	marker := "local-ref"
	relPtr := rel
	record := &repo.FileCode{
		Code: code, Prefix: prefix, Suffix: suffix, UUIDFileName: &relPtr, FilePath: &marker,
		Size: st.Size(), ExpiredAt: expiredAt, ExpiredCount: expiredCount, UsedCount: usedCount,
		OwnerID: ownerID,
	}
	if err := a.Store.CreateFileCode(record); err != nil {
		return nil, err
	}
	return map[string]any{"code": code, "name": name, "path": rel, "id": record.ID}, nil
}

var _ = context.Background
var _ = logger.Infof
