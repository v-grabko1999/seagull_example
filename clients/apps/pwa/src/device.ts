const signedOutKey = 'seagull-chat:signed-out'
let signedOut = false

function blockRestore(blocked: boolean) {
  signedOut = blocked
  try {
    if (blocked) localStorage.setItem(signedOutKey, '1')
    else localStorage.removeItem(signedOutKey)
  } catch { /* Storage may be unavailable. Keep the current tab signed out. */ }
}

function restoreBlocked() {
  if (signedOut) return true
  try { return localStorage.getItem(signedOutKey) !== null }
  catch { return false }
}

// The durable ticket stays in an HttpOnly cookie after login. A restore
// request returns only a short-lived, single-use RPC ticket.
export async function device(action: 'save' | 'restore' | 'clear', ticket?: string) {
  if (action === 'restore' && restoreBlocked()) return ''
  // The browser may be offline before the server can expire the cookie.
  if (action === 'clear') blockRestore(true)
  const response = await fetch('/auth/' + action, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'X-Seagull': '1' },
    cache: 'no-store',
    signal: AbortSignal.timeout(6000),
    body: ticket,
  })
  if (!response.ok) throw new Error('Could not refresh device authorization')
  if (action === 'save') blockRestore(false)
  return response.text()
}
