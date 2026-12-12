# The acceptance harness and Pine fixtures also spawn go build.
export CGO_ENABLED := 0

.PHONY: verify check ci build changelog-check

verify: build
	@node -e 'process.exit(Number(process.versions.node.split(".")[0]) >= 24 ? 0 : 1)' || { echo 'FAIL: Node.js 24 or later required; run: mise install'; exit 1; }
	node scripts/check-template.mjs
	node --test test/*.test.mjs
	go test -count=1 ./...
	node --test pine/*.test.*
	python3 -B -m unittest discover -s pine

build:
	go build -trimpath -o bin/ ./cmd/...

check: verify

ci: verify
	@if [ -n "$(BASE)" ]; then node scripts/check-corrections.mjs --base "$(BASE)"; fi
	@echo "==> changelog fragments (advisory)"
	@if [ -n "$(BASE)" ]; then \
		node scripts/changelog.mjs check --manifest .github/changelog.json --base "$(BASE)" --head HEAD --event local --advisory || echo "changelog advisory check failed; this is advisory only"; \
	else echo "changelog: BASE is empty; advisory range skipped"; fi

## changelog-check: Strict local check of changelog fragments against BASE
changelog-check:
	@if [ -z "$(BASE)" ]; then echo "changelog-check requires BASE=<ref>"; exit 2; fi
	node scripts/changelog.mjs check --manifest .github/changelog.json --base "$(BASE)" --head HEAD --event local --strict
