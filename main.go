package main

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

//go:embed web/*
var assets embed.FS

type app struct{ db *sql.DB }

type person struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
}

type entry struct {
	ID          int64  `json:"id"`
	PersonID    int64  `json:"person_id"`
	Surah       int    `json:"surah"`
	Status      string `json:"status"`
	TargetDate  string `json:"target_date"`
	Notes       string `json:"notes"`
	StartedAt   string `json:"started_at"`
	CompletedAt string `json:"completed_at"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

type event struct {
	ID        int64  `json:"id"`
	PersonID  int64  `json:"person_id"`
	Surah     int    `json:"surah"`
	Message   string `json:"message"`
	CreatedAt string `json:"created_at"`
}

type entryInput struct {
	PersonID   int64  `json:"person_id"`
	Surah      int    `json:"surah"`
	Status     string `json:"status"`
	TargetDate string `json:"target_date"`
	Notes      string `json:"notes"`
	UpdatedAt  string `json:"updated_at"`
}

func main() {
	dbPath := env("DB_PATH", "data/hifz.db")
	db, err := openDB(dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	a := &app{db: db}
	srv := &http.Server{Addr: env("ADDR", "127.0.0.1:8080"), Handler: a.routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 16}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			log.Printf("shutdown: %v", err)
		}
	}()
	log.Printf("Hifz is listening on %s (database: %s)", srv.Addr, dbPath)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	if ctx.Err() != nil {
		<-shutdownDone
	}
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func openDB(path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// A single connection serializes writes and keeps these pragmas on every query.
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
PRAGMA foreign_keys = ON;
PRAGMA busy_timeout = 5000;
PRAGMA journal_mode = WAL;
CREATE TABLE IF NOT EXISTS people (
 id INTEGER PRIMARY KEY, name TEXT NOT NULL CHECK(length(name) BETWEEN 1 AND 80), created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS entries (
 id INTEGER PRIMARY KEY,
 person_id INTEGER NOT NULL REFERENCES people(id) ON DELETE CASCADE,
 surah INTEGER NOT NULL CHECK(surah BETWEEN 1 AND 114),
 status TEXT NOT NULL CHECK(status IN ('upcoming','memorizing','memorized')),
 target_date TEXT NOT NULL DEFAULT '', notes TEXT NOT NULL DEFAULT '',
 started_at TEXT NOT NULL DEFAULT '', completed_at TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
 UNIQUE(person_id, surah)
);
CREATE TABLE IF NOT EXISTS events (
 id INTEGER PRIMARY KEY, person_id INTEGER NOT NULL REFERENCES people(id) ON DELETE CASCADE,
 surah INTEGER NOT NULL DEFAULT 0, message TEXT NOT NULL, created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS events_person ON events(person_id, id DESC);
PRAGMA user_version = 1;
`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/state", a.state)
	mux.HandleFunc("POST /api/people", a.addPerson)
	mux.HandleFunc("PATCH /api/people/{id}", a.renamePerson)
	mux.HandleFunc("DELETE /api/people/{id}", a.deletePerson)
	mux.HandleFunc("POST /api/entries", a.saveEntry)
	mux.HandleFunc("PUT /api/entries/{id}", a.saveEntry)
	mux.HandleFunc("DELETE /api/entries/{id}", a.deleteEntry)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := a.db.PingContext(r.Context()); err != nil {
			fail(w, 503, "Database unavailable.")
			return
		}
		respond(w, 200, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404, "API route not found.") })
	web, _ := fs.Sub(assets, "web")
	files := http.FileServer(http.FS(web))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			fail(w, http.StatusMethodNotAllowed, "Method not allowed.")
			return
		}
		files.ServeHTTP(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != "GET" && r.Method != "HEAD" {
			// No accounts or cookies. Reject browser writes originating on another site.
			origin := r.Header.Get("Origin")
			if origin != "" {
				u, err := url.Parse(origin)
				if err != nil || u.Host != r.Host || (u.Scheme != "https" && u.Scheme != "http") {
					fail(w, 403, "Cross-site request rejected.")
					return
				}
			}
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				fail(w, 403, "Cross-site request rejected.")
				return
			}
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				fail(w, 415, "Use application/json.")
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func respond(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("response: %v", err)
	}
}
func fail(w http.ResponseWriter, code int, message string) {
	respond(w, code, map[string]string{"error": message})
}
func internal(w http.ResponseWriter, err error) {
	log.Printf("database: %v", err)
	fail(w, 500, "Could not save or load data. Please try again.")
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		fail(w, 400, "Invalid request data.")
		return false
	}
	if err := d.Decode(&struct{}{}); err != io.EOF {
		fail(w, 400, "Send one JSON object.")
		return false
	}
	return true
}
func idParam(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		fail(w, 400, "Invalid ID.")
		return 0, false
	}
	return id, true
}
func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (a *app) state(w http.ResponseWriter, r *http.Request) {
	// One read transaction gives clients a consistent view during other edits.
	tx, err := a.db.BeginTx(r.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		internal(w, err)
		return
	}
	defer tx.Rollback()
	people, entries, events := []person{}, []entry{}, []event{}
	err = func() error {
		rows, err := tx.QueryContext(r.Context(), "SELECT id,name,created_at FROM people ORDER BY name COLLATE NOCASE,id")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p person
			if err := rows.Scan(&p.ID, &p.Name, &p.CreatedAt); err != nil {
				return err
			}
			people = append(people, p)
		}
		return rows.Err()
	}()
	if err != nil {
		internal(w, err)
		return
	}
	err = func() error {
		rows, err := tx.QueryContext(r.Context(), "SELECT id,person_id,surah,status,target_date,notes,started_at,completed_at,created_at,updated_at FROM entries ORDER BY surah,id")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e entry
			if err := scanEntry(rows, &e); err != nil {
				return err
			}
			entries = append(entries, e)
		}
		return rows.Err()
	}()
	if err != nil {
		internal(w, err)
		return
	}
	err = func() error {
		rows, err := tx.QueryContext(r.Context(), "SELECT id,person_id,surah,message,created_at FROM events ORDER BY id DESC LIMIT 200")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e event
			if err := rows.Scan(&e.ID, &e.PersonID, &e.Surah, &e.Message, &e.CreatedAt); err != nil {
				return err
			}
			events = append(events, e)
		}
		return rows.Err()
	}()
	if err != nil {
		internal(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		internal(w, err)
		return
	}
	respond(w, 200, map[string]any{"people": people, "entries": entries, "events": events, "surahs": surahs})
}

