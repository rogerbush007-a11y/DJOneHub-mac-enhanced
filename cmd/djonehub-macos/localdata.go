package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/iniwex5/vohive/internal/localstore"
	"github.com/iniwex5/vohive/internal/modem"
)

type simTrackerState struct {
	state             string // "", unknown, stable, unreadable, switching
	activeSIM         *localstore.SIM
	sessionID         int64
	sessionStarted    time.Time
	sessionExcludeOld bool

	candidateICCID    string
	candidateIMSI     string
	candidateOperator string
	candidateProfile  string
	candidateEID      string
	candidateESIM     bool
	candidateCount    int

	pendingUnreadable int
	switchExpected    string
}

const (
	simStableResidueTolerance = 2 * time.Minute
)

// initLocalStore opens the persistent store and recovers interrupted state.
func (a *app) initLocalStore() error {
	if a.store != nil {
		return nil
	}
	path := a.storePath
	if path == "" {
		p, err := localstore.DefaultPath()
		if err != nil {
			return err
		}
		path = p
	}
	st, err := localstore.Open(path)
	if err != nil {
		return err
	}
	a.store = st
	ctx := context.Background()
	if _, err := st.MarkPendingOutgoingInterrupted(ctx); err != nil {
		log.Printf("local store: mark interrupted sends: %v", err)
	}
	if _, err := st.MarkActiveCallsInterrupted(ctx, time.Now()); err != nil {
		log.Printf("local store: mark interrupted calls: %v", err)
	}
	if _, err := st.CloseOpenSessions(ctx, time.Now(), "backend_restart"); err != nil {
		log.Printf("local store: close stale sessions: %v", err)
	}
	if v, ok, err := st.GetMeta(ctx, "auto_cleanup_me"); err == nil && ok {
		a.smsAutoCleanupME = v == "1"
	}
	log.Printf("local store ready: %s", path)
	return nil
}

func randomRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("req-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// ---- SIM tracking ----

func (a *app) startSessionLocked(simID *int64, started time.Time, excludeOld bool, state string) {
	if a.store == nil {
		return
	}
	ctx := context.Background()
	sess, err := a.store.StartSession(ctx, simID, started)
	if err != nil {
		log.Printf("sim session start failed: %v", err)
		return
	}
	a.simTrack.sessionID = sess.ID
	a.simTrack.sessionStarted = started
	a.simTrack.sessionExcludeOld = excludeOld
	a.simTrack.state = state
}

func (a *app) ensureSessionLocked(now time.Time) {
	if a.simTrack.sessionID != 0 {
		return
	}
	a.startSessionLocked(nil, now, false, "unknown")
}

// eventSIMForTime returns the SIM/session context to attach to a message or
// call. attributable=false means the item predates the current observation
// window and must not be attributed to the newly observed SIM.
func (a *app) eventSIMForTime(occurred time.Time) (simID *int64, sessionID *int64, attributable bool) {
	if a.store == nil {
		return nil, nil, true
	}
	now := time.Now()
	a.simMu.Lock()
	defer a.simMu.Unlock()
	a.ensureSessionLocked(now)
	sid := a.simTrack.sessionID
	attributable = true
	if a.simTrack.sessionExcludeOld && !a.simTrack.sessionStarted.IsZero() &&
		!occurred.IsZero() && occurred.Before(a.simTrack.sessionStarted.Add(-simStableResidueTolerance)) {
		attributable = false
	}
	if a.simTrack.state == "stable" && a.simTrack.activeSIM != nil && attributable {
		id := a.simTrack.activeSIM.ID
		return &id, &sid, true
	}
	return nil, &sid, attributable
}

func (a *app) observeSIMUnavailable() {
	if a.store == nil {
		return
	}
	now := time.Now()
	a.simMu.Lock()
	defer a.simMu.Unlock()
	st := &a.simTrack
	if st.state == "switching" {
		st.pendingUnreadable++
		return
	}
	st.pendingUnreadable++
	if st.pendingUnreadable < 2 {
		return
	}
	// Ignore the extra 2nd..Nth unavailable observations once we are already
	// in an unconfirmed window.
	if st.state == "unreadable" {
		return
	}
	if st.sessionID != 0 {
		if err := a.store.EndSession(context.Background(), st.sessionID, now, "sim_unavailable"); err != nil {
			log.Printf("sim session end failed: %v", err)
		}
	}
	st.candidateICCID = ""
	st.candidateCount = 0
	a.startSessionLocked(nil, now, true, "unreadable")
}

func (a *app) observeSIMIdentity(iccid, imsi, operator string) {
	if a.store == nil {
		return
	}
	iccid = localstore.NormalizeICCID(iccid)
	if iccid == "" {
		a.observeSIMUnavailable()
		return
	}
	now := time.Now()
	a.simMu.Lock()
	defer a.simMu.Unlock()
	st := &a.simTrack
	st.pendingUnreadable = 0
	a.ensureSessionLocked(now)

	// Already stable on this exact SIM: refresh identity metadata only.
	if st.state == "stable" && st.activeSIM != nil && st.activeSIM.ICCID == iccid {
		sim, err := a.store.EnsureSIM(context.Background(), localstore.SIMIdentity{
			ICCID: iccid, IMSI: imsi, Operator: operator,
		})
		if err != nil {
			log.Printf("sim identity refresh failed: %v", err)
			return
		}
		st.activeSIM = &sim
		st.candidateCount = 0
		st.candidateICCID = ""
		return
	}

	// Candidate change: require two matching observations before confirming a
	// different SIM. The first read from a never-seen SIM can confirm at once.
	if st.candidateICCID == iccid {
		st.candidateCount++
	} else {
		st.candidateICCID = iccid
		st.candidateIMSI = imsi
		st.candidateOperator = operator
		st.candidateCount = 1
	}
	// While switching, the module reports the old SIM until reboot completes;
	// also require two reads before accepting any result there.
	require := 2
	if st.activeSIM == nil && st.state != "switching" && st.sessionID != 0 && st.sessionStarted.IsZero() {
		require = 1
	}
	if st.activeSIM == nil && st.state == "unknown" && !st.sessionExcludeOld {
		require = 1
	}
	if st.candidateCount < require {
		// Immediately stop attributing new events to the old SIM when a
		// different ICCID is observed, so messages read in this window are
		// held against the observation session rather than the old SIM.
		if st.state == "stable" && st.activeSIM != nil && st.activeSIM.ICCID != iccid {
			if err := a.store.EndSession(context.Background(), st.sessionID, now, "sim_identity_changed"); err != nil {
				log.Printf("sim session end failed: %v", err)
			}
			a.startSessionLocked(nil, now, true, "unknown")
		}
		return
	}

	sim, err := a.store.EnsureSIM(context.Background(), localstore.SIMIdentity{
		ICCID: iccid, IMSI: st.candidateIMSI, Operator: st.candidateOperator,
		EID: st.candidateEID, ProfileName: st.candidateProfile, IsESIM: st.candidateESIM,
	})
	if err != nil {
		log.Printf("sim ensure failed: %v", err)
		return
	}

	ctx := context.Background()
	switch {
	case st.state == "switching":
		if st.switchExpected != "" && st.switchExpected != sim.ICCID {
			log.Printf("eSIM switch expected %s but module reports %s; trusting module readback", st.switchExpected, sim.ICCID)
		}
		if err := a.store.ConfirmSession(ctx, st.sessionID, sim.ID, now); err != nil {
			log.Printf("sim session confirm failed: %v", err)
		}
		st.state = "stable"
		st.switchExpected = ""
	case st.activeSIM != nil && st.activeSIM.ICCID == sim.ICCID:
		// Returned to the same SIM after unavailable window: attribute the
		// observed window back to this SIM.
		if err := a.store.ConfirmSession(ctx, st.sessionID, sim.ID, now); err != nil {
			log.Printf("sim session confirm failed: %v", err)
		}
		st.state = "stable"
	case st.activeSIM == nil:
		if err := a.store.ConfirmSession(ctx, st.sessionID, sim.ID, now); err != nil {
			log.Printf("sim session confirm failed: %v", err)
		}
		st.state = "stable"
	default:
		// Confirmed a different SIM. The new session was already opened when
		// the identity change was first observed with excludeOld=true.
		if st.sessionExcludeOld {
			if err := a.store.ConfirmSession(ctx, st.sessionID, sim.ID, now); err != nil {
				log.Printf("sim session confirm failed: %v", err)
			}
		} else {
			if err := a.store.EndSession(ctx, st.sessionID, now, "sim_changed"); err != nil {
				log.Printf("sim session end failed: %v", err)
			}
			a.startSessionLocked(nil, now, true, "unknown")
			if err := a.store.ConfirmSession(ctx, a.simTrack.sessionID, sim.ID, now); err != nil {
				log.Printf("sim session confirm failed: %v", err)
			}
		}
		st.state = "stable"
	}
	if st.sessionID == 0 || st.sessionStarted.IsZero() {
		// Should not happen; ensure a stable session exists.
		a.startSessionLocked(&sim.ID, now, false, "stable")
	}
	st.activeSIM = &sim
	st.candidateICCID = ""
	st.candidateCount = 0
	log.Printf("active SIM resolved: iccid=...%s imsi_present=%t operator=%q", last4(sim.ICCID), sim.IMSI != "", sim.Operator)
}

func last4(v string) string {
	if len(v) <= 4 {
		return v
	}
	return v[len(v)-4:]
}

func (a *app) observeSIMFromStatus(status modem.DeviceStatus) {
	if a.store == nil || a.demo {
		return
	}
	if !status.SimInserted || localstore.NormalizeICCID(status.ICCID) == "" {
		a.observeSIMUnavailable()
		return
	}
	a.observeSIMIdentity(status.ICCID, status.IMSI, status.Operator)
}

// refreshSIMIdentity reads the currently active SIM directly over USB AT so
// SMS polling does not depend on the UI polling /api/status.
func (a *app) refreshSIMIdentity() {
	if a.demo || a.store == nil || a.usbAT == nil {
		return
	}
	cpinResp, err := a.usbAT.Command("AT+CPIN?", 3*time.Second)
	if err != nil {
		return
	}
	if !strings.Contains(strings.ToUpper(cpinResp), "READY") {
		a.observeSIMUnavailable()
		return
	}
	qccidResp, err := a.usbAT.Command("AT+QCCID", 3*time.Second)
	if err != nil {
		return
	}
	iccid := parseUSBATPrefixed(qccidResp, "+QCCID:")
	if localstore.NormalizeICCID(iccid) == "" {
		a.observeSIMUnavailable()
		return
	}
	cimiResp, _ := a.usbAT.Command("AT+CIMI", 3*time.Second)
	imsi := parseUSBATIMSI(cimiResp)
	copsResp, _ := a.usbAT.Command("AT+COPS?", 3*time.Second)
	operator := modem.NormalizeServingOperatorName(parseUSBATOperator(copsResp), imsi)
	a.observeSIMIdentity(iccid, imsi, operator)
}

func (a *app) beginSIMSwitch(targetICCID string) {
	if a.store == nil {
		return
	}
	now := time.Now()
	a.simMu.Lock()
	defer a.simMu.Unlock()
	st := &a.simTrack
	if st.sessionID != 0 {
		if err := a.store.EndSession(context.Background(), st.sessionID, now, "sim_switch"); err != nil {
			log.Printf("sim session end before switch failed: %v", err)
		}
	}
	st.candidateICCID = ""
	st.candidateCount = 0
	st.pendingUnreadable = 0
	st.switchExpected = localstore.NormalizeICCID(targetICCID)
	a.startSessionLocked(nil, now, true, "switching")
}

func (a *app) recordESIMProfileInfo(iccid, name, eid string) {
	if a.store == nil || strings.TrimSpace(iccid) == "" {
		return
	}
	sim, err := a.store.EnsureSIM(context.Background(), localstore.SIMIdentity{
		ICCID: iccid, ProfileName: name, EID: eid, IsESIM: true,
	})
	if err != nil {
		log.Printf("record eSIM profile info failed: %v", err)
		return
	}
	a.simMu.Lock()
	defer a.simMu.Unlock()
	if a.simTrack.activeSIM != nil && a.simTrack.activeSIM.ICCID == sim.ICCID {
		a.simTrack.activeSIM = &sim
	}
}

func (a *app) cacheSIMOwnNumber(number string) {
	number = strings.TrimSpace(number)
	if a.store == nil || number == "" {
		return
	}
	a.simMu.Lock()
	sim := a.simTrack.activeSIM
	a.simMu.Unlock()
	if sim == nil {
		return
	}
	if err := a.store.SetSIMOwnNumber(context.Background(), sim.ID, number); err != nil {
		log.Printf("cache own number failed: %v", err)
		return
	}
	a.simMu.Lock()
	if a.simTrack.activeSIM != nil && a.simTrack.activeSIM.ID == sim.ID {
		a.simTrack.activeSIM.OwnNumber = number
	}
	a.simMu.Unlock()
}

func (a *app) simTrackerSnapshot() (activeID *int64, state string) {
	a.simMu.Lock()
	defer a.simMu.Unlock()
	state = a.simTrack.state
	if state == "stable" && a.simTrack.activeSIM != nil {
		id := a.simTrack.activeSIM.ID
		activeID = &id
	}
	return
}

// ---- SIM API ----

func (a *app) listSIMsAPI(w http.ResponseWriter, _ *http.Request) {
	if a.store == nil {
		writeJSON(w, http.StatusOK, map[string]any{"sims": []localstore.SIM{}, "active_sim_id": nil, "state": "unavailable"})
		return
	}
	sims, err := a.store.ListSIMs(context.Background())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	activeID, state := a.simTrackerSnapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"sims": sims, "active_sim_id": activeID, "state": state,
	})
}

