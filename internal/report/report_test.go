package report

import (
	"bytes"
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ceymard/trk/internal/config"
	"github.com/ceymard/trk/internal/match"
	"github.com/ceymard/trk/internal/span"
)

const cfgSrc = `
[[project]]
app_id = '^code$'
title  = '\[(?P<p>\w+)\]'
name   = '${p}'
`

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.Local)

func mk(offMin, durMin int, k span.Kind, app, title string) span.Span {
	return span.Span{Start: t0.Add(time.Duration(offMin) * time.Minute), Duration: time.Duration(durMin) * time.Minute,
		Kind: k, Subject: match.Subject{AppID: app, Title: title}}
}

func sample() []span.Span {
	return []span.Span{
		mk(0, 30, span.Window, "code", "main.go [trk]"),
		mk(30, 10, span.Window, "firefox", "Go docs"),
		mk(40, 5, span.Personal, "firefox", ""),
		mk(45, 15, span.Idle, "", ""),
		mk(60, 20, span.Window, "firefox", "news"),
		mk(80, 2, span.None, "", ""),
	}
}

func build(t *testing.T, opts Options) *Report {
	t.Helper()
	cfg, err := config.Parse([]byte(cfgSrc))
	if err != nil {
		t.Fatal(err)
	}
	r, err := Build(cfg, sample(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func find(nodes []*Node, key string) *Node {
	for _, n := range nodes {
		if n.Key == key {
			return n
		}
	}
	return nil
}

func TestTotals(t *testing.T) {
	r := build(t, Options{By: []string{"program"}})
	want := Totals{Active: 60 * time.Minute, Personal: 5 * time.Minute, Idle: 15 * time.Minute, None: 2 * time.Minute}
	if r.Totals != want {
		t.Fatalf("got %+v", r.Totals)
	}
}

func TestByProgramCollapsesPersonal(t *testing.T) {
	r := build(t, Options{By: []string{"program"}})
	if n := find(r.Groups, "firefox"); n == nil || n.Duration != 30*time.Minute {
		t.Fatalf("firefox: %+v", n)
	}
	if n := find(r.Groups, "(personal)"); n == nil || n.Duration != 5*time.Minute {
		t.Fatalf("personal: %+v", n)
	}
	// code and firefox tie at 30m (sorted by name), personal 5m last
	if len(r.Groups) != 3 || r.Groups[0].Key != "code" || r.Groups[1].Key != "firefox" || r.Groups[2].Key != "(personal)" {
		t.Fatalf("bad order: %v %v %v", r.Groups[0].Key, r.Groups[1].Key, r.Groups[2].Key)
	}
}

func TestIncludePersonal(t *testing.T) {
	r := build(t, Options{By: []string{"program", "title"}, IncludePersonal: true})
	ff := find(r.Groups, "firefox")
	if ff == nil || ff.Duration != 35*time.Minute {
		t.Fatalf("firefox: %+v", ff)
	}
	if p := find(ff.Children, "(personal)"); p == nil || p.Duration != 5*time.Minute {
		t.Fatalf("personal title node: %+v", ff.Children)
	}
}

func TestByProjectWithInheritance(t *testing.T) {
	r := build(t, Options{By: []string{"project", "program"}})
	trk := find(r.Groups, "trk")
	if trk == nil || trk.Duration != 40*time.Minute || trk.Matched != 30*time.Minute || trk.Inherited != 10*time.Minute {
		t.Fatalf("trk: %+v", trk)
	}
	if n := find(trk.Children, "firefox"); n == nil || n.Duration != 10*time.Minute {
		t.Fatalf("trk/firefox: %+v", trk.Children)
	}
	// news comes after a 15m idle (> default max_idle 10m): no project
	if n := find(r.Groups, "(no project)"); n == nil || n.Duration != 20*time.Minute {
		t.Fatalf("no project: %+v", n)
	}
}

func TestByDaySplitsAtMidnight(t *testing.T) {
	cfg, _ := config.Parse(nil)
	late := time.Date(2026, 12, 1, 23, 30, 0, 0, time.Local)
	r, err := Build(cfg, []span.Span{{Start: late, Duration: time.Hour, Kind: span.Window, Subject: match.Subject{AppID: "foot"}}},
		Options{By: []string{"day"}})
	if err != nil {
		t.Fatal(err)
	}
	if d1, d2 := find(r.Groups, "2026-12-01"), find(r.Groups, "2026-12-02"); d1 == nil || d2 == nil ||
		d1.Duration != 30*time.Minute || d2.Duration != 30*time.Minute {
		t.Fatalf("got %+v", r.Groups)
	}
}

func TestUnknownKey(t *testing.T) {
	cfg, _ := config.Parse(nil)
	if _, err := Build(cfg, nil, Options{By: []string{"colour"}}); err == nil {
		t.Fatal("expected error")
	}
}

func TestTextAndJSON(t *testing.T) {
	r := build(t, Options{By: []string{"project", "program"}, Verbose: true})
	var b bytes.Buffer
	r.WriteText(&b)
	out := b.String()
	for _, s := range []string{"trk", "  firefox", "40m", "matched 30m", "inherited 10m", "idle 15m"} {
		if !strings.Contains(out, s) {
			t.Errorf("text output lacks %q:\n%s", s, out)
		}
	}
	b.Reset()
	if err := r.WriteJSON(&b); err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(b.Bytes(), &v); err != nil {
		t.Fatalf("bad json: %v\n%s", err, b.String())
	}
	if _, ok := v["groups"]; !ok {
		t.Fatalf("json lacks groups: %s", b.String())
	}
}

func TestFormatDuration(t *testing.T) {
	cases := map[time.Duration]string{
		45 * time.Second:               "45s",
		5 * time.Minute:                "5m",
		90 * time.Minute:               "1h30m",
		26*time.Hour + 3*time.Minute:   "26h03m",
		5*time.Minute + 40*time.Second: "6m",
	}
	for d, want := range cases {
		if got := FormatDuration(d); got != want {
			t.Errorf("FormatDuration(%v) = %q, want %q", d, got, want)
		}
	}
}

func hours(t *testing.T, spans []span.Span) map[string]time.Duration {
	t.Helper()
	cfg, _ := config.Parse(nil)
	r, err := Build(cfg, spans, Options{By: []string{"hour"}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]time.Duration{}
	for _, n := range r.Groups {
		got[n.Key] = n.Duration
	}
	return got
}

func TestByHourSplitsAtLocalHours(t *testing.T) {
	got := hours(t, []span.Span{
		mk(30, 105, span.Window, "foot", ""),      // 09:30 → 11:15
		mk(24*60+50, 20, span.Window, "foot", ""), // next day 09:50 → 10:10: same hours, summed
	})
	want := map[string]time.Duration{"09:00": 40 * time.Minute, "10:00": 70 * time.Minute, "11:00": 15 * time.Minute}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestByHourAcrossClockChanges(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip(err)
	}
	w := func(start time.Time, d time.Duration) span.Span {
		return span.Span{Start: start, Duration: d, Kind: span.Window, Subject: match.Subject{AppID: "foot"}}
	}
	// 2026-10-25 03:00 CEST → 02:00 CET: the 02:00 hour happens twice.
	back := hours(t, []span.Span{w(time.Date(2026, 10, 25, 1, 30, 0, 0, paris), 3*time.Hour)})
	if want := map[string]time.Duration{"01:00": 30 * time.Minute, "02:00": 2 * time.Hour, "03:00": 30 * time.Minute}; !reflect.DeepEqual(back, want) {
		t.Fatalf("clocks back: got %v", back)
	}
	// 2026-03-29 02:00 CET → 03:00 CEST: there is no 02:00 hour.
	fwd := hours(t, []span.Span{w(time.Date(2026, 3, 29, 1, 30, 0, 0, paris), time.Hour)})
	if want := map[string]time.Duration{"01:00": 30 * time.Minute, "03:00": 30 * time.Minute}; !reflect.DeepEqual(fwd, want) {
		t.Fatalf("clocks forward: got %v", fwd)
	}
}

// Drilling into any row lists exactly the time the row reports.
func TestListAddsUpToEveryRow(t *testing.T) {
	cfg, _ := config.Parse([]byte(cfgSrc))
	spans := append(sample(), mk(14*60+50, 20, span.Window, "code", "x [trk]"), mk(15*60+20, 70, span.Personal, "firefox", ""))
	for _, opts := range []Options{
		{By: []string{"project", "program", "hour"}},
		{By: []string{"hour", "title"}, IncludePersonal: true},
	} {
		r, err := Build(cfg, spans, opts)
		if err != nil {
			t.Fatal(err)
		}
		var walk func([]*Node, []string)
		walk = func(ns []*Node, path []string) {
			for _, n := range ns {
				p := append(slices.Clone(path), n.Key)
				rows, _, err := List(cfg, spans, Filter{Options: opts, Path: p})
				if err != nil {
					t.Fatal(err)
				}
				var sum time.Duration
				for _, row := range rows {
					sum += row.Duration
				}
				if sum != n.Duration {
					t.Errorf("%v %v: rows add up to %v, row says %v", opts.By, p, sum, n.Duration)
				}
				walk(n.Children, p)
			}
		}
		walk(r.Groups, nil)
	}
}

func TestListHidesCollapsedPersonal(t *testing.T) {
	cfg, _ := config.Parse(nil)
	opts := Options{By: []string{"program"}}
	rows, _, _ := List(cfg, sample(), Filter{Options: opts, Path: []string{"(personal)"}})
	if len(rows) != 1 || rows[0].Program != "" || rows[0].Title != "" {
		t.Fatalf("collapsed: %+v", rows)
	}
	opts.IncludePersonal = true
	rows, _, _ = List(cfg, sample(), Filter{Options: opts, Path: []string{"firefox"}})
	if len(rows) != 3 || rows[1].Kind != span.Personal || rows[1].Program != "firefox" || rows[1].Title != "(personal)" {
		t.Fatalf("included: %+v", rows)
	}
}

func TestListTitleAndLimit(t *testing.T) {
	cfg, _ := config.Parse(nil)
	rows, truncated, _ := List(cfg, sample(), Filter{Options: Options{By: []string{"program"}}, Title: regexp.MustCompile("o"), Limit: 1})
	if len(rows) != 1 || !truncated || rows[0].Title != "main.go [trk]" {
		t.Fatalf("got %+v %v", rows, truncated)
	}
}
