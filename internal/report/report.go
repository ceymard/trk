// Package report aggregates spans into nested groups.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ceymard/trk/internal/config"
	"github.com/ceymard/trk/internal/project"
	"github.com/ceymard/trk/internal/span"
	"github.com/samber/oops"
)

// Keys are the valid grouping keys.
var Keys = []string{"project", "program", "title", "day", "hour"}

const (
	personalKey  = "(personal)"
	noProjectKey = "(no project)"
)

// Options select the grouping.
type Options struct {
	By              []string
	IncludePersonal bool
	Verbose         bool // show matched/inherited project time
}

// Totals by span kind. Active is window time, excluding personal.
type Totals struct {
	Active, Personal, Idle, None time.Duration
}

// Node is one group; Matched/Inherited split project time.
type Node struct {
	Key       string
	Duration  time.Duration
	Matched   time.Duration
	Inherited time.Duration
	Children  []*Node

	index map[string]*Node
}

// Report is the result of Build.
type Report struct {
	Opts   Options
	Totals Totals
	Groups []*Node
}

// Build aggregates spans (chronological) into a Report.
func Build(cfg *config.Config, spans []span.Span, opts Options) (*Report, error) {
	if err := checkKeys(opts.By); err != nil {
		return nil, err
	}
	assign := project.Assign(cfg, spans)
	root := &Node{}
	r := &Report{Opts: opts}

	for i, s := range spans {
		switch s.Kind {
		case span.Idle:
			r.Totals.Idle += s.Duration
			continue
		case span.None:
			r.Totals.None += s.Duration
			continue
		case span.Personal:
			r.Totals.Personal += s.Duration
		case span.Window:
			r.Totals.Active += s.Duration
		}
		for _, part := range parts(s, opts.By) {
			n := root
			for _, k := range groupPath(part, assign[i], opts) {
				n = n.child(k)
				n.Duration += part.Duration
				if assign[i].Project != "" {
					if assign[i].Inherited {
						n.Inherited += part.Duration
					} else {
						n.Matched += part.Duration
					}
				}
			}
		}
	}
	root.sort()
	r.Groups = root.Children
	return r, nil
}

func checkKeys(by []string) error {
	for _, k := range by {
		if !valid(k) {
			return oops.In("report").Errorf("unknown grouping key %q (valid: %s)", k, strings.Join(Keys, ", "))
		}
	}
	return nil
}

// groupPath is the report row a span part counts toward. Personal time
// collapses into one opaque row unless IncludePersonal.
func groupPath(part span.Span, a project.Assignment, opts Options) []string {
	if part.Kind == span.Personal && !opts.IncludePersonal {
		return []string{personalKey}
	}
	path := make([]string, len(opts.By))
	for j, k := range opts.By {
		path[j] = keyOf(k, part, a)
	}
	return path
}

func valid(k string) bool {
	for _, v := range Keys {
		if k == v {
			return true
		}
	}
	return false
}

func keyOf(k string, s span.Span, a project.Assignment) string {
	switch k {
	case "project":
		if a.Project == "" {
			return noProjectKey
		}
		return a.Project
	case "program":
		if s.Subject.AppID != "" {
			return s.Subject.AppID
		}
		if s.Subject.ExePath != "" {
			return filepath.Base(s.Subject.ExePath)
		}
		return "(unknown)"
	case "title":
		if s.Kind == span.Personal {
			return personalKey
		}
		return s.Subject.Title
	case "day":
		return s.Start.Format(time.DateOnly)
	case "hour":
		return fmt.Sprintf("%02d:00", s.Start.Hour())
	}
	return ""
}

// parts cuts a span at local hours when grouping by hour, else at local
// midnights, so that day and hour keys hold for the whole part.
func parts(s span.Span, by []string) []span.Span {
	next := nextMidnight
	if slices.Contains(by, "hour") {
		next = nextHour
	}
	var out []span.Span
	for s.Duration > 0 {
		b := next(s.Start)
		if !s.End().After(b) {
			return append(out, s)
		}
		part := s
		part.Duration = b.Sub(s.Start)
		out = append(out, part)
		s.Duration -= part.Duration
		s.Start = b
	}
	return out
}

func nextMidnight(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, t.Location())
}

// nextHour adds what remains of the local hour, rather than building h+1 with
// time.Date, which is ambiguous when clocks go back.
func nextHour(t time.Time) time.Time {
	in := time.Duration(t.Minute())*time.Minute + time.Duration(t.Second())*time.Second + time.Duration(t.Nanosecond())
	return t.Add(time.Hour - in)
}