func (a *app) updateSIMAPI(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		writeError(w, http.StatusServiceUnavailable, "local store unavailable")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid sim id")
		return
	}
	var body struct {
		DisplayName string `json:"display_name"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := a.store.SetSIMDisplayName(context.Background(), id, body.DisplayName); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sim, err := a.store.GetSIM(context.Background(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "SIM 不存在")
		return
	}
	a.simMu.Lock()
	if a.simTrack.activeSIM != nil && a.simTrack.activeSIM.ID == id {
		a.simTrack.activeSIM = &sim
	}
	a.simMu.Unlock()
	writeJSON(w, http.StatusOK, sim)
}

// ---- messages ----

func parseSimFilter(r *http.Request) (simID *int64, unknown bool, err error) {
	q := r.URL.Query()
	if q.Get("unknown") == "1" || strings.EqualFold(q.Get("sim_id"), "unknown") {
		return nil, true, nil
	}
	raw := strings.TrimSpace(q.Get("sim_id"))
	if raw == "" {
		return nil, false, nil
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return nil, false, fmt.Errorf("invalid sim_id")
	}
	return &id, false, nil
}

func parseTimeParam(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05Z0700"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t
		}
	}
	if ms, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return time.UnixMilli(ms).UTC()
	}
	return time.Time{}
}

func (a *app) listMessageThreadsAPI(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		writeJSON(w, http.StatusOK, map[string]any{"threads": []localstore.ThreadSummary{}})
		return
	}
	simID, unknown, err := parseSimFilter(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	threads, err := a.store.ListMessageThreads(context.Background(), localstore.ThreadFilter{
		SimID: simID, UnknownSim: unknown, Limit: limit,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"threads": threads})
}

func (a *app) messageThreadAPI(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		writeJSON(w, http.StatusOK, map[string]any{"messages": []localstore.Message{}, "has_more": false})
		return
	}
	peer := strings.TrimSpace(r.URL.Query().Get("peer"))
	if peer == "" {
		writeError(w, http.StatusBadRequest, "peer is required")
		return
	}
	norm := localstore.NormalizePhone(peer)
	if norm == "" {
		norm = peer
	}
	simID, unknown, err := parseSimFilter(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if simID == nil && !unknown && strings.TrimSpace(r.URL.Query().Get("sim_id")) == "" {
		// A thread always belongs to either a SIM or the unknown group.
		unknown = true
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	messages, hasMore, err := a.store.ThreadMessages(context.Background(), localstore.ThreadQuery{
		SimID: simID, UnknownSim: unknown, PeerNormalized: norm,
		Before: parseTimeParam(r.URL.Query().Get("before")), Limit: limit,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": messages, "has_more": hasMore})
}

func (a *app) markMessageThreadReadAPI(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		writeJSON(w, http.StatusOK, map[string]any{"marked": 0})
		return
	}
	var body struct {
		SimID      *int64 `json:"sim_id"`
		UnknownSim bool   `json:"unknown_sim"`
		Peer       string `json:"peer"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	peer := localstore.NormalizePhone(body.Peer)
	if peer == "" {
		peer = strings.TrimSpace(body.Peer)
	}
	if peer == "" {
		writeError(w, http.StatusBadRequest, "peer is required")
		return
	}
	marked, err := a.store.MarkThreadRead(context.Background(), body.SimID, body.UnknownSim, peer, time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"marked": marked})
}

