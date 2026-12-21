package repo

import (
	"database/sql"
	"errors"
	"time"

	"github.com/qingyu-org/Share/internal/apperr"
)

const localRefMarker = "local-ref"

const activeReservationSQL = `(r.expires_at > ? OR (r.token LIKE 'chunk:%' AND EXISTS (SELECT 1 FROM uploadchunk uc WHERE uc.upload_id = SUBSTR(r.token, 7) AND uc.chunk_index = -1)) OR (r.token LIKE 'presign:%' AND EXISTS (SELECT 1 FROM presignuploadsession ps WHERE ps.upload_id = SUBSTR(r.token, 9))))`

func storageLimitError(limit int64) *apperr.Error {
	return apperr.New(429, map[string]any{
		"code":    "STORAGE_QUOTA_EXCEEDED",
		"message": "当前账号的存储空间已达上限（" + itoa(limit) + " 字节），请删除部分文件或联系管理员",
		"limit":   limit,
	})
}

func globalStorageError() *apperr.Error {
	return apperr.New(507, "存储空间已达到管理员设置的容量上限")
}

func (s *Store) reservedTotalTx(tx *sql.Tx, now time.Time, ownerID *int64, excludeID int64) (int64, error) {
	where := activeReservationSQL
	args := []any{FormatDB(now)}
	if ownerID != nil {
		where += ` AND r.owner_id = ?`
		args = append(args, *ownerID)
	}
	if excludeID > 0 {
		where += ` AND r.id != ?`
		args = append(args, excludeID)
	}
	var total sql.NullInt64
	err := tx.QueryRow(`SELECT COALESCE(SUM(r.size), 0) FROM storagereservation r WHERE `+where, args...).Scan(&total)
	return total.Int64, err
}

func (s *Store) usedStorageTx(tx *sql.Tx, ownerID *int64) (int64, error) {
	q := `SELECT COALESCE(SUM(obj_size), 0) FROM (
		SELECT MAX(size) AS obj_size FROM filecodes WHERE (file_path IS NULL OR file_path != '` + localRefMarker + `')`
	args := []any{}
	if ownerID != nil {
		q += ` AND owner_id = ?`
		args = append(args, *ownerID)
	}
	q += `
		GROUP BY CASE WHEN file_path IS NOT NULL AND file_path != '' AND uuid_file_name IS NOT NULL AND uuid_file_name != ''
			THEN file_path || char(31) || uuid_file_name ELSE 'row:' || CAST(id AS TEXT) END
	)`
	var total sql.NullInt64
	err := tx.QueryRow(q, args...).Scan(&total)
	return total.Int64, err
}