type scanner interface{ Scan(...any) error }

func scanEntry(row scanner, e *entry) error {
	return row.Scan(&e.ID, &e.PersonID, &e.Surah, &e.Status, &e.TargetDate, &e.Notes, &e.StartedAt, &e.CompletedAt, &e.CreatedAt, &e.UpdatedAt)
}

func (a *app) addPerson(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &input) {
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	if utf8.RuneCountInString(input.Name) < 1 || utf8.RuneCountInString(input.Name) > 80 {
		fail(w, 400, "Please enter a name of 1–80 characters.")
		return
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		internal(w, err)
		return
	}
	defer tx.Rollback()
	t := now()
	result, err := tx.ExecContext(r.Context(), "INSERT INTO people(name,created_at) VALUES(?,?)", input.Name, t)
	if err != nil {
		internal(w, err)
		return
	}
	id, err := result.LastInsertId()
	if err != nil {
		internal(w, err)
		return
	}
	if _, err = tx.ExecContext(r.Context(), "INSERT INTO events(person_id,message,created_at) VALUES(?,?,?)", id, "Joined the circle", t); err != nil {
		internal(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		internal(w, err)
		return
	}
	respond(w, 201, person{ID: id, Name: input.Name, CreatedAt: t})
}

func (a *app) renamePerson(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	var input struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &input) {
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	if utf8.RuneCountInString(input.Name) < 1 || utf8.RuneCountInString(input.Name) > 80 {
		fail(w, 400, "Please enter a name of 1–80 characters.")
		return
	}
	res, err := a.db.ExecContext(r.Context(), "UPDATE people SET name=? WHERE id=?", input.Name, id)
	if err != nil {
		internal(w, err)
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		fail(w, 404, "Person not found.")
		return
	}
	respond(w, 200, map[string]bool{"ok": true})
}

func (a *app) deletePerson(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	res, err := a.db.ExecContext(r.Context(), "DELETE FROM people WHERE id=?", id)
	if err != nil {
		internal(w, err)
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		fail(w, 404, "Person not found.")
		return
	}
	respond(w, 200, map[string]bool{"ok": true})
}

func (a *app) saveEntry(w http.ResponseWriter, r *http.Request) {
	var in entryInput
	if !decode(w, r, &in) {
		return
	}
	in.Notes = strings.TrimSpace(in.Notes)
	if in.PersonID < 1 || in.Surah < 1 || in.Surah > 114 {
		fail(w, 400, "Choose a person and a surah.")
		return
	}
	if in.Status != "upcoming" && in.Status != "memorizing" && in.Status != "memorized" {
		fail(w, 400, "Choose a valid status.")
		return
	}
	if utf8.RuneCountInString(in.Notes) > 2000 {
		fail(w, 400, "Keep notes under 2,000 characters.")
		return
	}
	if in.TargetDate != "" {
		d, err := time.Parse("2006-01-02", in.TargetDate)
		if err != nil || d.Format("2006-01-02") != in.TargetDate {
			fail(w, 400, "Use a valid target date.")
			return
		}
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		internal(w, err)
		return
	}
	defer tx.Rollback()
	var exists int
	if err = tx.QueryRowContext(r.Context(), "SELECT id FROM people WHERE id=?", in.PersonID).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Person not found. Refresh and try again.")
		return
	} else if err != nil {
		internal(w, err)
		return
	}
	e := entry{PersonID: in.PersonID, Surah: in.Surah, Status: in.Status, Notes: in.Notes, TargetDate: in.TargetDate}
	t := now()
	message := "Added as " + in.Status
	code := 201
	if r.Method == "PUT" {
		id, ok := idParam(w, r)
		if !ok {
			return
		}
		var old entry
		err = scanEntry(tx.QueryRowContext(r.Context(), "SELECT id,person_id,surah,status,target_date,notes,started_at,completed_at,created_at,updated_at FROM entries WHERE id=?", id), &old)
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 404, "This surah entry no longer exists.")
			return
		}
		if err != nil {
			internal(w, err)
			return
		}
		if in.UpdatedAt != old.UpdatedAt {
			fail(w, 409, "Someone updated this entry. Close the form, refresh, and try again.")
			return
		}
		if in.PersonID != old.PersonID || in.Surah != old.Surah {
			fail(w, 400, "A saved entry's person and surah cannot be changed.")
			return
		}
		e.ID = id
		e.CreatedAt = old.CreatedAt
		e.StartedAt = old.StartedAt
		e.CompletedAt = old.CompletedAt
		message = "Updated notes or target date"
		if old.Status != e.Status {
			message = "Changed from " + old.Status + " to " + e.Status
		}
		code = 200
	} else {
		e.CreatedAt = t
	}
	if e.Status == "memorizing" && e.StartedAt == "" {
		e.StartedAt = t
	}
	if e.Status == "memorized" {
		if e.CompletedAt == "" {
			e.CompletedAt = t
		}
	} else {
		e.CompletedAt = ""
	}
	e.UpdatedAt = t
	if code == 201 {
		var duplicate int
		err = tx.QueryRowContext(r.Context(), "SELECT id FROM entries WHERE person_id=? AND surah=?", e.PersonID, e.Surah).Scan(&duplicate)
		if err == nil {
			fail(w, 409, "This person already has this surah. Edit the existing entry.")
			return
		}
		if !errors.Is(err, sql.ErrNoRows) {
			internal(w, err)
			return
		}
		res, err := tx.ExecContext(r.Context(), "INSERT INTO entries(person_id,surah,status,target_date,notes,started_at,completed_at,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?)", e.PersonID, e.Surah, e.Status, e.TargetDate, e.Notes, e.StartedAt, e.CompletedAt, e.CreatedAt, e.UpdatedAt)
		if err != nil {
			internal(w, err)
			return
		}
		e.ID, err = res.LastInsertId()
		if err != nil {
			internal(w, err)
			return
		}
	} else {
		_, err = tx.ExecContext(r.Context(), "UPDATE entries SET status=?,target_date=?,notes=?,started_at=?,completed_at=?,updated_at=? WHERE id=?", e.Status, e.TargetDate, e.Notes, e.StartedAt, e.CompletedAt, e.UpdatedAt, e.ID)
		if err != nil {
			internal(w, err)
			return
		}
	}
	if _, err = tx.ExecContext(r.Context(), "INSERT INTO events(person_id,surah,message,created_at) VALUES(?,?,?,?)", e.PersonID, e.Surah, message, t); err != nil {
		internal(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		internal(w, err)
		return
	}
	respond(w, code, e)
}

