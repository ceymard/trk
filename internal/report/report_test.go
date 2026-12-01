package report

import (
	"bytes"
	"encoding/json"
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
