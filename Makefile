.PHONY: lint test web run build

lint:
	@test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	@test -z "$$(go fix -diff ./...)" || { go fix -diff ./...; exit 1; }
	go vet ./...
	go tool staticcheck ./...
	go tool govulncheck ./...

test:
	go test -race -cover ./...

# Task 4 fills in web, run and build.
web:
	@echo "web: not set up yet"

run:
	go run ./cmd/vibe-training

build:
	go build -o vibe-training ./cmd/vibe-training
