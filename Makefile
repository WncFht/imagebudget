.PHONY: test build dist
VERSION ?= 0.2.0-rc.1
FLAGS = -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$(VERSION)"
test:
	go mod verify
	go vet ./...
	go test -race ./...
build:
	CGO_ENABLED=0 go build $(FLAGS) -o bin/imagebudget ./cmd/imagebudget
dist:
	@mkdir -p dist/$(VERSION)
	@set -e; for os in darwin linux; do for arch in amd64 arm64; do \
	  echo "$$os-$$arch"; \
	  CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build $(FLAGS) -o dist/$(VERSION)/imagebudget-$$os-$$arch ./cmd/imagebudget; \
	done; done
	cd dist/$(VERSION) && shasum -a 256 imagebudget-* > SHA256SUMS

.PHONY: bench bench-ws bench-chart
bench: build
	uv run bench/run.py

# Pin the experimental implementation so the HTTP benchmark stays independent.
WS_REV = 45b9e1f5026a0b27535fabc65962d5a46bc76abf
bench-ws: build
	mkdir -p bin/ws-$(WS_REV)
	git archive $(WS_REV) | tar -x -C bin/ws-$(WS_REV)
	cd bin/ws-$(WS_REV) && CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-X main.version=$(WS_REV)" -o ../bench-ws-bin ./cmd/imagebudget
	uv run bench/run.py --ws-bin bin/bench-ws-bin

bench-chart:
	uv run bench/plot.py bench/m4.json docs/bench
