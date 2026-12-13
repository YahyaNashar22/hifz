package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
)

func testApp(t *testing.T) (*app, http.Handler) {
	t.Helper()
	db, err := openDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	a := &app{db: db}
	return a, a.routes()
}

func request(t *testing.T, h http.Handler, method, path string, body any, want int, dest any) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: status %d, want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	if dest != nil {
		if err := json.Unmarshal(w.Body.Bytes(), dest); err != nil {
			t.Fatal(err)
		}
	}
}

func addTestPerson(t *testing.T, h http.Handler) person {
	t.Helper()
	var p person
	request(t, h, "POST", "/api/people", map[string]string{"name": "مريم"}, 201, &p)
	return p
}

func inputFrom(e entry) entryInput {
	return entryInput{PersonID: e.PersonID, Surah: e.Surah, Status: e.Status, TargetDate: e.TargetDate, Notes: e.Notes, UpdatedAt: e.UpdatedAt}
}

func TestJourneyLifecycleAndHistory(t *testing.T) {
	_, h := testApp(t)
	p := addTestPerson(t, h)
	var e entry
	in := entryInput{PersonID: p.ID, Surah: 67, Status: "upcoming", TargetDate: "2027-01-15", Notes: "Ayahs 1–10"}
	request(t, h, "POST", "/api/entries", in, 201, &e)
	if e.StartedAt != "" || e.CompletedAt != "" || e.CreatedAt == "" {
		t.Fatal("wrong initial timestamps")
	}
	in = inputFrom(e)
	in.Status = "memorizing"
	request(t, h, "PUT", "/api/entries/1", in, 200, &e)
	started := e.StartedAt
	if started == "" || e.CompletedAt != "" {
		t.Fatal("missing started timestamp")
	}
	in = inputFrom(e)
	in.Status = "memorized"
	request(t, h, "PUT", "/api/entries/1", in, 200, &e)
	if e.StartedAt != started || e.CompletedAt == "" {
		t.Fatal("wrong completed timestamps")
	}
	completed := e.CompletedAt
	in = inputFrom(e)
	in.Notes = "Revision on Fridays"
	request(t, h, "PUT", "/api/entries/1", in, 200, &e)
	if e.CompletedAt != completed {
		t.Fatal("editing notes changed completion timestamp")
	}
	in = inputFrom(e)
	in.Status = "memorizing"
	request(t, h, "PUT", "/api/entries/1", in, 200, &e)
	if e.CompletedAt != "" || e.StartedAt != started {
		t.Fatal("wrong timestamps when resuming memorization")
	}
	var state struct {
		People  []person
		Entries []entry
		Events  []event
		Surahs  []surah
	}
	request(t, h, "GET", "/api/state", nil, 200, &state)
	if len(state.People) != 1 || len(state.Entries) != 1 || len(state.Events) != 6 || len(state.Surahs) != 114 {
		t.Fatalf("incorrect state counts: %+v", state)
	}
	request(t, h, "DELETE", "/api/entries/1", map[string]string{"updated_at": e.UpdatedAt}, 200, nil)
	request(t, h, "GET", "/api/state", nil, 200, &state)
	if len(state.Entries) != 0 || state.Events[0].Message != "Removed from the plan" {
		t.Fatal("missing deletion history")
	}
}

func TestPersistenceAndCascade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "persistent.db")
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	a := &app{db: db}
	p := addTestPerson(t, a.routes())
	request(t, a.routes(), "POST", "/api/entries", entryInput{PersonID: p.ID, Surah: 1, Status: "memorized"}, 201, nil)
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a = &app{db: db}
	h := a.routes()
	var state struct {
		People  []person
		Entries []entry
		Events  []event
	}
	request(t, h, "GET", "/api/state", nil, 200, &state)
	if len(state.People) != 1 || len(state.Entries) != 1 || state.Entries[0].CompletedAt == "" {
		t.Fatal("data did not survive reopening the database")
	}
	request(t, h, "PATCH", "/api/people/1", map[string]string{"name": "Maryam"}, 200, nil)
	request(t, h, "DELETE", "/api/people/1", map[string]string{}, 200, nil)
	request(t, h, "GET", "/api/state", nil, 200, &state)
	if len(state.People) != 0 || len(state.Entries) != 0 || len(state.Events) != 0 {
		t.Fatal("person deletion did not cascade")
	}
}

