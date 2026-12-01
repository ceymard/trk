// Package recorder turns niri window events and idle notifications into
// spans written to a Store.
//
// The Recorder is not safe for concurrent use: the daemon drives it from a
// single goroutine. Every method takes the current time so tests can drive it
// with a fake clock.
//
// Privacy: personal classification happens before anything reaches the store
// or the log. Personal spans store their program only; titles and command
// lines of personal windows are never written or logged.
package recorder

import (
	"log/slog"
	"math"
	"time"

	"github.com/ceymard/trk/internal/config"
	"github.com/ceymard/trk/internal/match"
	"github.com/ceymard/trk/internal/niri"
	"github.com/ceymard/trk/internal/span"
	"github.com/ceymard/trk/internal/store"
)

// NullFocusDebounce is how long a focus change to "no window" is held, waiting
// for the overview to open (niri sends the null focus just before).
const NullFocusDebounce = 250 * time.Millisecond

// minSpan is the shortest span written.
const minSpan = time.Second

// Store is the subset of *store.Store the recorder uses.
type Store interface {
	ProgramID(appID, exePath string) (int64, error)
	ProcessID(pid int, startTime int64, programID int64, cmdline string) (int64, error)
	InsertSpan(store.Row) (int64, error)
	SetDuration(id, seconds int64) error
	DeleteSpan(id int64) error
}

// ProcInfo is what /proc tells about a window's process. OK is false when the
// lookup failed; the span is then recorded with an empty path and no process.
type ProcInfo struct {
	OK        bool
	Exe       string
	Cmdline   string
	StartTime int64
}

// ProcReader looks up a process.
type ProcReader func(pid int) ProcInfo

type window struct {
	niri.Window
	proc ProcInfo
}

func (w *window) subject() match.Subject {
	return match.Subject{AppID: w.AppID, ExePath: w.proc.Exe, Cmdline: w.proc.Cmdline, Title: w.Title}
}

// key identifies what is being recorded; when it changes, a new span starts.
type key struct {
	kind  span.Kind
	win   uint64
	appID string
	exe   string
	title string // empty for personal
}

type rec struct {
	key   key
	start time.Time
	end   time.Time
	id    int64 // 0 until written
	// for writing; cmdline is never used for personal spans
	pid       int
	procStart int64
	cmdline   string
}

// Recorder is the span state machine.
type Recorder struct {
	cfg  *config.Config
	st   Store
	proc ProcReader
	log  *slog.Logger

	connected bool
	windows   map[uint64]*window
	sticky    map[uint64]bool // survives niri reconnects: titles may no longer reveal the window
	focus     uint64
	hasFocus  bool
	idle      bool

	pending     bool // null focus held for debounce
	pendingAt   time.Time
	pendingPrev uint64

	cur       *rec
	recent    []*rec    // closed, written spans, kept for idle backdating
	notBefore time.Time // idle backdating never reaches before this
}

// New creates a Recorder; nothing is recorded until niri's initial
// WindowsChanged arrives.
func New(cfg *config.Config, st Store, proc ProcReader, log *slog.Logger, now time.Time) *Recorder {
	return &Recorder{cfg: cfg, st: st, proc: proc, log: log, windows: map[uint64]*window{}, sticky: map[uint64]bool{}, notBefore: now}
}

// Niri handles one niri event.
func (r *Recorder) Niri(ev niri.Event, now time.Time) {
	if o, ok := ev.(niri.OverviewOpenedOrClosed); ok && o.IsOpen && r.pending {
		// The null focus was the overview opening: keep the current span.
		r.pending = false
		r.focus, r.hasFocus = r.pendingPrev, true
		return
	}
	r.resolvePending()

	switch e := ev.(type) {
	case niri.WindowsChanged:
		old := r.windows
		r.windows = map[uint64]*window{}
		r.hasFocus = false
		for _, nw := range e.Windows {
			w := r.upsert(old[nw.ID], nw)
			r.windows[nw.ID] = w
			if nw.IsFocused {
				r.focus, r.hasFocus = nw.ID, true
			}
		}
		for id := range r.sticky {
			if r.windows[id] == nil {
				delete(r.sticky, id)
			}
		}
		r.connected = true
	case niri.WindowOpenedOrChanged:
		r.windows[e.Window.ID] = r.upsert(r.windows[e.Window.ID], e.Window)
		if e.Window.IsFocused {
			r.focus, r.hasFocus = e.Window.ID, true
		}
	case niri.WindowClosed:
		delete(r.windows, e.ID)
		delete(r.sticky, e.ID)
		if r.hasFocus && r.focus == e.ID {
			r.hasFocus = false
		}
	case niri.WindowFocusChanged:
		if e.ID == nil {
			if r.hasFocus {
				r.pending, r.pendingAt, r.pendingPrev = true, now, r.focus
			}
			r.hasFocus = false
			return // applied when the debounce resolves
		}
		r.focus, r.hasFocus = *e.ID, true
	}
	r.apply(now)
}

