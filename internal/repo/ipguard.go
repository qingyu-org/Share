package repo

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// IPBlacklistEntry is one persisted IP/CIDR block rule. Auto rules carry an
// expires_at lease; manual rules may be permanent or time-limited.
type IPBlacklistEntry struct {
	ID           int64
	IP           string
	Reason       string
	Source       string
	FailureCount int
	ExpiresAt    *time.Time
	CreatedBy    *string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

const ipBlacklistColumns = `id, ip, reason, source, failure_count, expires_at, created_by, created_at, updated_at`

func scanIPBlacklist(sc interface{ Scan(...any) error }) (*IPBlacklistEntry, error) {
	var e IPBlacklistEntry
	var expires, created, updated sql.NullString
	var createdBy sql.NullString
	err := sc.Scan(&e.ID, &e.IP, &e.Reason, &e.Source, &e.FailureCount, &expires, &createdBy, &created, &updated)
	if err != nil {
		return nil, err
	}
	e.ExpiresAt = NullTimePtr(expires)
	e.CreatedBy = NullStringPtr(createdBy)
	if t := NullTimePtr(created); t != nil {
		e.CreatedAt = *t
	}
	if t := NullTimePtr(updated); t != nil {
		e.UpdatedAt = *t
	}
	return &e, nil
}

// RecordIPFailure increments the sliding failure window for ip and, once the
// threshold is reached, upserts a temporary automatic blacklist entry in the
// same transaction. It returns whether the IP is now blacklisted.
func (s *Store) RecordIPFailure(ip string, threshold, windowMinutes, banMinutes int) (bool, int, error) {
	if ip == "" || threshold < 1 {
		return false, 0, nil
	}
	if windowMinutes < 1 {
		windowMinutes = 1
	}
	if banMinutes < 1 {
		banMinutes = 1
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return false, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	now := Now()
	count := 1
	windowStart := now
	var oldCount int
	var oldStart sql.NullString
	err = tx.QueryRow(`SELECT failure_count, window_started_at FROM ip_failures WHERE ip = ?`, ip).Scan(&oldCount, &oldStart)
	if err == nil {
		start := NullTimePtr(oldStart)
		if start != nil && now.Sub(*start) <= time.Duration(windowMinutes)*time.Minute {
			count = oldCount + 1
			windowStart = *start
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return false, 0, err
	}
	if _, err := tx.Exec(`INSERT INTO ip_failures (ip, failure_count, window_started_at, last_failure_at, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(ip) DO UPDATE SET failure_count = excluded.failure_count,
			window_started_at = excluded.window_started_at,
			last_failure_at = excluded.last_failure_at,
			updated_at = excluded.updated_at`,
		ip, count, FormatDB(windowStart), FormatDB(now), FormatDB(now)); err != nil {
		return false, 0, err
	}
	banned := false
	if count >= threshold {
		var existingSource sql.NullString
		var existingExpires sql.NullString
		qerr := tx.QueryRow(`SELECT source, expires_at FROM ip_blacklist WHERE ip = ?`, ip).Scan(&existingSource, &existingExpires)
		keepExisting := false
		if qerr == nil && existingSource.String == "manual" {
			exp := NullTimePtr(existingExpires)
			if exp == nil || exp.After(now) {
				keepExisting = true
			}
		} else if qerr != nil && !errors.Is(qerr, sql.ErrNoRows) {
			return false, 0, qerr
		}
		if !keepExisting {
			expires := now.Add(time.Duration(banMinutes) * time.Minute)
			reason := "连续失败次数达到阈值"
			if _, err := tx.Exec(`INSERT INTO ip_blacklist
				(ip, reason, source, failure_count, expires_at, created_by, created_at, updated_at)
				VALUES (?, ?, 'auto', ?, ?, NULL, ?, ?)
				ON CONFLICT(ip) DO UPDATE SET reason = excluded.reason, source = 'auto',
					failure_count = excluded.failure_count, expires_at = excluded.expires_at,
					created_by = NULL, updated_at = excluded.updated_at`,
				ip, reason, count, FormatDB(expires), FormatDB(now), FormatDB(now)); err != nil {
				return false, 0, err
			}
		}
		if _, err := tx.Exec(`DELETE FROM ip_failures WHERE ip = ?`, ip); err != nil {
			return false, 0, err
		}
		banned = true
	}
	if err := tx.Commit(); err != nil {
		return false, 0, err
	}
	return banned, count, nil
}

// UpsertIPBlacklist creates or replaces a blacklist rule by target.
func (s *Store) UpsertIPBlacklist(ip, reason, source string, failureCount int, expiresAt *time.Time, createdBy *string) (*IPBlacklistEntry, error) {
	now := Now()
	if _, err := s.DB.Exec(`INSERT INTO ip_blacklist
		(ip, reason, source, failure_count, expires_at, created_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(ip) DO UPDATE SET reason = excluded.reason, source = excluded.source,
			failure_count = excluded.failure_count, expires_at = excluded.expires_at,
			created_by = excluded.created_by, updated_at = excluded.updated_at`,
		ip, reason, source, failureCount, FormatDBPtr(expiresAt), PtrString(createdBy), FormatDB(now), FormatDB(now)); err != nil {
		return nil, err
	}
	if _, err := s.DB.Exec(`DELETE FROM ip_failures WHERE ip = ?`, ip); err != nil {
		return nil, err
	}
	return s.GetIPBlacklistByIP(ip)
}

func (s *Store) GetIPBlacklistByIP(ip string) (*IPBlacklistEntry, error) {
	e, err := scanIPBlacklist(s.DB.QueryRow(`SELECT `+ipBlacklistColumns+` FROM ip_blacklist WHERE ip = ?`, ip))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return e, err
}

func (s *Store) GetIPBlacklistByID(id int64) (*IPBlacklistEntry, error) {
	e, err := scanIPBlacklist(s.DB.QueryRow(`SELECT `+ipBlacklistColumns+` FROM ip_blacklist WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return e, err
}

func (s *Store) DeleteIPBlacklistByID(id int64) (bool, error) {
	res, err := s.DB.Exec(`DELETE FROM ip_blacklist WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) DeleteIPBlacklistByIP(ip string) (bool, error) {
	res, err := s.DB.Exec(`DELETE FROM ip_blacklist WHERE ip = ?`, ip)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) ListActiveIPBlacklist(now time.Time) ([]*IPBlacklistEntry, error) {
	rows, err := s.DB.Query(`SELECT `+ipBlacklistColumns+` FROM ip_blacklist
		WHERE expires_at IS NULL OR expires_at > ? ORDER BY id ASC LIMIT 5000`, FormatDB(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*IPBlacklistEntry
	for rows.Next() {
		e, err := scanIPBlacklist(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) ListIPBlacklist(keyword, source string, page, size int) ([]*IPBlacklistEntry, int, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	if size > 100 {
		size = 100
	}
	where := []string{"1=1"}
	var args []any
	if kw := strings.ToLower(strings.TrimSpace(keyword)); kw != "" {
		like := "%" + kw + "%"
		where = append(where, "(LOWER(ip) LIKE ? OR LOWER(reason) LIKE ? OR LOWER(COALESCE(created_by,'')) LIKE ?)")
		args = append(args, like, like, like)
	}
	if source == "auto" || source == "manual" {
		where = append(where, "source = ?")
		args = append(args, source)
	}
	cond := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRow(`SELECT COUNT(1) FROM ip_blacklist WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	qargs := append(append([]any{}, args...), size, (page-1)*size)
	rows, err := s.DB.Query(`SELECT `+ipBlacklistColumns+` FROM ip_blacklist WHERE `+cond+` ORDER BY updated_at DESC, id DESC LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*IPBlacklistEntry
	for rows.Next() {
		e, err := scanIPBlacklist(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

func (s *Store) CleanupIPGuard(now, failureCutoff time.Time) error {
	if _, err := s.DB.Exec(`DELETE FROM ip_failures WHERE updated_at < ?`, FormatDB(failureCutoff)); err != nil {
		return err
	}
	_, err := s.DB.Exec(`DELETE FROM ip_blacklist WHERE expires_at IS NOT NULL AND expires_at <= ?`, FormatDB(now))
	return err
}
