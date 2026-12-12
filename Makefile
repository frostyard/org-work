NODE_MAJOR := $(shell node -p "process.versions.node.split('.')[0]" 2>/dev/null)

.PHONY: verify check ci changelog-check

verify:
	@if ! command -v node >/dev/null 2>&1; then echo "FAIL: make verify requires Node.js 22 or later and make; run: mise install"; exit 1; fi
	@if [ "$(NODE_MAJOR)" = "" ] || [ "$(NODE_MAJOR)" -lt 22 ]; then echo "FAIL: make verify requires Node.js 22 or later and make (found: $$(node --version 2>/dev/null || echo missing)); run: mise install"; exit 1; fi
	node scripts/check-template.mjs
	node --test test/*.test.mjs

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
