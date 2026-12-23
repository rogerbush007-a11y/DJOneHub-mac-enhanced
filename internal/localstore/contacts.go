package localstore

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Contact is one entry in DJOneHub's local address book.
type Contact struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	GivenName    string    `json:"given_name,omitempty"`
	FamilyName   string    `json:"family_name,omitempty"`
	Organization string    `json:"organization,omitempty"`
	Note         string    `json:"note,omitempty"`
	Phones       []string  `json:"phones"`
	Emails       []string  `json:"emails"`
	PhotoData    []byte    `json:"photo_data,omitempty"`
	Sources      []string  `json:"sources,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// ContactInput is used for manual create/update.
type ContactInput struct {
	Name         string   `json:"name"`
	GivenName    string   `json:"given_name,omitempty"`
	FamilyName   string   `json:"family_name,omitempty"`
	Organization string   `json:"organization,omitempty"`
	Note         string   `json:"note,omitempty"`
	Phones       []string `json:"phones"`
	Emails       []string `json:"emails"`
	PhotoData    []byte   `json:"photo_data,omitempty"`
}

// SystemContact is a snapshot entry read from macOS Contacts by the App.
type SystemContact struct {
	Identifier   string               `json:"identifier"`
	Name         string               `json:"name"`
	GivenName    string               `json:"given_name,omitempty"`
	FamilyName   string               `json:"family_name,omitempty"`
	Organization string               `json:"organization,omitempty"`
	Note         string               `json:"note,omitempty"`
	Phones       []SystemContactPhone `json:"phones"`
	Emails       []SystemContactEmail `json:"emails,omitempty"`
	PhotoData    []byte               `json:"photo_data,omitempty"`
}

type SystemContactPhone struct {
	Number string `json:"number"`
	Label  string `json:"label,omitempty"`
}

type SystemContactEmail struct {
	Email string `json:"email"`
	Label string `json:"label,omitempty"`
}

// SyncResult summarizes one system-address-book snapshot sync.
type SyncResult struct {
	Added       int `json:"added"`
	Updated     int `json:"updated"`
	Deactivated int `json:"deactivated"`
	Deleted     int `json:"deleted"`
}

const contactColumns = `id, display_name, given_name, family_name, organization, note, photo_blob, updated_ms`

func scanContact(row interface{ Scan(...any) error }) (Contact, error) {
	var c Contact
	var updated int64
	if err := row.Scan(&c.ID, &c.Name, &c.GivenName, &c.FamilyName, &c.Organization, &c.Note, &c.PhotoData, &updated); err != nil {
		return Contact{}, err
	}
	c.Phones = []string{}
	c.Emails = []string{}
	c.UpdatedAt = fromMS(updated)
	return c, nil
}

// ListContacts returns local contacts, optionally filtered by name,
// organization, or phone query.
func (s *Store) ListContacts(ctx context.Context, query string, limit int) ([]Contact, error) {
	if limit <= 0 || limit > 5000 {
		limit = 2000
	}
	query = strings.TrimSpace(query)
	args := make([]any, 0, 6)
	sqlText := `SELECT ` + contactColumns + ` FROM contacts WHERE deleted_ms IS NULL`
	if query != "" {
		like := "%" + query + "%"
		norm := NormalizePhone(query)
		if norm == "" {
			norm = query
		}
		sqlText += ` AND (display_name LIKE ? OR given_name LIKE ? OR family_name LIKE ? OR organization LIKE ?
			OR id IN (SELECT contact_id FROM contact_phones WHERE raw_number LIKE ? OR normalized_number LIKE ?))`
		args = append(args, like, like, like, like, like, "%"+norm+"%")
	}
	sqlText += ` ORDER BY display_name COLLATE NOCASE, id LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	out := make([]Contact, 0)
	for rows.Next() {
		c, err := scanContact(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if err := s.hydrateContacts(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) hydrateContacts(ctx context.Context, contacts []Contact) error {
	if len(contacts) == 0 {
		return nil
	}
	index := make(map[string]int, len(contacts))
	for i := range contacts {
		index[contacts[i].ID] = i
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(contacts)), ",")
	args := make([]any, 0, len(contacts))
	for _, c := range contacts {
		args = append(args, c.ID)
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT contact_id, raw_number FROM contact_phones WHERE contact_id IN (`+placeholders+`) ORDER BY is_primary DESC, id ASC`, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, number string
		if err := rows.Scan(&id, &number); err != nil {
			rows.Close()
			return err
		}
		if idx, ok := index[id]; ok {
			contacts[idx].Phones = append(contacts[idx].Phones, number)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx,
		`SELECT contact_id, email FROM contact_emails WHERE contact_id IN (`+placeholders+`) ORDER BY id ASC`, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, email string
		if err := rows.Scan(&id, &email); err != nil {
			rows.Close()
			return err
		}
		if idx, ok := index[id]; ok {
			contacts[idx].Emails = append(contacts[idx].Emails, email)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx,
		`SELECT DISTINCT contact_id, source FROM contact_sources WHERE active = 1 AND contact_id IN (`+placeholders+`) ORDER BY source`, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, source string
		if err := rows.Scan(&id, &source); err != nil {
			rows.Close()
			return err
		}
		if idx, ok := index[id]; ok {
			contacts[idx].Sources = append(contacts[idx].Sources, source)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for i, c := range contacts {
		if len(c.Sources) == 0 {
			contacts[i].Sources = []string{"manual"}
		}
	}
	return nil
}

// GetContact loads one contact with phones/emails/sources.
func (s *Store) GetContact(ctx context.Context, id string) (Contact, error) {
	c, err := scanContact(s.db.QueryRowContext(ctx,
		`SELECT `+contactColumns+` FROM contacts WHERE id = ? AND deleted_ms IS NULL`, id))
	if err != nil {
		return Contact{}, err
	}
	list := []Contact{c}
	if err := s.hydrateContacts(ctx, list); err != nil {
		return Contact{}, err
	}
	return list[0], nil
}

// ResolveContact matches a phone number exactly first, then by a >=7 digit
// suffix (the existing caller-ID fallback behavior).
func (s *Store) ResolveContact(ctx context.Context, number string) (*Contact, error) {
	target := NormalizePhone(number)
	if target == "" {
		target = strings.TrimSpace(number)
	}
	if target == "" {
		return nil, nil
	}
	var id string
	err := s.db.QueryRowContext(ctx, `
		SELECT c.id FROM contacts c JOIN contact_phones p ON p.contact_id = c.id
		WHERE c.deleted_ms IS NULL AND p.normalized_number = ?
		ORDER BY p.is_primary DESC, c.updated_ms DESC LIMIT 1`, target).Scan(&id)
	if err == sql.ErrNoRows && len(target) >= 7 {
		suffix := target[len(target)-7:]
		err = s.db.QueryRowContext(ctx, `
			SELECT c.id FROM contacts c JOIN contact_phones p ON p.contact_id = c.id
			WHERE c.deleted_ms IS NULL AND LENGTH(p.normalized_number) >= 7 AND p.normalized_number LIKE ?
			ORDER BY c.updated_ms DESC LIMIT 1`, "%"+suffix).Scan(&id)
	}
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c, err := s.GetContact(ctx, id)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// CreateContact adds a manually maintained local contact.
func (s *Store) CreateContact(ctx context.Context, in ContactInput) (Contact, error) {
	name := strings.TrimSpace(in.Name)
	phones := cleanStrings(in.Phones)
	if name == "" && len(phones) == 0 {
		return Contact{}, fmt.Errorf("contact name or phone is required")
	}
	if name == "" {
		name = phones[0]
	}
	id := newID()
	now := toMS(time.Now())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Contact{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO contacts (id, display_name, given_name, family_name, organization, note, photo_blob, created_ms, updated_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, name, strings.TrimSpace(in.GivenName), strings.TrimSpace(in.FamilyName),
		strings.TrimSpace(in.Organization), strings.TrimSpace(in.Note), nullableBytes(in.PhotoData), now, now); err != nil {
		return Contact{}, err
	}
	if err := replaceContactPhones(ctx, tx, id, phones, "manual"); err != nil {
		return Contact{}, err
	}
	if err := replaceContactEmails(ctx, tx, id, cleanStrings(in.Emails), "manual"); err != nil {
		return Contact{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO contact_sources (contact_id, source, external_key, active, updated_ms)
		VALUES (?, 'manual', ?, 1, ?)`, id, id, now); err != nil {
		return Contact{}, err
	}
	if err := tx.Commit(); err != nil {
		return Contact{}, err
	}
	return s.GetContact(ctx, id)
}

// UpdateContact replaces the user-editable fields and marks the contact
// manually maintained so system sync no longer overwrites it.
func (s *Store) UpdateContact(ctx context.Context, id string, in ContactInput) (Contact, error) {
	existing, err := s.GetContact(ctx, id)
	if err != nil {
		return Contact{}, err
	}
	name := strings.TrimSpace(in.Name)
	phones := cleanStrings(in.Phones)
	if name == "" && len(phones) == 0 {
		return Contact{}, fmt.Errorf("contact name or phone is required")
	}
	if name == "" {
		name = phones[0]
	}
	now := toMS(time.Now())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Contact{}, err
	}
	defer tx.Rollback()
	photo := in.PhotoData
	if photo == nil {
		photo = existing.PhotoData
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE contacts SET display_name = ?, given_name = ?, family_name = ?, organization = ?, note = ?,
			photo_blob = ?, updated_ms = ? WHERE id = ? AND deleted_ms IS NULL`,
		name, strings.TrimSpace(in.GivenName), strings.TrimSpace(in.FamilyName),
		strings.TrimSpace(in.Organization), strings.TrimSpace(in.Note), nullableBytes(photo), now, id); err != nil {
		return Contact{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM contact_phones WHERE contact_id = ?`, id); err != nil {
		return Contact{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM contact_emails WHERE contact_id = ?`, id); err != nil {
		return Contact{}, err
	}
	if err := replaceContactPhones(ctx, tx, id, phones, "manual"); err != nil {
		return Contact{}, err
	}
	if err := replaceContactEmails(ctx, tx, id, cleanStrings(in.Emails), "manual"); err != nil {
		return Contact{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO contact_sources (contact_id, source, external_key, active, updated_ms)
		VALUES (?, 'manual', ?, 1, ?)
		ON CONFLICT(source, external_key) DO UPDATE SET contact_id = excluded.contact_id, active = 1, updated_ms = excluded.updated_ms`,
		id, id, now); err != nil {
		return Contact{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE contact_sources SET active = 0, updated_ms = ? WHERE contact_id = ? AND source != 'manual'`, now, id); err != nil {
		return Contact{}, err
	}
	if err := tx.Commit(); err != nil {
		return Contact{}, err
	}
	return s.GetContact(ctx, id)
}

// DeleteContact removes a local contact. System Contacts is never modified.
func (s *Store) DeleteContact(ctx context.Context, id string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM contacts WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func replaceContactPhones(ctx context.Context, tx *sql.Tx, contactID string, phones []string, source string) error {
	for i, raw := range phones {
		norm := NormalizePhone(raw)
		if norm == "" {
			norm = strings.TrimSpace(raw)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO contact_phones (contact_id, raw_number, normalized_number, label, is_primary, source)
			VALUES (?, ?, ?, '', ?, ?)`, contactID, raw, norm, boolInt(i == 0), source); err != nil {
			return err
		}
	}
	return nil
}

func replaceContactEmails(ctx context.Context, tx *sql.Tx, contactID string, emails []string, source string) error {
	for _, email := range emails {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO contact_emails (contact_id, email, label, source) VALUES (?, ?, '', ?)`,
			contactID, email, source); err != nil {
			return err
		}
	}
	return nil
}

// SyncSystemContacts applies a complete snapshot read from macOS Contacts.
// Only system-owned contacts are overwritten; manual/SIM contacts sharing a
// number are linked but keep their own fields.
func (s *Store) SyncSystemContacts(ctx context.Context, snapshot []SystemContact) (SyncResult, error) {
	var result SyncResult
	now := toMS(time.Now())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	type sourceRow struct {
		contactID string
		active    bool
	}
	existing := make(map[string]sourceRow)
	rows, err := tx.QueryContext(ctx, `SELECT external_key, contact_id, active FROM contact_sources WHERE source = 'system'`)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var key, contactID string
		var active int
		if err := rows.Scan(&key, &contactID, &active); err != nil {
			rows.Close()
			return result, err
		}
		existing[key] = sourceRow{contactID: contactID, active: active != 0}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return result, err
	}
	rows.Close()

	seen := make(map[string]bool)
	createdInSync := make(map[string]bool)
	for _, sc := range snapshot {
		key := strings.TrimSpace(sc.Identifier)
		if key == "" {
			key = "fp:" + MessageDedupeKey("", sc.Name+strings.Join(contactPhoneStrings(sc.Phones), ","), time.Unix(0, 0))
		}
		if seen[key] {
			continue
		}
		phones := cleanSystemPhones(sc.Phones)
		if strings.TrimSpace(sc.Name) == "" && len(phones) == 0 {
			continue
		}
		seen[key] = true

		if row, ok := existing[key]; ok {
			if _, err := tx.ExecContext(ctx, `
				UPDATE contact_sources SET active = 1, raw_name = ?, raw_number = ?, updated_ms = ?
				WHERE source = 'system' AND external_key = ?`,
				sc.Name, firstPhone(phones), now, key); err != nil {
				return result, err
			}
			systemOnly, err := isSystemOnly(ctx, tx, row.contactID)
			if err != nil {
				return result, err
			}
			if systemOnly {
				if err := overwriteSystemContact(ctx, tx, row.contactID, sc, phones, now); err != nil {
					return result, err
				}
			}
			if !row.active {
				result.Updated++
			}
			continue
		}

		// A new source identifier may belong to a previous system contact
		// (system contact identifiers can change). Match by phone before
		// creating a duplicate.
		var matchedID string
		for _, p := range phones {
			err := tx.QueryRowContext(ctx, `
				SELECT c.id FROM contacts c JOIN contact_phones p ON p.contact_id = c.id
				WHERE c.deleted_ms IS NULL AND p.normalized_number = ? LIMIT 1`, p.Normalized).Scan(&matchedID)
			if err == nil {
				break
			}
			if err != sql.ErrNoRows {
				return result, err
			}
		}
		if matchedID != "" {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO contact_sources (contact_id, source, external_key, raw_name, raw_number, active, updated_ms)
				VALUES (?, 'system', ?, ?, ?, 1, ?)`,
				matchedID, key, sc.Name, firstPhone(phones), now); err != nil {
				return result, err
			}
			systemOnly, err := isSystemOnly(ctx, tx, matchedID)
			if err != nil {
				return result, err
			}
			if systemOnly {
				if err := overwriteSystemContact(ctx, tx, matchedID, sc, phones, now); err != nil {
					return result, err
				}
			}
			result.Updated++
			continue
		}

		contactID := newID()
		name := strings.TrimSpace(sc.Name)
		if name == "" {
			name = firstPhone(phones)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO contacts (id, display_name, given_name, family_name, organization, note, photo_blob, created_ms, updated_ms)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			contactID, name, strings.TrimSpace(sc.GivenName), strings.TrimSpace(sc.FamilyName),
			strings.TrimSpace(sc.Organization), strings.TrimSpace(sc.Note), nullableBytes(sc.PhotoData), now, now); err != nil {
			return result, err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO contact_sources (contact_id, source, external_key, raw_name, raw_number, active, updated_ms)
			VALUES (?, 'system', ?, ?, ?, 1, ?)`,
			contactID, key, sc.Name, firstPhone(phones), now); err != nil {
			return result, err
		}
		rawPhones := make([]string, 0, len(phones))
		for _, p := range phones {
			rawPhones = append(rawPhones, p.Number)
		}
		if err := replaceContactPhones(ctx, tx, contactID, rawPhones, "system"); err != nil {
			return result, err
		}
		if err := replaceContactEmails(ctx, tx, contactID, cleanSystemEmails(sc.Emails), "system"); err != nil {
			return result, err
		}
		createdInSync[contactID] = true
		result.Added++
	}

	for key, row := range existing {
		if seen[key] {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE contact_sources SET active = 0, updated_ms = ? WHERE source = 'system' AND external_key = ?`, now, key); err != nil {
			return result, err
		}
		result.Deactivated++
		systemOnly, err := isSystemOnly(ctx, tx, row.contactID)
		if err != nil {
			return result, err
		}
		if systemOnly {
			// No other source keeps this contact alive.
			var remaining int
			if err := tx.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM contact_sources WHERE contact_id = ? AND active = 1`, row.contactID).Scan(&remaining); err != nil {
				return result, err
			}
			if remaining == 0 {
				if _, err := tx.ExecContext(ctx, `DELETE FROM contacts WHERE id = ?`, row.contactID); err != nil {
					return result, err
				}
				result.Deleted++
			}
		} else {
			if _, err := tx.ExecContext(ctx,
				`DELETE FROM contact_phones WHERE contact_id = ? AND source = 'system'`, row.contactID); err != nil {
				return result, err
			}
			if _, err := tx.ExecContext(ctx,
				`DELETE FROM contact_emails WHERE contact_id = ? AND source = 'system'`, row.contactID); err != nil {
				return result, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return result, err
	}
	return result, nil
}

func isSystemOnly(ctx context.Context, tx *sql.Tx, contactID string) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM contact_sources WHERE contact_id = ? AND active = 1 AND source != 'system'`, contactID).Scan(&n)
	if err != nil {
		return false, err
	}
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM contacts WHERE id = ? AND deleted_ms IS NULL`, contactID).Scan(&exists); err != nil {
		return false, err
	}
	return n == 0 && exists > 0, nil
}

func overwriteSystemContact(ctx context.Context, tx *sql.Tx, contactID string, sc SystemContact, phones []normalizedPhoneEntry, now int64) error {
	name := strings.TrimSpace(sc.Name)
	if name == "" {
		name = firstPhone(phones)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE contacts SET display_name = ?, given_name = ?, family_name = ?, organization = ?, note = ?,
			photo_blob = ?, updated_ms = ? WHERE id = ?`,
		name, strings.TrimSpace(sc.GivenName), strings.TrimSpace(sc.FamilyName),
		strings.TrimSpace(sc.Organization), strings.TrimSpace(sc.Note), nullableBytes(sc.PhotoData), now, contactID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM contact_phones WHERE contact_id = ? AND source = 'system'`, contactID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM contact_emails WHERE contact_id = ? AND source = 'system'`, contactID); err != nil {
		return err
	}
	rawPhones := make([]string, 0, len(phones))
	for _, p := range phones {
		rawPhones = append(rawPhones, p.Number)
	}
	if err := replaceContactPhones(ctx, tx, contactID, rawPhones, "system"); err != nil {
		return err
	}
	return replaceContactEmails(ctx, tx, contactID, cleanSystemEmails(sc.Emails), "system")
}

