GO      ?= go
VERSION ?= dev
BIN     := dist/terraform-provider-stowhouse

# Tool versions. Pinned here, installed into ./bin with `go install`, so every
# build and CI run uses binaries resolved through the Go module proxy and
# checksum database rather than third-party GitHub Actions. Bump only to
# releases at least two weeks old.
GOLANGCI_LINT_VERSION ?= v2.15.0
GORELEASER_VERSION    ?= v2.20.3
GOVULNCHECK_VERSION   ?= v1.9.0

TOOLS_DIR     := $(CURDIR)/bin
GOLANGCI_LINT := $(TOOLS_DIR)/golangci-lint
GORELEASER    := $(TOOLS_DIR)/goreleaser
GOVULNCHECK   := $(TOOLS_DIR)/govulncheck

# install-tool,<binary>,<module path>,<version>: (re)install when the version
# stamp for that binary is missing, so a version bump here rebuilds it.
define install-tool
$(TOOLS_DIR)/.$(1)-$(3):
	@mkdir -p $(TOOLS_DIR)
	GOBIN=$(TOOLS_DIR) $(GO) install $(2)@$(3)
	@rm -f $(TOOLS_DIR)/.$(1)-* && touch $$@
$(TOOLS_DIR)/$(1): $(TOOLS_DIR)/.$(1)-$(3)
endef

$(eval $(call install-tool,golangci-lint,github.com/golangci/golangci-lint/v2/cmd/golangci-lint,$(GOLANGCI_LINT_VERSION)))
$(eval $(call install-tool,goreleaser,github.com/goreleaser/goreleaser/v2,$(GORELEASER_VERSION)))
$(eval $(call install-tool,govulncheck,golang.org/x/vuln/cmd/govulncheck,$(GOVULNCHECK_VERSION)))

.PHONY: build test test-cli test-acc cover vet lint vuln docs check release-snapshot release-check tools tools-lint tools-release clean

build: ## Build the provider binary into dist/
	$(GO) build -trimpath -ldflags "-X main.version=$(VERSION)" -o $(BIN) .

# The resource tests drive a Terraform CLI (resource.UnitTest): the one on
# PATH, or TF_ACC_TERRAFORM_PATH / TF_ACC_TERRAFORM_VERSION. They skip where
# the provider cannot listen on a unix socket, unless
# STOWHOUSE_REQUIRE_TERRAFORM is set (CI sets it).
test: ## Unit tests with the race detector
	$(GO) test -race -count=1 ./...

test-cli: ## Only the resource tests through a real Terraform CLI, failing rather than skipping
	STOWHOUSE_REQUIRE_TERRAFORM=1 $(GO) test -race -count=1 -run '^Test(Repository|HostedAndGroup|Provider|Rule|FederationRule|RobotToken)' ./internal/provider/

# The acceptance tests drive a Terraform CLI against a live stowhouse and
# create and delete repositories there: use a disposable installation.
# STOWHOUSE_ENDPOINT and STOWHOUSE_TOKEN (an admin token) must be set.
test-acc: ## Acceptance tests against a live stowhouse (TF_ACC)
	TF_ACC=1 $(GO) test -count=1 -timeout 20m -run '^TestAcc' -v ./internal/provider/

# The coverage gate: the unit tests as test runs them, with a coverage
# profile; fails when total statement coverage is below COVER_FLOOR.
COVERPROFILE ?= dist/coverage.out
COVER_FLOOR  ?= 80

cover: ## Unit tests with coverage; fails below COVER_FLOOR percent
	@mkdir -p $(dir $(COVERPROFILE))
	$(GO) test -race -count=1 -covermode=atomic -coverprofile=$(COVERPROFILE) ./...
	@$(GO) tool cover -func=$(COVERPROFILE) | awk -v floor=$(COVER_FLOOR) \
		'/^total:/ { sub("%", "", $$3); printf "total coverage %s%% (floor %s%%)\n", $$3, floor; if ($$3 + 0 < floor) { print "cover: below the floor" > "/dev/stderr"; exit 1 } }'

vet:
	$(GO) vet ./...

lint: $(GOLANGCI_LINT)
	$(GOLANGCI_LINT) run

vuln: $(GOVULNCHECK) ## Known vulnerabilities in code the provider reaches
	$(GOVULNCHECK) ./...

docs: ## Regenerate the example and schema sections of docs/
	$(GO) test -count=1 -run '^TestDocs$$' ./internal/provider/ -args -update-docs

check: vet lint cover vuln ## What CI runs on a pull request, besides release-check

# Build the release archives and checksums into dist/ without publishing or
# signing (the tag-triggered release workflow does both).
release-snapshot: $(GORELEASER) ## goreleaser snapshot build, unsigned
	$(GORELEASER) release --snapshot --clean --skip=sign

# The same with the signature, made by a throwaway key in a keyring of its own.
release-check: $(GORELEASER) ## goreleaser snapshot build, signed with a throwaway key and verified
	$(GORELEASER) check
	@set -e; GNUPGHOME=$$(mktemp -d); export GNUPGHOME PASSPHRASE=throwaway; \
	trap 'gpgconf --kill gpg-agent; rm -rf "$$GNUPGHOME"' EXIT; \
	gpg --batch --quiet --pinentry-mode loopback --passphrase "$$PASSPHRASE" --quick-generate-key release-check rsa3072 sign 1d; \
	GPG_FINGERPRINT=$$(gpg --batch --list-secret-keys --with-colons | awk -F: '/^fpr:/ { print $$10; exit }'); export GPG_FINGERPRINT; \
	$(GORELEASER) release --snapshot --clean; \
	gpg --batch --verify dist/*_SHA256SUMS.sig dist/*_SHA256SUMS; \
	grep '_manifest.json$$' dist/*_SHA256SUMS

tools: tools-lint tools-release ## Install every pinned tool into ./bin
tools-lint: $(GOLANGCI_LINT) $(GOVULNCHECK)
tools-release: $(GORELEASER)

clean:
	rm -rf dist
