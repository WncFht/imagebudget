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
