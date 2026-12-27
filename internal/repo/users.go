package repo

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/qingyu-org/Share/internal/apperr"
)

type User struct {
	ID                 int64
	Username           string
	Email              *string
	Avatar             *string
	PasswordHash       *string
	Role               string
	Status             string
	MustChangepassword bool
	ExpireAt           *time.Time
	DailyUploadBytes   *int64
	DailyDownloadBytes *int64
	DailyUploadCount   *int64
	DailyDownloadCount *int64
	DownloadBytesLimit *int64
	StorageBytesLimit  *int64
	UploadBytesTotal   int64
	DownloadBytesTotal int64
	UploadCountTotal   int64
	DownloadCountTotal int64
	TokenVersion       int64
	FailedLoginCount   int64
	LockedUntil        *time.Time
	LastRenewAt        *time.Time
	Remark             *string
	CreatedAt          time.Time
	UpdatedAt          time.Time
	LastLoginAt        *time.Time
	LastLoginIP        *string
	LastLoginRegion    *string
	RegisterIP         *string
	RegisterRegion     *string
}

const userColumns = `id, username, email, avatar, password_hash, role, status, must_change_password, expire_at,
	daily_upload_bytes, daily_download_bytes, daily_upload_count, daily_download_count,
	download_bytes_limit, storage_bytes_limit,
	upload_bytes_total, download_bytes_total, upload_count_total, download_count_total,
	token_version, failed_login_count, locked_until, last_renew_at, remark, created_at, updated_at,
	last_login_at, last_login_ip, last_login_region, register_ip, register_region`

func scanUser(sc interface{ Scan(...any) error }) (*User, error) {
	var u User
	var email, avatar, hash, remark, lastIP, lastRegion, regIP, regRegion sql.NullString
	var expire, locked, lastRenew, lastAt, created, updated sql.NullString
	var dub, ddb, duc, ddc, dbl, sbl sql.NullInt64
	var mustChange int
	err := sc.Scan(&u.ID, &u.Username, &email, &avatar, &hash, &u.Role, &u.Status, &mustChange, &expire,
		&dub, &ddb, &duc, &ddc, &dbl, &sbl,
		&u.UploadBytesTotal, &u.DownloadBytesTotal, &u.UploadCountTotal, &u.DownloadCountTotal,
		&u.TokenVersion, &u.FailedLoginCount, &locked, &lastRenew, &remark, &created, &updated,
		&lastAt, &lastIP, &lastRegion, &regIP, &regRegion)
	if err != nil {
		return nil, err
	}
	u.Email = NullStringPtr(email)
	u.Avatar = NullStringPtr(avatar)
	u.PasswordHash = NullStringPtr(hash)
	u.MustChangepassword = mustChange != 0
	u.ExpireAt = NullTimePtr(expire)
	u.DailyUploadBytes = NullIntPtr(dub)
	u.DailyDownloadBytes = NullIntPtr(ddb)
	u.DailyUploadCount = NullIntPtr(duc)
	u.DailyDownloadCount = NullIntPtr(ddc)
	u.DownloadBytesLimit = NullIntPtr(dbl)
	u.StorageBytesLimit = NullIntPtr(sbl)
	u.LockedUntil = NullTimePtr(locked)
	u.LastRenewAt = NullTimePtr(lastRenew)
	u.Remark = NullStringPtr(remark)
	if t := NullTimePtr(created); t != nil {
		u.CreatedAt = *t
	}
	if t := NullTimePtr(updated); t != nil {
		u.UpdatedAt = *t
	}
	u.LastLoginAt = NullTimePtr(lastAt)
	u.LastLoginIP = NullStringPtr(lastIP)
	u.LastLoginRegion = NullStringPtr(lastRegion)
	u.RegisterIP = NullStringPtr(regIP)
	u.RegisterRegion = NullStringPtr(regRegion)
	return &u, nil
}

