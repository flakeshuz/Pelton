import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

class EventSourceStub {
  addEventListener(): void {}
}

describe('browser links', () => {
  beforeEach(() => {
    vi.resetModules()
    vi.stubGlobal('EventSource', EventSourceStub)
    document.head.innerHTML = '<meta name="pelton-runtime" content="web">'
    vi.spyOn(window, 'open').mockImplementation(() => null)
  })

  afterEach(() => {
    document.head.innerHTML = ''
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  it('opens web links without giving the new tab an opener', async () => {
    const { openURL } = await import('./browser')

    openURL('https://example.com')

    expect(window.open).toHaveBeenCalledWith('https://example.com/', '_blank', 'noopener,noreferrer')
  })

  it('blocks javascript URLs in the browser runtime', async () => {
    const { openURL } = await import('./browser')
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})

    openURL('javascript:alert(1)')

    expect(window.open).not.toHaveBeenCalled()
    expect(warn).toHaveBeenCalledWith('Pelton: blocked unsupported external URL scheme', 'javascript:')
  })
})
