# Chat example tests

Run the commands below from the root of `seagull_example`. A full check requires the neighboring `seagull-rpc` and `seagull-rpc-ts` checkouts, Go, Node.js, npm, Make, and the Wails system dependencies. The Go harnesses create their own test data and temporary directories. Use only disposable keys, passwords, and databases.

```sh
make test
make test-race
node --test test/pwa-cluster.mjs
node --test test/pwa-retry.mjs
```

The PWA build also runs the outbox tests with `npm test`. The browser retry test drops incoming frames from one WS client, waits for another client to receive the committed message, disconnects the sender, and verifies a manual retry after the sender signs back in.

The Make targets generate APIs and build both frontends before the Go tests run. The browser test needs Chrome and `playwright-core` from the neighboring SDK checkout. It copies source files to `/tmp`, creates its own test key, installs dependencies, and builds the PWA, server, and nodes in that directory. The copy excludes private keys, `.env`, `node_modules`, and existing build artifacts. The test removes the temporary copy when it finishes. [Distribution tests and stress parameters](../README.md#distribution-tests)

## Test identity

Integration harnesses that start the server without a signer generate a temporary key and expose `/identity` for lab clients. The normal `cmd/server` loads the deployment key and leaves `/identity` disabled. The PWA and Wails verify the server using the key embedded in their builds. `GET /health` returns 204 for a working HTTP handler. RPC, database, and node availability require their own checks.

`test/bench-deployment.mjs` creates separate temporary trees, a fresh test identity, and matching frontend assets for the versions it compares. It rebuilds the PWA with the test public key and uses an independent private key for the test deployment.

## Compatibility and measurement

`test/versions.mjs` compares the current tree with the two historical trees G1 and G2 supplied on the command line, using temporary Go overlays. These names refer to the generations supported by the harness. The results apply to the versions tested.

`test/integration/sqlite_upgrade_test.go` checks data migration between local server binaries using a temporary database. `test/integration/worker_crash_test.go` tests the loss of a worker after a write. `test/integration/browser_delivery_test.go` measures delivery in Chrome when `SEAGULL_BROWSER_ROUNDS` is set. It builds one worker with a temporary server identity and opens a real loopback page in Chrome. The browser receives the public pin directly from the harness. This test exercises the normal pinned gateway without a key discovery endpoint. [Compatibility and load tests](../README.md#compatibility-and-load-tests) · [VPS lab](vpslab/README.md)

## Node process and transports

`test/bench-transports.sh` creates a separate chat checkout under `/tmp`, creates a test key pair, refreshes the generated code, and builds the test process and node against the same public key. The gateway, credential issuer, and node share that identity. The test clients trust the key from this build. The copy excludes the working `.seagull` directory, `.env`, `node_modules`, and built binaries. The script removes the temporary directory afterward.

Run this command to check one client and one node over WS, WebRTC, and QUIC.

```sh
GOMAXPROCS=4 bash test/bench-transports.sh "$(mktemp -d /tmp/seagull-transport-results.XXXXXXXX)" smoke
```

Each scenario runs one operation with `-benchtime=1x` to check that it works. Results stay in the specified directory. The full benchmark series uses a separate Linux network namespace. Go and npm can fetch dependencies through their usual caches.
