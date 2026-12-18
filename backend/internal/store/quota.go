package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
)

// QuotaCredit returns the durable admission watermark for each billing scope.
func (s *Store) QuotaCredit(ctx context.Context) (map[string]uint64, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT scope,upper_bytes FROM quota_credit")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]uint64)
	for rows.Next() {
		var scope, raw string
		if err := rows.Scan(&scope, &raw); err != nil {
			return nil, err
		}
		value, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return nil, err
		}
		out[scope] = value
	}
	return out, rows.Err()
}

// AdvanceQuotaCredit refuses a stale writer, including a late shutdown.
func (s *Store) AdvanceQuotaCredit(ctx context.Context, scope string, previous, next uint64) error {
	old, v := strconv.FormatUint(previous, 10), strconv.FormatUint(next, 10)
	var result sql.Result
	var err error
	if previous == 0 {
		result, err = s.db.ExecContext(ctx, `INSERT INTO quota_credit(scope,upper_bytes) VALUES(?,?)
 ON CONFLICT(scope) DO UPDATE SET upper_bytes=excluded.upper_bytes WHERE quota_credit.upper_bytes='0'`, scope, v)
	} else {
		result, err = s.db.ExecContext(ctx, `UPDATE quota_credit SET upper_bytes=? WHERE scope=? AND upper_bytes=?`, v, scope, old)
	}
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("quota credit changed by another writer")
	}
	return nil
}
