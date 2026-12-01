PREFIX     ?= $(HOME)/.local
BINDIR     ?= $(PREFIX)/bin
UNITDIR    ?= $(HOME)/.config/systemd/user
CONFIGDIR  ?= $(HOME)/.config/trk
DATADIR    ?= $(HOME)/.local/share/trk

# Extra flags for `make dev`, e.g. to test against a forwarded niri session:
#   make dev DEV_FLAGS="--no-proc --niri-socket /run/user/1000/trk-niri.sock --wayland-socket /run/user/1000/trk-wayland.sock"
DEV_FLAGS  ?=
# Extra flags for `make dev-report`, e.g. ARGS="--by project,program --verbose"
ARGS       ?=

.PHONY: build test install uninstall purge dev dev-report clean

build:
	go build -o trk ./cmd/trk

test:
	go test ./...

install: build
	install -Dm755 trk $(BINDIR)/trk
	install -d $(UNITDIR)
	sed -e 's|@BIN@|$(BINDIR)/trk|' -e 's|@DOCDIR@|$(CURDIR)|' dist/trk.service > $(UNITDIR)/trk.service
	@if [ -e $(CONFIGDIR)/config.toml ]; then \
		echo "keeping existing $(CONFIGDIR)/config.toml"; \
	else \
		install -Dm600 dist/config.example.toml $(CONFIGDIR)/config.toml; \
		echo "installed example config to $(CONFIGDIR)/config.toml"; \
	fi
	$(BINDIR)/trk check --config $(CONFIGDIR)/config.toml
	systemctl --user daemon-reload
	systemctl --user enable trk.service
	systemctl --user restart trk.service
	@echo "trk installed; logs: journalctl --user -u trk -f"

uninstall:
	-systemctl --user disable --now trk.service
	rm -f $(UNITDIR)/trk.service $(BINDIR)/trk
	-systemctl --user daemon-reload
	@echo "kept data ($(DATADIR)) and config ($(CONFIGDIR)); 'make purge' deletes them"

purge: uninstall
	rm -rf $(DATADIR) $(CONFIGDIR)

dev: build
	./trk run --debug --config dev/config.toml --db dev/track.db $(DEV_FLAGS)

dev-report: build
	./trk report --config dev/config.toml --db dev/track.db $(ARGS)

clean:
	rm -f trk