type normalizedPhoneEntry struct {
	Number     string
	Normalized string
}

func cleanSystemPhones(entries []SystemContactPhone) []normalizedPhoneEntry {
	seen := make(map[string]bool)
	out := make([]normalizedPhoneEntry, 0, len(entries))
	for _, entry := range entries {
		raw := strings.TrimSpace(entry.Number)
		if raw == "" {
			continue
		}
		norm := NormalizePhone(raw)
		if norm == "" {
			norm = raw
		}
		if seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, normalizedPhoneEntry{Number: raw, Normalized: norm})
	}
	return out
}

func firstPhone(phones []normalizedPhoneEntry) string {
	if len(phones) == 0 {
		return ""
	}
	return phones[0].Number
}

func contactPhoneStrings(entries []SystemContactPhone) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Number)
	}
	sort.Strings(out)
	return out
}

func cleanSystemEmails(entries []SystemContactEmail) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		email := strings.TrimSpace(entry.Email)
		if email == "" || seen[strings.ToLower(email)] {
			continue
		}
		seen[strings.ToLower(email)] = true
		out = append(out, email)
	}
	return out
}

func cleanStrings(values []string) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(values))
	for _, v := range values {
		trimmed := strings.TrimSpace(v)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}

func nullableBytes(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}

// PhonebookEntry is one AT+CPBR entry read from SM or ME storage.
type PhonebookEntry struct {
	Index  int    `json:"index"`
	Name   string `json:"name"`
	Number string `json:"number"`
	Text   string `json:"text,omitempty"`
}

