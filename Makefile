
.PHONY : tools mock docs

all: build

mod:
	go mod tidy

build: mod
	mkdir -p .build
	go build -o .build/sentry ./cmd

image:
	docker build -t bsc-mev-sentry:latest .

test:
	go test `go list ./...`

cover:
	go test -cover `go list ./...`