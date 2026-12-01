# trk

Time tracker for the [niri](https://github.com/YaLTeR/niri) Wayland compositor. It records which window has focus, for how long, and when you're idle, in a local SQLite database. Private windows can be recorded as anonymous "personal" time. Projects are derived from window titles when reporting.

Design and rationale: [SPEC.md](SPEC.md).

## Install

Requires Go ≥ 1.26 and a niri session started through systemd (`niri-session`), so that `NIRI_SOCKET` and `WAYLAND_DISPLAY` are in the systemd user environment.

```sh
make install
```

This:

- builds `trk` and installs it to `~/.local/bin/trk`;
- installs `~/.config/systemd/user/trk.service` (bound to `graphical-session.target`), then enables and starts it;
- copies `dist/config.example.toml` to `~/.config/trk/config.toml` if no config exists (an existing one is never overwritten).

`PREFIX`, `BINDIR`, `UNITDIR`, `CONFIGDIR`, `DATADIR` can be overridden on the `make` command line.

Logs: `journalctl --user -u trk -f`.

```sh
make uninstall   # remove binary and unit; keep data and config
make purge       # also delete data and config
```

## Files

| What     | Where                                                         |
|----------|---------------------------------------------------------------|
| Config   | `~/.config/trk/config.toml` (`$XDG_CONFIG_HOME/trk/config.toml`) |
| Database | `~/.local/share/trk/trk.db` (`$XDG_DATA_HOME/trk/trk.db`)        |
| Unit     | `~/.config/systemd/user/trk.service`                          |

The database is plain SQLite: `sqlite3 ~/.local/share/trk/trk.db`. Tables: `spans` (start in UTC Unix seconds, duration in seconds, `kind` → `kinds`), `programs`, `processes`.

## Configuration

See [dist/config.example.toml](dist/config.example.toml). Summary:

- `[idle] timeout`: inactivity before time counts as idle. The idle span is backdated to the last input.
- `[[personal]]`: rules marking windows as personal. Nothing but the program is stored for them, and their titles and command lines are never logged. `sticky = true` keeps a window personal until it closes, for private browser windows whose title stops saying so.
- `[[project]]`: rules that name a project from capture groups. They're evaluated at report time, so edits apply to past data too.

The file is reloaded when saved. An invalid file is rejected and the previous config stays active; at startup an invalid or missing config is fatal. Validate with:

```sh
trk check
```

## Reports

```sh
trk report                                # today, by program
trk report --by project,program --verbose # projects, with matched/inherited split
trk report --from 2026-11-01 --to 2026-11-30 --by day
trk report --by program,title --include-personal
trk report --json
```

Grouping keys: `project`, `program`, `title`, `day`. Personal time appears as a single `(personal)` line unless `--include-personal` is given; titles are never available for it. Idle and "none" time (no focused window) appear in the totals line only.

## Development

```sh
make test
make dev          # foreground, debug logs, dev/config.toml (10s idle), dev/track.db
make dev-report   # report on the dev database; ARGS="--by project" etc.
```

`make dev` can run alongside the installed daemon, since it uses its own database. Debug logs show every span change; personal spans are logged as `kind=personal` with their app_id only.

To develop on another machine against a running niri session, forward both sockets over ssh from the niri machine:

```sh
ssh -N \
  -R /run/user/1000/trk-niri.sock:$NIRI_SOCKET \
  -R /run/user/1000/trk-wayland.sock:$XDG_RUNTIME_DIR/$WAYLAND_DISPLAY \
  user@devhost
```

Then, on the dev host:

```sh
make dev DEV_FLAGS="--no-proc --niri-socket /run/user/1000/trk-niri.sock --wayland-socket /run/user/1000/trk-wayland.sock"
```

`--no-proc` is needed because the PIDs belong to the other machine; without it, `/proc` lookups could hit unrelated local processes.
