// Package span defines the recorded unit of time shared by the recorder,
// the store and the reports.
package span

import (
	"time"

	"github.com/ceymard/trk/internal/match"
)

// Kind mirrors the kinds table in the database.
type Kind int

const (
	None     Kind = 0 // no focused window
	Window   Kind = 1
	Idle     Kind = 2
	Personal Kind = 3
)

func (k Kind) String() string {
	switch k {
	case None:
		return "none"
	case Window:
		return "window"
	case Idle:
		return "idle"
	case Personal:
		return "personal"
	}
	return "unknown"
}

// Span is a contiguous stretch of time. Subject is only meaningful for
// Window spans; Personal spans carry at most AppID and ExePath.
type Span struct {
	Start    time.Time
	Duration time.Duration
	Kind     Kind
	Subject  match.Subject
}

// End is Start + Duration.
func (s Span) End() time.Time { return s.Start.Add(s.Duration) }
