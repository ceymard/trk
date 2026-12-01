package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/ceymard/trk/internal/config"
	"github.com/ceymard/trk/internal/report"
	"github.com/ceymard/trk/internal/store"
	"github.com/samber/oops"
)

func reportCmd(args []string) error {
	fs := flag.NewFlagSet("report", flag.ExitOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "config file (for project rules)")
	dbPath := fs.String("db", defaultDBPath(), "database file")
	from := fs.String("from", "", "first day, YYYY-MM-DD (default: today)")
	to := fs.String("to", "", "last day included, YYYY-MM-DD (default: --from)")
	by := fs.String("by", "program", "grouping keys, comma separated: "+strings.Join(report.Keys, ", "))
	includePersonal := fs.Bool("include-personal", false, "break personal time down instead of a single line")
	asJSON := fs.Bool("json", false, "JSON output")
	verbose := fs.Bool("verbose", false, "split project time into matched / inherited")
	fs.Parse(args)

	start, err := day(*from, time.Now())
	if err != nil {
		return oops.Wrapf(err, "--from")
	}
	last, err := day(*to, start)
	if err != nil {
		return oops.Wrapf(err, "--to")
	}
	end := last.AddDate(0, 0, 1)
	if !end.After(start) {
		return oops.New("--to is before --from")
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return explainMissing(err, *cfgPath)
	}
	if _, err := os.Stat(*dbPath); err != nil {
		return oops.Wrapf(err, "database")
	}
	st, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	spans, err := st.Spans(start, end)
	if err != nil {
		return err
	}
	r, err := report.Build(cfg, spans, report.Options{
		By: strings.Split(*by, ","), IncludePersonal: *includePersonal, Verbose: *verbose,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return r.WriteJSON(os.Stdout)
	}
	if last.Equal(start) {
		fmt.Printf("%s\n", start.Format(time.DateOnly))
	} else {
		fmt.Printf("%s → %s\n", start.Format(time.DateOnly), last.Format(time.DateOnly))
	}
	r.WriteText(os.Stdout)
	return nil
}

// day parses YYYY-MM-DD as local midnight; empty means the day of def.
func day(s string, def time.Time) (time.Time, error) {
	if s == "" {
		y, m, d := def.Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.Local), nil
	}
	return time.ParseInLocation(time.DateOnly, s, time.Local)
}

func checkCmd(args []string) error {
	fs := flag.NewFlagSet("check", flag.ExitOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "config file")
	fs.Parse(args)
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return explainMissing(err, *cfgPath)
	}
	fmt.Printf("%s: ok (idle timeout %v, %d personal rules, %d project rules)\n",
		*cfgPath, cfg.IdleTimeout, len(cfg.Personal), len(cfg.Projects))
	return nil
}
