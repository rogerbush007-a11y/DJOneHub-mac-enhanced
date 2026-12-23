package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/iniwex5/vohive/internal/localstore"
)

func newTestPersistentApp(t *testing.T) *app {
	t.Helper()
	a := &app{storePath: filepath.Join(t.TempDir(), "djonehub.db")}
	if err := a.initLocalStore(); err != nil {
		t.Fatalf("initLocalStore: %v", err)
	}
	t.Cleanup(func() {
		if a.store != nil {
			a.store.Close()
		}
	})
	return a
}

func TestSIMTrackerSwitchBackfillAndResidue(t *testing.T) {
	a := newTestPersistentApp(t)
	ctx := context.Background()

	a.observeSIMIdentity("89860001", "460000000000001", "China Mobile")
	if a.simTrack.state != "stable" || a.simTrack.activeSIM == nil || a.simTrack.activeSIM.ICCID != "89860001" {
		t.Fatalf("first SIM not stable: %+v", a.simTrack)
	}
	simA := *a.simTrack.activeSIM

	// SMS under stable SIM A is attributed immediately.
	simID, sessionID, attributable := a.eventSIMForTime(time.Now())
	if simID == nil || *simID != simA.ID || sessionID == nil || !attributable {
		t.Fatalf("event context = sim %v session %v attributable %v", simID, sessionID, attributable)
	}
	msgA, inserted, tomb, err := a.store.InsertIncomingMessage(ctx, localstore.IncomingMessageInput{
		SimID: simID, SessionID: sessionID, PeerRaw: "10086", Body: "on sim A",
		OccurredAt: time.Now(), Attributable: attributable,
	})
	if err != nil || !inserted || tomb || msgA.SimID == nil || *msgA.SimID != simA.ID {
		t.Fatalf("msg A = %+v inserted=%v err=%v", msgA, inserted, err)
	}

	// First observation of a different ICCID opens an unconfirmed window.
	a.observeSIMIdentity("89440002", "", "")
	if a.simTrack.state == "stable" {
		t.Fatal("tracker switched to different SIM after a single read; want stability window")
	}
	simID, sessionID, attributable = a.eventSIMForTime(time.Now())
	if simID != nil || sessionID == nil || !attributable {
		t.Fatalf("switch window context = sim %v session %v attributable %v", simID, sessionID, attributable)
	}
	msgDuring, _, _, err := a.store.InsertIncomingMessage(ctx, localstore.IncomingMessageInput{
		SimID: simID, SessionID: sessionID, PeerRaw: "10086", Body: "during switch",
		OccurredAt: time.Now(), Attributable: attributable,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Old module residue read after the switch is marked unattributable and
	// must never be backfilled onto the new SIM.
	oldTime := time.Now().Add(-time.Hour)
	simID, sessionID, attributable = a.eventSIMForTime(oldTime)
	if simID != nil || attributable {
		t.Fatalf("old residue context = sim %v attributable %v, want nil/false", simID, attributable)
	}
	msgOld, _, _, err := a.store.InsertIncomingMessage(ctx, localstore.IncomingMessageInput{
		SimID: simID, SessionID: sessionID, PeerRaw: "10086", Body: "old residue",
		OccurredAt: oldTime, Attributable: attributable,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Second matching read confirms SIM B and backfills the in-window message.
	a.observeSIMIdentity("89440002", "", "")
	if a.simTrack.state != "stable" || a.simTrack.activeSIM == nil || a.simTrack.activeSIM.ICCID != "89440002" {
		t.Fatalf("second SIM not stable: %+v", a.simTrack)
	}
	simB := *a.simTrack.activeSIM
	gotDuring, _ := a.store.GetMessage(ctx, msgDuring.ID)
	if gotDuring.SimID == nil || *gotDuring.SimID != simB.ID {
		t.Fatalf("in-window message sim = %v, want %d", gotDuring.SimID, simB.ID)
	}
	gotOld, _ := a.store.GetMessage(ctx, msgOld.ID)
	if gotOld.SimID != nil {
		t.Fatalf("old residue wrongly attributed to %v", *gotOld.SimID)
	}
	// Existing message on SIM A keeps its attribution.
	gotA, _ := a.store.GetMessage(ctx, msgA.ID)
	if gotA.SimID == nil || *gotA.SimID != simA.ID {
		t.Fatalf("message A sim changed: %v", gotA.SimID)
	}
}

func TestSIMSwitchStartsUnconfirmedSessionAndConfirmsTarget(t *testing.T) {
	a := newTestPersistentApp(t)
	ctx := context.Background()
	a.observeSIMIdentity("89860001", "", "")
	a.beginSIMSwitch("89440002")
	if a.simTrack.state != "switching" {
		t.Fatalf("state = %q, want switching", a.simTrack.state)
	}
	// While switching, events are not attributed to a guessed SIM.
	simID, sessionID, _ := a.eventSIMForTime(time.Now())
	if simID != nil || sessionID == nil {
		t.Fatalf("switching context = sim %v session %v", simID, sessionID)
	}
	msg, _, _, err := a.store.InsertIncomingMessage(ctx, localstore.IncomingMessageInput{
		SimID: simID, SessionID: sessionID, PeerRaw: "10086", Body: "after switch",
		OccurredAt: time.Now(), Attributable: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Old SIM read right after switching must not be accepted immediately.
	a.observeSIMIdentity("89860001", "", "")
	if a.simTrack.state == "stable" {
		t.Fatal("switching confirmed a SIM after one read")
	}
	// Two reads of the target confirm it.
	a.observeSIMIdentity("89440002", "", "")
	a.observeSIMIdentity("89440002", "", "")
	if a.simTrack.state != "stable" || a.simTrack.activeSIM == nil || a.simTrack.activeSIM.ICCID != "89440002" {
		t.Fatalf("target not stable: %+v", a.simTrack)
	}
	got, _ := a.store.GetMessage(ctx, msg.ID)
	if got.SimID == nil || *got.SimID != a.simTrack.activeSIM.ID {
		t.Fatalf("switching window message sim = %v, want %d", got.SimID, a.simTrack.activeSIM.ID)
	}
}

func TestMessageSendIdempotencyAndLocalDeleteHTTP(t *testing.T) {
	a := newTestPersistentApp(t)
	a.demo = true // skip physical AT send while keeping the store path
	a.observeSIMIdentity("89860001", "", "")

	send := func(requestID string) MessageSendResponseForTest {
		body, _ := json.Marshal(map[string]string{
			"phone": "+86 138-0013-8000", "message": "hello", "client_request_id": requestID,
		})
		rec := httptest.NewRecorder()
		a.sendMessageAPI(rec, httptest.NewRequest(http.MethodPost, "/api/messages/send", bytes.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("send status = %d body=%s", rec.Code, rec.Body.String())
		}
		var out MessageSendResponseForTest
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	first := send("req-1")
	if !first.Sent || first.Duplicate || first.Message == nil || first.Message.Status != "submitted" {
		t.Fatalf("first send = %+v", first)
	}
	replay := send("req-1")
	if replay.Duplicate != true || replay.Message == nil || replay.Message.ID != first.Message.ID {
		t.Fatalf("replay = %+v", replay)
	}
	if n, _ := a.store.CountMessages(context.Background()); n != 1 {
		t.Fatalf("message count after idempotent replay = %d, want 1", n)
	}

	rec := httptest.NewRecorder()
	delBody := bytes.NewBufferString(`{"scope":"all"}`)
	a.deleteMessagesAPI(rec, httptest.NewRequest(http.MethodDelete, "/api/messages", delBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d body=%s", rec.Code, rec.Body.String())
	}
	if n, _ := a.store.CountMessages(context.Background()); n != 0 {
		t.Fatalf("message count after local clear = %d, want 0", n)
	}

	// Thread list should be empty after local delete.
	rec = httptest.NewRecorder()
	a.listMessageThreadsAPI(rec, httptest.NewRequest(http.MethodGet, "/api/messages/threads", nil))
	var threads struct {
		Threads []localstore.ThreadSummary `json:"threads"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &threads); err != nil {
		t.Fatal(err)
	}
	if len(threads.Threads) != 0 {
		t.Fatalf("threads after delete = %+v", threads.Threads)
	}
}

type MessageSendResponseForTest struct {
	Sent      bool                `json:"sent"`
	Segments  int                 `json:"segments"`
	Duplicate bool                `json:"duplicate"`
	Message   *localstore.Message `json:"message"`
}

func TestContactAPISyncAndManualCRUD(t *testing.T) {
	a := newTestPersistentApp(t)
	ctx := context.Background()
	snapshot := map[string]any{
		"contacts": []map[string]any{
			{
				"identifier": "sys-1", "name": "张三", "given_name": "三", "family_name": "张",
				"phones": []map[string]string{{"number": "+86 138 0000 1111", "label": "mobile"}},
			},
		},
	}
	body, _ := json.Marshal(snapshot)
	rec := httptest.NewRecorder()
	a.syncSystemContactsAPI(rec, httptest.NewRequest(http.MethodPost, "/api/contacts/system-sync", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("sync status = %d body=%s", rec.Code, rec.Body.String())
	}
	contacts, err := a.store.ListContacts(ctx, "", 100)
	if err != nil || len(contacts) != 1 || contacts[0].Name != "张三" {
		t.Fatalf("contacts = %+v err=%v", contacts, err)
	}
	rec = httptest.NewRecorder()
	a.resolveContactAPI(rec, httptest.NewRequest(http.MethodGet, "/api/contacts/resolve?number=13800001111", nil))
	var resolved struct {
		Contact *localstore.Contact `json:"contact"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resolved); err != nil {
		t.Fatal(err)
	}
	if resolved.Contact == nil || resolved.Contact.Name != "张三" {
		t.Fatalf("resolve = %+v", resolved.Contact)
	}

	// Manual create
	createBody := bytes.NewBufferString(`{"name":"手动联系人","phones":["13900002222"],"emails":["a@b.c"]}`)
	rec = httptest.NewRecorder()
	a.createContactAPI(rec, httptest.NewRequest(http.MethodPost, "/api/contacts", createBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("create status = %d body=%s", rec.Code, rec.Body.String())
	}
	var created localstore.Contact
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.ID == "" || len(created.Phones) != 1 || len(created.Emails) != 1 {
		t.Fatalf("created = %+v", created)
	}
	// Update + delete
	updateReq := httptest.NewRequest(http.MethodPut, "/api/contacts/"+created.ID, bytes.NewBufferString(`{"name":"改名字","phones":["13900002222"],"emails":[]}`))
	updateReq.SetPathValue("id", created.ID)
	rec = httptest.NewRecorder()
	a.updateContactAPI(rec, updateReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d body=%s", rec.Code, rec.Body.String())
	}
	deleteReq := httptest.NewRequest(http.MethodDelete, "/api/contacts/"+created.ID, nil)
	deleteReq.SetPathValue("id", created.ID)
	rec = httptest.NewRecorder()
	a.deleteContactAPI(rec, deleteReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d body=%s", rec.Code, rec.Body.String())
	}
	contacts, _ = a.store.ListContacts(ctx, "", 100)
	if len(contacts) != 1 {
		t.Fatalf("contacts after delete = %d", len(contacts))
	}
}

func TestPhonebookStatusParsing(t *testing.T) {
	used, total, err := parsePhonebookStatus("+CPBS: \"SM\",3,250\r\nOK")
	if err != nil || used != 3 || total != 250 {
		t.Fatalf("status = %d/%d err=%v", used, total, err)
	}
	if _, _, err := parsePhonebookStatus("ERROR"); err == nil {
		t.Fatal("expected parse error")
	}
	if got := sanitizePhonebookName("  a\"b\r\nc  "); got != "abc" {
		t.Fatalf("sanitize = %q", got)
	}
}
