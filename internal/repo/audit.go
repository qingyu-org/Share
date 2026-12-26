package repo

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

type AccessLog struct {
	ID        int64
	Kind      string
	UserID    *int64
	Username  *string
	FileCode  *string
	FileID    *int64
	FileName  *string
	FileSize  int64
	FileType  *string
	IP        *string
	Region    *string
	UserAgent *string
	Status    string
	Detail    *string
	CreatedAt time.Time
}

const logColumns = `id, kind, user_id, username, file_code, file_id, file_name, file_size, file_type, ip, region, user_agent, status, detail, created_at`

func scanLog(sc interface{ Scan(...any) error }) (*AccessLog, error) {
	var l AccessLog
	var uid, fileID sql.NullInt64
	var username, code, name, ftype, ip, region, ua, detail, created sql.NullString
	err := sc.Scan(&l.ID, &l.Kind, &uid, &username, &code, &fileID, &name, &l.FileSize, &ftype, &ip, &region, &ua, &l.Status, &detail, &created)
	if err != nil {
		return nil, err
	}
	l.UserID = NullIntPtr(uid)
	l.Username = NullStringPtr(username)
	l.FileCode = NullStringPtr(code)
	l.FileID = NullIntPtr(fileID)
	l.FileName = NullStringPtr(name)
	l.FileType = NullStringPtr(ftype)
	l.IP = NullStringPtr(ip)
	l.Region = NullStringPtr(region)
	l.UserAgent = NullStringPtr(ua)
	l.Detail = NullStringPtr(detail)
	if t := NullTimePtr(created); t != nil {
		l.CreatedAt = *t
	}
	return &l, nil
}

