package localstore

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "djonehub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestIncomingDedupeTombstoneAndThreadSplitBySIM(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

	simA, err := s.EnsureSIM(ctx, SIMIdentity{ICCID: "8986 0001", IMSI: "460000000000001"})
	if err != nil {
		t.Fatal(err)
	}
	simB, _ := s.EnsureSIM(ctx, SIMIdentity{ICCID: "89440002"})
	sessA, _ := s.StartSession(ctx, &simA.ID, now.Add(-time.Hour))
	sessB, _ := s.StartSession(ctx, &simB.ID, now)

	in := IncomingMessageInput{
		SimID: &simA.ID, SessionID: &sessA.ID, PeerRaw: "+86 138-0013-8000",
		Body: "hello", Source: "module_import", OccurredAt: now, Attributable: true,
	}
	m1, inserted, tomb, err := s.InsertIncomingMessage(ctx, in)
	if err != nil || !inserted || tomb {
		t.Fatalf("first insert = %+v inserted=%v tomb=%v err=%v", m1, inserted, tomb, err)
	}
	if m1.PeerNormalized != "13800138000" {
		t.Fatalf("peer normalized = %q", m1.PeerNormalized)
	}
	m2, inserted, tomb, err := s.InsertIncomingMessage(ctx, in)
	if err != nil || inserted || tomb || m2.ID != m1.ID {
		t.Fatalf("duplicate insert = inserted %v tomb %v err %v id %q", inserted, tomb, err, m2.ID)
	}

	// Same peer under another SIM is a separate conversation.
	_, inserted, _, err = s.InsertIncomingMessage(ctx, IncomingMessageInput{
		SimID: &simB.ID, SessionID: &sessB.ID, PeerRaw: "+8613800138000",
		Body: "second line", OccurredAt: now.Add(time.Minute), Attributable: true,
	})
	if err != nil || !inserted {
		t.Fatalf("second sim insert: inserted=%v err=%v", inserted, err)
	}
	threads, err := s.ListMessageThreads(ctx, ThreadFilter{})
	if err != nil || len(threads) != 2 {
		t.Fatalf("threads = %+v err=%v, want 2", threads, err)
	}
	for _, th := range threads {
		if th.PeerNormalized != "13800138000" {
			t.Fatalf("thread peer = %q", th.PeerNormalized)
		}
	}
	msgsA, hasMore, err := s.ThreadMessages(ctx, ThreadQuery{SimID: &simA.ID, PeerNormalized: "13800138000"})
	if err != nil || hasMore || len(msgsA) != 1 || msgsA[0].Body != "hello" {
		t.Fatalf("thread A = %+v hasMore=%v err=%v", msgsA, hasMore, err)
	}
	msgsB, _, err := s.ThreadMessages(ctx, ThreadQuery{SimID: &simB.ID, PeerNormalized: "13800138000"})
	if err != nil || len(msgsB) != 1 || msgsB[0].Body != "second line" {
		t.Fatalf("thread B = %+v err=%v", msgsB, err)
	}

	// Local delete tombstones the module fingerprint, so re-polling does not
	// resurrect it.
	deleted, err := s.ClearMessageHistory(ctx, &simA.ID, false, "user_clear_local")
	if err != nil || deleted != 1 {
		t.Fatalf("clear = %d err=%v", deleted, err)
	}
	_, inserted, tomb, err = s.InsertIncomingMessage(ctx, in)
	if err != nil || inserted || !tomb {
		t.Fatalf("after tombstone: inserted=%v tomb=%v err=%v", inserted, tomb, err)
	}
	// SIM B's conversation is untouched.
	msgsB, _, _ = s.ThreadMessages(ctx, ThreadQuery{SimID: &simB.ID, PeerNormalized: "13800138000"})
	if len(msgsB) != 1 {
		t.Fatalf("sim B messages after sim A clear = %d", len(msgsB))
	}
}

