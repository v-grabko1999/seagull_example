PWA := clients/apps/pwa
WAILS := clients/apps/wails/frontend

.PHONY: bindings build generate sql server headless desktop pwa-ui desktop-ui test test-race

.NOTPARALLEL: build server test test-race

build: server desktop

sql:
	cd internal/storages/db_sql && go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1 generate

generate:
	go tool seagull generate

clients/node_modules/.seagull-ci: clients/package-lock.json clients/package.json clients/shared/package.json $(PWA)/package.json $(WAILS)/package.json
	npm --prefix clients ci --strict-peer-deps --no-audit --no-fund
	touch $@

pwa-ui: clients/node_modules/.seagull-ci
	npm --prefix clients run build -w apps/pwa

bindings: generate
	cd clients/apps/wails && go run github.com/wailsapp/wails/v3/cmd/wails3@$$(go list -m -f '{{.Version}}' github.com/wailsapp/wails/v3) generate bindings -ts -i .

desktop-ui: bindings clients/node_modules/.seagull-ci
	npm --prefix clients run build -w apps/wails/frontend

server: generate pwa-ui
	GOFLAGS="$$GOFLAGS -tags=pwa" go tool seagull build

headless: generate
	go tool seagull build

desktop: desktop-ui
	go build -o bin/seagull-desktop ./cmd/wails

test: generate pwa-ui desktop-ui
	go test -count=1 ./...

test-race: generate pwa-ui desktop-ui
	go test -race -count=1 ./...

# Run the same checks as CI from a checkout with its sibling modules.
.PHONY: verify
verify: build
	go tool seagull check
	go mod tidy -diff
	go vet ./...
	go test -count=1 ./...
	go test -race -count=1 ./...
	go test -count=1 -tags=pwa ./cmd/server
	go test -count=1 -tags=wails ./cmd/wails ./clients/apps/wails/...
	SEAGULL_TEST_DEV_BROWSER=1 go test -count=1 -run '^TestDeveloperTraceOutbox$$' ./test/integration
	node --test --test-concurrency=1 test/pwa-cluster.mjs test/pwa-retry.mjs
	SEAGULL_BROWSER_ROUNDS=1 go test -count=1 -run '^TestBrowserChatDelivery$$' -timeout=8m ./test/integration
