.PHONY: test build dist check package
VERSION ?= 0.2.0-rc.2
FLAGS = -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$(VERSION)"
test:
	go mod verify
	go vet ./...
	go test -race ./...
build:
	CGO_ENABLED=0 go build $(FLAGS) -o bin/imagebudget ./cmd/imagebudget
check: test build
	python3 tests/lifecycle.py bin/imagebudget --external

dist:
	@mkdir -p dist/$(VERSION)
	@set -e; for os in darwin linux; do for arch in amd64 arm64; do \
	  echo "$$os-$$arch"; \
	  CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build $(FLAGS) -o dist/$(VERSION)/imagebudget-$$os-$$arch ./cmd/imagebudget; \
	done; done
	cd dist/$(VERSION) && shasum -a 256 imagebudget-darwin-* imagebudget-linux-* > SHA256SUMS

package: dist
	python3 scripts/package.py $(VERSION)

.PHONY: bench bench-ws bench-chart
bench: build
	uv run bench/run.py

bench-ws: build
	uv run bench/run.py --ws-bin bin/imagebudget

bench-chart:
	uv run bench/plot.py bench/m4.json docs/bench
