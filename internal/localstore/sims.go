package localstore

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// SIM is one logical SIM/subscription. ICCID is its stable identity.
type SIM struct {
	ID          int64     `json:"id"`
	ICCID       string    `json:"iccid"`
	IMSI        string    `json:"imsi,omitempty"`
	EID         string    `json:"eid,omitempty"`
	OwnNumber   string    `json:"own_number,omitempty"`
	DisplayName string    `json:"display_name,omitempty"`
	ProfileName string    `json:"profile_name,omitempty"`
	Operator    string    `json:"operator,omitempty"`
	IsESIM      bool      `json:"is_esim"`
	FirstSeen   time.Time `json:"first_seen"`
	LastSeen    time.Time `json:"last_seen"`
}

// SIMIdentity carries the latest identity observation for a SIM.
type SIMIdentity struct {
	ICCID       string
	IMSI        string
	EID         string
	Operator    string
	OwnNumber   string
	ProfileName string
	IsESIM      bool
}

// SIMSession is an observation period for the active SIM. A session may start
// with no confirmed SIM (during boot or an eSIM switch); events recorded in it
// carry session_id and are attributed once the SIM is confirmed.
type SIMSession struct {
	ID          int64      `json:"id"`
	SIMID       *int64     `json:"sim_id,omitempty"`
	StartedAt   time.Time  `json:"started_at"`
	EndedAt     *time.Time `json:"ended_at,omitempty"`
	ConfirmedAt *time.Time `json:"confirmed_at,omitempty"`
	EndReason   string     `json:"end_reason,omitempty"`
}

func scanSIM(row interface{ Scan(...any) error }) (SIM, error) {
	var s SIM
	var first, last int64
	var isESIM int
	err := row.Scan(
		&s.ID, &s.ICCID, &s.IMSI, &s.EID, &s.OwnNumber, &s.DisplayName,
		&s.ProfileName, &s.Operator, &isESIM, &first, &last,
	)
	if err != nil {
		return SIM{}, err
	}
	s.IsESIM = isESIM != 0
	s.FirstSeen = fromMS(first)
	s.LastSeen = fromMS(last)
	return s, nil
}

const simColumns = `id, iccid, imsi, eid, own_number, display_name, profile_name, operator, is_esim, first_seen_ms, last_seen_ms`

// EnsureSIM inserts the SIM if needed and refreshes observed identity fields.
// Field values empty in the observation never erase previously known values.
func (s *Store) EnsureSIM(ctx context.Context, in SIMIdentity) (SIM, error) {
	iccid := NormalizeICCID(in.ICCID)
	if iccid == "" {
		return SIM{}, fmt.Errorf("iccid is required")
	}
	now := toMS(time.Now())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SIM{}, err
	}
	defer tx.Rollback()

	existing, err := scanSIM(tx.QueryRowContext(ctx,
		`SELECT `+simColumns+` FROM sims WHERE iccid = ?`, iccid))
	switch {
	case err == sql.ErrNoRows:
		res, err := tx.ExecContext(ctx, `
			INSERT INTO sims (iccid, imsi, eid, own_number, display_name, profile_name, operator, is_esim, first_seen_ms, last_seen_ms)
			VALUES (?, ?, ?, ?, '', ?, ?, ?, ?, ?)`,
			iccid, strings.TrimSpace(in.IMSI), strings.TrimSpace(in.EID), strings.TrimSpace(in.OwnNumber),
			strings.TrimSpace(in.ProfileName), strings.TrimSpace(in.Operator), boolInt(in.IsESIM), now, now,
		)
		if err != nil {
			return SIM{}, fmt.Errorf("insert sim: %w", err)
		}
		id, _ := res.LastInsertId()
		if err := tx.Commit(); err != nil {
			return SIM{}, err
		}
		return s.GetSIM(ctx, id)
	case err != nil:
		return SIM{}, err
	}

	imsi := existing.IMSI
	if strings.TrimSpace(in.IMSI) != "" {
		imsi = strings.TrimSpace(in.IMSI)
	}
	eid := existing.EID
	if strings.TrimSpace(in.EID) != "" {
		eid = strings.TrimSpace(in.EID)
	}
	own := existing.OwnNumber
	if strings.TrimSpace(in.OwnNumber) != "" {
		own = strings.TrimSpace(in.OwnNumber)
	}
	profile := existing.ProfileName
	if strings.TrimSpace(in.ProfileName) != "" {
		profile = strings.TrimSpace(in.ProfileName)
	}
	operator := existing.Operator
	if strings.TrimSpace(in.Operator) != "" {
		operator = strings.TrimSpace(in.Operator)
	}
	isESIM := existing.IsESIM || in.IsESIM
	if _, err := tx.ExecContext(ctx, `
		UPDATE sims SET imsi = ?, eid = ?, own_number = ?, profile_name = ?, operator = ?, is_esim = ?, last_seen_ms = ?
		WHERE id = ?`,
		imsi, eid, own, profile, operator, boolInt(isESIM), now, existing.ID,
	); err != nil {
		return SIM{}, fmt.Errorf("update sim: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return SIM{}, err
	}
	return s.GetSIM(ctx, existing.ID)
}

