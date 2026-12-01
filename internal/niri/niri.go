// Package niri reads the niri compositor's IPC event stream.
//
// Only the events trk needs are decoded; every other event type, and unknown
// fields, are skipped so that newer niri versions don't break the stream.
package niri

import (
	"bufio"
	"context"
	"encoding/json"
	"net"

	"github.com/samber/oops"
)

// Window is the subset of niri's window object that trk uses.
type Window struct {
	ID        uint64 `json:"id"`
	Title     string `json:"title"`
	AppID     string `json:"app_id"`
	PID       int    `json:"pid"`
	IsFocused bool   `json:"is_focused"`
}

// Event is one of the types below.
type Event interface{ isEvent() }

// WindowsChanged carries the full window list (sent first on connection).
type WindowsChanged struct{ Windows []Window }

// WindowOpenedOrChanged is sent for new windows and on any window change,
// including title changes. A newly opened window may arrive focused without
// a separate WindowFocusChanged.
type WindowOpenedOrChanged struct{ Window Window }

// WindowClosed is sent when a window closes.
type WindowClosed struct{ ID uint64 }

// WindowFocusChanged: ID is nil when nothing is focused (launcher, empty
// workspace, overview opening).
type WindowFocusChanged struct{ ID *uint64 }

// OverviewOpenedOrClosed is sent when the overview toggles.
type OverviewOpenedOrClosed struct{ IsOpen bool }

func (WindowsChanged) isEvent()         {}
func (WindowOpenedOrChanged) isEvent()  {}
func (WindowClosed) isEvent()           {}
func (WindowFocusChanged) isEvent()     {}
func (OverviewOpenedOrClosed) isEvent() {}

// Stream connects to the niri socket at path, requests the event stream and
// calls fn for each decoded event, from the calling goroutine. It returns when
// the connection fails or ctx is cancelled (then with ctx.Err()).
func Stream(ctx context.Context, path string, fn func(Event)) error {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return ctxErr(ctx, err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	if _, err := conn.Write([]byte("\"EventStream\"\n")); err != nil {
		return oops.In("niri").Wrapf(err, "request event stream")
	}
	r := bufio.NewReaderSize(conn, 64<<10)

	line, err := r.ReadBytes('\n')
	if err != nil {
		return ctxErr(ctx, err)
	}
	var reply struct {
		Ok  json.RawMessage
		Err *string
	}
	if err := json.Unmarshal(line, &reply); err != nil {
		return oops.In("niri").Wrapf(err, "decode reply")
	}
	if reply.Err != nil {
		return oops.In("niri").Errorf("event stream refused: %s", *reply.Err)
	}

	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			return ctxErr(ctx, err)
		}
		if ev, ok := decode(line); ok {
			fn(ev)
		}
	}
}

func ctxErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return oops.In("niri").Wrapf(err, "stream")
}

func decode(line []byte) (Event, bool) {
	var raw map[string]json.RawMessage
	if json.Unmarshal(line, &raw) != nil || len(raw) != 1 {
		return nil, false
	}
	for kind, body := range raw {
		switch kind {
		case "WindowsChanged":
			var v struct{ Windows []Window }
			if json.Unmarshal(body, &v) == nil {
				return WindowsChanged{Windows: v.Windows}, true
			}
		case "WindowOpenedOrChanged":
			var v struct{ Window Window }
			if json.Unmarshal(body, &v) == nil {
				return WindowOpenedOrChanged{Window: v.Window}, true
			}
		case "WindowClosed":
			var v struct{ ID uint64 }
			if json.Unmarshal(body, &v) == nil {
				return WindowClosed{ID: v.ID}, true
			}
		case "WindowFocusChanged":
			var v struct{ ID *uint64 }
			if json.Unmarshal(body, &v) == nil {
				return WindowFocusChanged{ID: v.ID}, true
			}
		case "OverviewOpenedOrClosed":
			var v struct {
				IsOpen bool `json:"is_open"`
			}
			if json.Unmarshal(body, &v) == nil {
				return OverviewOpenedOrClosed{IsOpen: v.IsOpen}, true
			}
		}
	}
	return nil, false
}
