package main

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iniwex5/vohive/internal/localstore"
)

func (a *app) listContactsAPI(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		writeJSON(w, http.StatusOK, map[string]any{"contacts": []localstore.Contact{}})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	contacts, err := a.store.ListContacts(context.Background(), r.URL.Query().Get("query"), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"contacts": contacts})
}

func (a *app) createContactAPI(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		writeError(w, http.StatusServiceUnavailable, "local store unavailable")
		return
	}
	var body localstore.ContactInput
	if !decodeJSON(w, r, &body) {
		return
	}
	contact, err := a.store.CreateContact(context.Background(), body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, contact)
}

func (a *app) updateContactAPI(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		writeError(w, http.StatusServiceUnavailable, "local store unavailable")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "contact id is required")
		return
	}
	var body localstore.ContactInput
	if !decodeJSON(w, r, &body) {
		return
	}
	contact, err := a.store.UpdateContact(context.Background(), id, body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, contact)
}

func (a *app) deleteContactAPI(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		writeError(w, http.StatusServiceUnavailable, "local store unavailable")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	deleted, err := a.store.DeleteContact(context.Background(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !deleted {
		writeError(w, http.StatusNotFound, "contact not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (a *app) resolveContactAPI(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		writeJSON(w, http.StatusOK, map[string]any{"contact": nil})
		return
	}
	number := strings.TrimSpace(r.URL.Query().Get("number"))
	if number == "" {
		writeError(w, http.StatusBadRequest, "number is required")
		return
	}
	contact, err := a.store.ResolveContact(context.Background(), number)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"contact": contact})
}

func (a *app) syncSystemContactsAPI(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		writeError(w, http.StatusServiceUnavailable, "local store unavailable")
		return
	}
	var body struct {
		Contacts []localstore.SystemContact `json:"contacts"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	result, err := a.store.SyncSystemContacts(context.Background(), body.Contacts)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// ---- SIM / module phonebook ----

var cpbsStatusPattern = regexp.MustCompile(`\+CPBS:\s*"[^"]*",(\d+),(\d+)`)

func parsePhonebookStatus(resp string) (used, total int, err error) {
	match := cpbsStatusPattern.FindStringSubmatch(resp)
	if len(match) != 3 {
		return 0, 0, fmt.Errorf("通讯录容量未返回")
	}
	used, err = strconv.Atoi(match[1])
	if err != nil {
		return 0, 0, err
	}
	total, err = strconv.Atoi(match[2])
	return used, total, err
}

func (a *app) readPhonebookStorage(storage string) (entries []modulePhonebookEntry, used, total int, err error) {
	if _, err = a.runATOK(fmt.Sprintf(`AT+CPBS="%s"`, storage), 6*time.Second); err != nil {
		return nil, 0, 0, fmt.Errorf("选择 %s 存储失败: %w", storage, err)
	}
	statusResp, err := a.runATOK("AT+CPBS?", 6*time.Second)
	if err != nil {
		return nil, 0, 0, err
	}
	used, total, err = parsePhonebookStatus(statusResp)
	if err != nil {
		return nil, 0, 0, err
	}
	if used == 0 || total == 0 {
		return []modulePhonebookEntry{}, used, total, nil
	}
	response, err := a.runATOK(fmt.Sprintf("AT+CPBR=1,%d", total), 20*time.Second)
	if err != nil {
		return nil, used, total, err
	}
	return parseMEPhonebookEntries(response), used, total, nil
}

type simPhonebookStorageResult struct {
	Storage string                              `json:"storage"`
	Used    int                                 `json:"used"`
	Total   int                                 `json:"total"`
	Import  localstore.SIMPhonebookImportResult `json:"import"`
}

func (a *app) importSIMPhonebookAPI(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		writeError(w, http.StatusServiceUnavailable, "local store unavailable")
		return
	}
	var body struct {
		Storage string `json:"storage"`
	}
	if r.ContentLength != 0 {
		if !decodeJSON(w, r, &body) {
			return
		}
	}
	storage := strings.ToUpper(strings.TrimSpace(body.Storage))
	if storage == "" {
		storage = "all"
	}
	var storages []string
	switch storage {
	case "all":
		storages = []string{"SM", "ME"}
	case "SM", "ME":
		storages = []string{storage}
	default:
		writeError(w, http.StatusBadRequest, "storage must be SM, ME or all")
		return
	}
	if a.demo {
		writeJSON(w, http.StatusOK, map[string]any{"storages": []simPhonebookStorageResult{}})
		return
	}
	if err := a.ensureUSBAT(); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	a.smsOperationMu.Lock()
	defer a.smsOperationMu.Unlock()
	a.refreshSIMIdentity()

	a.simMu.Lock()
	var simID *int64
	iccid := ""
	if a.simTrack.activeSIM != nil {
		id := a.simTrack.activeSIM.ID
		simID = &id
		iccid = a.simTrack.activeSIM.ICCID
	}
	a.simMu.Unlock()

	results := make([]simPhonebookStorageResult, 0, len(storages))
	for _, mem := range storages {
		entries, used, total, err := a.readPhonebookStorage(mem)
		if err != nil {
			writeError(w, http.StatusBadGateway, fmt.Sprintf("读取 %s 电话本失败: %v", mem, err))
			return
		}
		pbEntries := make([]localstore.PhonebookEntry, 0, len(entries))
		for _, e := range entries {
			pbEntries = append(pbEntries, localstore.PhonebookEntry{
				Index: e.Index, Name: e.Text, Number: e.Number, Text: e.Text,
			})
		}
		ownerKey := iccid
		if mem == "ME" {
			ownerKey = "module"
		}
		if ownerKey == "" {
			ownerKey = "unknown"
		}
		res, err := a.store.SaveSIMPhonebookAndImport(context.Background(), simID, ownerKey, mem, pbEntries)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		results = append(results, simPhonebookStorageResult{Storage: mem, Used: used, Total: total, Import: res})
	}
	writeJSON(w, http.StatusOK, map[string]any{"storages": results})
}

