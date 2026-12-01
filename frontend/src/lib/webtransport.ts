import { Call, objectNames, setTransport } from '@wailsio/runtime'

interface BindingCall {
  'call-id'?: string
  methodID?: number
  methodName?: string
  args?: unknown[]
}

interface BridgeError {
  kind?: string
  message?: string
  cause?: string
}

interface RuntimeEvent {
  name: string
  data?: unknown
}

type WailsWindow = Window & {
  _wails?: {
    dispatchWailsEvent: (event: RuntimeEvent) => void
  }
}

const isWebRuntime = document.querySelector('meta[name="pelton-runtime"]')?.getAttribute('content') === 'web'
const inFlight = new Map<string, AbortController>()
const appBinding = 'github.com/peltonapp/Pelton/internal/desktop.App.'
let pageTitle = document.title
let unreadBadge = 0

if (isWebRuntime) {
  setTransport({
    call: async (objectID, method, _windowName, args) => {
      if (objectID === objectNames.Events && method === 0) {
        dispatchEvent(args as RuntimeEvent)
        return
      }

      if (objectID === objectNames.CancelCall && method === 0) {
        const callID = (args as { 'call-id'?: string } | null)?.['call-id']
        if (callID) {
          inFlight.get(callID)?.abort()
        }
        return
      }

      if (objectID !== objectNames.Call || method !== 0) {
        throw new Error(`Unsupported browser runtime call: object ${objectID}, method ${method}`)
      }

      const call = args as BindingCall
      if (!call || (call.methodID === undefined && !call.methodName)) {
        throw new TypeError('Binding method is missing')
      }
      const controller = new AbortController()
      if (call['call-id']) {
        inFlight.set(call['call-id'], controller)
      }
      try {
        const response = await fetch('/__pelton/call', {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            'X-Pelton-Request': '1',
          },
          credentials: 'same-origin',
          cache: 'no-store',
          redirect: 'error',
          body: JSON.stringify(call),
          signal: controller.signal,
        })
        if (!response.ok) {
          await throwBridgeError(response)
        }
        if (response.status === 204) {
          return
        }
        const contentType = response.headers.get('Content-Type')
        return contentType?.includes('application/json') ? response.json() : response.text()
      } finally {
        if (call['call-id']) {
          inFlight.delete(call['call-id'])
        }
      }
    },
  })

  const stream = new EventSource('/__pelton/events', { withCredentials: true })
  stream.addEventListener('message', (message) => {
    try {
      dispatchEvent(JSON.parse((message as MessageEvent<string>).data) as RuntimeEvent)
    } catch (error) {
      console.error('Pelton: could not dispatch a local bridge event', error)
    }
  })
  window.addEventListener('focus', () => reportWindowState('SetWebWindowFocused', true))
  window.addEventListener('blur', () => reportWindowState('SetWebWindowFocused', false))
  document.addEventListener('fullscreenchange', () => {
    reportWindowState('SetWebFullscreen', document.fullscreenElement !== null)
  })
}

/** Returns whether this page was served by Pelton's local browser bridge. */
export function isPeltonWebRuntime(): boolean {
  return isWebRuntime
}

/** Requests browser notification permission after an explicit user action. */
export async function requestWebNotificationPermission(): Promise<NotificationPermission | null> {
  if (!isWebRuntime || !('Notification' in window)) {
    return null
  }
  return Notification.requestPermission()
}

/** Measures one local bridge round trip in milliseconds. */
export async function measureBridgeRTT(): Promise<number> {
  const started = performance.now()
  const response = await fetch('/__pelton/ping', {
    method: 'GET',
    headers: { 'X-Pelton-Request': '1' },
    credentials: 'same-origin',
    cache: 'no-store',
    redirect: 'error',
  })
  if (!response.ok) {
    await throwBridgeError(response)
  }
  return performance.now() - started
}

function dispatchEvent(event: RuntimeEvent): void {
  if (!event || typeof event.name !== 'string') {
    throw new TypeError('Invalid local bridge event')
  }
  if (event.name === 'notification:display') {
    showBrowserNotification(event.data)
  }
  switch (event.name) {
    case 'browser:focus':
      window.focus()
      break
    case 'browser:close-tab':
      window.close()
      break
    case 'browser:open-url':
      openExternalURL(event.data)
      break
    case 'browser:unread-badge':
      updateUnreadBadge(event.data)
      break
    case 'window:fullscreen-toggle':
      void toggleFullscreen()
      break
    case 'window:title':
      if (typeof event.data === 'string') {
        pageTitle = event.data
        updateDocumentTitle()
      }
      break
  }
  const dispatch = (window as WailsWindow)._wails?.dispatchWailsEvent
  if (!dispatch) {
    throw new Error('Wails event dispatcher is unavailable')
  }
  dispatch(event)
}

function reportWindowState(method: string, value: boolean): void {
  void Call.ByName(`${appBinding}${method}`, value).catch((error: unknown) => {
    console.warn(`Pelton: could not update browser window state (${method})`, error)
  })
}

function openExternalURL(data: unknown): void {
  if (!data || typeof data !== 'object' || !('url' in data) || typeof data.url !== 'string') {
    throw new TypeError('Invalid external URL event')
  }
  let url: URL
  try {
    url = new URL(data.url)
  } catch {
    throw new TypeError('Invalid external URL')
  }
  if (url.protocol !== 'https:' && url.protocol !== 'http:' && url.protocol !== 'mailto:') {
    throw new TypeError('Unsupported external URL scheme')
  }
  if (!window.open(url.href, '_blank', 'noopener,noreferrer')) {
    console.warn('Pelton: the browser blocked opening an external link')
  }
}

function updateUnreadBadge(data: unknown): void {
  if (typeof data !== 'number' || !Number.isInteger(data) || data < 0) {
    throw new TypeError('Invalid unread badge count')
  }
  unreadBadge = data
  updateDocumentTitle()
}

function updateDocumentTitle(): void {
  document.title = unreadBadge > 0 ? `(${unreadBadge}) ${pageTitle}` : pageTitle
}

async function toggleFullscreen(): Promise<void> {
  try {
    if (document.fullscreenElement) {
      await document.exitFullscreen()
    } else {
      await document.documentElement.requestFullscreen()
    }
  } catch (error) {
    console.warn('Pelton: browser fullscreen could not be changed', error)
  }
}

function showBrowserNotification(data: unknown): void {
  if (!('Notification' in window) || Notification.permission !== 'granted') {
    return
  }
  if (!data || typeof data !== 'object' || !('title' in data) || typeof data.title !== 'string') {
    throw new TypeError('Invalid browser notification payload')
  }
  const body = 'body' in data && typeof data.body === 'string' ? data.body : ''
  const notification = new Notification(data.title, { body })
  notification.onclick = () => window.focus()
}

async function throwBridgeError(response: Response): Promise<never> {
  if (response.headers.get('Content-Type')?.includes('application/json')) {
    const body = await response.json() as BridgeError
    let error: Error
    switch (body.kind) {
      case 'ReferenceError':
        error = new ReferenceError(body.message ?? 'Unknown binding method')
        break
      case 'TypeError':
        error = new TypeError(body.message ?? 'Invalid binding call')
        break
      case 'RuntimeError':
        error = new Error(body.message ?? 'Binding call failed')
        error.name = 'RuntimeError'
        break
      default:
        error = new Error(body.message ?? `Local bridge returned HTTP ${response.status}`)
    }
    if (body.cause) {
      error.cause = body.cause
    }
    throw error
  }
  throw new Error(`Local bridge returned HTTP ${response.status}: ${await response.text()}`)
}
