.PHONY: test lint lint-workflows test-guardrails lint-guardrails serve runn upgrade upgrade-kubernetes upgrade-webmcp proto proto-lint proto-breaking

# setup-envtest は、インストール済みなら通信しない。初回の取得は配布元の一時的な 503 で落ちることが
# あるので、間を空けて 3 回までやり直す。
test: ## Run all tests with coverage
	@for wait in 5 15 30 0; do \
		setup-envtest use 1.36.2 -p path > /dev/null && exit 0; \
		[ $$wait = 0 ] || { echo "setup-envtest failed; retrying in $${wait}s"; sleep $$wait; }; \
	done; exit 1
	go test $(GOTESTFLAGS) -coverprofile=coverage.out ./pkg/...
	go tool cover -func=coverage.out | tail -1

lint: ## Run golangci-lint
	golangci-lint run ./...

lint-workflows: ## Check the GitHub Actions workflows with actionlint and zizmor
	actionlint
	zizmor --offline --min-severity medium .github/workflows

# guardrails は本体とは別の Go モジュール（guardrails/go.mod）。上の test / lint は入れ子の
# モジュールを見ないので、別のターゲットにしている。
test-guardrails: ## Run the tests of the guardrails module
	cd guardrails && go test ./...

lint-guardrails: ## Run golangci-lint on the guardrails module
	cd guardrails && golangci-lint run ./...

runn: ## Run the runn end-to-end suite (needs docker and runn)
	tests/runn/run.sh

upgrade: ## Compare the working tree with the latest release (needs the git tags, and docker for some checks)
	tests/upgrade/run.sh

upgrade-kubernetes: ## Roll the latest release over to the working tree and back in a k3d cluster (needs docker, k3d and kubectl)
	tests/upgrade/kubernetes.sh

upgrade-webmcp: ## Run the browser extension and the gateway of the latest release and the working tree together
	tests/upgrade/webmcp.sh

proto: ## Generate Go code from proto/ (pkg/proto)
	buf generate

proto-lint: ## Lint proto/
	buf lint

PROTO_AGAINST ?= origin/main
proto-breaking: ## Check proto/ for breaking changes against $(PROTO_AGAINST)
	buf breaking --against '.git#ref=$(PROTO_AGAINST)'

ENVFILE = .env

ifneq ("$(wildcard $(ENVFILE))","")
	include $(ENVFILE)
	export
endif

serve:
	@go run main.go gateway -c config-test.yaml
