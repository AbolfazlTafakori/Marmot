package store

import (
	"context"
	"fmt"
	"time"
)

// AuditEntry records who changed what.
type AuditEntry struct {
	ID       int64
	At       time.Time
	Admin    string // username, or "-" for an unknown user (failed login)
	Action   string // e.g. peer.delete, config.update, login.fail
	Target   string
	SourceIP string
}

// Retention of the audit log: a row goes when either its age or the number of
// newer rows of its class reaches the limit. Failed logins, which anyone who
// reaches the login page can write, are a class of their own.
const (
	AuditKeepRows         = 50000
	AuditKeepFailedLogins = 10000
	AuditKeepAge          = 180 * 24 * time.Hour

	auditPruneBatch = 5000
)

// AuditRetention bounds the audit log.
type AuditRetention struct {
	Rows         int // newest entries kept, failed logins apart
	FailedLogins int // newest failed logins kept
	Age          time.Duration
	Batch        int // rows one statement may delete
}

// DefaultAuditRetention is what the panel applies.
func DefaultAuditRetention() AuditRetention {
	return AuditRetention{Rows: AuditKeepRows, FailedLogins: AuditKeepFailedLogins, Age: AuditKeepAge, Batch: auditPruneBatch}
}

// PruneAudit applies r. It deletes in batches, each its own transaction, so
// that requests get the database between them, and stops when ctx ends.
func (s *Store) PruneAudit(ctx context.Context, r AuditRetention) error {
	if r.Batch < 1 {
		return fmt.Errorf("store: audit prune batch %d", r.Batch)
	}
	if err := s.deleteBatches(ctx, r.Batch, `DELETE FROM audit WHERE id IN (SELECT id FROM audit WHERE at < ? ORDER BY id LIMIT ?)`,
		ms(s.now().Add(-r.Age))); err != nil {
		return err
	}
	// Failed logins first: a flood of them then does not slow the other count.
	// With no more than the limit the subquery is NULL and matches no row.
	if err := s.deleteBatches(ctx, r.Batch, `DELETE FROM audit WHERE id IN (SELECT id FROM audit WHERE action = 'login.fail'
		AND id <= (SELECT id FROM audit WHERE action = 'login.fail' ORDER BY id DESC LIMIT 1 OFFSET ?) ORDER BY id LIMIT ?)`,
		r.FailedLogins); err != nil {
		return err
	}
	return s.deleteBatches(ctx, r.Batch, `DELETE FROM audit WHERE id IN (SELECT id FROM audit WHERE action <> 'login.fail'
		AND id <= (SELECT id FROM audit WHERE action <> 'login.fail' ORDER BY id DESC LIMIT 1 OFFSET ?) ORDER BY id LIMIT ?)`,
		r.Rows)
}

// deleteBatches runs query, whose last parameter is the batch size, until a
// batch comes back short.
func (s *Store) deleteBatches(ctx context.Context, batch int, query string, bound any) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		res, err := s.db.ExecContext(ctx, query, bound, batch)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n < int64(batch) {
			return err
		}
	}
}

// AddAudit appends an entry; At defaults to now.
func (s *Store) AddAudit(ctx context.Context, e AuditEntry) error {
	if e.At.IsZero() {
		e.At = s.now()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO audit (at, admin, action, target, source_ip) VALUES (?, ?, ?, ?, ?)`,
		ms(e.At), e.Admin, e.Action, e.Target, e.SourceIP)
	return err
}

// ListAudit returns up to limit entries, newest first, older than cursor
// (0 = from the newest). next is the cursor for the following page, or 0
// when there are no more.
func (s *Store) ListAudit(ctx context.Context, cursor int64, limit int) (entries []AuditEntry, next int64, err error) {
	q := `SELECT id, at, admin, action, target, source_ip FROM audit`
	args := []any{}
	if cursor > 0 {
		q += ` WHERE id < ?`
		args = append(args, cursor)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var e AuditEntry
		var at int64
		if err := rows.Scan(&e.ID, &at, &e.Admin, &e.Action, &e.Target, &e.SourceIP); err != nil {
			return nil, 0, err
		}
		e.At = fromMs(at)
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(entries) > limit {
		entries = entries[:limit]
		next = entries[limit-1].ID
	}
	return entries, next, nil
}
