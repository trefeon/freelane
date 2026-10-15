package store

import (
	"fmt"
	"strings"
	"sync/atomic"
)

// historyWriteCounting gates the history write-call counter. The unified
// store proves I2 (no disk on the request path) by counting store write
// calls, never by timing: while enabled, every history-table write entry
// point records one call. Disabled by default (zero behavior change).
var (
	historyWriteCounting atomic.Bool
	historyWriteCount    atomic.Uint64
)

// SetHistoryWriteCounting enables the write-call counter (resetting it) or
// disables it. Test-only.
func SetHistoryWriteCounting(on bool) {
	if on {
		historyWriteCount.Store(0)
	}
	historyWriteCounting.Store(on)
}

// HistoryWriteCount reports the history write calls since enabling.
// Test-only.
func HistoryWriteCount() uint64 {
	return historyWriteCount.Load()
}

func noteHistoryWrite() {
	if historyWriteCounting.Load() {
		historyWriteCount.Add(1)
	}
}

// AppendLogs batch-inserts log records in one transaction (the logring spill
// path). Empty input is a no-op.
func (s *Store) AppendLogs(entries []LogEntry) error {
	if len(entries) == 0 {
		return nil
	}
	noteHistoryWrite()
	return s.withWrite(func() error {
		tx, err := s.db.Begin()
		if err != nil {
			return fmt.Errorf("store: logs begin: %w", err)
		}
		stmt, err := tx.Prepare(`INSERT INTO log_entries(ts, level, msg, fields, req_id) VALUES(?, ?, ?, ?, ?)`)
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("store: logs prepare: %w", err)
		}
		defer func() { _ = stmt.Close() }()
		for _, e := range entries {
			if _, err := stmt.Exec(e.TS, e.Level, e.Msg, e.Fields, e.ReqID); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("store: logs insert: %w", err)
			}
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("store: logs commit: %w", err)
		}
		return nil
	})
}

// RecordQuota stores one per-model quota sample.
func (s *Store) RecordQuota(q QuotaSnapshot) error {
	noteHistoryWrite()
	return s.withWrite(func() error {
		_, err := s.db.Exec(
			`INSERT INTO quota_snapshots(ts, token_idx, model, quota_limit, recent_count, reset_at, entitlements)
			 VALUES(?, ?, ?, ?, ?, ?, ?)`,
			q.TS, q.TokenIdx, q.Model, q.Limit, q.Recent, q.ResetAt, q.Entitlements,
		)
		if err != nil {
			return fmt.Errorf("store: quota insert: %w", err)
		}
		return nil
	})
}

// RecordMaturity stores one streak/standing event.
func (s *Store) RecordMaturity(e MaturityEvent) error {
	noteHistoryWrite()
	return s.withWrite(func() error {
		_, err := s.db.Exec(
			`INSERT INTO maturity_events(ts, token_idx, kind, detail) VALUES(?, ?, ?, ?)`,
			e.TS, e.TokenIdx, e.Kind, e.Detail,
		)
		if err != nil {
			return fmt.Errorf("store: maturity insert: %w", err)
		}
		return nil
	})
}

// RecordRequest stores one /v1 inference outcome for the Logs console view.
// INSERT OR REPLACE keeps it idempotent per req_id (a retry re-records the
// same request). An empty req_id skips the write: the PRIMARY KEY cannot
// distinguish pre-attempt refusals, and the ring log still carries them.
// Raw client tokens never reach this table — callers pass the token index
// plus the hashed key identity (ClientKeyHash, "" for bridge/no-key).
func (s *Store) RecordRequest(rec RequestRecord) error {
	if rec.ReqID == "" {
		return nil
	}
	// Opt-in async path (async_log.go): non-blocking enqueue, drops
	// counted on the recorder. Default (nil recorder) is the synchronous
	// write below — green paths never change shape.
	s.asyncMu.Lock()
	a := s.asyncRec
	s.asyncMu.Unlock()
	if a != nil {
		a.Record(rec)
		return nil
	}
	noteHistoryWrite()
	return s.withWrite(func() error {
		if _, err := s.db.Exec(
			`INSERT OR REPLACE INTO request_records(req_id, ts, endpoint, model, token_idx, status, ttfb_ms, error, client_key_hash)
			 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			rec.ReqID, rec.TS, rec.Endpoint, rec.Model, rec.TokenIdx, rec.Status, rec.TTFBms, rec.Err, rec.ClientKeyHash,
		); err != nil {
			return fmt.Errorf("store: request insert: %w", err)
		}
		return nil
	})
}

// AppendRequests batch-inserts request outcomes in one transaction (the
// unified spill path). Rows with an empty req_id are skipped, matching
// RecordRequest; an all-empty batch is a no-op. INSERT OR REPLACE keeps
// each row idempotent per req_id.
func (s *Store) AppendRequests(recs []RequestRecord) error {
	nonEmpty := 0
	for _, rec := range recs {
		if rec.ReqID != "" {
			nonEmpty++
		}
	}
	if nonEmpty == 0 {
		return nil
	}
	noteHistoryWrite()
	return s.withWrite(func() error {
		tx, err := s.db.Begin()
		if err != nil {
			return fmt.Errorf("store: requests begin: %w", err)
		}
		stmt, err := tx.Prepare(`INSERT OR REPLACE INTO request_records(req_id, ts, endpoint, model, token_idx, status, ttfb_ms, error, client_key_hash) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("store: requests prepare: %w", err)
		}
		defer func() { _ = stmt.Close() }()
		for _, rec := range recs {
			if rec.ReqID == "" {
				continue
			}
			if _, err := stmt.Exec(rec.ReqID, rec.TS, rec.Endpoint, rec.Model, rec.TokenIdx, rec.Status, rec.TTFBms, rec.Err, rec.ClientKeyHash); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("store: requests insert: %w", err)
			}
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("store: requests commit: %w", err)
		}
		return nil
	})
}

