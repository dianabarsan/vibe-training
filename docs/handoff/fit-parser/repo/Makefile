.PHONY: lint test fuzz

# Every package must keep at least this much test coverage.
GO_MIN_COVERAGE := 95
# How long make fuzz runs each fuzz test.
FUZZ_TIME := 30s

lint:
	@test -z "$$(go tool golangci-lint fmt --diff ./...)" || { go tool golangci-lint fmt --diff ./...; exit 1; }
	@test -z "$$(go fix -diff ./...)" || { go fix -diff ./...; exit 1; }
	go tool golangci-lint run ./...
	go tool govulncheck ./...

# One line per test; fails when a package reports coverage below GO_MIN_COVERAGE.
test:
	@go tool gotestsum --format testname -- -count=1 -race -cover ./... | awk -v min=$(GO_MIN_COVERAGE) '\
		{ print } \
		/^(PASS|FAIL) [^ ]+ \(coverage: / && match($$0, /coverage: [0-9.]+%/) { \
			pct = substr($$0, RSTART + 10, RLENGTH - 11); \
			if (pct + 0 < min) low = low "\n" $$0; \
		} \
		END { if (low != "") { print "Go coverage below " min "%:" low; exit 1 } }'

# Runs each Fuzz test in turn for FUZZ_TIME.
fuzz:
	@for pkg in $$(go list ./...); do \
		for name in $$(go test -list '^Fuzz' $$pkg | grep '^Fuzz'); do \
			go test -run '^$$' -fuzz "^$$name$$" -fuzztime $(FUZZ_TIME) $$pkg || exit 1; \
		done; \
	done
