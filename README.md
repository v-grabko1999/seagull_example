# Seagull Example

Run the chat as a Go monolith or move chat and video services to workers. Both deployments use the same client calls. The browser uses the TypeScript client in a progressive web app (PWA). The Wails 3.2.0 desktop app runs its workflows in Go and displays the results in Vue. A JavaScript command-line client exports the chat history.

## Getting started

The chat builds against the Go framework and TypeScript SDK in sibling directories. Start in an empty directory and clone `main` from all three projects.

```sh
git clone --branch main https://github.com/v-grabko1999/seagull-rpc.git
git clone --branch main https://github.com/v-grabko1999/seagull-rpc-ts.git
git clone --branch main https://github.com/v-grabko1999/seagull_example.git
cd seagull_example
```

The Go module uses local `replace` directives for both sibling repositories. The PWA imports TypeScript from `seagull-rpc-ts` through its Vite and TypeScript configuration. `cmd/rpcgen` registers the TypeScript and JavaScript generators. Run `go tool rpcgen -languages` to list the registered generators. [Go module file](go.mod) · [Vite configuration](clients/apps/pwa/vite.config.ts) · [TypeScript configuration](clients/apps/pwa/tsconfig.json) · [Generator configuration](seagull/rpcgen.json)

To edit all three modules together, initialize a local workspace in `seagull_example` if it has no `go.work`. This lets gopls analyze the three modules together. [gopls workspace documentation](https://go.dev/gopls/workspace)

```sh
go work init . ../seagull-rpc ../seagull-rpc-ts
go env GOWORK
```

Keep `go.work` and `go.work.sum` local. To test with the `replace` directives in `go.mod` alone, run `GOWORK=off make test`.

Install the Go version specified in `go.mod` or newer, a C compiler for SQLite, a Node.js version in the `engines` range in `clients/apps/pwa/package.json`, npm, and Make. The desktop app also requires the Wails 3 system libraries. For a browser-only build, use `make server` in place of `make build` below and start just the server.

In a fresh checkout, run `go tool seagull key init` in the application directory before the first build. It creates `.seagull/rpc.key` and `seagull/server.pub` when both files are absent. For an existing server, keep the active pair or restore it from backup. `key reset` starts a separate trust history and requires a client rebuild.

```sh
make -C ../seagull-rpc-ts sdk
go tool seagull key init
make build
./bin/seagull-server
# In another terminal
./bin/seagull-desktop
```

Open the PWA and register two users in separate clients. Use the **To** list to choose a recipient or send to everyone in the public room. **Refresh list** updates the list of sessions. [Open the PWA](http://127.0.0.1:8787/)

| Command | What it does |
| --- | --- |
| `make server` | Generates the API, bundles the PWA, and builds the server and all node profiles |
| `make headless` | Builds the server without the PWA and builds all nodes from the application source using Go |
| `make pwa-ui` | Builds the PWA from the existing API without running Go. After contract changes, refresh the API with `make generate` |
| `make sql` | Runs sqlc separately after changes to SQL in `internal/storages/db_sql` |
| `go tool seagull build` | Generates RPC code and builds the server without the PWA and all nodes |
| `make bindings` | Generates Wails bindings from local Go methods in `clients/apps/wails/frontend/bindings/` |
| `make desktop` | Builds the desktop frontend and Wails binary |
| `make test` | Builds both frontends and runs Go tests |
| `make test-race` | Runs Go tests with the race detector |
| `go tool seagull generate` | Updates Go, TypeScript, and JavaScript RPC code |

To add a service, run `go tool seagull service Notes --clients pwa,wails` and `go tool seagull contract Notes Echo --public`. Pass dependencies to Go constructors. The server calls `api.NewApplication`, registers services through `app.Register`, and sets up `app.ServeNodes`. A build without the `pwa` tag uses a `ui()` that returns `nil`, so `/` returns HTTP 404 even when frontend files remain from a previous build. `GET /health` also returns 204 in headless mode and verifies that the HTTP handler responds. RPC, SQLite, and node availability require separate checks. [Server implementation](internal/server/server.go)

Run `npm --prefix clients ci --strict-peer-deps` to install dependencies for both frontends from `clients/package-lock.json`. Make handles this during a normal build. Shared components and styles live in `clients/shared/src`, and images and public data go in `clients/shared/assets` and `clients/shared/data`. Application source lives under `clients/apps/`.

After changing an RPC contract, `make generate` updates the typed Go client for Wails. To add a window action, add a method to the local bridge and run `make bindings`. Wails generates the bindings and models from Go. Import them into the WebView from `frontend/bindings/`. Run `make desktop` to verify the complete desktop build. [Go bridge](clients/apps/wails/bridge.go) · [WebView imports](clients/apps/wails/frontend/src/bridge.ts)

The desktop chat window stores its state in Go. `Bridge.Restore` returns a snapshot on entry, and `workspace` events carry subsequent updates. Go merges history and live messages, removes duplicates, and prepares the recipient and bookmark lists. If the server confirms a bookmark change and the list cannot be read, the window keeps the previous entries and offers to refresh them. **Refresh** only reads the list. [Window state](clients/apps/wails/workspace.go)

Vue manages drafts, scrolling, and playback in `<video>`. The Go service opens and cancels the video stream and counts received bytes. [Desktop video service](clients/apps/wails/video.go)

## Local diagnostics and export

Telemetry is disabled by default. Run `./bin/seagull-server -dev` to collect it locally and open the panel on `127.0.0.1:6060`. Set `-dev-port 6061` to choose a port or `-dev-port 0` to request a free port. The panel shows traces, logs, and session status. Session references in the panel are opaque.

Use `-telemetry=local` to collect local data without opening the panel. The application can call `runtime.StartAdmin(port)` later and check the returned error. `runtime.StopAdmin(ctx)` closes the panel while collection continues. For external OTLP/HTTP, use `-telemetry=otlp -otlp-endpoint http://127.0.0.1:4318`. `-dev` requires local mode. OTLP requires an endpoint. Nodes can export to the same receiver using `-telemetry`, `-otlp-endpoint`, and `-dev-sample`. The developer panel runs on the server.

Diagnostics include only explicitly allowed fields. Supply application log attributes explicitly and keep usernames, passwords, tickets, message text, and other private data out of them. After a successful sign-in, the server associates a stable random profile ID with the session and clears it on sign-out. The client response keeps the password, ticket, and profile ID separate from the session identifier.

## Server key and rotation

The PWA bundles `seagull/server.pub` at build time. Wails embeds the same public key in the Go binary. The command-line exporter reads `seagull/server.pub` from the local application tree at startup. Clients verify the handshake signature against an already trusted key. Keep the server's `.seagull/rpc.key` private.

For planned rotation, stop the server and run `go tool seagull key rotate` at the project root with the active matching key pair. The command adds a signed transition to the trust history and updates the public key. Once the updated server is running, compatible clients can verify the transition from the key they already trust. The PWA keeps verified transitions in IndexedDB, and Wails uses `rotation.FileStore`. With no IndexedDB, the Node.js exporter keeps transitions for the lifetime of its process. New client builds include the updated public key.

For an independent copy or emergency recovery without the active private key, use `go tool seagull key reset` to start a new trust history. Rebuild the server, PWA, and Wails, then supply the new public key to the exporter. Clients with the previous trust history will reject the new identity until they receive it through a trusted channel. Use a separate test pair to try the example.

`GET /identity` is available only in synthetic tests when the lab server starts without a supplied signer. The normal `cmd/server` loads a signer and leaves the route disabled. [Seagull protocol and key management](https://github.com/v-grabko1999/seagull-rpc/blob/main/docs/protocol.md)

## Message compression

In the bundled configuration, `compression` controls client traffic and defaults to `zstd` without a dictionary. `node_compression` controls traffic between the gateway and nodes and defaults to `off`. Configure the two sections separately and rerun `make build`. [Bundled chat configuration](seagull/config/chat.json)

| Option | Section contents |
| --- | --- |
| Zstandard without a dictionary | `{"mode":"zstd"}` |
| Zstandard with the [trained dictionary](seagull/config/chat.dict) | `{"mode":"zstd-dict","dictionary":"chat.dict"}` |
| Compression disabled | `{"mode":"off"}` |

The gateway shares these settings with clients and nodes when they connect. Browser and Go clients fetch the dictionary in the background. Each connection encrypts data individually in every mode. [Reproduce benchmarks and inspect compression counters](test/vpslab/README.md) · [Node compression comparison for chat fan-out and history](test/vpslab/results/2026-12-30-node-defaults/README.md)

## Service construction

Each service root has a corresponding method on `*service.Factory`. The server passes `service.WithDatabase("", path)` to set the path in the factory created by `service.NewFactory("")`. The generated node entry point calls `service.NewFactory(profile)` with the node profile name. Only the server, which uses an empty name, can run migrations. Each process opens its own connection pool once. `open` creates `users.New(db)` and `messages` lazily creates `room.New(f.db)`. [Chat factory](internal/service/factory.go)

```go
// Import seagull from "github.com/v-grabko1999/seagull-rpc".
func (f *Factory) Chat(ctx context.Context, telemetry seagull.Telemetry, logger seagull.Logger) (*Chat, error) {
    if err := f.open(ctx); err != nil {
        return nil, err
    }
    return NewChat(f.messages(), NewAuth(f.users), f.users, telemetry, logger), nil
}
```

The generator supplies the `seagull.Telemetry` and `seagull.Logger` arguments to the factory. `NewChat` stores them in the `telemetry` and `logger` fields. In tests, obtain these dependencies with `seagull.ServiceTelemetry(ctx, "Chat")` and `seagull.ServiceLogger(ctx, "Chat")`. Both skip recording when no provider is configured.

`Chat.Send` creates the `room.Add` span. It records an error or counts a newly created message. For deferred delivery, `telemetry.Capture(r.Context)` returns the parent context of the sampled trace or `nil`. Calling `origin(ctx)` attaches it to the delivery context without retaining the entire request. Keep passwords, tickets, and message bodies out of logs and trace attributes.

The `room`, `users`, and `bookmarks` modules define the interfaces they need. `db_sql` implements those interfaces. `video` works without a store of its own. `identity` issues and consumes single-use codes. The session service associates permissions with the RPC session, and the HTTP handler manages cookies, the Origin, and headers. `Factory.Close` stops permission maintenance and closes the pool. [Room](internal/modules/room) · [Users](internal/modules/users) · [Bookmarks](internal/modules/bookmarks) · [SQL storage](internal/storages/db_sql) · [Video](internal/modules/video) · [Identity](internal/modules/identity) · [Session service](internal/service/sessions.go) · [HTTP handler](internal/server/device.go)

The configuration loader embeds `seagull/config/` into the build. By default, the server and nodes read `database.path` from `chat.json`. Each process can override it with `-db`. To use INI, replace that file with `chat.ini`, put `path` under `[database]`, and update the filename passed to `seagull.Load[settings]`. Rebuild after editing embedded settings. Use an absolute path if the processes use different working directories. Keep private keys and credentials outside the embedded directory. [Loader](seagull/config.go) · [Chat configuration](seagull/config/chat.json) · [Configuration reference](https://github.com/v-grabko1999/seagull-rpc/blob/main/config/README.md)

## Monolith and nodes

[Architecture](https://github.com/v-grabko1999/seagull-rpc/blob/main/docs/architecture.md) · [Configuration and migration](https://github.com/v-grabko1999/seagull-rpc/blob/main/docs/distribution.md) · [Test results](https://github.com/v-grabko1999/seagull-rpc/blob/main/docs/refactoring.md) · [Benchmarks](https://github.com/v-grabko1999/seagull-rpc/blob/main/docs/benchmarks-architecture/README.md)

In the service package, `Chat` and `Video` embed a shared `AV` marker and one distinct marker each. Three declarations in `nodes.go` produce three node binaries. The example below shows the fields that determine which services each binary contains. [Chat service](internal/service/services.go) · [Video service](internal/service/video.go) · [Node declarations](internal/service/nodes.go)

```go
type ChatNode struct{}
type VideoNode struct{}
type AV struct{}

var (
    _ = rpc.NewNode[ChatNode]("chat")
    _ = rpc.NewNode[VideoNode]("video")
    _ = rpc.NewNode[AV]("chat-video")
)

type Chat struct {
    ChatNode
    AV
    // Chat fields
}

type Video struct {
    VideoNode
    AV
    // Video fields
}
```

For a monolith, remove `internal/service/nodes.go` or rename it with a `.go.off` suffix, then run `make server` again. The marker types and fields can stay. `rpcgen.json` contains the paths and client service definitions. Drop the obsolete `nodes` option from it when migrating. [Generator configuration](seagull/rpcgen.json)

Start either server with `./bin/seagull-server`. The monolith uses a regular registry without a node route or node keys. A server with node profiles can handle all requests locally while no workers are available.

| Profile | Binary | Service roots | Dependencies in the process |
| --- | --- | --- | --- |
| `chat` | `bin/seagull-node-chat` | Chat | Auth, Users, Room, Storage |
| `video` | `bin/seagull-node-video` | Video | Auth, Users, Player, Storage |
| `chat-video` | `bin/seagull-node-chat-video` | Chat, Video | Shared Users and SQLite pool, two local Auth instances, Room, and Player |

The server owns Accounts and Bookmarks. `Auth.Check` stays a private Go call inside the selected worker process. `serverOnly` has no reverse RPCs for the default profiles. A separate map-backed Room example shows how to embed `rpc.ServerOnly` and substitute `RemoteRoom`. [Dependency report](internal/generated/dependencies.json) · [Map-backed Room example](https://github.com/v-grabko1999/seagull-rpc/blob/main/rpcgen/integration/testdata/app/service/factory.go)

### One SQLite file

Start all processes on one host and give them the same absolute database path. Start the server first. In the first terminal, run the following commands.

```sh
make server
./bin/seagull-server -db "$PWD/seagull.db"
```

In another terminal, from the same directory, issue each credential once and start the Chat node. The server can already serve connected chat windows.

```sh
./bin/seagull-server issue-node -id chat-one -profile chat -out chat-one.node.json
./bin/seagull-server issue-node -id av-one -profile chat-video -out av-one.node.json
./bin/seagull-node-chat -config chat-one.node.json \
    -server http://127.0.0.1:8787 -db "$PWD/seagull.db" -capacity 8
```

In a third terminal, start the combined node.

```sh
./bin/seagull-node-chat-video -config av-one.node.json \
    -server http://127.0.0.1:8787 -db "$PWD/seagull.db"
```

For another Chat instance, issue a different ID and credential file. To restart the same instance, reuse its file. When all nodes stop, execution falls back to the server. The server owns the issuer's `.seagull` directory. Each `*.node.json` credential contains a secret. Give each node only its own credential.

Storage migrations run on the server. Nodes open the existing file in `mode=rw` and require schema version 5. Each process uses its own single-connection pool with WAL, foreign keys, and `busy_timeout=5000`. All processes must be able to see the same database file and its WAL files. An SQLite `:memory:` database is local to its process. [Storage gateway](internal/storages/db_sql/gateway.go)

### Message recovery

1. Before choosing a worker, the server checks access to the method and runs `Member.BeforeRoute`. Guests never consume node capacity. Chat and Video receive only the name and a short grant identifier. The password, sign-in ticket, and full session stay on the server.
2. `Chat.Send` runs `Auth.Check` against the local Users module and checks the grant again inside `BEGIN IMMEDIATE`. The author and `OperationID` form a unique key. A retry with the same text returns the previous message. Different text with the same key returns 409. If storage cannot begin the write after waiting, the client receives 503.
3. The transaction saves the message and receipt together. After commit, the server reads new IDs and delivers `Inbox.Receive` to authenticated clients. A successful RPC wakes the dispatcher for low-latency delivery. It also polls the log every 100 ms to catch messages whose RPC response was lost. [Event dispatcher](internal/service/events.go)
4. If a node disappears after receiving the request, a 502 can also mean that the change committed. Check the history or retry with the same ID and text. The server leaves retrying an ambiguous operation to the client.
5. After a restart, clients sign in again and reload the history. Export and chat history show the latest 100 messages. Older rows stay in SQLite. Signing out revokes the relevant ticket and grants. If cleanup cannot remove a disconnected session, its grant expires within four seconds unless renewed. Committed messages survive.

The PWA and Wails keep the ID of an unconfirmed public-room message in memory during reconnection. After signing in again, manually sending the same text as the same user reuses that ID. After acknowledgment, sign-out, a user change, or sending different text, the next operation has a new ID. Closing the app discards pending state. The PWA shows the sign-in form after a disconnect, so the user may need to enter the text again. The same retry guarantee applies only to public-room messages.

### Distribution tests

```sh
make build
go test -count=1 ./...
go test -race -count=1 ./...
go vet ./...
node --test test/pwa-cluster.mjs
SEAGULL_STRESS=10m SEAGULL_SEED=482 go test -v -count=1 -timeout=20m \
    -run '^TestClusterStress$' ./test/integration
SEAGULL_STRESS=20m SEAGULL_SEED=424242 go test -race -v -count=1 -timeout=40m \
    -run '^TestClusterStress$' ./test/integration
```

The browser test requires Chrome and `playwright-core` from `seagull-rpc-ts`. It creates an isolated copy under `/tmp`, generates a test identity, and builds the PWA and binaries there. The database, authority, and node credentials also stay in the temporary directory. The stress test compares acknowledgments with events received by a continuously connected subscriber, checks receipts, checks for goroutine leaks, and runs `PRAGMA integrity_check`. Separate benchmark commands cover three generations and Linux build and startup. [Test guide](test/README.md) · [Three generations](test/bench-matched.sh) · [Linux build and startup](test/bench-deployment.mjs)

## Compatibility and load tests

After `make build`, run `go test -count=1 ./...` and `node --test test/pwa-cluster.mjs`. The crash test waits for QUIC, then terminates a separate node process after the SQLite write and before the response. The test uses an isolated database and temporary credentials. [Worker crash test](test/integration/worker_crash_test.go)

### Database upgrades and client compatibility

The SQLite upgrade test creates a temporary database. To test an upgrade across protocol versions, specify the absolute path to a trusted previous application checkout with its dependencies. [SQLite upgrade test](test/integration/sqlite_upgrade_test.go)

```sh
SEAGULL_PREVIOUS_PROJECT=/path/to/checkout/seagull_example \
  go test -race -run '^TestSQLiteUpgrade$' -count=2 ./test/integration
```

The test builds the previous server and a client that creates a profile, post, and bookmark using the same previous Go module. The current application then opens that database. The test checks the ticket, password, history, retry with the same `OperationID`, rejection of conflicting content, a new write, and `PRAGMA integrity_check`. [Test data client](test/testdata/upgrade/main.go)

If both builds speak the same protocol, set `SEAGULL_PREVIOUS_SERVER=/path/to/binary` instead of a directory. With neither variable set, the test verifies that the current server can reopen its own database.

Without arguments, the client compatibility script runs Go and TypeScript against the current application. For a compatibility matrix, pass all compatible snapshots explicitly. Each root must contain `seagull-rpc`, `seagull-rpc-ts`, and `seagull_example` side by side. Install the dependencies in each `seagull-rpc-ts` tree from its lockfile. The test shares a compiler among matching lockfiles and adds test adapters through temporary Go overlays. [Client compatibility script](test/versions.mjs)

```sh
node test/versions.mjs
node test/versions.mjs "$HISTORY/g1" "$HISTORY/g2" "$HISTORY/g3"
```

A protocol change requires updating the server, nodes, and clients together. Database compatibility has its own test.

From the example root, run the transport smoke test to check a separate node over WS, WebRTC, and QUIC. It creates a temporary identity, generates code, and builds the test and node under `/tmp` with their own key pair.

```sh
GOMAXPROCS=4 bash test/bench-transports.sh "$(mktemp -d /tmp/seagull-transport-results.XXXXXXXX)" smoke
```

Each transport runs one client, one node, and one operation. This checks basic operation. For one publication, `delivery` measures the time until the final recipient, including the sender. `recipient` measures each delivery to another participant, so a single-client run has no recipient quantiles. [Transport test guide](test/README.md)

The library defaults to 64 event slots per session. The chat uses `rpc.NewSessions(512)` to handle bursts. The server sends a single event immediately and groups queued events in batches of up to eight. Client handlers run sequentially. Queue overflow, an error, or failure to acknowledge the full batch within four seconds ends the session. Update the server, nodes, PWA, and Wails together for this chat version. Signing back in reloads the available history.

For the same scenario in one process, run `BenchmarkChatSendParallel`. Each publication goes through the chosen transport and SQLite, and every connected client checks the event. [Benchmark scenario and delivery time](https://github.com/v-grabko1999/seagull-rpc/blob/main/docs/benchmarks-architecture/README.md) · [Test results](https://github.com/v-grabko1999/seagull-rpc/blob/main/docs/refactoring.md)

To compare response times under the same load, set `SEAGULL_BENCH_RATE=60` for 60 scheduled publications per second across all senders. `SEAGULL_BENCH_INFLIGHT` continues to limit concurrent publications. `lag-p95-ns` measures how late calls start, and `scheduled-p95-ns` measures from the scheduled start to the author's response. With a zero or unset rate, an available worker starts the next publication immediately.

The benchmark defaults to `SEAGULL_BENCH_TRANSPORT=ws` for comparison with earlier runs. It also accepts `webrtc` and `quic`. To test browser transport with a native node, set `SEAGULL_BENCH_TRANSPORT=webrtc SEAGULL_BENCH_NODE_TRANSPORT=quic`. The benchmark waits for migration on both connections and checks sessions and switch numbers after the run. Go clients generate load. `test/pwa-cluster.mjs` tests the browser DataChannel separately.

To compare WebSocket and WebRTC in Chrome on Linux, build the sibling SDK and generate the clients, then run this command from the application root. The test builds a disposable worker under `/tmp` and gives the gateway and browser the same temporary identity.

```sh
SEAGULL_BROWSER_ROUNDS=10 GOMAXPROCS=8 go test -v -count=1 -timeout=20m \
  -run '^TestBrowserChatDelivery$' ./test/integration
```

The harness starts a separate Chat node over QUIC. The Chrome script calls the generated TypeScript API from eight sessions on one page. It measures RPC and event delivery to all recipients without Vue rendering. WebRTC requires a browser network interface that ICE can use. [Browser delivery test](test/integration/browser_delivery_test.go) · [Chrome script](test/bench-browser.mjs) · [Isolation and measurement conditions](https://github.com/v-grabko1999/seagull-rpc/blob/main/docs/benchmarks-architecture/README.md)

On Linux with user network namespaces and `iproute2`, run `bash test/bench-transports.sh "$(mktemp -d)"` for the full transport comparison. The script uses loopback and separate SQLite databases. [Transport benchmark](https://github.com/v-grabko1999/seagull-rpc/blob/main/docs/benchmarks-transports.md)

The before-and-after results report the contributions of transport optimization and event batching separately. [WebRTC and QUIC optimization results](https://github.com/v-grabko1999/seagull-rpc/blob/main/docs/benchmarks-transports/optimized/README.md)

## Testing video streams

Sign in to the PWA or Wails and choose **Video player** in the chat header. **Coastline** opens above the messages. It is a silent, 24-second sample video with a frame counter. Your browser or WebView must support MediaSource and H.264. Pausing stops playback while the stream continues to receive data. The close button ends the stream. Opening it again starts a separate stream from the beginning.

To test, open the player in two clients a few seconds apart. Send a message and export the history in the PWA while the video is playing. Close the video on one device and check that the other device keeps playing. The KiB counter shows the amount of video data received. The timecode in the frame shows playback position.

`Video.Play` requires `Member` and runs on the server or a compatible Video node. It checks access before sending each chunk. The client opens a duplex stream, closes its write side immediately, and reads bytes in the other direction. The video module sends the header and two seconds from the embedded MP4 up front, then one fragment per second. The final result includes a byte count for verifying completeness. The file is available only through RPC. The PWA opens the stream using the generated TypeScript client. In Wails, Go handles RPC and verifies the result, and the window requests one chunk at a time for the decoder. [Video RPC](internal/service/video.go) · [Video module](internal/modules/video/video.go) · [Wails video service](clients/apps/wails/video.go)

## Transport migration

The PWA, Wails, and nodes start over WebSocket. The server initiates a transport change after authentication. The TypeScript PWA advertises WebRTC when `RTCPeerConnection` is available. The native Go Wails client and generated node advertise QUIC via ICE. The console client stays on WebSocket when WebRTC is unavailable. If migration fails, subsequent RPCs can continue over the working WebSocket.

`/rpc` and `/nodes` authenticate independently. A node and all its services use one logical session. During migration, the old transport finishes outstanding calls or drains until their deadline. To diagnose a node, use `-transport ws` or `-transport webrtc`. The node status shows the active transport and switch number. [Node status and transport changes](https://github.com/v-grabko1999/seagull-rpc/blob/main/docs/distribution.md#how-the-channel-migrates)

## Saved sign-in

The PWA and Wails automatically restore access for up to 30 days after sign-in, including after the server restarts with the same SQLite file. To test this, open one profile in two clients, close one client, and reopen it. **Sign out** revokes the current device's ticket for all tabs that share it. After confirmation, **Sign out on all devices** revokes all tickets for that user and disconnects their other sessions.

The Users module passes the ticket hash, owner, and expiry to storage. The PWA keeps the ticket in an `HttpOnly` cookie with `SameSite=Strict` for `/auth/`, and sets `Secure` for HTTPS. Wails stores the ticket in `seagull-chat/<address-hash>.ticket` under the user's configuration directory, with mode `0600` on Unix. The file contains the secret in plaintext. The window receives only the application state. The transcript exporter requires a fresh sign-in each time. [Ticket handling](internal/modules/users/logins.go) · [Ticket storage](internal/storages/db_sql/logins.go)

## Client APIs

`clients.json` sets the API surface. To replace the list for one method, run `go tool seagull clients Notes.Echo --clients pwa`. Use `inherit` to restore the service rule or `none` to omit the method from client generation. After editing the configuration manually, run `go tool seagull generate`. [Client configuration](seagull/clients.json)

| Client | Generated API | Where client-side contract logic runs |
| --- | --- | --- |
| [Wails](clients/apps/wails) | Chat, profile, direct messages, Video.Play, Bookmarks | Locally in Go |
| [PWA](clients/apps/pwa) | Chat, profile, direct messages, Video.Play, Chat.Export | In the virtual client on the server |
| [Transcript](clients/apps/transcript/src/main.mjs) | Accounts.Login and Chat.Export | In the virtual client on the server |

A fourth set of generated wrappers, `testkit`, serves the test client. Integration tests, the transcript client, and benchmarks run independently of Wails' private client. To add a client, run `go tool seagull client bot --lang go`, set `go tool seagull clients Chat --clients pwa,wails,testkit,bot`, and regenerate the API. Method-specific rules take priority. `go tool seagull client bot --remove` removes the client from the rules. Handwritten files survive regeneration. [Test client](test/testkit) · [Integration tests](test/integration) · [Benchmarks](test/benchmarks)

The table describes generated wrappers. Custom clients can call any method their permissions allow. The server checks the session through `Member` and filters bookmarks by owner.

### Wails window

The Go client calls RPCs, assigns operation IDs, and checks acknowledgments. The window model merges history, responses, and received events into a single list, removes duplicates, ignores events from the previous session, and determines which actions are available. The bridge exposes window actions and sends a full snapshot in a `workspace` event. A new RPC becomes available in the UI when the bridge exposes it. [Go client](clients/apps/wails/internal/client/chat.go) · [Window model](clients/apps/wails/workspace.go) · [Bridge](clients/apps/wails/bridge.go)

After sign-in, save a public-room message and open **Saved**. The bookmark module reads the text and author from server history. Repeating the action leaves a single bookmark. Bookmarks belong to the profile, survive restarts, and are available for public-room messages. [Bookmark module](internal/modules/bookmarks/bookmarks.go)

### Separate frontends

Wails and the PWA use separate Vue builds with Vuetify 4, Pinia, and Vue Router. Start with `src/router/index.ts`, then look in `pages` for screens, `layouts` for the app shell, `components` for page elements, and `stores` for state. `composables/useThemeSwitch.ts` handles theme switching. In Wails, `/saved` and `/room` share the same navigation. In the PWA, the room's download button opens an export stream. The Wails `frontend/src/bridge.ts` imports `Bridge` and `Workspace` from Wails bindings in `frontend/bindings/`. Seagull generates the Wails API in `internal/generated/clients/wails` and the PWA TypeScript API in `clients/apps/pwa/src/generated`. [Wails frontend](clients/apps/wails/frontend/src) · [PWA frontend](clients/apps/pwa/src)

### Streaming export

`Chat.Export` uses a bidirectional stream. The client closes its write side. The server streams a snapshot of the public room as JSONL and returns the number of records in the final response. Each record contains only the time, author, and text.

If you already have a profile, run the JavaScript client on Node.js 24 from Bash. It uses the generated library directly and requires no npm install.

```bash
read -rsp 'Password ' password
printf '%s\n' "$password" | node clients/apps/transcript/src/main.mjs Marta > chat.jsonl
unset password
```

The exporter reads from the shared message store. If the stream disconnects, start a new export and check its final result. [Message storage](internal/storages/db_sql/room.go)

## Middleware in Chat.Send

The [request contract](contracts/chat.go#L123) embeds three components. The generated client prepares and validates the text, checks the operation ID and reads the signed-in name from the session. Wails runs those Go steps locally. The TypeScript client calls `VirtualChat.Send` so the gateway can run the same steps with a read-only session before dispatching `Chat.Send`.

At the gateway, [`Member.BeforeRoute`](contracts/chat.go#L81) checks the room grant before a worker is selected. Then `SendRequest.BeforeRoute` receives a `DeliveryObserver` implemented by the chat service and records the operation ID for tracing. On the selected executor, the server runs the contract checks again. [`Chat.Send`](internal/service/services.go#L58) compares the caller with the name supplied by `Auth.Middleware` before writing.

To follow this in a local checkout, run `go tool seagull generate` and open `PrepareChatSend` in `internal/generated/steps/prepare_gen.go`, then look for `"Chat.Send"` in `internal/generated/server/services_gen.go`. The [framework middleware guide](https://github.com/v-grabko1999/seagull-rpc/blob/main/README.md#middleware) shows how to add a check to another service.

## How a message travels

1. The contract defines request fields, normalization, and validation. Guests can register and sign in. `Accounts.Login` checks the credentials and waits for the session write to be confirmed. [Chat contract](contracts/chat.go) · [Accounts service](internal/service/accounts.go)
2. The [browser store](clients/apps/pwa/src/stores/chat.ts#L161) or [Wails client](clients/apps/wails/internal/client/chat.go#L92) submits the text and operation ID. [Middleware](#middleware-in-chatsend) checks the request on its way to the service.
3. `Room` checks the message and passes the operation to `room.Store`. The SQLite implementation checks the grant and receipt in a single transaction. After commit, `Inbox.Receive` delivers public-room events in ID order. Each recipient has a separate queue. The response and event can arrive in either order. [Room module](internal/modules/room/room.go) · [SQLite implementation](internal/storages/db_sql/room.go)
4. `Direct.Message` carries the text in the request. With WS, QUIC, or a mixed pair, the server proxies the call. Two sessions with active WebRTC first try a direct route. If they cannot establish it, the server proxies through each side's active transport. Delivery is attempted once after the call starts.

Only the participants see direct messages in the chat UI. **The server is trusted.** It sees the text when proxying a call and when preparing a PWA request through the virtual client, including when the message travels over a direct WebRTC connection. The server is inside the confidentiality boundary.

## Demo scope

The example uses one public server with local nodes. SQLite stores messages, receipts, profiles, hashes of tickets and passwords, and bookmarks. Messages kept only in memory by a previous version cannot be recovered from the database file. Sessions and the delivery cursor live in the server process. The demo does not implement automatic log cleanup, a second active server, or guaranteed replay after reconnection. Room history contains public messages only.

The PWA can open its cached shell while offline. Signing in and sending messages require connectivity. Use HTTPS with server verification outside a trusted local machine. Use test passwords for the demo.

The demo determines whether to enforce an HTTPS `Origin` and set the cookie's `Secure` flag from TLS on the Go server's own HTTP connection. If a reverse proxy terminates TLS and forwards plain HTTP to Go, the server rejects the browser's HTTPS Origin. The default launch opens a plain HTTP listener. Configure TLS on the server and verify the deployment to use HTTPS. `X-Forwarded-*` headers do not change scheme detection.

## License

Seagull Example's own materials are distributed under the Apache License 2.0. [License](LICENSE) · [Attribution](NOTICE) · [Third-party notices](THIRD_PARTY.md)