// AppendQuotas batch-inserts quota samples in one transaction (the unified
// spill path). Empty input is a no-op.
func (s *Store) AppendQuotas(qs []QuotaSnapshot) error {
	if len(qs) == 0 {
		return nil
	}
	noteHistoryWrite()
	return s.withWrite(func() error {
		tx, err := s.db.Begin()
		if err != nil {
			return fmt.Errorf("store: quotas begin: %w", err)
		}
		stmt, err := tx.Prepare(`INSERT INTO quota_snapshots(ts, token_idx, model, quota_limit, recent_count, reset_at, entitlements) VALUES(?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("store: quotas prepare: %w", err)
		}
		defer func() { _ = stmt.Close() }()
		for _, q := range qs {
			if _, err := stmt.Exec(q.TS, q.TokenIdx, q.Model, q.Limit, q.Recent, q.ResetAt, q.Entitlements); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("store: quotas insert: %w", err)
			}
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("store: quotas commit: %w", err)
		}
		return nil
	})
}

// AppendMaturities batch-inserts maturity events in one transaction (the
// unified spill path). Empty input is a no-op.
func (s *Store) AppendMaturities(es []MaturityEvent) error {
	if len(es) == 0 {
		return nil
	}
	noteHistoryWrite()
	return s.withWrite(func() error {
		tx, err := s.db.Begin()
		if err != nil {
			return fmt.Errorf("store: maturities begin: %w", err)
		}
		stmt, err := tx.Prepare(`INSERT INTO maturity_events(ts, token_idx, kind, detail) VALUES(?, ?, ?, ?)`)
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("store: maturities prepare: %w", err)
		}
		defer func() { _ = stmt.Close() }()
		for _, e := range es {
			if _, err := stmt.Exec(e.TS, e.TokenIdx, e.Kind, e.Detail); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("store: maturities insert: %w", err)
			}
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("store: maturities commit: %w", err)
		}
		return nil
	})
}

// QueryRequests returns newest-first request outcomes at/after since
// (0 = all), capped at limit (<=0 defaults to 500).
func (s *Store) QueryRequests(since int64, limit int) ([]RequestRecord, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := s.db.Query(
		`SELECT req_id, ts, endpoint, model, token_idx, status, ttfb_ms, error, client_key_hash
		 FROM request_records WHERE ts >= ? ORDER BY ts DESC, req_id DESC LIMIT ?`,
		since, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("store: query requests: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []RequestRecord{}
	for rows.Next() {
		var rec RequestRecord
		if err := rows.Scan(&rec.ReqID, &rec.TS, &rec.Endpoint, &rec.Model, &rec.TokenIdx, &rec.Status, &rec.TTFBms, &rec.Err, &rec.ClientKeyHash); err != nil {
			return nil, fmt.Errorf("store: scan request: %w", err)
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

const (
	defaultLogLimit = 500
	maxLogLimit     = 5000
)

// QueryLogs returns newest-first rows matching the filter.
func (s *Store) QueryLogs(f LogFilter) ([]LogEntry, error) {
	var where []string
	var args []any
	if f.Since > 0 {
		where = append(where, "ts >= ?")
		args = append(args, f.Since)
	}
	if f.Until > 0 {
		where = append(where, "ts <= ?")
		args = append(args, f.Until)
	}
	if f.Level != "" {
		where = append(where, "level IN (?, ?)")
		args = append(args, strings.ToUpper(f.Level), strings.ToLower(f.Level))
	}
	if f.Contains != "" {
		where = append(where, "(msg LIKE ? ESCAPE '\\' OR fields LIKE ? ESCAPE '\\')")
		like := "%" + escapeLike(f.Contains) + "%"
		args = append(args, like, like)
	}
	if f.ReqID != "" {
		where = append(where, "req_id = ?")
		args = append(args, f.ReqID)
	}
	limit := f.Limit
	if limit <= 0 {
		limit = defaultLogLimit
	}
	if limit > maxLogLimit {
		limit = maxLogLimit
	}
	q := "SELECT id, ts, level, msg, fields, req_id FROM log_entries"
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY ts DESC, id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("store: query logs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []LogEntry{}
	for rows.Next() {
		var e LogEntry
		if err := rows.Scan(&e.ID, &e.TS, &e.Level, &e.Msg, &e.Fields, &e.ReqID); err != nil {
			return nil, fmt.Errorf("store: scan log: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// QuotaHistory returns oldest-first samples for one token+model since the
// given Unix-millis cutoff (0 = all), capped at limit (<=0 defaults to 2000).
func (s *Store) QuotaHistory(tokenIdx int, model string, since int64, limit int) ([]QuotaSnapshot, error) {
	if limit <= 0 {
		limit = 2000
	}
	rows, err := s.db.Query(
		`SELECT id, ts, token_idx, model, quota_limit, recent_count, reset_at, entitlements
		 FROM quota_snapshots WHERE token_idx = ? AND model = ? AND ts >= ?
		 ORDER BY ts ASC, id ASC LIMIT ?`,
		tokenIdx, model, since, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("store: quota history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []QuotaSnapshot{}
	for rows.Next() {
		var q QuotaSnapshot
		if err := rows.Scan(&q.ID, &q.TS, &q.TokenIdx, &q.Model, &q.Limit, &q.Recent, &q.ResetAt, &q.Entitlements); err != nil {
			return nil, fmt.Errorf("store: scan quota: %w", err)
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// LatestQuotaSnapshots returns the latest row per (token_idx, model),
// newest-first, capped at limit (<=0 defaults to 2000). The quota boot seed
// (ADR-0024) loads the live-view baseline from these without replaying full
// history. Latest = highest rowid per group (inserts are append-only, so the
// last write per group is its freshest sample).
func (s *Store) LatestQuotaSnapshots(limit int) ([]QuotaSnapshot, error) {
	if limit <= 0 {
		limit = 2000
	}
	rows, err := s.db.Query(
		`SELECT id, ts, token_idx, model, quota_limit, recent_count, reset_at, entitlements
		 FROM quota_snapshots
		 WHERE id IN (SELECT MAX(id) FROM quota_snapshots GROUP BY token_idx, model)
		 ORDER BY ts DESC, id DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("store: latest quota: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []QuotaSnapshot{}
	for rows.Next() {
		var q QuotaSnapshot
		if err := rows.Scan(&q.ID, &q.TS, &q.TokenIdx, &q.Model, &q.Limit, &q.Recent, &q.ResetAt, &q.Entitlements); err != nil {
			return nil, fmt.Errorf("store: scan quota: %w", err)
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// MaturityHistory returns oldest-first events for one token since the cutoff.
func (s *Store) MaturityHistory(tokenIdx int, since int64, limit int) ([]MaturityEvent, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := s.db.Query(
		`SELECT id, ts, token_idx, kind, detail FROM maturity_events
		 WHERE token_idx = ? AND ts >= ? ORDER BY ts ASC, id ASC LIMIT ?`,
		tokenIdx, since, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("store: maturity history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []MaturityEvent{}
	for rows.Next() {
		var e MaturityEvent
		if err := rows.Scan(&e.ID, &e.TS, &e.TokenIdx, &e.Kind, &e.Detail); err != nil {
			return nil, fmt.Errorf("store: scan maturity: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// escapeLike shields LIKE metacharacters in user filter text.
func escapeLike(s string) string {
	r := strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_")
	return r.Replace(s)
}

// (Retired with the pooled side: the legacy-history carry machinery —
// ImportLegacyHistoryDB/CountLegacyHistoryRows, the two-tier ATTACH/staged
// copy, and the freebuff-named legacy path candidates — had no production
// caller left after cli_serve's carry calls were removed, so it was deleted
// rather than kept as dead weight; docs/decisions/freebuff-removal.md.)