func (a *app) deleteEntry(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r)
	if !ok {
		return
	}
	var in struct {
		UpdatedAt string `json:"updated_at"`
	}
	if !decode(w, r, &in) {
		return
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		internal(w, err)
		return
	}
	defer tx.Rollback()
	var p int64
	var surah int
	var updated string
	err = tx.QueryRowContext(r.Context(), "SELECT person_id,surah,updated_at FROM entries WHERE id=?", id).Scan(&p, &surah, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "Entry not found.")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	if in.UpdatedAt != updated {
		fail(w, 409, "Someone updated this entry. Refresh before removing it.")
		return
	}
	if _, err = tx.ExecContext(r.Context(), "DELETE FROM entries WHERE id=?", id); err != nil {
		internal(w, err)
		return
	}
	if _, err = tx.ExecContext(r.Context(), "INSERT INTO events(person_id,surah,message,created_at) VALUES(?,?,?,?)", p, surah, "Removed from the plan", now()); err != nil {
		internal(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		internal(w, err)
		return
	}
	respond(w, 200, map[string]bool{"ok": true})
}

type surah struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
	Arabic string `json:"arabic"`
}

var surahs = func() []surah {
	var result []surah
	for i, line := range strings.Split(strings.TrimSpace(surahNames), "\n") {
		parts := strings.Split(line, "|")
		if len(parts) != 2 {
			panic(fmt.Sprintf("invalid surah %d", i+1))
		}
		result = append(result, surah{i + 1, parts[0], parts[1]})
	}
	if len(result) != 114 {
		panic("expected 114 surahs")
	}
	return result
}()

