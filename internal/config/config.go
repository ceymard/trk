// Package config loads and validates trk's TOML configuration.
//
// Validation is strict (unknown keys are errors) because a typo in a personal
// rule would silently leak private data to disk.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/ceymard/trk/internal/match"
	toml "github.com/pelletier/go-toml/v2"
	"github.com/samber/oops"
)

const (
	DefaultIdleTimeout = 5 * time.Minute
	DefaultMaxIdle     = 10 * time.Minute
	DefaultMaxGap      = 30 * time.Minute
	MinIdleTimeout     = time.Second
)

// Config is a validated, compiled configuration.
type Config struct {
	IdleTimeout time.Duration
	Personal    []PersonalRule
	Projects    []ProjectRule
}

// PersonalRule is a compiled [[personal]] entry.
type PersonalRule struct {
	Rule   *match.Rule
	Sticky bool // once matched, the window stays personal until closed
}

// ProjectRule is a compiled [[project]] entry with its effective limits.
type ProjectRule struct {
	Rule   *match.Rule
	Name   string // template
	Limits Limits
}

// Limits govern how far a project is inherited by unmatched spans.
type Limits struct {
	MaxIdle  time.Duration
	MaxGap   time.Duration
	BreaksOn []*regexp.Regexp // app_id regexes
}

// Classify reports whether any personal rule matches, and whether a matching
// rule is sticky.
func (c *Config) Classify(s match.Subject) (personal, sticky bool) {
	for _, r := range c.Personal {
		if r.Rule.Match(s) {
			personal = true
			sticky = sticky || r.Sticky
		}
	}
	return
}

// ProjectFor returns the expanded project name of the first matching rule.
// A rule whose name expands to "" does not match.
func (c *Config) ProjectFor(s match.Subject) (string, *ProjectRule, bool) {
	for i := range c.Projects {
		p := &c.Projects[i]
		caps, ok := p.Rule.Captures(s)
		if !ok {
			continue
		}
		if name := match.Expand(p.Name, caps); name != "" {
			return name, p, true
		}
	}
	return "", nil, false
}

// Load reads and parses the file at path.
func Load(path string) (*Config, error) {
	data, err := read(path)
	if err != nil {
		return nil, err
	}
	c, err := Parse(data)
	if err != nil {
		return nil, oops.In("config").Wrapf(err, "%s", path)
	}
	return c, nil
}

// LoadProjects returns the project rules of the file at path as written, uncompiled.
func LoadProjects(path string) (ProjectsSpec, error) {
	data, err := read(path)
	if err != nil {
		return ProjectsSpec{}, err
	}
	f, err := decode(data)
	if err != nil {
		return ProjectsSpec{}, oops.In("config").Wrapf(err, "%s", path)
	}
	return f.ProjectsSpec, nil
}

func read(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	return data, oops.In("config").Wrapf(err, "read config")
}

// Duration is a duration written as a string such as "10m".
type Duration struct{ time.Duration }

func (d *Duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(string(b))
	if err != nil {
		return oops.In("config").Wrapf(err, "duration")
	}
	d.Duration = v
	return nil
}

// MarshalText writes 10m and 1h30m rather than 10m0s and 1h30m0s.
func (d Duration) MarshalText() ([]byte, error) {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return []byte(s), nil
}

// LimitsSpec is the uncompiled form of [projects] and of a rule's overrides;
// nil fields keep the inherited value.
type LimitsSpec struct {
	MaxIdle  *Duration `toml:"max_idle,omitempty" json:"max_idle,omitempty"`
	MaxGap   *Duration `toml:"max_gap,omitempty" json:"max_gap,omitempty"`
	BreaksOn *[]string `toml:"breaks_on,omitempty" json:"breaks_on,omitempty"`
}

// ProjectSpec is the uncompiled form of a [[project]] rule.
type ProjectSpec struct {
	Name string `toml:"name" json:"name"`
	match.Spec
	LimitsSpec
}

// ProjectsSpec is the uncompiled project part of a config file.
type ProjectsSpec struct {
	Defaults LimitsSpec    `toml:"projects,omitempty" json:"projects"`
	Rules    []ProjectSpec `toml:"project" json:"project"`
}

type personalSpec struct {
	match.Spec
	Sticky bool `toml:"sticky"`
}

type fileSpec struct {
	Idle struct {
		Timeout *Duration `toml:"timeout"`
	} `toml:"idle"`
	Personal []personalSpec `toml:"personal"`
	ProjectsSpec
}

