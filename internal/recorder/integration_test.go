package recorder

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ceymard/trk/internal/config"
	"github.com/ceymard/trk/internal/niri"
	"github.com/ceymard/trk/internal/span"
	"github.com/ceymard/trk/internal/store"
)

// Replays testdata/events.jsonl through a fake niri socket, the decoder, the
// recorder and a real database.
func TestReplayFixtureIntoDatabase(t *testing.T) {
	fixture, err := os.ReadFile("../../testdata/events.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(t.TempDir(), "niri.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		bufio.NewReader(c).ReadString('\n')
		c.Write(fixture)
	}()

	dbPath := filepath.Join(t.TempDir(), "trk.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg, err := config.Parse([]byte(cfgSrc))
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	var logs bytes.Buffer
	r := New(cfg, st, func(int) ProcInfo { return ProcInfo{} }, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), t0)

	// Seconds at which each decoded event arrives; the null focus is followed
	// by the overview within the debounce.
	at := []float64{0, 1, 10, 15, 20, 25, 25.1, 30, 30.1, 35, 40}
	i := 0
	niri.Stream(context.Background(), sock, func(e niri.Event) {
		if i >= len(at) {
			t.Fatalf("more events than timestamps: %#v", e)
		}
		r.Niri(e, t0.Add(time.Duration(at[i]*float64(time.Second))))
		i++
	})
	if i != len(at) {
		t.Fatalf("decoded %d events, want %d", i, len(at))
	}
	r.Close(t0.Add(45 * time.Second))

	got, err := st.Spans(t0, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		start float64
		dur   time.Duration
		kind  span.Kind
		title string
	}{
		{0, 10 * time.Second, span.Window, "~/src: tmux"},
		{10, 5 * time.Second, span.Window, "Example - Brave"},
		{15, 5 * time.Second, span.Window, "Other page - Brave"},
		{20, 15 * time.Second, span.Personal, ""}, // through the overview
		{35, 5 * time.Second, span.None, ""},
		{40, 5 * time.Second, span.Window, "~/src: tmux"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d spans: %+v", len(got), got)
	}
	for k, w := range want {
		g := got[k]
		if g.Start.Sub(t0).Seconds() != w.start || g.Duration != w.dur || g.Kind != w.kind || g.Subject.Title != w.title {
			t.Errorf("span %d: got %v %v %v %q", k, g.Start.Sub(t0), g.Duration, g.Kind, g.Subject.Title)
		}
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var leaks int
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM spans WHERE title LIKE '%Private%') + (SELECT count(*) FROM processes WHERE cmdline LIKE '%Private%')`).Scan(&leaks); err != nil {
		t.Fatal(err)
	}
	if leaks != 0 || bytes.Contains(logs.Bytes(), []byte("Private")) {
		t.Fatalf("private title reached the database or the logs")
	}
}
