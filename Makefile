.PHONY: build install test verify-m7 clean

PREFIX ?= $(HOME)/.local
BIN := dist/bin

build:
	@mkdir -p $(BIN)
	CGO_ENABLED=0 go build -o $(BIN)/wf ./cmd/wf
	cd server && CGO_ENABLED=0 go build -o ../$(BIN)/wf-server ./cmd/wf-server
	cd tui && CGO_ENABLED=0 go build -o ../$(BIN)/wf-tui ./cmd/wf-tui

install:
	./scripts/install.sh --prefix $(PREFIX)

test:
	go test -race ./...

verify-m7:
	./scripts/verify-m7.sh

clean:
	rm -rf dist
