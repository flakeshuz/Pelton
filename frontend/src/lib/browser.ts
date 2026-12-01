// browser.ts opens links in the system browser. Components call openURL rather
// than the wails runtime directly, so tests can mock this one module.

import { Browser } from '@wailsio/runtime'
import { isPeltonWebRuntime } from './webtransport'

export function openURL(url: string): void {
  if (!url) {
    return
  }
  if (isPeltonWebRuntime()) {
    let target: URL
    try {
      target = new URL(url, window.location.href)
    } catch (error) {
      console.error('Pelton: invalid external URL', error)
      return
    }
    if (!['http:', 'https:', 'mailto:', 'tel:'].includes(target.protocol)) {
      console.warn('Pelton: blocked unsupported external URL scheme', target.protocol)
      return
    }
    window.open(target.href, '_blank', 'noopener,noreferrer')
    return
  }
  void Browser.OpenURL(url).catch(() => {})
}