func TestValidationAndDuplicates(t *testing.T) {
	_, h := testApp(t)
	p := addTestPerson(t, h)
	request(t, h, "POST", "/api/people", map[string]string{"name": "  "}, 400, nil)
	valid := entryInput{PersonID: p.ID, Surah: 114, Status: "upcoming"}
	for _, mutate := range []func(*entryInput){
		func(in *entryInput) { in.Surah = 0 }, func(in *entryInput) { in.Surah = 115 },
		func(in *entryInput) { in.Status = "other" }, func(in *entryInput) { in.TargetDate = "2026-02-30" },
		func(in *entryInput) { in.TargetDate = "tomorrow" },
	} {
		in := valid
		mutate(&in)
		request(t, h, "POST", "/api/entries", in, 400, nil)
	}
	missing := valid
	missing.PersonID = 999
	request(t, h, "POST", "/api/entries", missing, 404, nil)
	request(t, h, "POST", "/api/entries", valid, 201, nil)
	request(t, h, "POST", "/api/entries", valid, 409, nil)
	request(t, h, "PUT", "/api/entries/999", valid, 404, nil)
	request(t, h, "DELETE", "/api/people/999", map[string]string{}, 404, nil)
}

func TestConflictingSharedEdits(t *testing.T) {
	_, h := testApp(t)
	p := addTestPerson(t, h)
	var e entry
	request(t, h, "POST", "/api/entries", entryInput{PersonID: p.ID, Surah: 112, Status: "upcoming"}, 201, &e)
	in := inputFrom(e)
	in.Status = "memorizing"
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	statuses := make(chan int, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest("PUT", "/api/entries/1", bytes.NewReader(raw))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			statuses <- w.Code
		}()
	}
	wg.Wait()
	close(statuses)
	got := map[int]int{}
	for code := range statuses {
		got[code]++
	}
	if got[200] != 1 || got[409] != 1 {
		t.Fatalf("want one saved edit and one conflict: %v", got)
	}
	request(t, h, "DELETE", "/api/entries/1", map[string]string{"updated_at": e.UpdatedAt}, 409, nil)
}

func TestBrowserWriteProtectionAndStaticAssets(t *testing.T) {
	_, h := testApp(t)
	for _, origin := range []string{"https://other.example", "null"} {
		r := httptest.NewRequest("POST", "http://example.com/api/people", bytes.NewBufferString(`{"name":"Test"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("origin %s was accepted: %d", origin, w.Code)
		}
	}
	r := httptest.NewRequest("POST", "/api/people", bytes.NewBufferString(`{"name":"Test"}`))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 415 {
		t.Fatal("accepted a write without JSON content type")
	}
	for _, path := range []string{"/", "/style.css", "/app.js", "/icon.svg", "/healthz"} {
		r = httptest.NewRequest("GET", path, nil)
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("Content-Security-Policy") == "" {
			t.Fatalf("asset %s unavailable or missing security headers", path)
		}
	}
}

func TestMissingEntryIsNotSaved(t *testing.T) {
	a, h := testApp(t)
	p := addTestPerson(t, h)
	var e entry
	request(t, h, "POST", "/api/entries", entryInput{PersonID: p.ID, Surah: 113, Status: "upcoming"}, 201, &e)
	request(t, h, "DELETE", "/api/entries/1", map[string]string{"updated_at": e.UpdatedAt}, 200, nil)
	request(t, h, "PUT", "/api/entries/1", inputFrom(e), 404, nil)
	var id int
	if err := a.db.QueryRow("SELECT id FROM entries WHERE id=1").Scan(&id); err != sql.ErrNoRows {
		t.Fatalf("deleted entry was restored: %v", err)
	}
}
