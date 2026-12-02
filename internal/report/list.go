package report

import (
	"regexp"
	"slices"
	"time"

	"github.com/ceymard/trk/internal/config"
	"github.com/ceymard/trk/internal/project"
	"github.com/ceymard/trk/internal/span"
)

// Row is one span of a span list. It deliberately has no command line:
// command lines can hold private URLs.
type Row struct {
	Start     time.Time
	Duration  time.Duration
	Kind      span.Kind
	Program   string // "" for personal spans collapsed into (personal)
	Project   string
	Inherited bool
	Title     string
}

// Filter selects the spans behind a report row.
type Filter struct {
	Options                // grouping of the report the row comes from
	Path    []string       // keys of the row and its parents, from the top
	Title   *regexp.Regexp // nil matches any title
	Limit   int            // 0 is unlimited
}

// List returns the window and personal spans counted in the report row named
// by f.Path, each reduced to its parts counted in that row, so their
// durations add up to the row's. truncated reports that Limit cut the list.
func List(cfg *config.Config, spans []span.Span, f Filter) (rows []Row, truncated bool, err error) {
	if err := checkKeys(f.By); err != nil {
		return nil, false, err
	}
	assign := project.Assign(cfg, spans)
	for i, s := range spans {
		if s.Kind != span.Window && s.Kind != span.Personal {
			continue
		}
		if f.Title != nil && !f.Title.MatchString(s.Subject.Title) {
			continue
		}
		var row *Row
		for _, part := range parts(s, f.By) {
			p := groupPath(part, assign[i], f.Options)
			if len(p) < len(f.Path) || !slices.Equal(p[:len(f.Path)], f.Path) {
				continue
			}
			if row == nil {
				row = &Row{Start: part.Start, Kind: s.Kind, Project: assign[i].Project, Inherited: assign[i].Inherited}
				if s.Kind == span.Window || f.IncludePersonal {
					row.Program = keyOf("program", part, assign[i])
					row.Title = keyOf("title", part, assign[i])
				}
			}
			row.Duration += part.Duration
		}
		if row == nil {
			continue
		}
		if f.Limit > 0 && len(rows) == f.Limit {
			return rows, true, nil
		}
		rows = append(rows, *row)
	}
	return rows, false, nil
}
