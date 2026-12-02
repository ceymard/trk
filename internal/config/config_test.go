package config

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ceymard/trk/internal/match"
)

const full = `
[idle]
timeout = "3m"

[[personal]]
app_id = '^firefox$'
title  = 'Private Browsing'

[[personal]]
cmdline = '--incognito'

[[personal]]
app_id = '^brave-browser$'
title  = '^New Private Tab - Brave$'
sticky = true

[projects]
max_idle  = "12m"
max_gap   = "20m"
breaks_on = ['^Slack$']

[[project]]
app_id = '^(code|kitty)$'
title  = '— (?P<repo>[\w-]+) —'
name   = '${repo}'

[[project]]
title    = 'ticket-(\d+)'
name     = 'ticket $1'
max_gap  = "2h"
breaks_on = []
`

func TestParseFull(t *testing.T) {
	c, err := Parse([]byte(full))
	if err != nil {
		t.Fatal(err)
	}
	if c.IdleTimeout != 3*time.Minute {
		t.Errorf("IdleTimeout = %v", c.IdleTimeout)
	}
	if len(c.Personal) != 3 || len(c.Projects) != 2 {
		t.Fatalf("personal=%d projects=%d", len(c.Personal), len(c.Projects))
	}
	p0, p1 := c.Projects[0], c.Projects[1]
	if p0.Limits.MaxIdle != 12*time.Minute || p0.Limits.MaxGap != 20*time.Minute || len(p0.Limits.BreaksOn) != 1 {
		t.Errorf("p0 limits not inherited from defaults: %+v", p0.Limits)
	}
	if p1.Limits.MaxIdle != 12*time.Minute || p1.Limits.MaxGap != 2*time.Hour || len(p1.Limits.BreaksOn) != 0 {
		t.Errorf("p1 overrides not applied: %+v", p1.Limits)
	}
}

func TestDefaults(t *testing.T) {
	c, err := Parse([]byte(``))
	if err != nil {
		t.Fatal(err)
	}
	if c.IdleTimeout != 5*time.Minute {
		t.Errorf("IdleTimeout = %v", c.IdleTimeout)
	}
	c, _ = Parse([]byte("[[project]]\napp_id='x'\nname='x'\n"))
	if l := c.Projects[0].Limits; l.MaxIdle != 10*time.Minute || l.MaxGap != 30*time.Minute {
		t.Errorf("default limits = %+v", l)
	}
}

func TestClassify(t *testing.T) {
	c, err := Parse([]byte(full))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		s                match.Subject
		personal, sticky bool
	}{
		{match.Subject{AppID: "firefox", Title: "x — Mozilla Firefox Private Browsing"}, true, false},
		{match.Subject{AppID: "firefox", Title: "x — Mozilla Firefox"}, false, false},
		{match.Subject{AppID: "chromium", Cmdline: "/usr/bin/chromium --incognito"}, true, false},
		{match.Subject{AppID: "kitty", Title: "Private Browsing notes"}, false, false},
		{match.Subject{AppID: "brave-browser", Title: "New Private Tab - Brave"}, true, true},
		{match.Subject{AppID: "brave-browser", Title: "toto - Brave Search - Brave"}, false, false},
	}
	for _, tc := range cases {
		p, st := c.Classify(tc.s)
		if p != tc.personal || st != tc.sticky {
			t.Errorf("Classify(%+v) = %v,%v, want %v,%v", tc.s, p, st, tc.personal, tc.sticky)
		}
	}
}

func TestStickyOnlyOnPersonal(t *testing.T) {
	if _, err := Parse([]byte("[[project]]\napp_id='x'\nname='x'\nsticky=true\n")); err == nil {
		t.Fatal("sticky must be rejected on project rules")
	}
}

func TestProjectFor(t *testing.T) {
	c, err := Parse([]byte(full))
	if err != nil {
		t.Fatal(err)
	}
	name, rule, ok := c.ProjectFor(match.Subject{AppID: "code", Title: "a.go — trk — VS Code"})
	if !ok || name != "trk" || rule != &c.Projects[0] {
		t.Fatalf("got %q %v", name, ok)
	}
	name, _, ok = c.ProjectFor(match.Subject{AppID: "firefox", Title: "ticket-42 — Jira"})
	if !ok || name != "ticket 42" {
		t.Fatalf("got %q %v", name, ok)
	}
	if _, _, ok = c.ProjectFor(match.Subject{AppID: "firefox", Title: "news"}); ok {
		t.Fatal("unexpected match")
	}
}

