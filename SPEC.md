# trk — specification

Time tracker for the niri Wayland compositor. Records which window/program has focus, for how long, and when the user is idle. Written in Go.

- Module: `github.com/ceymard/trk`
- Binary: `trk` (subcommands `run`, `report`, `check`, `serve`)

## 1. Inputs

### 1.1 Window focus — niri IPC

- Connect to `$NIRI_SOCKET`, request `EventStream`, consume JSON events.
- Relevant data per window: `id`, `app_id`, `title`, `pid`, `is_focused`. Initial state comes from the first events of the stream (windows list with focus).
- From `pid`, read:
  - `/proc/<pid>/exe` (readlink) → executable path
  - `/proc/<pid>/cmdline` (NUL-separated) → command line
  - `/proc/<pid>/stat` field 22 (starttime, ticks since boot) → with `pid` and the boot ID, identifies a process across PID reuse and reboots
- Observed behaviour (niri 26.04, captured 2026-12-01):
  - The stream starts with an `{"Ok":"Handled"}` reply line, then `WorkspacesChanged`, `WindowsChanged` (full window list with `is_focused`), and other initial-state events.
  - The decoder must skip unknown event types and fields (e.g. `TouchpadToggled`, which crashed an older `niri msg`).
  - Focus is tracked from **two** events: `WindowFocusChanged {id | null}` and `WindowOpenedOrChanged` with `is_focused: true` (a newly opened window arrives focused with no separate `WindowFocusChanged`). Title changes arrive as `WindowOpenedOrChanged` with the full window object. A window map is seeded from `WindowsChanged` and kept up to date with `WindowOpenedOrChanged` / `WindowClosed`.
  - Launcher (layer-shell) and empty workspace: `WindowFocusChanged {id: null}` → `none` span.
  - Overview: `WindowFocusChanged {id: null}` arrives **just before** `OverviewOpenedOrClosed {is_open: true}`; on close, focus returns with `WindowFocusChanged`. While the overview is open, `WorkspaceActiveWindowChanged` events fire but no focus changes.
  - Every window carries `pid`.
  - Lock screen (dux-shell, live run 2026-12-01): `WindowFocusChanged {id: null}` at lock, and idle notifications keep firing while locked — the idle span is backdated to the last input, so locked time is recorded as idle without lock-specific handling.
- Null-focus debounce: a `WindowFocusChanged {id: null}` is held for ~250ms. If `OverviewOpenedOrClosed {is_open: true}` arrives within that window, the current span continues through the overview. Otherwise a `none` span starts, backdated to the null-focus instant.
- `/proc` lookups may fail (process gone, other machine when testing over a forwarded socket, permissions): `exe_path` / `cmdline` are then stored as empty strings, and the span is still recorded.
- Known limits (accepted): Electron apps share an `electron` binary (cmdline disambiguates); Flatpak paths are sandbox-internal; XWayland apps via xwayland-satellite may report the satellite's PID.
- On socket loss: close the current span at the disconnect instant, reconnect with exponential backoff capped at 30s.

### 1.2 Idle — Wayland `ext-idle-notify-v1`

- Native Wayland client in Go: `github.com/rajveermalviya/go-wayland/wayland` (pure Go, unmaintained since 2023-01 but ships pre-generated `staging/ext-idle-notify-v1` bindings; the protocol is stable). Register a notification with the configured timeout.
- Use the inhibitor-respecting notification (`get_idle_notification`, protocol v1), not the input-only one (v2): video playback with an idle inhibitor counts as active.
- On `idled`, backdate to the cutoff `now − timeout`:
  - spans that started after the cutoff (e.g. title changes with no input during the timeout window) are discarded;
  - the span covering the cutoff is truncated to end at the cutoff;
  - an idle span starts at the cutoff.
- While idle, niri events (focus changes, title changes, window closes) only update the tracked focus state; they never start a span.
- On `resumed`: end the idle span, start a span for the currently tracked focus.
- Timeout change on config reload → destroy and re-register the notification.
- On Wayland connection loss: exit non-zero; systemd restarts (`Restart=on-failure`).
- Screen lock: no dedicated detection. No input while locked → idle fires after timeout and backdating covers it. A brief `none` span may appear if focus goes to the lock surface.