func (a *app) messageChangesAPI(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		writeJSON(w, http.StatusOK, map[string]any{"messages": []localstore.Message{}, "server_time": time.Now()})
		return
	}
	after := parseTimeParam(r.URL.Query().Get("after"))
	if after.IsZero() {
		after = time.Unix(0, 0)
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	messages, err := a.store.MessagesChangedAfter(context.Background(), after, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": messages, "server_time": time.Now()})
}

func (a *app) sendMessageAPI(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Phone           string `json:"phone"`
		Message         string `json:"message"`
		ClientRequestID string `json:"client_request_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	phone := strings.TrimSpace(body.Phone)
	message := strings.TrimSpace(body.Message)
	if phone == "" || message == "" {
		writeError(w, http.StatusBadRequest, "phone and message are required")
		return
	}
	if body.ClientRequestID == "" {
		body.ClientRequestID = randomRequestID()
	}
	now := time.Now()
	code := extractSMSCode(message)
	simID, sessionID, attributable := a.eventSIMForTime(now)
	var messageID string
	saved := false
	if a.store != nil {
		msg, existed, err := a.store.BeginOutgoingMessage(context.Background(), localstore.OutgoingMessageInput{
			SimID: simID, SessionID: sessionID, PeerRaw: phone,
			Body: message, Code: code, ClientRequestID: body.ClientRequestID, Attributable: attributable,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if existed {
			// Idempotent replay. Never send a second SMS for the same key.
			writeJSON(w, http.StatusOK, map[string]any{
				"sent": msg.Status == "submitted", "duplicate": true,
				"segments": msg.Segments, "message": msg,
			})
			return
		}
		messageID = msg.ID
		saved = true
	}

	var segments int
	var sendErr error
	if a.demo {
		segments = 1
	} else {
		segments, sendErr = a.sendTextSMS(phone, message)
	}
	if sendErr != nil {
		var msg localstore.Message
		if saved {
			msg, _ = a.store.FinishOutgoingMessage(context.Background(), messageID, "failed", sendErr.Error(), segments)
		}
		writeErrorWithExtra(w, http.StatusBadGateway, sendErr.Error(), map[string]any{"message": msg})
		return
	}
	var msg localstore.Message
	if saved {
		msg, _ = a.store.FinishOutgoingMessage(context.Background(), messageID, "submitted", "", segments)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sent": true, "segments": segments, "message": msg,
	})
}

func writeErrorWithExtra(w http.ResponseWriter, status int, message string, extra map[string]any) {
	payload := map[string]any{"error": message}
	for k, v := range extra {
		payload[k] = v
	}
	writeJSON(w, status, payload)
}

func (a *app) deleteMessagesAPI(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		writeJSON(w, http.StatusOK, map[string]any{"deleted": 0})
		return
	}
	var body struct {
		Scope      string   `json:"scope"`
		SimID      *int64   `json:"sim_id"`
		UnknownSim bool     `json:"unknown_sim"`
		IDs        []string `json:"ids"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ctx := context.Background()
	var deleted int64
	var err error
	switch body.Scope {
	case "ids":
		deleted, err = a.store.DeleteMessagesByIDs(ctx, body.IDs, "user_delete")
	case "all":
		deleted, err = a.store.ClearMessageHistory(ctx, nil, false, "user_clear_local")
	case "sim":
		if body.SimID == nil {
			writeError(w, http.StatusBadRequest, "sim_id is required")
			return
		}
		deleted, err = a.store.ClearMessageHistory(ctx, body.SimID, false, "user_clear_local")
	case "unknown":
		deleted, err = a.store.ClearMessageHistory(ctx, nil, true, "user_clear_local")
	default:
		writeError(w, http.StatusBadRequest, "scope must be ids, all, sim or unknown")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

// ---- persistence helpers used by the pollers ----

func (a *app) mergeSMSWithStore(messages []receivedSMS) (newCount int, total int) {
	ctx := context.Background()
	for _, item := range messages {
		code := item.Code
		if code == "" {
			code = extractSMSCode(item.Content)
		}
		simID, sessionID, attributable := a.eventSIMForTime(item.Timestamp)
		input := localstore.IncomingMessageInput{
			SimID: simID, SessionID: sessionID,
			PeerRaw: item.Sender, Body: item.Content, Code: code,
			Source: "module_import", SourceRef: item.sourceRef,
			DedupeKey:  localstore.MessageDedupeKey(item.Sender, item.Content, item.Timestamp),
			Segments:   item.Segments,
			OccurredAt: item.Timestamp, Attributable: attributable,
			ClearPendingKey: item.pendingKey,
		}
		_, inserted, tombstoned, err := a.store.InsertIncomingMessage(ctx, input)
		if err != nil {
			log.Printf("SMS persist failed: %v", err)
			continue
		}
		if inserted {
			newCount++
		} else if item.pendingKey != nil {
			// Duplicate or locally deleted long SMS: fragments were already
			// reassembled and must not keep blocking module cleanup.
			_ = a.store.ClearPendingSegments(ctx, *item.pendingKey)
		}
		_ = tombstoned
	}
	if n, err := a.store.CountMessages(ctx); err == nil {
		total = n
	}
	return newCount, total
}

func (a *app) persistAutoCleanupSetting(enabled bool) {
	if a.store == nil {
		return
	}
	value := "0"
	if enabled {
		value = "1"
	}
	if err := a.store.SetMeta(context.Background(), "auto_cleanup_me", value); err != nil {
		log.Printf("persist auto cleanup setting failed: %v", err)
	}
}

func (a *app) legacyInboundFromStore() ([]receivedSMS, bool) {
	if a.store == nil {
		return nil, false
	}
	items, err := a.store.ListInboundMessages(context.Background(), 500)
	if err != nil {
		log.Printf("list inbound messages failed: %v", err)
		return []receivedSMS{}, true
	}
	out := make([]receivedSMS, 0, len(items))
	for _, m := range items {
		out = append(out, receivedSMS{
			Sender: m.PeerRaw, Content: m.Body, Code: m.Code, Timestamp: m.OccurredAt,
			Segments: m.Segments,
		})
	}
	return out, true
}

// unused guard to keep errors import if future edits remove a branch.
var _ = errors.New

// drainModuleSMSForSIMSwitch reads and persists module SMS while the old SIM
// is still active, immediately before an eUICC profile switch.
func (a *app) drainModuleSMSForSIMSwitch() {
	if a.store == nil || a.demo || a.usbAT == nil {
		return
	}
	a.smsOperationMu.Lock()
	defer a.smsOperationMu.Unlock()
	if err := a.ensureUSBAT(); err != nil {
		log.Printf("pre-switch SMS drain skipped: %v", err)
		return
	}
	a.refreshSIMIdentity()
	messages, err := a.readUSBATSMS()
	if err != nil {
		log.Printf("pre-switch SMS drain failed: %v", err)
		return
	}
	if len(messages) > 0 {
		a.mergeSMS(messages)
	}
}
