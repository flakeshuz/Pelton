import { beforeEach, describe, expect, it, vi } from 'vitest'
import { get } from 'svelte/store'

const api = vi.hoisted(() => ({
  listAccounts: vi.fn(),
  listFolders: vi.fn(),
  listUnifiedViews: vi.fn(),
  listPinnedFolders: vi.fn(),
}))

vi.mock('../lib/api', () => api)

import { listAccounts, listPinnedFolders, listUnifiedViews } from '../lib/api'
import { loadSidebar, sidebar } from './accounts'

function deferred<T>(): { promise: Promise<T>; resolve: (value: T) => void } {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((res) => {
    resolve = res
  })
  return { promise, resolve }
}

beforeEach(() => {
  vi.clearAllMocks()
})

describe('loadSidebar', () => {
  it('loads independent sidebar data concurrently', async () => {
    const accounts = deferred<Awaited<ReturnType<typeof listAccounts>>>()
    const views = deferred<Awaited<ReturnType<typeof listUnifiedViews>>>()
    const pinned = deferred<Awaited<ReturnType<typeof listPinnedFolders>>>()
    api.listAccounts.mockReturnValue(accounts.promise)
    api.listUnifiedViews.mockReturnValue(views.promise)
    api.listPinnedFolders.mockReturnValue(pinned.promise)

    const loading = loadSidebar()

    expect(api.listAccounts).toHaveBeenCalledOnce()
    expect(api.listUnifiedViews).toHaveBeenCalledOnce()
    expect(api.listPinnedFolders).toHaveBeenCalledOnce()

    accounts.resolve([])
    views.resolve([])
    pinned.resolve([])
    await loading

    expect(get(sidebar).status).toBe('ready')
  })
})
