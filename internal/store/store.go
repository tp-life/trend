// Package store is the sole database access layer. It uses pgx directly and
// keeps SQL out of HTTP and processing packages. Methods return domain types
// and never expose pool internals.
package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("not found")

// ErrConflict signals an operation rejected by a state constraint.
var ErrConflict = errors.New("conflict")

// Store provides all persistence operations.
type Store struct {
	pool *pgxpool.Pool
}

// New wraps a pgx pool.
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Pool exposes the pool only for health checks and migrations.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// Ping verifies database connectivity.
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// Close releases the pool.
func (s *Store) Close() { s.pool.Close() }

func isNoRows(err error) bool {
	return errors.Is(err, pgx.ErrNoRows)
}

func encodeCursor(parts ...string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strings.Join(parts, "|")))
}

func decodeCursor(v string) ([]string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(v)
	if err != nil {
		return nil, fmt.Errorf("invalid cursor")
	}
	return strings.Split(string(raw), "|"), nil
}

func jsonStrings(raw []byte) []string {
	if len(raw) == 0 {
		return []string{}
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

func mergeKeywords(a, b []string) []string {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, k := range list {
			k = strings.TrimSpace(k)
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, k)
		}
	}
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

func jsonBytes(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// Audit appends an audit log entry. It must be called for manual corrections.
func (s *Store) Audit(ctx context.Context, actor, action, targetType, targetID, reason string, details any) error {
	if actor == "" {
		actor = "system"
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO audit_logs(actor, action, target_type, target_id, reason, details)
		VALUES($1,$2,$3,$4,NULLIF($5,''),$6)`,
		actor, action, targetType, targetID, reason, jsonBytes(details))
	return err
}

// ListAudit returns recent audit records for an optional target.
func (s *Store) ListAudit(ctx context.Context, targetType, targetID string, limit int) ([]map[string]any, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, actor, action, target_type, target_id, reason, details, created_at
		FROM audit_logs
		WHERE ($1 = '' OR target_type = $1) AND ($2 = '' OR target_id = $2)
		ORDER BY created_at DESC LIMIT $3`, targetType, targetID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var id int64
		var actor, action, tt, tid string
		var reason *string
		var details []byte
		var at time.Time
		if err := rows.Scan(&id, &actor, &action, &tt, &tid, &reason, &details, &at); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"id": id, "actor": actor, "action": action, "target_type": tt,
			"target_id": tid, "reason": reason, "details": json.RawMessage(details), "created_at": at,
		})
	}
	return out, rows.Err()
}

func (s *Store) withTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
