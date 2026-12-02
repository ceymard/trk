// Package match implements the regex rules shared by personal filters and
// project rules: a rule holds up to one RE2 regex per window field, and
// matches when every present regex matches (AND).
package match

import (
	"regexp"
	"strings"

	"github.com/samber/oops"
)

// Subject is what a rule is evaluated against.
type Subject struct {
	AppID   string
	ExePath string
	Cmdline string // arguments joined with single spaces
	Title   string
}

// Spec is the uncompiled form of a rule, as found in the config file.
// Empty fields are ignored.
type Spec struct {
	AppID   string `toml:"app_id,omitempty" json:"app_id,omitempty"`
	ExePath string `toml:"exe_path,omitempty" json:"exe_path,omitempty"`
	Cmdline string `toml:"cmdline,omitempty" json:"cmdline,omitempty"`
	Title   string `toml:"title,omitempty" json:"title,omitempty"`
}

type field struct {
	name string
	re   *regexp.Regexp
	get  func(Subject) string
}

// Rule is a compiled Spec.
type Rule struct {
	fields []field
}

// Compile validates and compiles a Spec. It fails when no field is set, when a
// regex is invalid, or when the same named group appears in two fields.
func Compile(s Spec) (*Rule, error) {
	raw := []struct {
		name, expr string
		get        func(Subject) string
	}{
		{"app_id", s.AppID, func(x Subject) string { return x.AppID }},
		{"exe_path", s.ExePath, func(x Subject) string { return x.ExePath }},
		{"cmdline", s.Cmdline, func(x Subject) string { return x.Cmdline }},
		{"title", s.Title, func(x Subject) string { return x.Title }},
	}
	r := &Rule{}
	seen := map[string]string{}
	for _, f := range raw {
		if f.expr == "" {
			continue
		}
		re, err := regexp.Compile(f.expr)
		if err != nil {
			return nil, oops.In("config").Wrapf(err, "%s", f.name)
		}
		for _, g := range re.SubexpNames() {
			if g == "" {
				continue
			}
			if other, dup := seen[g]; dup {
				return nil, oops.In("config").Errorf("named group %q defined in both %s and %s", g, other, f.name)
			}
			seen[g] = f.name
		}
		r.fields = append(r.fields, field{f.name, re, f.get})
	}
	if len(r.fields) == 0 {
		return nil, oops.In("config").New("rule has no matcher (need at least one of app_id, exe_path, cmdline, title)")
	}
	return r, nil
}

// Match reports whether every field regex matches the subject.
func (r *Rule) Match(s Subject) bool {
	for _, f := range r.fields {
		if !f.re.MatchString(f.get(s)) {
			return false
		}
	}
	return true
}

// Captures holds the groups captured by a matching rule.
// Numbered comes from the only field that has unnamed groups (see
// HasUnambiguousNumbered); index 0 is that field's whole match.
type Captures struct {
	Named    map[string]string
	Numbered []string
}

// Captures matches the rule and collects capture groups.
func (r *Rule) Captures(s Subject) (Captures, bool) {
	c := Captures{Named: map[string]string{}}
	for _, f := range r.fields {
		m := f.re.FindStringSubmatch(f.get(s))
		if m == nil {
			return Captures{}, false
		}
		for i, name := range f.re.SubexpNames() {
			if name != "" {
				c.Named[name] = m[i]
			}
		}
		if f.re.NumSubexp() > 0 && c.Numbered == nil {
			c.Numbered = m
		}
	}
	return c, true
}

// HasUnambiguousNumbered is false when capture groups exist in more than one
// field, in which case $1… in a template cannot be attributed.
func (r *Rule) HasUnambiguousNumbered() bool {
	n := 0
	for _, f := range r.fields {
		if f.re.NumSubexp() > 0 {
			n++
		}
	}
	return n <= 1
}

// GroupNames lists the named groups across all fields.
func (r *Rule) GroupNames() map[string]bool {
	out := map[string]bool{}
	for _, f := range r.fields {
		for _, g := range f.re.SubexpNames() {
			if g != "" {
				out[g] = true
			}
		}
	}
	return out
}

// NumGroups is the number of numbered groups available to templates (that of
// the first field that has groups).
func (r *Rule) NumGroups() int {
	for _, f := range r.fields {
		if n := f.re.NumSubexp(); n > 0 {
			return n
		}
	}
	return 0
}

// Expand substitutes $name, ${name}, $N, ${N} and $$ in tmpl, with the same
// name syntax as regexp.Expand (longest run of letters, digits, underscore).
// Unknown references expand to "".
func Expand(tmpl string, c Captures) string {
	var b strings.Builder
	walk(tmpl, func(lit string) { b.WriteString(lit) }, func(name string) {
		if num, ok := atoi(name); ok {
			if num < len(c.Numbered) {
				b.WriteString(c.Numbered[num])
			}
			return
		}
		b.WriteString(c.Named[name])
	})
	return b.String()
}

// TemplateRefs lists the named and numbered references used in tmpl, in order.
func TemplateRefs(tmpl string) (named []string, numbered []int) {
	walk(tmpl, func(string) {}, func(name string) {
		if num, ok := atoi(name); ok {
			numbered = append(numbered, num)
		} else {
			named = append(named, name)
		}
	})
	return
}

func walk(tmpl string, lit func(string), ref func(string)) {
	for len(tmpl) > 0 {
		i := strings.IndexByte(tmpl, '$')
		if i < 0 {
			lit(tmpl)
			return
		}
		lit(tmpl[:i])
		tmpl = tmpl[i+1:]
		if strings.HasPrefix(tmpl, "$") {
			lit("$")
			tmpl = tmpl[1:]
			continue
		}
		braced := strings.HasPrefix(tmpl, "{")
		rest := tmpl
		if braced {
			rest = tmpl[1:]
		}
		n := 0
		for n < len(rest) && isNameChar(rest[n]) {
			n++
		}
		if n == 0 || (braced && (n >= len(rest) || rest[n] != '}')) {
			lit("$") // malformed reference: keep literally
			continue
		}
		ref(rest[:n])
		if braced {
			tmpl = rest[n+1:]
		} else {
			tmpl = rest[n:]
		}
	}
}

func isNameChar(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func atoi(s string) (int, bool) {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int(s[i]-'0')
	}
	return n, true
}