## 2. Recording

### 2.1 Spans

- A new span starts on every focus change **and** every title change of the focused window.
- Kinds:

  | id | name     | meaning                                                       |
  |----|----------|---------------------------------------------------------------|
  | 0  | none     | no focused window (empty workspace, layer-shell launcher, …)  |
  | 1  | window   | a focused window                                              |
  | 2  | idle     | user idle (includes locked screen)                            |
  | 3  | personal | focused window matched a personal filter                      |

- Opening the overview does not end the current span.
- Time is measured internally with the monotonic clock in milliseconds; stored `duration` is rounded to whole seconds. Rounding error per span is accepted (reports sum rounded durations).
- Spans shorter than 1s are not written.
- Suspend detection: `CLOCK_MONOTONIC` stops during suspend, so before handling every event and heartbeat tick (~30s), compare elapsed wall-clock time with elapsed monotonic time since the previous one. A divergence of more than 5s means the machine slept: the open span is closed at the previous event/tick, and a new span starts now. Idle backdating never reaches before a resume.

### 2.2 Personal filter (privacy)

- Applied **before** anything is written. Nothing identifying a personal span's content may reach disk.
- A matched span is stored with `kind = 3`, `program_id` kept, `title = NULL`, `process_id = NULL`. The matching rule is not recorded.
- Rules are re-evaluated on every title change and immediately on successful config reload (for the currently open span).
- **Sticky rules** (`sticky = true`): once a niri window matches a sticky rule, that window id stays personal until `WindowClosed`, whatever its later titles. Needed because private browser windows only announce themselves in their first titles (Brave: `New Private Tab - Brave`, then e.g. `toto - Brave Search - Brave`, same `app_id` and PID as normal windows). Sticky marks are evaluated on every `WindowOpenedOrChanged`, focused or not, and kept in memory only. They survive niri reconnects (pruned when the window closes or is absent from the next `WindowsChanged`), but not a trk restart (crash, upgrade, `make install`). Limits (accepted): a private window already navigated away when trk starts is not detected; a normal window whose title briefly matched stays personal until closed.
- Classification happens before any `processes` row is upserted: a personal span never creates a `processes` row (command lines can contain private URLs, e.g. `--private-window <url>`). Limit: a *non-personal* window of a process launched that way stores that command line.
- **Logs** are disk too (journal under systemd). Log lines are emitted only after classification; for personal spans titles and command lines are redacted. This applies to every log level, `make dev` debug output, and error paths.

### 2.3 Crash safety

- A span row is inserted at the first heartbeat tick or on close, whichever comes first, and only if the span is ≥ 1s. While open it is updated on every heartbeat tick (~30s) and on close. A crash loses at most one tick of time.
- On startup, any row left open by a crash is already at its last written duration — treat it as closed.

## 3. Storage

- SQLite via `modernc.org/sqlite` **v1.63.0** (pure Go, bundles SQLite 3.54.1).
- `PRAGMA foreign_keys = ON` on every connection.
- Schema versioning: `PRAGMA user_version` + numbered migrations embedded in the binary.
- Retention: forever, no pruning.

```sql
CREATE TABLE kinds (
  id   INTEGER PRIMARY KEY,
  name TEXT NOT NULL UNIQUE
);
INSERT INTO kinds VALUES (0,'none'),(1,'window'),(2,'idle'),(3,'personal');

CREATE TABLE programs (
  id       INTEGER PRIMARY KEY,
  app_id   TEXT NOT NULL,
  exe_path TEXT NOT NULL,
  UNIQUE (app_id, exe_path)
);

CREATE TABLE processes (
  id         INTEGER PRIMARY KEY,
  boot_id    TEXT NOT NULL,            -- /proc/sys/kernel/random/boot_id
  pid        INTEGER NOT NULL,
  start_time INTEGER NOT NULL,         -- /proc/<pid>/stat starttime (ticks since boot)
  program_id INTEGER NOT NULL REFERENCES programs(id),
  cmdline    TEXT NOT NULL,
  UNIQUE (boot_id, pid, start_time)
);

CREATE TABLE spans (
  id         INTEGER PRIMARY KEY,
  start      INTEGER NOT NULL,         -- UTC unix seconds
  duration   INTEGER NOT NULL,         -- seconds
  kind       INTEGER NOT NULL REFERENCES kinds(id),
  program_id INTEGER REFERENCES programs(id),
  process_id INTEGER REFERENCES processes(id),
  title      TEXT
);
CREATE INDEX spans_start ON spans(start);
```

