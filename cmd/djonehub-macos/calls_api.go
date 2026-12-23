package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/iniwex5/vohive/internal/localstore"
)

func (a *app) persistCallRecord(rec callRecord) {
	if a.store == nil {
		return
	}
	simID := rec.SimID
	if !rec.attributable {
		simID = nil
	}
	err := a.store.UpsertCall(context.Background(), localstore.Call{
		ID: rec.ID, SimID: simID, SessionID: rec.sessionID, Index: rec.Index,
		Direction: rec.Direction, State: rec.State, Number: rec.Number,
		StartedAt: rec.StartedAt, UpdatedAt: rec.UpdatedAt, EndedAt: rec.EndedAt,
		Missed: rec.Missed, Interrupted: rec.Interrupted, Attributable: rec.attributable,
	})
	if err != nil {
		log.Printf("persist call %s failed: %v", rec.ID, err)
	}
}

func callRecordFromStore(c localstore.Call) callRecord {
	sessionID := c.SessionID
	return callRecord{
		ID: c.ID, Index: c.Index, Direction: c.Direction, State: c.State, Number: c.Number,
		StartedAt: c.StartedAt, UpdatedAt: c.UpdatedAt, EndedAt: c.EndedAt,
		Missed: c.Missed, SimID: c.SimID, Interrupted: c.Interrupted,
		sessionID: sessionID, attributable: c.Attributable,
	}
}

func (a *app) storedCallHistory(limit int) ([]callRecord, error) {
	if a.store == nil {
		return nil, nil
	}
	calls, err := a.store.ListCalls(context.Background(), limit)
	if err != nil {
		return nil, err
	}
	out := make([]callRecord, 0, len(calls))
	for _, c := range calls {
		if c.EndedAt == nil {
			continue
		}
		out = append(out, callRecordFromStore(c))
	}
	if out == nil {
		out = []callRecord{}
	}
	return out, nil
}

func (a *app) callHistoryAPI(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		writeJSON(w, http.StatusOK, map[string]any{"calls": []callRecord{}})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 250
	}
	calls, err := a.storedCallHistory(limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"calls": calls})
}

func (a *app) clearCallsAPI(w http.ResponseWriter, _ *http.Request) {
	var deleted int64
	if a.store != nil {
		n, err := a.store.ClearCallHistory(context.Background())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		deleted = n
	}
	a.callMu.Lock()
	a.callHistory = nil
	a.callMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

func (a *app) recordingDirectory() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Library", "Application Support", "DJOneHub", "recordings")
}

// reconcileRecordings scans the existing recordings directory and records
// metadata for WAV files. Recording files themselves remain untouched.
func (a *app) reconcileRecordings() {
	if a.store == nil {
		return
	}
	dir := a.recordingDirectory()
	if dir == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	ctx := context.Background()
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".wav") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		start := info.ModTime()
		size := info.Size()
		_, _ = a.store.UpsertRecording(ctx, localstore.Recording{
			FileName: entry.Name(), StartedAt: start, SizeBytes: &size,
			CreatedAt: info.ModTime(),
		})
	}
}

func (a *app) listRecordingsAPI(w http.ResponseWriter, _ *http.Request) {
	if a.store == nil {
		writeJSON(w, http.StatusOK, map[string]any{"recordings": []localstore.Recording{}})
		return
	}
	a.reconcileRecordings()
	items, err := a.store.ListRecordings(context.Background())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recordings": items})
}

func (a *app) registerRecordingAPI(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		writeError(w, http.StatusServiceUnavailable, "local store unavailable")
		return
	}
	var body struct {
		FileName   string    `json:"file_name"`
		CallID     string    `json:"call_id"`
		SimID      *int64    `json:"sim_id"`
		StartedAt  time.Time `json:"started_at"`
		DurationMS *int64    `json:"duration_ms"`
		SizeBytes  *int64    `json:"size_bytes"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.FileName)
	if name == "" || filepath.Base(name) != name || strings.ContainsAny(name, `/\`) {
		writeError(w, http.StatusBadRequest, "file_name must be a plain file name")
		return
	}
	if body.StartedAt.IsZero() {
		body.StartedAt = time.Now()
	}
	rec, err := a.store.UpsertRecording(context.Background(), localstore.Recording{
		CallID: strings.TrimSpace(body.CallID), SimID: body.SimID, FileName: name,
		StartedAt: body.StartedAt, DurationMS: body.DurationMS, SizeBytes: body.SizeBytes,
		CreatedAt: time.Now(),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rec)
}
