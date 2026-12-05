BIN := bin/blockhostd

.PHONY: all web daemon dev-daemon dev-web run clean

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

clean:
	rm -rf bin
	find daemon/web/dist -mindepth 1 ! -name .gitkeep -delete
