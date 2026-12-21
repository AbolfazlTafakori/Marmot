package store

import (
	"context"
	"database/sql"
	"errors"
)

// Deployments returns committed group snapshots, independent of editable plans.
func (s *Store) Deployments(ctx context.Context) (map[string][]byte, error) {
	return s.deploymentRows(ctx, "SELECT id,body FROM deployments ORDER BY id")
}

// Retirements lists committed removals still awaiting a safe remote shutdown.
func (s *Store) Retirements(ctx context.Context) (map[string][]byte, error) {
	return s.deploymentRows(ctx, "SELECT token,body FROM deployment_retirements")
}

// FinishRetirement acknowledges all archived hosts for one operation.
func (s *Store) FinishRetirement(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM deployment_retirements WHERE token=?", token)
	return err
}
func (s *Store) deploymentRows(ctx context.Context, query string) (map[string][]byte, error) {
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]byte{}
	for rows.Next() {
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		out[id] = raw
	}
	return out, rows.Err()
}

// BeginDeployment records intent before the first remote mutation. A unique
// slot prevents replacing an operation whose outcome is still uncertain.
func (s *Store) BeginDeployment(ctx context.Context, token string, body []byte) error {
	_, err := s.db.ExecContext(ctx, "INSERT INTO deployment_pending(slot,token,body) VALUES(1,?,?)", token, body)
	return err
}

// PendingDeployment is also read on startup after an unclean shutdown.
func (s *Store) PendingDeployment(ctx context.Context) ([]byte, error) {
	var raw []byte
	err := s.db.QueryRowContext(ctx, "SELECT body FROM deployment_pending WHERE slot=1").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return raw, err
}

// AbortDeployment forgets only the operation whose rollback was acknowledged.
func (s *Store) AbortDeployment(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM deployment_pending WHERE token=?", token)
	return err
}

// FinishDeployment commits the snapshot, optional new identities and journal
// retirement atomically. No successful installation can be undone by replay.
func (s *Store) FinishDeployment(ctx context.Context, id, token string, body []byte, keys map[string]string) error {
	return s.FinishMembership(ctx, id, token, body, keys, nil)
}

// FinishMembership revokes pinned identities in the same transaction that
// admits new members and commits the replacement snapshot.
func (s *Store) FinishMembership(ctx context.Context, id, token string, body []byte, keys, removed map[string]string) error {
	return s.CommitMembership(ctx, id, token, body, keys, removed, nil)
}

// CommitMembership persists the optional drain job atomically with the new identities.
func (s *Store) CommitMembership(ctx context.Context, id, token string, body []byte, keys, removed map[string]string, cleanup []byte) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM deployment_pending WHERE token=?", token)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrNotFound
		}
		if len(cleanup) > 0 {
			if _, err = tx.ExecContext(ctx, "INSERT INTO deployment_retirements(token,body) VALUES(?,?)", token, cleanup); err != nil {
				return err
			}
		}
		for node, key := range removed {
			r, e := tx.ExecContext(ctx, "DELETE FROM fleet_nodes WHERE id=? AND public_key=?", node, key)
			if e != nil {
				return e
			}
			count, e := r.RowsAffected()
			if e != nil {
				return e
			}
			if count != 1 {
				return ErrNotFound
			}
		}
		if err := insertGroup(ctx, tx, keys); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO deployments(id,body) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body", id, body)
		return err
	})
}
