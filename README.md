# trk

Time tracker for the [niri](https://github.com/YaLTeR/niri) Wayland compositor. It records which window has focus, for how long, and when you're idle, in a local SQLite database. Private windows can be recorded as anonymous "personal" time. Projects are derived from window titles when reporting.

Design and rationale: [SPEC.md](SPEC.md).

## Install

Requires Go ≥ 1.26, [bun](https://bun.sh) (to build the web UI, which is embedded in the binary) and a niri session started through systemd (`niri-session`), so that `NIRI_SOCKET` and `WAYLAND_DISPLAY` are in the systemd user environment.

```sh
make install
```

This:

- builds `trk` and installs it to `~/.local/bin/trk`;
- installs `~/.config/systemd/user/trk.service` (bound to `graphical-session.target`) and `trk-web.service` (the web UI), then enables and starts them;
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
| Units    | `~/.config/systemd/user/trk.service`, `trk-web.service`       |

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

Grouping keys: `project`, `program`, `title`, `day`, `hour` (hour of the day, summed across days; `--by day,hour` for each day's hours). Personal time appears as a single `(personal)` line unless `--include-personal` is given; titles are never available for it. Idle and "none" time (no focused window) appear in the totals line only.

## Web UI

`trk serve` serves a web UI on <http://127.0.0.1:7731>; `make install` runs it as the user unit `trk-web.service` (logs: `journalctl --user -u trk-web -f`). It only listens on this machine and has no login; `--addr` changes the address.

- **Report**: any period and nesting of grouping keys, a stacked graph over time (by hour for a single day, by day otherwise) and the report table. Click a row's next-level cell to open it; "spans" lists the spans behind a row.
- **Spans**: the spans behind a report row, filterable by a title regular expression.
- **Rule lab**: edit project rules and see the report they give on past data, without touching the config file. "Copy as TOML" copies them for `config.toml`.

The address bar holds the whole view, so a view can be bookmarked.

## Bar widget (Dux / DankMaterialShell)

`dms-plugin/` is a plugin for the [Dux Modular Shell](https://duxlabs.dev) bar. It shows today's active time in the bar; clicking opens bars per app or per project for today, this week (from Monday) or this month.

```sh
make install-plugin     # symlinks dms-plugin to ~/.config/dms/plugins/trk (PLUGINDIR overrides)
make uninstall-plugin
```

Then enable "trk" in the shell's settings (Plugins) and add its widget to the bar. After editing the plugin: `dms ipc call plugins reload trk`.

The plugin runs `trk report --json --by project,program` (default path `~/.local/bin/trk`, changeable in the plugin settings, since the shell's PATH usually lacks `~/.local/bin`). Numbers can lag by the refresh interval (60s by default) plus up to ~30s, the interval at which trk writes the open span. Personal time is one `(personal)` row, as in `trk report`. "Open in browser" opens the web UI on the same period (address changeable in the plugin settings).

## Development

```sh
make test
make dev          # foreground, debug logs, dev/config.toml (10s idle), dev/track.db
make dev-report   # report on the dev database; ARGS="--by project" etc.
make dev-web      # web UI on http://127.0.0.1:7732 over the dev database, rebuilt on save (reload the page)
```

The web UI's source is in `web/` (TypeScript, elt). `make build` bundles it into `internal/web/dist/`, which the binary embeds; a plain `go build` fails until it exists. `make test` also type-checks it (`bun check`) and lints it (Biome with elt's rules).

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
