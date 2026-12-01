package project

import (
	"testing"
	"time"

	"github.com/ceymard/trk/internal/config"
	"github.com/ceymard/trk/internal/match"
	"github.com/ceymard/trk/internal/span"
)

const cfgSrc = `
[projects]
max_idle  = "10m"
max_gap   = "30m"
breaks_on = ['^slack$']

[[project]]
app_id = '^code$'
title  = '\[(?P<p>\w+)\]'
name   = '${p}'

[[project]]
app_id = '^slack$'
title  = 'ops-incident'
name   = 'ops'

[[project]]
app_id = '^patient$'
title  = '\[(?P<p>\w+)\]'
name   = '${p}'
max_gap = "2h"
max_idle = "1h"
`

// step describes one span of a scenario; spans are laid out back to back.
type step struct {
	kind  span.Kind
	app   string
	title string
	min   int    // duration in minutes
	gap   int    // minutes of unrecorded time before this span (suspend, crash)
	want  string // expected project ("" = none)
	inher bool   // expected Inherited flag
}

func w(app, title string, min int, want string, inher bool) step {
	return step{kind: span.Window, app: app, title: title, min: min, want: want, inher: inher}
}
func away(k span.Kind, min int) step { return step{kind: k, min: min} }

func run(t *testing.T, steps []step) {
	t.Helper()
	cfg, err := config.Parse([]byte(cfgSrc))
	if err != nil {
		t.Fatal(err)
	}
	var spans []span.Span
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for _, s := range steps {
		at = at.Add(time.Duration(s.gap) * time.Minute)
		d := time.Duration(s.min) * time.Minute
		spans = append(spans, span.Span{Start: at, Duration: d, Kind: s.kind,
			Subject: match.Subject{AppID: s.app, Title: s.title}})
		at = at.Add(d)
	}
	got := Assign(cfg, spans)
	if len(got) != len(spans) {
		t.Fatalf("got %d assignments for %d spans", len(got), len(spans))
	}
	for i, s := range steps {
		if got[i].Project != s.want || got[i].Inherited != s.inher {
			t.Errorf("span %d (%v %s %q): got %+v, want {%q inherited=%v}",
				i, s.kind, s.app, s.title, got[i], s.want, s.inher)
		}
	}
}

func TestAssign(t *testing.T) {
	cases := map[string][]step{
		"direct match": {
			w("code", "a.go [trk]", 5, "trk", false),
		},
		"unmatched follows match": {
			w("code", "[trk]", 5, "trk", false),
			w("firefox", "docs", 5, "trk", true),
		},
		"forward only": {
			w("firefox", "docs", 5, "", false),
			w("code", "[trk]", 5, "trk", false),
		},
		"another project switches": {
			w("code", "[trk]", 5, "trk", false),
			w("code", "[web]", 5, "web", false),
			w("firefox", "docs", 5, "web", true),
		},
		"short idle keeps project, idle itself unassigned": {
			w("code", "[trk]", 5, "trk", false),
			away(span.Idle, 9),
			w("firefox", "docs", 5, "trk", true),
		},
		"long idle breaks": {
			w("code", "[trk]", 5, "trk", false),
			away(span.Idle, 11),
			w("firefox", "docs", 5, "", false),
		},
		"idle exactly max_idle does not break": {
			w("code", "[trk]", 5, "trk", false),
			away(span.Idle, 10),
			w("firefox", "docs", 5, "trk", true),
		},
		"away run measured as a whole": {
			w("code", "[trk]", 5, "trk", false),
			away(span.Personal, 4),
			away(span.Idle, 3),
			away(span.None, 4),
			w("firefox", "docs", 5, "", false),
		},
		"away runs separated by window time do not add up": {
			w("code", "[trk]", 5, "trk", false),
			away(span.Idle, 8),
			w("firefox", "docs", 1, "trk", true),
			away(span.Idle, 8),
			w("firefox", "docs", 1, "trk", true),
		},
		"unrecorded hole counts as away": {
			w("code", "[trk]", 5, "trk", false),
			{kind: span.Window, app: "firefox", title: "docs", min: 5, gap: 11},
		},
		"max_gap reached by unmatched time": {
			w("code", "[trk]", 5, "trk", false),
			w("firefox", "a", 20, "trk", true),
			w("firefox", "b", 10, "trk", true), // total 30, not exceeding
			w("firefox", "c", 1, "", false),    // 31 > 30: break
			w("firefox", "d", 1, "", false),
		},
		"away time does not count toward max_gap": {
			w("code", "[trk]", 5, "trk", false),
			w("firefox", "a", 20, "trk", true),
			away(span.Idle, 9),
			w("firefox", "b", 10, "trk", true),
		},
		"a new match resets max_gap": {
			w("code", "[trk]", 5, "trk", false),
			w("firefox", "a", 25, "trk", true),
			w("code", "[trk]", 1, "trk", false),
			w("firefox", "b", 25, "trk", true),
		},
		"breaks_on breaks, and the breaking span is unassigned": {
			w("code", "[trk]", 5, "trk", false),
			w("slack", "general", 2, "", false),
			w("firefox", "docs", 5, "", false),
		},
		"project match wins over breaks_on": {
			w("code", "[trk]", 5, "trk", false),
			w("slack", "ops-incident", 2, "ops", false),
			w("firefox", "docs", 5, "ops", true),
		},
		"per-rule limits of the current project": {
			w("patient", "[big]", 5, "big", false),
			w("firefox", "a", 90, "big", true),
			away(span.Idle, 50),
			w("firefox", "b", 5, "big", true),
		},
		"breaks_on without current project is harmless": {
			w("slack", "general", 2, "", false),
			w("code", "[trk]", 5, "trk", false),
		},
	}
	for name, steps := range cases {
		t.Run(name, func(t *testing.T) { run(t, steps) })
	}
}

func TestAssignEmpty(t *testing.T) {
	cfg, _ := config.Parse(nil)
	if got := Assign(cfg, nil); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}