## 4. Configuration

- Path: `~/.config/trk/config.toml` (dev: `./dev/config.toml`).
- Hot-reloaded on file change (fsnotify).
- Startup with invalid config: refuse to start (fail closed; systemd shows the failure).
- An idle timeout change re-registers the idle notification, which only fires after a full new timeout, so any current idle period ends at the reload.
- Reload with invalid config: keep last valid config, log at error level.

### 4.1 Matchers

Shared by `[[personal]]` and `[[project]]` rules. Fields (all optional, at least one required): `app_id`, `exe_path`, `cmdline`, `title`. Values are Go RE2 regexes, unanchored (substring match unless `^…$`). `cmdline` is matched against the arguments joined with single spaces. Fields within a rule are ANDed; rules of the same type are ORed. For project rules, first matching rule in file order wins.

Unknown keys anywhere in the file are errors (a typo in a personal rule must not silently disable it).

### 4.2 Projects

- `name` is a template using `regexp.Expand` syntax (`$name`, `${name}`, `$1`, `${1}`, `$$`) over the capture groups of all matchers of the rule. Config errors, caught at load:
  - the same named group defined in two matchers of one rule;
  - a reference to a group that doesn't exist;
  - numbered references when more than one matcher has capture groups (ambiguous — use named groups).
- A rule whose `name` expands to `""` (e.g. an optional group that captured nothing) does not match; evaluation continues with the next rule.
- Global defaults in `[projects]`, overridable per `[[project]]` rule:
  - `max_idle`: max length of a contiguous run of idle/personal/none spans before inheritance breaks
  - `max_gap`: max cumulative unmatched window time since the last matched span
  - `breaks_on`: list of `app_id` regexes whose focus breaks inheritance

### 4.3 Example

```toml
[idle]
timeout = "5m"

[[personal]]
app_id = '^firefox$'
title  = 'Private Browsing'

[[personal]]
app_id = '^brave-browser$'
title  = '^(New Private Tab|Private New Tab) - Brave$'
sticky = true

[[personal]]  # title unverified
app_id = '^microsoft-edge$'
title  = 'InPrivate'
sticky = true

[[personal]]
cmdline = '--incognito'

[projects]
max_idle  = "10m"
max_gap   = "30m"
breaks_on = ['^Slack$', '^steam$']

[[project]]
app_id = '^(code|kitty)$'
title  = '(?P<repo>[\w-]+) — ~/projects/'
name   = '${repo}'
```

## 5. Projects (read-time only)

Projects are computed when reporting; nothing about them is stored. Only the reported range is considered: a project does not carry over from before `--from`. Changing rules re-applies to all history (except personal spans, whose titles were never stored).

Algorithm over chronologically ordered spans:

1. A `window` span matching a project rule gets that project (**matched**).
2. An unmatched `window` span inherits the most recent project (**inherited**), forward only, unless a break occurred since the last matched span.
3. Breaks:
   - a different project matches (it simply becomes the current project);
   - a contiguous run of idle + personal + none spans exceeds `max_idle` (the run is measured as a whole; unrecorded holes between spans — suspend, crash, dropped sub-second spans — count as part of the run);
   - cumulative unmatched window time since the last matched span exceeds `max_gap` (the span that crosses the limit is not inherited);
   - a span whose `app_id` matches `breaks_on` (that span is not inherited). A project match takes precedence over `breaks_on`.
   - Limits are inclusive: exactly `max_idle` / `max_gap` does not break.