func (s *Store) InsertLog(l *AccessLog) error {
	if l.CreatedAt.IsZero() {
		l.CreatedAt = Now()
	}
	if l.Status == "" {
		l.Status = "ok"
	}
	res, err := s.DB.Exec(`INSERT INTO access_logs
		(kind, user_id, username, file_code, file_id, file_name, file_size, file_type, ip, region, user_agent, status, detail, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		l.Kind, PtrInt(l.UserID), PtrString(l.Username), PtrString(l.FileCode), PtrInt(l.FileID), PtrString(l.FileName),
		l.FileSize, PtrString(l.FileType), PtrString(l.IP), PtrString(l.Region), PtrString(l.UserAgent),
		l.Status, PtrString(l.Detail), FormatDB(l.CreatedAt))
	if err != nil {
		return err
	}
	l.ID, _ = res.LastInsertId()
	return nil
}

type LogFilter struct {
	Kind      string
	Kinds     []string
	Status    string
	AdminOnly bool
	UserID    *int64
	Keyword   string
	IP        string
	Region    string
	DateFrom  *time.Time
	DateTo    *time.Time
	Page      int
	Size      int
}

func (s *Store) ListLogs(f LogFilter) ([]*AccessLog, int, error) {
	where := []string{"1=1"}
	var args []any
	if f.AdminOnly {
		where = append(where, "kind LIKE 'admin_%'")
	} else if f.Kind != "" {
		where = append(where, "kind = ?")
		args = append(args, f.Kind)
	} else if len(f.Kinds) > 0 {
		placeholders := make([]string, len(f.Kinds))
		for i, kind := range f.Kinds {
			placeholders[i] = "?"
			args = append(args, kind)
		}
		where = append(where, "kind IN ("+strings.Join(placeholders, ",")+")")
	}
	if st := strings.TrimSpace(f.Status); st != "" {
		where = append(where, "status = ?")
		args = append(args, st)
	}
	if f.UserID != nil {
		where = append(where, "user_id = ?")
		args = append(args, *f.UserID)
	}
	if kw := strings.TrimSpace(f.Keyword); kw != "" {
		like := "%" + strings.ToLower(kw) + "%"
		where = append(where, "(LOWER(COALESCE(username,'')) LIKE ? OR LOWER(COALESCE(file_name,'')) LIKE ? OR LOWER(COALESCE(file_code,'')) LIKE ? OR LOWER(COALESCE(detail,'')) LIKE ?)")
		args = append(args, like, like, like, like)
	}
	if v := strings.TrimSpace(f.IP); v != "" {
		where = append(where, "LOWER(COALESCE(ip,'')) LIKE ?")
		args = append(args, "%"+strings.ToLower(v)+"%")
	}
	if v := strings.TrimSpace(f.Region); v != "" {
		where = append(where, "LOWER(COALESCE(region,'')) LIKE ?")
		args = append(args, "%"+strings.ToLower(v)+"%")
	}
	if f.DateFrom != nil {
		where = append(where, "created_at >= ?")
		args = append(args, FormatDB(*f.DateFrom))
	}
	if f.DateTo != nil {
		where = append(where, "created_at <= ?")
		args = append(args, FormatDB(*f.DateTo))
	}
	cond := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRow(`SELECT COUNT(1) FROM access_logs WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Size <= 0 {
		f.Size = 20
	}
	if f.Page <= 0 {
		f.Page = 1
	}
	qargs := append(append([]any{}, args...), f.Size, (f.Page-1)*f.Size)
	rows, err := s.DB.Query(`SELECT `+logColumns+` FROM access_logs WHERE `+cond+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*AccessLog
	for rows.Next() {
		l, err := scanLog(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, l)
	}
	return out, total, rows.Err()
}

func (s *Store) RecentUserLogs(userID int64, kind string, limit int) ([]*AccessLog, error) {
	q := `SELECT ` + logColumns + ` FROM access_logs WHERE user_id = ?`
	args := []any{userID}
	if kind != "" {
		q += ` AND kind = ?`
		args = append(args, kind)
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*AccessLog
	for rows.Next() {
		l, err := scanLog(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) HasRecentFileRenewal(userID int64, fileCode string, since time.Time) (bool, error) {
	var id int64
	err := s.DB.QueryRow(`SELECT id FROM access_logs WHERE kind = 'file_renew' AND user_id = ? AND file_code = ? AND status = 'ok' AND created_at >= ? LIMIT 1`,
		userID, fileCode, FormatDB(since)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) RecentLogs(limit int) ([]*AccessLog, error) {
	rows, err := s.DB.Query(`SELECT `+logColumns+` FROM access_logs ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*AccessLog
	for rows.Next() {
		l, err := scanLog(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) CountLogs(kind string, since *time.Time, guestOnly bool) (int, error) {
	q := `SELECT COUNT(1) FROM access_logs WHERE kind = ?`
	args := []any{kind}
	if since != nil {
		q += ` AND created_at >= ?`
		args = append(args, FormatDB(*since))
	}
	if guestOnly {
		q += ` AND user_id IS NULL`
	}
	var n int
	err := s.DB.QueryRow(q, args...).Scan(&n)
	return n, err
}

func (s *Store) SumLogFileSize(kind string, since *time.Time) (int64, error) {
	q := `SELECT COALESCE(SUM(file_size), 0) FROM access_logs WHERE kind = ?`
	args := []any{kind}
	if since != nil {
		q += ` AND created_at >= ?`
		args = append(args, FormatDB(*since))
	}
	var n int64
	err := s.DB.QueryRow(q, args...).Scan(&n)
	return n, err
}

type RegionCount struct {
	Region string
	IP     string
	Count  int64
}

func (s *Store) TopRegionsSince(since time.Time, limit int) ([]RegionCount, error) {
	rows, err := s.DB.Query(`SELECT region, COALESCE(MIN(ip), ''), COUNT(1) AS c FROM access_logs
		WHERE created_at >= ? AND region IS NOT NULL AND region != ''
		GROUP BY region ORDER BY c DESC LIMIT ?`, FormatDB(since), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RegionCount
	for rows.Next() {
		var r RegionCount
		if err := rows.Scan(&r.Region, &r.IP, &r.Count); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

type DailyActivity struct {
	Day   string
	Kind  string
	Count int64
	Bytes int64
}

func (s *Store) DailyActivitySince(since time.Time) ([]DailyActivity, error) {
	rows, err := s.DB.Query(`SELECT SUBSTR(created_at, 1, 10) AS day, kind, COUNT(1), COALESCE(SUM(file_size), 0)
		FROM access_logs
		WHERE created_at >= ? AND kind IN ('upload', 'download')
		GROUP BY day, kind ORDER BY day`, FormatDB(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DailyActivity
	for rows.Next() {
		var a DailyActivity
		if err := rows.Scan(&a.Day, &a.Kind, &a.Count, &a.Bytes); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) CountActiveIPBlacklist(now time.Time) (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(1) FROM ip_blacklist WHERE expires_at IS NULL OR expires_at > ?`, FormatDB(now)).Scan(&n)
	return n, err
}

// DeleteLogsBefore removes audit rows older than cutoff in bounded batches so
// large retained tables do not build one huge SQLite transaction.
func (s *Store) DeleteLogsBefore(cutoff time.Time) (int64, error) {
	const batch = 5000
	cutoffDB := FormatDB(cutoff)
	var total int64
	for {
		res, err := s.DB.Exec(`DELETE FROM access_logs WHERE id IN (
			SELECT id FROM access_logs WHERE created_at < ? ORDER BY id LIMIT ?
		)`, cutoffDB, batch)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		if n <= 0 {
			return total, nil
		}
		total += n
		if n < batch {
			return total, nil
		}
	}
}

// Email verification codes ---------------------------------------------------

type EmailCode struct {
	ID        int64
	Email     string
	CodeHash  string
	Purpose   string
	ExpiresAt time.Time
	Used      bool
	Attempts  int
	IP        *string
	CreatedAt time.Time
}

func (s *Store) CreateEmailCode(c *EmailCode) error {
	if c.CreatedAt.IsZero() {
		c.CreatedAt = Now()
	}
	res, err := s.DB.Exec(`INSERT INTO email_codes (email, code_hash, purpose, expires_at, used, attempts, ip, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, c.Email, c.CodeHash, c.Purpose, FormatDB(c.ExpiresAt), boolInt(c.Used), c.Attempts, PtrString(c.IP), FormatDB(c.CreatedAt))
	if err != nil {
		return err
	}
	c.ID, _ = res.LastInsertId()
	return nil
}

func scanEmailCode(sc interface{ Scan(...any) error }) (*EmailCode, error) {
	var c EmailCode
	var expires, created sql.NullString
	var ip sql.NullString
	var used int
	if err := sc.Scan(&c.ID, &c.Email, &c.CodeHash, &c.Purpose, &expires, &used, &c.Attempts, &ip, &created); err != nil {
		return nil, err
	}
	c.Used = used != 0
	c.IP = NullStringPtr(ip)
	if t := NullTimePtr(expires); t != nil {
		c.ExpiresAt = *t
	}
	if t := NullTimePtr(created); t != nil {
		c.CreatedAt = *t
	}
	return &c, nil
}

const emailCodeCols = `id, email, code_hash, purpose, expires_at, used, attempts, ip, created_at`

func (s *Store) LatestEmailCode(email, purpose string, unusedOnly bool) (*EmailCode, error) {
	q := `SELECT ` + emailCodeCols + ` FROM email_codes WHERE email = ? AND purpose = ?`
	if unusedOnly {
		q += ` AND used = 0`
	}
	q += ` ORDER BY created_at DESC LIMIT 1`
	c, err := scanEmailCode(s.DB.QueryRow(q, email, purpose))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return c, err
}

func (s *Store) CountEmailCodesSince(email, purpose string, since time.Time) (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(1) FROM email_codes WHERE email = ? AND purpose = ? AND created_at >= ?`, email, purpose, FormatDB(since)).Scan(&n)
	return n, err
}

func (s *Store) UpdateEmailCode(id int64, fields map[string]any) error {
	var sets []string
	var args []any
	for k, v := range fields {
		if k != "used" && k != "attempts" {
			continue
		}
		if k == "used" {
			v = boolInt(v.(bool))
		}
		sets = append(sets, k+" = ?")
		args = append(args, v)
	}
	if len(sets) == 0 {
		return nil
	}
	args = append(args, id)
	_, err := s.DB.Exec(`UPDATE email_codes SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	return err
}

// MarkEmailCodeUsed atomically consumes a verification code once.
func (s *Store) MarkEmailCodeUsed(id int64) (bool, error) {
	res, err := s.DB.Exec(`UPDATE email_codes SET used = 1 WHERE id = ? AND used = 0`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

// IncrementEmailCodeAttempts records a wrong guess atomically.
func (s *Store) IncrementEmailCodeAttempts(id int64) error {
	_, err := s.DB.Exec(`UPDATE email_codes SET attempts = attempts + 1 WHERE id = ? AND used = 0`, id)
	return err
}

func (s *Store) DeleteEmailCode(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM email_codes WHERE id = ?`, id)
	return err
}

func (s *Store) DeleteExpiredEmailCodes(now time.Time) error {
	_, err := s.DB.Exec(`DELETE FROM email_codes WHERE expires_at < ?`, FormatDB(now))
	return err
}

// OAuth providers ------------------------------------------------------------

type OAuthProvider struct {
	ID           int64
	Slug         string
	Name         string
	Enabled      bool
	ClientID     string
	ClientSecret string
	AuthURL      string
	TokenURL     string
	UserinfoURL  string
	Scopes       string
	IDField      string
	EmailField   string
	NameField    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

const providerCols = `id, slug, name, enabled, client_id, client_secret, auth_url, token_url, userinfo_url, scopes, id_field, email_field, name_field, created_at, updated_at`

func scanProvider(sc interface{ Scan(...any) error }) (*OAuthProvider, error) {
	var p OAuthProvider
	var enabled int
	var created, updated sql.NullString
	err := sc.Scan(&p.ID, &p.Slug, &p.Name, &enabled, &p.ClientID, &p.ClientSecret, &p.AuthURL, &p.TokenURL, &p.UserinfoURL, &p.Scopes, &p.IDField, &p.EmailField, &p.NameField, &created, &updated)
	if err != nil {
		return nil, err
	}
	p.Enabled = enabled != 0
	if t := NullTimePtr(created); t != nil {
		p.CreatedAt = *t
	}
	if t := NullTimePtr(updated); t != nil {
		p.UpdatedAt = *t
	}
	return &p, nil
}

func (s *Store) ListOAuthProviders() ([]*OAuthProvider, error) {
	rows, err := s.DB.Query(`SELECT ` + providerCols + ` FROM oauth_providers ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*OAuthProvider
	for rows.Next() {
		p, err := scanProvider(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) ListEnabledOAuthProviders() ([]*OAuthProvider, error) {
	rows, err := s.DB.Query(`SELECT ` + providerCols + ` FROM oauth_providers WHERE enabled = 1 ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*OAuthProvider
	for rows.Next() {
		p, err := scanProvider(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetOAuthProviderByID(id int64) (*OAuthProvider, error) {
	p, err := scanProvider(s.DB.QueryRow(`SELECT `+providerCols+` FROM oauth_providers WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return p, err
}

func (s *Store) GetOAuthProviderBySlug(slug string) (*OAuthProvider, error) {
	p, err := scanProvider(s.DB.QueryRow(`SELECT `+providerCols+` FROM oauth_providers WHERE slug = ?`, slug))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return p, err
}

func (s *Store) OAuthProviderSlugExists(slug string, excludeID int64) (bool, error) {
	var n int
	q := `SELECT COUNT(1) FROM oauth_providers WHERE slug = ?`
	args := []any{slug}
	if excludeID > 0 {
		q += ` AND id != ?`
		args = append(args, excludeID)
	}
	err := s.DB.QueryRow(q, args...).Scan(&n)
	return n > 0, err
}

func (s *Store) HasEnabledOAuthProvider(excludeID int64) (bool, error) {
	var n int
	q := `SELECT COUNT(1) FROM oauth_providers WHERE enabled = 1`
	args := []any{}
	if excludeID > 0 {
		q += ` AND id != ?`
		args = append(args, excludeID)
	}
	err := s.DB.QueryRow(q, args...).Scan(&n)
	return n > 0, err
}

func (s *Store) CreateOAuthProvider(p *OAuthProvider) error {
	now := Now()
	if p.CreatedAt.IsZero() {
		p.CreatedAt = now
	}
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = now
	}
	res, err := s.DB.Exec(`INSERT INTO oauth_providers
		(slug, name, enabled, client_id, client_secret, auth_url, token_url, userinfo_url, scopes, id_field, email_field, name_field, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Slug, p.Name, boolInt(p.Enabled), p.ClientID, p.ClientSecret, p.AuthURL, p.TokenURL, p.UserinfoURL, p.Scopes, p.IDField, p.EmailField, p.NameField, FormatDB(p.CreatedAt), FormatDB(p.UpdatedAt))
	if err != nil {
		return err
	}
	p.ID, _ = res.LastInsertId()
	return nil
}

func (s *Store) UpdateOAuthProvider(p *OAuthProvider) error {
	_, err := s.DB.Exec(`UPDATE oauth_providers SET slug=?, name=?, enabled=?, client_id=?, client_secret=?, auth_url=?, token_url=?, userinfo_url=?, scopes=?, id_field=?, email_field=?, name_field=?, updated_at=? WHERE id=?`,
		p.Slug, p.Name, boolInt(p.Enabled), p.ClientID, p.ClientSecret, p.AuthURL, p.TokenURL, p.UserinfoURL, p.Scopes, p.IDField, p.EmailField, p.NameField, FormatDB(Now()), p.ID)
	return err
}

func (s *Store) DeleteOAuthProvider(id int64) error {
	_, _ = s.DB.Exec(`DELETE FROM oauth_accounts WHERE provider_id = ?`, id)
	_, err := s.DB.Exec(`DELETE FROM oauth_providers WHERE id = ?`, id)
	return err
}

// OAuth accounts -------------------------------------------------------------

type OAuthAccount struct {
	ID         int64
	ProviderID int64
	Subject    string
	UserID     int64
	Email      *string
	CreatedAt  time.Time
}

func (s *Store) GetOAuthAccount(providerID int64, subject string) (*OAuthAccount, error) {
	var a OAuthAccount
	var email sql.NullString
	var created sql.NullString
	err := s.DB.QueryRow(`SELECT id, provider_id, subject, user_id, email, created_at FROM oauth_accounts WHERE provider_id = ? AND subject = ?`, providerID, subject).
		Scan(&a.ID, &a.ProviderID, &a.Subject, &a.UserID, &email, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a.Email = NullStringPtr(email)
	if t := NullTimePtr(created); t != nil {
		a.CreatedAt = *t
	}
	return &a, nil
}

func (s *Store) CreateOAuthAccount(a *OAuthAccount) error {
	if a.CreatedAt.IsZero() {
		a.CreatedAt = Now()
	}
	res, err := s.DB.Exec(`INSERT INTO oauth_accounts (provider_id, subject, user_id, email, created_at) VALUES (?, ?, ?, ?, ?)`,
		a.ProviderID, a.Subject, a.UserID, PtrString(a.Email), FormatDB(a.CreatedAt))
	if err != nil {
		return err
	}
	a.ID, _ = res.LastInsertId()
	return nil
}

func (s *Store) ListOAuthAccountsByUser(userID int64) ([]*OAuthAccount, error) {
	rows, err := s.DB.Query(`SELECT id, provider_id, subject, user_id, email, created_at FROM oauth_accounts WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*OAuthAccount
	for rows.Next() {
		var a OAuthAccount
		var email, created sql.NullString
		if err := rows.Scan(&a.ID, &a.ProviderID, &a.Subject, &a.UserID, &email, &created); err != nil {
			return nil, err
		}
		a.Email = NullStringPtr(email)
		if t := NullTimePtr(created); t != nil {
			a.CreatedAt = *t
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}

func (s *Store) DeleteOAuthAccount(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM oauth_accounts WHERE id = ?`, id)
	return err
}

// OAuth states and auth tickets ----------------------------------------------

type OAuthState struct {
	ID         int64
	State      string
	ProviderID int64
	Mode       string
	UserID     *int64
	ExpiresAt  time.Time
	CreatedAt  time.Time
}

func (s *Store) CreateOAuthState(st *OAuthState) error {
	if st.CreatedAt.IsZero() {
		st.CreatedAt = Now()
	}
	res, err := s.DB.Exec(`INSERT INTO oauth_states (state, provider_id, mode, user_id, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		st.State, st.ProviderID, st.Mode, PtrInt(st.UserID), FormatDB(st.ExpiresAt), FormatDB(st.CreatedAt))
	if err != nil {
		return err
	}
	st.ID, _ = res.LastInsertId()
	return nil
}

func (s *Store) TakeOAuthState(state string) (*OAuthState, error) {
	var st OAuthState
	var uid sql.NullInt64
	var expires, created sql.NullString
	err := s.DB.QueryRow(`SELECT id, state, provider_id, mode, user_id, expires_at, created_at FROM oauth_states WHERE state = ?`, state).
		Scan(&st.ID, &st.State, &st.ProviderID, &st.Mode, &uid, &expires, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_, _ = s.DB.Exec(`DELETE FROM oauth_states WHERE id = ?`, st.ID)
	st.UserID = NullIntPtr(uid)
	if t := NullTimePtr(expires); t != nil {
		st.ExpiresAt = *t
	}
	if t := NullTimePtr(created); t != nil {
		st.CreatedAt = *t
	}
	return &st, nil
}

func (s *Store) DeleteExpiredOAuthStates(now time.Time) error {
	_, err := s.DB.Exec(`DELETE FROM oauth_states WHERE expires_at < ?`, FormatDB(now))
	return err
}

func (s *Store) CreateAuthTicket(ticketHash string, userID int64, expiresAt time.Time) error {
	_, err := s.DB.Exec(`INSERT INTO auth_tickets (ticket_hash, user_id, expires_at, used, created_at) VALUES (?, ?, ?, 0, ?)`,
		ticketHash, userID, FormatDB(expiresAt), FormatDB(Now()))
	return err
}

// ErrAuthTicketExpired distinguishes a valid unused ticket past its deadline
// from a missing or already-consumed one.
var ErrAuthTicketExpired = errors.New("auth ticket expired")

// ConsumeAuthTicket marks a ticket used and returns its user id, or nil when
// the ticket does not exist or was already used.
func (s *Store) ConsumeAuthTicket(ticketHash string, now time.Time) (*int64, error) {
	var id, userID int64
	var expires sql.NullString
	var used int
	err := s.DB.QueryRow(`SELECT id, user_id, expires_at, used FROM auth_tickets WHERE ticket_hash = ?`, ticketHash).Scan(&id, &userID, &expires, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if used != 0 {
		return nil, nil
	}
	exp := NullTimePtr(expires)
	if exp == nil || exp.Before(now) {
		return nil, ErrAuthTicketExpired
	}
	res, err := s.DB.Exec(`UPDATE auth_tickets SET used = 1 WHERE id = ? AND used = 0`, id)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, nil
	}
	return &userID, nil
}

func (s *Store) DeleteExpiredAuthTickets(now time.Time) error {
	_, err := s.DB.Exec(`DELETE FROM auth_tickets WHERE expires_at < ?`, FormatDB(now))
	return err
}

func (s *Store) DeleteDailyUsageBefore(day time.Time) error {
	_, err := s.DB.Exec(`DELETE FROM daily_usage WHERE day < ?`, day.In(CST).Format("2006-01-02"))
	return err
}
