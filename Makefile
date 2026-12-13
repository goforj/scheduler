
HELP_FUN = %help; while (<>) { /^([A-Za-z0-9_-]+)\s*:.*\#\#(?:@([A-Za-z0-9_-]+))?\s(.*)$$/ or next; push @{$$help{$$2 || "other"}}, [$$1, $$3]; $$width = length($$1) if length($$1) > $$width } print "\e[1;97m$(or $(HELP_NAME),$(notdir $(CURDIR)))\e[0m\n\n"; for $$category (sort keys %help) { print "\e[1;97m$$category\e[0m\n"; for $$entry (@{$$help{$$category}}) { printf "  \e[1;32m%-*s\e[0m  \e[90m%s\e[0m\n", $$width, $$entry->[0], $$entry->[1] } }

help: ##@other Show this help.
	@perl -e '$(HELP_FUN)' $(MAKEFILE_LIST)

# A parent workspace may include only Scheduler. Check each module against its own go.mod.
export GOWORK ?= off
MODULES := . examples integration

.PHONY: test test-race vet tidy-check generate

##@tests
test: ##@tests Run the test suite.
	@set -e; for module in $(MODULES); do go -C "$$module" test ./...; done

test-race: ##@tests Run the race-enabled test suite.
	@set -e; for module in $(MODULES); do go -C "$$module" test -race ./...; done

##@analysis
tidy-check: ##@analysis Check every module for dependency drift.
	@set -e; for module in $(MODULES); do go -C "$$module" mod tidy -diff; done
	@if grep -En 'github.com/(redis/go-redis|go-redis/redis)(/| )' $(addsuffix /go.mod,$(MODULES)); then echo "Unexpected go-redis dependency"; exit 1; fi

vet: ##@analysis Run Go vet.
	@set -e; for module in $(MODULES); do go -C "$$module" vet ./...; done

##@documentation
generate: ##@documentation Regenerate documentation examples and README content.
	go -C docs run ./examplegen/main.go
	go -C docs run ./readme/main.go

docs-watch: ##@documentation Watch source changes and regenerate documentation.
	sh docs/watcher.sh