type simPhonebookWriteItem struct {
	ContactID string `json:"contact_id"`
	Name      string `json:"name,omitempty"`
	Number    string `json:"number,omitempty"`
}

func sanitizePhonebookName(name string) string {
	name = strings.Map(func(r rune) rune {
		switch r {
		case '"', '\r', '\n':
			return -1
		}
		return r
	}, strings.TrimSpace(name))
	if utf8.RuneCountInString(name) > 20 {
		runes := []rune(name)
		name = string(runes[:20])
	}
	return name
}

func (a *app) exportSIMPhonebookAPI(w http.ResponseWriter, r *http.Request) {
	if a.store == nil {
		writeError(w, http.StatusServiceUnavailable, "local store unavailable")
		return
	}
	var body struct {
		Storage string                  `json:"storage"`
		Items   []simPhonebookWriteItem `json:"items"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	storage := strings.ToUpper(strings.TrimSpace(body.Storage))
	if storage != "SM" && storage != "ME" {
		writeError(w, http.StatusBadRequest, "storage must be SM or ME")
		return
	}
	if len(body.Items) == 0 {
		writeError(w, http.StatusBadRequest, "items is required")
		return
	}
	type writeItem struct {
		name   string
		number string
	}
	items := make([]writeItem, 0, len(body.Items))
	seen := make(map[string]bool)
	for _, item := range body.Items {
		name := strings.TrimSpace(item.Name)
		number := ""
		if strings.TrimSpace(item.ContactID) != "" {
			contact, err := a.store.GetContact(context.Background(), strings.TrimSpace(item.ContactID))
			if err != nil {
				writeError(w, http.StatusNotFound, "联系人不存在")
				return
			}
			if name == "" {
				name = contact.Name
			}
			if len(contact.Phones) > 0 {
				number = contact.Phones[0]
			}
		}
		if strings.TrimSpace(item.Number) != "" {
			number = item.Number
		}
		number = strings.TrimSpace(number)
		if number == "" {
			writeError(w, http.StatusBadRequest, "联系人没有可用号码")
			return
		}
		valid := true
		for _, c := range number {
			if !(c >= '0' && c <= '9') && c != '+' && c != '*' && c != '#' {
				valid = false
				break
			}
		}
		if !valid {
			writeError(w, http.StatusBadRequest, "号码包含不支持写入电话本的字符")
			return
		}
		name = sanitizePhonebookName(name)
		if name == "" {
			name = number
		}
		key := name + "\x00" + number
		if seen[key] {
			continue
		}
		seen[key] = true
		items = append(items, writeItem{name: name, number: number})
	}

	if a.demo {
		writeJSON(w, http.StatusOK, map[string]any{"written": len(items), "storage": storage, "indices": []int{}})
		return
	}
	if err := a.ensureUSBAT(); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	a.smsOperationMu.Lock()
	defer a.smsOperationMu.Unlock()
	a.refreshSIMIdentity()

	entries, _, total, err := a.readPhonebookStorage(storage)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if total <= 0 {
		writeError(w, http.StatusConflict, "当前存储不可写或容量为 0")
		return
	}
	occupied := make(map[int]bool, len(entries))
	for _, entry := range entries {
		occupied[entry.Index] = true
	}
	free := make([]int, 0)
	for i := 1; i <= total && len(free) < len(items); i++ {
		if !occupied[i] {
			free = append(free, i)
		}
	}
	if len(free) < len(items) {
		writeError(w, http.StatusConflict, fmt.Sprintf("%s 存储空间不足：需要 %d 个空位，仅有 %d 个", storage, len(items), len(free)))
		return
	}
	// Re-select storage after capacity probing before writing.
	if _, err := a.runATOK(fmt.Sprintf(`AT+CPBS="%s"`, storage), 6*time.Second); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	indices := make([]int, 0, len(items))
	for i, item := range items {
		index := free[i]
		command := fmt.Sprintf(`AT+CPBW=%d,"%s",129,"%s"`, index, item.number, item.name)
		if _, err := a.runATOK(command, 10*time.Second); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{
				"error":   fmt.Sprintf("写入第 %d 个联系人失败: %v", i+1, err),
				"indices": indices,
			})
			return
		}
		indices = append(indices, index)
	}
	// Refresh the snapshot after writing so card contents stay in sync.
	if refreshed, _, _, readErr := a.readPhonebookStorage(storage); readErr == nil {
		a.simMu.Lock()
		var simID *int64
		iccid := ""
		if a.simTrack.activeSIM != nil {
			id := a.simTrack.activeSIM.ID
			simID = &id
			iccid = a.simTrack.activeSIM.ICCID
		}
		a.simMu.Unlock()
		ownerKey := iccid
		if storage == "ME" {
			ownerKey = "module"
		}
		if ownerKey == "" {
			ownerKey = "unknown"
		}
		pbEntries := make([]localstore.PhonebookEntry, 0, len(refreshed))
		for _, e := range refreshed {
			pbEntries = append(pbEntries, localstore.PhonebookEntry{Index: e.Index, Name: e.Text, Number: e.Number, Text: e.Text})
		}
		_, _ = a.store.SaveSIMPhonebookAndImport(context.Background(), simID, ownerKey, storage, pbEntries)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"written": len(indices), "storage": storage, "indices": indices, "time": time.Now(),
	})
}