func (s *Store) GetSIM(ctx context.Context, id int64) (SIM, error) {
	sim, err := scanSIM(s.db.QueryRowContext(ctx, `SELECT `+simColumns+` FROM sims WHERE id = ?`, id))
	if err != nil {
		return SIM{}, err
	}
	return sim, nil
}

func (s *Store) ListSIMs(ctx context.Context) ([]SIM, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+simColumns+` FROM sims ORDER BY last_seen_ms DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SIM, 0)
	for rows.Next() {
		sim, err := scanSIM(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sim)
	}
	return out, rows.Err()
}

func (s *Store) SetSIMDisplayName(ctx context.Context, simID int64, name string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sims SET display_name = ? WHERE id = ?`,
		strings.TrimSpace(name), simID)
	return err
}

func (s *Store) SetSIMOwnNumber(ctx context.Context, simID int64, number string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sims SET own_number = ? WHERE id = ?`,
		strings.TrimSpace(number), simID)
	return err
}

func scanSession(row interface{ Scan(...any) error }) (SIMSession, error) {
	var out SIMSession
	var simID, ended, confirmed sql.NullInt64
	var started int64
	err := row.Scan(&out.ID, &simID, &started, &ended, &confirmed, &out.EndReason)
	if err != nil {
		return SIMSession{}, err
	}
	if simID.Valid {
		v := simID.Int64
		out.SIMID = &v
	}
	out.StartedAt = fromMS(started)
	out.EndedAt = nullTime(ended)
	out.ConfirmedAt = nullTime(confirmed)
	return out, nil
}

const sessionColumns = `id, sim_id, started_ms, ended_ms, confirmed_ms, end_reason`

// StartSession opens an observation session. When simID is non-nil the
// session is immediately confirmed for that SIM and any flagged events are
// attributed to it.
func (s *Store) StartSession(ctx context.Context, simID *int64, started time.Time) (SIMSession, error) {
	if started.IsZero() {
		started = time.Now()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SIMSession{}, err
	}
	defer tx.Rollback()
	var simArg any
	var confirmed any
	if simID != nil {
		simArg = *simID
		confirmed = toMS(started)
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO sim_sessions (sim_id, started_ms, confirmed_ms) VALUES (?, ?, ?)`,
		simArg, toMS(started), confirmed)
	if err != nil {
		return SIMSession{}, fmt.Errorf("start sim session: %w", err)
	}
	id, _ := res.LastInsertId()
	if simID != nil {
		if _, err := tx.ExecContext(ctx, `
			UPDATE messages SET sim_id = ? WHERE session_id = ? AND sim_id IS NULL AND attributable = 1`,
			*simID, id); err != nil {
			return SIMSession{}, err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE calls SET sim_id = ? WHERE session_id = ? AND sim_id IS NULL AND attributable = 1`,
			*simID, id); err != nil {
			return SIMSession{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return SIMSession{}, err
	}
	return scanSession(s.db.QueryRowContext(ctx, `SELECT `+sessionColumns+` FROM sim_sessions WHERE id = ?`, id))
}

func (s *Store) EndSession(ctx context.Context, sessionID int64, ended time.Time, reason string) error {
	if ended.IsZero() {
		ended = time.Now()
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE sim_sessions SET ended_ms = ?, end_reason = ? WHERE id = ? AND ended_ms IS NULL`,
		toMS(ended), strings.TrimSpace(reason), sessionID)
	return err
}

// ConfirmSession records the SIM actually observed during a session and
// backfills only events marked attributable (not known older module residue).
func (s *Store) ConfirmSession(ctx context.Context, sessionID, simID int64, at time.Time) error {
	if at.IsZero() {
		at = time.Now()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		UPDATE sim_sessions SET sim_id = ?, confirmed_ms = COALESCE(confirmed_ms, ?) WHERE id = ?`,
		simID, toMS(at), sessionID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE messages SET sim_id = ? WHERE session_id = ? AND sim_id IS NULL AND attributable = 1`,
		simID, sessionID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE calls SET sim_id = ? WHERE session_id = ? AND sim_id IS NULL AND attributable = 1`,
		simID, sessionID); err != nil {
		return err
	}
	return tx.Commit()
}

// LatestOpenSession returns the newest session that has not ended.
func (s *Store) LatestOpenSession(ctx context.Context) (SIMSession, bool, error) {
	sess, err := scanSession(s.db.QueryRowContext(ctx,
		`SELECT `+sessionColumns+` FROM sim_sessions WHERE ended_ms IS NULL ORDER BY id DESC LIMIT 1`))
	if err == sql.ErrNoRows {
		return SIMSession{}, false, nil
	}
	if err != nil {
		return SIMSession{}, false, err
	}
	return sess, true, nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
