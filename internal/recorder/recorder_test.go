package recorder

import (
	"bytes"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ceymard/trk/internal/config"
	"github.com/ceymard/trk/internal/niri"
	"github.com/ceymard/trk/internal/span"
	"github.com/ceymard/trk/internal/store"
)

// memStore is an in-memory Store that also keeps every title it was ever
// given, to assert that private data never reaches it.
type memStore struct {
	next      int64
	rows      map[int64]store.Row
	programs  map[[2]string]int64
	processes map[int64]string // id → cmdline
	seen      []string         // every string ever written
}

func newMemStore() *memStore {
	return &memStore{rows: map[int64]store.Row{}, programs: map[[2]string]int64{}, processes: map[int64]string{}}
}

func (m *memStore) id() int64 { m.next++; return m.next }

func (m *memStore) ProgramID(app, exe string) (int64, error) {
	m.seen = append(m.seen, app, exe)
	k := [2]string{app, exe}
	if id, ok := m.programs[k]; ok {
		return id, nil
	}
	m.programs[k] = m.id()
	return m.programs[k], nil
}

func (m *memStore) ProcessID(pid int, start int64, prog int64, cmdline string) (int64, error) {
	m.seen = append(m.seen, cmdline)
	id := m.id()
	m.processes[id] = cmdline
	return id, nil
}

func (m *memStore) InsertSpan(r store.Row) (int64, error) {
	if r.Title != nil {
		m.seen = append(m.seen, *r.Title)
	}
	id := m.id()
	m.rows[id] = r
	return id, nil
}

func (m *memStore) SetDuration(id, secs int64) error {
	r := m.rows[id]
	r.Duration = secs
	m.rows[id] = r
	return nil
}

func (m *memStore) DeleteSpan(id int64) error { delete(m.rows, id); return nil }

