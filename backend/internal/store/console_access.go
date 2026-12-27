package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"time"
)

// ConsoleSession uses an opaque reference, never a stored cookie digest.
type ConsoleSession struct {
	ID      string `json:"id"`
	Source  string `json:"source"`
	Created int64  `json:"created"`
	Expires int64  `json:"expires"`
	Current bool   `json:"current"`
}

func sessionRef(hash []byte) string {
	b := sha256.Sum256(append([]byte("marmot/session-ref/"), hash...))
	return hex.EncodeToString(b[:])
}

// ConsoleSessions lists active panel sessions without exposing session tokens.
func (s *Store) ConsoleSessions(ctx context.Context, admin string, current []byte, revoke string) ([]ConsoleSession, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT token_hash,source_ip,created_at,expires_at FROM auth_sessions WHERE admin_id=? AND expires_at>? ORDER BY created_at DESC", admin, ms(s.now()))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []ConsoleSession{}
	var remove []byte
	for rows.Next() {
		var hash []byte
		var v ConsoleSession
		if err := rows.Scan(&hash, &v.Source, &v.Created, &v.Expires); err != nil {
			return nil, err
		}
		v.ID = sessionRef(hash)
		v.Current = v.ID == sessionRef(current)
		if !v.Current && v.ID == revoke {
			remove = hash
		}
		list = append(list, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if revoke != "" {
		if remove == nil {
			return nil, ErrNotFound
		}
		return nil, s.DeleteSession(ctx, remove)
	}
	return list, nil
}

// Grant stores only a digest of a high-entropy secret. No URL or client config is persisted.
type Grant struct {
	ID      string `json:"id"`
	Owner   string `json:"-"`
	Name    string `json:"name"`
	Scope   string `json:"scope"`
	Unit    string `json:"-"`
	Host    string `json:"-"`
	Created int64  `json:"created"`
	Expires int64  `json:"expires"`
	First   int64  `json:"first"`
	Days    int    `json:"days"`
	Enabled bool   `json:"enabled"`
}

// EnableConsole prepares storage for the console extension.
func (s *Store) EnableConsole(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS console_grants(
 id TEXT PRIMARY KEY, owner TEXT NOT NULL REFERENCES admins(id) ON DELETE CASCADE,
 name TEXT NOT NULL, scope TEXT NOT NULL, unit TEXT NOT NULL, host TEXT NOT NULL,
 created INTEGER NOT NULL,expires INTEGER NOT NULL,first_use INTEGER NOT NULL,
 days INTEGER NOT NULL,enabled INTEGER NOT NULL,digest BLOB NOT NULL UNIQUE)`)
	return err
}

const columnsGrant = "id,owner,name,scope,unit,host,created,expires,first_use,days,enabled"

func scanGrant(row interface{ Scan(...any) error }) (Grant, error) {
	var g Grant
	err := row.Scan(&g.ID, &g.Owner, &g.Name, &g.Scope, &g.Unit, &g.Host, &g.Created, &g.Expires, &g.First, &g.Days, &g.Enabled)
	return g, err
}

// Grants lists read-only grants without their secrets.
func (s *Store) Grants(ctx context.Context) ([]Grant, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+columnsGrant+" FROM console_grants ORDER BY created DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Grant{}
	for rows.Next() {
		g, err := scanGrant(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, g)
	}
	return list, rows.Err()
}

// AddGrant stores a read-only grant.
func (s *Store) AddGrant(ctx context.Context, g Grant, digest []byte) error {
	_, err := s.db.ExecContext(ctx, "INSERT INTO console_grants ("+columnsGrant+",digest) VALUES (?,?,?,?,?,?,?,?,0,?,1,?)", g.ID, g.Owner, g.Name, g.Scope, g.Unit, g.Host, g.Created, g.Expires, g.Days, digest)
	return err
}

// EditGrant updates an existing grant.
func (s *Store) EditGrant(ctx context.Context, id, op string, digest []byte) error {
	var result sql.Result
	var err error
	switch op {
	case "rotate":
		result, err = s.db.ExecContext(ctx, "UPDATE console_grants SET digest=? WHERE id=? AND scope IN ('status','traffic','tunnels')", digest, id)
	case "enable", "disable":
		result, err = s.db.ExecContext(ctx, "UPDATE console_grants SET enabled=? WHERE id=? AND scope IN ('status','traffic','tunnels')", op == "enable", id)
	case "revoke":
		result, err = s.db.ExecContext(ctx, "DELETE FROM console_grants WHERE id=?", id)
	default:
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotFound
	}
	return nil
}

// UseGrant checks a grant and records its use.
func (s *Store) UseGrant(ctx context.Context, digest []byte, scope string) (Grant, error) {
	now := ms(s.now())
	return scanGrant(s.db.QueryRowContext(ctx, `UPDATE console_grants SET first_use=CASE WHEN first_use=0 THEN ? ELSE first_use END
 WHERE digest=? AND scope=? AND enabled=1 AND expires>? AND (days=0 OR first_use=0 OR first_use+days*?>?)
 RETURNING `+columnsGrant, now, digest, scope, now, (24 * time.Hour).Milliseconds(), now))
}
