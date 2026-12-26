package service

import (
	"time"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/repo"
)

// shareExpired reports whether a share can no longer be retrieved. Every
// active share must have a non-null expiry, positive remaining downloads, and
// must not have passed its storage hard lifetime ceiling.
func shareExpired(fc *repo.FileCode, now time.Time) bool {
	if fc == nil || fc.ExpiredAt == nil || fc.ExpiredCount <= 0 {
		return true
	}
	if fc.HardExpireAt != nil && !fc.HardExpireAt.After(now) {
		return true
	}
	return !fc.ExpiredAt.After(now)
}

// storageHardExpiry is the absolute lifetime ceiling for a newly stored share.
func (a *App) storageHardExpiry(now time.Time) time.Time {
	return now.AddDate(0, 0, int(a.Cfg.StorageHardDays()))
}

// shareHardCap returns the current hard ceiling for an existing share, falling
// back to a fresh hard window for legacy rows that predate hard_expire_at.
func (a *App) shareHardCap(fc *repo.FileCode, now time.Time) time.Time {
	if fc != nil && fc.HardExpireAt != nil && fc.HardExpireAt.After(now) {
		return *fc.HardExpireAt
	}
	return a.storageHardExpiry(now)
}

func (a *App) shareMaxExpireFromNow(now time.Time) time.Time {
	return now.Add(time.Duration(a.Cfg.MaxSaveSeconds()) * time.Second)
}

func (a *App) validateShareExpiry(t *time.Time, now time.Time) (time.Time, error) {
	if t == nil {
		return time.Time{}, apperr.BadRequest("分享必须有明确的到期时间，不允许永久分享")
	}
	if t.After(a.shareMaxExpireFromNow(now)) {
		return time.Time{}, apperr.BadRequest(maxSaveTimesDesc(a.Cfg.MaxSaveSeconds()))
	}
	return *t, nil
}

func (a *App) validateShareRemaining(n int) error {
	max := int(a.Cfg.MaxExpireCount())
	if n < 1 {
		return apperr.BadRequest("取件次数必须大于 0")
	}
	if n > max {
		return apperr.BadRequest("取件次数不能超过 " + itoaInt(int64(max)) + " 次")
	}
	return nil
}
