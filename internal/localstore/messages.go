package localstore

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Message is one inbound or outbound SMS.
type Message struct {
	ID              string     `json:"id"`
	SimID           *int64     `json:"sim_id,omitempty"`
	SessionID       *int64     `json:"session_id,omitempty"`
	PeerRaw         string     `json:"peer_raw"`
	PeerNormalized  string     `json:"peer_normalized"`
	Direction       string     `json:"direction"`
	Body            string     `json:"body"`
	OccurredAt      time.Time  `json:"occurred_at"`
	StoredAt        time.Time  `json:"stored_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	Code            string     `json:"code,omitempty"`
	Source          string     `json:"source,omitempty"`
	SourceRef       string     `json:"source_ref,omitempty"`
	DedupeKey       string     `json:"-"`
	ClientRequestID string     `json:"client_request_id,omitempty"`
	Status          string     `json:"status"`
	Error           string     `json:"error,omitempty"`
	Segments        int        `json:"segments,omitempty"`
	ReadAt          *time.Time `json:"read_at,omitempty"`
	Attributable    bool       `json:"-"`
}

const messageColumns = `id, sim_id, session_id, peer_raw, peer_normalized, direction, body,
	occurred_ms, stored_ms, updated_ms, code, source, source_ref, dedupe_key, client_request_id,
	status, error, segments, read_ms, attributable`

func scanMessage(row interface{ Scan(...any) error }) (Message, error) {
	var m Message
	var simID, sessionID, readMS sql.NullInt64
	var occurred, stored, updated int64
	var dedupe, clientReq sql.NullString
	var attributable int
	err := row.Scan(
		&m.ID, &simID, &sessionID, &m.PeerRaw, &m.PeerNormalized, &m.Direction, &m.Body,
		&occurred, &stored, &updated, &m.Code, &m.Source, &m.SourceRef, &dedupe, &clientReq,
		&m.Status, &m.Error, &m.Segments, &readMS, &attributable,
	)
	if err != nil {
		return Message{}, err
	}
	if simID.Valid {
		v := simID.Int64
		m.SimID = &v
	}
	if sessionID.Valid {
		v := sessionID.Int64
		m.SessionID = &v
	}
	m.OccurredAt = fromMS(occurred)
	m.StoredAt = fromMS(stored)
	m.UpdatedAt = fromMS(updated)
	m.ReadAt = nullTime(readMS)
	m.DedupeKey = dedupe.String
	m.ClientRequestID = clientReq.String
	m.Attributable = attributable != 0
	return m, nil
}

// PendingSegmentsKey identifies an in-flight concatenated SMS.
type PendingSegmentsKey struct {
	Sender  string
	RefBits int
	Ref     int
}

// IncomingMessageInput is a fully decoded inbound SMS ready to persist.
type IncomingMessageInput struct {
	SimID           *int64
	SessionID       *int64
	PeerRaw         string
	PeerNormalized  string
	Body            string
	Code            string
	Source          string
	SourceRef       string
	DedupeKey       string
	Status          string
	Segments        int
	OccurredAt      time.Time
	Attributable    bool
	ClearPendingKey *PendingSegmentsKey
}

// InsertIncomingMessage persists one inbound message. When the dedupe key was
// locally deleted, the insertion is suppressed (tombstoned) so module residue
// cannot resurrect a deleted message.
func (s *Store) InsertIncomingMessage(ctx context.Context, in IncomingMessageInput) (Message, bool, bool, error) {
	peerNorm := in.PeerNormalized
	if peerNorm == "" {
		peerNorm = NormalizePhone(in.PeerRaw)
	}
	if peerNorm == "" {
		peerNorm = strings.TrimSpace(in.PeerRaw)
	}
	if in.OccurredAt.IsZero() {
		in.OccurredAt = time.Now()
	}
	if in.DedupeKey == "" {
		in.DedupeKey = MessageDedupeKey(in.PeerRaw, in.Body, in.OccurredAt)
	}
	if in.Source == "" {
		in.Source = "module_import"
	}
	if in.Status == "" {
		in.Status = "received"
	}
	now := time.Now()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Message{}, false, false, err
	}
	defer tx.Rollback()

	var tombstoned int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM message_tombstones WHERE dedupe_key = ?`, in.DedupeKey).Scan(&tombstoned); err == nil {
		if err := tx.Commit(); err != nil {
			return Message{}, false, true, err
		}
		return Message{}, false, true, nil
	} else if err != sql.ErrNoRows {
		return Message{}, false, false, err
	}

	id := newID()
	res, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO messages (
			id, sim_id, session_id, peer_raw, peer_normalized, direction, body,
			occurred_ms, stored_ms, updated_ms, code, source, source_ref, dedupe_key,
			client_request_id, status, error, segments, read_ms, attributable
		) VALUES (?, ?, ?, ?, ?, 'incoming', ?, ?, ?, ?, ?, ?, ?, ?, NULL, ?, '', ?, NULL, ?)`,
		id, nullableID(in.SimID), nullableID(in.SessionID), in.PeerRaw, peerNorm, in.Body,
		toMS(in.OccurredAt), toMS(now), toMS(now), in.Code, in.Source, in.SourceRef, in.DedupeKey,
		in.Status, in.Segments, boolInt(in.Attributable),
	)
	if err != nil {
		return Message{}, false, false, fmt.Errorf("insert incoming message: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		// Duplicate poll/read; return the existing row without changing it.
		existing, err := scanMessage(tx.QueryRowContext(ctx, `SELECT `+messageColumns+` FROM messages WHERE dedupe_key = ?`, in.DedupeKey))
		if err != nil {
			return Message{}, false, false, err
		}
		if err := tx.Commit(); err != nil {
			return Message{}, false, false, err
		}
		return existing, false, false, nil
	}
	if in.ClearPendingKey != nil {
		key := in.ClearPendingKey
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM sms_pending_segments WHERE sender = ? AND ref_bits = ? AND ref = ?`,
			key.Sender, key.RefBits, key.Ref); err != nil {
			return Message{}, false, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Message{}, false, false, err
	}
	m, err := s.GetMessage(ctx, id)
	if err != nil {
		return Message{}, false, false, err
	}
	return m, true, false, nil
}

