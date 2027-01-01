VERSION ?= 3.0.0-dev

.PHONY: build agents test run

# Builds one program that includes the web interface: bin/ibramenu
build: web/node_modules agents
	cd web && npm run build
	touch web/dist/.gitkeep
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$(VERSION)" -o bin/ibramenu ./cmd/ibramenu

# Builds the agent that Linux servers download from IBRAMENU, for each kind
# of processor: bin/agents/ibramenu-agent-linux-amd64 and -arm64
#
# An agent only updates itself to a release that is signed by a key whose
# public half was built into it. That is the project's key in
# release/public-key, once it exists. For a version that the project
# released, such as `make build VERSION=3.0.1`, the signatures in
# release/signatures are checked and put beside the agents. See
# release/README.md.
#
# To try updates with a key of your own: RELEASE_PUBLIC is its public half,
# and RELEASE_KEY is the file with the private key, which signs the
# programs. Make one with: go run ./cmd/ibramenu-release keygen FILE
RELEASE_PUBLIC ?=
RELEASE_KEY ?=
agents:
	rm -f bin/agents/*.sig
	release/build-agents.sh "$(VERSION)" bin/agents $(if $(RELEASE_PUBLIC),"$(RELEASE_PUBLIC)")
	if [ -n "$(RELEASE_KEY)" ]; then \
		for arch in amd64 arm64; do \
			go run ./cmd/ibramenu-release sign "$(RELEASE_KEY)" "$(VERSION)" $$arch bin/agents/ibramenu-agent-linux-$$arch || exit 1; \
		done; \
	elif [ -d "release/signatures/$(VERSION)" ]; then \
		go run ./cmd/ibramenu-release attach release/public-key release/signatures "$(VERSION)" bin/agents; \
	fi

# GOTESTFLAGS adds to the Go tests, such as -race, which GitHub runs them with.
GOTESTFLAGS ?=
test: web/node_modules
	test -z "$$(gofmt -l cmd internal web/*.go)"
	go vet ./...
	go test $(GOTESTFLAGS) ./...
	cd web && npm run lint && npm test

run: build
	./bin/ibramenu

web/node_modules: web/package-lock.json
	cd web && npm ci
	touch web/node_modules
