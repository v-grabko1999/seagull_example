# Security policy

The protocol used by Seagull Chat has interoperability, session lifecycle and access control tests. It has not had an independent cryptographic security audit.

## Protect deployment data

- Keep the server identity file `.seagull/rpc.key`, its rotation history, worker credentials, login data and databases out of source control, issue reports, build logs and public artifacts.
- A client uses `seagull/server.pub` to authenticate the server. A public key cannot establish the identity of a user or prove the version of their software. Enforce access rights on the server.
- The local admin listener exposes diagnostic information. Keep it on a trusted loopback interface. Review log fields and telemetry attributes before export. Avoid secrets, message contents and personally identifying data in diagnostics.
- Initialize a new installation with `go tool seagull key init`. Keep the existing pair when upgrading an installation. Use `key rotate` while the old identity is trusted. After `key reset`, rebuild and redeploy the server, browser client, desktop client and every worker. Review separately whether to revoke sessions or replace worker credentials.

See [server identity and rotation](https://github.com/v-grabko1999/seagull-rpc/blob/main/cmd/seagull/README.md#server-key) and [session authorization](https://github.com/v-grabko1999/seagull-rpc/blob/main/docs/architecture.md#session-authorization-and-recovery).

## Report a problem privately

[Report a vulnerability privately on GitHub](https://github.com/v-grabko1999/seagull_example/security/advisories/new). Include the affected commit, environment, expected behavior and a minimal reproduction using disposable data. Remove real keys, session identifiers, payloads and account details. Avoid posting security-sensitive details in public issues.
