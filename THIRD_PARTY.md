# Third-party components

Seagull Chat is available under the [Apache License 2.0](LICENSE). Dependencies retain their own licenses.

- [go.mod](go.mod) lists versions of the Go modules, including Wails, modernc.org/sqlite and lib/pq. Inspect linked modules with `go version -m bin/seagull-server` or `go version -m bin/seagull-desktop`.
- [clients/package-lock.json](clients/package-lock.json) pins the frontend dependencies, including Vue and Vuetify. Vite writes `THIRD_PARTY_NOTICES.md` into each web build. Keep those notices with the distributed files.
- See the additional notices for [Seagull RPC](https://github.com/v-grabko1999/seagull-rpc/blob/main/THIRD_PARTY.md) and the [TypeScript SDK](https://github.com/v-grabko1999/seagull-rpc-ts/blob/main/THIRD_PARTY.md). Review the actual binaries and web assets for each distribution.
