# Contributing to Seagull Chat

## Set up a local checkout

Check out [seagull-rpc](https://github.com/v-grabko1999/seagull-rpc) and [seagull-rpc-ts](https://github.com/v-grabko1999/seagull-rpc-ts) beside this repository. The relative Go module replacements expect these directory names. Use `GOWORK=off` to avoid picking up a parent workspace.

Use the Go toolchain from [CI](.github/workflows/ci.yml), Make, a C compiler and the Wails 3 system libraries (GTK 4 and WebKitGTK 6.0 on Linux). The UI build uses Node.js 24 and npm. Install Chrome to run the browser checks. End users of the browser build only need a supported browser. The [workflow](.github/workflows/ci.yml) lists the exact setup and checks.

```sh
export GOWORK=off
make -C ../seagull-rpc-ts sdk
# Only in a fresh, disposable checkout without a server identity.
go tool seagull key init
make verify
```

Push and pull request checks use the current `main` branch of each sibling. The workflow records all checked-out commit IDs. To repeat the check with the same source or verify a release, choose **Run workflow** on the original revision and enter each sibling's recorded commit or release tag.

## Prepare a change

Make changes in the service constructors, contracts or client code and run `go tool seagull generate`. Regenerate Wails bindings from Go. Keep SQL and database migrations with the application. Use a disposable database for tests.

Run the relevant checks again after regeneration. Check `git diff --check`, review generated output and include new source files. Keep private identities, user data, local build products and test credentials out of Git. Describe observable behavior, migration steps and the tests you ran. Report security concerns [privately](SECURITY.md).
