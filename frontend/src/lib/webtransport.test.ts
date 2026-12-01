import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

class EventSourceStub {
  static instances: EventSourceStub[] = []
  readonly listeners = new Map<string, (event: MessageEvent<string>) => void>()

  constructor(readonly url: string, readonly options?: EventSourceInit) {
    EventSourceStub.instances.push(this)
  }

  addEventListener(type: string, listener: EventListenerOrEventListenerObject): void {
    if (typeof listener === 'function') {
      this.listeners.set(type, listener as (event: MessageEvent<string>) => void)
    }
  }
}

describe('browser runtime transport', () => {
  beforeEach(() => {
    vi.resetModules()
    vi.stubGlobal('EventSource', EventSourceStub)
    document.head.innerHTML = '<meta name="pelton-runtime" content="web">'
  })

  afterEach(() => {
    document.head.innerHTML = ''
    vi.unstubAllGlobals()
  })

  it('sends generated Wails calls to the loopback binding endpoint and dispatches SSE events', async () => {
    const fetch = vi.fn(async (_url: string, init: RequestInit) => ({
      ok: true,
      status: 200,
      headers: { get: () => 'application/json' },
      json: async () => ({ version: 'test' }),
      requestBody: init.body,
    }))
    vi.stubGlobal('fetch', fetch)
    const dispatchWailsEvent = vi.fn()
    Object.assign(window, { _wails: { dispatchWailsEvent } })

    await import('./webtransport')
    const runtime = await import('@wailsio/runtime')
    const transport = runtime.getTransport()
    expect(transport).not.toBeNull()

    const call = {
      'call-id': 'call-1',
      methodID: 698998167,
      args: [],
    }
    const result = await transport!.call(0, 0, '', call)

    expect(result).toEqual({ version: 'test' })
    expect(fetch).toHaveBeenCalledWith('/__pelton/call', expect.objectContaining({
      method: 'POST',
      credentials: 'same-origin',
      headers: expect.objectContaining({ 'X-Pelton-Request': '1' }),
      body: JSON.stringify(call),
    }))

    const stream = EventSourceStub.instances[0]
    stream.listeners.get('message')?.({ data: JSON.stringify({ name: 'mail:new', data: { count: 2 } }) } as MessageEvent<string>)
    expect(dispatchWailsEvent).toHaveBeenCalledWith({ name: 'mail:new', data: { count: 2 } })
  })

  it('shows browser notifications only after permission is granted', async () => {
    const constructed = vi.fn()
    class NotificationStub {
      static permission = 'granted'
      static requestPermission = vi.fn(async () => 'granted' as NotificationPermission)
      onclick: (() => void) | null = null

      constructor(title: string, options: NotificationOptions) {
        constructed(title, options)
      }
    }
    vi.stubGlobal('Notification', NotificationStub)
    vi.stubGlobal('fetch', vi.fn())
    Object.assign(window, { _wails: { dispatchWailsEvent: vi.fn() } })

    const webtransport = await import('./webtransport')
    await expect(webtransport.requestWebNotificationPermission()).resolves.toBe('granted')
    expect(NotificationStub.requestPermission).toHaveBeenCalledOnce()

    const stream = EventSourceStub.instances[0]
    stream.listeners.get('message')?.({
      data: JSON.stringify({ name: 'notification:display', data: { title: 'New mail', body: 'From Ada' } }),
    } as MessageEvent<string>)

    expect(constructed).toHaveBeenCalledWith('New mail', { body: 'From Ada' })

    NotificationStub.permission = 'denied'
    stream.listeners.get('message')?.({
      data: JSON.stringify({ name: 'notification:display', data: { title: 'New mail', body: 'From Ada' } }),
    } as MessageEvent<string>)
    expect(constructed).toHaveBeenCalledTimes(1)
  })
})
