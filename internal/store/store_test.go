package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/ceymard/trk/internal/span"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "sub", "trk.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func ptr[T any](v T) *T { return &v }

func TestProgramAndProcessUpsertAreIdempotent(t *testing.T) {
	s := open(t)
	a, err := s.ProgramID("foot", "/usr/bin/foot")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.ProgramID("foot", "/usr/bin/foot")
	c, _ := s.ProgramID("foot", "")
	if a != b || a == c {
		t.Fatalf("ids %d %d %d", a, b, c)
	}
	p1, err := s.ProcessID(100, 5555, a, "foot -e tmux")
	if err != nil {
		t.Fatal(err)
	}
	p2, _ := s.ProcessID(100, 5555, a, "foot -e tmux")
	p3, _ := s.ProcessID(100, 6666, a, "foot")
	if p1 != p2 || p1 == p3 {
		t.Fatalf("ids %d %d %d", p1, p2, p3)
	}
}

func TestForeignKeysEnforced(t *testing.T) {
	s := open(t)
	if _, err := s.InsertSpan(Row{Start: time.Now(), Duration: 1, Kind: span.Kind(9)}); err == nil {
		t.Fatal("unknown kind must be rejected")
	}
	if _, err := s.InsertSpan(Row{Start: time.Now(), Duration: 1, Kind: span.Window, ProgramID: ptr(int64(42))}); err == nil {
		t.Fatal("unknown program must be rejected")
	}
}

func TestReopenKeepsSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trk.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.InsertSpan(Row{Start: time.Now(), Duration: 3, Kind: span.Idle})
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Spans(time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if err != nil || len(got) != 1 {
		t.Fatalf("got %v %v", got, err)
	}
}

func TestSpansRoundTripAndClipping(t *testing.T) {
	s := open(t)
	prog, _ := s.ProgramID("foot", "/usr/bin/foot")
	proc, _ := s.ProcessID(100, 1, prog, "foot -e tmux")
	t0 := time.Date(2026, 12, 1, 23, 50, 0, 0, time.Local)

	id, err := s.InsertSpan(Row{Start: t0, Duration: 5, Kind: span.Window, ProgramID: &prog, ProcessID: &proc, Title: ptr("tmux")})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetDuration(id, 20*60); err != nil { // 23:50 → 00:10
		t.Fatal(err)
	}
	if _, err := s.InsertSpan(Row{Start: t0.Add(30 * time.Minute), Duration: 60, Kind: span.Personal, ProgramID: &prog}); err != nil {
		t.Fatal(err)
	}
	del, _ := s.InsertSpan(Row{Start: t0.Add(40 * time.Minute), Duration: 60, Kind: span.Idle})
	if err := s.DeleteSpan(del); err != nil {
		t.Fatal(err)
	}

	midnight := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local)
	got, err := s.Spans(midnight, midnight.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d spans: %+v", len(got), got)
	}
	w := got[0]
	if !w.Start.Equal(midnight) || w.Duration != 10*time.Minute {
		t.Errorf("not clipped: %v %v", w.Start, w.Duration)
	}
	if w.Kind != span.Window || w.Subject.AppID != "foot" || w.Subject.ExePath != "/usr/bin/foot" ||
		w.Subject.Cmdline != "foot -e tmux" || w.Subject.Title != "tmux" {
		t.Errorf("bad window span %+v", w)
	}
	p := got[1]
	if p.Kind != span.Personal || p.Subject.AppID != "foot" || p.Subject.Title != "" || p.Subject.Cmdline != "" {
		t.Errorf("bad personal span %+v", p)
	}
}

func TestSamePIDAndStartTimeOnAnotherBootIsANewProcess(t *testing.T) {
	s := open(t)
	prog, _ := s.ProgramID("foot", "/usr/bin/foot")
	a, err := s.ProcessID(100, 5555, prog, "foot")
	if err != nil {
		t.Fatal(err)
	}
	s.bootID = "another-boot"
	b, err := s.ProcessID(100, 5555, prog, "foot --server")
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("a process from another boot must get its own row")
	}
}
