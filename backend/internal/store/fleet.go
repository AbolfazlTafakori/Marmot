package store

import (
	"context"
	"database/sql"
)

// FleetKeys returns the public identities enrolled for health reports.
func (s *Store) FleetKeys(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, public_key FROM fleet_nodes")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := map[string]string{}
	for rows.Next() {
		var id, key string
		if err := rows.Scan(&id, &key); err != nil {
			return nil, err
		}
		keys[id] = key
	}
	return keys, rows.Err()
}

// EnrollNode never replaces an existing identity implicitly.
func (s *Store) EnrollNode(ctx context.Context, id, key string) error {
	res, err := s.db.ExecContext(ctx, "INSERT INTO fleet_nodes(id,public_key) VALUES (?,?) ON CONFLICT DO NOTHING", id, key)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrDuplicate
	}
	return err
}

// ForgetNode checks the pinned key so a stale request cannot revoke a replacement.
func (s *Store) ForgetNode(ctx context.Context, id, key string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM fleet_nodes WHERE id=? AND public_key=?", id, key)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

// EnrollGroup persists the complete installation or none of its identities.
func (s *Store) EnrollGroup(ctx context.Context, keys map[string]string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for id, key := range keys {
			if _, err := tx.ExecContext(ctx, "INSERT INTO fleet_nodes(id,public_key) VALUES (?,?)", id, key); err != nil {
				return err
			}
		}
		return nil
	})
}
