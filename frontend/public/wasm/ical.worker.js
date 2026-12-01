importScripts('./wasm_exec.js')

const go = new Go()

self.addEventListener('message', ({ data }) => {
  const { id, text } = data
  try {
    const result = JSON.parse(self.peltonICS.inspect(text))
    self.postMessage({ id, result })
  } catch (error) {
    self.postMessage({ id, error: error instanceof Error ? error.message : String(error) })
  }
})

WebAssembly.instantiateStreaming(fetch('./ical.wasm'), go.importObject)
  .then(({ instance }) => {
    void go.run(instance)
  })
  .catch((error) => {
    self.postMessage({ type: 'error', message: error instanceof Error ? error.message : String(error) })
  })