func TestProjectFirstRuleWins(t *testing.T) {
	c, err := Parse([]byte("[[project]]\napp_id='a'\nname='first'\n[[project]]\napp_id='a'\nname='second'\n"))
	if err != nil {
		t.Fatal(err)
	}
	if name, _, _ := c.ProjectFor(match.Subject{AppID: "a"}); name != "first" {
		t.Fatalf("got %q", name)
	}
}

func TestEmptyExpansionIsNoMatch(t *testing.T) {
	// An optional group that captured nothing must not create a "" project.
	c, err := Parse([]byte("[[project]]\ntitle='(?P<p>x*)'\nname='${p}'\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := c.ProjectFor(match.Subject{Title: "abc"}); ok {
		t.Fatal("empty project name must not match")
	}
}

func TestInvalidConfigs(t *testing.T) {
	cases := map[string]string{
		"unknown top-level key":     "foo = 1",
		"unknown personal key":      "[[personal]]\napp_ix = 'x'",
		"empty personal rule":       "[[personal]]",
		"bad regex":                 "[[personal]]\ntitle = '('",
		"bad duration":              "[idle]\ntimeout = 'soon'",
		"idle timeout too short":    "[idle]\ntimeout = '500ms'",
		"negative max_gap":          "[projects]\nmax_gap = '-1m'",
		"project without name":      "[[project]]\napp_id = 'x'",
		"unknown named ref":         "[[project]]\ntitle = '(?P<a>x)'\nname = '${b}'",
		"numbered ref out of range": "[[project]]\ntitle = '(x)'\nname = '$2'",
		"ambiguous numbered ref":    "[[project]]\napp_id = '(a)'\ntitle = '(x)'\nname = '$1'",
		"duplicate group":           "[[project]]\napp_id = '(?P<a>a)'\ntitle = '(?P<a>x)'\nname = '${a}'",
		"bad breaks_on regex":       "[projects]\nbreaks_on = ['(']",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(src)); err == nil {
				t.Fatalf("expected error for:\n%s", src)
			}
		})
	}
}

func TestErrorMentionsRuleIndex(t *testing.T) {
	_, err := Parse([]byte("[[personal]]\napp_id='ok'\n[[personal]]\ntitle='('"))
	if err == nil || !strings.Contains(err.Error(), "personal[1]") {
		t.Fatalf("got %v", err)
	}
}

// The rule lab prefills from the file as JSON and exports back to TOML: rules
// must survive both trips unchanged, quotes and backslashes included.
func TestProjectsSpecRoundTrips(t *testing.T) {
	src := full + `
[[project]]
title = '''it's "quoted" \d+ \\ end'''
name  = 'q'
`
	f, err := decode([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	want := f.ProjectsSpec

	b, err := want.TOML()
	if err != nil {
		t.Fatal(err)
	}
	back, err := decode(b)
	if err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	if !reflect.DeepEqual(back.ProjectsSpec, want) {
		t.Fatalf("TOML round trip:\n%s\ngot  %+v\nwant %+v", b, back.ProjectsSpec, want)
	}
	if strings.Contains(string(b), "0s") {
		t.Errorf("durations not compact:\n%s", b)
	}

	j, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	fromJSON, err := DecodeProjectsJSON(bytes.NewReader(j))
	if err != nil {
		t.Fatalf("%v\n%s", err, j)
	}
	if !reflect.DeepEqual(fromJSON, want) {
		t.Fatalf("JSON round trip:\n%s\ngot  %+v\nwant %+v", j, fromJSON, want)
	}
	if _, err := fromJSON.Compile(); err != nil {
		t.Fatal(err)
	}
}

func TestProjectsJSONStrict(t *testing.T) {
	if _, err := DecodeProjectsJSON(strings.NewReader(`{"project":[{"name":"x","titel":"y"}]}`)); err == nil {
		t.Fatal("unknown key accepted")
	}
	s, err := DecodeProjectsJSON(strings.NewReader(`{"project":[{"name":"a","app_id":"x"},{"name":"${b}","title":"(?P<a>x)"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Compile(); err == nil || !strings.Contains(err.Error(), "project[1]") {
		t.Fatalf("got %v", err)
	}
}
