// SPDX-License-Identifier: Apache-2.0
import { describe, expect, test } from 'bun:test'
import { readFileSync } from 'node:fs'

// Run both the source and the actual Go embed in a tiny, offline browser fixture.
function setup(code, { gpc, webdriver, fallback, api, queue, initial } = {}) {
  const events = [], handlers = {}, requests = []
  const location = new URL('https://shop.test/cart?token=private#secret')
  const addEventListener = (name, listener) => { handlers[name] = listener }
  const window = { addEventListener, tiffin: { q: queue } }
  const document = {
    addEventListener,
    currentScript: {
      src: 'https://t.box.test/script.js', dataset: { api },
      hasAttribute: key => key === 'data-initial' && initial,
    },
    referrer: 'https://referrer.test/path?secret',
  }
  const navigator = {
    webdriver, globalPrivacyControl: gpc,
    sendBeacon(url, body) {
      if (fallback) return false
      requests.push({ url })
      events.push(JSON.parse(body))
      return true
    },
  }
  function fetch(url, init) {
    requests.push({ url, method: init.method, credentials: init.credentials, keepalive: init.keepalive })
    events.push(JSON.parse(init.body))
  }
  const history = {
    pushState(_, __, href) { location.href = new URL(href, location).href },
    replaceState(_, __, href) { location.href = new URL(href, location).href },
  }
  new Function('window', 'document', 'location', 'history', 'navigator', 'fetch', code)(
    window, document, location, history, navigator, fetch)
  return { click: target => handlers.click({ target }), events, navigator, requests, history, track: window.tiffin.track }
}

function element({ tag, disabled, href, parent } = {}) {
  const link = href && new URL(href)
  return {
    dataset: { tiffinEvent: tag, accountId: 'never-send' },
    value: 'private-value', textContent: 'private-text', id: 'private-id',
    closest(selector) {
      if (selector === '[data-tiffin-event]' && tag !== undefined) return this
      if (selector === 'label' && this.control) return this
      if (selector === 'a[href]' && link) return link
      if (disabled && selector.includes(disabled)) return this
      return parent?.closest(selector)
    },
  }
}

for (const path of ['../src/tracker.js', '../../../internal/mod/analytics/script.js']) {
  const code = readFileSync(new URL(path, import.meta.url), 'utf8')
  describe(path, () => {
    test('closest tag wins and leaves out destinations, referrer, page query and all properties', () => {
      const { click, events, requests } = setup(code)
      const outer = element({ tag: 'other', href: 'https://elsewhere.test/private.pdf?token=private' })
      const inner = element({ tag: ' signup_clicked ', parent: outer })
      click(element({ parent: inner }))
      expect(events).toEqual([{ n: 'signup_clicked', u: 'https://shop.test/cart' }])
      expect(requests).toEqual([{ url: 'https://t.box.test/e' }])
    })

    test('disabled controls and invalid tags do not fall through to link events', () => {
      const { click, events } = setup(code)
      const href = 'https://elsewhere.test/private.pdf'
      for (const tag of ['', '  ', 'pageview', 'page:/cart', 'private@test', 'user name', 'a'.repeat(121)]) {
        click(element({ tag, href, parent: element({ tag: 'outer' }) }))
      }
      for (const disabled of [':disabled', '[disabled]', '[aria-disabled=true']) {
        click(element({ parent: element({ tag: 'skip', disabled, href }) }))
      }
      click(element())
      click(null)
      expect(events).toEqual([])
    })

    test('a label forwarding its click to an enclosed control counts once', () => {
      const { click, events } = setup(code)
      const parent = element({ tag: 'outer' })
      const input = element({ tag: 'inner', parent })
      input.contains = node => node === input
      parent.control = input
      click(element({ parent }))
      click(input)
      expect(events).toEqual([{ n: 'inner', u: 'https://shop.test/cart' }])
    })

    test('honors GPC at click time and existing automation guards', () => {
      const target = element({ tag: 'buy' })
      const blocked = setup(code, { webdriver: true })
      blocked.click(target)
      expect(blocked.events).toEqual([])
      const api = setup(code, { gpc: true })
      api.click(target)
      api.navigator.globalPrivacyControl = false
      api.click(target)
      api.navigator.globalPrivacyControl = true
      api.click(target)
      expect(api.events).toEqual([{ n: 'buy', u: 'https://shop.test/cart' }])
    })

    test('allows the full name limit and uses the configured fallback transport', () => {
      const api = '/collect'
      const { click, events, requests } = setup(code, { api, fallback: true })
      const tag = 'Experiment_2-' + 'a'.repeat(107)
      click(element({ tag, href: 'https://outside.test/' }))
      expect(events).toEqual([{ n: tag, u: 'https://shop.test/cart' }])
      expect(requests).toEqual([{ url: api, method: 'POST', keepalive: true, credentials: 'omit' }])
    })

    test('untagged downloads, outbound links, manual calls, queue and navigation still work', () => {
      const { click, events, track, history } = setup(code, { queue: [['Signup', { plan: 'pro' }]], initial: true })
      click(element({ href: 'https://shop.test/other' }))
      click(element({ href: 'mailto:user@test' }))
      click(element({ href: 'https://outside.test/file.PDF?secret#hide' }))
      click(element({ href: 'https://outside.test/link?secret#hide' }))
      history.replaceState({}, '', '?filter=1')
      history.pushState({}, '', '/other')
      track('Manual event', { plan: 'pass' })
      click(element({ tag: 'next' }))
      expect(events.map(e => e.n)).toEqual(['Signup', 'pageview', 'File Download', 'Outbound Link: Click', 'pageview', 'Manual event', 'next'])
      expect(events[0].p).toEqual({ plan: 'pro' })
      expect(events[2].p).toEqual({ url: 'https://outside.test/file.PDF' })
      expect(events[3].p).toEqual({ url: 'https://outside.test/link' })
      expect(events[5]).toEqual({ n: 'Manual event', u: 'https://shop.test/other', r: null, p: { plan: 'pass' } })
      expect(events[6]).toEqual({ n: 'next', u: 'https://shop.test/other' })
    })
  })
}
