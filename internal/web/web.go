// Package web serves the report UI and its JSON API.
package web

import (
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ceymard/trk/internal/config"
	"github.com/ceymard/trk/internal/report"
	"github.com/ceymard/trk/internal/span"
	"github.com/ceymard/trk/internal/store"
	"github.com/samber/oops"
)

//go:embed all:dist
var dist embed.FS

// MaxSpans caps a span list; a full-history query would otherwise send
// hundreds of thousands of rows.
const MaxSpans = 50_000

// Options configure a Server.
type Options struct {
	ConfigPath string
	DBPath     string
	Assets     string // directory served instead of the embedded UI, for development
	Log        *slog.Logger
}

// Server holds the database, opened on first use: the web unit may start
// before the recorder has created it.
type Server struct {
	opts   Options
	assets fs.FS
	dev    bool

	mu sync.Mutex
	st *store.Store
}

// New returns a Server; call Close when done.
func New(opts Options) (*Server, error) {
	s := &Server{opts: opts}
	if opts.Assets != "" {
		s.assets, s.dev = os.DirFS(opts.Assets), true
	} else {
		sub, err := fs.Sub(dist, "dist")
		if err != nil {
			return nil, oops.In("web").Wrapf(err, "embedded assets")
		}
		s.assets = sub
	}
	return s, nil
}

// Close closes the database if it was opened.
func (s *Server) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st == nil {
		return nil
	}
	return s.st.Close()
}

// Handler serves the API and the UI. When ln listens on a loopback address,
// requests must name it in their Host header: a web page whose domain is
// rebound to 127.0.0.1 would otherwise read the API.
func (s *Server) Handler(ln net.Addr) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /api/report", s.api(s.getReport))
	mux.Handle("POST /api/report", s.api(s.postReport))
	mux.Handle("GET /api/spans", s.api(s.getSpans))
	mux.Handle("GET /api/config/projects", s.api(s.getProjects))
	mux.Handle("POST /api/rules/toml", s.api(s.postTOML))
	mux.HandleFunc("GET /", s.static)
	return s.logged(checkHost(ln, mux))
}

func checkHost(ln net.Addr, next http.Handler) http.Handler {
	tcp, ok := ln.(*net.TCPAddr)
	if !ok || !tcp.IP.IsLoopback() {
		return next
	}
	port := ":" + strconv.Itoa(tcp.Port)
	allowed := map[string]bool{"localhost" + port: true, "127.0.0.1" + port: true, "[::1]" + port: true, tcp.String(): true}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowed[r.Host] {
			http.Error(w, "unexpected Host header", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// logged logs method, path, status and time only: query strings and bodies
// can quote window titles.
func (s *Server) logged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		s.opts.Log.Info("http", "method", r.Method, "path", r.URL.Path, "status", sw.status, "took", time.Since(t).Round(time.Millisecond))
	})
}

// badRequest marks errors caused by the request rather than the server.
type badRequest struct{ error }

func (e badRequest) Unwrap() error { return e.error }

