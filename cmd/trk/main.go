// Command trk records focused-window time under niri and reports on it.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/samber/oops"
)

const usage = `usage: trk <command> [flags]

commands:
  run      record (daemon)
  report   print a report
  check    validate the config file
  serve    web UI and JSON API

Run "trk <command> -h" for flags.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "run":
		err = runCmd(os.Args[2:])
	case "report":
		err = reportCmd(os.Args[2:])
	case "check":
		err = checkCmd(os.Args[2:])
	case "serve":
		err = serveCmd(os.Args[2:])
	case "-h", "--help", "help":
		fmt.Print(usage)
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "trk:", err)
		os.Exit(1)
	}
}

func xdg(env, fallback string) string {
	if v := os.Getenv(env); v != "" && filepath.IsAbs(v) {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fallback
	}
	return filepath.Join(home, fallback)
}

func defaultConfigPath() string {
	return filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "trk", "config.toml")
}

func defaultDBPath() string {
	return filepath.Join(xdg("XDG_DATA_HOME", ".local/share"), "trk", "trk.db")
}

func explainMissing(err error, path string) error {
	if errors.Is(err, os.ErrNotExist) {
		return oops.Errorf("config file %s not found; trk refuses to record without one (copy dist/config.example.toml)", path)
	}
	return err
}