// SIMPhonebookImportResult summarizes one import/snapshot.
type SIMPhonebookImportResult struct {
	Total    int `json:"total"`
	Imported int `json:"imported"`
	Skipped  int `json:"skipped"`
	Created  int `json:"created"`
	Linked   int `json:"linked"`
}

// SaveSIMPhonebookAndImport snapshots the card/module phonebook and merges
// ordinary entries into the local address book. Encoded eSIM profile notes
// (prefix VH1|) are deliberately excluded.
func (s *Store) SaveSIMPhonebookAndImport(ctx context.Context, simID *int64, ownerKey, storage string, entries []PhonebookEntry) (SIMPhonebookImportResult, error) {
	var result SIMPhonebookImportResult
	ownerKey = strings.TrimSpace(ownerKey)
	if ownerKey == "" {
		ownerKey = "unknown"
	}
	now := toMS(time.Now())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM sim_phonebook_entries WHERE owner_key = ? AND storage = ?`, ownerKey, storage); err != nil {
		return result, err
	}
	seenKeys := make(map[string]bool)
	for _, entry := range entries {
		result.Total++
		name := strings.TrimSpace(entry.Name)
		number := strings.TrimSpace(entry.Number)
		text := strings.TrimSpace(entry.Text)
		if strings.HasPrefix(name, "VH1|") || strings.HasPrefix(text, "VH1|") {
			result.Skipped++
			continue
		}
		if number == "" && name == "" {
			result.Skipped++
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO sim_phonebook_entries (owner_key, sim_id, storage, entry_index, name, number, raw_text, imported_ms)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			ownerKey, nullableID(simID), storage, entry.Index, name, number, text, now); err != nil {
			return result, err
		}
		result.Imported++
		key := fmt.Sprintf("sim:%s:%s:%d", ownerKey, storage, entry.Index)
		seenKeys[key] = true
		norm := NormalizePhone(number)
		if norm == "" {
			norm = number
		}
		var matchedID string
		if norm != "" {
			err := tx.QueryRowContext(ctx, `
				SELECT c.id FROM contacts c JOIN contact_phones p ON p.contact_id = c.id
				WHERE c.deleted_ms IS NULL AND p.normalized_number = ? LIMIT 1`, norm).Scan(&matchedID)
			if err != nil && err != sql.ErrNoRows {
				return result, err
			}
		}
		if matchedID != "" {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO contact_sources (contact_id, source, external_key, source_sim_id, storage, raw_name, raw_number, active, updated_ms)
				VALUES (?, 'sim', ?, ?, ?, ?, ?, 1, ?)
				ON CONFLICT(source, external_key) DO UPDATE SET
					contact_id = excluded.contact_id, source_sim_id = excluded.source_sim_id,
					storage = excluded.storage, raw_name = excluded.raw_name, raw_number = excluded.raw_number,
					active = 1, updated_ms = excluded.updated_ms`,
				matchedID, key, nullableID(simID), storage, name, number, now); err != nil {
				return result, err
			}
			result.Linked++
			continue
		}
		contactID := newID()
		display := name
		if display == "" {
			display = number
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO contacts (id, display_name, created_ms, updated_ms) VALUES (?, ?, ?, ?)`,
			contactID, display, now, now); err != nil {
			return result, err
		}
		if number != "" {
			if err := replaceContactPhones(ctx, tx, contactID, []string{number}, "sim"); err != nil {
				return result, err
			}
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO contact_sources (contact_id, source, external_key, source_sim_id, storage, raw_name, raw_number, active, updated_ms)
			VALUES (?, 'sim', ?, ?, ?, ?, ?, 1, ?)`,
			contactID, key, nullableID(simID), storage, name, number, now); err != nil {
			return result, err
		}
		result.Created++
	}
	// Deactivate previous entries for this owner/storage that disappeared.
	srcRows, err := tx.QueryContext(ctx, `
		SELECT external_key FROM contact_sources WHERE source = 'sim' AND active = 1
		AND external_key LIKE ?`, "sim:"+ownerKey+":"+storage+":%")
	if err != nil {
		return result, err
	}
	var stale []string
	for srcRows.Next() {
		var key string
		if err := srcRows.Scan(&key); err != nil {
			srcRows.Close()
			return result, err
		}
		if !seenKeys[key] {
			stale = append(stale, key)
		}
	}
	srcRows.Close()
	for _, key := range stale {
		if _, err := tx.ExecContext(ctx, `
			UPDATE contact_sources SET active = 0, updated_ms = ? WHERE source = 'sim' AND external_key = ?`,
			now, key); err != nil {
			return result, err
		}
	}
	if err := tx.Commit(); err != nil {
		return result, err
	}
	return result, nil
}
