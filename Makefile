APP := network-usage-bot
VERSION ?= dev
ARCHES := amd64 arm64

.PHONY: test build dist clean

test:
	test -z "$$(gofmt -l .)"
	go vet ./...
	go test ./...

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o bin/$(APP) ./cmd/$(APP)

# One archive per CPU (binary with the front end inside), the installer and checksums.
dist: clean
	mkdir -p dist
	for arch in $(ARCHES); do \
		mkdir -p dist/$$arch && \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o dist/$$arch/$(APP) ./cmd/$(APP) && \
		cp README.md LICENSE .env.example web/static/fonts/OFL.txt dist/$$arch/ && \
		COPYFILE_DISABLE=1 tar -czf dist/$(APP)_linux_$$arch.tar.gz -C dist/$$arch $(APP) README.md LICENSE .env.example OFL.txt && \
		rm -rf dist/$$arch || exit 1; \
	done
	cp deploy/install.sh dist/
	cd dist && (command -v sha256sum >/dev/null && sha256sum *.tar.gz install.sh || shasum -a 256 *.tar.gz install.sh) > SHA256SUMS

clean:
	rm -rf bin dist
