// Package idle watches user idleness through the Wayland ext-idle-notify-v1
// protocol. The inhibitor-respecting notification is used, so video playback
// with an idle inhibitor counts as activity.
package idle

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/rajveermalviya/go-wayland/wayland/client"
	notify "github.com/rajveermalviya/go-wayland/wayland/staging/ext-idle-notify-v1"
	"github.com/samber/oops"
)

// SocketPath resolves the Wayland socket: explicit path, else
// $WAYLAND_DISPLAY (absolute, or relative to $XDG_RUNTIME_DIR), else
// wayland-0.
func SocketPath(explicit string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	d := os.Getenv("WAYLAND_DISPLAY")
	if d == "" {
		d = "wayland-0"
	}
	if filepath.IsAbs(d) {
		return d, nil
	}
	rt := os.Getenv("XDG_RUNTIME_DIR")
	if rt == "" {
		return "", oops.In("wayland").New("XDG_RUNTIME_DIR is not set")
	}
	return filepath.Join(rt, d), nil
}

// Watch connects to the Wayland socket, registers an idle notification with
// the given timeout and calls fn(true) on idle, fn(false) on resume, from the
// calling goroutine. It returns when the connection fails, or with ctx.Err()
// when ctx is cancelled.
func Watch(ctx context.Context, socket string, timeout time.Duration, fn func(idle bool)) error {
	display, err := client.Connect(socket)
	if err != nil {
		return oops.In("wayland").Wrapf(err, "connect %s", socket)
	}
	wctx := display.Context()
	stop := context.AfterFunc(ctx, func() { wctx.Close() })
	defer stop()
	defer wctx.Close()

	registry, err := display.GetRegistry()
	if err != nil {
		return oops.In("wayland").Wrapf(err, "get registry")
	}
	var (
		seat     *client.Seat
		notifier *notify.IdleNotifier
		bindErr  error
	)
	registry.SetGlobalHandler(func(e client.RegistryGlobalEvent) {
		switch e.Interface {
		case "wl_seat":
			if seat == nil {
				seat = client.NewSeat(wctx)
				bindErr = cmp.Or(bindErr, registry.Bind(e.Name, e.Interface, 1, seat))
			}
		case "ext_idle_notifier_v1":
			notifier = notify.NewIdleNotifier(wctx)
			bindErr = cmp.Or(bindErr, registry.Bind(e.Name, e.Interface, 1, notifier))
		}
	})
	if err := roundtrip(display); err != nil {
		return wrap(ctx, err)
	}
	if bindErr != nil {
		return oops.In("wayland").Wrapf(bindErr, "bind globals")
	}
	if seat == nil {
		return oops.In("wayland").New("no wl_seat")
	}
	if notifier == nil {
		return oops.In("wayland").New("compositor does not support ext_idle_notifier_v1")
	}

	n, err := notifier.GetIdleNotification(uint32(timeout.Milliseconds()), seat)
	if err != nil {
		return oops.In("wayland").Wrapf(err, "get idle notification")
	}
	n.SetIdledHandler(func(notify.IdleNotificationIdledEvent) { fn(true) })
	n.SetResumedHandler(func(notify.IdleNotificationResumedEvent) { fn(false) })
	for {
		if err := wctx.Dispatch(); err != nil {
			return wrap(ctx, err)
		}
	}
}

func roundtrip(display *client.Display) error {
	cb, err := display.Sync()
	if err != nil {
		return oops.In("wayland").Wrapf(err, "sync")
	}
	done := false
	cb.SetDoneHandler(func(client.CallbackDoneEvent) { done = true })
	for !done {
		if err := display.Context().Dispatch(); err != nil {
			return oops.In("wayland").Wrapf(err, "dispatch")
		}
	}
	return nil
}

func wrap(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return oops.In("wayland").Wrapf(err, "dispatch")
}