// upsert updates the stored window, reading /proc when the process changed,
// and records stickiness.
func (r *Recorder) upsert(w *window, nw niri.Window) *window {
	if w == nil || w.PID != nw.PID {
		w = &window{Window: nw, proc: r.proc(nw.PID)}
	} else {
		w.Window = nw
	}
	r.markSticky(w)
	return w
}

func (r *Recorder) markSticky(w *window) {
	if _, sticky := r.cfg.Classify(w.subject()); sticky {
		r.sticky[w.ID] = true
	}
}

// PendingDeadline reports when FlushPending must be called, if a null focus
// is being held.
func (r *Recorder) PendingDeadline() (time.Time, bool) {
	if !r.pending {
		return time.Time{}, false
	}
	return r.pendingAt.Add(NullFocusDebounce), true
}

// FlushPending resolves a held null focus whose debounce has expired.
func (r *Recorder) FlushPending(now time.Time) {
	if d, ok := r.PendingDeadline(); ok && !now.Before(d) {
		r.resolvePending()
	}
}

// resolvePending applies a held null focus at the instant it happened.
func (r *Recorder) resolvePending() {
	if !r.pending {
		return
	}
	r.pending = false
	r.apply(r.pendingAt)
}

// Idled handles the idle notification: the last idle-timeout worth of time
// was idle, so spans are backdated to the cutoff.
func (r *Recorder) Idled(now time.Time) {
	r.resolvePending()
	if r.idle {
		return
	}
	cutoff := now.Add(-r.cfg.IdleTimeout)
	if cutoff.Before(r.notBefore) {
		cutoff = r.notBefore
	}
	if cutoff.After(now) {
		cutoff = now
	}

	kept := r.recent[:0]
	for _, s := range r.recent {
		switch {
		case !s.start.Before(cutoff): // started during the idle period
			r.discard(s)
		case s.end.After(cutoff):
			r.finish(s, cutoff)
			kept = append(kept, s)
		default:
			kept = append(kept, s)
		}
	}
	r.recent = kept
	if r.cur != nil {
		if !r.cur.start.Before(cutoff) {
			r.discard(r.cur)
			r.cur = nil
		} else {
			r.closeCur(cutoff)
		}
	}
	r.idle = true
	r.log.Info("idle", "since", cutoff.Format(time.TimeOnly))
	r.apply(cutoff)
}

// Resumed handles the end of idleness.
func (r *Recorder) Resumed(now time.Time) {
	if !r.idle {
		return
	}
	r.idle = false
	r.notBefore = now
	r.log.Info("resumed")
	r.apply(now)
}

// Tick is the heartbeat: it writes the open span and prunes history.
func (r *Recorder) Tick(now time.Time) {
	if r.cur != nil {
		if d := now.Sub(r.cur.start); d >= minSpan {
			r.write(r.cur, d)
		}
	}
	horizon := now.Add(-r.cfg.IdleTimeout - time.Minute)
	kept := r.recent[:0]
	for _, s := range r.recent {
		if s.end.After(horizon) {
			kept = append(kept, s)
		}
	}
	r.recent = kept
}

// Suspended is called when the machine slept between lastTick and now: the
// open span ends at lastTick and a new one starts now.
func (r *Recorder) Suspended(lastTick, now time.Time) {
	r.resolvePending()
	r.log.Info("suspend detected", "from", lastTick.Format(time.TimeOnly), "to", now.Format(time.TimeOnly))
	r.closeCur(lastTick)
	r.recent = nil
	r.notBefore = now
	r.apply(now)
}

