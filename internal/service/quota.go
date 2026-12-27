package service

import (
	"fmt"
	"time"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/security"
)

type QuotaReservation struct {
	UserID        int64
	UsageID       int64
	GuestKey      string
	Kind          string
	Bytes         int64
	Count         int64
	LifetimeBytes int64
	LifetimeCount int64
	released      bool
}

func (a *App) guestLimit(key string) int64 {
	v := a.Cfg.Int64("guest_" + key)
	if v < 0 {
		return 0
	}
	return v
}

func guestQuotaKey(actor *Actor) string {
	if actor == nil {
		return "unknown"
	}
	key := security.RateLimitKey(actor.IP)
	if key == "" {
		key = "unknown"
	}
	return key
}

func guestQuotaExceededError(label string, limit, used int64) *apperr.Error {
	return apperr.New(429, map[string]any{
		"code":    "QUOTA_EXCEEDED",
		"message": "今日游客" + label + "额度已用完（上限 " + itoaInt(limit) + "），请明日再试或登录账号继续",
		"limit":   limit,
		"used":    used,
	})
}

func (a *App) effectiveLimit(actor *Actor, key string) int64 {
	if actor == nil || actor.IsGuest {
		return 0
	}
	if actor.IsAdminActor() || actor.ID == AdminUserID {
		return 0
	}
	if actor.User == nil {
		return 0
	}
	var override *int64
	switch key {
	case "daily_upload_bytes":
		override = actor.User.DailyUploadBytes
	case "daily_download_bytes":
		override = actor.User.DailyDownloadBytes
	case "daily_upload_count":
		override = actor.User.DailyUploadCount
	case "daily_download_count":
		override = actor.User.DailyDownloadCount
	case "download_bytes_limit":
		override = actor.User.DownloadBytesLimit
	case "storage_bytes_limit":
		override = actor.User.StorageBytesLimit
	}
	if override != nil {
		if *override < 0 {
			return 0
		}
		return *override
	}
	v := a.Cfg.Int64("default_" + key)
	if v < 0 {
		return 0
	}
	return v
}

func (a *App) UploadStorageLimit(actor *Actor) int64 {
	if actor == nil || actor.IsGuest || actor.IsAdminActor() || actor.User == nil {
		return 0
	}
	return a.effectiveLimit(actor, "storage_bytes_limit")
}

func (a *App) EnforceUploadQuota(actor *Actor, size int64, reserve bool) (*QuotaReservation, error) {
	if actor == nil {
		return nil, nil
	}
	if size < 0 {
		size = 0
	}
	if actor.IsGuest {
		key := guestQuotaKey(actor)
		byteLimit := a.guestLimit("daily_upload_bytes")
		countLimit := a.guestLimit("daily_upload_count")
		if !reserve {
			usage, err := a.Store.GuestUsageSnapshot(key)
			if err != nil {
				return nil, err
			}
			usedBytes, usedCount := int64(0), int64(0)
			if usage != nil {
				usedBytes, usedCount = usage.UploadBytes, usage.UploadCount
			}
			if byteLimit > 0 && usedBytes+size > byteLimit {
				return nil, guestQuotaExceededError("上传流量", byteLimit, usedBytes)
			}
			if countLimit > 0 && usedCount+1 > countLimit {
				return nil, guestQuotaExceededError("上传次数", countLimit, usedCount)
			}
			return nil, nil
		}
		usage, err := a.Store.ReserveGuestUploadQuota(key, size, byteLimit, countLimit)
		if err != nil {
			return nil, err
		}
		return &QuotaReservation{UsageID: usage.ID, GuestKey: key, Kind: "upload", Bytes: size, Count: 1}, nil
	}
	isAdmin := actor.IsAdminActor()
	userID := actor.EffectiveUserID()
	if userID == nil {
		return nil, nil
	}
	byteLimit := int64(0)
	countLimit := int64(0)
	if !isAdmin {
		byteLimit = a.effectiveLimit(actor, "daily_upload_bytes")
		countLimit = a.effectiveLimit(actor, "daily_upload_count")
	}
	if !reserve {
		usage, err := a.Store.UsageSnapshot(*userID)
		if err != nil {
			return nil, err
		}
		usedBytes, usedCount := int64(0), int64(0)
		if usage != nil {
			usedBytes, usedCount = usage.UploadBytes, usage.UploadCount
		}
		if byteLimit > 0 && usedBytes+size > byteLimit {
			return nil, apperr.New(429, map[string]any{
				"code": "QUOTA_EXCEEDED", "message": fmt.Sprintf("今日上传流量额度已用完（上限 %d），请明日再试或联系管理员", byteLimit),
				"limit": byteLimit, "used": usedBytes,
			})
		}
		if countLimit > 0 && usedCount+1 > countLimit {
			return nil, apperr.New(429, map[string]any{
				"code": "QUOTA_EXCEEDED", "message": fmt.Sprintf("今日上传次数额度已用完（上限 %d），请明日再试或联系管理员", countLimit),
				"limit": countLimit, "used": usedCount,
			})
		}
		return nil, nil
	}
	usage, err := a.Store.ReserveUploadQuota(*userID, size, byteLimit, countLimit)
	if err != nil {
		return nil, err
	}
	return &QuotaReservation{UserID: *userID, UsageID: usage.ID, Kind: "upload", Bytes: size, Count: 1}, nil
}

