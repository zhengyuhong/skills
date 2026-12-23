HOST := $(shell go env GOHOSTOS)-$(shell go env GOHOSTARCH)
PLATFORMS := darwin-arm64 darwin-amd64 linux-arm64 linux-amd64
PACKAGES := $(addprefix dist/codex-relay-,$(addsuffix .zip,$(PLATFORMS)))
SOURCES := main.go go.mod go.sum $(wildcard internal/*/*.go internal/*/*.json)
GO_BUILD := go build -trimpath -buildvcs=false -ldflags="-s -w"
export CGO_ENABLED := 0

.PHONY: build test integration release package
build: bin/$(HOST)/scripts/codex-relay

test:
	go vet ./...
	go test -count=1 ./...
	sh tests/install_test.sh

bin/%/scripts/codex-relay: $(SOURCES) Makefile
	mkdir -p $(@D)
	GOOS=$(word 1,$(subst -, ,$*)) GOARCH=$(word 2,$(subst -, ,$*)) $(GO_BUILD) -o $@ .

.PRECIOUS: bin/%/scripts/codex-relay
dist/codex-relay-%.zip: bin/%/scripts/codex-relay ../SKILL.md
	mkdir -p dist
	zip -X -q -j - ../SKILL.md > $@.tmp.zip
	cd bin/$* && zip -X -q ../../$@.tmp.zip scripts/codex-relay
	mv $@.tmp.zip $@

package: dist/codex-relay-$(HOST).zip

integration: package
	go test -count=1 -tags=integration -timeout=5m -v ./tests

release: $(PACKAGES)
	cd dist && shasum -a 256 $(notdir $(PACKAGES)) > SHA256SUMS && shasum -a 256 -c SHA256SUMS

.PHONY: install-douban install-personal install-workbuddy
install-douban: build
	sh install.sh --build

install-workbuddy: build
	sh install.sh --build --workbuddy

install-personal: dist/codex-relay-$(HOST).zip
	sh install.sh --build --personal
