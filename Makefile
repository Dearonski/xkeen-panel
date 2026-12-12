.PHONY: dev dev-backend dev-frontend build-frontend build-arm64 build-mipsel build-mips build-all build-local clean deploy-disk deploy-ssh

# === Development ===

dev:
	make -j2 dev-backend dev-frontend

dev-backend:
	go run . -config config.dev.yaml

dev-frontend:
	cd frontend && npm run dev

# === Production build ===

# The tag is the only source of the version; the updater compares against it
VERSION ?= $(shell git describe --tags --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X xkeen-panel/internal/version.Version=$(VERSION)

build-frontend:
	cd frontend && npm ci && npm run build

build-arm64: build-frontend
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build \
		-trimpath -ldflags="$(LDFLAGS)" \
		-o build/xkeen-panel-aarch64 \
		.

build-mipsel: build-frontend
	CGO_ENABLED=0 GOOS=linux GOARCH=mipsle GOMIPS=softfloat go build \
		-trimpath -ldflags="$(LDFLAGS)" \
		-o build/xkeen-panel-mipsel \
		.

build-mips: build-frontend
	CGO_ENABLED=0 GOOS=linux GOARCH=mips GOMIPS=softfloat go build \
		-trimpath -ldflags="$(LDFLAGS)" \
		-o build/xkeen-panel-mips \
		.

build-all: build-frontend
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o build/xkeen-panel-aarch64 .
	CGO_ENABLED=0 GOOS=linux GOARCH=mipsle GOMIPS=softfloat go build -trimpath -ldflags="$(LDFLAGS)" -o build/xkeen-panel-mipsel .
	CGO_ENABLED=0 GOOS=linux GOARCH=mips GOMIPS=softfloat go build -trimpath -ldflags="$(LDFLAGS)" -o build/xkeen-panel-mips .

build-local: build-frontend
	go build -ldflags="$(LDFLAGS)" -o build/xkeen-panel .

# === Deploy ===

# The router disk is /opt/ on the router
ROUTER_DISK ?= /Volumes/bc89cc32-b398-4623-8c4a-e166db166e0c

deploy-disk: build-arm64
	mkdir -p $(ROUTER_DISK)/etc/xkeen-panel/data
	cp build/xkeen-panel-aarch64 $(ROUTER_DISK)/sbin/xkeen-panel
	@test -f $(ROUTER_DISK)/etc/xkeen-panel/config.yaml || cp config.yaml $(ROUTER_DISK)/etc/xkeen-panel/config.yaml
	@echo "Deployed to router disk"

ROUTER_SSH ?= root@192.168.1.1

# The config is not copied: on the router it holds webauthn_rp_id and other
# install-specific settings that must not be overwritten. scp -O: Entware has no sftp-server
deploy-ssh: build-arm64
	ssh $(ROUTER_SSH) '/opt/etc/init.d/S99xkeen-panel stop' || true
	scp -O build/xkeen-panel-aarch64 $(ROUTER_SSH):/opt/sbin/xkeen-panel
	ssh $(ROUTER_SSH) 'chmod +x /opt/sbin/xkeen-panel && /opt/etc/init.d/S99xkeen-panel start'

clean:
	rm -rf build/
	rm -rf frontend/dist
	rm -rf frontend/node_modules
