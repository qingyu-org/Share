package repo

import "database/sql"

// DeleteUserCascade removes a user and their account-owned data while keeping
// shared files and audit logs for traceability. Shared files become guest-owned.
func (s *Store) DeleteUserCascade(id int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`UPDATE filecodes SET owner_id = NULL WHERE owner_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM oauth_accounts WHERE user_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM daily_usage WHERE user_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM app_users WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteOAuthAccountsByProvider removes all linked accounts for a provider.
func (s *Store) DeleteOAuthAccountsByProvider(providerID int64) error {
	_, err := s.DB.Exec(`DELETE FROM oauth_accounts WHERE provider_id = ?`, providerID)
	return err
}

// CountOwnerFiles returns the number of files owned by each of the given ids.
func (s *Store) CountOwnerFiles(ownerIDs []int64) (map[int64]int, error) {
	out := map[int64]int{}
	if len(ownerIDs) == 0 {
		return out, nil
	}
	for _, id := range ownerIDs {
		var n int
		if err := s.DB.QueryRow(`SELECT COUNT(1) FROM filecodes WHERE owner_id = ?`, id).Scan(&n); err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		out[id] = n
	}
	return out, nil
}
