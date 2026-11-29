BIN      ?= archivist
PKG      := ./cmd/archivist
ARGS     ?=
VERSION  ?=
COMMIT   ?=
DATE     ?=
LDFLAGS  := $(strip $(if $(VERSION),-X github.com/bwireman/archivist/internal/version.Version=$(VERSION)) $(if $(COMMIT),-X github.com/bwireman/archivist/internal/version.Commit=$(COMMIT)) $(if $(DATE),-X github.com/bwireman/archivist/internal/version.Date=$(DATE)))
LDFLAGS  := $(if $(LDFLAGS),-ldflags "$(LDFLAGS)")

.PHONY: all build test vet fmt tidy check install run import index embed export refresh-archive cli-fixture clean help critic-eval efficacy-fixture efficacy-hidden efficacy-preflight efficacy-score efficacy-wall efficacy-summary efficacy-review-prompt efficacy-snapshot efficacy-gate efficacy-run

all: build

build: ## Build the archivist binary
	go build $(LDFLAGS) -o $(BIN) $(PKG)

test: ## Run tests
	go test ./...

vet: ## Run go vet
	go vet ./...

fmt: ## Format Go sources
	gofmt -w .

tidy: ## Sync go.mod / go.sum
	go mod tidy

check: fmt vet test ## Format, vet, and test

install: ## Install archivist to GOPATH/bin
	go install $(LDFLAGS) $(PKG)

run: ## Run archivist (e.g. make run ARGS='search --help')
	go run $(LDFLAGS) $(PKG) $(ARGS)

index: build ## Index code map and git history (no Ollama)
	./$(BIN) index

embed: build ## Drain embed queue (needs Ollama)
	./$(BIN) embed --once

export: build ## Generate docs/archive/ (no-op unless records.write_docs)
	./$(BIN) export

import: build ## Upsert typed markdown into SQLite (no prune)
	./$(BIN) import

refresh-archive: import index embed export ## Import, index, embed, then export

cli-fixture: ## Rebuild testdata/cli-project and check map output
	./scripts/cli-fixture.sh

efficacy-fixture: ## Rebuild ~/.cache/archivist-efficacy/project from the template
	./scripts/efficacy-fixture.sh

efficacy-hidden: ## Score CHECKOUT with transfer tests the agent does not see
	./scripts/efficacy-hidden.sh $(CHECKOUT)

efficacy-preflight: ## Create RUN and check Ollama before an efficacy run
	./scripts/efficacy-preflight.sh $(RUN)

efficacy-score: ## Score ARM of RUN in the fixture (DB, AGENT="id id")
	./scripts/efficacy-score.sh $(RUN) $(ARM) $(DB) $(foreach a,$(AGENT),--agent $(a))

efficacy-snapshot: ## Pack RUN/snapshot from the fixture archive
	./scripts/efficacy-snapshot.sh $(RUN)

efficacy-gate: ## Refuse a launch: CMD=cli-ready|snapshot|walls|launch
	./scripts/efficacy-gate.sh $(CMD) $(GATEARGS)

efficacy-run: ## Run arms with agent and the CLI: RUN=evals/runs/<UTC> ARMS="seed with plan control"
	./scripts/efficacy-run.sh $(RUN) $(ARMS)

critic-eval: ## Measure critic accuracy; writes internal/critic/report.md (rebuild to embed)
	go run ./internal/critic/cmd/eval -report internal/critic/report.md

efficacy-wall: ## Write a wall stamp: RUN NAME EDGE=start|end
	./scripts/efficacy-wall.sh $(RUN) $(NAME) $(EDGE)

efficacy-summary: ## Table of scored runs: RUNS="dir dir ..."
	./scripts/efficacy-summary.sh $(RUNS)

efficacy-review-prompt: ## Build RUN/review-prompt.txt from the arm patches
	./scripts/efficacy-review-prompt.sh $(RUN)

clean: ## Remove the local binary
	rm -f $(BIN)

help: ## Show this help
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  %-16s %s\n", $$1, $$2}' $(MAKEFILE_LIST)
