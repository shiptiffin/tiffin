// SPDX-License-Identifier: Apache-2.0
import { expect, test } from 'bun:test'
import { readFileSync } from 'node:fs'

function setup(code, { gpc, dnt } = {}) {
  const events = [], on = {}
  const listen = (name, fn) => { (on[name] ||= []).push(fn) }
  const location = new URL('https://shop.test/pricing?token=private#x')
  const document = { addEventListener: listen, visibilityState: 'visible', documentElement: { scrollHeight: 2000 } }
  const window = { addEventListener: listen, scrollY: 0, innerHeight: 1000 }
  const history = { pushState(_, __, to) { location.href = new URL(to, location).href }, replaceState() {} }
  const navigator = { globalPrivacyControl: gpc, doNotTrack: dnt, sendBeacon: (url, body) => { events.push({ url, ...JSON.parse(body) }); return true } }
  new Function('window', 'document', 'location', 'navigator', 'history', 'fetch', code)(window, document, location, navigator, history)
  return { events, history, window, document, fire: (name, e = {}) => on[name]?.forEach(f => f(e)) }
}
const button = (text, attrs = {}) => ({
  tagName: 'BUTTON', innerText: text, getAttribute: k => attrs[k], querySelector: () => null,
  closest(sel) { return sel.startsWith('a[href]') ? this : attrs.private && sel.includes('private') ? this : null },
})

for (const path of ['../src/journey.js', '../../../internal/mod/analytics/journey.js']) {
  const code = readFileSync(new URL(path, import.meta.url), 'utf8')
  test(path + ': clicks carry their words, without addresses or numbers people entered', () => {
    const { events, fire } = setup(code)
    fire('click', { target: button('  Buy   now ') })
    fire('click', { target: button('Signed in as jane@example.com, card 4242 4242 4242 4242') })
    fire('click', { target: button('Secret plan', { private: true }) })
    expect(events).toEqual([
      { url: '/_tiffin/e', n: '$click', u: 'https://shop.test/pricing', p: { text: 'Buy now', tag: 'button' } },
      { url: '/_tiffin/e', n: '$click', u: 'https://shop.test/pricing', p: { text: 'Signed in as … card …', tag: 'button' } },
    ])
  })
  test(path + ': links to one record keep the kind of page, not whose it is', () => {
    const { events, fire } = setup(code)
    const link = (text, to) => ({ ...button(text), tagName: 'A', href: to, protocol: 'https:', host: 'shop.test', pathname: to })
    for (const [text, to] of [['Jane Doe', '/invoices/4821'], ['Ann', '/c/01m9pnn0qxeep2tqb8hn5v57b2/edit'], ['Bo', '/i/xK3f_9sLq-Zr81TtUv02'], ['Acme', '/p/7d9f2b1a-0c3e-4a55-9f7e-2b8c1d0e6f4a'], ['2026 code guide', '/guides/nec-2026-changes'], ['Pricing', '/pricing']])
      fire('click', { target: link(text, to) })
    expect(events.map(e => [e.p.text, e.p.to])).toEqual([['', '/invoices/…'], ['', '/c/…/edit'], ['', '/i/…'], ['', '/p/…'], ['2026 code guide', '/guides/nec-2026-changes'], ['Pricing', '/pricing']])
  })
  test(path + ': a label with something the visitor typed, or their file, loses its words', () => {
    const { events, fire, document } = setup(code)
    document.querySelectorAll = () => [{ value: 'Ruth Müller' }]
    fire('change', { target: { matches: () => true, value: 'Uncle Omar' } })
    for (const t of ['Edit Ruth', 'Omar (1950)', 'Müller family', 'Remove statement.pdf', 'Save changes']) fire('click', { target: button(t) })
    expect(events.map(e => e.p.text)).toEqual(['', '', '', '', 'Save changes'])
  })
  test(path + ': hammering one button counts once, then as a rage click', () => {
    const { events, fire } = setup(code)
    for (let i = 0; i < 6; i++) fire('click', { target: button('Pay') })
    expect(events.map(e => e.p.rage)).toEqual([undefined, true])
  })
  test(path + ': leaving a page sends reading time and depth once, also on client-side navigation', () => {
    const { events, fire, history, window } = setup(code)
    window.scrollY = 600
    history.pushState(null, '', '/cart?x=1')
    fire('pagehide')
    fire('pagehide')
    expect(events.map(e => [e.n, e.u, e.p.scroll])).toEqual([['$leave', 'https://shop.test/pricing', 80], ['$leave', 'https://shop.test/cart', 80]])
  })
  test(path + ': own errors are reported once; other scripts and extensions are not', () => {
    const { events, fire } = setup(code)
    const e = { message: 'TypeError: x is undefined', error: { stack: 'at f (https://shop.test/a.js:1:2)' }, filename: 'https://shop.test/a.js?v=1' }
    fire('error', e); fire('error', e)
    fire('error', { message: 'Script error.' })
    fire('error', { message: 'boom', filename: 'https://ads.test/x.js' })
    fire('unhandledrejection', { reason: { name: 'AbortError', message: 'left' } })
    expect(events.map(x => [x.n, x.p.message, x.p.file])).toEqual([['$error', 'TypeError: x is undefined', 'https://shop.test/a.js']])
  })
  test(path + ": an in-app browser's own script and a dropped preload are not our errors; a missing script or stylesheet is", () => {
    const { events, fire } = setup(code)
    fire('error', { message: 'Uncaught Error: Java object is gone', filename: 'iabjs://navigation_performance_logger_android' })
    fire('unhandledrejection', { reason: { message: 'gone', stack: 'at send (iabjs://logger:1:2)' } })
    fire('error', { target: { tagName: 'LINK', rel: 'preload', href: 'https://shop.test/a.webp' } })
    fire('error', { target: { tagName: 'LINK', rel: 'stylesheet', href: 'https://shop.test/a.css' } })
    fire('error', { target: { tagName: 'SCRIPT', src: 'https://shop.test/a.js' } })
    expect(events.map(x => x.p.message)).toEqual(['Could not load /a.css', 'Could not load /a.js'])
  })
  test(path + ': Do Not Track turns it off', () => {
    const { events, fire } = setup(code, { dnt: '1' })
    fire('click', { target: button('Buy') })
    fire('pagehide')
    expect(events).toEqual([])
  })
  test(path + ': Global Privacy Control turns it off', () => {
    const { events, fire } = setup(code, { gpc: true })
    fire('click', { target: button('Buy') })
    fire('pagehide')
    expect(events).toEqual([])
  })
}