4. idle, personal, none spans never belong to a project and do not count toward `max_gap`.
5. Effective `max_idle` / `max_gap` / `breaks_on` are those of the rule that produced the current project.

## 6. CLI

- `trk run [--config] [--db] [--debug] [--niri-socket] [--wayland-socket] [--no-proc]` — the recorder daemon.
  - `--no-proc` disables `/proc` lookups, for development against a niri session forwarded from another machine (its PIDs would hit unrelated local processes).
  - A missing config file is fatal like an invalid one; `make install` installs the example config when none exists.
- `trk check [--config]` — validate the config file.
- `trk report [--from DATE] [--to DATE] [--by k1,k2,…] [--include-personal] [--json] [--verbose]`
  - defaults: today, `--by program`; `--to` is inclusive
  - grouping keys: `project`, `program` (`app_id`, falling back to the executable's base name), `title`, `day` (local time; spans crossing midnight are split), `hour` (hour of the local day, `14:00`, summed across days; `--by day,hour` for absolute hours; spans are split at local hour boundaries, so the doubled hour when clocks go back holds two hours and the skipped one never appears); `--by` is a comma list for nested breakdowns, sorted by duration
  - only totals are reported, so merging adjacent identical spans is unnecessary
  - idle and none time appear only in the totals line, not in groups
  - personal time shows as a single "(personal)" line; `--include-personal` breaks it down by the grouping keys (its title is `(personal)`)
  - `(no project)` row for unassigned time
  - `--verbose` splits project time into matched vs inherited
  - `--json` for machine output (durations in seconds)
- `trk serve [--addr] [--config] [--db] [--assets DIR]` — the web UI and its JSON API (section 9). `--addr` defaults to `127.0.0.1:7731`; `--assets` serves the UI from a directory instead of the copy embedded in the binary (development).

## 7. Build & install

- Per-user install, `PREFIX=~/.local`:
  - `make install` — binary to `~/.local/bin/trk`, user unit `~/.config/systemd/user/trk.service` (bound to `graphical-session.target`, `Restart=on-failure`), user unit `trk-web.service` (`trk serve`, wanted by `default.target`: it needs no display), both enabled and restarted
  - `make uninstall` — remove binary and units, keep data and config
  - `make purge` — also delete `~/.local/share/trk/` and `~/.config/trk/`
- Database: `~/.local/share/trk/trk.db`.
- `make dev` — build and run in the foreground with debug logging (every niri event and idle transition), using `./dev/config.toml` (idle timeout 10s) and `./dev/track.db`; coexists with the installed daemon.
- `make dev-report` — `trk report` against the dev database.
- `make dev-web` — rebuilds the UI on save and serves it from disk with `trk serve --assets` on `127.0.0.1:7732`, against the dev database.
- The UI is built with `bun build web/index.html` into `internal/web/dist/` (git-ignored) and embedded with `go:embed`; `make build` and `make test` build it first, so a plain `go build` on a fresh checkout fails. `make test` also runs `bun check` (types) and Biome with elt's lint plugins.
- `README.md` documents installation and data/config locations.

## 8. Bar widget (Dux Modular Shell plugin)

- `dms-plugin/`, symlinked into `~/.config/dms/plugins/trk` by `make install-plugin`.
- Reads data only through `trk report --json --by project,program --from … --to …`; no new output format, no direct database access.
  - one query per refresh: the per-app view sums program children across projects; `(personal)` has no children and stays one row
  - never passes `--include-personal` and never groups by `title`, so personal windows stay a single opaque line
- Bar: today's active time (personal excluded), refreshed every 60s by default (30s / 5min selectable; trk writes the open span every ~30s, so faster is pointless).
- Popout: period today / week (starting Monday) / month, view apps / projects; projects show their top 3 apps. Week and month are queried only while the popout is open.
- `trk` path defaults to `~/.local/bin/trk`, overridable in the plugin settings: the shell is started by niri, whose PATH usually lacks `~/.local/bin`.
- "Open in browser" opens the web UI (section 9) on the popout's period, `by=program` for apps and `by=project,program` for projects, with `xdg-open`. The address defaults to `http://127.0.0.1:7731`, overridable in the settings.

## 9. Web server

`trk serve`, run by the always-on user unit `trk-web.service`. Querying beyond the bar widget: any range and grouping, time series, the spans behind a report row, and trying project rules on history.

### 9.1 Access and privacy

- Listens on `127.0.0.1:7731`, no authentication: a single-user desktop. A non-loopback `--addr` logs a warning.
- On a loopback address, requests whose `Host` header isn't `localhost`, `127.0.0.1` or `[::1]` with the listening port get 403: otherwise a web page whose domain is rebound to 127.0.0.1 could read titles from the API.
- Access logs hold method, path, status and duration only: query strings and bodies can quote titles.
- The span list never carries command lines (they can hold private URLs); its row type has no field for one.
- Personal spans stay one opaque `(personal)` row unless the request asks for `include_personal`, as in `trk report`.
- The database is opened on first use and never created: the unit may start before the recorder.
- The config file is read on every request, as `trk report` does: no reload logic, and an invalid file shows as an error.

### 9.2 API

All errors are `{"error": "…"}`, 400 for a bad request (bad date, unknown key, invalid rule), 500 otherwise.

| Request | Answer |
|---|---|
| `GET /api/report?from&to&by&include_personal&verbose` | Exactly `trk report --json` |
| `POST /api/report?…` with project rules as JSON | The same report, using these rules instead of the config file's (rule lab). Invalid rules reject the whole run, naming the faulty rule (`project[i]`) |
| `GET /api/spans?from&to&by&include_personal&path=…&title=RE` | `{spans, truncated}`: the spans counted in the report row named by `path` (one value per level, from the top). The row is found by the same code that builds the report, so the spans' durations add up to the row's; a span crossing a day or hour boundary keeps only its parts in that row. `title` is an RE2 regex. At most 50,000 rows |
| `GET /api/config/projects` | The config file's `[projects]` and `[[project]]` as written, uncompiled |
| `POST /api/rules/toml` | The posted rules as config file sections, encoded by the TOML library (quoting regexes by hand is error-prone) |

Rules as JSON use the config file's keys (`{"projects": {…}, "project": [{"name", "app_id", …, "max_idle", "breaks_on"}]}`), durations as strings (`"10m"`); unknown keys are errors, as in the file.

### 9.3 UI

- Built with elt (`elt@next`) and `elt/ui`; tables are the read-only Object Editor (`elt/editor`), graphs uPlot (small, canvas, made for time series). Source in `web/`.
- The whole view state (tab, range, grouping, toggles, drilled row, title filter) lives in the URL query: views can be bookmarked and the bar widget links to them. Changing tab or drilling in adds a history entry; editing a field replaces it.
- Report tab: stacked bars of the first grouping key over time (hourly for a single day, daily otherwise; 8 largest series, the rest as "other"; the collapsed personal row is left out, having no bucket), the totals, and the report table. A row's next level opens as a column to the right. Each row has a share bar (of its parent) and a "spans" link to the Spans tab filtered on that row.
- Spans tab: the span list of the drilled row, with a title regex filter.
- Rule lab: the config file's project rules in an editable table; Run shows the report with them; nothing is saved, "Copy as TOML" puts them on the clipboard for the config file. Personal rules are not offered: they apply only when time is recorded.
- Tables use `object(...)` rows only: elt's table mode takes no other `values` type, and each cell uses the widget its column declares (needs an elt newer than 4.0.0-rc.1; `web/package.json` links the local checkout until it is published).

## 10. Testing

- Fake niri Unix socket replaying recorded event-stream JSON (`testdata/`, captured from a real session; private titles scrubbed before commit).
- Idle source behind an interface (inject `idled` / `resumed`).
- Fake clock.
- Project inheritance as a pure function over span lists; table-driven tests.
- Test-first for personal filtering and project inheritance; tests after for wiring.