func (a *App) EnforceDownloadQuota(actor *Actor, size int64) (*QuotaReservation, error) {
	if actor == nil {
		return nil, nil
	}
	if size < 0 {
		size = 0
	}
	if actor.IsGuest {
		key := guestQuotaKey(actor)
		byteLimit := a.guestLimit("daily_download_bytes")
		countLimit := a.guestLimit("daily_download_count")
		usage, err := a.Store.ReserveGuestDownloadQuota(key, size, byteLimit, countLimit)
		if err != nil {
			return nil, err
		}
		return &QuotaReservation{UsageID: usage.ID, GuestKey: key, Kind: "download", Bytes: size, Count: 1}, nil
	}
	isAdmin := actor.IsAdminActor()
	userID := actor.EffectiveUserID()
	if userID == nil {
		return nil, nil
	}
	byteLimit := int64(0)
	countLimit := int64(0)
	lifetimeLimit := int64(0)
	if !isAdmin {
		byteLimit = a.effectiveLimit(actor, "daily_download_bytes")
		countLimit = a.effectiveLimit(actor, "daily_download_count")
		lifetimeLimit = a.effectiveLimit(actor, "download_bytes_limit")
	}
	usage, err := a.Store.ReserveDownloadQuota(*userID, size, byteLimit, countLimit, lifetimeLimit, actor.User != nil)
	if err != nil {
		return nil, err
	}
	res := &QuotaReservation{UserID: *userID, UsageID: usage.ID, Kind: "download", Bytes: size, Count: 1, LifetimeBytes: size, LifetimeCount: 1}
	return res, nil
}

func (a *App) ReleaseQuota(res *QuotaReservation) {
	if res == nil || res.released {
		return
	}
	res.released = true
	if res.GuestKey != "" {
		_ = a.Store.ReleaseGuestQuota(res.UsageID, res.Kind, res.Bytes, res.Count)
		return
	}
	_ = a.Store.ReleaseQuota(res.UsageID, res.UserID, res.Kind, res.Bytes, res.Count, res.LifetimeBytes, res.LifetimeCount)
}

func (a *App) ReleaseUploadQuota(res *QuotaReservation) {
	if res != nil && res.Kind == "upload" {
		a.ReleaseQuota(res)
	}
}

func (a *App) ReleaseDownloadQuota(res *QuotaReservation) {
	if res != nil && res.Kind == "download" {
		a.ReleaseQuota(res)
	}
}

func (a *App) OwnedStorageBytes(userID int64) int64 {
	v, err := a.Store.SumOwnedStorage(&userID, nil, nil)
	if err != nil {
		return 0
	}
	return v
}

func (a *App) UsageSnapshot(userID *int64) map[string]any {
	if userID == nil {
		return map[string]any{
			"usage":    map[string]any{"upload_bytes": 0, "download_bytes": 0, "upload_count": 0, "download_count": 0},
			"limits":   map[string]any{"upload_bytes": 0, "download_bytes": 0, "upload_count": 0, "download_count": 0},
			"lifetime": map[string]any{"download_bytes": 0, "download_limit": 0, "storage_used": 0, "storage_limit": 0},
		}
	}
	uid := *userID
	usage, _ := a.Store.UsageSnapshot(uid)
	user, _ := a.Store.GetUserByID(uid)
	actor := &Actor{ID: uid, UserID: &uid, User: user, IsGuest: false}
	if user != nil {
		actor.Role = user.Role
		actor.IsAdmin = user.Role == RoleAdmin
	}
	u := map[string]any{"upload_bytes": int64(0), "download_bytes": int64(0), "upload_count": int64(0), "download_count": int64(0)}
	if usage != nil {
		u = map[string]any{"upload_bytes": usage.UploadBytes, "download_bytes": usage.DownloadBytes, "upload_count": usage.UploadCount, "download_count": usage.DownloadCount}
	}
	limits := map[string]any{
		"upload_bytes":   a.effectiveLimit(actor, "daily_upload_bytes"),
		"download_bytes": a.effectiveLimit(actor, "daily_download_bytes"),
		"upload_count":   a.effectiveLimit(actor, "daily_upload_count"),
		"download_count": a.effectiveLimit(actor, "daily_download_count"),
	}
	var total int64
	if user != nil {
		total = user.DownloadBytesTotal
	} else if uid == AdminUserID {
		if totals, _ := a.Store.GetUsageTotals(uid); totals != nil {
			total = totals.DownloadBytes
		}
	}
	lifetime := map[string]any{
		"download_bytes": total,
		"download_limit": a.effectiveLimit(actor, "download_bytes_limit"),
		"storage_used":   a.OwnedStorageBytes(uid),
		"storage_limit":  a.effectiveLimit(actor, "storage_bytes_limit"),
	}
	return map[string]any{"usage": u, "limits": limits, "lifetime": lifetime}
}

func (a *App) ReserveStorage(token string, size, ttlSeconds int64, ownerID *int64, userLimit int64) error {
	limit := a.Cfg.Int64("storage_limit")
	if limit < 0 {
		limit = 0
	}
	return a.Store.ReserveStorage(token, size, ttlSeconds, ownerID, limit, userLimit)
}

func (a *App) ReleaseStorage(token string) {
	_ = a.Store.ReleaseStorage(token)
}

func (a *App) ChunkReservationTTL() int64 {
	return int64(a.Cfg.ChunkExpireHours()) * 3600
}

func (a *App) StorageUsage() map[string]any {
	limit, used, reserved, _ := a.Store.StorageUsage()
	limitVal := a.Cfg.Int64("storage_limit")
	if limitVal < 0 {
		limitVal = 0
	}
	_ = limit
	var available any = nil
	if limitVal > 0 {
		v := limitVal - used - reserved
		if v < 0 {
			v = 0
		}
		available = v
	}
	return map[string]any{"limit": limitVal, "used": used, "reserved": reserved, "available": available}
}

var _ = time.Now