func (n *Node) child(k string) *Node {
	if n.index == nil {
		n.index = map[string]*Node{}
	}
	c, ok := n.index[k]
	if !ok {
		c = &Node{Key: k}
		n.index[k] = c
		n.Children = append(n.Children, c)
	}
	return c
}

func (n *Node) sort() {
	sort.SliceStable(n.Children, func(i, j int) bool {
		if n.Children[i].Duration != n.Children[j].Duration {
			return n.Children[i].Duration > n.Children[j].Duration
		}
		return n.Children[i].Key < n.Children[j].Key
	})
	for _, c := range n.Children {
		c.sort()
	}
}

// FormatDuration renders 45s, 6m, 1h30m (rounded to the minute above 1m).
func FormatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Round(time.Second).Seconds()))
	}
	m := int(d.Round(time.Minute).Minutes())
	if m < 60 {
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%dh%02dm", m/60, m%60)
}

// WriteText writes an indented tree.
func (r *Report) WriteText(w io.Writer) {
	t := r.Totals
	fmt.Fprintf(w, "active %s   personal %s   idle %s   none %s\n\n",
		FormatDuration(t.Active), FormatDuration(t.Personal), FormatDuration(t.Idle), FormatDuration(t.None))
	width := 0
	var measure func([]*Node, int)
	measure = func(ns []*Node, depth int) {
		for _, n := range ns {
			if l := depth*2 + len([]rune(n.Key)); l > width {
				width = l
			}
			measure(n.Children, depth+1)
		}
	}
	measure(r.Groups, 0)
	if width > 70 {
		width = 70
	}
	var print func([]*Node, int)
	print = func(ns []*Node, depth int) {
		for _, n := range ns {
			label := strings.Repeat("  ", depth) + truncate(n.Key, width-depth*2)
			line := fmt.Sprintf("%-*s  %7s", width, label, FormatDuration(n.Duration))
			if r.Opts.Verbose && (n.Matched > 0 || n.Inherited > 0) {
				line += fmt.Sprintf("   matched %s  inherited %s", FormatDuration(n.Matched), FormatDuration(n.Inherited))
			}
			fmt.Fprintln(w, line)
			print(n.Children, depth+1)
		}
	}
	print(r.Groups, 0)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n || n < 2 {
		return s
	}
	return string(r[:n-1]) + "…"
}

type jsonNode struct {
	Key       string      `json:"key"`
	Seconds   int64       `json:"seconds"`
	Matched   int64       `json:"matched_seconds,omitempty"`
	Inherited int64       `json:"inherited_seconds,omitempty"`
	Children  []*jsonNode `json:"children,omitempty"`
}

// JSON is the report as written by WriteJSON (durations in seconds).
func (r *Report) JSON() any {
	var conv func([]*Node) []*jsonNode
	conv = func(ns []*Node) []*jsonNode {
		var out []*jsonNode
		for _, n := range ns {
			out = append(out, &jsonNode{Key: n.Key, Seconds: secs(n.Duration), Matched: secs(n.Matched),
				Inherited: secs(n.Inherited), Children: conv(n.Children)})
		}
		return out
	}
	return map[string]any{
		"by": r.Opts.By,
		"totals": map[string]int64{
			"active": secs(r.Totals.Active), "personal": secs(r.Totals.Personal),
			"idle": secs(r.Totals.Idle), "none": secs(r.Totals.None),
		},
		"groups": conv(r.Groups),
	}
}

// WriteJSON writes the report as indented JSON.
func (r *Report) WriteJSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r.JSON())
}

func secs(d time.Duration) int64 { return int64(d.Round(time.Second).Seconds()) }

// Range turns inclusive YYYY-MM-DD bounds into [start, end) local midnights.
// An empty from is the day of now, an empty to is from.
func Range(from, to string, now time.Time) (start, end time.Time, err error) {
	if start, err = day(from, now); err != nil {
		return start, end, oops.In("report").Wrapf(err, "from")
	}
	last, err := day(to, start)
	if err != nil {
		return start, end, oops.In("report").Wrapf(err, "to")
	}
	if end = last.AddDate(0, 0, 1); !end.After(start) {
		return start, end, oops.In("report").New("to is before from")
	}
	return start, end, nil
}

func day(s string, def time.Time) (time.Time, error) {
	if s == "" {
		y, m, d := def.Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.Local), nil
	}
	return time.ParseInLocation(time.DateOnly, s, time.Local)
}
