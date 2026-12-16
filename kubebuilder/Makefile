# Copyright 2026 The kcp Authors.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

PLUGIN_NAME := kcp-multicluster-provider
BIN := bin/$(PLUGIN_NAME)

# kubebuilder release the plugin is built and tested against; keep in sync
# with sigs.k8s.io/kubebuilder/v4 in go.mod.
KUBEBUILDER_VERSION ?= v4.16.0
KUBEBUILDER ?= $(CURDIR)/bin/kubebuilder

SHELL = /usr/bin/env bash -o pipefail
.SHELLFLAGS = -ec

.PHONY: all
all: build

.PHONY: help
help: ## Display this help.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-15s\033[0m %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

.PHONY: build
build: ## Build the plugin binary.
	go build -o $(BIN) .

# Directory kubebuilder searches for external plugins.
ifneq ($(EXTERNAL_PLUGINS_PATH),)
PLUGINS_ROOT ?= $(EXTERNAL_PLUGINS_PATH)
else ifeq ($(shell uname -s),Darwin)
PLUGINS_ROOT ?= $(HOME)/Library/Application Support/kubebuilder/plugins
else
PLUGINS_ROOT ?= $(or $(XDG_CONFIG_HOME),$(HOME)/.config)/kubebuilder/plugins
endif
PLUGIN_DIR = $(PLUGINS_ROOT)/$(PLUGIN_NAME)/v1-alpha

.PHONY: install
install: build ## Install the plugin where kubebuilder discovers it.
	mkdir -p "$(PLUGIN_DIR)"
	install -m 0755 $(BIN) "$(PLUGIN_DIR)/$(PLUGIN_NAME)"
	@echo "Installed to $(PLUGIN_DIR)/$(PLUGIN_NAME)"

.PHONY: test
test: ## Run unit tests.
	go test ./internal/...

.PHONY: test-e2e
test-e2e: kubebuilder ## Scaffold projects with kubebuilder and the plugin and build them. Set E2E_MAKE_TEST=true to also run their envtest suites.
	KUBEBUILDER=$(KUBEBUILDER) go test ./test/e2e/... -v -count=1 -timeout 30m

.PHONY: kubebuilder
kubebuilder: $(KUBEBUILDER) ## Download kubebuilder locally if necessary.
$(KUBEBUILDER):
	GOBIN=$(CURDIR)/bin go install sigs.k8s.io/kubebuilder/v4@$(KUBEBUILDER_VERSION)

# Keep in sync with the goreleaser-action version in
# ../.github/workflows/kubebuilder-plugin-release.yaml.
GORELEASER_VERSION ?= v2.5.0
GORELEASER ?= $(CURDIR)/bin/goreleaser

.PHONY: release-snapshot
release-snapshot: $(GORELEASER) ## Build the release archives into dist/ without publishing anything.
	$(GORELEASER) release --snapshot --clean

.PHONY: goreleaser
goreleaser: $(GORELEASER) ## Download goreleaser locally if necessary.
$(GORELEASER):
	GOBIN=$(CURDIR)/bin go install github.com/goreleaser/goreleaser/v2@$(GORELEASER_VERSION)

.PHONY: clean
clean: ## Remove build artifacts.
	rm -rf bin dist