func (s *Store) GetUserByID(id int64) (*User, error) {
	u, err := scanUser(s.DB.QueryRow(`SELECT `+userColumns+` FROM app_users WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

func (s *Store) GetUserByUsername(username string) (*User, error) {
	u, err := scanUser(s.DB.QueryRow(`SELECT `+userColumns+` FROM app_users WHERE username = ?`, username))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

func (s *Store) GetUserByEmail(email string) (*User, error) {
	u, err := scanUser(s.DB.QueryRow(`SELECT `+userColumns+` FROM app_users WHERE email = ?`, email))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

func (s *Store) UsernameExistsCI(username string, excludeID int64) (bool, error) {
	var n int
	q := `SELECT COUNT(1) FROM app_users WHERE LOWER(username) = LOWER(?)`
	args := []any{username}
	if excludeID > 0 {
		q += ` AND id != ?`
		args = append(args, excludeID)
	}
	err := s.DB.QueryRow(q, args...).Scan(&n)
	return n > 0, err
}

func (s *Store) EmailExists(email string, excludeID int64) (bool, error) {
	var n int
	q := `SELECT COUNT(1) FROM app_users WHERE email = ?`
	args := []any{email}
	if excludeID > 0 {
		q += ` AND id != ?`
		args = append(args, excludeID)
	}
	err := s.DB.QueryRow(q, args...).Scan(&n)
	return n > 0, err
}

func (s *Store) CreateUser(u *User) error {
	now := Now()
	if u.CreatedAt.IsZero() {
		u.CreatedAt = now
	}
	if u.UpdatedAt.IsZero() {
		u.UpdatedAt = now
	}
	if u.Role == "" {
		u.Role = "user"
	}
	if u.Status == "" {
		u.Status = "active"
	}
	res, err := s.DB.Exec(`INSERT INTO app_users
		(username, email, avatar, password_hash, role, status, must_change_password, expire_at,
		 daily_upload_bytes, daily_download_bytes, daily_upload_count, daily_download_count,
		 download_bytes_limit, storage_bytes_limit,
		 upload_bytes_total, download_bytes_total, upload_count_total, download_count_total,
		 token_version, failed_login_count, locked_until, remark, created_at, updated_at,
		 last_login_at, last_login_ip, last_login_region, register_ip, register_region)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.Username, PtrString(u.Email), PtrString(u.Avatar), PtrString(u.PasswordHash), u.Role, u.Status, boolInt(u.MustChangepassword), FormatDBPtr(u.ExpireAt),
		PtrInt(u.DailyUploadBytes), PtrInt(u.DailyDownloadBytes), PtrInt(u.DailyUploadCount), PtrInt(u.DailyDownloadCount),
		PtrInt(u.DownloadBytesLimit), PtrInt(u.StorageBytesLimit),
		u.UploadBytesTotal, u.DownloadBytesTotal, u.UploadCountTotal, u.DownloadCountTotal,
		u.TokenVersion, u.FailedLoginCount, FormatDBPtr(u.LockedUntil), PtrString(u.Remark), FormatDB(u.CreatedAt), FormatDB(u.UpdatedAt),
		FormatDBPtr(u.LastLoginAt), PtrString(u.LastLoginIP), PtrString(u.LastLoginRegion), PtrString(u.RegisterIP), PtrString(u.RegisterRegion))
	if err != nil {
		return err
	}
	u.ID, _ = res.LastInsertId()
	return nil
}

var userUpdatableColumns = map[string]bool{
	"username": true, "email": true, "avatar": true, "password_hash": true, "role": true, "status": true, "must_change_password": true,
	"daily_upload_bytes": true, "daily_download_bytes": true,
	"daily_upload_count": true, "daily_download_count": true, "download_bytes_limit": true, "storage_bytes_limit": true,
	"token_version": true, "failed_login_count": true, "locked_until": true, "remark": true,
	"updated_at": true, "last_login_at": true, "last_login_ip": true, "last_login_region": true,
	"register_ip": true, "register_region": true,
}

func (s *Store) UpdateUserFields(id int64, fields map[string]any) (int64, error) {
	if _, ok := fields["updated_at"]; !ok {
		fields["updated_at"] = Now()
	}
	var sets []string
	var args []any
	for k, v := range fields {
		if !userUpdatableColumns[k] {
			continue
		}
		if t, ok := v.(time.Time); ok {
			v = FormatDB(t)
		} else if tp, ok := v.(*time.Time); ok {
			v = FormatDBPtr(tp)
		}
		sets = append(sets, k+" = ?")
		args = append(args, v)
	}
	if len(sets) == 0 {
		return 0, nil
	}
	args = append(args, id)
	res, err := s.DB.Exec(`UPDATE app_users SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// IncrementUserTokenVersion atomically bumps the session generation for a user.
func (s *Store) IncrementUserTokenVersion(id int64) (bool, error) {
	res, err := s.DB.Exec(`UPDATE app_users SET token_version = token_version + 1, updated_at = ? WHERE id = ?`, FormatDB(Now()), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) DeleteUser(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM app_users WHERE id = ?`, id)
	return err
}

func (s *Store) ListUsers(keyword, status, role string, page, size int) ([]*User, int, error) {
	where := []string{"1=1"}
	var args []any
	if kw := strings.TrimSpace(keyword); kw != "" {
		like := "%" + strings.ToLower(kw) + "%"
		where = append(where, "(LOWER(username) LIKE ? OR LOWER(COALESCE(email,'')) LIKE ?)")
		args = append(args, like, like)
	}
	if status == "active" || status == "disabled" {
		where = append(where, "status = ?")
		args = append(args, status)
	}
	if role == "user" || role == "admin" {
		where = append(where, "role = ?")
		args = append(args, role)
	}
	cond := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRow(`SELECT COUNT(1) FROM app_users WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	qargs := append(append([]any{}, args...), size, (page-1)*size)
	rows, err := s.DB.Query(`SELECT `+userColumns+` FROM app_users WHERE `+cond+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, u)
	}
	return out, total, rows.Err()
}

// CountUsers returns account totals. Accounts are permanent; the fourth
// return value is retained for callers that still read the legacy expired
// slot and is always zero.
func (s *Store) CountUsers() (total, active, disabled, expired int, err error) {
	err = s.DB.QueryRow(`SELECT COUNT(1),
		COALESCE(SUM(CASE WHEN status = 'active' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN status = 'disabled' THEN 1 ELSE 0 END), 0)
		FROM app_users`).Scan(&total, &active, &disabled)
	return total, active, disabled, 0, err
}

func (s *Store) CountUserFiles(ownerID int64) (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(1) FROM filecodes WHERE owner_id = ?`, ownerID).Scan(&n)
	return n, err
}

// Daily usage ----------------------------------------------------------------

type DailyUsage struct {
	ID            int64
	UserID        int64
	Day           string
	UploadBytes   int64
	DownloadBytes int64
	UploadCount   int64
	DownloadCount int64
}

func dayString(t time.Time) string { return t.In(CST).Format("2006-01-02") }

func (s *Store) GetOrCreateUsage(userID int64, day string) (*DailyUsage, error) {
	if _, err := s.DB.Exec(`INSERT OR IGNORE INTO daily_usage (user_id, day) VALUES (?, ?)`, userID, day); err != nil {
		return nil, err
	}
	return s.GetUsage(userID, day)
}

func (s *Store) GetUsage(userID int64, day string) (*DailyUsage, error) {
	var u DailyUsage
	err := s.DB.QueryRow(`SELECT id, user_id, day, upload_bytes, download_bytes, upload_count, download_count FROM daily_usage WHERE user_id = ? AND day = ?`, userID, day).
		Scan(&u.ID, &u.UserID, &u.Day, &u.UploadBytes, &u.DownloadBytes, &u.UploadCount, &u.DownloadCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func quotaError(label string, limit, used int64) *apperr.Error {
	return apperr.New(429, map[string]any{
		"code":    "QUOTA_EXCEEDED",
		"message": "今日" + label + "额度已用完（上限 " + itoa(limit) + "），请明日再试或联系管理员",
		"limit":   limit,
		"used":    used,
	})
}

func guestQuotaError(label string, limit, used int64) *apperr.Error {
	return apperr.New(429, map[string]any{
		"code":    "QUOTA_EXCEEDED",
		"message": "今日游客" + label + "额度已用完（上限 " + itoa(limit) + "），请明日再试或登录账号继续",
		"limit":   limit,
		"used":    used,
	})
}

func totalQuotaError(limit int64) *apperr.Error {
	return apperr.New(429, map[string]any{
		"code":    "TOTAL_QUOTA_EXCEEDED",
		"message": "当前账号的累计下载流量已达上限（" + itoa(limit) + " 字节），请联系管理员调整",
		"limit":   limit,
	})
}

// ReserveUploadQuota atomically checks and increments daily upload usage.
func (s *Store) ReserveUploadQuota(userID int64, size, byteLimit, countLimit int64) (*DailyUsage, error) {
	if size < 0 {
		size = 0
	}
	day := dayString(Now())
	usage, err := s.GetOrCreateUsage(userID, day)
	if err != nil {
		return nil, err
	}
	where := `id = ?`
	args := []any{usage.ID}
	if byteLimit > 0 {
		if byteLimit-size < 0 {
			return nil, quotaError("上传流量", byteLimit, usage.UploadBytes)
		}
		where += ` AND upload_bytes <= ?`
		args = append(args, byteLimit-size)
	}
	if countLimit > 0 {
		if countLimit < 1 {
			return nil, quotaError("上传次数", countLimit, usage.UploadCount)
		}
		where += ` AND upload_count <= ?`
		args = append(args, countLimit-1)
	}
	res, err := s.DB.Exec(`UPDATE daily_usage SET upload_bytes = upload_bytes + ?, upload_count = upload_count + 1 WHERE `+where, append([]any{size}, args...)...)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		fresh, _ := s.GetUsage(userID, day)
		if fresh == nil {
			fresh = usage
		}
		if byteLimit > 0 && fresh.UploadBytes+size > byteLimit {
			return nil, quotaError("上传流量", byteLimit, fresh.UploadBytes)
		}
		return nil, quotaError("上传次数", countLimit, fresh.UploadCount)
	}
	usage.UploadBytes += size
	usage.UploadCount++
	return usage, nil
}

// ReserveDownloadQuota atomically checks/increments daily download usage and
// lifetime download bytes/count for the user.
func (s *Store) ReserveDownloadQuota(userID int64, size, byteLimit, countLimit, lifetimeLimit int64, updateLifetime bool) (*DailyUsage, error) {
	if size < 0 {
		size = 0
	}
	day := dayString(Now())
	usage, err := s.GetOrCreateUsage(userID, day)
	if err != nil {
		return nil, err
	}
	where := `id = ?`
	args := []any{usage.ID}
	if byteLimit > 0 {
		if byteLimit-size < 0 {
			return nil, quotaError("下载流量", byteLimit, usage.DownloadBytes)
		}
		where += ` AND download_bytes <= ?`
		args = append(args, byteLimit-size)
	}
	if countLimit > 0 {
		if countLimit < 1 {
			return nil, quotaError("下载次数", countLimit, usage.DownloadCount)
		}
		where += ` AND download_count <= ?`
		args = append(args, countLimit-1)
	}
	res, err := s.DB.Exec(`UPDATE daily_usage SET download_bytes = download_bytes + ?, download_count = download_count + 1 WHERE `+where, append([]any{size}, args...)...)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		fresh, _ := s.GetUsage(userID, day)
		if fresh == nil {
			fresh = usage
		}
		if byteLimit > 0 && fresh.DownloadBytes+size > byteLimit {
			return nil, quotaError("下载流量", byteLimit, fresh.DownloadBytes)
		}
		return nil, quotaError("下载次数", countLimit, fresh.DownloadCount)
	}
	// Lifetime totals on app_users. The environment admin actor has no
	// app_users row (and records only daily usage), matching the Python backend.
	if updateLifetime {
		userWhere := `id = ?`
		userArgs := []any{userID}
		if lifetimeLimit > 0 {
			if lifetimeLimit-size < 0 {
				_, _ = s.DB.Exec(`UPDATE daily_usage SET download_bytes = CASE WHEN download_bytes >= ? THEN download_bytes - ? ELSE 0 END, download_count = CASE WHEN download_count >= 1 THEN download_count - 1 ELSE 0 END WHERE id = ?`, size, size, usage.ID)
				return nil, totalQuotaError(lifetimeLimit)
			}
			userWhere += ` AND download_bytes_total <= ?`
			userArgs = append(userArgs, lifetimeLimit-size)
		}
		ures, err := s.DB.Exec(`UPDATE app_users SET download_bytes_total = download_bytes_total + ?, download_count_total = download_count_total + 1 WHERE `+userWhere, append([]any{size}, userArgs...)...)
		if err != nil {
			_, _ = s.DB.Exec(`UPDATE daily_usage SET download_bytes = CASE WHEN download_bytes >= ? THEN download_bytes - ? ELSE 0 END, download_count = CASE WHEN download_count >= 1 THEN download_count - 1 ELSE 0 END WHERE id = ?`, size, size, usage.ID)
			return nil, err
		}
		un, _ := ures.RowsAffected()
		if un == 0 {
			_, _ = s.DB.Exec(`UPDATE daily_usage SET download_bytes = CASE WHEN download_bytes >= ? THEN download_bytes - ? ELSE 0 END, download_count = CASE WHEN download_count >= 1 THEN download_count - 1 ELSE 0 END WHERE id = ?`, size, size, usage.ID)
			return nil, totalQuotaError(lifetimeLimit)
		}
	} else if userID == 0 {
		if err := s.BumpUsageTotals(userID, 0, size, 0, 1); err != nil {
			_, _ = s.DB.Exec(`UPDATE daily_usage SET download_bytes = CASE WHEN download_bytes >= ? THEN download_bytes - ? ELSE 0 END, download_count = CASE WHEN download_count >= 1 THEN download_count - 1 ELSE 0 END WHERE id = ?`, size, size, usage.ID)
			return nil, err
		}
	}
	usage.DownloadBytes += size
	usage.DownloadCount++
	return usage, nil
}

// ReleaseQuota returns a previously reserved upload/download quota.
func (s *Store) ReleaseQuota(usageID, userID int64, kind string, bytes, count, lifetimeBytes, lifetimeCount int64) error {
	if kind == "upload" {
		_, err := s.DB.Exec(`UPDATE daily_usage SET
			upload_bytes = CASE WHEN upload_bytes >= ? THEN upload_bytes - ? ELSE 0 END,
			upload_count = CASE WHEN upload_count >= ? THEN upload_count - ? ELSE 0 END
			WHERE id = ?`, bytes, bytes, count, count, usageID)
		return err
	}
	if _, err := s.DB.Exec(`UPDATE daily_usage SET
		download_bytes = CASE WHEN download_bytes >= ? THEN download_bytes - ? ELSE 0 END,
		download_count = CASE WHEN download_count >= ? THEN download_count - ? ELSE 0 END
		WHERE id = ?`, bytes, bytes, count, count, usageID); err != nil {
		return err
	}
	if lifetimeCount > 0 {
		if userID == 0 {
			_, err := s.DB.Exec(`UPDATE usage_totals SET
				download_bytes = CASE WHEN download_bytes >= ? THEN download_bytes - ? ELSE 0 END,
				download_count = CASE WHEN download_count >= ? THEN download_count - ? ELSE 0 END
				WHERE user_id = ?`, lifetimeBytes, lifetimeBytes, lifetimeCount, lifetimeCount, userID)
			return err
		}
		_, err := s.DB.Exec(`UPDATE app_users SET
			download_bytes_total = CASE WHEN download_bytes_total >= ? THEN download_bytes_total - ? ELSE 0 END,
			download_count_total = CASE WHEN download_count_total >= ? THEN download_count_total - ? ELSE 0 END
			WHERE id = ?`, lifetimeBytes, lifetimeBytes, lifetimeCount, lifetimeCount, userID)
		return err
	}
	return nil
}

// Guest daily usage ---------------------------------------------------------

func (s *Store) GetOrCreateGuestUsage(ip, day string) (*DailyUsage, error) {
	if _, err := s.DB.Exec(`INSERT OR IGNORE INTO guest_daily_usage (ip, day) VALUES (?, ?)`, ip, day); err != nil {
		return nil, err
	}
	return s.GetGuestUsage(ip, day)
}

func (s *Store) GetGuestUsage(ip, day string) (*DailyUsage, error) {
	var u DailyUsage
	err := s.DB.QueryRow(`SELECT id, day, upload_bytes, download_bytes, upload_count, download_count FROM guest_daily_usage WHERE ip = ? AND day = ?`, ip, day).
		Scan(&u.ID, &u.Day, &u.UploadBytes, &u.DownloadBytes, &u.UploadCount, &u.DownloadCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Store) GuestUsageSnapshot(ip string) (*DailyUsage, error) {
	return s.GetGuestUsage(ip, dayString(Now()))
}

// ReserveGuestUploadQuota atomically checks and increments daily upload usage
// for one guest identity (normalized IP).
func (s *Store) ReserveGuestUploadQuota(ip string, size, byteLimit, countLimit int64) (*DailyUsage, error) {
	if size < 0 {
		size = 0
	}
	day := dayString(Now())
	usage, err := s.GetOrCreateGuestUsage(ip, day)
	if err != nil {
		return nil, err
	}
	where := `id = ?`
	args := []any{usage.ID}
	if byteLimit > 0 {
		if byteLimit-size < 0 {
			return nil, guestQuotaError("上传流量", byteLimit, usage.UploadBytes)
		}
		where += ` AND upload_bytes <= ?`
		args = append(args, byteLimit-size)
	}
	if countLimit > 0 {
		if countLimit < 1 {
			return nil, guestQuotaError("上传次数", countLimit, usage.UploadCount)
		}
		where += ` AND upload_count <= ?`
		args = append(args, countLimit-1)
	}
	res, err := s.DB.Exec(`UPDATE guest_daily_usage SET upload_bytes = upload_bytes + ?, upload_count = upload_count + 1 WHERE `+where, append([]any{size}, args...)...)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		fresh, _ := s.GetGuestUsage(ip, day)
		if fresh == nil {
			fresh = usage
		}
		if byteLimit > 0 && fresh.UploadBytes+size > byteLimit {
			return nil, guestQuotaError("上传流量", byteLimit, fresh.UploadBytes)
		}
		return nil, guestQuotaError("上传次数", countLimit, fresh.UploadCount)
	}
	usage.UploadBytes += size
	usage.UploadCount++
	return usage, nil
}

// ReserveGuestDownloadQuota atomically checks and increments daily download
// usage for one guest identity.
func (s *Store) ReserveGuestDownloadQuota(ip string, size, byteLimit, countLimit int64) (*DailyUsage, error) {
	if size < 0 {
		size = 0
	}
	day := dayString(Now())
	usage, err := s.GetOrCreateGuestUsage(ip, day)
	if err != nil {
		return nil, err
	}
	where := `id = ?`
	args := []any{usage.ID}
	if byteLimit > 0 {
		if byteLimit-size < 0 {
			return nil, guestQuotaError("下载流量", byteLimit, usage.DownloadBytes)
		}
		where += ` AND download_bytes <= ?`
		args = append(args, byteLimit-size)
	}
	if countLimit > 0 {
		if countLimit < 1 {
			return nil, guestQuotaError("下载次数", countLimit, usage.DownloadCount)
		}
		where += ` AND download_count <= ?`
		args = append(args, countLimit-1)
	}
	res, err := s.DB.Exec(`UPDATE guest_daily_usage SET download_bytes = download_bytes + ?, download_count = download_count + 1 WHERE `+where, append([]any{size}, args...)...)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		fresh, _ := s.GetGuestUsage(ip, day)
		if fresh == nil {
			fresh = usage
		}
		if byteLimit > 0 && fresh.DownloadBytes+size > byteLimit {
			return nil, guestQuotaError("下载流量", byteLimit, fresh.DownloadBytes)
		}
		return nil, guestQuotaError("下载次数", countLimit, fresh.DownloadCount)
	}
	usage.DownloadBytes += size
	usage.DownloadCount++
	return usage, nil
}

