package localstore

import (
	"context"
	"database/sql"
	"time"
)

// Call is one persisted call record. Active calls are stored with a nil
// EndedAt and updated on every CLCC transition.
type Call struct {
	ID           string     `json:"id"`
	SimID        *int64     `json:"sim_id,omitempty"`
	SessionID    *int64     `json:"session_id,omitempty"`
	Index        int        `json:"index"`
	Direction    string     `json:"direction"`
	State        string     `json:"state"`
	Number       string     `json:"number,omitempty"`
	StartedAt    time.Time  `json:"started_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
	Missed       bool       `json:"missed"`
	Interrupted  bool       `json:"interrupted,omitempty"`
	Attributable bool       `json:"-"`
}

const callColumns = `id, sim_id, session_id, module_index, direction, state, number_raw,
	started_ms, updated_ms, ended_ms, missed, interrupted, attributable`

func scanCall(row interface{ Scan(...any) error }) (Call, error) {
	var c Call
	var simID, sessionID, ended sql.NullInt64
	var started, updated int64
	var missed, interrupted, attributable int
	if err := row.Scan(&c.ID, &simID, &sessionID, &c.Index, &c.Direction, &c.State, &c.Number,
		&started, &updated, &ended, &missed, &interrupted, &attributable); err != nil {
		return Call{}, err
	}
	if simID.Valid {
		v := simID.Int64
		c.SimID = &v
	}
	if sessionID.Valid {
		v := sessionID.Int64
		c.SessionID = &v
	}
	c.StartedAt = fromMS(started)
	c.UpdatedAt = fromMS(updated)
	c.EndedAt = nullTime(ended)
	c.Missed = missed != 0
	c.Interrupted = interrupted != 0
	c.Attributable = attributable != 0
	return c, nil
}

// UpsertCall writes the current state of a call record.
func (s *Store) UpsertCall(ctx context.Context, c Call) error {
	if c.ID == "" {
		return sql.ErrNoRows
	}
	var ended any
	if c.EndedAt != nil {
		ended = toMS(*c.EndedAt)
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO calls (id, sim_id, session_id, module_index, direction, state, number_raw,
			started_ms, updated_ms, ended_ms, missed, interrupted, attributable)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			sim_id = excluded.sim_id,
			session_id = excluded.session_id,
			module_index = excluded.module_index,
			direction = excluded.direction,
			state = excluded.state,
			number_raw = excluded.number_raw,
			updated_ms = excluded.updated_ms,
			ended_ms = excluded.ended_ms,
			missed = excluded.missed,
			interrupted = excluded.interrupted,
			attributable = excluded.attributable`,
		c.ID, nullableID(c.SimID), nullableID(c.SessionID), c.Index, c.Direction, c.State, c.Number,
		toMS(c.StartedAt), toMS(c.UpdatedAt), ended, boolInt(c.Missed), boolInt(c.Interrupted), boolInt(c.Attributable))
	return err
}

// MarkActiveCallsInterrupted closes calls left active by an unclean backend
// restart instead of dropping them.
func (s *Store) MarkActiveCallsInterrupted(ctx context.Context, at time.Time) (int64, error) {
	if at.IsZero() {
		at = time.Now()
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE calls SET interrupted = 1, state = 'interrupted', ended_ms = COALESCE(ended_ms, ?), updated_ms = ?
		WHERE ended_ms IS NULL AND interrupted = 0`, toMS(at), toMS(at))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ListCalls returns persisted calls newest first.
func (s *Store) ListCalls(ctx context.Context, limit int) ([]Call, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+callColumns+` FROM calls ORDER BY started_ms DESC, rowid DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Call, 0)
	for rows.Next() {
		c, err := scanCall(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ClearCallHistory removes persisted call records. Recording files and their
// metadata are left untouched.
func (s *Store) ClearCallHistory(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM calls`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Recording is metadata for a WAV file under DJOneHub/recordings.
type Recording struct {
	ID         int64     `json:"id"`
	CallID     string    `json:"call_id,omitempty"`
	SimID      *int64    `json:"sim_id,omitempty"`
	FileName   string    `json:"file_name"`
	StartedAt  time.Time `json:"started_at"`
	DurationMS *int64    `json:"duration_ms,omitempty"`
	SizeBytes  *int64    `json:"size_bytes,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

const recordingColumns = `id, call_id, sim_id, file_name, started_ms, duration_ms, size_bytes, created_ms`

func scanRecording(row interface{ Scan(...any) error }) (Recording, error) {
	var r Recording
	var callID sql.NullString
	var simID, duration, size sql.NullInt64
	var started, created int64
	if err := row.Scan(&r.ID, &callID, &simID, &r.FileName, &started, &duration, &size, &created); err != nil {
		return Recording{}, err
	}
	r.CallID = callID.String
	if simID.Valid {
		v := simID.Int64
		r.SimID = &v
	}
	r.StartedAt = fromMS(started)
	if duration.Valid {
		v := duration.Int64
		r.DurationMS = &v
	}
	if size.Valid {
		v := size.Int64
		r.SizeBytes = &v
	}
	r.CreatedAt = fromMS(created)
	return r, nil
}

// UpsertRecording inserts or refreshes a recording's metadata by file name.
func (s *Store) UpsertRecording(ctx context.Context, r Recording) (Recording, error) {
	if r.FileName == "" {
		return Recording{}, sql.ErrNoRows
	}
	now := time.Now()
	if r.CreatedAt.IsZero() {
		r.CreatedAt = now
	}
	if r.StartedAt.IsZero() {
		r.StartedAt = r.CreatedAt
	}
	var duration, size any
	if r.DurationMS != nil {
		duration = *r.DurationMS
	}
	if r.SizeBytes != nil {
		size = *r.SizeBytes
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO recordings (call_id, sim_id, file_name, started_ms, duration_ms, size_bytes, created_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(file_name) DO UPDATE SET
			call_id = COALESCE(excluded.call_id, recordings.call_id),
			sim_id = COALESCE(excluded.sim_id, recordings.sim_id),
			started_ms = CASE WHEN excluded.started_ms > 0 THEN excluded.started_ms ELSE recordings.started_ms END,
			duration_ms = COALESCE(excluded.duration_ms, recordings.duration_ms),
			size_bytes = COALESCE(excluded.size_bytes, recordings.size_bytes)`,
		nullString(r.CallID), nullableID(r.SimID), r.FileName, toMS(r.StartedAt), duration, size, toMS(r.CreatedAt))
	if err != nil {
		return Recording{}, err
	}
	return scanRecording(s.db.QueryRowContext(ctx, `SELECT `+recordingColumns+` FROM recordings WHERE file_name = ?`, r.FileName))
}

// ListRecordings returns all recording metadata newest first.
func (s *Store) ListRecordings(ctx context.Context) ([]Recording, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+recordingColumns+` FROM recordings ORDER BY started_ms DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Recording, 0)
	for rows.Next() {
		r, err := scanRecording(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func nullString(v string) any {
	if v == "" {
		return nil
	}
	return v
}