// GetMessage returns one message by ID.
func (s *Store) GetMessage(ctx context.Context, id string) (Message, error) {
	return scanMessage(s.db.QueryRowContext(ctx, `SELECT `+messageColumns+` FROM messages WHERE id = ?`, id))
}

// OutgoingMessageInput describes a local send request. ClientRequestID is the
// idempotency key supplied by the App.
type OutgoingMessageInput struct {
	SimID           *int64
	SessionID       *int64
	PeerRaw         string
	PeerNormalized  string
	Body            string
	Code            string
	ClientRequestID string
	Segments        int
	Attributable    bool
}

// BeginOutgoingMessage records a pending outgoing message before the modem is
// asked to send it. Repeating the same client_request_id returns the existing
// row with existed=true and must not trigger another send.
func (s *Store) BeginOutgoingMessage(ctx context.Context, in OutgoingMessageInput) (Message, bool, error) {
	if strings.TrimSpace(in.ClientRequestID) == "" {
		return Message{}, false, fmt.Errorf("client_request_id is required")
	}
	if existing, err := s.messageByClientRequestID(ctx, in.ClientRequestID); err == nil {
		return existing, true, nil
	} else if err != sql.ErrNoRows {
		return Message{}, false, err
	}
	peerNorm := in.PeerNormalized
	if peerNorm == "" {
		peerNorm = NormalizePhone(in.PeerRaw)
	}
	if peerNorm == "" {
		peerNorm = strings.TrimSpace(in.PeerRaw)
	}
	now := time.Now()
	id := newID()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO messages (
			id, sim_id, session_id, peer_raw, peer_normalized, direction, body,
			occurred_ms, stored_ms, updated_ms, code, source, source_ref, dedupe_key,
			client_request_id, status, error, segments, read_ms, attributable
		) VALUES (?, ?, ?, ?, ?, 'outgoing', ?, ?, ?, ?, ?, 'local_send', '', NULL, ?, 'pending', '', ?, NULL, ?)`,
		id, nullableID(in.SimID), nullableID(in.SessionID), in.PeerRaw, peerNorm, in.Body,
		toMS(now), toMS(now), toMS(now), in.Code, in.ClientRequestID, in.Segments, boolInt(in.Attributable),
	)
	if err != nil {
		// A concurrent request with the same key won the UNIQUE race.
		if existing, lookupErr := s.messageByClientRequestID(ctx, in.ClientRequestID); lookupErr == nil {
			return existing, true, nil
		}
		return Message{}, false, fmt.Errorf("insert outgoing message: %w", err)
	}
	m, err := s.GetMessage(ctx, id)
	return m, false, err
}

func (s *Store) messageByClientRequestID(ctx context.Context, key string) (Message, error) {
	return scanMessage(s.db.QueryRowContext(ctx,
		`SELECT `+messageColumns+` FROM messages WHERE client_request_id = ?`, key))
}

// FinishOutgoingMessage records the final send outcome.
func (s *Store) FinishOutgoingMessage(ctx context.Context, id, status, errText string, segments int) (Message, error) {
	now := time.Now()
	_, err := s.db.ExecContext(ctx, `
		UPDATE messages SET status = ?, error = ?, segments = CASE WHEN ? > 0 THEN ? ELSE segments END, updated_ms = ?
		WHERE id = ?`,
		status, errText, segments, segments, toMS(now), id)
	if err != nil {
		return Message{}, err
	}
	return s.GetMessage(ctx, id)
}

// MarkPendingOutgoingInterrupted marks sends that were in-flight when the
// backend stopped. They are never resent automatically.
func (s *Store) MarkPendingOutgoingInterrupted(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
		UPDATE messages SET status = 'interrupted', error = 'backend restarted before send was confirmed', updated_ms = ?
		WHERE direction = 'outgoing' AND status = 'pending'`, toMS(time.Now()))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ThreadFilter scopes a conversation list.
