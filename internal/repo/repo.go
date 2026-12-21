// Package repo owns all SQL and row mapping. Services depend on these methods
// instead of issuing SQL directly.
package repo

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var CST = time.FixedZone("CST", 8*3600)

func Now() time.Time { return time.Now().In(CST) }

const dbTimeLayout = "2006-01-02 15:04:05.999999"

// FormatDB formats a time the way Tortoise stores naive UTC+8 timestamps.
func FormatDB(t time.Time) string { return t.In(CST).Format(dbTimeLayout) }

func FormatDBPtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return FormatDB(*t)
}

// FormatISO renders a timestamp for JSON responses; nil becomes JSON null.
func FormatISO(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.In(CST).Format("2006-01-02T15:04:05+08:00")
}

func FormatISOValue(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(CST).Format("2006-01-02T15:04:05+08:00")
}

var timeLayouts = []string{
	"2006-01-02 15:04:05.999999999-07:00",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02T15:04:05.999999999Z07:00",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04:05",
	"2006-01-02T15:04:05",
	time.RFC3339Nano,
	time.RFC3339,
	"2006-01-02",
}

// ParseTime parses the several timestamp encodings that Tortoise/SQLite may hold.
func ParseTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	for _, layout := range timeLayouts {
		if t, err := time.ParseInLocation(layout, s, CST); err == nil {
			return t.In(CST), nil
		}
	}
	return time.Time{}, fmt.Errorf("cannot parse time %q", s)
}

func NullTimePtr(ns sql.NullString) *time.Time {
	if !ns.Valid || strings.TrimSpace(ns.String) == "" {
		return nil
	}
	t, err := ParseTime(ns.String)
	if err != nil || t.IsZero() {
		return nil
	}
	return &t
}

func NullStringPtr(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	v := ns.String
	return &v
}

func NullIntPtr(ni sql.NullInt64) *int64 {
	if !ni.Valid {
		return nil
	}
	v := ni.Int64
	return &v
}

