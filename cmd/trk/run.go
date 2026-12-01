package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/ceymard/trk/internal/config"
	"github.com/ceymard/trk/internal/idle"
	"github.com/ceymard/trk/internal/niri"
	"github.com/ceymard/trk/internal/recorder"
	"github.com/ceymard/trk/internal/store"
	"github.com/fsnotify/fsnotify"
	"github.com/samber/oops"
)

const (
	heartbeat      = 30 * time.Second
	suspendSlack   = 5 * time.Second
	maxBackoff     = 30 * time.Second
	reloadDebounce = 200 * time.Millisecond
)

func runCmd(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "config file")
	dbPath := fs.String("db", defaultDBPath(), "database file")
	debug := fs.Bool("debug", false, "log every span change (personal spans redacted)")
	niriSock := fs.String("niri-socket", os.Getenv("NIRI_SOCKET"), "niri IPC socket")
	waySock := fs.String("wayland-socket", "", "Wayland socket (default: $XDG_RUNTIME_DIR/$WAYLAND_DISPLAY)")
	noProc := fs.Bool("no-proc", false, "don't read /proc (when niri runs on another machine, e.g. over a forwarded socket)")
	fs.Parse(args)

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	if *niriSock == "" {
		return oops.New("NIRI_SOCKET is not set and --niri-socket not given")
	}
	wayland, err := idle.SocketPath(*waySock)
	if err != nil {
		return err
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return explainMissing(err, *cfgPath)
	}
	st, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	proc := recorder.ReadProc
	if *noProc {
		proc = func(int) recorder.ProcInfo { return recorder.ProcInfo{} }
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	log.Info("starting", "config", *cfgPath, "db", *dbPath, "niri", *niriSock, "wayland", wayland, "idle_timeout", cfg.IdleTimeout)
	d := &daemon{log: log, rec: recorder.New(cfg, st, proc, log, time.Now()), cfg: cfg}
	return d.loop(ctx, *niriSock, wayland, *cfgPath)
}

type daemon struct {
	log *slog.Logger
	rec *recorder.Recorder
	cfg *config.Config
}

type idleEvent struct {
	gen  int
	idle bool
}

type idleExit struct {
	gen int
	err error
}

func (d *daemon) loop(ctx context.Context, niriSock, wayland, cfgPath string) error {
	niriEvents := make(chan niri.Event, 64)
	niriDown := make(chan error, 1)
	go d.niriLoop(ctx, niriSock, niriEvents, niriDown)

	idleEvents := make(chan idleEvent, 8)
	idleExits := make(chan idleExit, 1)
	idleGen := 0
	var idleCancel context.CancelFunc
	startIdle := func(timeout time.Duration) {
		if idleCancel != nil {
			idleCancel()
		}
		idleGen++
		gen := idleGen
		ictx, c := context.WithCancel(ctx)
		idleCancel = c
		go func() {
			err := idle.Watch(ictx, wayland, timeout, func(b bool) {
				select {
				case idleEvents <- idleEvent{gen, b}:
				case <-ictx.Done():
				}
			})
			if ictx.Err() == nil {
				idleExits <- idleExit{gen, err}
			}
		}()
	}
	startIdle(d.cfg.IdleTimeout)

	configs, err := watchConfig(ctx, cfgPath, d.log)
	if err != nil {
		d.log.Warn("config hot reload disabled", "err", err)
	}

	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	lastSeen := time.Now()
	pendingTimer := time.NewTimer(time.Hour)
	pendingTimer.Stop()

	for {
		var handle func(now time.Time)
		select {
		case <-ctx.Done():
			handle = func(now time.Time) { d.rec.Close(now) }
		case ev := <-niriEvents:
			handle = func(now time.Time) { d.rec.Niri(ev, now) }
		case err := <-niriDown:
			handle = func(now time.Time) {
				d.log.Warn("niri connection lost", "err", err)
				d.rec.Disconnected(now)
			}
		case ev := <-idleEvents:
			if ev.gen != idleGen {
				continue
			}
			handle = func(now time.Time) {
				if ev.idle {
					d.rec.Idled(now)
				} else {
					d.rec.Resumed(now)
				}
			}
		case ex := <-idleExits:
			if ex.gen != idleGen {
				continue
			}
			d.rec.Close(time.Now())
			return oops.Wrapf(ex.err, "idle watcher stopped")
		case cfg := <-configs:
			handle = func(now time.Time) {
				if cfg.IdleTimeout != d.cfg.IdleTimeout {
					// A fresh notification only reports idle after a full
					// timeout, so end any idle period now.
					d.rec.Resumed(now)
					startIdle(cfg.IdleTimeout)
				}
				d.cfg = cfg
				d.rec.Reload(cfg, now)
				d.log.Info("config reloaded", "idle_timeout", cfg.IdleTimeout)
			}
		case <-ticker.C:
			handle = d.rec.Tick
		case <-pendingTimer.C:
			handle = d.rec.FlushPending
		}

		// Checked before every event: after resume, events can arrive before
		// the next heartbeat.
		now := time.Now()
		if slept(lastSeen, now) {
			d.rec.Suspended(lastSeen, now)
		}
		lastSeen = now
		handle(now)
		if ctx.Err() != nil {
			d.log.Info("stopped")
			return nil
		}

		if deadline, ok := d.rec.PendingDeadline(); ok {
			pendingTimer.Reset(time.Until(deadline))
		}
	}
}

// slept reports whether the machine was suspended between two readings: the
// monotonic clock stops during suspend, the wall clock does not.
func slept(prev, now time.Time) bool {
	wall := now.Round(0).Sub(prev.Round(0))
	mono := now.Sub(prev)
	return wall-mono > suspendSlack
}

func (d *daemon) niriLoop(ctx context.Context, sock string, out chan<- niri.Event, down chan<- error) {
	backoff := time.Second
	for {
		start := time.Now()
		err := niri.Stream(ctx, sock, func(e niri.Event) {
			select {
			case out <- e:
			case <-ctx.Done():
			}
		})
		if ctx.Err() != nil {
			return
		}
		select {
		case down <- err:
		case <-ctx.Done():
			return
		}
		if time.Since(start) > maxBackoff {
			backoff = time.Second
		}
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

// watchConfig sends a freshly loaded config whenever the file changes. The
// directory is watched because editors replace files by renaming. Invalid
// configs are logged and ignored (the last valid one stays in force).
func watchConfig(ctx context.Context, path string, log *slog.Logger) (<-chan *config.Config, error) {
	out := make(chan *config.Config)
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return out, oops.Wrapf(err, "create watcher")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		w.Close()
		return out, oops.Wrapf(err, "resolve %s", path)
	}
	if err := w.Add(filepath.Dir(abs)); err != nil {
		w.Close()
		return out, oops.Wrapf(err, "watch %s", filepath.Dir(abs))
	}
	go func() {
		defer w.Close()
		var timer <-chan time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-w.Events:
				if filepath.Clean(ev.Name) == abs {
					timer = time.After(reloadDebounce)
				}
			case err := <-w.Errors:
				log.Warn("config watcher", "err", err)
			case <-timer:
				timer = nil
				cfg, err := config.Load(abs)
				if err != nil {
					log.Error("config reload failed, keeping previous config", "err", err)
					continue
				}
				select {
				case out <- cfg:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}
