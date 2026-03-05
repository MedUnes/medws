# Build variables
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "none")
DATE ?= $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")
LDFLAGS := -ldflags "-X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(DATE)"
GITHUB_USER=medunes
REPO_URL=git@github.com:$(GITHUB_USER)/medws-infrastructre-example.git
REPO_DIR=$(HOME)/medunes/myra/infrastructure-repo
# Default target
all: test build

# Run tests
test:
	go run gotest.tools/gotestsum@latest --format=testdox -- -covermode=atomic -coverprofile=coverage.txt ./...

# Build both binaries
build: build-daemon build-cli

build-daemon:
	go build $(LDFLAGS) -o  medwsd ./cmd/medwsd

build-cli:
	go build $(LDFLAGS) -o medws ./cmd/medws

# Install binaries to /usr/local/bin
install: build
	sudo mv medwsd /usr/local/bin/
	sudo mv medws /usr/local/bin/

# Clean build artifacts
clean:
	rm -f medwsd medws coverage.txt

# Format code
fmt:
	go fmt ./...

# Lint code
lint:
	golangci-lint run

# Run daemon locally (for development)
run: build-daemon
	medwsd \
		-repo-dir $(REPO_DIR)/infrastructure-repo \
		-repo-url $(REPO_URL) \
		-repo-branch master \
		-hostname localhost \
		-sync-interval 10s \
		-data-dir $(PWD)/data \
		-addr :8888 \
		-debug

# Run with custom repo (usage: make run-custom REPO_URL=git@... HOSTNAME=myhost)
run-custom: build-daemon
	./medwsd \
		-repo-url $(REPO_URL) \
		-repo-branch $(REPO_BRANCH) \
		-hostname $(HOSTNAME) \
		-sync-interval 30s \
		-data-dir /opt/medws \
		-addr :8080

# Generate mocks (if needed)
generate:
	go generate ./...

# Download dependencies
deps:
	go mod download
	go mod tidy

# Show help
help:
	@echo "MedWS - GitOps for Docker Compose"
	@echo ""
	@echo "Targets:"
	@echo "  make build      - Build both medwsd (daemon) and medws (CLI)"
	@echo "  make test       - Run tests"
	@echo "  make install    - Install binaries to /usr/local/bin"
	@echo "  make run        - Run daemon locally (development)"
	@echo "  make clean      - Remove build artifacts"
	@echo "  make fmt        - Format code"
	@echo "  make lint       - Run linter"
	@echo ""
	@echo "Binaries:"
	@echo "  medwsd          - GitOps daemon (runs continuously)"
	@echo "  medws           - CLI for operators (stacks, logs, exec)"
format:
	go fmt ./...
format-check:
	@UNFORMATTED_FILES=$$(gofmt -l .); \
	if [ -n "$$UNFORMATTED_FILES" ]; then \
		echo "::error::The following files are not formatted correctly:"; \
		echo "$$UNFORMATTED_FILES"; \
		echo "--- Diff ---"; \
		gofmt -d .; \
		exit 1; \
	fi
gen:
	go generate ./...