func (s *Store) ReleaseGuestQuota(usageID int64, kind string, bytes, count int64) error {
	if kind == "upload" {
		_, err := s.DB.Exec(`UPDATE guest_daily_usage SET
			upload_bytes = CASE WHEN upload_bytes >= ? THEN upload_bytes - ? ELSE 0 END,
			upload_count = CASE WHEN upload_count >= ? THEN upload_count - ? ELSE 0 END
			WHERE id = ?`, bytes, bytes, count, count, usageID)
		return err
	}
	_, err := s.DB.Exec(`UPDATE guest_daily_usage SET
		download_bytes = CASE WHEN download_bytes >= ? THEN download_bytes - ? ELSE 0 END,
		download_count = CASE WHEN download_count >= ? THEN download_count - ? ELSE 0 END
		WHERE id = ?`, bytes, bytes, count, count, usageID)
	return err
}

func (s *Store) BumpUsage(userID int64, uploadBytes, downloadBytes, uploadCount, downloadCount int64) error {
	day := dayString(Now())
	if _, err := s.GetOrCreateUsage(userID, day); err != nil {
		return err
	}
	_, err := s.DB.Exec(`UPDATE daily_usage SET upload_bytes = upload_bytes + ?, download_bytes = download_bytes + ?, upload_count = upload_count + ?, download_count = download_count + ? WHERE user_id = ? AND day = ?`,
		uploadBytes, downloadBytes, uploadCount, downloadCount, userID, day)
	return err
}

