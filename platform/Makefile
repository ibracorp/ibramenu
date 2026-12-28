VERSION ?= 3.0.0-dev

.PHONY: build agents test run

# Builds one program that includes the web interface: bin/ibramenu
build: web/node_modules agents
	cd web && npm run build
	touch web/dist/.gitkeep
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/ibramenu ./cmd/ibramenu

# Builds the agent that Linux servers download from IBRAMENU, for each kind
# of processor: bin/agents/ibramenu-agent-linux-amd64 and -arm64
#
# An agent only updates itself to a release that is signed by a key whose
# public half was built into it. RELEASE_PUBLIC is that public half, and
# RELEASE_KEY is the file with the private key, which signs the programs.
# Without them the agents work, and never update themselves. Make a key
# with: go run ./cmd/ibramenu-release keygen FILE
RELEASE_PUBLIC ?=
RELEASE_KEY ?=
RELEASE_PKG = github.com/ibracorp/ibramenu/platform/internal/agent/release
agents:
	rm -f bin/agents/*.sig
	for arch in amd64 arm64; do \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath \
			-ldflags "-s -w -X main.version=$(VERSION) -X $(RELEASE_PKG).PublicKeys=$(RELEASE_PUBLIC)" \
			-o bin/agents/ibramenu-agent-linux-$$arch ./cmd/ibramenu-agent || exit 1; \
		if [ -n "$(RELEASE_KEY)" ]; then \
			go run ./cmd/ibramenu-release sign "$(RELEASE_KEY)" "$(VERSION)" $$arch bin/agents/ibramenu-agent-linux-$$arch || exit 1; \
		fi; \
	done

test: web/node_modules
	test -z "$$(gofmt -l cmd internal web/*.go)"
	go vet ./...
	go test ./...
	cd web && npm run lint && npm test

run: build
	./bin/ibramenu

web/node_modules: web/package-lock.json
	cd web && npm ci
	touch web/node_modules
