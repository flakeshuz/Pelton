export interface CalendarInspection {
  events: number
  summaries: string[]
  tasks: number
  error?: string
}

interface WorkerResponse {
  type?: string
  message?: string
  id?: number
  result?: CalendarInspection
  error?: string
}

interface PendingInspection {
  resolve: (result: CalendarInspection) => void
  reject: (error: Error) => void
}

let worker: Worker | undefined
let ready: Promise<void> | undefined
let rejectReady: ((error: Error) => void) | undefined
let nextID = 0
const pending = new Map<number, PendingInspection>()

/** Parses calendar import metadata with Pelton's browser-compatible Go code. */
export async function inspectCalendar(text: string): Promise<CalendarInspection> {
  await startWorker()
  const activeWorker = worker
  if (!activeWorker) {
    throw new Error('Calendar parser worker is unavailable')
  }
  const id = ++nextID
  return new Promise((resolve, reject) => {
    pending.set(id, { resolve, reject })
    try {
      activeWorker.postMessage({ id, text })
    } catch (error) {
      pending.delete(id)
      reject(error instanceof Error ? error : new Error(String(error)))
    }
  })
}

function startWorker(): Promise<void> {
  if (ready) {
    return ready
  }
  worker = new Worker('/wasm/ical.worker.js')
  ready = new Promise<void>((resolve, reject) => {
    rejectReady = reject
    worker?.addEventListener('message', (message: MessageEvent<WorkerResponse | string>) => {
      if (message.data === 'ready') {
        rejectReady = undefined
        resolve()
        return
      }
      if (typeof message.data === 'string') {
        return
      }
      if (message.data.type === 'error') {
        failWorker(new Error(message.data.message ?? 'Calendar parser failed to start'))
        return
      }
      if (message.data.id === undefined) {
        return
      }
      const request = pending.get(message.data.id)
      if (!request) {
        return
      }
      pending.delete(message.data.id)
      if (message.data.error) {
        request.reject(new Error(message.data.error))
      } else if (message.data.result) {
        request.resolve(message.data.result)
      } else {
        request.reject(new Error('Calendar parser returned no result'))
      }
    })
    worker?.addEventListener('error', (event) => {
      failWorker(new Error(event.message || 'Calendar parser worker failed'))
    })
  })
  return ready
}

function failWorker(error: Error): void {
  rejectReady?.(error)
  rejectReady = undefined
  worker?.terminate()
  worker = undefined
  ready = undefined
  for (const request of pending.values()) {
    request.reject(error)
  }
  pending.clear()
}