func PtrString(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func PtrInt(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

type Store struct{ DB *sql.DB }

func New(db *sql.DB) *Store { return &Store{DB: db} }

// KeyValue -------------------------------------------------------------------

func (s *Store) GetKV(key string) (json.RawMessage, bool, error) {
	var raw any
	err := s.DB.QueryRow(`SELECT value FROM keyvalue WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	switch v := raw.(type) {
	case []byte:
		return json.RawMessage(v), true, nil
	case string:
		return json.RawMessage(v), true, nil
	case nil:
		return nil, true, nil
	default:
		b, err := json.Marshal(v)
		return b, true, err
	}
}

func (s *Store) SetKV(key string, value any) error {
	var payload []byte
	switch v := value.(type) {
	case json.RawMessage:
		payload = v
	case []byte:
		payload = v
	case string:
		payload = []byte(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		payload = b
	}
	_, err := s.DB.Exec(`INSERT INTO keyvalue (key, value, created_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, string(payload), FormatDB(Now()))
	return err
}

func (s *Store) DeleteKV(key string) error {
	_, err := s.DB.Exec(`DELETE FROM keyvalue WHERE key = ?`, key)
	return err
}

// GetKVMap unmarshals a JSON object stored in keyvalue.
func (s *Store) GetKVMap(key string) (map[string]any, bool, error) {
	raw, ok, err := s.GetKV(key)
	if err != nil || !ok || len(raw) == 0 {
		return nil, ok, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, ok, nil
	}
	return out, true, nil
}

// Models ---------------------------------------------------------------------

type FileCode struct {
	ID           int64
	Code         string
	Prefix       string
	Suffix       string
	UUIDFileName *string
	FilePath     *string
	OwnerID      *int64
	Size         int64
	Text         *string
	ExpiredAt    *time.Time
	ExpiredCount int
	UsedCount    int
	CreatedAt    time.Time
	FileHash     *string
	IsChunked    bool
	UploadID     *string
}

const fileColumns = `id, code, prefix, suffix, uuid_file_name, file_path, owner_id, size, text, expired_at, expired_count, used_count, created_at, file_hash, is_chunked, upload_id`

func scanFile(sc interface{ Scan(...any) error }) (*FileCode, error) {
	var f FileCode
	var uuid, path, text, expired, hash, uploadID sql.NullString
	var owner sql.NullInt64
	var chunked int
	var created sql.NullString
	err := sc.Scan(&f.ID, &f.Code, &f.Prefix, &f.Suffix, &uuid, &path, &owner, &f.Size, &text, &expired, &f.ExpiredCount, &f.UsedCount, &created, &hash, &chunked, &uploadID)
	if err != nil {
		return nil, err
	}
	f.UUIDFileName = NullStringPtr(uuid)
	f.FilePath = NullStringPtr(path)
	f.OwnerID = NullIntPtr(owner)
	f.Text = NullStringPtr(text)
	f.ExpiredAt = NullTimePtr(expired)
	f.FileHash = NullStringPtr(hash)
	f.IsChunked = chunked != 0
	f.UploadID = NullStringPtr(uploadID)
	if t := NullTimePtr(created); t != nil {
		f.CreatedAt = *t
	}
	return &f, nil
}

func (s *Store) GetFileByCode(code string) (*FileCode, error) {
	row := s.DB.QueryRow(`SELECT `+fileColumns+` FROM filecodes WHERE code = ?`, code)
	f, err := scanFile(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return f, err
}

func (s *Store) GetFileByID(id int64) (*FileCode, error) {
	row := s.DB.QueryRow(`SELECT `+fileColumns+` FROM filecodes WHERE id = ?`, id)
	f, err := scanFile(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return f, err
}

func (s *Store) GetFileByUploadID(uploadID string) (*FileCode, error) {
	row := s.DB.QueryRow(`SELECT `+fileColumns+` FROM filecodes WHERE upload_id = ? LIMIT 1`, uploadID)
	f, err := scanFile(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return f, err
}

func (s *Store) FileCodeExists(code string) (bool, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(1) FROM filecodes WHERE code = ?`, code).Scan(&n)
	return n > 0, err
}

func (s *Store) CreateFileCode(f *FileCode) error {
	if f.CreatedAt.IsZero() {
		f.CreatedAt = Now()
	}
	res, err := s.DB.Exec(`INSERT INTO filecodes
		(code, prefix, suffix, uuid_file_name, file_path, owner_id, size, text, expired_at, expired_count, used_count, created_at, file_hash, is_chunked, upload_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.Code, f.Prefix, f.Suffix, PtrString(f.UUIDFileName), PtrString(f.FilePath), PtrInt(f.OwnerID),
		f.Size, PtrString(f.Text), FormatDBPtr(f.ExpiredAt), f.ExpiredCount, f.UsedCount, FormatDB(f.CreatedAt),
		PtrString(f.FileHash), boolInt(f.IsChunked), PtrString(f.UploadID))
	if err != nil {
		return err
	}
	f.ID, _ = res.LastInsertId()
	return nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

var fileUpdatableColumns = map[string]bool{
	"code": true, "prefix": true, "suffix": true, "uuid_file_name": true, "file_path": true,
	"owner_id": true, "size": true, "text": true, "expired_at": true, "expired_count": true,
	"used_count": true, "file_hash": true, "is_chunked": true, "upload_id": true,
}

// UpdateFileFields updates whitelisted columns; values may include time.Time.
func (s *Store) UpdateFileFields(id int64, fields map[string]any) (int64, error) {
	if len(fields) == 0 {
		return 0, nil
	}
	var sets []string
	var args []any
	for k, v := range fields {
		if !fileUpdatableColumns[k] {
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
	res, err := s.DB.Exec(`UPDATE filecodes SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) DeleteFileCode(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM filecodes WHERE id = ?`, id)
	return err
}

// ConsumeFileUsage atomically checks eligibility, decrements count and bumps
// used_count, then marks exhausted count shares expired.
func (s *Store) ConsumeFileUsage(id int64, now time.Time) (*FileCode, bool, error) {
	nowStr := FormatDB(now)
	res, err := s.DB.Exec(`UPDATE filecodes SET
		expired_count = CASE WHEN expired_count > 0 THEN expired_count - 1 ELSE expired_count END,
		used_count = used_count + 1
		WHERE id = ? AND (
			expired_count > 0 OR
			(expired_count < 0 AND (expired_at > ? OR expired_at IS NULL))
		)`, id, nowStr)
	if err != nil {
		return nil, false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, false, nil
	}
	f, err := s.GetFileByID(id)
	if err != nil || f == nil {
		return f, err == nil, err
	}
	if f.ExpiredCount == 0 {
		_, _ = s.DB.Exec(`UPDATE filecodes SET expired_at = ? WHERE id = ? AND expired_count = 0`, nowStr, id)
		f.ExpiredAt = &now
	}
	return f, true, nil
}

func (s *Store) ListAllFiles() ([]*FileCode, error) {
	rows, err := s.DB.Query(`SELECT ` + fileColumns + ` FROM filecodes ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*FileCode
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) ListUserFiles(ownerID int64, page, size int, keyword, status string, now time.Time) ([]*FileCode, int, error) {
	where := []string{"owner_id = ?", "NOT (expired_count = 0 AND expired_at > ?)"}
	args := []any{ownerID, FormatDB(now)}
	if keyword = strings.TrimSpace(keyword); keyword != "" {
		like := "%" + strings.ToLower(keyword) + "%"
		where = append(where, "(LOWER(code) LIKE ? OR LOWER(prefix) LIKE ? OR LOWER(suffix) LIKE ?)")
		args = append(args, like, like, like)
	}
	switch status {
	case "expired":
		where = append(where, "(expired_count = 0 OR (expired_at <= ? AND expired_count < 0))")
		args = append(args, FormatDB(now))
	case "active":
		where = append(where, "(expired_count > 0 OR (expired_count < 0 AND expired_at IS NULL) OR (expired_count < 0 AND expired_at > ?))")
		args = append(args, FormatDB(now))
	}
	cond := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRow(`SELECT COUNT(1) FROM filecodes WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	qargs := append(append([]any{}, args...), size, (page-1)*size)
	rows, err := s.DB.Query(`SELECT `+fileColumns+` FROM filecodes WHERE `+cond+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*FileCode
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, f)
	}
	return out, total, rows.Err()
}

func (s *Store) SumOwnedStorage(ownerID *int64, since, until *time.Time) (int64, error) {
	where := []string{"(file_path IS NULL OR file_path != 'local-ref')"}
	var args []any
	if ownerID != nil {
		where = append(where, "owner_id = ?")
		args = append(args, *ownerID)
	}
	if since != nil {
		where = append(where, "created_at >= ?")
		args = append(args, FormatDB(*since))
	}
	if until != nil {
		where = append(where, "created_at <= ?")
		args = append(args, FormatDB(*until))
	}
	var total sql.NullInt64
	err := s.DB.QueryRow(`SELECT SUM(size) FROM filecodes WHERE `+strings.Join(where, " AND "), args...).Scan(&total)
	return total.Int64, err
}

func (s *Store) ExpiredFiles(now time.Time) ([]*FileCode, error) {
	rows, err := s.DB.Query(`SELECT `+fileColumns+` FROM filecodes
		WHERE expired_at < ? OR (expired_count = 0 AND expired_at <= ?) OR (expired_count = 0 AND expired_at IS NULL)`,
		FormatDB(now), FormatDB(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*FileCode
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// Upload chunks --------------------------------------------------------------

type UploadChunk struct {
	ID          int64
	UploadID    string
	ChunkIndex  int
	ChunkHash   string
	TotalChunks int
	FileSize    int64
	ChunkSize   int64
	FileName    string
	SavePath    *string
	OwnerID     *int64
	CreatedAt   time.Time
	Completed   bool
}

const chunkColumns = `id, upload_id, chunk_index, chunk_hash, total_chunks, file_size, chunk_size, file_name, save_path, owner_id, created_at, completed`

func scanChunk(sc interface{ Scan(...any) error }) (*UploadChunk, error) {
	var c UploadChunk
	var savePath, created sql.NullString
	var owner sql.NullInt64
	var completed int
	if err := sc.Scan(&c.ID, &c.UploadID, &c.ChunkIndex, &c.ChunkHash, &c.TotalChunks, &c.FileSize, &c.ChunkSize, &c.FileName, &savePath, &owner, &created, &completed); err != nil {
		return nil, err
	}
	c.SavePath = NullStringPtr(savePath)
	c.OwnerID = NullIntPtr(owner)
	c.Completed = completed != 0
	if t := NullTimePtr(created); t != nil {
		c.CreatedAt = *t
	}
	return &c, nil
}

func (s *Store) CreateUploadChunk(c *UploadChunk) error {
	if c.CreatedAt.IsZero() {
		c.CreatedAt = Now()
	}
	res, err := s.DB.Exec(`INSERT INTO uploadchunk
		(upload_id, chunk_index, chunk_hash, total_chunks, file_size, chunk_size, file_name, save_path, owner_id, created_at, completed)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.UploadID, c.ChunkIndex, c.ChunkHash, c.TotalChunks, c.FileSize, c.ChunkSize, c.FileName,
		PtrString(c.SavePath), PtrInt(c.OwnerID), FormatDB(c.CreatedAt), boolInt(c.Completed))
	if err != nil {
		return err
	}
	c.ID, _ = res.LastInsertId()
	return nil
}

func (s *Store) GetUploadSession(uploadID string) (*UploadChunk, error) {
	row := s.DB.QueryRow(`SELECT `+chunkColumns+` FROM uploadchunk WHERE upload_id = ? AND chunk_index = -1 LIMIT 1`, uploadID)
	c, err := scanChunk(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return c, err
}

func (s *Store) FindResumeSession(hash string, fileSize int64, fileName string, ownerID *int64) (*UploadChunk, error) {
	q := `SELECT ` + chunkColumns + ` FROM uploadchunk WHERE chunk_hash = ? AND chunk_index = -1 AND completed = 0 AND file_size = ? AND file_name = ?`
	args := []any{hash, fileSize, fileName}
	if ownerID == nil {
		q += ` AND owner_id IS NULL`
	} else {
		q += ` AND owner_id = ?`
		args = append(args, *ownerID)
	}
	q += ` LIMIT 1`
	c, err := scanChunk(s.DB.QueryRow(q, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return c, err
}

func (s *Store) GetChunk(uploadID string, index int, completedOnly bool) (*UploadChunk, error) {
	q := `SELECT ` + chunkColumns + ` FROM uploadchunk WHERE upload_id = ? AND chunk_index = ?`
	if completedOnly {
		q += ` AND completed = 1`
	}
	q += ` LIMIT 1`
	c, err := scanChunk(s.DB.QueryRow(q, uploadID, index))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return c, err
}

func (s *Store) ListCompletedChunks(uploadID string) ([]*UploadChunk, error) {
	rows, err := s.DB.Query(`SELECT `+chunkColumns+` FROM uploadchunk WHERE upload_id = ? AND completed = 1 AND chunk_index >= 0 ORDER BY chunk_index`, uploadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*UploadChunk
	for rows.Next() {
		c, err := scanChunk(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ListCompletedChunkIndexes(uploadID string) ([]int, error) {
	rows, err := s.DB.Query(`SELECT chunk_index FROM uploadchunk WHERE upload_id = ? AND completed = 1 AND chunk_index >= 0 ORDER BY chunk_index`, uploadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var idx int
		if err := rows.Scan(&idx); err != nil {
			return nil, err
		}
		out = append(out, idx)
	}
	return out, rows.Err()
}

func (s *Store) UpsertChunk(c *UploadChunk) error {
	existing, err := s.GetChunk(c.UploadID, c.ChunkIndex, false)
	if err != nil {
		return err
	}
	if existing != nil {
		_, err = s.DB.Exec(`UPDATE uploadchunk SET chunk_hash = ?, completed = ?, file_size = ?, total_chunks = ?, chunk_size = ?, file_name = ?, save_path = ? WHERE id = ?`,
			c.ChunkHash, boolInt(c.Completed), c.FileSize, c.TotalChunks, c.ChunkSize, c.FileName, PtrString(c.SavePath), existing.ID)
		return err
	}
	return s.CreateUploadChunk(c)
}

func (s *Store) DeleteUploadChunks(uploadID string) error {
	_, err := s.DB.Exec(`DELETE FROM uploadchunk WHERE upload_id = ?`, uploadID)
	return err
}

func (s *Store) DeleteChunk(uploadID string, index int) error {
	_, err := s.DB.Exec(`DELETE FROM uploadchunk WHERE upload_id = ? AND chunk_index = ?`, uploadID, index)
	return err
}

func (s *Store) MarkSessionCompleted(id int64) (bool, error) {
	res, err := s.DB.Exec(`UPDATE uploadchunk SET completed = 1 WHERE id = ? AND completed = 0`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) ResetSessionCompleted(id int64) error {
	_, err := s.DB.Exec(`UPDATE uploadchunk SET completed = 0 WHERE id = ? AND completed = 1`, id)
	return err
}

func (s *Store) ListExpiredUploadSessions(cutoff time.Time) ([]*UploadChunk, error) {
	rows, err := s.DB.Query(`SELECT `+chunkColumns+` FROM uploadchunk WHERE chunk_index = -1 AND created_at < ?`, FormatDB(cutoff))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*UploadChunk
	for rows.Next() {
		c, err := scanChunk(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Presign sessions -----------------------------------------------------------

type PresignSession struct {
	ID          int64
	UploadID    string
	FileName    string
	FileSize    int64
	SavePath    string
	Mode        string
	OwnerID     *int64
	ExpireValue int
	ExpireStyle string
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

func (s *Store) CreatePresignSession(p *PresignSession) error {
	if p.CreatedAt.IsZero() {
		p.CreatedAt = Now()
	}
	res, err := s.DB.Exec(`INSERT INTO presignuploadsession
		(upload_id, file_name, file_size, save_path, mode, owner_id, expire_value, expire_style, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.UploadID, p.FileName, p.FileSize, p.SavePath, p.Mode, PtrInt(p.OwnerID), p.ExpireValue, p.ExpireStyle,
		FormatDB(p.CreatedAt), FormatDB(p.ExpiresAt))
	if err != nil {
		return err
	}
	p.ID, _ = res.LastInsertId()
	return nil
}

func (s *Store) GetPresignSession(uploadID string) (*PresignSession, error) {
	var p PresignSession
	var owner sql.NullInt64
	var created, expires sql.NullString
	err := s.DB.QueryRow(`SELECT id, upload_id, file_name, file_size, save_path, mode, owner_id, expire_value, expire_style, created_at, expires_at
		FROM presignuploadsession WHERE upload_id = ?`, uploadID).
		Scan(&p.ID, &p.UploadID, &p.FileName, &p.FileSize, &p.SavePath, &p.Mode, &owner, &p.ExpireValue, &p.ExpireStyle, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.OwnerID = NullIntPtr(owner)
	if t := NullTimePtr(created); t != nil {
		p.CreatedAt = *t
	}
	if t := NullTimePtr(expires); t != nil {
		p.ExpiresAt = *t
	}
	return &p, nil
}

func (s *Store) UpdatePresignMode(uploadID, mode string) error {
	_, err := s.DB.Exec(`UPDATE presignuploadsession SET mode = ? WHERE upload_id = ?`, mode, uploadID)
	return err
}

func (s *Store) UpdatePresignSize(uploadID string, size int64) error {
	_, err := s.DB.Exec(`UPDATE presignuploadsession SET file_size = ? WHERE upload_id = ?`, size, uploadID)
	return err
}

func (s *Store) DeletePresignSession(uploadID string) error {
	_, err := s.DB.Exec(`DELETE FROM presignuploadsession WHERE upload_id = ?`, uploadID)
	return err
}

// ClaimPresignSession atomically moves a presign session from its valid mode
// to "claiming". Only the single caller that wins this update may process it;
// the row stays behind so failed cleanup remains visible to background tasks.
func (s *Store) ClaimPresignSession(uploadID, mode string) (bool, error) {
	res, err := s.DB.Exec(`UPDATE presignuploadsession SET mode = 'claiming' WHERE upload_id = ? AND mode = ?`, uploadID, mode)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

// ReleasePresignClaim returns a claimed session to its original mode after a
// recoverable failure so the client can retry.
func (s *Store) ReleasePresignClaim(uploadID, mode string) error {
	_, err := s.DB.Exec(`UPDATE presignuploadsession SET mode = ? WHERE upload_id = ? AND mode = 'claiming'`, mode, uploadID)
	return err
}

// MarkPresignCleanup marks a session for immediate background cleanup while
// retaining its path and reservation metadata.
func (s *Store) MarkPresignCleanup(uploadID string) error {
	_, err := s.DB.Exec(`UPDATE presignuploadsession SET mode = 'cleanup' WHERE upload_id = ?`, uploadID)
	return err
}

// ReclaimPresignSession atomically hands an abandoned/expired session to the
// cleanup task. It only succeeds when the row is still in fromMode and is
// called while the caller holds the in-process claim guard, so a live claimant
// cannot be preempted between reading and updating the row.
func (s *Store) ReclaimPresignSession(uploadID, fromMode string) (bool, error) {
	if fromMode == "cleanup" {
		var n int
		err := s.DB.QueryRow(`SELECT COUNT(1) FROM presignuploadsession WHERE upload_id = ? AND mode = 'cleanup'`, uploadID).Scan(&n)
		return n == 1, err
	}
	res, err := s.DB.Exec(`UPDATE presignuploadsession SET mode = 'cleanup' WHERE upload_id = ? AND mode = ?`, uploadID, fromMode)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

func (s *Store) ListExpiredPresignSessions(now time.Time) ([]*PresignSession, error) {
	rows, err := s.DB.Query(`SELECT id, upload_id, file_name, file_size, save_path, mode, owner_id, expire_value, expire_style, created_at, expires_at
		FROM presignuploadsession WHERE expires_at < ? OR mode = 'cleanup'`, FormatDB(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*PresignSession
	for rows.Next() {
		var p PresignSession
		var owner sql.NullInt64
		var created, expires sql.NullString
		if err := rows.Scan(&p.ID, &p.UploadID, &p.FileName, &p.FileSize, &p.SavePath, &p.Mode, &owner, &p.ExpireValue, &p.ExpireStyle, &created, &expires); err != nil {
			return nil, err
		}
		p.OwnerID = NullIntPtr(owner)
		if t := NullTimePtr(created); t != nil {
			p.CreatedAt = *t
		}
		if t := NullTimePtr(expires); t != nil {
			p.ExpiresAt = *t
		}
		out = append(out, &p)
	}
	return out, rows.Err()
}

// CreateFileCodeTx inserts a FileCodes row inside an existing transaction.
func (s *Store) CreateFileCodeTx(tx *sql.Tx, f *FileCode) error {
	if f.CreatedAt.IsZero() {
		f.CreatedAt = Now()
	}
	res, err := tx.Exec(`INSERT INTO filecodes
		(code, prefix, suffix, uuid_file_name, file_path, owner_id, size, text, expired_at, expired_count, used_count, created_at, file_hash, is_chunked, upload_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.Code, f.Prefix, f.Suffix, PtrString(f.UUIDFileName), PtrString(f.FilePath), PtrInt(f.OwnerID),
		f.Size, PtrString(f.Text), FormatDBPtr(f.ExpiredAt), f.ExpiredCount, f.UsedCount, FormatDB(f.CreatedAt),
		PtrString(f.FileHash), boolInt(f.IsChunked), PtrString(f.UploadID))
	if err != nil {
		return err
	}
	f.ID, _ = res.LastInsertId()
	return nil
}
