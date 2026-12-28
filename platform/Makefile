VERSION ?= 3.0.0-dev

.PHONY: build agents test run

# Builds one program that includes the web interface: bin/ibramenu
build: web/node_modules agents
	cd web && npm run build
	touch web/dist/.gitkeep
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/ibramenu ./cmd/ibramenu

# Builds the agent that Linux servers download from IBRAMENU, for each kind
# of processor: bin/agents/ibramenu-agent-linux-amd64 and -arm64
agents:
	for arch in amd64 arm64; do \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" \
			-o bin/agents/ibramenu-agent-linux-$$arch ./cmd/ibramenu-agent || exit 1; \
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
