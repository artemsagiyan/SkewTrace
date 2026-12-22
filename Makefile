GO ?= go
BIN ?= bin
VERSION ?= 0.9.0
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: all build server cli agent test vet fmt check clean demo run

all: build

build: server cli agent

server:
	$(GO) build -buildvcs=false -ldflags "$(LDFLAGS)" -o $(BIN)/skewtrace ./cmd/server

cli:
	$(GO) build -buildvcs=false -ldflags "$(LDFLAGS)" -o $(BIN)/skewctl ./cmd/skewctl

agent:
	$(GO) build -buildvcs=false -ldflags "$(LDFLAGS)" -o $(BIN)/skewagent ./cmd/agent

fmt:
	gofmt -w cmd internal web

vet:
	$(GO) vet ./...

test:
	$(GO) test ./...

check: fmt vet test
	$(GO) run -buildvcs=false ./cmd/skewctl replay --all

demo:
	$(GO) run -buildvcs=false ./cmd/skewctl replay --all --save data/skewtrace.json

run: build
	SKEWTRACE_LISTEN=$${SKEWTRACE_LISTEN:-127.0.0.1:8080} \
	SKEWTRACE_ADMIN_TOKEN=$${SKEWTRACE_ADMIN_TOKEN:-dev} \
	./$(BIN)/skewtrace -demo -data data/skewtrace.json

clean:
	rm -rf $(BIN)
