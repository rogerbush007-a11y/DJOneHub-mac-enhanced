// Package localstore is the single local SQLite store for DJOneHub.
//
// The Go backend is the only writer. Swift clients read and mutate data
// through the loopback HTTP API. Every stored value stays on this Mac.
package localstore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const schemaVersion = 1

// Store wraps the local SQLite database.
type Store struct {
	db   *sql.DB
	path string
}

// Open creates or opens the database at path. An empty path opens an isolated
// in-memory database (used by demo mode and tests).
func Open(path string) (*Store, error) {
	dsn := "file::memory:?cache=shared"
	separator := "&"
	if path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("create data directory: %w", err)
		}
		dsn = "file:" + path
		separator = "?"
	}
	dsn += separator + "_pragma=busy_timeout(5000)"
	if path != "" {
		dsn += "&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	}
	dsn += "&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open local database: %w", err)
	}
	// A single connection serializes writers and avoids SQLITE_BUSY storms
	// between the SMS/call pollers and HTTP handlers. SQLite has one writer
	// anyway; transactions are intentionally short.
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping local database: %w", err)
	}
	s := &Store{db: db, path: path}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	if path != "" {
		_ = os.Chmod(path, 0o600)
	}
	return s, nil
}

// DefaultPath mirrors os.UserConfigDir()/DJOneHub/djonehub.db, which resolves
// to ~/Library/Application Support/DJOneHub/djonehub.db on macOS.
func DefaultPath() (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate user config directory: %w", err)
	}
	return filepath.Join(configDir, "DJOneHub", "djonehub.db"), nil
}