// Parse decodes and validates a configuration.
func Parse(data []byte) (*Config, error) {
	f, err := decode(data)
	if err != nil {
		return nil, err
	}

	c := &Config{IdleTimeout: DefaultIdleTimeout}
	if f.Idle.Timeout != nil {
		c.IdleTimeout = f.Idle.Timeout.Duration
	}
	if c.IdleTimeout < MinIdleTimeout {
		return nil, oops.In("config").Errorf("idle.timeout must be at least %v", MinIdleTimeout)
	}

	for i, s := range f.Personal {
		r, err := match.Compile(s.Spec)
		if err != nil {
			return nil, oops.In("config").Wrapf(err, "personal[%d]", i)
		}
		c.Personal = append(c.Personal, PersonalRule{Rule: r, Sticky: s.Sticky})
	}

	if c.Projects, err = f.Compile(); err != nil {
		return nil, err
	}
	return c, nil
}

func decode(data []byte) (fileSpec, error) {
	var f fileSpec
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		var strict *toml.StrictMissingError
		if errors.As(err, &strict) {
			return f, oops.In("config").New(strict.String())
		}
		return f, oops.In("config").Wrapf(err, "parse")
	}
	return f, nil
}

// DecodeProjectsJSON reads project rules as JSON, with the same keys as the
// config file; unknown keys are errors, as in the file.
func DecodeProjectsJSON(r io.Reader) (ProjectsSpec, error) {
	var s ProjectsSpec
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	return s, oops.In("config").Wrapf(dec.Decode(&s), "decode project rules")
}

// TOML encodes the rules as config file sections.
func (s ProjectsSpec) TOML() ([]byte, error) {
	b, err := toml.Marshal(s)
	return b, oops.In("config").Wrapf(err, "encode project rules")
}

// Compile validates the rules; errors name the faulty rule (project[i]).
func (s ProjectsSpec) Compile() ([]ProjectRule, error) {
	defaults, err := applyLimits(Limits{MaxIdle: DefaultMaxIdle, MaxGap: DefaultMaxGap}, s.Defaults)
	if err != nil {
		return nil, oops.In("config").Wrapf(err, "projects")
	}
	var out []ProjectRule
	for i, r := range s.Rules {
		p, err := compileProject(r, defaults)
		if err != nil {
			return nil, oops.In("config").Wrapf(err, "project[%d]", i)
		}
		out = append(out, p)
	}
	return out, nil
}

func compileProject(s ProjectSpec, defaults Limits) (ProjectRule, error) {
	if s.Name == "" {
		return ProjectRule{}, oops.In("config").New("name is required")
	}
	r, err := match.Compile(s.Spec)
	if err != nil {
		return ProjectRule{}, err
	}
	named, numbered := match.TemplateRefs(s.Name)
	groups := r.GroupNames()
	for _, n := range named {
		if !groups[n] {
			return ProjectRule{}, oops.In("config").Errorf("name references unknown group %q", n)
		}
	}
	if len(numbered) > 0 && !r.HasUnambiguousNumbered() {
		return ProjectRule{}, oops.In("config").New("name uses numbered groups but several matchers have capture groups; use named groups")
	}
	for _, n := range numbered {
		if n > r.NumGroups() {
			return ProjectRule{}, oops.In("config").Errorf("name references group $%d but only %d exist", n, r.NumGroups())
		}
	}
	l, err := applyLimits(defaults, s.LimitsSpec)
	if err != nil {
		return ProjectRule{}, err
	}
	return ProjectRule{Rule: r, Name: s.Name, Limits: l}, nil
}

func applyLimits(base Limits, s LimitsSpec) (Limits, error) {
	if s.MaxIdle != nil {
		if s.MaxIdle.Duration < 0 {
			return Limits{}, oops.In("config").New("max_idle must not be negative")
		}
		base.MaxIdle = s.MaxIdle.Duration
	}
	if s.MaxGap != nil {
		if s.MaxGap.Duration < 0 {
			return Limits{}, oops.In("config").New("max_gap must not be negative")
		}
		base.MaxGap = s.MaxGap.Duration
	}
	if s.BreaksOn != nil {
		base.BreaksOn = nil
		for i, expr := range *s.BreaksOn {
			re, err := regexp.Compile(expr)
			if err != nil {
				return Limits{}, oops.In("config").Wrapf(err, "breaks_on[%d]", i)
			}
			base.BreaksOn = append(base.BreaksOn, re)
		}
	}
	return base, nil
}
