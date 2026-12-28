VERSION ?= 3.0.0-dev

.PHONY: build test run

# Builds one program that includes the web interface: bin/ibramenu
build: web/node_modules
	cd web && npm run build
	touch web/dist/.gitkeep
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/ibramenu ./cmd/ibramenu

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
