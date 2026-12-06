// The parts every screen uses: talking to the app, moving between screens,
// Back, sheets, messages, covers and long lists.
//
// Nothing here loads a new page. Screens stay in the document while they're
// open, so going back shows the same one, where it was left.
(function () {
  'use strict';
  const Ink = window.Ink = {};
  const $ = (sel, root) => (root || document).querySelector(sel);
  const $$ = (sel, root) => Array.from((root || document).querySelectorAll(sel));
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

  // ---- small helpers
  const ESC = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };
  const esc = (s) => String(s == null ? '' : s).replace(/[&<>"']/g, (c) => ESC[c]);
  function el(html) {
    const t = document.createElement('template');
    t.innerHTML = html.trim();
    return document.adoptNode(t.content.firstElementChild); // out of the template
  }
  const num = (n) => Number(n || 0).toLocaleString('en-US');
  const many = (n, one) => `${num(n)} ${one}${n === 1 ? '' : 's'}`;
  const clamp = (v, lo, hi) => Math.max(lo, Math.min(hi, v));
  function set(node, text) { // changes nothing that's already right
    if (node.textContent !== text) node.textContent = text;
  }
  function attr(node, name, value) {
    if (value == null || value === false) { if (node.hasAttribute(name)) node.removeAttribute(name); } else if (node.getAttribute(name) !== String(value)) node.setAttribute(name, value);
  }
  function ago(t) {
    const at = typeof t === 'number' ? t : Date.parse(t);
    if (!(at > 0)) return '';
    const min = Math.floor((Date.now() - at) / 60000);
    if (min < 1) return 'just now';
    if (min < 60) return `${min} min ago`;
    const h = Math.floor(min / 60);
    if (h < 24) return `${h} ${h === 1 ? 'hour' : 'hours'} ago`;
    const d = Math.floor(h / 24);
    return d < 30 ? `${d} ${d === 1 ? 'day' : 'days'} ago` : new Date(at).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' });
  }
  function size(bytes) {
    const mb = (bytes || 0) / 1048576;
    return mb >= 1024 ? `${(mb / 1024).toFixed(1)} GB` : mb >= 10 ? `${Math.round(mb)} MB` : `${mb.toFixed(1)} MB`;
  }
  function again(node, cls) { // plays an animation, even if it just played
    node.classList.remove(cls);
    void node.offsetWidth;
    node.classList.add(cls);
    node.addEventListener('animationend', (e) => { if (e.target === node) node.classList.remove(cls); }, { once: true });
  }

  const store = {
    get(k, fallback) { try { const v = localStorage.getItem(k); return v == null ? fallback : JSON.parse(v); } catch (e) { return fallback; } },
    set(k, v) { try { localStorage.setItem(k, JSON.stringify(v)); } catch (e) { /* full, or off */ } },
    text(k) { try { return localStorage.getItem(k) || ''; } catch (e) { return ''; } },
    put(k, v) { try { if (v) localStorage.setItem(k, v); else localStorage.removeItem(k); } catch (e) { /* as above */ } },
  };

  const ICONS = {
    search: 'M11 4a7 7 0 1 0 0 14a7 7 0 0 0 0-14zM16 16l4.5 4.5',
    filter: 'M4 6h16M7 12h10M10 18h4',
    gear: 'M4 7h9M17 7h3M4 17h3M11 17h9M15 5a2 2 0 1 0 0 4a2 2 0 0 0 0-4zM9 15a2 2 0 1 0 0 4a2 2 0 0 0 0-4z',
    back: 'M15 5l-7 7l7 7', next: 'M9 5l7 7l-7 7', down2: 'M5 9l7 7l7-7', up2: 'M5 15l7-7l7 7',
    more: 'M5 12h.01M12 12h.01M19 12h.01', x: 'M6 6l12 12M18 6L6 18', check: 'M5 12.5l4.5 4.5L19 7.5',
    down: 'M12 4v11M7 10.5l5 5l5-5M5 20h14', plus: 'M12 5v14M5 12h14', minus: 'M5 12h14',
    list: 'M9 6h11M9 12h11M9 18h11M4.5 6h.01M4.5 12h.01M4.5 18h.01',
    phones: 'M4 15v-3a8 8 0 0 1 16 0v3M4 14h3v6H5a1 1 0 0 1-1-1zM20 14h-3v6h2a1 1 0 0 0 1-1z',
    play: 'M8 5.5v13l10.5-6.5z', pause: 'M9 5v14M15 5v14', spin: 'M12 4a8 8 0 1 1-8 8',
    library: 'M4 4h4v16H4zM8 4h4v16H8zM13.5 5.5l3.5-1l4 15l-3.5 1z',
    updates: 'M20 11a8 8 0 0 0-14-4.5L4 8.5M4 4v4.5h4.5M4 13a8 8 0 0 0 14 4.5l2-2M20 20v-4.5h-4.5',
    discover: 'M12 3a9 9 0 1 0 0 18a9 9 0 0 0 0-18zM15.5 8.5l-2 5l-5 2l2-5z',
  };
  const icon = (name, cls) => `<svg class="ic${cls ? ' ' + cls : ''}" viewBox="0 0 24 24" aria-hidden="true"><path d="${ICONS[name]}"/></svg>`;
  function setIcon(node, name) { attr($('path', node), 'd', ICONS[name]); }

  // What goes in an action's button: its name, and an icon for the commonest.
  const ACTS = { Download: 'down', 'Check for new': 'updates', 'Try again': 'updates', Resume: 'play', 'Resume all': 'play', Pause: 'pause', 'Pause all': 'pause' };
  const actHTML = (label) => {
    const name = ACTS[label] || (/^Retry/.test(label) ? 'updates' : '');
    return `${name ? icon(name, 's') : ''}<span>${esc(label)}</span>`;
  };
  function act(node, label) {
    if (node.dataset.label === label) return;
    node.dataset.label = label;
    node.innerHTML = actHTML(label);
  }

  // Runs the handler named by the data-do of what was tapped.
  function taps(root, acts) {
    root.addEventListener('click', (e) => {
      const b = e.target.closest('[data-do]');
      if (b && root.contains(b) && acts[b.dataset.do]) acts[b.dataset.do](b, e);
    });
  }

  // ---- a wide desktop window
  // It has a sidebar, menus and dialogs. A narrower one, and every phone,
  // has the phone's layout.
  const desktop = !window.NovelBridge;
  let isWide = desktop && innerWidth > 820;
  document.documentElement.classList.toggle('desktop', desktop);
  document.documentElement.classList.toggle('wide', isWide);
  const wide = () => isWide;

  // ---- talking to the app
  async function call(group, name, args) {
    for (let i = 0; i < 100 && !(window.go && window.go.main && window.go.main.App); i++) await sleep(30);
    const app = window.go && window.go.main && window.go.main[group];
    if (!app || typeof app[name] !== 'function') throw new Error('This version of the app can’t do that.');
    try {
      return await app[name](...args);
    } catch (e) {
      const m = String((e && (e.message || e)) || 'Something went wrong').replace(/^Error:\s*/, '');
      throw new Error(m.charAt(0).toUpperCase() + m.slice(1));
    }
  }
  const api = (name, ...args) => call('App', name, args);
  const manga = (name, ...args) => call('MangaApp', name, args);

  // Events from the app, and between the screens.
  const hooks = {};
  const on = (name, fn) => { (hooks[name] = hooks[name] || []).push(fn); };
  // The same, for something that can go away. Returns what stops it.
  const hook = (name, fn) => { on(name, fn); return () => { hooks[name] = hooks[name].filter((f) => f !== fn); }; };
  const emit = (name, data) => { (hooks[name] || []).forEach((fn) => { try { fn(data); } catch (e) { console.error(e); } }); };
  async function fromApp(event, fn) {
    for (let i = 0; i < 400 && !(window.runtime && window.runtime.EventsOn); i++) await sleep(30);
    if (!window.runtime || !window.runtime.EventsOn) return;
    window.runtime.EventsOn(event, (d) => {
      if (typeof d === 'string') { try { d = JSON.parse(d); } catch (e) { /* not JSON */ } }
      fn(d || {});
    });
  }

  // ---- theme
  const lightMode = matchMedia('(prefers-color-scheme: light)');
  const themeOf = (t) => (t === 'light' || t === 'sepia' || t === 'dark' ? t : lightMode.matches ? 'light' : 'dark');
  // Style: Midnight (blue-black and gold) or Paper (black and white).
  const styleOf = () => (store.text('ink-style') === 'paper' ? 'paper' : 'midnight');
  function applyTheme() {
    document.documentElement.dataset.theme = themeOf(store.text('na-theme'));
    document.documentElement.dataset.style = styleOf();
    emit('theme');
    bars();
  }
  lightMode.addEventListener('change', applyTheme);

  // ---- colours from covers
  const CLOTH = ['#1F4E79', '#8C2F39', '#2C6148', '#85560F', '#633A78', '#3A5568'];
  const TINTS = { dark: [0.27, 0.052], light: [0.93, 0.022], sepia: [0.89, 0.034] };
  const toLinear = (v) => (v <= 0.04045 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4));
  const fromLinear = (v) => (v <= 0.0031308 ? v * 12.92 : 1.055 * Math.pow(v, 1 / 2.4) - 0.055);
  function oklab(r, g, b) { // 0–255
    r = toLinear(r / 255); g = toLinear(g / 255); b = toLinear(b / 255);
    const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
    const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
    const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
    return [0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s, 1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s, 0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s];
  }
  function oklch(L, C, hue) { // to #rrggbb, as colourful as a screen can show
    const h = (hue * Math.PI) / 180;
    for (let c = C; ; c -= 0.004) {
      const a = Math.max(0, c) * Math.cos(h), b = Math.max(0, c) * Math.sin(h);
      const l = Math.pow(L + 0.3963377774 * a + 0.2158037573 * b, 3);
      const m = Math.pow(L - 0.1055613458 * a - 0.0638541728 * b, 3);
      const s = Math.pow(L - 0.0894841775 * a - 1.291485548 * b, 3);
      const rgb = [4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s, -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s, -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s];
      if (c <= 0 || rgb.every((v) => v > -0.0005 && v < 1.0005)) {
        return '#' + rgb.map((v) => Math.round(255 * fromLinear(clamp(v, 0, 1))).toString(16).padStart(2, '0')).join('');
      }
    }
  }
  const hueOfHex = (hex) => {
    const n = parseInt(hex.slice(1), 16), [, a, b] = oklab(n >> 16, (n >> 8) & 255, n & 255);
    return (Math.atan2(b, a) * 180) / Math.PI;
  };
  // The strongest colour in each cover picture that's been seen.
  const hues = store.get('ink-hues', {});
  let huesTimer = 0;
  function findHue(img, key) {
    if (key in hues) return false;
    let hue = null;
    try {
      const c = document.createElement('canvas'), n = 24;
      c.width = c.height = n;
      const g = c.getContext('2d', { willReadFrequently: true });
      g.drawImage(img, 0, 0, n, n);
      const d = g.getImageData(0, 0, n, n).data, bins = new Array(24).fill(0);
      for (let i = 0; i < d.length; i += 4) {
        const [L, a, b] = oklab(d[i], d[i + 1], d[i + 2]), ch = Math.hypot(a, b);
        if (L > 0.15 && L < 0.95) bins[Math.floor(((Math.atan2(b, a) / Math.PI + 1) * 12)) % 24] += ch;
      }
      const near = bins.map((v, i) => v + 0.6 * (bins[(i + 1) % 24] + bins[(i + 23) % 24]));
      const best = near.indexOf(Math.max(...near));
      if (bins.reduce((t, v) => t + v, 0) > n * n * 0.01) hue = Math.round((best + 0.5) * 15 - 180);
    } catch (e) { return false; } // a picture from a site can't be read
    hues[key] = hue;
    clearTimeout(huesTimer);
    huesTimer = setTimeout(() => {
      const keys = Object.keys(hues);
      keys.slice(0, Math.max(0, keys.length - 600)).forEach((k) => delete hues[k]);
      store.set('ink-hues', hues);
    }, 1500);
    return hue != null;
  }
  function look(b) { // { cloth, hue } for a book
    if (b.cover && hues[b.cover] != null) return { cloth: oklch(0.42, 0.09, hues[b.cover]), hue: hues[b.cover] };
    let h = 0;
    for (const c of String(b.title || b.slug || '')) h = (h * 31 + c.codePointAt(0)) >>> 0;
    const cloth = CLOTH[h % CLOTH.length];
    return { cloth, hue: hueOfHex(cloth) };
  }
  const tintCache = {};
  function tint(node, b) {
    if (!b) return;
    const { hue } = look(b);
    const t = tintCache[hue] || (tintCache[hue] = Object.keys(TINTS).map((k) => ['--hue-' + k, oklch(TINTS[k][0], TINTS[k][1], hue)]));
    if (node.dataset.hue === String(hue)) return;
    node.dataset.hue = hue;
    t.forEach(([k, v]) => node.style.setProperty(k, v));
  }

  // ---- covers
  const ribbonAt = (b) => (b.read ? -(100 - (12 + (66 * Math.min(b.read, b.total)) / Math.max(1, b.total))) : -100).toFixed(1) + '%';
  const laterRibbons = new Map(); // moved while a reader covered them
  function ribbon(node, b) {
    const to = '0 ' + ribbonAt(b);
    if (node.style.translate && layers.length) laterRibbons.set(node, to);
    else node.style.translate = to;
  }
  function cover(b, cls) {
    const c = el(`<span class="cv ${cls || ''}" aria-hidden="true"><b></b><img alt="" decoding="async" loading="lazy" hidden><em hidden>Manga</em><span class="rib"></span></span>`);
    const img = $('img', c);
    img.addEventListener('load', () => {
      c.classList.add('pic');
      if (findHue(img, img.getAttribute('src'))) emit('hue', img.getAttribute('src'));
    });
    img.addEventListener('error', () => { c.classList.remove('pic'); img.hidden = true; });
    paintCover(c, b);
    return c;
  }
  function paintCover(c, b) {
    const img = $('img', c), src = b.cover || '';
    c.style.setProperty('--cloth', look(b).cloth);
    set($('b', c), b.title || '');
    if ((img.getAttribute('src') || '') !== src) {
      c.classList.remove('pic');
      img.hidden = !src;
      attr(img, 'src', src || null);
    }
    $('em', c).hidden = b.kind !== 'manga';
    ribbon($('.rib', c), b);
  }

  // ---- long lists
  // Rows have one height, so only those near the screen need to exist. The
  // phone scrolls by itself, and a fast fling goes thousands of pixels
  // before the page hears of it, so how many are ready depends on speed,
  // not on the size of the screen, and most of them are ahead. A row that's
  // left behind is used again at the other end: building rows, or moving
  // them about in the page, is slow enough to notice.
  const AHEAD = 4800, BEHIND = 1200; // pixels
  let rowHeight = 0;
  function measureRows() { // taller when the phone's text is larger
    const p = el('<div class="probe"><div class="names"><b>Ag</b><br><small style="font-size:13px">Ag</small></div></div>');
    document.body.appendChild(p);
    rowHeight = Math.max(isWide ? 48 : 64, Math.ceil(p.offsetHeight));
    p.remove();
    document.documentElement.style.setProperty('--rowh', rowHeight + 'px');
  }
  // scroller is what scrolls the list, or a function saying which one does
  // now (a book's whole page on a phone, its list on a wide screen); then
  // o.watch lists every one it can be.
  function longList(scroller, box, o) { // o: make() a row, fill(row, i), watch?
    if (!rowHeight) measureRows();
    const sc = typeof scroller === 'function' ? scroller : () => scroller;
    // Where the list starts in what scrolls it, whatever is in between.
    const boxTop = (s) => box.getBoundingClientRect().top - s.getBoundingClientRect().top + s.scrollTop;
    const rows = new Map(); // index -> row
    let count = 0, height = rowHeight, drawn = -1, screens = 0, tidying = 0, way = 0, was = 0;
    function draw(refill) {
      const scroller = sc(), h = scroller.clientHeight;
      if (!h) return;
      if (height !== rowHeight) { height = rowHeight; box.style.height = count * height + 'px'; rows.forEach((r, i) => { r.style.transform = `translateY(${i * height}px)`; }); }
      const y = scroller.scrollTop, screen = Math.ceil(h / height) + 1, first = clamp(Math.floor((y - boxTop(scroller)) / height), 0, Math.max(0, count - 1));
      if (!refill && rows.size && screen === screens && Math.abs(first - drawn) < 2) return;
      if (Math.abs(y - was) > height) way = y > was ? 1 : -1;
      was = y;
      drawn = first;
      screens = screen;
      // Always the same number of rows, so none are built while scrolling.
      const up = Math.ceil((way < 0 ? AHEAD : way > 0 ? BEHIND : (AHEAD + BEHIND) / 2) / height);
      const total = screen + Math.ceil((AHEAD + BEHIND) / height);
      const a = clamp(first - up, 0, Math.max(0, count - total)), b = Math.min(count, a + total), spare = [];
      rows.forEach((r, i) => { if (i < a || i >= b) { spare.push(r); rows.delete(i); } });
      for (let i = a; i < b; i++) {
        let r = rows.get(i);
        const fresh = !r;
        if (fresh) {
          r = spare.pop() || box.appendChild(o.make());
          r.style.transform = `translateY(${i * height}px)`;
          attr(r, 'aria-posinset', i + 1);
          attr(r, 'aria-setsize', count);
          rows.set(i, r);
        }
        if (fresh || refill) o.fill(r, i);
      }
      spare.forEach((r) => r.remove());
      clearTimeout(tidying);
      tidying = setTimeout(() => { way = 0; tidy(); }, 250);
    }
    // Once it stops, puts the rows in order in the page, for screen readers
    // and the keyboard.
    function tidy() {
      const focus = box.contains(document.activeElement) ? document.activeElement : null;
      let after = null;
      Array.from(rows.keys()).sort((x, y) => y - x).forEach((i) => {
        const r = rows.get(i);
        if (r.nextSibling !== after) box.insertBefore(r, after);
        after = r;
      });
      if (focus && focus.isConnected && document.activeElement !== focus) focus.focus({ preventScroll: true });
    }
    function show(n) { // n rows, all to be filled in again
      count = n;
      box.style.height = n * height + 'px';
      rows.forEach((r, i) => { if (i >= n) { r.remove(); rows.delete(i); } else attr(r, 'aria-setsize', n); });
      draw(true);
    }
    const top = (i) => boxTop(sc()) + i * height;
    const seen = new ResizeObserver(() => draw(false));
    (o.watch || [sc()]).forEach((s) => { s.addEventListener('scroll', () => draw(false), { passive: true }); seen.observe(s); });
    return {
      show, draw,
      refresh: () => draw(true),
      row: (i) => rows.get(i),
      // Puts row i near the top, with the one before it showing.
      // o.above is how much of what scrolls is covered at its top (a bar).
      go(i) { const s = sc(); s.scrollTop = Math.max(0, top(i) - height - (o.above ? o.above() : 0)); draw(false); },
      sees: (i) => { const s = sc(), above = o.above ? o.above() : 0; return top(i) >= s.scrollTop + above - height / 2 && top(i) + height / 2 <= s.scrollTop + s.clientHeight; },
      // The row at the top of what shows (under a bar, if there is one).
      first: () => { const s = sc(); return clamp(Math.floor((s.scrollTop + (o.above ? o.above() : 0) - boxTop(s)) / height), 0, Math.max(0, count - 1)); },
    };
  }

  // ---- moving between screens
  // Each tab has its own pages, and keeps them. Layers (readers, the full
  // player and sheets) cover everything, in the order they were opened.
  const TABS = [['library', 'Library'], ['updates', 'Updates'], ['discover', 'Discover'], ['downloads', 'Downloads']];
  const stacks = { library: [], updates: [], discover: [], downloads: [] };
  const layers = [];
  let tab = 'library';
  const kept = new WeakMap(); // what scrolls -> where it was
  const scrollers = (node) => [node].concat($$('.scroll, .bk-side, .bk-side > .tint, .dis-list, .dis-side, .hs', node));
  const topPage = () => stacks[tab][stacks[tab].length - 1];

  function hidePage(p) {
    if (p.el.hidden) return;
    scrollers(p.el).forEach((s) => kept.set(s, [s.scrollTop, s.scrollLeft]));
    p.el.hidden = true;
  }
  function showTop(how) {
    const p = topPage();
    if (!p) return;
    Object.keys(stacks).forEach((t) => stacks[t].forEach((x) => { if (x !== p) hidePage(x); }));
    const was = p.el.hidden || !p.el.parentNode;
    if (!p.el.parentNode) $('#pages').appendChild(p.el);
    p.el.hidden = false;
    if (was) {
      scrollers(p.el).forEach((s) => {
        const at = kept.get(s);
        if (at && (s.scrollTop !== at[0] || s.scrollLeft !== at[1])) [s.scrollTop, s.scrollLeft] = at;
      });
      if (how) again(p.el, how);
    }
    if (p.shown) p.shown();
    emit('moved');
    remember();
    bars();
  }
  function setPage(name, page) { stacks[name][0] = page; } // a tab's main page
  function push(page) {
    stacks[tab].push(page);
    showTop('push');
  }
  function drop(page) { // it's gone for good
    page.el.remove();
    if (page.gone) page.gone();
  }
  // Leaves a page from its own code, if it's the one that's showing.
  function dropTop(page) {
    const l = stacks[tab];
    if (l.length > 1 && l[l.length - 1] === page) { drop(l.pop()); showTop('pull'); }
  }
  // Takes a page off without closing it, to be shown somewhere else.
  function takePage(page) {
    Object.keys(stacks).forEach((t) => { const i = stacks[t].indexOf(page); if (i > 0) { stacks[t].splice(i, 1); page.el.remove(); page.el.hidden = false; } });
  }
  // Puts other pages where some of a tab's pages were. Changes nothing on
  // the screen until showTop().
  function swapPages(t, at, count, pages) {
    stacks[t].splice(at, count, ...pages).forEach(drop);
  }
  // Removes pages for a book that was removed.
  function dropPages(test) {
    Object.keys(stacks).forEach((t) => {
      stacks[t].slice(1).forEach((p) => { if (test(p)) { stacks[t].splice(stacks[t].indexOf(p), 1); drop(p); } });
    });
    showTop('pull');
  }
  function goTab(name, main) {
    if (name !== tab) {
      const p = topPage();
      if (p && p.leave) p.leave();
      tab = name;
      if (main) while (stacks[tab].length > 1) drop(stacks[tab].pop());
      showTop('fade');
      return;
    }
    if (stacks[tab].length > 1) {
      while (stacks[tab].length > 1) drop(stacks[tab].pop());
      showTop('pull');
    } else {
      const s = $('.scroll', topPage().el);
      if (s) s.scrollTo({ top: 0, behavior: 'auto' });
    }
  }
  const findPage = (test) => topPage() && test(topPage()) ? topPage() : null;

  // Back closes one thing: whatever opened last.
  function back() {
    if (layers.length) { layers[layers.length - 1].back(); return 'handled'; }
    const p = topPage();
    if (p && p.back && p.back()) return 'handled';
    if (stacks[tab].length > 1) { drop(stacks[tab].pop()); showTop('pull'); return 'handled'; }
    if (tab !== 'library') { goTab('library'); return 'handled'; }
    return 'exit';
  }
  window.__naBack = back;
  // On desktop Esc closes what's open, or leaves a reader. It doesn't leave a
  // page: Back, Alt+Left and the mouse's Back button do.
  window.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && !e.defaultPrevented) {
      if (layers.length || (!desktop && (tab !== 'library' || stacks[tab].length > 1))) { e.preventDefault(); back(); } else if (desktop) {
        const p = topPage();
        if (p && p.esc && p.esc()) e.preventDefault();
      }
    } else if (desktop && e.key === 'ArrowLeft' && e.altKey && !e.ctrlKey && !e.metaKey) { e.preventDefault(); back(); }
  });
  if (desktop) {
    // 3 and 4 are the mouse's Back and Forward. The page itself mustn't move.
    ['mousedown', 'mouseup', 'auxclick'].forEach((ev) => addEventListener(ev, (e) => { if (e.button === 3 || e.button === 4) e.preventDefault(); }));
    addEventListener('mouseup', (e) => { if (e.button === 3) back(); });
  }

  // ---- layers
  function beneath() { // only the top layer can be used
    const n = layers.length;
    $('#shell').inert = n > 0;
    $('#bar').inert = n > 0 && layers[n - 1].name === 'sheet'; // it's beside readers, not under them
    layers.forEach((l, i) => { l.el.inert = i < n - 1; });
  }
  function openLayer(l) { // l: { name, el, back(), bottom()? }
    if (l.name === 'sheet') hush(saying); // it would cover the sheet's buttons
    l.from = document.activeElement;
    layers.push(l);
    $('#over').appendChild(l.el);
    beneath();
    emit('moved');
    remember();
    bars();
  }
  function closeLayer(l, ms) { // ms: how long it takes to leave
    const i = layers.indexOf(l);
    if (i < 0) return false;
    layers.splice(i, 1);
    beneath();
    l.el.inert = true;
    if (ms) { l.el.classList.add('out'); l.el.style.pointerEvents = 'none'; setTimeout(() => l.el.remove(), ms); } else l.el.remove();
    if (l.from && l.from.isConnected && l.from !== document.body) l.from.focus({ preventScroll: true });
    if (!layers.length && laterRibbons.size) {
      const list = Array.from(laterRibbons);
      laterRibbons.clear();
      setTimeout(() => list.forEach(([n, to]) => { n.style.translate = to; }), 260);
    }
    emit('moved');
    remember();
    bars();
    return true;
  }
  const layer = (name) => layers.find((l) => l.name === name);

  // Where you are, so the app can come back to it if Android closes it.
  let restoring = true;
  function remember() {
    if (restoring) return;
    const at = { tab, pages: {} };
    Object.keys(stacks).forEach((t) => { at.pages[t] = stacks[t].slice(1).map((p) => p.as).filter(Boolean); });
    const rd = layers.find((l) => l.as);
    if (rd) at.reader = rd.as();
    store.set('ink-at', at);
  }
  function remembering() { restoring = false; remember(); }

  // ---- the phone's own bars
  // They take the colours at the top and bottom of the screen.
  let barsTimer = 0;
  function solid(node, pseudo) {
    for (let n = node; n; n = n.parentElement) {
      const m = getComputedStyle(n).backgroundColor.match(/[\d.]+/g);
      if (m && (m.length < 4 || +m[3] === 1)) return m.slice(0, 3).map(Number);
    }
    return pseudo || [18, 20, 23];
  }
  function bars() {
    placeSay();
    const N = window.NovelBridge;
    if (!N || typeof N.setBars !== 'function' || barsTimer) return;
    barsTimer = setTimeout(() => {
      barsTimer = 0;
      const sheets = layers.filter((l) => l.name === 'sheet').length;
      const shown = layers.filter((l) => l.name !== 'sheet').pop();
      const base = shown ? shown.el : $('#shell');
      const at = (y) => {
        const list = document.elementsFromPoint(innerWidth / 2, y).filter((n) => base.contains(n));
        return solid(list[0] || base);
      };
      let head = at(1), foot = at(innerHeight - 2);
      if (sheets) {
        const m = getComputedStyle(document.documentElement).getPropertyValue('--scrim').match(/[\d.]+/g).map(Number);
        head = head.map((v, i) => Math.round(v * (1 - m[3]) + m[i] * m[3]));
        foot = solid($('.sheet', layers[layers.length - 1].el));
      }
      const hex = (c) => '#' + c.map((v) => Math.round(v).toString(16).padStart(2, '0')).join('');
      const light = (c) => oklab(c[0], c[1], c[2])[0] > 0.6;
      N.setBars(hex(head), hex(foot), light(head), light(foot));
    }, 30);
  }

  // ---- messages
  let saying = null;
  function hush(node) {
    if (!node || node.classList.contains('out')) return;
    if (saying === node) saying = null;
    node.inert = true;
    node.classList.add('out');
    setTimeout(() => node.remove(), 180);
  }
  function say(text, ...acts) { // acts: [label, fn], ...
    hush(saying);
    const box = $('#say'), node = el(`<div class="say" role="status"><p>${esc(text)}</p>${acts.map((a, i) => `<button type="button" data-do="${i}">${esc(a[0])}</button>`).join('')}</div>`);
    node.addEventListener('click', (e) => {
      const b = e.target.closest('[data-do]');
      if (!b) return;
      hush(node);
      acts[+b.dataset.do][1]();
    });
    saying = node;
    placeSay();
    box.replaceChildren(node);
    setTimeout(() => hush(node), acts.length ? 7000 : 4000);
    return { close: () => hush(node) };
  }
  // ---- problems, in words people use
  // An error becomes a title, what to do about it, a few words for a list
  // ("Failed · no connection"), and whether trying again could help. Never
  // links, codes or the program's own words.
  function plain(e) {
    const m = String((e && (e.message || e)) || '').replace(/^Error:\s*/, '').trim();
    const is = (re) => re.test(m);
    const said = (title, text, short, again) => ({ title, text, short, again, detail: m });
    if (!m) return said('Something went wrong', 'Try again.', 'something went wrong', true);
    if (is(/waiting for inkshelfs to be open|open inkshelfs to continue/i)) return said('Waiting for InkShelfs', 'This site’s downloads carry on when InkShelfs is open.', 'waiting for InkShelfs', false);
    if (is(/no such host|network is unreachable|connection (refused|reset|aborted|closed)|broken pipe|i\/o timeout|timed? ?out|deadline exceeded|client\.timeout|failed to fetch|err_internet|err_name_not_resolved|err_network|err_address|err_connection|unexpected eof|\beof\b|offline|waiting for internet|no internet/i)) {
      return said('No connection', 'InkShelfs couldn’t reach the site. Check your internet. Downloads carry on by themselves when it’s back.', 'no connection', true);
    }
    if (is(/http 429|too many requests/i)) return said('The site asked to slow down', 'It’s had too many requests. Wait a minute, then try again.', 'the site asked to slow down', true);
    if (is(/http 5\d\d|bad gateway|service unavailable|gateway time/i)) return said('The site isn’t answering', 'It may be busy or down for a while. Try again in a few minutes.', 'the site isn’t answering', true);
    if (is(/http 40[13]|blocked|bot check|verify you are human|access denied|forbidden/i)) return said('The site blocked InkShelfs', 'Open the site window, complete its check, then try again.', 'blocked by the site', true);
    if (is(/http 404|not found/i)) return said('Not found on the site', 'The site may have moved or removed it.', 'not on the site', false);
    if (is(/no space|disk full|storage is full|enospc/i)) return said('Your storage is full', 'Free some space, then try again. Everything you’ve saved is still there.', 'storage is full', true);
    // The app's own messages are already written for people: keep them,
    // without links. Anything that reads like code is said simply instead.
    const clean = m.replace(/https?:\/\/\S+/g, '').replace(/\s+/g, ' ').replace(/\s+([.,:;])/g, '$1').trim();
    if (!clean || /[{}<>\\]|\b(nil|panic|goroutine|exception|errno|syscall|0x[0-9a-f]+)\b|^[a-z]+ "[^"]*":|\w+\.\w+\(|: [a-z]+ [a-z]+: /i.test(m)) {
      return said('Something went wrong', 'Try again. If it keeps happening, the site may have changed.', 'something went wrong', true);
    }
    const head = clean.charAt(0).toUpperCase() + clean.slice(1);
    return clean.length <= 64 ? said(head.replace(/\.$/, ''), '', clean.replace(/\.$/, '').toLowerCase(), false) : said('That didn’t work', head, 'didn’t work', false);
  }
  // Something didn't work: said in a pop-up you close, or try again from.
  // The same one twice in a row isn't shown again.
  let alerting = '';
  function oops(e, again) {
    const p = plain(e), key = p.title + '\n' + p.text;
    if (alerting === key) return;
    alerting = key;
    sheet({ alert: true, title: p.title, text: p.text, items: [], cancel: again ? 'Close' : 'OK', go: again ? 'Try again' : '', run: again || null,
      closed: () => { if (alerting === key) alerting = ''; } });
  }
  // Clear of the tabs, the players and the reader's controls.
  function placeSay() {
    const l = layers[layers.length - 1];
    const low = isWide ? (l && l.name === 'sheet' ? 0 : $('#bar').offsetHeight) : l ? (l.bottom ? l.bottom() : 0) : ['#mini', '#foot', '#tabs'].reduce((t, id) => t + $(id).offsetHeight, 0);
    $('#say').style.bottom = low + 12 + 'px';
  }
  on('moved', () => setTimeout(placeSay, 0));

  // ---- rows, in sheets and on pages
  // A row is one of:
  //   { head }  { menu, hint, run, danger, accent }  { info, hint }
  //   { radio, hint, on, run }  { sw, hint, on, run }
  //   { seg, hint, opts: [[value, label]], value, pick }
  //   { step, hint, value, less, plus }  { num, value, set }
  //   { field, hint, value, set, kind }  { box, hint, warn, bad, act, run }
  //   { two, hint, act, run, act2, run2 }  { prog, value, hint }  { say: text }
  // off turns a row off. stay keeps a sheet open when it's chosen.
  function rowHTML(it, i) {
    const d = `data-i="${i}"${it.off ? ' disabled' : ''}`, hint = it.hint ? `<small>${esc(it.hint)}</small>` : '', text = (t) => `<span class="grow"><b>${esc(t)}</b>${hint}</span>`;
    if (it.head) return `<h3>${esc(it.head)}</h3>`;
    if (it.say) return `<p class="it-say"${it.style ? ` style="${esc(it.style)}"` : ''}>${esc(it.say)}</p>`;
    if (it.menu) return `<button type="button" class="it go${it.danger ? ' bad' : it.accent ? ' more' : ''}" ${d}>${text(it.menu)}${icon('next')}</button>`;
    if (it.info) return `<div class="it info"><span>${esc(it.info)}</span>${hint}</div>`;
    if (it.radio) return `<button type="button" class="it" role="radio" aria-checked="${!!it.on}" ${d}><span class="ring"></span><span class="grow"><b>${esc(it.radio)}</b></span>${hint}</button>`;
    if (it.sw) return `<button type="button" class="it" role="switch" aria-checked="${!!it.on}" ${d}>${text(it.sw)}<span class="sw"></span></button>`;
    if (it.seg) return `<div class="seg" role="group" aria-label="${esc(it.seg)}"><p>${esc(it.seg)}</p><div>${it.opts.map((o, k) => `<button type="button" class="chip" aria-pressed="${o[0] === it.value}" ${d} data-k="${k}">${esc(o[1])}</button>`).join('')}</div>${hint}</div>`;
    if (it.step) return `<div class="it step">${text(it.step)}<button type="button" class="ib" aria-label="Less: ${esc(it.step)}" ${d} data-k="less">${icon('minus')}</button><output aria-live="polite">${esc(it.value)}</output><button type="button" class="ib" aria-label="More: ${esc(it.step)}" ${d} data-k="plus">${icon('plus')}</button></div>`;
    if (it.num) return `<label class="it"><span class="grow"><b>${esc(it.num)}</b></span><input class="field square" type="number" inputmode="numeric" min="1" value="${esc(it.value || '')}" ${d}></label>`;
    if (it.prog) return `<div class="bar"><b>${esc(it.prog)}</b><span class="meter" role="progressbar" aria-label="${esc(it.prog)}" aria-valuenow="${Math.round(100 * clamp(it.value || 0, 0, 1))}"><i style="transform:scaleX(${clamp(it.value || 0, 0, 1).toFixed(3)})"></i></span>${hint}</div>`;
    if (it.field) return `<label class="seg"><p>${esc(it.field)}</p><input class="field square" type="${it.kind || 'text'}" autocomplete="off" autocapitalize="off" enterkeyhint="go" placeholder="${esc(it.hint || '')}" value="${esc(it.value || '')}" ${d}></label>`;
    if (it.box) return `<div class="box${it.bad ? ' warn bad' : it.warn ? ' warn' : ''}"><b>${esc(it.box)}</b><p>${esc(it.hint || '')}</p>${it.act ? `<button type="button" class="text" ${d}>${actHTML(it.act)}</button>` : ''}</div>`;
    if (it.two != null) {
      const name = (a) => (it.two ? ` aria-label="${esc(a)}: ${esc(it.two)}"` : '');
      return `<div class="it two">${text(it.two)}${it.act2 ? `<button type="button" class="text" ${d} data-k="2"${name(it.act2)}>${actHTML(it.act2)}</button>` : ''}${it.act ? `<button type="button" class="text" ${d}${name(it.act)}>${actHTML(it.act)}</button>` : ''}</div>`;
    }
    return '';
  }
  // Shows rows in a list, keeping the focus, what's typed and the scroll.
  function showRows(list, items) {
    const active = document.activeElement, focus = list.contains(active) && active.dataset ? [active.dataset.i, active.dataset.k, active.selectionStart] : null, at = list.scrollTop;
    const html = (items || []).map(rowHTML).join('');
    if (list.rowsHTML === html) return;
    list.rowsHTML = html;
    list.innerHTML = html;
    list.scrollTop = at;
    if (!focus) return;
    const f = $$('[data-i]', list).find((b) => b.dataset.i === focus[0] && b.dataset.k === focus[1]);
    if (!f) return;
    f.focus({ preventScroll: true });
    if (f.type === 'text' && focus[2] != null) f.setSelectionRange(focus[2], focus[2]);
  }
  // o: items(), changed(typing) after a change, chose(it, run) for something
  // that leads away, and enter() for Enter in a field.
  function useRows(list, o) {
    list.addEventListener('click', (e) => {
      const b = e.target.closest('button[data-i]');
      if (!b || b.disabled) return;
      const it = o.items()[+b.dataset.i];
      if (!it) return;
      if (it.seg) it.pick(it.opts[+b.dataset.k][0]);
      else if (it.step) it[b.dataset.k]();
      else if (it.radio || it.sw) it.run();
      else {
        const run = b.dataset.k === '2' ? it.run2 : it.run;
        if (it.stay || b.dataset.k === '2') run(b); else { o.chose(it, run); return; }
      }
      o.changed(false);
    });
    list.addEventListener('input', (e) => {
      const it = e.target.dataset.i && o.items()[+e.target.dataset.i];
      if (!it || !it.set) return;
      it.set(it.num ? Math.max(0, parseInt(e.target.value, 10) || 0) : e.target.value);
      list.rowsHTML = ''; // what's typed isn't in it
      o.changed(true);
    });
    list.addEventListener('keydown', (e) => {
      if (e.key !== 'Enter' || e.target.tagName !== 'INPUT') return;
      e.preventDefault();
      if (o.enter) o.enter();
    });
  }

  // ---- pages made of rows
  // spec() is like a sheet's, with no() for its cancel button. A page can go
  // back a step of its own first: step() returns true if it did.
  function listPage(spec, o) {
    o = o || {};
    const root = el(`<section class="page lp"><header><button type="button" class="ib" aria-label="Back" data-do="back">${icon('back')}</button><h1></h1></header>
      <div class="scroll"><p class="lp-text" hidden></p><div class="lp-rows"></div></div><footer hidden></footer></section>`);
    const list = $('.lp-rows', root), foot = $('footer', root);
    let now = spec();
    function paint(typing) {
      now = spec();
      attr(root, 'aria-label', now.title);
      set($('h1', root), now.title);
      const p = $('.lp-text', root);
      set(p, now.text || '');
      p.hidden = !now.text;
      const html = (now.cancel ? `<button type="button" class="btn" data-do="no">${esc(now.cancel)}</button>` : '')
        + (now.go ? `<button type="button" class="btn ${now.danger ? 'danger' : 'main'}" data-do="go"${now.idle ? ' disabled' : ''}>${esc(now.go)}</button>` : '');
      if (foot.lastHTML !== html) { foot.lastHTML = html; foot.innerHTML = html; }
      foot.hidden = !html;
      if (!typing) showRows(list, now.items);
    }
    const close = () => dropTop(page);
    taps(root, {
      back: () => back(),
      no: () => (now.no ? (now.no(), paint()) : close()),
      go: () => { now.run(); paint(); },
    });
    useRows(list, {
      items: () => now.items || [],
      changed: paint,
      chose: (it, run) => { run(); if (root.isConnected) paint(); },
      enter: () => { const b = $('[data-do="go"]', foot); if (b && !b.disabled) b.click(); },
    });
    const offs = (o.on || []).map((name) => hook(name, () => { if (!root.hidden) paint(); }));
    const page = {
      el: root, name: 'list', as: o.as, paint, close, // not "leave", which is for changing tabs
      shown: () => paint(),
      back: () => { const did = o.step ? o.step() : false; if (did) paint(); return did; },
      gone: () => { offs.forEach((f) => f()); if (o.gone) o.gone(); },
    };
    paint();
    return page;
  }

  // ---- where a menu opens
  // Beside what was clicked, or at the pointer for a right-click. With the
  // keyboard, beside what has the focus.
  let pressed = null;
  addEventListener('pointerdown', (e) => { pressed = { x: e.clientX, y: e.clientY, el: e.target.closest && e.target.closest('button'), at: performance.now() }; }, true);
  addEventListener('contextmenu', (e) => { pressed = { x: e.clientX, y: e.clientY, el: null, at: performance.now() }; }, true);
  addEventListener('keydown', () => { pressed = null; }, true);
  function placeMenu(box) {
    const from = pressed && performance.now() - pressed.at < 1500 ? pressed : null;
    const target = from ? from.el : document.activeElement && document.activeElement !== document.body ? document.activeElement : null;
    const r = target && target.isConnected ? target.getBoundingClientRect() : from ? { left: from.x, right: from.x, top: from.y, bottom: from.y } : { left: innerWidth / 2, right: innerWidth / 2, top: 120, bottom: 120 };
    const w = box.offsetWidth, h = box.offsetHeight, gap = 8;
    const left = clamp(r.left + w + gap > innerWidth ? r.right - w : r.left, gap, Math.max(gap, innerWidth - w - gap));
    const below = r.bottom + h + gap <= innerHeight || r.top < h + gap;
    const top = clamp(below ? r.bottom + 4 : r.top - h - 4, gap, Math.max(gap, innerHeight - h - gap));
    box.style.left = left + 'px';
    box.style.top = top + 'px';
    box.style.transformOrigin = `${clamp((r.left + r.right) / 2 - left, 0, w)}px ${below ? 0 : h}px`;
  }
  // A sheet that's only choices is a menu on desktop. Anything else is a
  // dialog.
  const isMenu = (s) => isWide && !s.go && !s.text && !s.body && !s.dialog && (s.items || []).length > 0 && s.items.every((it) => it.menu || it.head || it.radio || (it.sw && !it.off));

  // ---- sheets
  // spec() returns { title, text, items, cancel, go, idle, danger, run,
  // closed(ok) }, and is asked again after each change. ok says whether the
  // main button (go) closed it. Choosing something that leads away closes
  // the sheet first, and so does go unless stay is set.
  function sheet(spec) {
    const opener = isWide ? document.activeElement : null;
    const root = el(`<div class="sheetbox"><div class="veil"></div><button type="button" aria-label="Close"></button>
      <section class="sheet" role="dialog" aria-modal="true" tabindex="-1"><header><h2 class="cut2"></h2><p hidden tabindex="-1"></p></header><div class="scroll"></div><footer></footer></section></div>`);
    const box = $('.sheet', root), list = $('.scroll', box), foot = $('footer', box);
    const make = typeof spec === 'function' ? spec : () => spec;
    let now = null;
    const l = { name: 'sheet', el: root, bottom: () => foot.offsetHeight };
    l.close = (ok) => { if (closeLayer(l, 200) && now.closed) now.closed(ok === true); };
    l.back = () => l.close();
    function ends() {
      set($('h2', box), now.title || '');
      attr(box, 'aria-label', now.title || '');
      const p = $('header p', box);
      set(p, now.text || '');
      p.hidden = !now.text;
      foot.innerHTML = (now.cancel ? `<button type="button" class="btn" data-do="no">${esc(now.cancel)}</button>` : '')
        + (now.go ? `<button type="button" class="btn ${now.danger ? 'danger' : 'main'}" data-do="go"${now.idle ? ' disabled' : ''}>${esc(now.go)}</button>` : '');
      foot.hidden = !now.cancel && !now.go;
    }
    function paint(keepItems) {
      now = make();
      ends();
      if (keepItems) return;
      showRows(list, now.items);
    }
    l.paint = () => { if (layers.includes(l)) paint(); };
    $('button', root).addEventListener('click', l.back);
    foot.addEventListener('click', (e) => {
      const b = e.target.closest('[data-do]');
      if (!b) return;
      if (b.dataset.do === 'go' && now.stay) { now.run(); l.paint(); return; }
      l.close(b.dataset.do === 'go');
      if (b.dataset.do === 'go' && now.run) now.run();
    });
    useRows(list, {
      items: () => now.items || [],
      changed: (typing) => { if (layers.includes(l)) paint(typing); },
      chose: (it, run) => { l.close(); run(); },
      enter: () => { const go = $('[data-do="go"]', foot); if (go && !go.disabled) go.click(); },
    });
    now = make();
    if (now.alert) root.classList.add('alert'); // a pop-up in the middle
    const menu = isMenu(now);
    if (menu) {
      root.classList.add('menu');
      attr(box, 'aria-modal', null);
      // Choosing one of several closes it, and the arrows move through it.
      list.addEventListener('click', (e) => { if (e.target.closest('[role="radio"]')) l.close(); });
      box.addEventListener('keydown', (e) => {
        if (!/^(ArrowDown|ArrowUp|Home|End)$/.test(e.key)) return;
        const all = $$('button:not(:disabled)', list), i = all.indexOf(document.activeElement);
        const to = e.key === 'Home' ? 0 : e.key === 'End' ? all.length - 1 : (i + (e.key === 'ArrowDown' ? 1 : -1) + all.length) % all.length;
        if (all[to]) { e.preventDefault(); all[to].focus(); }
      });
    }
    if (now.body) { // something else instead of the items
      ends();
      list.classList.add('tall');
      openLayer(l);
      now.body(list, l);
    } else {
      paint();
      openLayer(l);
    }
    if (opener && opener !== document.body) l.from = opener;
    if (menu) {
      placeMenu(box);
      const on = $('[aria-checked="true"]', list), first = $('button:not(:disabled)', list);
      if (!pressed && (on || first)) { (on || first).focus(); return l; } // opened with the keyboard
    }
    box.focus({ preventScroll: true });
    return l;
  }
  // Resolves to true only if the main button was pressed.
  // A question is a pop-up in the middle, unless it's a list of choices.
  const ask = (o) => new Promise((done) => sheet(Object.assign({ cancel: 'Cancel', items: [], alert: !(o.items && o.items.length) }, o, { closed: done })));

  // Takes the tabs' place while you choose several things.
  function foot(o) { // o: { text, acts: [label, run, tone], cancel, all? } or null
    const f = $('#foot');
    f.hidden = !o;
    f.over = !!o;
    $('#tabs').hidden = !!o && !isWide;
    if (!o) { f.replaceChildren(); return; }
    f.innerHTML = `<div><p class="grow" role="status">${esc(o.text)}</p>${o.all ? '<button type="button" class="text" data-do="all">Select all</button>' : ''}<button type="button" class="text quiet" data-do="x">Cancel</button></div><div>${o.acts.map((a, i) => `<button type="button" class="text ${a[2] || ''}" data-do="${i}">${esc(a[0])}</button>`).join('')}</div>`;
    f.onclick = (e) => {
      const b = e.target.closest('[data-do]');
      if (!b) return;
      if (b.dataset.do === 'x') o.cancel(); else if (b.dataset.do === 'all') o.all(); else o.acts[+b.dataset.do][1]();
    };
  }

  // Whether the phone's text is at 150% or more. Asked straight away, as the
  // Library shows before any list is measured.
  function textSize() {
    const p = el('<span style="position:absolute;visibility:hidden;font-size:16px">A</span>');
    document.body.appendChild(p);
    document.documentElement.classList.toggle('bigtext', parseFloat(getComputedStyle(p).fontSize) >= 24);
    p.remove();
  }
  textSize();
  let width = innerWidth;
  addEventListener('resize', () => {
    textSize();
    const now = desktop && innerWidth > 820;
    if (now !== isWide) {
      // A menu belongs to the button it opened from.
      for (let l = layers[layers.length - 1]; l && l.name === 'sheet' && l.el.classList.contains('menu'); l = layers[layers.length - 1]) l.back();
      isWide = now;
      document.documentElement.classList.toggle('wide', isWide);
      $('#tabs').hidden = !!$('#foot').over && !isWide;
      measureRows();
      emit('wide', isWide);
    }
    if (innerWidth !== width) { width = innerWidth; measureRows(); emit('turned'); }
    placeSay();
    bars();
  });

  Object.assign(Ink, {
    $, $$, sleep, esc, el, num, many, clamp, set, attr, ago, size, again, store, icon, setIcon, act, actHTML, taps,
    api, manga, on, hook, emit, fromApp, themeOf, applyTheme, tint, cover, paintCover, look, longList, TABS,
    setPage, push, dropPages, goTab, showTop, findPage, topPage, tab: () => tab, back, openLayer, closeLayer, layer, layers,
    remember, remembering, foot, bars, say, oops, plain, sheet, ask, listPage, stacks, dropTop,
    desktop, wide, takePage, swapPages, placeSay,
  });
})();
