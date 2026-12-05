BIN := bin/blockhostd
VERSION := 0.3.0
ISO := dist/blockhost-$(VERSION)-amd64.iso

.PHONY: all web daemon dev-daemon dev-web run clean iso iso-clean

all: web daemon

web:
	cd web && npm ci && npm run build
	touch daemon/web/dist/.gitkeep

daemon:
	cd daemon && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o ../$(BIN) .

run: all
	./$(BIN)

dev-daemon:
	cd daemon && go run . -dev

dev-web:
	cd web && npm run dev

iso:
	@test "$$(id -u)" = 0 || { echo "make iso must run as root: sudo make iso"; exit 1; }
	@test -x $(BIN) || { echo "$(BIN) is missing: run make first"; exit 1; }
	install -D -m 0755 $(BIN) iso/config/includes.chroot/usr/bin/blockhostd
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
