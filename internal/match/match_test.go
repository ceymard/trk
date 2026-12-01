package match

import (
	"strings"
	"testing"
)

var firefoxPrivate = Subject{
	AppID:   "firefox",
	ExePath: "/usr/lib/firefox/firefox",
	Cmdline: "/usr/lib/firefox/firefox",
	Title:   "Some page — Mozilla Firefox Private Browsing",
}

func TestCompileRequiresAtLeastOneField(t *testing.T) {
	if _, err := Compile(Spec{}); err == nil {
		t.Fatal("expected error for empty spec")
	}
}

func TestCompileRejectsInvalidRegex(t *testing.T) {
	_, err := Compile(Spec{Title: "("})
	if err == nil || !strings.Contains(err.Error(), "title") {
		t.Fatalf("expected title regex error, got %v", err)
	}
}

func TestMatchANDsFields(t *testing.T) {
	cases := []struct {
		name string
		spec Spec
		want bool
	}{
		{"single field match", Spec{AppID: "^firefox$"}, true},
		{"single field miss", Spec{AppID: "^chromium$"}, false},
		{"all fields match", Spec{AppID: "^firefox$", Title: "Private Browsing"}, true},
		{"one field misses", Spec{AppID: "^firefox$", Title: "Incognito"}, false},
		{"exe path", Spec{ExePath: "/firefox$"}, true},
		{"cmdline", Spec{Cmdline: "--private-window"}, false},
		{"unanchored is substring", Spec{AppID: "fox"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, err := Compile(c.spec)
			if err != nil {
				t.Fatal(err)
			}
			if got := r.Match(firefoxPrivate); got != c.want {
				t.Fatalf("Match = %v, want %v", got, c.want)
			}
		})
	}
}

func TestCaptures(t *testing.T) {
	s := Subject{AppID: "code", Title: "main.go — trk — ~/projects/trk"}
	t.Run("named groups from several fields", func(t *testing.T) {
		r, err := Compile(Spec{AppID: `^(?P<app>code|kitty)$`, Title: `— (?P<repo>[\w-]+) —`})
		if err != nil {
			t.Fatal(err)
		}
		caps, ok := r.Captures(s)
		if !ok {
			t.Fatal("expected match")
		}
		if caps.Named["app"] != "code" || caps.Named["repo"] != "trk" {
			t.Fatalf("unexpected captures %+v", caps)
		}
	})
	t.Run("numbered groups", func(t *testing.T) {
		r, err := Compile(Spec{Title: `— ([\w-]+) —`})
		if err != nil {
			t.Fatal(err)
		}
		caps, ok := r.Captures(s)
		if !ok || len(caps.Numbered) != 2 || caps.Numbered[1] != "trk" {
			t.Fatalf("unexpected captures %+v ok=%v", caps, ok)
		}
	})
	t.Run("no match", func(t *testing.T) {
		r, _ := Compile(Spec{AppID: "^kitty$"})
		if _, ok := r.Captures(s); ok {
			t.Fatal("expected no match")
		}
	})
}

func TestDuplicateNamedGroupAcrossFieldsIsError(t *testing.T) {
	_, err := Compile(Spec{AppID: `(?P<x>.)`, Title: `(?P<x>.)`})
	if err == nil {
		t.Fatal("expected duplicate group error")
	}
}

func TestNumberedGroupsInSeveralFieldsAreAmbiguous(t *testing.T) {
	r, err := Compile(Spec{AppID: `(a)`, Title: `(b)`})
	if err != nil {
		t.Fatal(err)
	}
	if r.HasUnambiguousNumbered() {
		t.Fatal("numbered groups spread over two fields must be ambiguous")
	}
	r, _ = Compile(Spec{AppID: `^code$`, Title: `(b)`})
	if !r.HasUnambiguousNumbered() {
		t.Fatal("numbered groups in a single field must be unambiguous")
	}
}

func TestExpand(t *testing.T) {
	caps := Captures{Named: map[string]string{"repo": "trk"}, Numbered: []string{"whole", "one"}}
	cases := map[string]string{
		"${repo}":      "trk",
		"$repo":        "trk",
		"p-${repo}-x":  "p-trk-x",
		"$1":           "one",
		"$$":           "$",
		"static":       "static",
		"${repo}/${1}": "trk/one",
	}
	for tmpl, want := range cases {
		if got := Expand(tmpl, caps); got != want {
			t.Errorf("Expand(%q) = %q, want %q", tmpl, got, want)
		}
	}
}

func TestTemplateRefs(t *testing.T) {
	named, numbered := TemplateRefs("${repo}-$1-$$-$other")
	if len(named) != 2 || named[0] != "repo" || named[1] != "other" {
		t.Fatalf("named = %v", named)
	}
	if len(numbered) != 1 || numbered[0] != 1 {
		t.Fatalf("numbered = %v", numbered)
	}
}
