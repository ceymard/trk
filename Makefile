PREFIX     ?= $(HOME)/.local
BINDIR     ?= $(PREFIX)/bin
UNITDIR    ?= $(HOME)/.config/systemd/user
CONFIGDIR  ?= $(HOME)/.config/trk
DATADIR    ?= $(HOME)/.local/share/trk
PLUGINDIR  ?= $(HOME)/.config/dms/plugins

# Extra flags for `make dev`, e.g. to test against a forwarded niri session:
#   make dev DEV_FLAGS="--no-proc --niri-socket /run/user/1000/trk-niri.sock --wayland-socket /run/user/1000/trk-wayland.sock"
DEV_FLAGS  ?=
# Extra flags for `make dev-report`, e.g. ARGS="--by project,program --verbose"
ARGS       ?=

.PHONY: build web test install uninstall purge install-plugin uninstall-plugin dev dev-report dev-web clean

build: web
	go build -o trk ./cmd/trk

# The UI is embedded in the binary: Go builds, vets and tests need internal/web/dist.
web: web/node_modules
	rm -rf internal/web/dist
	cd web && bun build index.html --outdir ../internal/web/dist --minify

web/node_modules: web/package.json web/bun.lock
	cd web && bun install --frozen-lockfile
	touch web/node_modules

test: web
	go test ./...
	cd web && bun check && ./node_modules/.bin/biome lint

install: build
	install -Dm755 trk $(BINDIR)/trk
	install -d $(UNITDIR)
	sed -e 's|@BIN@|$(BINDIR)/trk|' -e 's|@DOCDIR@|$(CURDIR)|' dist/trk.service > $(UNITDIR)/trk.service
	sed -e 's|@BIN@|$(BINDIR)/trk|' -e 's|@DOCDIR@|$(CURDIR)|' dist/trk-web.service > $(UNITDIR)/trk-web.service
	@if [ -e $(CONFIGDIR)/config.toml ]; then \
		echo "keeping existing $(CONFIGDIR)/config.toml"; \
	else \
		install -Dm600 dist/config.example.toml $(CONFIGDIR)/config.toml; \
		echo "installed example config to $(CONFIGDIR)/config.toml"; \
	fi
	$(BINDIR)/trk check --config $(CONFIGDIR)/config.toml
	systemctl --user daemon-reload
	systemctl --user enable trk.service trk-web.service
	systemctl --user restart trk.service trk-web.service
	@echo "trk installed; logs: journalctl --user -u trk -f; web UI: http://127.0.0.1:7731"

uninstall:
	-systemctl --user disable --now trk.service trk-web.service
	rm -f $(UNITDIR)/trk.service $(UNITDIR)/trk-web.service $(BINDIR)/trk
	-systemctl --user daemon-reload
	@echo "kept data ($(DATADIR)) and config ($(CONFIGDIR)); 'make purge' deletes them"

purge: uninstall
	rm -rf $(DATADIR) $(CONFIGDIR)

# Symlink, so edits apply after `dms ipc call plugins reload trk`.
install-plugin:
	install -d $(PLUGINDIR)
	ln -sfn $(CURDIR)/dms-plugin $(PLUGINDIR)/trk
	@echo "enable 'trk' in DMS settings > Plugins, then add its widget to the bar"

uninstall-plugin:
	rm -f $(PLUGINDIR)/trk

dev: build
	./trk run --debug --config dev/config.toml --db dev/track.db $(DEV_FLAGS)

dev-report: build
	./trk report --config dev/config.toml --db dev/track.db $(ARGS)

# UI rebuilt on save, served from disk (reload the page); port 7732 coexists with the installed server.
dev-web: build
	trap 'kill 0' EXIT; \
	(cd web && bun build index.html --outdir ../internal/web/dist --watch) & \
	./trk serve --addr 127.0.0.1:7732 --config dev/config.toml --db dev/track.db --assets internal/web/dist

clean:
	rm -rf trk internal/web/dist
