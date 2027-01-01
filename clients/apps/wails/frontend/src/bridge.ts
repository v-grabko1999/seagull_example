import { Events } from '@wailsio/runtime'
import { Bridge, type Workspace } from '../bindings/github.com/seagull-rpc/seagull_example/clients/apps/wails'

export { Bridge, type Workspace }

export function watchWindow(fn: (view: Workspace) => void) {
  return Events.On('workspace', (event) => fn(event.data))
}
