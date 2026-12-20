VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
GO_IMAGE ?= docker.io/library/golang:1.26-alpine
HAS_GO := $(shell command -v go 2>/dev/null)

.PHONY: test vet build build-server build-agent image install-quadlet clean

ifdef HAS_GO
GO_RUN = CGO_ENABLED=0 go
else
GO_RUN = podman run --rm -v "$(CURDIR):/src:Z" -w /src -e CGO_ENABLED=0 -e GOOS=linux $(GO_IMAGE) go
endif

test:
	$(GO_RUN) test -v ./...

vet:
	$(GO_RUN) vet ./...

build: build-server build-agent

build-server:
	mkdir -p bin
	$(GO_RUN) build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o bin/screentime-server ./cmd/screentime-server

build-agent:
	mkdir -p bin
	$(GO_RUN) build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o bin/screentime-agent ./cmd/screentime-agent

image:
	podman build --build-arg VERSION=$(VERSION) -f deploy/nas/Containerfile -t localhost/screentime-server:latest .

install-quadlet: image
	install -d -m 0750 "$(HOME)/containers/screentime"
	install -d -m 0700 "$(HOME)/containers/screentime/data"
	if [ ! -f "$(HOME)/containers/screentime/.env" ]; then \
		install -m 0600 deploy/nas/screentime.env.example "$(HOME)/containers/screentime/.env"; \
	fi
	install -d -m 0755 "$(HOME)/.config/containers/systemd"
	install -m 0644 deploy/nas/screentime.container "$(HOME)/.config/containers/systemd/screentime.container"
	if [ -d "$(HOME)/containers/traefik/dynamic" ] && [ ! -f "$(HOME)/containers/traefik/dynamic/screentime.yaml" ]; then \
		install -m 0644 deploy/nas/screentime.yaml "$(HOME)/containers/traefik/dynamic/screentime.yaml"; \
	fi
	systemctl --user daemon-reload
	@echo "Quadlet & Traefik-Config installiert. Starten mit: systemctl --user start screentime.service"

clean:
	rm -rf bin
