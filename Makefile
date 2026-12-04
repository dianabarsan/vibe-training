.PHONY: lint test web run build

# pipefail, so a failing command before a pipe still fails the target.
SHELL := bash
.SHELLFLAGS := -eu -o pipefail -c

# Each package under internal/ must keep at least this much Go test coverage.
GO_MIN_COVERAGE := 95

# npm ci writes this file, so installs rerun only when package-lock.json changes.
NPM_INSTALLED := web/node_modules/.package-lock.json

# Lint needs the npm packages but not a build: web/dist/.gitkeep is enough for
# go:embed to compile.
lint: $(NPM_INSTALLED)
	@test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	@test -z "$$(go fix -diff ./...)" || { go fix -diff ./...; exit 1; }
	go vet ./...
	go tool staticcheck ./...
	go tool govulncheck ./...
	cd web && npm run lint && npm run format:check && npm run typecheck

# The awk step prints the go test output and fails if an internal/ package
# reports coverage below GO_MIN_COVERAGE.
test: web
	@echo "go test -race -cover ./... (coverage >= $(GO_MIN_COVERAGE)% per internal/ package)"
	@go test -race -cover ./... | awk -v min=$(GO_MIN_COVERAGE) '\
		{ print } \
		/\/internal\// && match($$0, /coverage: [0-9.]+%/) { \
			pct = substr($$0, RSTART + 10, RLENGTH - 11); \
			if (pct + 0 < min) low = low "\n" $$0; \
		} \
		END { if (low != "") { print "Go coverage below " min "%:" low; exit 1 } }'
	cd web && npm test -- --coverage

$(NPM_INSTALLED): web/package-lock.json
	cd web && npm ci
	touch $@

web: $(NPM_INSTALLED)
	cd web && npm run build

# .env uses the docker --env-file format (KEY=value, no quotes), so it is read
# line by line and exported as is: sourcing it would expand the $ in a bcrypt
# hash. Empty lines and lines starting with # are skipped, as docker does.
run: web
	while IFS= read -r line || [ -n "$$line" ]; do \
		case "$$line" in ''|'#'*) continue ;; esac; \
		export "$$line"; \
	done < .env; \
	go run ./cmd/vibe-training

build: web
	CGO_ENABLED=0 go build -o vibe-training ./cmd/vibe-training
