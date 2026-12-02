package web

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ceymard/trk/internal/span"
	"github.com/ceymard/trk/internal/store"
)

const cfgSrc = `
[[project]]
title = '\[(?P<p>\w+)\]'
name  = '${p}'
`

var loopback = &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7731}

type fixture struct {
	h   http.Handler
	log *bytes.Buffer
	db  string
}

// setup writes a config and, when withDB, a database holding one window span
// of today whose process has a private command line.
func setup(t *testing.T, withDB bool) fixture {
	t.Helper()
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfg, []byte(cfgSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "trk.db")
	if withDB {
		st, err := store.Open(db)
		if err != nil {
			t.Fatal(err)
		}
		prog, _ := st.ProgramID("firefox", "/usr/bin/firefox")
		proc, _ := st.ProcessID(42, 1, prog, "firefox --private-window https://secret.example")
		title := "notes [trk]"
		y, m, d := time.Now().Date()
		if _, err := st.InsertSpan(store.Row{Start: time.Date(y, m, d, 0, 0, 0, 0, time.Local), Duration: 60,
			Kind: span.Window, ProgramID: &prog, ProcessID: &proc, Title: &title}); err != nil {
			t.Fatal(err)
		}
		st.Close()
	}
	log := &bytes.Buffer{}
	s, err := New(Options{ConfigPath: cfg, DBPath: db, Log: slog.New(slog.NewTextHandler(log, nil))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return fixture{h: s.Handler(loopback), log: log, db: db}
}

func (f fixture) do(method, target, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Host = "127.0.0.1:7731"
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

func TestRejectsForeignHost(t *testing.T) {
	f := setup(t, true)
	r := httptest.NewRequest("GET", "/api/report", nil)
	r.Host = "rebound.example:7731"
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("foreign host: %d", w.Code)
	}
	if w := f.do("GET", "/api/report", ""); w.Code != http.StatusOK {
		t.Fatalf("own host: %d %s", w.Code, w.Body)
	}
}

func TestMissingDatabaseIsNotCreated(t *testing.T) {
	f := setup(t, false)
	if w := f.do("GET", "/api/report", ""); w.Code != http.StatusInternalServerError {
		t.Fatalf("got %d", w.Code)
	}
	if _, err := os.Stat(f.db); !os.IsNotExist(err) {
		t.Fatalf("database created: %v", err)
	}
}

func TestSpansNeverExposeCommandLines(t *testing.T) {
	f := setup(t, true)
	w := f.do("GET", "/api/spans?by=project&path=trk&title=notes", "")
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var got struct {
		Spans []spanJSON `json:"spans"`
	}
	json.Unmarshal(w.Body.Bytes(), &got)
	if len(got.Spans) != 1 || got.Spans[0].Project != "trk" || got.Spans[0].Seconds != 60 {
		t.Fatalf("got %s", w.Body)
	}
	if strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("command line leaked: %s", w.Body)
	}
}

func TestAccessLogOmitsQueryAndBody(t *testing.T) {
	f := setup(t, true)
	f.do("GET", "/api/spans?title=private-words", "")
	f.do("POST", "/api/report", `{"project":[{"name":"x","title":"private-words"}]}`)
	if strings.Contains(f.log.String(), "private-words") {
		t.Fatalf("log: %s", f.log)
	}
	if !strings.Contains(f.log.String(), "path=/api/spans") {
		t.Fatalf("no access log: %s", f.log)
	}
}

func TestRuleLabReportsFaultyRule(t *testing.T) {
	f := setup(t, true)
	w := f.do("POST", "/api/report?by=project", `{"project":[{"name":"a","app_id":"x"},{"name":"${b}","title":"(?P<a>x)"}]}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "project[1]") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	w = f.do("POST", "/api/report?by=project", `{"project":[{"name":"lab","app_id":"firefox"}]}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"key":"lab"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