func TestUnknownSessionBackfillAndResidueAttribution(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	sim, _ := s.EnsureSIM(ctx, SIMIdentity{ICCID: "89860001"})
	sess, err := s.StartSession(ctx, nil, now)
	if err != nil {
		t.Fatal(err)
	}

	// Event observed while SIM was unknown, attributable to this window.
	m, _, _, err := s.InsertIncomingMessage(ctx, IncomingMessageInput{
		SessionID: &sess.ID, PeerRaw: "10086", Body: "during switch",
		OccurredAt: now.Add(30 * time.Second), Attributable: true,
	})
	if err != nil || m.SimID != nil {
		t.Fatalf("message before confirm = %+v err=%v", m, err)
	}
	// Old module residue from before the window must stay unattributed.
	residue, _, _, _ := s.InsertIncomingMessage(ctx, IncomingMessageInput{
		SessionID: &sess.ID, PeerRaw: "10086", Body: "old residue",
		OccurredAt: now.Add(-time.Hour), Attributable: false,
	})
	call := Call{ID: "call-during", SessionID: &sess.ID, Index: 1, Direction: "incoming",
		State: "active", StartedAt: now.Add(time.Second), UpdatedAt: now.Add(time.Second), Attributable: true}
	if err := s.UpsertCall(ctx, call); err != nil {
		t.Fatal(err)
	}

	if err := s.ConfirmSession(ctx, sess.ID, sim.ID, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetMessage(ctx, m.ID)
	if got.SimID == nil || *got.SimID != sim.ID {
		t.Fatalf("attributable message sim = %v, want %d", got.SimID, sim.ID)
	}
	res, _ := s.GetMessage(ctx, residue.ID)
	if res.SimID != nil {
		t.Fatalf("residue was wrongly attributed to %v", *res.SimID)
	}
	calls, _ := s.ListCalls(ctx, 10)
	if len(calls) != 1 || calls[0].SimID == nil || *calls[0].SimID != sim.ID {
		t.Fatalf("call = %+v, want sim %d", calls, sim.ID)
	}
	threads, _ := s.ListMessageThreads(ctx, ThreadFilter{UnknownSim: true})
	if len(threads) != 1 || threads[0].LastBody != "old residue" {
		t.Fatalf("unknown sim threads = %+v", threads)
	}
}

func TestOutgoingIdempotencyAndInterruption(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	in := OutgoingMessageInput{PeerRaw: "10086", Body: "hi", ClientRequestID: "req-1", Attributable: true}
	first, existed, err := s.BeginOutgoingMessage(ctx, in)
	if err != nil || existed || first.Status != "pending" {
		t.Fatalf("begin = %+v existed=%v err=%v", first, existed, err)
	}
	again, existed, err := s.BeginOutgoingMessage(ctx, in)
	if err != nil || !existed || again.ID != first.ID {
		t.Fatalf("replay = %+v existed=%v err=%v", again, existed, err)
	}
	done, err := s.FinishOutgoingMessage(ctx, first.ID, "submitted", "", 2)
	if err != nil || done.Status != "submitted" || done.Segments != 2 {
		t.Fatalf("finish = %+v err=%v", done, err)
	}
	pending, _, _ := s.BeginOutgoingMessage(ctx, OutgoingMessageInput{
		PeerRaw: "10010", Body: "pending", ClientRequestID: "req-2", Attributable: true,
	})
	n, err := s.MarkPendingOutgoingInterrupted(ctx)
	if err != nil || n != 1 {
		t.Fatalf("interrupt = %d err=%v", n, err)
	}
	got, _ := s.GetMessage(ctx, pending.ID)
	if got.Status != "interrupted" {
		t.Fatalf("pending status = %q", got.Status)
	}
}

func TestPendingLongSMSSegmentsSurviveReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "segments.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now()
	complete, _, err := s.AddPendingSegment(ctx, "10086", 8, 7, 2, 1, "hello ", now)
	if err != nil || complete {
		t.Fatalf("first segment complete=%v err=%v", complete, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	complete, body, err := s.AddPendingSegment(ctx, "10086", 8, 7, 2, 2, "world", now)
	if err != nil || !complete || body != "hello world" {
		t.Fatalf("second segment complete=%v body=%q err=%v", complete, body, err)
	}
	key := PendingSegmentsKey{Sender: "10086", RefBits: 8, Ref: 7}
	sess, _ := s.StartSession(ctx, nil, now)
	_, inserted, _, err := s.InsertIncomingMessage(ctx, IncomingMessageInput{
		SessionID: &sess.ID, PeerRaw: "10086", Body: body, OccurredAt: now,
		Attributable: true, ClearPendingKey: &key,
	})
	if err != nil || !inserted {
		t.Fatalf("insert assembled = %v err=%v", inserted, err)
	}
	if n, _ := s.PendingSegmentCount(ctx); n != 0 {
		t.Fatalf("pending segment count = %d, want 0", n)
	}
}

func TestSystemContactsSyncAndManualContactPreserved(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	manual, err := s.CreateContact(ctx, ContactInput{Name: "Manual", Phones: []string{"+86 138 0000 1111"}})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := []SystemContact{
		{
			Identifier: "sys-1", Name: "张三", GivenName: "三", FamilyName: "张",
			Phones: []SystemContactPhone{{Number: "+86 138-0000-1111", Label: "mobile"}},
		},
		{
			Identifier: "sys-2", Name: "李四",
			Phones: []SystemContactPhone{{Number: "13900002222"}},
			Emails: []SystemContactEmail{{Email: "lisi@example.com"}},
		},
	}
	res, err := s.SyncSystemContacts(ctx, snapshot)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if res.Added != 1 || res.Updated != 1 {
		// sys-1 links to the manual contact (Updated), sys-2 is added.
		t.Fatalf("sync result = %+v", res)
	}
	// Manual contact keeps its own fields and name.
	got, err := s.GetContact(ctx, manual.ID)
	if err != nil || got.Name != "Manual" {
		t.Fatalf("manual contact = %+v err=%v", got, err)
	}
	resolved, err := s.ResolveContact(ctx, "13900002222")
	if err != nil || resolved == nil || resolved.Name != "李四" || len(resolved.Emails) != 1 {
		t.Fatalf("resolve = %+v err=%v", resolved, err)
	}
	// Suffix fallback (last 7 digits) still resolves.
	resolved, _ = s.ResolveContact(ctx, "+86 139 0000 2222")
	if resolved == nil || resolved.ID != got2ID(t, s, "13900002222") {
		t.Fatalf("exact resolve failed: %+v", resolved)
	}

	// Remove sys-2 from system snapshot: it disappears; manual link remains.
	res, err = s.SyncSystemContacts(ctx, snapshot[:1])
	if err != nil || res.Deleted != 1 {
		t.Fatalf("second sync = %+v err=%v", res, err)
	}
	if c, _ := s.ResolveContact(ctx, "13900002222"); c != nil {
		t.Fatalf("deleted system contact still resolves: %+v", c)
	}
	if c, _ := s.GetContact(ctx, manual.ID); c.Name != "Manual" || len(c.Phones) != 1 {
		t.Fatalf("manual contact changed by system sync: %+v", c)
	}

	// Update manual, then delete.
	if _, err := s.UpdateContact(ctx, manual.ID, ContactInput{Name: "Manual 2", Phones: []string{"13800001111", "13800003333"}}); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.GetContact(ctx, manual.ID); c.Name != "Manual 2" || len(c.Phones) != 2 {
		t.Fatalf("updated contact = %+v", c)
	}
	if ok, err := s.DeleteContact(ctx, manual.ID); err != nil || !ok {
		t.Fatalf("delete = %v err=%v", ok, err)
	}
}

func got2ID(t *testing.T, s *Store, number string) string {
	t.Helper()
	c, err := s.ResolveContact(context.Background(), number)
	if err != nil || c == nil {
		t.Fatalf("resolve %s: %+v err=%v", number, c, err)
	}
	return c.ID
}

func TestSIMPhonebookImportFiltersEncodedNotes(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	sim, _ := s.EnsureSIM(ctx, SIMIdentity{ICCID: "89860001"})
	entries := []PhonebookEntry{
		{Index: 1, Name: "Alice", Number: "+8613800001111", Text: "Alice"},
		{Index: 2, Name: "VH1|89860001|YWJj|ZGVm|Z2hp", Number: "00000000000", Text: "VH1|89860001|YWJj|ZGVm|Z2hp"},
		{Index: 3, Name: "Bob", Number: "13900002222", Text: "Bob"},
	}
	res, err := s.SaveSIMPhonebookAndImport(ctx, &sim.ID, sim.ICCID, "ME", entries)
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 3 || res.Skipped != 1 || res.Imported != 2 || res.Created != 2 {
		t.Fatalf("import result = %+v", res)
	}
	contacts, _ := s.ListContacts(ctx, "", 100)
	if len(contacts) != 2 {
		t.Fatalf("contacts = %d, want 2: %+v", len(contacts), contacts)
	}
	if c, _ := s.ResolveContact(ctx, "00000000000"); c != nil {
		t.Fatalf("encoded eSIM note imported as contact: %+v", c)
	}
	// Re-import is idempotent (links to existing contacts instead of dupes).
	res, err = s.SaveSIMPhonebookAndImport(ctx, &sim.ID, sim.ICCID, "ME", entries)
	if err != nil {
		t.Fatal(err)
	}
	if res.Created != 0 || res.Linked != 2 {
		t.Fatalf("re-import result = %+v", res)
	}
	contacts, _ = s.ListContacts(ctx, "", 100)
	if len(contacts) != 2 {
		t.Fatalf("contacts after re-import = %d, want 2", len(contacts))
	}
}

func TestCallsRecordingsAndRestartPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "persist.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	if err := s.SetMeta(ctx, "auto_cleanup_me", "0"); err != nil {
		t.Fatal(err)
	}
	ended := now.Add(time.Minute)
	if err := s.UpsertCall(ctx, Call{ID: "c1", Index: 1, Direction: "incoming", State: "active",
		Number: "10086", StartedAt: now, UpdatedAt: now, Attributable: true}); err != nil {
		t.Fatal(err)
	}
	n, err := s.MarkActiveCallsInterrupted(ctx, now.Add(30*time.Second))
	if err != nil || n != 1 {
		t.Fatalf("interrupt calls = %d err=%v", n, err)
	}
	calls, _ := s.ListCalls(ctx, 10)
	if len(calls) != 1 || !calls[0].Interrupted || calls[0].EndedAt == nil {
		t.Fatalf("calls = %+v", calls)
	}
	_ = ended
	size := int64(1234)
	rec, err := s.UpsertRecording(ctx, Recording{CallID: "c1", FileName: "a.wav", StartedAt: now, SizeBytes: &size})
	if err != nil || rec.SizeBytes == nil || *rec.SizeBytes != 1234 {
		t.Fatalf("recording = %+v err=%v", rec, err)
	}
	s.Close()

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	v, ok, err := s.GetMeta(ctx, "auto_cleanup_me")
	if err != nil || !ok || v != "0" {
		t.Fatalf("meta = %q ok=%v err=%v", v, ok, err)
	}
	calls, _ = s.ListCalls(ctx, 10)
	if len(calls) != 1 || calls[0].ID != "c1" {
		t.Fatalf("calls after reopen = %+v", calls)
	}
	recs, _ := s.ListRecordings(ctx)
	if len(recs) != 1 || recs[0].FileName != "a.wav" {
		t.Fatalf("recordings after reopen = %+v", recs)
	}
}