const surahNames = `Al-Fatihah|الفاتحة
Al-Baqarah|البقرة
Ali 'Imran|آل عمران
An-Nisa|النساء
Al-Ma'idah|المائدة
Al-An'am|الأنعام
Al-A'raf|الأعراف
Al-Anfal|الأنفال
At-Tawbah|التوبة
Yunus|يونس
Hud|هود
Yusuf|يوسف
Ar-Ra'd|الرعد
Ibrahim|إبراهيم
Al-Hijr|الحجر
An-Nahl|النحل
Al-Isra|الإسراء
Al-Kahf|الكهف
Maryam|مريم
Ta-Ha|طه
Al-Anbya|الأنبياء
Al-Hajj|الحج
Al-Mu'minun|المؤمنون
An-Nur|النور
Al-Furqan|الفرقان
Ash-Shu'ara|الشعراء
An-Naml|النمل
Al-Qasas|القصص
Al-'Ankabut|العنكبوت
Ar-Rum|الروم
Luqman|لقمان
As-Sajdah|السجدة
Al-Ahzab|الأحزاب
Saba|سبأ
Fatir|فاطر
Ya-Sin|يس
As-Saffat|الصافات
Sad|ص
Az-Zumar|الزمر
Ghafir|غافر
Fussilat|فصلت
Ash-Shuraa|الشورى
Az-Zukhruf|الزخرف
Ad-Dukhan|الدخان
Al-Jathiyah|الجاثية
Al-Ahqaf|الأحقاف
Muhammad|محمد
Al-Fath|الفتح
Al-Hujurat|الحجرات
Qaf|ق
Adh-Dhariyat|الذاريات
At-Tur|الطور
An-Najm|النجم
Al-Qamar|القمر
Ar-Rahman|الرحمن
Al-Waqi'ah|الواقعة
Al-Hadid|الحديد
Al-Mujadilah|المجادلة
Al-Hashr|الحشر
Al-Mumtahanah|الممتحنة
As-Saff|الصف
Al-Jumu'ah|الجمعة
Al-Munafiqun|المنافقون
At-Taghabun|التغابن
At-Talaq|الطلاق
At-Tahrim|التحريم
Al-Mulk|الملك
Al-Qalam|القلم
Al-Haqqah|الحاقة
Al-Ma'arij|المعارج
Nuh|نوح
Al-Jinn|الجن
Al-Muzzammil|المزمل
Al-Muddaththir|المدثر
Al-Qiyamah|القيامة
Al-Insan|الإنسان
Al-Mursalat|المرسلات
An-Naba|النبأ
An-Nazi'at|النازعات
'Abasa|عبس
At-Takwir|التكوير
Al-Infitar|الانفطار
Al-Mutaffifin|المطففين
Al-Inshiqaq|الانشقاق
Al-Buruj|البروج
At-Tariq|الطارق
Al-A'la|الأعلى
Al-Ghashiyah|الغاشية
Al-Fajr|الفجر
Al-Balad|البلد
Ash-Shams|الشمس
Al-Layl|الليل
Ad-Duhaa|الضحى
Ash-Sharh|الشرح
At-Tin|التين
Al-'Alaq|العلق
Al-Qadr|القدر
Al-Bayyinah|البينة
Az-Zalzalah|الزلزلة
Al-'Adiyat|العاديات
Al-Qari'ah|القارعة
At-Takathur|التكاثر
Al-'Asr|العصر
Al-Humazah|الهمزة
Al-Fil|الفيل
Quraysh|قريش
Al-Ma'un|الماعون
Al-Kawthar|الكوثر
Al-Kafirun|الكافرون
An-Nasr|النصر
Al-Masad|المسد
Al-Ikhlas|الإخلاص
Al-Falaq|الفلق
An-Nas|الناس`
