# Shared client modules

| Path | Contents |
| --- | --- |
| `src/` | Shared Vue components, composables, and styling |
| `assets/` | Logos, icons, images, and fonts |
| `data/` | Public reference data, dictionaries, and other static data |

Vue frontends import this directory through the local `@app/shared` package.

```ts
import logo from '@app/shared/assets/logo.svg'
import app from '@app/shared/data/app.json'
import ThemeSwitch from '@app/shared/src/components/ThemeSwitch.vue'
```

Organize shared Go packages by purpose, for example `seagull_example/clients/shared/format`. To embed assets, add a Go file with `go:embed` in `clients/shared/` and select the specific files it should include.

Keep generated APIs, connections, and Wails bindings with their respective clients. Shared components receive actions and data from the calling application.

Users can access client assets. Keep keys, passwords, and restricted materials on the server. Test changes in every application that uses this directory.
