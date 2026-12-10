BIN := bin/blockhostd
VERSION := 0.4.0
UI := app/target/release/blockhost-ui
UI_WIN := app/target/x86_64-pc-windows-gnu/release/blockhost-ui.exe
CARGO ?= $(HOME)/.cargo/bin/cargo
export CARGO_BUILD_JOBS ?= 2
ISO := dist/blockhost-$(VERSION)-amd64.iso

.PHONY: all web daemon app app-windows dev-daemon dev-web run clean iso iso-clean release

all: web daemon

web:
	cd web && npm ci && npm run build
	touch daemon/web/dist/.gitkeep

daemon:
	cd daemon && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o ../$(BIN) .

app:
	cd app && $(CARGO) build --release

app-windows:
	cd app && $(CARGO) build --release --target x86_64-pc-windows-gnu
	mkdir -p dist
	cp $(UI_WIN) dist/BlockHost.exe

run: all
	./$(BIN)

dev-daemon:
	cd daemon && go run . -dev

dev-web:
	cd web && npm run dev

iso:
	@test "$$(id -u)" = 0 || { echo "make iso must run as root: sudo make iso"; exit 1; }
	@test -x $(BIN) || { echo "$(BIN) is missing: run make first"; exit 1; }
	@test -x $(UI) || { echo "$(UI) is missing: run make app first"; exit 1; }
	install -D -m 0755 $(BIN) iso/config/includes.chroot/usr/bin/blockhostd
	install -D -m 0755 $(UI) iso/config/includes.chroot/usr/bin/blockhost-ui
	cd iso && lb clean && lb config && lb build
	mkdir -p dist
	mv -f iso/blockhost-amd64.hybrid.iso $(ISO)
	cd dist && sha256sum $(notdir $(ISO)) > $(notdir $(ISO)).sha256
	chown -R $${SUDO_UID:-0}:$${SUDO_GID:-0} dist
	@echo "ISO: $(CURDIR)/$(ISO)"

iso-clean:
	cd iso && lb clean --purge

clean:
	rm -rf bin
	find daemon/web/dist -mindepth 1 ! -name .gitkeep -delete

release:
	@[ -n "$(V)" ] || { echo "usage: make release V=0.5.0"; exit 1; }
	scripts/release.sh $(V)
