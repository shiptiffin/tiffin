// The front desk's chat button. It lives in a shadow root, so the page's
// styles and its own never meet, and styles itself without inline CSS, so a
// strict content security policy allows it.
;(() => {
  const c = window.__tiffinDesk, d = document
  if (!c || window.__tiffinDeskOn || !d.body || window.top !== window) return
  window.__tiffinDeskOn = 1
  const on = p => p.endsWith('/*')
    ? location.pathname === p.slice(0, -2) || location.pathname.startsWith(p.slice(0, -1))
    : location.pathname.replace(/(.)\/$/, '$1') === p.replace(/(.)\/$/, '$1')
  const hidden = () => (c.hide || []).some(on) || (c.only?.length && !c.only.some(on))
  const hex = v => /^#[0-9a-f]{6}$/i.test(v || '') ? v : ''
  let color = hex(c.color) || hex(d.querySelector('meta[name=theme-color]')?.content) || '#1f2937'
  const lum = h => [1, 3, 5].map(i => parseInt(h.slice(i, i + 2), 16) / 255).map(v => v <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4)
    .reduce((s, v, i) => s + v * [.2126, .7152, .0722][i], 0)
  // A button nearly as light as the page would not be seen.
  if (!hex(c.color) && lum(color) > .75) color = '#1f2937'
  const ink = lum(color) > .32 ? '#111' : '#fff'
  const side = c.side === 'left' ? 'left' : 'right'
  // On a phone the chat fills the screen. The same words are in the CSS below.
  const phone = '(max-width:480px),(max-height:480px) and (pointer:coarse)'
  const small = matchMedia(phone), touch = matchMedia('(pointer:coarse)')

  const css = `
:host{all:initial;position:fixed;z-index:2147483000;bottom:max(18px,env(safe-area-inset-bottom));${side}:18px;font:15px/1.45 ui-sans-serif,system-ui,-apple-system,"Segoe UI",sans-serif;color:#1a1a1a}
:host([hidden]){display:none}
*{box-sizing:border-box;font:inherit;letter-spacing:normal}
button{cursor:pointer;border:0;background:none;color:inherit}
:focus-visible{outline:2px solid ${color};outline-offset:2px}
.open{display:grid;place-items:center;width:52px;height:52px;border-radius:50%;background:${color};color:${ink};box-shadow:0 4px 16px rgb(0 0 0/.22);margin-${side}:0;margin-${side === 'left' ? 'right' : 'left'}:auto}
.open:focus-visible{outline-color:#fff;box-shadow:0 0 0 4px ${color}}
.open svg{width:24px;height:24px}
.open span{display:none}
.face{object-fit:cover;border-radius:50%;flex:none;display:block}
@media(min-width:900px) and (pointer:fine){.open{display:flex;align-items:center;gap:8px;width:auto;height:48px;border-radius:24px;padding:0 18px 0 14px}.open span{display:inline;font-weight:600;white-space:nowrap}}
.bubble{display:none;position:absolute;bottom:calc(100% + 10px);${side}:0;width:max-content;max-width:min(280px,calc(100vw - 48px));align-items:center;background:#fff;border:1px solid #dfe2e6;border-radius:14px;border-bottom-${side}-radius:4px;box-shadow:0 6px 24px rgb(0 0 0/.18)}
.bubble.up{display:flex;animation:up .25s ease-out}
.bubble.try{display:flex;visibility:hidden}
@keyframes up{from{opacity:0;transform:translateY(8px)}}
.bubble button:first-child{flex:1;min-height:48px;padding:10px 0 10px 16px;text-align:left;font-weight:500;overflow-wrap:anywhere}
.bubble .x svg{width:14px;height:14px}.bubble .x{color:#5b616a}.bubble .x:focus-visible{outline-color:${color}}
.on .bubble,.away .bubble{display:none}
.panel{display:none;flex-direction:column;width:min(370px,calc(100vw - 36px));height:min(560px,calc(100vh - 36px));height:min(560px,calc(100dvh - 36px));background:#fff;border-radius:14px;box-shadow:0 12px 44px rgb(0 0 0/.26);overflow:hidden}
.on .panel{display:flex}.on .open{display:none}
header{flex:none;display:flex;align-items:center;gap:8px;padding:10px 8px 10px 16px;background:${color};color:${ink}}
header .face{width:40px;height:40px;border:2px solid #fff}
header b{flex:1;font-weight:600;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
header small{display:block;font-size:12px;font-weight:400;opacity:.82}
.x{width:44px;height:44px;flex:none;display:grid;place-items:center;border-radius:8px}.x svg{width:18px;height:18px}
.x:focus-visible{outline-color:${ink}}
.log{flex:1;overflow-y:auto;overscroll-behavior:contain;padding:16px;display:flex;flex-direction:column;gap:10px}
.m{max-width:86%;padding:9px 12px;border-radius:12px;background:#f1f2f4;white-space:pre-wrap;overflow-wrap:anywhere;align-self:flex-start}
.m a{color:inherit;text-decoration:underline}
.pic{position:relative;margin-left:38px;max-width:calc(90% - 38px)}.pic .face{position:absolute;left:-38px;top:0;width:30px;height:30px}
.me{align-self:flex-end;background:${color};color:${ink}}
.err{background:#fdecec;color:#8a1c1c}
.wait{display:flex;gap:4px;padding:14px}.wait i{width:6px;height:6px;border-radius:50%;background:#80868f;animation:b 1s infinite alternate}.wait i:nth-child(2){animation-delay:.2s}.wait i:nth-child(3){animation-delay:.4s}
@keyframes b{to{opacity:.25}}
@media(prefers-reduced-motion:reduce){.wait i,.bubble.up{animation:none}.open{transition:none!important}}
.sug{display:flex;flex-direction:column;align-items:flex-start;gap:6px}.in{margin-left:38px}
.sug button{border:1px solid #cfd3d8;border-radius:10px;padding:10px 12px;min-height:44px;text-align:left}.sug button:hover{background:#f6f7f8}
form{flex:none;display:flex;align-items:flex-end;gap:8px;padding:10px 12px;border-top:1px solid #e4e6e9}
.mail{border:1px solid #dfe2e6;border-radius:12px;padding:10px;flex-wrap:wrap}
.mail label{width:100%;font-size:13.5px;color:#444}
.text,input{flex:1;min-width:0;min-height:44px;max-height:120px;border:1px solid #b9bec5;border-radius:10px;padding:9px 11px;background:#fff;color:#1a1a1a;font-size:16px}
.text{overflow-y:auto;white-space:pre-wrap;overflow-wrap:anywhere;cursor:text;-webkit-user-select:text;user-select:text}
.text:empty::before{content:attr(data-hint);color:#6a7079;pointer-events:none}input::placeholder{color:#6a7079}
.go{min-height:44px;padding:0 14px;border-radius:10px;background:${color};color:${ink};font-weight:600}
.go:disabled{opacity:.55;cursor:default}
.note{flex:none;margin:0;padding:0 14px 10px;font-size:11.5px;color:#666c75}
button,a,.text,input{touch-action:manipulation;-webkit-tap-highlight-color:transparent}
@media ${phone}{:host{bottom:max(12px,env(safe-area-inset-bottom));${side}:12px}
.open{width:44px;height:44px;transition:transform .2s,opacity .2s}.open svg{width:21px;height:21px}
.away .open:not(:focus-visible){transform:translateY(72px);opacity:0;pointer-events:none}
.on{position:fixed;inset:0;background:#fff}.on .panel{width:100%;height:100%;border-radius:0;box-shadow:none}
.m{font-size:16px}
header{padding-top:max(10px,env(safe-area-inset-top));padding-left:max(16px,env(safe-area-inset-left));padding-right:max(8px,env(safe-area-inset-right))}
.panel>form{padding-left:max(12px,env(safe-area-inset-left));padding-right:max(12px,env(safe-area-inset-right))}
.note{padding-bottom:max(10px,env(safe-area-inset-bottom))}
.typing .note{display:none}}
/* With its bars folded away, Safari on an iPhone keeps taps on the lowest 44px for itself. */
@supports (-webkit-touch-callout:none){@media ${phone}{:host{bottom:max(48px,env(safe-area-inset-bottom))}}}
@media print{:host{display:none}}`

  const host = d.createElement('div')
  host.setAttribute('data-tiffin-private', '')
  const root = host.attachShadow({ mode: 'open' })
  // Safari before 16.4 can't make a style sheet this way.
  try {
    const sheet = new CSSStyleSheet()
    sheet.replaceSync(css)
    root.adoptedStyleSheets = [sheet]
  } catch {
    const style = d.createElement('style')
    style.textContent = css
    root.append(style)
  }
  const el = (tag, props, ...kids) => {
    const n = Object.assign(d.createElement(tag), props)
    n.append(...kids)
    return n
  }
  const icon = path => {
    const s = d.createElementNS('http://www.w3.org/2000/svg', 'svg')
    for (const [k, v] of Object.entries({ viewBox: '0 0 24 24', fill: 'none', stroke: 'currentColor', 'stroke-width': 2, 'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'aria-hidden': 'true' })) s.setAttribute(k, v)
    const p = d.createElementNS('http://www.w3.org/2000/svg', 'path')
    p.setAttribute('d', path)
    s.append(p)
    return s
  }

  // The face at the top of the chat and beside what the assistant says. Where it can't
  // load, all looks as it does without one.
  const face = () => {
    if (!c.face) return []
    const n = el('img', { className: 'face', src: c.face, alt: '', width: 40, height: 40, draggable: false })
    n.addEventListener('error', () => { n.parentElement?.classList.remove('pic'); sug?.classList.remove('in'); n.remove() })
    return [n]
  }
  const open = el('button', { className: 'open', type: 'button', ariaLabel: 'Ask a question' }, icon('M21 12a8 8 0 0 1-8 8H4l1.8-3.2A8 8 0 1 1 21 12z'), el('span', { textContent: 'Ask a question' }))
  const close = el('button', { className: 'x', type: 'button', ariaLabel: 'Close' }, icon('M6 6l12 12M18 6L6 18'))
  const log = el('div', { className: 'log', role: 'log', tabIndex: 0, ariaLabel: 'Conversation' })
  // Not a textarea: Chrome on an iPhone puts its bar for passwords, cards and
  // addresses over the keyboard of every form field, and a question needs none.
  const text = el('div', { className: 'text', role: 'textbox', tabIndex: 0, ariaLabel: 'Your question', ariaMultiLine: 'true', enterKeyHint: 'send' })
  text.dataset.hint = 'Your question'
  try { text.contentEditable = 'plaintext-only' } catch { text.contentEditable = 'true' }
  const go = el('button', { className: 'go', type: 'submit', textContent: 'Send' })
  const form = el('form', {}, text, go)
  const panel = el('div', { className: 'panel', role: 'dialog', ariaLabel: c.name },
    el('header', {}, ...face(), el('b', {}, c.name, el('small', { textContent: c.tagline })), close), log, form,
    el('p', { className: 'note', textContent: 'Conversations are saved so we can help and improve.' }))
  const box = el('div', {}, panel, open)
  let offered // the form that asks for an email address
  root.append(box)

  // A phone's keyboard covers the page without resizing it, and iOS scrolls
  // the page to the field: while someone types, the chat is exactly the part
  // of the screen that is left. Zoomed in, it stays as it is.
  const view = window.visualViewport
  const typing = () => root.activeElement === text || root.activeElement?.tagName === 'INPUT'
  const fit = () => {
    const on = box.classList.contains('on') && small.matches && touch.matches && typing() && view && view.scale < 1.05
    const end = log.scrollHeight - log.scrollTop - log.clientHeight < 40
    box.classList.toggle('typing', !!on)
    for (const [k, v] of [['margin-top', 'offsetTop'], ['height', 'height']]) on ? panel.style.setProperty(k, view[v] + 'px') : panel.style.removeProperty(k)
    if (root.activeElement?.type === 'email') offered.scrollIntoView({ block: 'nearest' })
    else if (end) log.scrollTop = log.scrollHeight
  }
  view?.addEventListener('resize', fit)
  view?.addEventListener('scroll', fit)
  root.addEventListener('focusin', fit)
  root.addEventListener('focusout', () => setTimeout(fit))
  // Pressing a button leaves the text box in use. Were it to lose focus, the
  // chat would change size under the finger and the tap on Send would miss.
  panel.addEventListener('mousedown', e => { if (e.target.closest('button,a')) e.preventDefault() })
  // The page behind a chat that fills the screen doesn't scroll with it.
  const page = d.documentElement
  let was
  const hold = () => {
    const on = box.classList.contains('on') && small.matches
    if (on === (was !== undefined)) return
    if (on) { was = page.style.overflow; page.style.setProperty('overflow', 'hidden') }
    else { page.style.setProperty('overflow', was); was = undefined }
    panel.ariaModal = on ? 'true' : null
  }
  small.addEventListener('change', () => { hold(); fit() })
  // An emptied box can keep a line break, which would hide its hint.
  text.addEventListener('input', () => { if (!text.innerText.trim() && text.innerText.length < 2) text.replaceChildren() })
  text.addEventListener('paste', e => {
    if (text.contentEditable === 'plaintext-only') return
    e.preventDefault()
    d.execCommand('insertText', false, e.clipboardData.getData('text/plain'))
  })

  // The conversation stays with the tab while the visitor moves between pages.
  const key = 'tiffin-desk'
  let state = { log: [] }
  try { state = JSON.parse(sessionStorage.getItem(key)) || state } catch {}
  const save = () => { try { sessionStorage.setItem(key, JSON.stringify(state)) } catch {} }

  // Paths and addresses of this site in an answer become links. The last part
  // takes whole words, so "and/or" is not a path (a lookbehind would stop the
  // whole script in Safari before 16.4).
  const linked = s => s.split(/(https?:\/\/[^\s)]+|\/[a-z0-9][\w/-]*|[\w/.]+)/i).map((p, i) => {
    if (i % 2 === 0 || !/^(?:https?:\/\/|\/[a-z0-9])/i.test(p)) return p
    let u
    try { u = new URL(p.replace(/[.,;:!?]+$/, ''), location.origin) } catch { return p }
    if (u.origin !== location.origin) return p
    const tail = p.match(/[.,;:!?]+$/)?.[0] || ''
    const f = d.createDocumentFragment()
    f.append(el('a', { href: u.pathname, textContent: p.slice(0, p.length - tail.length) }), tail)
    return f
  })
  const say = (who, s, cls) => {
    const pic = who === 'me' ? [] : face()
    const n = el('div', { className: 'm ' + (who === 'me' ? 'me' : cls || '') + (pic.length ? ' pic' : '') }, ...pic, ...(who === 'me' ? [s] : linked(s)))
    log.append(n)
    log.scrollTop = log.scrollHeight
    return n
  }
  // Each message carries a number that took this page a little work to find,
  // which scripts that only post messages don't have (proof.go). It is looked
  // for in the background from when the chat opens; nobody sees or waits for it.
  // An automated browser says so itself, and gets none.
  const work = async () => {
    if (navigator.webdriver) return ''
    const { pass, bits } = await (await fetch('/_tiffin/desk/pass', { cache: 'no-store' })).json()
    const enc = new TextEncoder()
    const hit = async n => new DataView(await crypto.subtle.digest('SHA-256', enc.encode(pass + n))).getUint32(0) >>> (32 - bits) === 0
    for (let n = 0; ; n += 256) {
      const at = (await Promise.all(Array.from({ length: 256 }, (_, i) => hit(n + i)))).indexOf(true)
      if (at >= 0) return pass + ':' + (n + at)
    }
  }
  let next
  const prepare = () => next = next || work().catch(() => '')
  const proof = () => { const p = prepare(); next = 0; return p }
  const post = async (path, body) => {
    const send = async () => fetch('/_tiffin/desk/' + path, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ chat: state.chat, page: location.pathname, ...body, proof: await proof() }) })
    let r = await send()
    // The one in hand had grown old, or the box restarted.
    if (r.status === 428) r = await send()
    if (r.status === 428) track('Front desk check failed')
    const j = await r.json().catch(() => ({}))
    prepare()
    if (!r.ok) throw Error(j.error || 'Sorry, something went wrong on our side. Please try again.')
    state.chat = j.chat
    return j
  }
  const problem = e => e instanceof TypeError ? "It looks like you're offline. Please check your connection and try again." : e.message

  const offer = pending => {
    if (state.email || offered?.isConnected) return
    const mail = el('input', { type: 'email', required: true, autocomplete: 'email', placeholder: 'you@example.com', id: 'mail' })
    const send = el('button', { className: 'go', type: 'submit', textContent: 'Send' })
    const label = el('label', { htmlFor: 'mail', textContent: 'Where should we send our reply?' })
    offered = el('form', { className: 'mail' }, label, mail, send)
    offered.addEventListener('submit', async e => {
      e.preventDefault()
      send.disabled = true
      try {
        const j = await post('contact', { email: mail.value, text: pending })
        mail.blur()
        offered.remove()
        say('desk', j.reply)
        state.email = 1
        state.log.push(['desk', j.reply])
        save()
        track('Left an email at the front desk')
      } catch (e) {
        send.disabled = false
        label.textContent = problem(e)
      }
    })
    log.append(offered)
    log.scrollTop = log.scrollHeight
  }
  const track = (n, p) => { try { window.tiffin?.track?.(n, p) } catch {} }

  const toEnd = () => { const at = getSelection(); at.selectAllChildren(text); at.collapseToEnd() }
  let busy, sug
  const ask = async q => {
    q = q.trim()
    if (!q || busy) return
    busy = go.disabled = true
    sug?.remove()
    text.replaceChildren()
    // The keyboard makes room for the answer.
    if (touch.matches) text.blur()
    if (!state.log.length) track('Asked the front desk')
    const mine = say('me', q)
    const pic = face()
    const wait = el('div', { className: 'm wait' + (pic.length ? ' pic' : ''), ariaLabel: 'Writing' }, ...pic, el('i'), el('i'), el('i'))
    log.append(wait)
    log.scrollTop = log.scrollHeight
    try {
      const j = await post('chat', { text: q })
      wait.remove()
      say('desk', j.reply)
      state.log.push(['me', q], ['desk', j.reply])
      state.log = state.log.slice(-60)
      if (j.offer) offer()
      // An answer longer than the screen is read from its start.
      log.scrollTop = Math.min(log.scrollHeight, mine.offsetTop - log.offsetTop - 12)
      save()
    } catch (e) {
      wait.remove()
      say('desk', problem(e), 'err')
      text.textContent = q
      if (root.activeElement === text) toEnd()
    }
    busy = go.disabled = false
  }
  form.addEventListener('submit', e => { e.preventDefault(); ask(text.innerText) })
  text.addEventListener('keydown', e => {
    // The page's own shortcuts stay out of what is typed here.
    e.stopPropagation()
    if (e.key === 'Escape' && !e.isComposing) return show(false)
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); ask(text.innerText) }
  })

  let begun
  const show = on => {
    drop()
    box.className = on ? 'on' : ''
    hold()
    fit()
    host.style.removeProperty('bottom')
    state.open = on
    save()
    if (!on) { later(); return open.focus({ preventScroll: true }) }
    if (!begun) {
      begun = 1
      say('desk', c.greeting)
      for (const [who, s] of state.log) say(who, s)
      if (!state.log.length && c.suggestions?.length) {
        sug = el('div', { className: 'sug' + (c.face ? ' in' : '') }, ...c.suggestions.map(s => {
          const b = el('button', { type: 'button', textContent: s })
          b.addEventListener('click', () => ask(s))
          return b
        }))
        log.append(sug)
      }
    }
    prepare()
    // On a touch screen the keyboard waits until someone wants to type.
    touch.matches ? close.focus({ preventScroll: true }) : text.focus()
  }
  const enter = from => { show(true); track('Opened the front desk', { from }) }
  open.addEventListener('click', () => enter('button'))
  // A link to #ask, in a footer or beside a price, opens the chat. Where the
  // chat is hidden it stays a link: /#ask opens it on the home page.
  d.addEventListener('click', e => {
    const a = e.target.closest?.('a[href*="#ask"]')
    if (!a || a.hash !== '#ask' || a.origin !== location.origin || host.hidden || e.metaKey || e.ctrlKey || e.shiftKey) return
    e.preventDefault()
    e.stopPropagation()
    if (!box.classList.contains('on')) enter('link')
  }, true)
  close.addEventListener('click', () => show(false))
  root.addEventListener('keydown', e => { if (e.key === 'Escape') { e.stopPropagation(); show(false) } })

  // Above whatever the page keeps at the bottom of the window (a buy bar, a
  // "next question" bar, a cookie notice), never on top of it.
  const clear = () => {
    host.style.removeProperty('bottom')
    if (box.classList.contains('on') || host.hidden) return
    let up = 0
    for (let i = 0; i < 3; i++) {
      const r = box.getBoundingClientRect()
      const bar = [[r.left, r.bottom], [r.right, r.bottom], [r.left, r.top], [r.right, r.top], [(r.left + r.right) / 2, (r.top + r.bottom) / 2]]
        .flatMap(([x, y]) => d.elementsFromPoint(Math.min(Math.max(x, 1), innerWidth - 1), Math.min(y, innerHeight - 1)))
        .filter(n => n !== host).map(n => {
          for (; n && n !== d.body && n !== d.documentElement; n = n.parentElement) if (/fixed|sticky/.test(getComputedStyle(n).position)) return n.getBoundingClientRect()
        }).find(b => b && b.top > innerHeight / 2 && b.height < innerHeight / 2)
      if (!bar) return
      up = innerHeight - bar.top + 12
      if (up > innerHeight * .6) return
      host.style.setProperty('bottom', up + 'px')
    }
  }
  // A phone page that can't scroll gives no way to reach a button or field
  // under this one, so there it sits higher.
  const control = 'a[href],button,input,select,textarea,summary,label,[role=button],[role=tab],[role=slider],[contenteditable]'
  const covers = () => {
    const r = open.getBoundingClientRect()
    return [[r.left, r.top], [r.right, r.top], [r.left, r.bottom], [r.right, r.bottom], [(r.left + r.right) / 2, (r.top + r.bottom) / 2]].some(([x, y]) =>
      d.elementsFromPoint(Math.min(Math.max(x, 1), innerWidth - 1), Math.min(y, innerHeight - 1)).find(n => n !== host)?.closest(control))
  }
  const lift = () => {
    if (box.classList.contains('on') || host.hidden || !small.matches || !touch.matches || page.scrollHeight - innerHeight > 60 || !covers()) return
    const was = host.style.bottom, from = innerHeight - host.getBoundingClientRect().bottom
    for (const up of [56, 112, 168]) {
      host.style.setProperty('bottom', from + up + 'px')
      if (!covers()) return
    }
    host.style.setProperty('bottom', was)
  }
  // On a phone the button steps aside only for the keyboard. It never leaves
  // because of a scroll or what lies under it: a button that goes away as a
  // finger comes down is a dead one. Screen readers reach it all the same.
  const aside = () => {
    if (box.classList.contains('on')) return
    const n = d.activeElement
    const typing = small.matches && touch.matches && (n?.isContentEditable || n?.tagName === 'TEXTAREA'
      || n?.tagName === 'INPUT' && !/^(button|checkbox|color|file|image|radio|range|reset|submit)$/.test(n.type))
    // Nor does the bubble leave because of a scroll or while it is pressed.
    // Someone using what lies under it gets it out of the way.
    const using = Date.now() - moved > 1000 && !bubble.contains(root.activeElement) && over()
    if (bubble.classList.contains('up') && (typing || using)) drop()
    box.classList.toggle('away', !!typing)
  }

  // Once per visitor, after a while on a page, a bubble by the button asks a
  // question people have, so they learn that the chat is there. It waits
  // while someone types or scrolls, for a dialog, and for room that covers no
  // button or field; it stays away from checkouts. In a test half the visitors
  // don't get it, and are noted at the same moment as those who do.
  const bubble = el('div', { className: 'bubble', role: 'group', ariaLabel: 'A question you can ask' })
  const seen = 'tiffin-desk-bubble'
  const drop = () => { bubble.classList.remove('up'); clearTimeout(gone) }
  const over = () => {
    const r = bubble.getBoundingClientRect()
    if (r.left < 0 || r.top < 0) return true
    for (let x = r.left + 4; x < r.right; x += 24) for (let y = r.top + 4; y < r.bottom; y += 14) {
      const n = d.elementsFromPoint(x, y).find(n => n !== host), a = n?.closest('a[href]')
      // A link in a text may lie under it; one that is a button or a menu may not.
      if (n?.closest('button,input,select,textarea,summary,[role=button],[contenteditable],iframe') || a && getComputedStyle(a).display !== 'inline') return true
    }
    return false
  }
  let gone, tries = 0, moved = 0
  const offerBubble = () => {
    try { if (localStorage.getItem(seen)) return } catch { return }
    if (begun || state.log.length || tries++ > 90) return
    const wait = () => setTimeout(offerBubble, 2000)
    if (d.hidden || host.hidden || /(^|\/)(checkout|cart|pay|payment|buy|order|thanks?|thank-you|success|login|sign-?in|sign-?up|account)(\/|$)/i.test(location.pathname)
      || /^(INPUT|TEXTAREA|SELECT|IFRAME)$/.test(d.activeElement?.tagName) || d.activeElement?.isContentEditable
      || Date.now() - moved < 1500 || d.querySelector('dialog[open],[aria-modal=true]')) return wait()
    aside()
    bubble.classList.add('try')
    const no = box.classList.contains('away') || over()
    bubble.classList.remove('try')
    if (no) return wait()
    try { localStorage.setItem(seen, '1') } catch { return }
    if (c.bubbleTest && Math.random() < .5) return track('Chat bubble held back')
    bubble.classList.add('up')
    track('Chat bubble shown')
    gone = setTimeout(drop, 15000)
  }
  if (c.bubble) {
    const q = el('button', { type: 'button', textContent: c.bubble })
    const no = el('button', { className: 'x', type: 'button', ariaLabel: 'Dismiss' }, icon('M6 6l12 12M18 6L6 18'))
    // The question is ready to send, or to change.
    q.addEventListener('click', () => { enter('bubble'); text.textContent = c.bubble; if (!touch.matches) toEnd() })
    no.addEventListener('click', () => { drop(); track('Chat bubble dismissed') })
    // Someone reading it, or on it with the keyboard, keeps it.
    bubble.addEventListener('pointerenter', () => clearTimeout(gone))
    bubble.addEventListener('pointerleave', () => { clearTimeout(gone); gone = setTimeout(drop, 8000) })
    bubble.addEventListener('focusin', () => clearTimeout(gone))
    bubble.append(q, no)
    box.prepend(bubble)
    setTimeout(offerBubble, 8000)
  }
  let soon
  const later = () => { clearTimeout(soon); soon = setTimeout(() => { clear(); lift(); aside() }, 150) }
  const place = () => { host.hidden = hidden(); later() }
  place()
  addEventListener('scroll', () => { moved = Date.now(); later() }, { passive: true })
  d.addEventListener('focusin', later)
  d.addEventListener('focusout', later)
  addEventListener('resize', later)
  // Bars that open later: after an answer is picked, or once a page has loaded its data.
  d.addEventListener('click', () => setTimeout(later, 250), { passive: true })
  setTimeout(later, 1500)
  for (const k of ['pushState', 'replaceState']) {
    const orig = history[k]
    history[k] = function (...a) { const r = orig.apply(this, a); place(); return r }
  }
  addEventListener('popstate', place)
  d.body.append(host)
  if (location.hash === '#ask' && !host.hidden) enter('link')
  else if (state.open && !small.matches) show(true)
})()
