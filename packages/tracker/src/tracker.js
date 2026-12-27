// SPDX-License-Identifier: Apache-2.0
// Tiffin analytics tracker: cookieless, no storage. The edge counts the first
// page load. Add data-initial when the page isn't served by the box.
;((w, d, loc, browser, history) => {
  const s = d.currentScript
  // The box adds this script to pages it serves; a page may have its own tag too.
  if (!s || w.__tiffin) return
  w.__tiffin = 1
  const src = new URL(s.src)
  const endpoint = s.dataset.api || src.origin + (src.pathname.startsWith('/_tiffin/') ? '/_tiffin/e' : '/e')
  let last = loc.pathname
  // Browsers driven by test and scraping tools are not visitors.
  const bot = browser.webdriver || w._phantom || w.callPhantom || w.__nightmare || w.Cypress ||
    d.__selenium_unwrapped || d.__webdriver_evaluate || d.__driver_evaluate
  let ref = d.referrer || null
  const emit = event => {
    if (bot || browser.globalPrivacyControl) return
    const body = JSON.stringify(event)
    if (browser.sendBeacon?.(endpoint, body)) return
    try {
      fetch(endpoint, { method: 'POST', body, keepalive: true, credentials: 'omit' })
    } catch {}
  }
  const send = (name, props) => emit({ n: String(name), u: loc.href, r: ref, p: props || undefined })
  const view = 'pageview'
  const pageview = () => send(view)
  // Query string changes alone are not a navigation. The external referrer
  // only belongs to the initial page.
  const nav = () => {
    if (last !== loc.pathname) {
      last = loc.pathname
      ref = null
      pageview()
    }
  }
  for (const key of ['pushState', 'replaceState']) {
    const orig = history[key]
    history[key] = (...args) => {
      orig.call(history, ...args)
      nav()
    }
  }
  w.addEventListener('popstate', nav)

  d.addEventListener('click', ({ target }) => {
    if (!target?.closest) return
    // Only the nearest explicit tag counts. A label activates its control
    // with a second click, so count the control only.
    const tag = target.closest('[data-tiffin-event]')
    if (tag) {
      if (target.closest(':disabled,[disabled],[aria-disabled=true i]') ||
          target.closest('label')?.control?.contains(target) === false) return
      const name = tag.dataset.tiffinEvent.trim()
      // The collector needs the current page origin and path to resolve the app.
      // Never send a destination, query, fragment, referrer or props here.
      if (name !== view && /^[a-z][\w-]{0,119}$/i.test(name)) emit({ n: name, u: loc.origin + loc.pathname })
      return
    }
    const a = target.closest('a[href]')
    if (!a || !/^https?:$/.test(a.protocol)) return
    // Native link URL fields exclude the query and fragment, which can hold tokens.
    const to = a.origin + a.pathname
    if (/\.(pdf|zip|dmg|exe|msi|pkg|csv|xlsx?|docx?|pptx?|txt|rtf|mp3|mp4|mov|gz|tgz|7z|rar|apk|iso)$/i.test(a.pathname)) {
      send('File Download', { url: to })
    } else if (a.host !== loc.host) {
      send('Outbound Link: Click', { url: to })
    }
  }, true)
  // Preserve manual calls queued before script load.
  const q = w.tiffin?.q || []
  w.tiffin = { track: send, pageview }
  for (const args of q) send(...args)
  // A prerendered page counts when the visitor opens it, if ever.
  if (s.hasAttribute('data-initial')) {
    if (d.prerendering) d.addEventListener('prerenderingchange', pageview)
    else pageview()
  }
})(window, document, location, navigator, history)
