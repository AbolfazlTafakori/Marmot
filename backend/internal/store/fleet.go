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
		return insertGroup(ctx, tx, keys)
	})
}
func insertGroup(ctx context.Context, tx *sql.Tx, keys map[string]string) error {
	for id, key := range keys {
		if _, err := tx.ExecContext(ctx, "INSERT INTO fleet_nodes(id,public_key) VALUES (?,?)", id, key); err != nil {
			return err
		}
	}
	return nil
}

// DeploymentPlans returns a stable ordering for optimistic revision checks.
func (s *Store) DeploymentPlans(ctx context.Context) ([][]byte, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT body FROM deployment_plans ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var result [][]byte
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		result = append(result, raw)
	}
	return result, rows.Err()
}

// SaveDeploymentPlan updates an owner draft. A nil body removes the draft.
func (s *Store) SaveDeploymentPlan(ctx context.Context, id string, body []byte) error {
	if body == nil {
		_, err := s.db.ExecContext(ctx, "DELETE FROM deployment_plans WHERE id=?", id)
		return err
	}
	_, err := s.db.ExecContext(ctx, "INSERT INTO deployment_plans(id,body) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body", id, body)
	return err
}
