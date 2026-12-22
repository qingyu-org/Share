package service

import (
	"time"

	"github.com/qingyu-org/Share/internal/apperr"
	"github.com/qingyu-org/Share/internal/repo"
)

// shareExpired reports whether a share can no longer be retrieved. Every
// active share must have a non-null expiry and positive remaining downloads.
func shareExpired(fc *repo.FileCode, now time.Time) bool {
	if fc == nil || fc.ExpiredAt == nil || fc.ExpiredCount <= 0 {
		return true
	}
	return !fc.ExpiredAt.After(now)
}

// shareMaxExpireFromCreation is the absolute holding cap for renewing a share
// owned by a user: created_at + configured max_save_seconds.
func (a *App) shareMaxExpireFromCreation(fc *repo.FileCode, now time.Time) time.Time {
	maxSave := time.Duration(a.Cfg.MaxSaveSeconds()) * time.Second
	if fc == nil || fc.CreatedAt.IsZero() {
		return now.Add(maxSave)
	}
	return fc.CreatedAt.Add(maxSave)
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

// userMaxExpireAt is the absolute account validity ceiling: the earlier of
// created_at + max_user_valid_days and now + max_user_valid_days. It prevents
// rolling self-renewals from keeping an account alive forever.
func (a *App) userMaxExpireAt(user *repo.User, now time.Time) time.Time {
	days := a.Cfg.MaxUserValidDays()
	byNow := now.AddDate(0, 0, days)
	if user == nil || user.CreatedAt.IsZero() {
		return byNow
	}
	byCreation := user.CreatedAt.AddDate(0, 0, days)
	if byCreation.Before(byNow) {
		return byCreation
	}
	return byNow
}