// checkStorageAdmission verifies global and per-owner limits inside tx.
// It returns a user-quota error when the owner limit is exceeded, otherwise
// the global storage error when the global limit is exceeded.
func (s *Store) checkStorageAdmission(tx *sql.Tx, now time.Time, size, limit int64, ownerID *int64, userLimit int64, excludeID int64) error {
	usedTotal, err := s.usedStorageTx(tx, nil)
	if err != nil {
		return err
	}
	reservedTotal, err := s.reservedTotalTx(tx, now, nil, excludeID)
	if err != nil {
		return err
	}
	ownerExceeded := false
	if ownerID != nil && userLimit > 0 {
		usedOwner, err := s.usedStorageTx(tx, ownerID)
		if err != nil {
			return err
		}
		reservedOwner, err := s.reservedTotalTx(tx, now, ownerID, excludeID)
		if err != nil {
			return err
		}
		if usedOwner+reservedOwner+size > userLimit {
			ownerExceeded = true
		}
	}
	if ownerExceeded {
		return storageLimitError(userLimit)
	}
	if limit > 0 && usedTotal+reservedTotal+size > limit {
		return globalStorageError()
	}
	return nil
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [24]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// ReserveStorage atomically reserves upload capacity for token. Semantics
// mirror apps/base/quota.py including renewal, owner claiming and error codes.
func (s *Store) ReserveStorage(token string, size, ttlSeconds int64, ownerID *int64, limit, userLimit int64) error {
	requested := size
	if requested < 0 {
		requested = 0
	}
	if requested == 0 {
		return nil
	}
	if userLimit < 0 {
		userLimit = 0
	}
	if limit == 0 && (ownerID == nil || userLimit == 0) {
		return nil
	}
	now := Now()
	expiresAt := FormatDB(now.Add(time.Duration(ttlSeconds) * time.Second))

	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var existingID int64
	var existingSize int64
	var existingExpires string
	var existingOwner sql.NullInt64
	err = tx.QueryRow(`SELECT id, size, expires_at, owner_id FROM storagereservation WHERE token = ?`, token).
		Scan(&existingID, &existingSize, &existingExpires, &existingOwner)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		expT, _ := ParseTime(existingExpires)
		if expT.After(now) {
			if existingSize != requested {
				return apperr.Conflict("上传容量预留信息不一致")
			}
			if ownerID != nil && !existingOwner.Valid {
				if userLimit > 0 {
					usedOwner, err := s.usedStorageTx(tx, ownerID)
					if err != nil {
						return err
					}
					reservedOwner, err := s.reservedTotalTx(tx, now, ownerID, existingID)
					if err != nil {
						return err
					}
					if usedOwner+reservedOwner+requested > userLimit {
						return storageLimitError(userLimit)
					}
				}
				if _, err := tx.Exec(`UPDATE storagereservation SET owner_id = ? WHERE id = ?`, *ownerID, existingID); err != nil {
					return err
				}
			}
			return tx.Commit()
		}
		// Expired row: renew with fresh admission check.
		if existingSize != requested {
			return apperr.Conflict("上传容量预留信息不一致")
		}
		var effectiveOwner *int64
		if ownerID != nil {
			effectiveOwner = ownerID
		} else if existingOwner.Valid {
			v := existingOwner.Int64
			effectiveOwner = &v
		}
		effectiveUserLimit := int64(0)
		if effectiveOwner != nil {
			effectiveUserLimit = userLimit
		}
		if err := s.checkStorageAdmission(tx, now, requested, limit, effectiveOwner, effectiveUserLimit, existingID); err != nil {
			return err
		}
		newOwner := any(nil)
		if existingOwner.Valid {
			newOwner = existingOwner.Int64
		} else if ownerID != nil {
			newOwner = *ownerID
		}
		if _, err := tx.Exec(`UPDATE storagereservation SET expires_at = ?, owner_id = ? WHERE id = ?`, expiresAt, newOwner, existingID); err != nil {
			return err
		}
		return tx.Commit()
	}

	if err := s.checkStorageAdmission(tx, now, requested, limit, ownerID, userLimit, 0); err != nil {
		return err
	}
	var ownerArg any
	if ownerID != nil {
		ownerArg = *ownerID
	}
	if _, err := tx.Exec(`INSERT INTO storagereservation (token, size, expires_at, owner_id) VALUES (?, ?, ?, ?)`,
		token, requested, expiresAt, ownerArg); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ReleaseStorage(token string) error {
	_, err := s.DB.Exec(`DELETE FROM storagereservation WHERE token = ?`, token)
	return err
}

// StorageUsage returns global storage usage counters.
func (s *Store) StorageUsage() (limit, used, reserved int64, err error) {
	now := Now()
	used, err = s.SumOwnedStorage(nil, nil, nil)
	if err != nil {
		return
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()
	reserved, err = s.reservedTotalTx(tx, now, nil, 0)
	return
}

func (s *Store) OwnerStorageSummary(ownerID int64, now time.Time) (used, reserved int64, err error) {
	used, err = s.SumOwnedStorage(&ownerID, nil, nil)
	if err != nil {
		return
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()
	reserved, err = s.reservedTotalTx(tx, now, &ownerID, 0)
	return
}

// ListExpiredReservations returns expired reservation rows for cleanup.
func (s *Store) ListExpiredReservations(now time.Time) ([]struct {
	ID    int64
	Token string
}, error) {
	rows, err := s.DB.Query(`SELECT id, token FROM storagereservation WHERE expires_at <= ?`, FormatDB(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []struct {
		ID    int64
		Token string
	}
	for rows.Next() {
		var item struct {
			ID    int64
			Token string
		}
		if err := rows.Scan(&item.ID, &item.Token); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) DeleteReservationByID(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM storagereservation WHERE id = ?`, id)
	return err
}