func (s *Store) BumpUserTotals(userID, uploadBytes, downloadBytes, uploadCount, downloadCount int64) error {
	_, err := s.DB.Exec(`UPDATE app_users SET upload_bytes_total = upload_bytes_total + ?, download_bytes_total = download_bytes_total + ?, upload_count_total = upload_count_total + ?, download_count_total = download_count_total + ? WHERE id = ?`,
		uploadBytes, downloadBytes, uploadCount, downloadCount, userID)
	return err
}

// BumpUsageTotals keeps lifetime counters for accounts without an app_users
// row (the built-in administrator, user_id=0).
func (s *Store) BumpUsageTotals(userID, uploadBytes, downloadBytes, uploadCount, downloadCount int64) error {
	_, err := s.DB.Exec(`INSERT INTO usage_totals (user_id, upload_bytes, download_bytes, upload_count, download_count)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET
			upload_bytes = upload_bytes + excluded.upload_bytes,
			download_bytes = download_bytes + excluded.download_bytes,
			upload_count = upload_count + excluded.upload_count,
			download_count = download_count + excluded.download_count`,
		userID, uploadBytes, downloadBytes, uploadCount, downloadCount)
	return err
}

func (s *Store) GetUsageTotals(userID int64) (*DailyUsage, error) {
	var u DailyUsage
	err := s.DB.QueryRow(`SELECT upload_bytes, download_bytes, upload_count, download_count FROM usage_totals WHERE user_id = ?`, userID).
		Scan(&u.UploadBytes, &u.DownloadBytes, &u.UploadCount, &u.DownloadCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.UserID = userID
	return &u, nil
}

func (s *Store) UsageSnapshot(userID int64) (*DailyUsage, error) {
	return s.GetUsage(userID, dayString(Now()))
}
