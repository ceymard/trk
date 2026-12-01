// Package project assigns projects to recorded spans at read time.
//
// A Window span matching a [[project]] rule gets that project ("matched").
// Unmatched Window spans inherit the current project ("inherited"), forward
// only, until a break:
//   - a contiguous run of Idle/Personal/None spans and unrecorded holes
//     longer than the project's max_idle;
//   - cumulative unmatched Window time since the last match exceeding max_gap
//     (the span crossing the limit is not inherited);
//   - focus on a program whose app_id matches breaks_on (that span is not
//     inherited either).
//
// Idle, Personal and None spans never belong to a project.
package project

import (
	"time"

	"github.com/ceymard/trk/internal/config"
	"github.com/ceymard/trk/internal/span"
)

// Assignment is the project of one span; Project is "" when unassigned.
type Assignment struct {
	Project   string
	Inherited bool
}

// Assign returns one Assignment per span. spans must be in chronological
// order.
func Assign(cfg *config.Config, spans []span.Span) []Assignment {
	out := make([]Assignment, len(spans))

	var (
		current string
		limits  config.Limits
		gap     time.Duration // unmatched window time since last match
		awayRun time.Duration // contiguous away time
		prevEnd time.Time
	)
	reset := func() { current, gap = "", 0 }

	for i, s := range spans {
		if !prevEnd.IsZero() && s.Start.After(prevEnd) {
			awayRun += s.Start.Sub(prevEnd) // unrecorded time is away time
		}
		if e := s.End(); e.After(prevEnd) {
			prevEnd = e
		}
		if current != "" && awayRun > limits.MaxIdle {
			reset()
		}

		if s.Kind != span.Window {
			awayRun += s.Duration
			if current != "" && awayRun > limits.MaxIdle {
				reset()
			}
			continue
		}
		awayRun = 0

		if name, rule, ok := cfg.ProjectFor(s.Subject); ok {
			current, limits, gap = name, rule.Limits, 0
			out[i] = Assignment{Project: name}
			continue
		}
		if current == "" {
			continue
		}
		if breaksOn(limits, s.Subject.AppID) {
			reset()
			continue
		}
		gap += s.Duration
		if gap > limits.MaxGap {
			reset()
			continue
		}
		out[i] = Assignment{Project: current, Inherited: true}
	}
	return out
}

func breaksOn(l config.Limits, appID string) bool {
	for _, re := range l.BreaksOn {
		if re.MatchString(appID) {
			return true
		}
	}
	return false
}
