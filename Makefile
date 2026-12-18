.PHONY: lint test test-go test-web web run dev build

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
	@test -z "$$(go tool golangci-lint fmt --diff ./...)" || { go tool golangci-lint fmt --diff ./...; exit 1; }
	@test -z "$$(go fix -diff ./...)" || { go fix -diff ./...; exit 1; }
	go tool golangci-lint run ./...
	go tool govulncheck ./...
	cd web && npm run lint && npm run format:check && npm run typecheck

# make test also builds the web app, so a broken build fails it.
test: web test-go test-web

# gotestsum prints each test as it finishes. -count=1 skips the test cache, so
# every run really runs. The awk step passes the output through and fails if an
# internal/ package reports coverage below GO_MIN_COVERAGE.
# internal/garminsync stays only for comparison with internal/syncer; its tests are not run.
test-go:
	@go tool gotestsum --format testname -- -count=1 -race -cover $$(go list ./... | grep -v /internal/garminsync) | awk -v min=$(GO_MIN_COVERAGE) '\
		{ print } \
		/^(PASS|FAIL) internal\/[^ .]+ \(coverage: / && match($$0, /coverage: [0-9.]+%/) { \
			pct = substr($$0, RSTART + 10, RLENGTH - 11); \
			if (pct + 0 < min) low = low "\n" $$0; \
		} \
		END { if (low != "") { print "Go coverage below " min "%:" low; exit 1 } }'

test-web: $(NPM_INSTALLED)
	cd web && npm test -- --coverage

$(NPM_INSTALLED): web/package-lock.json
	cd web && npm ci
	touch $@

web: $(NPM_INSTALLED)
	cd web && npm run build

# .env uses the docker --env-file format (KEY=value, no quotes), so it is read
# line by line and exported as is: sourcing it would expand the $ in a bcrypt
# hash. Empty lines and lines starting with # are skipped, as docker does.
LOAD_ENV = while IFS= read -r line || [ -n "$$line" ]; do \
		case "$$line" in ''|'\#'*) continue ;; esac; \
		export "$$line"; \
	done < .env

run: web
	$(LOAD_ENV); go run ./cmd/vibe-training

# air restarts the Go server on :47813 when Go code changes; Vite serves the
# React app with hot reload on :47814. When either stops (or on Ctrl-C), the
# other is stopped too. Vite reads web/src directly, so no web build is needed.
dev: $(NPM_INSTALLED)
	$(LOAD_ENV); \
	trap 'kill $$(jobs -p) 2>/dev/null' EXIT; \
	go tool air & \
	(cd web && exec npm run dev) & \
	wait -n

build: web
	CGO_ENABLED=0 go build -o vibe-training ./cmd/vibe-training