// spans returns the stored rows in chronological order.
func (m *memStore) spans() []store.Row {
	var out []store.Row
	for id := int64(1); id <= m.next; id++ {
		if r, ok := m.rows[id]; ok {
			out = append(out, r)
		}
	}
	for i := 1; i < len(out); i++ { // insertion sort by start
		for j := i; j > 0 && out[j].Start.Before(out[j-1].Start); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

const cfgSrc = `
[idle]
timeout = "60s"

[[personal]]
app_id = '^firefox$'
title  = 'Private Browsing'

[[personal]]
app_id = '^brave-browser$'
title  = '^New Private Tab - Brave$'
sticky = true
`

type harness struct {
	t   *testing.T
	r   *Recorder
	st  *memStore
	t0  time.Time
	now time.Time
	log *bytes.Buffer
}

func newHarness(t *testing.T, src string) *harness {
	t.Helper()
	cfg, err := config.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	st := newMemStore()
	buf := &bytes.Buffer{}
	log := slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	proc := func(pid int) ProcInfo {
		return ProcInfo{OK: true, Exe: "/usr/bin/p" + itoa(pid), Cmdline: "p" + itoa(pid) + " --secret-arg", StartTime: int64(pid) * 10}
	}
	h := &harness{t: t, st: st, t0: t0, now: t0, log: buf}
	h.r = New(cfg, st, proc, log, t0)
	return h
}

func itoa(i int) string { return strconv.Itoa(i) }

func (h *harness) at(sec float64) time.Time {
	h.now = h.t0.Add(time.Duration(sec * float64(time.Second)))
	return h.now
}

func (h *harness) ev(sec float64, e niri.Event) { h.r.Niri(e, h.at(sec)) }

func win(id uint64, app, title string, pid int, focused bool) niri.Window {
	return niri.Window{ID: id, AppID: app, Title: title, PID: pid, IsFocused: focused}
}

func fid(id uint64) *uint64 { return &id }

type want struct {
	start float64
	dur   int64
	kind  span.Kind
	title string // "" = NULL
}

func (h *harness) expect(ws ...want) {
	h.t.Helper()
	got := h.st.spans()
	if len(got) != len(ws) {
		h.t.Fatalf("got %d spans, want %d:\n%s", len(got), len(ws), dump(h.t0, got))
	}
	for i, w := range ws {
		g := got[i]
		title := ""
		if g.Title != nil {
			title = *g.Title
		}
		start := g.Start.Sub(h.t0).Seconds()
		if start != w.start || g.Duration != w.dur || g.Kind != w.kind || title != w.title {
			h.t.Errorf("span %d: got {%v %d %v %q}, want {%v %d %v %q}", i, start, g.Duration, g.Kind, title, w.start, w.dur, w.kind, w.title)
		}
	}
}

func dump(t0 time.Time, rows []store.Row) string {
	var b strings.Builder
	for _, r := range rows {
		t := ""
		if r.Title != nil {
			t = *r.Title
		}
		b.WriteString("  " + r.Start.Sub(t0).String() + " " + itoa(int(r.Duration)) + "s " + r.Kind.String() + " " + t + "\n")
	}
	return b.String()
}

func (h *harness) noLeak(secrets ...string) {
	h.t.Helper()
	for _, s := range secrets {
		for _, v := range h.st.seen {
			if strings.Contains(v, s) {
				h.t.Errorf("store received %q", s)
			}
		}
		if strings.Contains(h.log.String(), s) {
			h.t.Errorf("log contains %q:\n%s", s, h.log.String())
		}
	}
}

func initial(h *harness, sec float64, ws ...niri.Window) {
	h.ev(sec, niri.WindowsChanged{Windows: ws})
}

func TestFocusAndTitleChangesMakeSpans(t *testing.T) {
	h := newHarness(t, cfgSrc)
	initial(h, 0, win(1, "foot", "tmux", 100, true), win(2, "brave-browser", "Docs - Brave", 200, false))
	h.ev(10, niri.WindowFocusChanged{ID: fid(2)})
	h.ev(15, niri.WindowOpenedOrChanged{Window: win(2, "brave-browser", "Mail - Brave", 200, true)})
	h.ev(15.5, niri.WindowOpenedOrChanged{Window: win(1, "foot", "vim", 100, false)}) // unfocused change: no span
	h.r.Close(h.at(20))
	h.expect(
		want{0, 10, span.Window, "tmux"},
		want{10, 5, span.Window, "Docs - Brave"},
		want{15, 5, span.Window, "Mail - Brave"},
	)
	rows := h.st.spans()
	if rows[0].ProgramID == nil || rows[0].ProcessID == nil {
		t.Fatal("window span must reference program and process")
	}
	if h.st.processes[*rows[0].ProcessID] != "p100 --secret-arg" {
		t.Fatalf("cmdline not stored: %v", h.st.processes)
	}
}

func TestSubSecondSpansAreDropped(t *testing.T) {
	h := newHarness(t, cfgSrc)
	initial(h, 0, win(1, "a", "A", 1, true), win(2, "b", "B", 2, false), win(3, "c", "C", 3, false))
	h.ev(5, niri.WindowFocusChanged{ID: fid(2)})
	h.ev(5.4, niri.WindowFocusChanged{ID: fid(3)})
	h.r.Close(h.at(8))
	h.expect(want{0, 5, span.Window, "A"}, want{5.4, 3, span.Window, "C"})
}

func TestDurationsAreRounded(t *testing.T) {
	h := newHarness(t, cfgSrc)
	initial(h, 0, win(1, "a", "A", 1, true), win(2, "b", "B", 2, false))
	h.ev(2.6, niri.WindowFocusChanged{ID: fid(2)})
	h.r.Close(h.at(4))
	h.expect(want{0, 3, span.Window, "A"}, want{2.6, 1, span.Window, "B"})
}

func TestPersonalByTitle(t *testing.T) {
	h := newHarness(t, cfgSrc)
	initial(h, 0, win(1, "firefox", "Secret thing — Private Browsing", 100, true))
	h.ev(10, niri.WindowOpenedOrChanged{Window: win(1, "firefox", "Other secret — Private Browsing", 100, true)})
	h.r.Close(h.at(20))
	h.expect(want{0, 20, span.Personal, ""}) // title changes inside personal: one span
	r := h.st.spans()[0]
	if r.ProgramID == nil || r.ProcessID != nil {
		t.Fatalf("personal span must keep program only: %+v", r)
	}
	h.noLeak("Secret thing", "Other secret", "--secret-arg")
}

func TestStickyPersonalSurvivesTitleChange(t *testing.T) {
	h := newHarness(t, cfgSrc)
	initial(h, 0, win(1, "foot", "tmux", 100, true))
	// The private window opens unfocused first, then gets focus and navigates.
	h.ev(5, niri.WindowOpenedOrChanged{Window: win(7, "brave-browser", "New Private Tab - Brave", 200, false)})
	h.ev(6, niri.WindowFocusChanged{ID: fid(7)})
	h.ev(8, niri.WindowOpenedOrChanged{Window: win(7, "brave-browser", "very private search - Brave Search - Brave", 200, true)})
	h.ev(20, niri.WindowFocusChanged{ID: fid(1)})
	h.ev(25, niri.WindowFocusChanged{ID: fid(7)})
	h.ev(30, niri.WindowClosed{ID: 7})
	h.ev(30.1, niri.WindowFocusChanged{ID: fid(1)})
	// A new, normal window from the same browser is not personal.
	h.ev(31, niri.WindowOpenedOrChanged{Window: win(8, "brave-browser", "News - Brave", 200, true)})
	h.r.Close(h.at(40))
	h.expect(
		want{0, 6, span.Window, "tmux"},
		want{6, 14, span.Personal, ""},
		want{20, 5, span.Window, "tmux"},
		want{25, 5, span.Personal, ""},
		// 30 → 30.1 none and 30.1 → 31 tmux are under 1s: dropped
		want{31, 9, span.Window, "News - Brave"},
	)
	h.noLeak("very private search")
}

func TestOverviewDoesNotEndSpan(t *testing.T) {
	h := newHarness(t, cfgSrc)
	initial(h, 0, win(1, "foot", "tmux", 100, true))
	h.ev(10, niri.WindowFocusChanged{ID: nil})
	h.ev(10.01, niri.OverviewOpenedOrClosed{IsOpen: true})
	h.ev(15, niri.OverviewOpenedOrClosed{IsOpen: false})
	h.ev(15.01, niri.WindowFocusChanged{ID: fid(1)})
	h.r.Close(h.at(20))
	h.expect(want{0, 20, span.Window, "tmux"})
}

func TestNullFocusBecomesNoneAfterDebounce(t *testing.T) {
	h := newHarness(t, cfgSrc)
	initial(h, 0, win(1, "foot", "tmux", 100, true))
	h.ev(10, niri.WindowFocusChanged{ID: nil})
	if d, ok := h.r.PendingDeadline(); !ok || !d.Equal(h.at(10.25)) {
		t.Fatalf("deadline %v %v", d, ok)
	}
	h.r.FlushPending(h.at(10.3))
	if _, ok := h.r.PendingDeadline(); ok {
		t.Fatal("pending not cleared")
	}
	h.ev(14, niri.WindowFocusChanged{ID: fid(1)})
	h.r.Close(h.at(20))
	h.expect(
		want{0, 10, span.Window, "tmux"},
		want{10, 4, span.None, ""},
		want{14, 6, span.Window, "tmux"},
	)
}

func TestNullFocusResolvedByNextEvent(t *testing.T) {
	h := newHarness(t, cfgSrc)
	initial(h, 0, win(1, "foot", "tmux", 100, true), win(2, "b", "B", 2, false))
	h.ev(10, niri.WindowFocusChanged{ID: nil})
	h.ev(12, niri.WindowFocusChanged{ID: fid(2)}) // timer never fired
	h.r.Close(h.at(20))
	h.expect(
		want{0, 10, span.Window, "tmux"},
		want{10, 2, span.None, ""},
		want{12, 8, span.Window, "B"},
	)
}

func TestIdleBackdatesAndTruncates(t *testing.T) {
	h := newHarness(t, cfgSrc) // timeout 60s
	initial(h, 0, win(1, "foot", "tmux", 100, true))
	h.r.Tick(h.at(30))
	h.r.Tick(h.at(60))
	h.r.Idled(h.at(100)) // cutoff 40
	h.r.Resumed(h.at(200))
	h.r.Close(h.at(210))
	h.expect(
		want{0, 40, span.Window, "tmux"},
		want{40, 160, span.Idle, ""},
		want{200, 10, span.Window, "tmux"},
	)
}

func TestIdleDiscardsSpansAfterCutoff(t *testing.T) {
	h := newHarness(t, cfgSrc)
	initial(h, 0, win(1, "player", "Song 1", 100, true))
	// Titles change without user input during the timeout window.
	h.ev(50, niri.WindowOpenedOrChanged{Window: win(1, "player", "Song 2", 100, true)})
	h.r.Tick(h.at(60)) // writes Song 2
	h.ev(70, niri.WindowOpenedOrChanged{Window: win(1, "player", "Song 3", 100, true)})
	h.r.Tick(h.at(90))   // writes Song 3
	h.r.Idled(h.at(100)) // cutoff 40: Song 1 truncated to 40, Song 2/3 discarded
	h.r.Close(h.at(130))
	h.expect(
		want{0, 40, span.Window, "Song 1"},
		want{40, 90, span.Idle, ""},
	)
}

func TestEventsWhileIdleDoNotStartSpans(t *testing.T) {
	h := newHarness(t, cfgSrc)
	initial(h, 0, win(1, "foot", "tmux", 100, true), win(2, "b", "B", 2, false))
	h.r.Idled(h.at(100)) // cutoff 40
	h.ev(120, niri.WindowFocusChanged{ID: fid(2)})
	h.ev(130, niri.WindowOpenedOrChanged{Window: win(2, "b", "B2", 2, true)})
	h.r.Resumed(h.at(150))
	h.r.Close(h.at(160))
	h.expect(
		want{0, 40, span.Window, "tmux"},
		want{40, 110, span.Idle, ""},
		want{150, 10, span.Window, "B2"},
	)
}

func TestIdleCutoffNotBeforeLastResume(t *testing.T) {
	h := newHarness(t, cfgSrc)
	initial(h, 0, win(1, "foot", "tmux", 100, true))
	h.r.Idled(h.at(100)) // cutoff 40
	h.r.Resumed(h.at(110))
	h.r.Idled(h.at(140)) // cutoff would be 80, clamped to 110
	h.r.Close(h.at(150))
	h.expect(
		want{0, 40, span.Window, "tmux"},
		want{40, 70, span.Idle, ""},
		want{110, 40, span.Idle, ""},
	)
}

func TestTickWritesLazilyAndUpdates(t *testing.T) {
	h := newHarness(t, cfgSrc)
	initial(h, 0, win(1, "foot", "tmux", 100, true))
	if n := len(h.st.spans()); n != 0 {
		t.Fatalf("span written before first tick: %d", n)
	}
	h.r.Tick(h.at(30))
	h.expect(want{0, 30, span.Window, "tmux"})
	h.r.Tick(h.at(60))
	h.expect(want{0, 60, span.Window, "tmux"})
}

func TestSuspendSplitsSpan(t *testing.T) {
	h := newHarness(t, cfgSrc)
	initial(h, 0, win(1, "foot", "tmux", 100, true))
	h.r.Tick(h.at(30))
	h.r.Suspended(h.at(30), h.at(3600))
	h.r.Close(h.at(3610))
	h.expect(
		want{0, 30, span.Window, "tmux"},
		want{3600, 10, span.Window, "tmux"},
	)
}

func TestReloadReclassifiesCurrentSpan(t *testing.T) {
	h := newHarness(t, cfgSrc)
	initial(h, 0, win(1, "foot", "secret project", 100, true))
	h.r.Tick(h.at(30))
	cfg, err := config.Parse([]byte(cfgSrc + "\n[[personal]]\napp_id = '^foot$'\n"))
	if err != nil {
		t.Fatal(err)
	}
	h.r.Reload(cfg, h.at(40))
	h.ev(50, niri.WindowOpenedOrChanged{Window: win(1, "foot", "more secret", 100, true)})
	h.r.Close(h.at(60))
	h.expect(
		want{0, 40, span.Window, "secret project"},
		want{40, 20, span.Personal, ""},
	)
	h.noLeak("more secret")
}

func TestDisconnectClosesSpan(t *testing.T) {
	h := newHarness(t, cfgSrc)
	initial(h, 0, win(1, "foot", "tmux", 100, true))
	h.r.Disconnected(h.at(10))
	h.r.Tick(h.at(40))
	initial(h, 50, win(1, "foot", "tmux", 100, true))
	h.r.Close(h.at(60))
	h.expect(want{0, 10, span.Window, "tmux"}, want{50, 10, span.Window, "tmux"})
}

func TestUnknownProcStillRecords(t *testing.T) {
	h := newHarness(t, cfgSrc)
	h.r.proc = func(int) ProcInfo { return ProcInfo{} }
	initial(h, 0, win(1, "foot", "tmux", 100, true))
	h.r.Close(h.at(5))
	h.expect(want{0, 5, span.Window, "tmux"})
	if r := h.st.spans()[0]; r.ProgramID == nil || r.ProcessID != nil {
		t.Fatalf("unknown process: want program, no process row: %+v", r)
	}
}

func TestStickySurvivesNiriReconnect(t *testing.T) {
	h := newHarness(t, cfgSrc)
	initial(h, 0, win(7, "brave-browser", "New Private Tab - Brave", 200, true))
	h.ev(2, niri.WindowOpenedOrChanged{Window: win(7, "brave-browser", "very private search - Brave", 200, true)})
	h.r.Disconnected(h.at(10))
	initial(h, 15, win(7, "brave-browser", "very private search - Brave", 200, true), win(1, "foot", "tmux", 100, false))
	h.ev(20, niri.WindowFocusChanged{ID: fid(1)})
	h.r.Close(h.at(25))
	h.expect(
		want{0, 10, span.Personal, ""},
		want{15, 5, span.Personal, ""},
		want{20, 5, span.Window, "tmux"},
	)
	h.noLeak("very private search")
}
