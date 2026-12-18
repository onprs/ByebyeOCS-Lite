BINARY := byebyeocs-lite
VERSION ?= 0.1.0

.PHONY: build build-web build-go fmt vet test clean

build-web:
	npm --prefix web ci
	npm --prefix web run build

build-go:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o bin/$(BINARY) ./cmd/byebyeocs-lite

build: build-web build-go

fmt:
	gofmt -w cmd internal

vet:
	go vet ./...

test:
	go test -race ./...

clean:
	rm -rf bin dist internal/webui/dist/assets internal/webui/dist/index.html