// Disconnected is called when the niri connection is lost: the window span
// ends now and nothing is recorded until niri reconnects.
func (r *Recorder) Disconnected(now time.Time) {
	r.pending = false
	r.connected = false
	r.windows = map[uint64]*window{}
	r.hasFocus = false
	r.apply(now)
}

// Reload switches to a new configuration and re-classifies the open span.
func (r *Recorder) Reload(cfg *config.Config, now time.Time) {
	r.resolvePending()
	r.cfg = cfg
	for _, w := range r.windows {
		r.markSticky(w)
	}
	r.apply(now)
}

// Close ends the open span (shutdown).
func (r *Recorder) Close(now time.Time) {
	r.resolvePending()
	r.closeCur(now)
}

// desired computes what should be recorded right now.
func (r *Recorder) desired() (key, *window, bool) {
	if r.idle {
		return key{kind: span.Idle}, nil, true
	}
	if !r.connected {
		return key{}, nil, false
	}
	w := r.windows[r.focus]
	if !r.hasFocus || w == nil {
		return key{kind: span.None}, nil, true
	}
	if personal, _ := r.cfg.Classify(w.subject()); personal || r.sticky[w.ID] {
		return key{kind: span.Personal, win: w.ID, appID: w.AppID, exe: w.proc.Exe}, w, true
	}
	return key{kind: span.Window, win: w.ID, appID: w.AppID, exe: w.proc.Exe, title: w.Title}, w, true
}

// apply closes the open span and opens a new one at `at` if what should be
// recorded changed.
func (r *Recorder) apply(at time.Time) {
	k, w, ok := r.desired()
	if r.cur != nil && ok && r.cur.key == k {
		return
	}
	r.closeCur(at)
	if !ok {
		return
	}
	r.cur = &rec{key: k, start: at}
	if w != nil && k.kind == span.Window && w.proc.OK {
		r.cur.pid, r.cur.procStart, r.cur.cmdline = w.PID, w.proc.StartTime, w.proc.Cmdline
	}
	switch k.kind {
	case span.Window:
		r.log.Debug("span", "kind", k.kind.String(), "app_id", k.appID, "exe", k.exe, "title", k.title)
	case span.Personal:
		r.log.Debug("span", "kind", k.kind.String(), "app_id", k.appID)
	default:
		r.log.Debug("span", "kind", k.kind.String())
	}
}

func (r *Recorder) closeCur(at time.Time) {
	if r.cur == nil {
		return
	}
	s := r.cur
	r.cur = nil
	r.finish(s, at)
	if s.id != 0 {
		r.recent = append(r.recent, s)
	}
}

// finish sets the end of s and writes it, or removes it if too short.
func (r *Recorder) finish(s *rec, at time.Time) {
	s.end = at
	d := at.Sub(s.start)
	if d < minSpan {
		r.discard(s)
		return
	}
	r.write(s, d)
}

func (r *Recorder) discard(s *rec) {
	if s.id == 0 {
		return
	}
	if err := r.st.DeleteSpan(s.id); err != nil {
		r.log.Error("delete span", "err", err)
	}
	s.id = 0
}

func (r *Recorder) write(s *rec, d time.Duration) {
	secs := int64(math.Round(d.Seconds()))
	if s.id != 0 {
		if err := r.st.SetDuration(s.id, secs); err != nil {
			r.log.Error("update span", "err", err)
		}
		return
	}
	row := store.Row{Start: s.start, Duration: secs, Kind: s.key.kind}
	if s.key.kind == span.Window || s.key.kind == span.Personal {
		prog, err := r.st.ProgramID(s.key.appID, s.key.exe)
		if err != nil {
			r.log.Error("program", "err", err)
			return
		}
		row.ProgramID = &prog
		if s.key.kind == span.Window {
			title := s.key.title
			row.Title = &title
			if s.procStart != 0 {
				proc, err := r.st.ProcessID(s.pid, s.procStart, prog, s.cmdline)
				if err != nil {
					r.log.Error("process", "err", err)
					return
				}
				row.ProcessID = &proc
			}
		}
	}
	id, err := r.st.InsertSpan(row)
	if err != nil {
		r.log.Error("insert span", "err", err)
		return
	}
	s.id = id
}
