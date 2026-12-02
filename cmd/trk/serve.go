package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ceymard/trk/internal/web"
	"github.com/samber/oops"
)

func serveCmd(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:7731", "listen address")
	cfgPath := fs.String("config", defaultConfigPath(), "config file (for project rules)")
	dbPath := fs.String("db", defaultDBPath(), "database file")
	assets := fs.String("assets", "", "serve the UI from this directory instead of the embedded copy (development)")
	fs.Parse(args)

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	srv, err := web.New(web.Options{ConfigPath: *cfgPath, DBPath: *dbPath, Assets: *assets, Log: log})
	if err != nil {
		return err
	}
	defer srv.Close()

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return oops.In("web").Wrapf(err, "listen")
	}
	if tcp, ok := ln.Addr().(*net.TCPAddr); !ok || !tcp.IP.IsLoopback() {
		log.Warn("listening beyond this machine: anyone who can reach it can read window titles", "addr", ln.Addr())
	}
	h := &http.Server{Handler: srv.Handler(ln.Addr()), ReadHeaderTimeout: 10 * time.Second}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	go func() {
		<-ctx.Done()
		sctx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		h.Shutdown(sctx)
	}()
	log.Info("serving", "url", "http://"+ln.Addr().String())
	if err := h.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return oops.In("web").Wrapf(err, "serve")
	}
	return nil
}