func (s *Server) api(h func(*http.Request) (any, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, err := h(r)
		w.Header().Set("Cache-Control", "no-store")
		if err != nil {
			status := http.StatusInternalServerError
			if errors.As(err, new(badRequest)) {
				status = http.StatusBadRequest
			} else {
				s.opts.Log.Error("api", "path", r.URL.Path, "err", err)
			}
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		if b, ok := v.([]byte); ok {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Write(b)
			return
		}
		writeJSON(w, http.StatusOK, v)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// store opens the database on first use, never creating it.
func (s *Server) store() (*store.Store, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st != nil {
		return s.st, nil
	}
	if _, err := os.Stat(s.opts.DBPath); err != nil {
		return nil, oops.In("web").Wrapf(err, "database")
	}
	st, err := store.Open(s.opts.DBPath)
	if err != nil {
		return nil, err
	}
	s.st = st
	return st, nil
}

// query is what the report and span list requests share.
type query struct {
	from, to time.Time
	opts     report.Options
}

func parseQuery(r *http.Request) (query, error) {
	q := r.URL.Query()
	from, to, err := report.Range(q.Get("from"), q.Get("to"), time.Now())
	if err != nil {
		return query{}, badRequest{err}
	}
	by := []string{"program"}
	if v := q.Get("by"); v != "" {
		by = strings.Split(v, ",")
	}
	return query{from: from, to: to, opts: report.Options{
		By: by, IncludePersonal: q.Get("include_personal") == "true", Verbose: q.Get("verbose") == "true",
	}}, nil
}

func (s *Server) spans(q query) ([]span.Span, error) {
	st, err := s.store()
	if err != nil {
		return nil, err
	}
	return st.Spans(q.from, q.to)
}

func (s *Server) config() (*config.Config, error) {
	cfg, err := config.Load(s.opts.ConfigPath)
	return cfg, oops.In("web").Wrapf(err, "config")
}

func (s *Server) getReport(r *http.Request) (any, error) {
	cfg, err := s.config()
	if err != nil {
		return nil, err
	}
	return s.report(r, cfg)
}

// postReport runs a report with the project rules of the body (the rule lab)
// instead of those of the config file.
func (s *Server) postReport(r *http.Request) (any, error) {
	spec, err := config.DecodeProjectsJSON(r.Body)
	if err != nil {
		return nil, badRequest{err}
	}
	rules, err := spec.Compile()
	if err != nil {
		return nil, badRequest{err}
	}
	return s.report(r, &config.Config{Projects: rules})
}

func (s *Server) report(r *http.Request, cfg *config.Config) (any, error) {
	q, err := parseQuery(r)
	if err != nil {
		return nil, err
	}
	spans, err := s.spans(q)
	if err != nil {
		return nil, err
	}
	rep, err := report.Build(cfg, spans, q.opts)
	if err != nil {
		return nil, badRequest{err}
	}
	return rep.JSON(), nil
}

type spanJSON struct {
	Start     int64  `json:"start"`
	Seconds   int64  `json:"seconds"`
	Kind      string `json:"kind"`
	Program   string `json:"program"`
	Project   string `json:"project"`
	Inherited bool   `json:"inherited"`
	Title     string `json:"title"`
}

func (s *Server) getSpans(r *http.Request) (any, error) {
	q, err := parseQuery(r)
	if err != nil {
		return nil, err
	}
	f := report.Filter{Options: q.opts, Path: r.URL.Query()["path"], Limit: MaxSpans}
	if t := r.URL.Query().Get("title"); t != "" {
		if f.Title, err = regexp.Compile(t); err != nil {
			return nil, badRequest{oops.In("web").Wrapf(err, "title")}
		}
	}
	cfg, err := s.config()
	if err != nil {
		return nil, err
	}
	spans, err := s.spans(q)
	if err != nil {
		return nil, err
	}
	rows, truncated, err := report.List(cfg, spans, f)
	if err != nil {
		return nil, badRequest{err}
	}
	out := make([]spanJSON, len(rows))
	for i, row := range rows {
		out[i] = spanJSON{Start: row.Start.Unix(), Seconds: int64(row.Duration.Seconds()), Kind: row.Kind.String(),
			Program: row.Program, Project: row.Project, Inherited: row.Inherited, Title: row.Title}
	}
	return map[string]any{"spans": out, "truncated": truncated}, nil
}

func (s *Server) getProjects(*http.Request) (any, error) {
	spec, err := config.LoadProjects(s.opts.ConfigPath)
	if spec.Rules == nil {
		spec.Rules = []config.ProjectSpec{}
	}
	return spec, err
}

func (s *Server) postTOML(r *http.Request) (any, error) {
	spec, err := config.DecodeProjectsJSON(r.Body)
	if err != nil {
		return nil, badRequest{err}
	}
	return spec.TOML()
}

// static serves the UI. Bundled file names carry a content hash, so all but
// index.html can be cached for good; nothing is cached in development.
func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	if s.dev || name == "index.html" {
		w.Header().Set("Cache-Control", "no-cache")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.ServeFileFS(w, r, s.assets, name)
}
