.PHONY: lint test web run build

lint: web
	@test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	@test -z "$$(go fix -diff ./...)" || { go fix -diff ./...; exit 1; }
	go vet ./...
	go tool staticcheck ./...
	go tool govulncheck ./...
	cd web && npm run lint && npm run format:check && npm run typecheck

test: web
	go test -race -cover ./...
	cd web && npm test -- --coverage

web:
	cd web && npm ci && npm run build

run: web
	set -a; . ./.env; set +a; go run ./cmd/vibe-training

build: web
	CGO_ENABLED=0 go build -o vibe-training ./cmd/vibe-training
