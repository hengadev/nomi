.PHONY: dev api web build test check

# Runs the Go API and the SvelteKit dev server together. Ctrl+C stops both —
# `trap 'kill 0' EXIT` sends the signal to every process in this Makefile's
# process group, not just the one that received it.
dev:
	@trap 'kill 0' EXIT; \
	curl -sf http://localhost:11434 >/dev/null || OLLAMA_KEEP_ALIVE=60 ollama serve & \
	$(MAKE) api & \
	$(MAKE) web & \
	wait

api:
	go run ./cmd/api

web:
	cd web && pnpm dev

build:
	go build ./...
	cd web && pnpm build

test:
	go test ./... -count=1

check:
	cd web && pnpm check
