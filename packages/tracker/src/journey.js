// SPDX-License-Identifier: Apache-2.0
// What a visit did on each page: what was clicked, forms begun and sent, how
// long the page was read and how far down, and errors. No storage, and never
// what someone typed. The box adds it to the pages it serves, after the
// tracker (tracker.js). Leave out a part of a page with data-tiffin-private.
;((w, d, loc, nav, history) => {
  if (w.__tiffinJourney || nav.webdriver || nav.globalPrivacyControl || nav.doNotTrack === '1') return
  w.__tiffinJourney = 1
  let page = loc.origin + loc.pathname
  const send = (n, p) => {
    const body = JSON.stringify({ n, u: page, p })
    if (nav.sendBeacon?.('/_tiffin/e', body)) return
    try { fetch('/_tiffin/e', { method: 'POST', body, keepalive: true, credentials: 'omit' }) } catch {}
  }
  const clean = s => String(s || '').replace(/\s+/g, ' ').trim()
    .replace(/\S+@\S+/g, '…').replace(/\d[\d\s().-]{6,}\d/g, '…').slice(0, 80)

  // ---- reading time and depth, sent when the page is left ----
  let seen = d.visibilityState === 'visible' ? Date.now() : 0
  let ms = 0, depth = 0, sent = -1, clicks = 0
  const look = () => {
    const h = d.documentElement.scrollHeight
    if (h) depth = Math.max(depth, Math.min(100, Math.round((w.scrollY + w.innerHeight) / h * 100)))
  }
  const leave = () => {
    if (seen) ms += Date.now() - seen
    seen = 0
    const s = Math.round(ms / 1000)
    if (s === sent) return
    sent = s
    look()
    send('$leave', { seconds: s, scroll: depth, clicks })
  }
  d.addEventListener('visibilitychange', () => {
    if (d.visibilityState === 'hidden') leave()
    else if (!seen) seen = Date.now()
  })
  w.addEventListener('pagehide', leave)
  w.addEventListener('scroll', look, { passive: true })
  const moved = () => {
    const now = loc.origin + loc.pathname
    if (now === page) return
    leave()
    page = now
    seen = Date.now()
    ms = depth = clicks = 0
    sent = -1
    forms.clear()
  }
  for (const k of ['pushState', 'replaceState']) {
    const orig = history[k]
    history[k] = (...a) => { orig.call(history, ...a); moved() }
  }
  w.addEventListener('popstate', moved)

  // ---- clicks ----
  let last = '', at = 0, n = 0
  // A label that repeats what the visitor typed ("Edit Ruth") or a file of
  // theirs is their text, not the page's: the click counts, the words stay here.
  const typed = new Set()
  const FIELDS = 'input:not([type]),input[type=text],input[type=search],input[type=email],input[type=tel],textarea,[contenteditable]'
  const keep = f => (f.value ?? f.innerText ?? '').slice(0, 5000).split(/[^\p{L}\p{N}]+/u).forEach(x => x.length > 2 && typed.size < 3000 && typed.add(x))
  d.addEventListener('change', e => { if (e.target?.matches?.(FIELDS)) keep(e.target) }, true)
  const theirs = s => {
    if (/\.[a-z][a-z\d]{1,4}\b/i.test(s)) return true
    d.querySelectorAll?.(FIELDS).forEach(keep)
    return s.split(/[^\p{L}\p{N}]+/u).some(x => typed.has(x))
  }
  d.addEventListener('click', ({ target }) => {
    const el = target?.closest?.('a[href],button,summary,[role=button],[role=tab],[role=menuitem],input[type=submit],input[type=button]')
    if (!el || el.closest('[data-tiffin-private],[contenteditable]') || ++clicks > 200) return
    const text = clean(el.getAttribute('aria-label') || el.innerText || el.title || (el.tagName === 'INPUT' ? el.value : '') || el.querySelector?.('img')?.alt)
    const p = { text: theirs(text) ? '' : text, tag: el.tagName.toLowerCase() }
    if (el.id && el.id.length < 60) p.id = el.id
    if (el.tagName === 'A' && /^https?:$/.test(el.protocol)) p.to = (el.host === loc.host ? '' : el.host) + el.pathname
    // A link to one record (/invoices/4821) is often called after a person: keep what kind of page it was, not whose.
    const kind = p.to?.replace(/\/(?:\d{3,}|[\da-f]{8}-[\da-f-]{27}|(?=\w*\d)\w{8,}|(?=[\w-]*[A-Z\d])[\w-]*[A-Z][\w-]{14,})(?=\/|$)/g, '/…')
    if (kind !== p.to) p.to = kind, p.text = ''
    const key = p.tag + text + (p.to || ''), now = Date.now()
    n = key === last && now - at < 1000 ? n + 1 : 1
    last = key
    at = now
    if (n === 4) p.rage = true // clicked again and again: it does not do what they expect
    else if (n > 1) return
    send('$click', p)
  }, true)

  // ---- forms: that one was begun and sent, never what was typed ----
  const forms = new Set()
  const name = f => clean(f.getAttribute('aria-label') || f.getAttribute('name') || f.id || f.querySelector('[type=submit],button:not([type=button])')?.innerText || 'form')
  const form = (e, what) => {
    const f = e.target?.form || (e.target?.tagName === 'FORM' && e.target)
    if (!f || f.closest('[data-tiffin-private]')) return
    const key = what + name(f)
    if (forms.has(key) && what === '$form_start') return
    forms.add(key)
    send(what, { form: name(f), field: what === '$form_start' ? clean(e.target.name || e.target.type) : undefined })
  }
  d.addEventListener('input', e => form(e, '$form_start'), true)
  d.addEventListener('submit', e => form(e, '$form_submit'), true)
  d.addEventListener('invalid', e => form(e, '$form_invalid'), true)

  // ---- errors ----
  let errors = 0
  const said = new Set()
  const error = (message, stack, file) => {
    message = String(message || '').slice(0, 300)
    const own = !file || file.startsWith(loc.origin) || !/^https?:/.test(file)
    if (!message || message === 'Script error.' || !own || said.has(message) || errors > 4 ||
        /ResizeObserver loop|extension:\/\/|iabjs:\/\//.test(message + stack + file)) return
    said.add(message)
    errors++
    send('$error', { message, stack: String(stack || '').slice(0, 2000), file: String(file || '').split('?')[0] })
  }
  w.addEventListener('error', e => {
    if (e.message) error(e.message, e.error?.stack, e.filename)
    // A preload is only a hint, often dropped when someone moves on. If the file is needed, its own tag reports it.
    else if (e.target?.tagName === 'SCRIPT' || (e.target?.tagName === 'LINK' && e.target.rel === 'stylesheet')) {
      const u = e.target.src || e.target.href
      if (u?.startsWith(loc.origin)) error('Could not load ' + u.split('?')[0].slice(loc.origin.length), '', u)
    }
  }, true)
  w.addEventListener('unhandledrejection', e => {
    const r = e.reason
    if (r?.name === 'AbortError') return
    error(r?.message ? (r.name || 'Error') + ': ' + r.message : 'Unhandled rejection: ' + String(r), r?.stack)
  })
})(window, document, location, navigator, history)