type ThreadFilter struct {
	SimID      *int64
	UnknownSim bool
	Limit      int
}

// ThreadSummary is one conversation / SIM + peer pair.
type ThreadSummary struct {
	SimID          *int64    `json:"sim_id,omitempty"`
	PeerRaw        string    `json:"peer_raw"`
	PeerNormalized string    `json:"peer_normalized"`
	LastBody       string    `json:"last_body"`
	LastDirection  string    `json:"last_direction"`
	LastOccurredAt time.Time `json:"last_occurred_at"`
	LastMessageID  string    `json:"last_message_id"`
	MessageCount   int       `json:"message_count"`
	UnreadCount    int       `json:"unread_count"`
}

// ListMessageThreads lists conversations, default-SIM + peer separated, newest first.
func (s *Store) ListMessageThreads(ctx context.Context, f ThreadFilter) ([]ThreadSummary, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	where := ""
	args := make([]any, 0, 2)
	if f.SimID != nil {
		where = " WHERE sim_id = ?"
		args = append(args, *f.SimID)
	} else if f.UnknownSim {
		where = " WHERE sim_id IS NULL"
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `
		SELECT sim_id, peer_raw, peer_normalized, body, direction, occurred_ms, id, message_count, unread_count
		FROM (
			SELECT sim_id, peer_raw, peer_normalized, body, direction, occurred_ms, id,
				COUNT(*) OVER (PARTITION BY sim_id, peer_normalized) AS message_count,
				SUM(CASE WHEN direction = 'incoming' AND read_ms IS NULL THEN 1 ELSE 0 END)
					OVER (PARTITION BY sim_id, peer_normalized) AS unread_count,
				ROW_NUMBER() OVER (PARTITION BY sim_id, peer_normalized ORDER BY occurred_ms DESC, rowid DESC) AS rn
			FROM messages`+where+`
		) WHERE rn = 1
		ORDER BY occurred_ms DESC
		LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ThreadSummary, 0)
	for rows.Next() {
		var t ThreadSummary
		var simID sql.NullInt64
		var occurred int64
		if err := rows.Scan(&simID, &t.PeerRaw, &t.PeerNormalized, &t.LastBody, &t.LastDirection,
			&occurred, &t.LastMessageID, &t.MessageCount, &t.UnreadCount); err != nil {
			return nil, err
		}
		if simID.Valid {
			v := simID.Int64
			t.SimID = &v
		}
		t.LastOccurredAt = fromMS(occurred)
		out = append(out, t)
	}
	return out, rows.Err()
}

// ThreadQuery selects one conversation's messages. A nil SimID targets the
// unknown-SIM group; pass UnknownSim to make that intent explicit.
type ThreadQuery struct {
	SimID          *int64
	UnknownSim     bool
	PeerNormalized string
	Before         time.Time
	Limit          int
}

// ThreadMessages returns messages in chronological order plus has_more.
func (s *Store) ThreadMessages(ctx context.Context, q ThreadQuery) ([]Message, bool, error) {
	limit := q.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	where := "peer_normalized = ?"
	args := []any{q.PeerNormalized}
	if q.SimID != nil {
		where += " AND sim_id = ?"
		args = append(args, *q.SimID)
	} else if q.UnknownSim {
		where += " AND sim_id IS NULL"
	} else {
		// A thread without a SIM means unknown SIM; never silently merge SIMs.
		where += " AND sim_id IS NULL"
	}
	if !q.Before.IsZero() {
		where += " AND occurred_ms < ?"
		args = append(args, toMS(q.Before))
	}
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+messageColumns+` FROM messages WHERE `+where+`
		 ORDER BY occurred_ms DESC, rowid DESC LIMIT ?`, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := make([]Message, 0, limit)
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, false, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, hasMore, nil
}

// MessagesChangedAfter returns rows updated after the cursor for incremental
// notification polling. Callers advance the cursor to the newest updated_at.
func (s *Store) MessagesChangedAfter(ctx context.Context, after time.Time, limit int) ([]Message, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+messageColumns+` FROM messages
		WHERE updated_ms > ? ORDER BY updated_ms ASC, rowid ASC LIMIT ?`, toMS(after), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Message, 0)
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MarkThreadRead clears unread state for inbound messages in a thread.
func (s *Store) MarkThreadRead(ctx context.Context, simID *int64, unknownSim bool, peerNormalized string, at time.Time) (int64, error) {
	if at.IsZero() {
		at = time.Now()
	}
	where := "peer_normalized = ? AND direction = 'incoming' AND read_ms IS NULL"
	whereArgs := []any{peerNormalized}
	if simID != nil {
		where += " AND sim_id = ?"
		whereArgs = append(whereArgs, *simID)
	} else if unknownSim {
		where += " AND sim_id IS NULL"
	} else {
		where += " AND sim_id IS NULL"
	}
	args := append([]any{toMS(at), toMS(at)}, whereArgs...)
	res, err := s.db.ExecContext(ctx,
		`UPDATE messages SET read_ms = ?, updated_ms = ? WHERE `+where, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ListInboundMessages supports the legacy /api/sms endpoint.
func (s *Store) ListInboundMessages(ctx context.Context, limit int) ([]Message, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+messageColumns+` FROM messages
		WHERE direction = 'incoming' ORDER BY occurred_ms DESC, rowid DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Message, 0)
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// DeleteMessagesByIDs removes messages locally and records tombstones for
// module-sourced inbound messages so a later poll cannot reimport them.
func (s *Store) DeleteMessagesByIDs(ctx context.Context, ids []string, reason string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := toMS(time.Now())
	var deleted int64
	for _, id := range ids {
		var dedupe sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT dedupe_key FROM messages WHERE id = ?`, id).Scan(&dedupe)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return 0, err
		}
		if dedupe.Valid && dedupe.String != "" {
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO message_tombstones (dedupe_key, deleted_ms, reason) VALUES (?, ?, ?)`,
				dedupe.String, now, reason); err != nil {
				return 0, err
			}
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE id = ?`, id)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		deleted += n
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return deleted, nil
}

// ClearMessageHistory deletes all local messages, or only one SIM's messages
// when SimID is set / UnknownSim is set, and tombstones inbound fingerprints.
func (s *Store) ClearMessageHistory(ctx context.Context, simID *int64, unknownSim bool, reason string) (int64, error) {
	where := ""
	args := make([]any, 0, 1)
	selectSQL := `SELECT dedupe_key FROM messages WHERE dedupe_key IS NOT NULL`
	if simID != nil {
		where = " WHERE sim_id = ?"
		args = append(args, *simID)
		selectSQL = `SELECT dedupe_key FROM messages WHERE dedupe_key IS NOT NULL AND sim_id = ?`
	} else if unknownSim {
		where = " WHERE sim_id IS NULL"
		selectSQL = `SELECT dedupe_key FROM messages WHERE dedupe_key IS NOT NULL AND sim_id IS NULL`
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := toMS(time.Now())
	rows, err := tx.QueryContext(ctx, selectSQL, args...)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			rows.Close()
			return 0, err
		}
		if key != "" {
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO message_tombstones (dedupe_key, deleted_ms, reason) VALUES (?, ?, ?)`,
				key, now, reason); err != nil {
				rows.Close()
				return 0, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	res, err := tx.ExecContext(ctx, `DELETE FROM messages`+where, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

// AddPendingSegment stores one long-SMS fragment. It returns complete=true
// and the concatenated body only when every sequence number 1..total exists.
func (s *Store) AddPendingSegment(ctx context.Context, sender string, refBits, ref, total, seq int, content string, at time.Time) (bool, string, error) {
	if at.IsZero() {
		at = time.Now()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, "", err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO sms_pending_segments (sender, ref_bits, ref, seq, total, content, updated_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(sender, ref_bits, ref, seq) DO UPDATE SET
			total = excluded.total, content = excluded.content, updated_ms = excluded.updated_ms`,
		sender, refBits, ref, seq, total, content, toMS(at)); err != nil {
		return false, "", err
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT seq, total, content FROM sms_pending_segments
		WHERE sender = ? AND ref_bits = ? AND ref = ? ORDER BY seq ASC`, sender, refBits, ref)
	if err != nil {
		return false, "", err
	}
	parts := make(map[int]string)
	seenTotal := 0
	for rows.Next() {
		var partSeq, partTotal int
		var partBody string
		if err := rows.Scan(&partSeq, &partTotal, &partBody); err != nil {
			rows.Close()
			return false, "", err
		}
		seenTotal = partTotal
		parts[partSeq] = partBody
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, "", err
	}
	if total <= 0 {
		total = seenTotal
	}
	if total > 0 && len(parts) >= total {
		var b strings.Builder
		for i := 1; i <= total; i++ {
			part, ok := parts[i]
			if !ok {
				if err := tx.Commit(); err != nil {
					return false, "", err
				}
				return false, "", nil
			}
			b.WriteString(part)
		}
		if err := tx.Commit(); err != nil {
			return false, "", err
		}
		return true, b.String(), nil
	}
	if err := tx.Commit(); err != nil {
		return false, "", err
	}
	return false, "", nil
}

// CleanupPendingSegments drops stale incomplete long-SMS fragments.
func (s *Store) CleanupPendingSegments(ctx context.Context, olderThan time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sms_pending_segments WHERE updated_ms < ?`, toMS(olderThan))
	return err
}

// HasRecentPendingSegments reports whether incomplete long SMS fragments are
// still waiting, which must delay module cleanup.
func (s *Store) HasRecentPendingSegments(ctx context.Context, since time.Time) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM sms_pending_segments WHERE updated_ms >= ? LIMIT 1`, toMS(since)).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// PendingSegmentCount returns the number of stored fragments (diagnostics/tests).
func (s *Store) PendingSegmentCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sms_pending_segments`).Scan(&n)
	return n, err
}

func nullableID(id *int64) any {
	if id == nil {
		return nil
	}
	return *id
}

// ClearPendingSegments drops the fragments of one completed long SMS.
func (s *Store) ClearPendingSegments(ctx context.Context, key PendingSegmentsKey) error {
	_, err := s.db.ExecContext(ctx, `
		DELETE FROM sms_pending_segments WHERE sender = ? AND ref_bits = ? AND ref = ?`,
		key.Sender, key.RefBits, key.Ref)
	return err
}