func (s *Store) Path() string { return s.path }

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) migrate(ctx context.Context) error {
	var version int
	if err := s.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if version > schemaVersion {
		return fmt.Errorf("local database schema version %d is newer than supported %d", version, schemaVersion)
	}
	if version < 1 {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, schemaV1); err != nil {
			tx.Rollback()
			return fmt.Errorf("apply schema v1: %w", err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

const schemaV1 = `
CREATE TABLE meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE sims (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	iccid TEXT NOT NULL UNIQUE,
	imsi TEXT NOT NULL DEFAULT '',
	eid TEXT NOT NULL DEFAULT '',
	own_number TEXT NOT NULL DEFAULT '',
	display_name TEXT NOT NULL DEFAULT '',
	profile_name TEXT NOT NULL DEFAULT '',
	operator TEXT NOT NULL DEFAULT '',
	is_esim INTEGER NOT NULL DEFAULT 0,
	first_seen_ms INTEGER NOT NULL,
	last_seen_ms INTEGER NOT NULL
);

CREATE TABLE sim_sessions (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	sim_id INTEGER NULL REFERENCES sims(id),
	started_ms INTEGER NOT NULL,
	ended_ms INTEGER NULL,
	confirmed_ms INTEGER NULL,
	end_reason TEXT NOT NULL DEFAULT ''
);

CREATE TABLE messages (
	id TEXT PRIMARY KEY,
	sim_id INTEGER NULL REFERENCES sims(id),
	session_id INTEGER NULL REFERENCES sim_sessions(id),
	peer_raw TEXT NOT NULL DEFAULT '',
	peer_normalized TEXT NOT NULL DEFAULT '',
	direction TEXT NOT NULL CHECK(direction IN ('incoming','outgoing')),
	body TEXT NOT NULL,
	occurred_ms INTEGER NOT NULL,
	stored_ms INTEGER NOT NULL,
	updated_ms INTEGER NOT NULL,
	code TEXT NOT NULL DEFAULT '',
	source TEXT NOT NULL DEFAULT '',
	source_ref TEXT NOT NULL DEFAULT '',
	dedupe_key TEXT NULL UNIQUE,
	client_request_id TEXT NULL UNIQUE,
	status TEXT NOT NULL DEFAULT 'received',
	error TEXT NOT NULL DEFAULT '',
	segments INTEGER NOT NULL DEFAULT 0,
	read_ms INTEGER NULL,
	attributable INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX idx_messages_thread ON messages(sim_id, peer_normalized, occurred_ms DESC);
CREATE INDEX idx_messages_occurred ON messages(occurred_ms DESC);
CREATE INDEX idx_messages_updated ON messages(updated_ms);
CREATE INDEX idx_messages_session ON messages(session_id);

CREATE TABLE message_tombstones (
	dedupe_key TEXT PRIMARY KEY,
	deleted_ms INTEGER NOT NULL,
	reason TEXT NOT NULL DEFAULT ''
);

CREATE TABLE sms_pending_segments (
	sender TEXT NOT NULL,
	ref_bits INTEGER NOT NULL,
	ref INTEGER NOT NULL,
	seq INTEGER NOT NULL,
	total INTEGER NOT NULL,
	content TEXT NOT NULL,
	updated_ms INTEGER NOT NULL,
	PRIMARY KEY(sender, ref_bits, ref, seq)
);

CREATE TABLE calls (
	id TEXT PRIMARY KEY,
	sim_id INTEGER NULL REFERENCES sims(id),
	session_id INTEGER NULL REFERENCES sim_sessions(id),
	module_index INTEGER NOT NULL DEFAULT 0,
	direction TEXT NOT NULL DEFAULT '',
	state TEXT NOT NULL DEFAULT '',
	number_raw TEXT NOT NULL DEFAULT '',
	number_normalized TEXT NOT NULL DEFAULT '',
	started_ms INTEGER NOT NULL,
	updated_ms INTEGER NOT NULL,
	ended_ms INTEGER NULL,
	missed INTEGER NOT NULL DEFAULT 0,
	interrupted INTEGER NOT NULL DEFAULT 0,
	attributable INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX idx_calls_started ON calls(started_ms DESC);
CREATE INDEX idx_calls_session ON calls(session_id);

CREATE TABLE recordings (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	call_id TEXT NULL,
	sim_id INTEGER NULL,
	file_name TEXT NOT NULL UNIQUE,
	started_ms INTEGER NOT NULL DEFAULT 0,
	duration_ms INTEGER NULL,
	size_bytes INTEGER NULL,
	created_ms INTEGER NOT NULL
);

CREATE TABLE contacts (
	id TEXT PRIMARY KEY,
	display_name TEXT NOT NULL DEFAULT '',
	given_name TEXT NOT NULL DEFAULT '',
	family_name TEXT NOT NULL DEFAULT '',
	organization TEXT NOT NULL DEFAULT '',
	note TEXT NOT NULL DEFAULT '',
	photo_blob BLOB NULL,
	created_ms INTEGER NOT NULL,
	updated_ms INTEGER NOT NULL,
	deleted_ms INTEGER NULL
);

CREATE TABLE contact_phones (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	contact_id TEXT NOT NULL REFERENCES contacts(id) ON DELETE CASCADE,
	raw_number TEXT NOT NULL,
	normalized_number TEXT NOT NULL,
	label TEXT NOT NULL DEFAULT '',
	is_primary INTEGER NOT NULL DEFAULT 0,
	source TEXT NOT NULL DEFAULT 'manual'
);
CREATE INDEX idx_contact_phones_normalized ON contact_phones(normalized_number);
CREATE INDEX idx_contact_phones_contact ON contact_phones(contact_id);

CREATE TABLE contact_emails (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	contact_id TEXT NOT NULL REFERENCES contacts(id) ON DELETE CASCADE,
	email TEXT NOT NULL,
	label TEXT NOT NULL DEFAULT '',
	source TEXT NOT NULL DEFAULT 'manual'
);

CREATE TABLE contact_sources (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	contact_id TEXT NOT NULL REFERENCES contacts(id) ON DELETE CASCADE,
	source TEXT NOT NULL,
	external_key TEXT NOT NULL,
	source_sim_id INTEGER NULL,
	storage TEXT NOT NULL DEFAULT '',
	raw_name TEXT NOT NULL DEFAULT '',
	raw_number TEXT NOT NULL DEFAULT '',
	active INTEGER NOT NULL DEFAULT 1,
	updated_ms INTEGER NOT NULL,
	UNIQUE(source, external_key)
);
CREATE INDEX idx_contact_sources_contact ON contact_sources(contact_id);

CREATE TABLE sim_phonebook_entries (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	owner_key TEXT NOT NULL,
	sim_id INTEGER NULL,
	storage TEXT NOT NULL,
	entry_index INTEGER NOT NULL,
	name TEXT NOT NULL DEFAULT '',
	number TEXT NOT NULL DEFAULT '',
	raw_text TEXT NOT NULL DEFAULT '',
	imported_ms INTEGER NOT NULL,
	UNIQUE(owner_key, storage, entry_index)
);
`

func toMS(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UTC().UnixMilli()
}

func fromMS(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

func nullTime(ms sql.NullInt64) *time.Time {
	if !ms.Valid || ms.Int64 == 0 {
		return nil
	}
	t := time.UnixMilli(ms.Int64).UTC()
	return &t
}

func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// NormalizePhone strips formatting and removes a mainland-China +86 / 86
// country prefix, matching the pre-existing Swift contact matcher so both
// sides resolve the same number to the same thread and contact.
func NormalizePhone(phone string) string {
	var b strings.Builder
	for _, r := range phone {
		if (r >= '0' && r <= '9') || r == '+' {
			b.WriteRune(r)
		}
	}
	value := b.String()
	if strings.HasPrefix(value, "+86") {
		value = value[3:]
	} else if strings.HasPrefix(value, "86") && len(value) > 11 {
		value = value[2:]
	}
	return value
}

// NormalizeICCID strips whitespace and upper-cases the ICCID. It intentionally
// keeps the value as text so leading zeroes survive.
func NormalizeICCID(raw string) string {
	return strings.ToUpper(strings.TrimSpace(raw))
}

// MessageDedupeKey builds the stable fingerprint used to collapse repeated
// module reads, duplicate SM/ME copies and backend restarts into one message.
func MessageDedupeKey(peer, body string, ts time.Time) string {
	normalized := NormalizePhone(peer)
	if normalized == "" {
		normalized = strings.TrimSpace(peer)
	}
	sum := sha256.Sum256([]byte(normalized + "\x00" + body + "\x00" + ts.UTC().Truncate(time.Second).Format(time.RFC3339)))
	return hex.EncodeToString(sum[:])
}

func IsNotFound(err error) bool {
	return errors.Is(err, sql.ErrNoRows)
}

// GetMeta reads a persisted setting.
func (s *Store) GetMeta(ctx context.Context, key string) (string, bool, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

// SetMeta writes a persisted setting.
func (s *Store) SetMeta(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO meta (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// CloseOpenSessions closes sessions left open by an unclean backend stop.
func (s *Store) CloseOpenSessions(ctx context.Context, at time.Time, reason string) (int64, error) {
	if at.IsZero() {
		at = time.Now()
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE sim_sessions SET ended_ms = ?, end_reason = ? WHERE ended_ms IS NULL`, toMS(at), reason)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// CountMessages returns the total number of persisted messages.
func (s *Store) CountMessages(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages`).Scan(&n)
	return n, err
}
