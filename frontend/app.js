/* InkShelfs — app shell (library, novel page, settings). Manga, manhwa and
   manhua screens live in manga.js, which plugs in through window.NA.
   Runs unchanged on the desktop (Wails: window.go.main.App, window.runtime)
   and on Android (android-shim.js provides the same API).
   Views are hash routes: #/  #/novel/<slug>  #/settings  #/sites
   #/manga/<slug>  #/read/<slug>/<key> */
(function () {
  'use strict';

  // ---------------------------------------------------------------- utils
  const $ = (sel, root = document) => root.querySelector(sel);
  const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));
  const esc = (v) => String(v == null ? '' : v).replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  const num = (n) => (Number(n) || 0).toLocaleString('en-US');
  const plural = (n, one, many) => `${num(n)} ${n === 1 ? one : (many || one + 's')}`;
  const store = {
    get(k, d) { try { const v = localStorage.getItem(k); return v == null ? d : JSON.parse(v); } catch (e) { return d; } },
    set(k, v) { try { localStorage.setItem(k, JSON.stringify(v)); } catch (e) {} },
    raw(k, v) { try { localStorage.setItem(k, v); } catch (e) {} },
  };
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  // Manga support (manga.js) is on when the desktop core has it.
  const MG = () => !!(window.Manga && window.Manga.enabled());
  // Some sites shout titles in capitals; show them in title case.
  const SMALL = new Set(['a', 'an', 'and', 'as', 'at', 'but', 'by', 'for', 'in', 'into', 'nor', 'of', 'on', 'or', 'the', 'to', 'vs', 'with']);
  // A download that fails before the site gives its title carries the link
  // as its title. Name it from the link instead ("lord-of-the-mysteries.html"
  // -> "Lord of the Mysteries"), never "https://…" with an "H" cover.
  const SKIP_SEG = /^(novels?|books?|series|fiction|read|chapters?|ch|c|book-info|info)$|^(chapter|chap|ch|c)[-_]?\d+|^\d+$/i;
  function titleFromUrl(u) {
    let url;
    try { url = new URL(u); } catch (e) { return ''; }
    const segs = url.pathname.split('/').map((x) => decodeURIComponent(x).replace(/\.(html?|php|aspx?)$/i, '')).filter((x) => x && !SKIP_SEG.test(x));
    const words = (segs.pop() || '').split(/[-_+\s]+/).filter(Boolean);
    while (words.length > 1 && /^\d+$/.test(words[words.length - 1])) words.pop();
    if (!words.length) return `Novel on ${url.hostname.replace(/^www\./, '')}`;
    return words.map((w, i) => (i > 0 && SMALL.has(w.toLowerCase()) ? w.toLowerCase() : w.charAt(0).toUpperCase() + w.slice(1).toLowerCase())).join(' ');
  }
  function niceTitle(t) {
    t = String(t || '');
    if (/^https?:\/\//i.test(t.trim())) return titleFromUrl(t.trim());
    if (!/[A-Z]{2}/.test(t) || /[a-z]/.test(t) || t.replace(/[^A-Z]/g, '').length < 8) return t;
    return t.toLowerCase().replace(/[\p{L}\p{N}'’]+/gu, (w, i) => (i > 0 && SMALL.has(w) && !/[:\-–—]\s*$/.test(t.slice(0, i)) ? w : w.charAt(0).toUpperCase() + w.slice(1)));
  }

  // Patch el's children to match html, keeping every node that didn't
  // change. Open menus and dropdowns, focus, typed text, scroll positions
  // and loaded images survive, so background events (progress, a novel
  // finishing) never make the page blink or close what you have open.
  // Children are matched by data-key or id, otherwise by position and tag.
  // data-morph="keep" marks a node whose children another painter owns.
  function morph(el, html) {
    const t = document.createElement('template');
    t.innerHTML = html;
    morphKids(el, t.content);
  }
  const keyOf = (n) => (n.nodeType === 1 ? n.getAttribute('data-key') || n.id || '' : '');
  function same(a, b) { return a.nodeType === b.nodeType && (a.nodeType !== 1 || a.tagName === b.tagName); }
  function morphKids(from, to) {
    let a = from.firstChild;
    for (let b = to.firstChild; b;) {
      const next = b.nextSibling;
      const kb = keyOf(b);
      let m = null;
      if (kb) { for (let c = a; c; c = c.nextSibling) if (keyOf(c) === kb && same(c, b)) { m = c; break; } }
      else if (a && !keyOf(a) && same(a, b)) m = a;
      if (m) {
        if (m !== a) from.insertBefore(m, a); else a = a.nextSibling;
        patchNode(m, b);
      } else from.insertBefore(b, a);
      b = next;
    }
    while (a) { const n = a.nextSibling; from.removeChild(a); a = n; }
  }
  function patchNode(a, b) {
    if (a.nodeType !== 1) { if (a.nodeValue !== b.nodeValue) a.nodeValue = b.nodeValue; return; }
    const keepExpanded = menuState && menuState.anchor === a;
    for (const { name } of Array.from(a.attributes)) {
      if (!b.hasAttribute(name) && !(keepExpanded && name === 'aria-expanded')) a.removeAttribute(name);
    }
    for (const { name, value } of Array.from(b.attributes)) {
      if (keepExpanded && name === 'aria-expanded') continue;
      if (name === 'class' && a.classList.contains('job--enter')) { if (a.getAttribute('class') !== value + ' job--enter') a.setAttribute('class', value + ' job--enter'); continue; }
      if (a.getAttribute(name) !== value) a.setAttribute(name, value);
    }
    if (a.getAttribute('data-morph') === 'keep') return;
    morphKids(a, b);
  }

  function mb(bytes) {
    const b = Number(bytes) || 0;
    if (b >= 1000 * (1 << 20)) return (b / (1 << 30)).toFixed(1) + ' GB';
    if (b >= 1 << 20) return (b / (1 << 20)).toFixed(1) + ' MB';
    if (b > 0) return Math.max(1, Math.round(b / 1024)) + ' KB';
    return '0 MB';
  }
  // Go durations ("1h2m3s", "45s", "2m0s") -> "about 1 h 2 min"
  function eta(s) {
    if (!s || !/\d/.test(s)) return '';
    let sec = 0;
    const re = /([\d.]+)(h|ms|m|s)/g;
    let m;
    while ((m = re.exec(s))) sec += parseFloat(m[1]) * ({ h: 3600, m: 60, s: 1, ms: 0.001 }[m[2]]);
    if (sec < 1) return '';
    if (sec < 60) return 'under a minute';
    const h = Math.floor(sec / 3600), min = Math.round((sec % 3600) / 60);
    if (h) return `about ${h} h${min ? ' ' + min + ' min' : ''}`;
    return `about ${min} min`;
  }
  function ago(t) {
    if (!t) return '';
    const d = new Date(t);
    if (isNaN(d) || d.getFullYear() < 2000) return '';
    const s = (Date.now() - d.getTime()) / 1000;
    if (s < 60) return 'just now';
    if (s < 3600) return plural(Math.round(s / 60), 'minute') + ' ago';
    if (s < 86400) return plural(Math.round(s / 3600), 'hour') + ' ago';
    if (s < 86400 * 30) return plural(Math.round(s / 86400), 'day') + ' ago';
    return d.toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' });
  }
  function took(sec) {
    sec = Number(sec) || 0;
    if (sec < 60) return 'took ' + Math.max(1, sec) + ' s';
    if (sec < 3600) return 'took ' + Math.round(sec / 60) + ' min';
    return 'took ' + (sec / 3600).toFixed(1) + ' h';
  }
  function hostOf(u) { try { return new URL(u).host.replace(/^www\./, ''); } catch (e) { return ''; } }
  function listNums(ns, max = 4) {
    if (!ns || !ns.length) return '';
    if (ns.length === 1) return String(num(ns[0]));
    const sorted = ns.slice().sort((a, b) => a - b);
    let contiguous = true;
    for (let i = 1; i < sorted.length; i++) if (sorted[i] !== sorted[i - 1] + 1) contiguous = false;
    if (contiguous) return `${num(sorted[0])} to ${num(sorted[sorted.length - 1])}`;
    const shown = sorted.slice(0, max).map(num).join(', ');
    return sorted.length > max ? `${shown} and ${sorted.length - max} more` : shown;
  }

  // ---------------------------------------------------------------- icons
  const P = {
    globe: '<circle cx="12" cy="12" r="10"/><path d="M2 12h20M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10z"/>',
    panels: '<rect x="3" y="3" width="18" height="18" rx="2"/><path d="M3 12h18M12 3v9"/>',
    minus: '<path d="M5 12h14"/>',
    plus: '<path d="M12 5v14M5 12h14"/>',
    search: '<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>',
    link: '<path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/>',
    arrow: '<path d="M5 12h14M12 5l7 7-7 7"/>',
    x: '<path d="M18 6 6 18M6 6l12 12"/>',
    play: '<path d="M8 5v14l11-7z" fill="currentColor" stroke="none"/>',
    back: '<path d="m15 18-6-6 6-6"/>',
    down: '<path d="m6 9 6 6 6-6"/>',
    book: '<path d="M2 3h6a4 4 0 0 1 4 4v14a3 3 0 0 0-3-3H2z"/><path d="M22 3h-6a4 4 0 0 0-4 4v14a3 3 0 0 1 3-3h7z"/>',
    headphones: '<path d="M3 18v-6a9 9 0 0 1 18 0v6"/><path d="M21 19a2 2 0 0 1-2 2h-1a2 2 0 0 1-2-2v-3a2 2 0 0 1 2-2h3zM3 19a2 2 0 0 0 2 2h1a2 2 0 0 0 2-2v-3a2 2 0 0 0-2-2H3z"/>',
    refresh: '<path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M8 16H3v5"/>',
    download: '<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m7 10 5 5 5-5"/><path d="M12 15V3"/>',
    more: '<circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/><circle cx="5" cy="12" r="1"/>',
    external: '<path d="M15 3h6v6M10 14 21 3M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/>',
    check: '<path d="M20 6 9 17l-5-5"/>',
    alert: '<circle cx="12" cy="12" r="10"/><path d="M12 8v4M12 16h.01"/>',
    info: '<circle cx="12" cy="12" r="10"/><path d="M12 16v-4M12 8h.01"/>',
    lock: '<rect x="3" y="11" width="18" height="11" rx="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/>',
    pencil: '<path d="M21.17 6.81a1 1 0 0 0-3.98-3.98L3.84 16.17a2 2 0 0 0-.5.83l-1.32 4.35a.5.5 0 0 0 .62.62l4.35-1.32a2 2 0 0 0 .83-.5z"/>',
    image: '<rect width="18" height="18" x="3" y="3" rx="2"/><circle cx="9" cy="9" r="2"/><path d="m21 15-3.086-3.086a2 2 0 0 0-2.828 0L6 21"/>',
    shield: '<path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"/><path d="m9 12 2 2 4-4"/>',
    moon: '<path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/>',
    sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2m-7.07-17.07 1.41 1.41m11.32 11.32 1.41 1.41M2 12h2m16 0h2M4.93 19.07l1.41-1.41M17.66 6.34l1.41-1.41"/>',
    sepia: '<path d="M4 19.5v-15A2.5 2.5 0 0 1 6.5 2H20v20H6.5a2.5 2.5 0 0 1 0-5H20"/>',
    monitor: '<rect width="20" height="14" x="2" y="3" rx="2"/><path d="M8 21h8M12 17v4"/>',
    pause: '<rect x="6" y="4" width="4" height="16" rx="1" fill="currentColor" stroke="none"/><rect x="14" y="4" width="4" height="16" rx="1" fill="currentColor" stroke="none"/>',
    clock: '<circle cx="12" cy="12" r="10"/><path d="M12 6v6l4 2"/>',
    wifi: '<path d="M12 20h.01M2 8.82a15 15 0 0 1 20 0M5 12.86a10 10 0 0 1 14 0M8.5 16.43a5 5 0 0 1 7 0"/>',
  };
  const icon = (name, size = 16, sw = 2) => `<svg width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="${sw}" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${P[name]}</svg>`;
  const spinner = (size = 16, tone = 'var(--accent)') => `<svg class="spinner" width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" aria-hidden="true"><circle cx="12" cy="12" r="9" stroke="currentColor" stroke-opacity=".22" stroke-width="3"/><path d="M21 12a9 9 0 0 0-9-9" stroke="${tone}" stroke-width="3" stroke-linecap="round"/></svg>`;
  const MARK = '<rect width="64" height="64" rx="15" fill="#1D1B18"/><path d="M14 14h15a3 3 0 0 1 3 3v33H17a3 3 0 0 1-3-3z" fill="#F7F3EC"/><path d="M32 17a3 3 0 0 1 3-3h15v33a3 3 0 0 1-3 3H32z" fill="#E9DFCE"/><path d="M37 20h9v10h-9zM37 33h9v12h-9z" fill="#1D1B18"/><path d="M18 21h10M18 27h10M18 33h7" stroke="#B5AC9E" stroke-width="2.4" stroke-linecap="round"/><circle cx="48" cy="48" r="7" fill="#A8431F"/>';
  const LOGO = `<svg width="40" height="40" viewBox="0 0 64 64" aria-hidden="true">${MARK}</svg>`;

  // ---------------------------------------------------------------- covers
  // The site's poster always wins. Without one (or if it fails to load) we
  // draw a cloth-bound cover whose colour comes from the title, so the same
  // book looks the same everywhere.
  const TONES = { oxblood: '#6E2A2A', forest: '#2F4A3A', navy: '#23344F', ochre: '#7A5518', plum: '#4E2E4A', slate: '#3D4650', teal: '#1F4E52', umber: '#5A3F2B' };
  const TONE_LIST = Object.values(TONES);
  function toneOf(title) {
    let h = 0;
    const t = String(title || '');
    for (let i = 0; i < t.length; i++) h = (h * 31 + t.charCodeAt(i)) >>> 0;
    return TONE_LIST[h % TONE_LIST.length];
  }
  function fallbackCover(title, author, compact) {
    title = niceTitle(title);
    const initial = (String(title || 'N').replace(/^(the|a|an)\s+/i, '').trim()[0] || 'N').toUpperCase();
    const inner = compact
      ? `<div class="cover__mono">${esc(initial)}</div>`
      : `<div class="cover__frame"></div><div class="cover__body"><div class="cover__author">${esc(author || '')}</div><div class="cover__title">${esc(title || 'Untitled')}</div><svg class="cover__mark" viewBox="0 0 12 16" aria-hidden="true"><path d="M1 0h10v15l-5-4-5 4z" fill="#F3E9D2"/></svg></div>`;
    return `<div class="cover cover--fb${compact ? ' cover--sm' : ''}" style="background:${toneOf(title)}"><div class="cover__spine"></div><div class="cover__hinge"></div>${inner}</div>`;
  }
  const badCovers = new Set();
  function coverHTML(src, title, author, compact, eager) {
    if (!src || badCovers.has(src)) return fallbackCover(title, author, compact);
    return `<div class="cover${compact ? ' cover--sm' : ''}" data-fb-title="${esc(title)}" data-fb-author="${esc(author || '')}" data-fb-compact="${compact ? 1 : ''}"><img src="${esc(src)}" alt="" loading="${eager ? 'eager' : 'lazy'}" decoding="async"></div>`;
  }
  // A poster that fails to load becomes a fallback cover.
  document.addEventListener('error', (e) => {
    const img = e.target;
    if (!(img instanceof HTMLImageElement) || !img.parentElement || !img.parentElement.classList.contains('cover')) return;
    const box = img.parentElement;
    badCovers.add(img.getAttribute('src'));
    box.outerHTML = fallbackCover(box.dataset.fbTitle, box.dataset.fbAuthor, !!box.dataset.fbCompact);
  }, true);

  // ---------------------------------------------------------------- backend
  // Wait for the bridge. Never resolve a promise with the App object itself:
  // on Android it is a Proxy, and a value with a "then" looks like a promise.
  async function bridgeReady() {
    for (let i = 0; i < 100 && !(window.go && window.go.main && window.go.main.App); i++) await sleep(30);
    return !!(window.go && window.go.main && window.go.main.App);
  }
  async function api(name, ...args) {
    const ok = await bridgeReady();
    const app = ok ? window.go.main.App : null;
    if (!app || typeof app[name] !== 'function') throw new Error('This action isn\'t available in this version of the app.');
    try {
      return await app[name](...args);
    } catch (e) {
      throw new Error(friendlyErr(e));
    }
  }
  function friendlyErr(e) {
    let m = (e && (e.message || e)) || 'Something went wrong';
    m = String(m).replace(/^Error:\s*/, '');
    return m.charAt(0).toUpperCase() + m.slice(1);
  }
  function on(event, fn) {
    const hook = () => {
      if (window.runtime && window.runtime.EventsOn) { window.runtime.EventsOn(event, (d) => { if (typeof d === 'string') { try { d = JSON.parse(d); } catch (e) {} } fn(d || {}); }); return true; }
      return false;
    };
    if (!hook()) { let n = 0; const t = setInterval(() => { if (hook() || ++n > 1200) clearInterval(t); }, 50); }
  }

  // ---------------------------------------------------------------- state
  const DEFAULT_SETTINGS = { theme: 'system', chime: true, notify: true, speed: 'balanced', keepImages: true, updateOnOpen: false, keepUpNew: true, wifiOnly: true, listenChapters: 10, listenMB: 500, listenNarrator: 'Miles', listenSystem: 'Maeve', listenPauses: 'normal', listenEngine: 'auto', listenBoxes: 'auto', listenNotes: 'auto', listenChime: 'subtle', listenCast: 'system', listenSound: 'speaker' };
  const state = {
    // Known at once, not when the core answers: until then, Settings would
    // leave out what only phones have (Only on Wi-Fi).
    platform: window.NovelBridge ? 'android' : 'desktop',
    settings: Object.assign({}, DEFAULT_SETTINGS, store.get('na-settings', {})),
    novels: store.get('na-lib', null) || [],
    loaded: !!store.get('na-lib', null),
    stats: null,
    // The job list, for novels and manga (internal/jobs): what's running,
    // waiting, paused or stuck, and what finished lately.
    jobs: { jobs: [], finished: [] },
    opening: null, // a chapter being fetched to read: { slug, number }
    log: [],
    showLog: false,
    filter: store.get('na-filter', 'all'),
    kind: store.get('na-kind', 'all'),
    status: 'any',
    sort: store.get('na-sort', 'read'),
    query: '',
    intake: { phase: 'idle', url: '', data: null, err: '', scope: 'all', from: '', to: '', speed: '', images: null, descOpen: false, token: 0, search: null, fromSearch: false },
    novel: null,
    novelSlug: '',
    tocFilter: 'all',
    tocQuery: '',
    synopsisOpen: false,
  };
  const speedWorkers = { gentle: 2, balanced: 4, fast: 8 };
  // Chapters in flight per speed. The fetcher still caps each site at 3
  // requests at once and spaces them out, so the hints describe the effect.
  const SPEED_HINT = {
    gentle: 'Slowest, and easiest on the site.',
    balanced: 'Quick without pushing the site. Right for most novels.',
    fast: 'Quickest. Some sites start refusing if you use it for long.',
  };

  // ---------------------------------------------------------------- theme
  const THEMES = ['light', 'sepia', 'dark', 'system'];
  const THEME_LABEL = { light: 'Light', sepia: 'Sepia', dark: 'Dark', system: 'Match system' };
  const THEME_ICON = { light: 'sun', sepia: 'sepia', dark: 'moon', system: 'monitor' };
  // Swap the theme with every transition off for one frame, so colours flip
  // at once instead of each control fading on its own.
  function applyTheme(t) {
    if (!THEMES.includes(t)) t = 'system';
    const root = document.documentElement;
    if (root.dataset.theme !== t) {
      const off = document.createElement('style');
      off.textContent = '*,*::before,*::after{transition:none!important}';
      document.head.appendChild(off);
      root.dataset.theme = t;
      void document.body.offsetHeight;
      requestAnimationFrame(() => requestAnimationFrame(() => off.remove()));
    }
    store.raw('na-theme', t);
    const next = THEMES[(THEMES.indexOf(t) + 1) % THEMES.length];
    const b = $('#themeBtn');
    if (b) { b.innerHTML = icon(THEME_ICON[t], 18); b.setAttribute('aria-label', `Theme: ${THEME_LABEL[t]}. Switch to ${THEME_LABEL[next]}`); b.title = `Theme: ${THEME_LABEL[t]}`; }
  }
  function cycleTheme() {
    const t = THEMES[(THEMES.indexOf(state.settings.theme) + 1) % THEMES.length];
    saveSettings({ theme: t });
    toast(`Theme: ${THEME_LABEL[t]}`, { timeout: 1800 });
  }
  async function saveSettings(patch) {
    state.settings = Object.assign({}, state.settings, patch);
    store.set('na-settings', state.settings);
    if ('theme' in patch) applyTheme(state.settings.theme);
    try { const s = await api('SaveSettings', state.settings); if (s) { state.settings = Object.assign({}, state.settings, s); store.set('na-settings', state.settings); } } catch (e) { /* older core: kept locally */ }
  }

  // ---------------------------------------------------------------- toasts
  function toast(msg, opts = {}) {
    const box = $('#toasts');
    const el = document.createElement('div');
    el.className = 'toast';
    el.setAttribute('role', opts.tone === 'bad' ? 'alert' : 'status');
    const dot = { ok: '#8FC79B', warn: '#E8B04A', bad: '#F07A6A' }[opts.tone];
    // One button (opts.action) or several (opts.actions). An action with keep: true
    // leaves the toast up, so a reader can tap Open and then Share.
    const acts = opts.actions || (opts.action ? [opts.action] : []);
    if (acts.length > 1) el.classList.add('toast--multi');
    const buttons = acts.map((a, i) => `<button type="button" class="act${opts.plain ? ' act--plain' : ''}" data-i="${i}">${esc(a.label)}</button>`).join('');
    el.innerHTML = `${dot ? `<span class="dot" style="background:${dot}"></span>` : ''}<span class="msg">${esc(msg)}</span>${acts.length > 1 ? `<span class="acts">${buttons}</span>` : buttons}<button type="button" class="x" aria-label="Dismiss">${icon('x', 14)}</button>`;
    const close = () => { el.style.transition = 'opacity .15s'; el.style.opacity = '0'; setTimeout(() => el.remove(), 160); };
    el.querySelectorAll('.act').forEach((b) => b.addEventListener('click', () => { const a = acts[+b.dataset.i]; if (!a.keep) close(); a.fn(); }));
    $('.x', el).addEventListener('click', close);
    box.appendChild(el);
    while (box.children.length > 3) box.firstElementChild.remove();
    const t = opts.timeout === 0 ? 0 : (opts.timeout || (acts.length ? 8000 : 4500));
    if (t) setTimeout(close, t);
    return close;
  }

  // On Android an exported EPUB or CBZ comes back with a content link (r.uri):
  // offer to open it in the reader's own e-book or comic app, or share it
  // (Send to Kindle, Drive, chat…). The toast stays up so both can be used.
  function savedFileToast(msg, r) {
    const fail = (e) => toast(e.message, { tone: 'bad', timeout: 7000 });
    return toast(msg, {
      tone: 'ok',
      timeout: 15000,
      actions: [
        { label: 'Open', keep: true, fn: () => api('OpenFile', r.uri, r.mime).catch(fail) },
        { label: 'Share', keep: true, fn: () => api('ShareFile', r.uri, r.mime, r.fileName || '').catch(fail) },
      ],
    });
  }

  // ---------------------------------------------------------------- notify & chime
  function notify(title, body) {
    if (!state.settings.notify) return;
    if (!document.hidden && document.hasFocus()) return;
    api('Notify', title, body).catch(() => {});
  }
  function chime() {
    if (!state.settings.chime) return;
    try {
      const C = window.AudioContext || window.webkitAudioContext;
      if (!C) return;
      const ctx = new C();
      [659.25, 987.77].forEach((f, i) => {
        const o = ctx.createOscillator(), g = ctx.createGain();
        o.type = 'sine'; o.frequency.value = f;
        const t = ctx.currentTime + i * 0.16;
        g.gain.setValueAtTime(0, t); g.gain.linearRampToValueAtTime(0.12, t + 0.02); g.gain.exponentialRampToValueAtTime(0.0001, t + 0.7);
        o.connect(g); g.connect(ctx.destination); o.start(t); o.stop(t + 0.75);
      });
      setTimeout(() => ctx.close && ctx.close(), 1400);
    } catch (e) {}
  }

  // ---------------------------------------------------------------- overlays
  let overlayClose = null;
  function closeOverlay() { if (overlayClose) { const f = overlayClose; overlayClose = null; f(); } }
  function openOverlay(html, { onClose, top, label, instant } = {}) {
    closeOverlay();
    const prev = document.activeElement;
    const root = $('#overlay');
    root.innerHTML = `<div class="scrim${top ? ' scrim--top' : ''}${instant ? ' scrim--instant' : ''}">${html}</div>`;
    const scrim = root.firstElementChild;
    const dlg = scrim.firstElementChild;
    if (label && dlg) dlg.setAttribute('aria-label', label);
    scrim.addEventListener('mousedown', (e) => { if (e.target === scrim) closeOverlay(); });
    const trap = (e) => {
      if (e.key !== 'Tab') return;
      const f = $$('button:not([disabled]), [href], input:not([disabled]), select, [tabindex]:not([tabindex="-1"])', dlg).filter((x) => x.offsetParent !== null);
      if (!f.length) return;
      if (e.shiftKey && document.activeElement === f[0]) { e.preventDefault(); f[f.length - 1].focus(); }
      else if (!e.shiftKey && document.activeElement === f[f.length - 1]) { e.preventDefault(); f[0].focus(); }
    };
    dlg.addEventListener('keydown', trap);
    overlayClose = () => { root.innerHTML = ''; if (onClose) onClose(); if (prev && prev.focus) prev.focus(); };
    const first = $('[autofocus], input, .btn--primary, .btn--danger, button', dlg);
    if (first) setTimeout(() => first.focus(), 20);
    return dlg;
  }
  function confirmDialog({ title, body, ok = 'OK', cancel = 'Cancel', danger = false, extra = '', cover = '' }) {
    return new Promise((resolve) => {
      let done = false;
      const dlg = openOverlay(`<div class="dialog" role="alertdialog" aria-modal="true" aria-labelledby="dlgT" aria-describedby="dlgB">
        <div style="display:flex;gap:16px;align-items:flex-start">${cover ? `<div style="width:48px;flex:none">${cover}</div>` : ''}
          <div style="display:flex;flex-direction:column;gap:6px;min-width:0"><h2 id="dlgT">${esc(title)}</h2><p id="dlgB">${body}</p></div></div>
        ${extra}
        <div class="dialog__foot"><button type="button" class="btn" data-r="0">${esc(cancel)}</button><button type="button" class="btn ${danger ? 'btn--danger' : 'btn--primary'}" data-r="1">${esc(ok)}</button></div></div>`,
      { onClose: () => { if (!done) resolve(false); } });
      $$('[data-r]', dlg).forEach((b) => b.addEventListener('click', () => {
        done = true;
        const extraVals = {};
        $$('input', dlg).forEach((i) => { extraVals[i.name] = i.type === 'checkbox' ? i.checked : i.value; });
        closeOverlay();
        resolve(b.dataset.r === '1' ? (extra ? extraVals : true) : false);
      }));
    });
  }
  // Popup menu anchored to a button. items: [{label, sub, fn, danger}] or 'sep'
  function openMenu(anchor, items) {
    closeMenu();
    const m = document.createElement('div');
    m.className = 'menu';
    m.setAttribute('role', 'menu');
    m.innerHTML = items.map((it, i) => it === 'sep' ? '<hr>' : `<button type="button" role="menuitem" data-i="${i}" class="${it.danger ? 'danger' : ''}">${esc(it.label)}${it.sub ? `<small>${esc(it.sub)}</small>` : ''}</button>`).join('');
    document.body.appendChild(m);
    const r = anchor.getBoundingClientRect();
    const w = m.offsetWidth, h = m.offsetHeight;
    let left = Math.min(r.left, window.innerWidth - w - 12);
    let top = r.bottom + 6;
    if (top + h > window.innerHeight - 12) top = Math.max(12, r.top - h - 6);
    m.style.left = Math.max(12, left) + 'px';
    m.style.top = top + 'px';
    m.dataset.dy = String(top - r.top);
    anchor.setAttribute('aria-expanded', 'true');
    $$('button', m).forEach((b) => b.addEventListener('click', () => { const it = items[+b.dataset.i]; closeMenu(); it.fn(); }));
    const first = $('button', m); if (first) first.focus();
    m.addEventListener('keydown', (e) => {
      const bs = $$('button', m), i = bs.indexOf(document.activeElement);
      if (e.key === 'ArrowDown') { e.preventDefault(); bs[(i + 1) % bs.length].focus(); }
      if (e.key === 'ArrowUp') { e.preventDefault(); bs[(i - 1 + bs.length) % bs.length].focus(); }
      if (e.key === 'Escape') { e.preventDefault(); closeMenu(); anchor.focus(); }
    });
    menuState = { el: m, anchor };
  }
  let menuState = null;
  function closeMenu() { if (menuState) { menuState.el.remove(); menuState.anchor.setAttribute('aria-expanded', 'false'); menuState = null; } }
  document.addEventListener('mousedown', (e) => { if (menuState && !menuState.el.contains(e.target) && !menuState.anchor.contains(e.target)) closeMenu(); });
  window.addEventListener('resize', () => { if (!menuState || !window.matchMedia('(pointer: coarse)').matches) closeMenu(); });
  window.addEventListener('scroll', () => {
    if (!menuState) return;
    const { el, anchor } = menuState;
    if (!document.body.contains(anchor)) { closeMenu(); return; }
    const r = anchor.getBoundingClientRect();
    if (r.bottom < 0 || r.top > window.innerHeight) { closeMenu(); return; }
    el.style.top = (r.top + Number(el.dataset.dy || 0)) + 'px';
  }, { passive: true });

  // ---------------------------------------------------------------- library data
  async function loadLibrary() {
    try {
      state.novels = (await api('GetNovels')) || [];
      store.set('na-lib', state.novels.map((n) => { const c = Object.assign({}, n); delete c.description; return c; }));
    } catch (e) { if (!state.loaded) state.novels = []; toast(e.message, { tone: 'bad' }); }
    state.loaded = true;
    if (route().name === 'library') { renderShelf(); }
    if (route().name === 'novel' && state.novelSlug) loadNovel(state.novelSlug, true);
  }
  async function loadActivity() {
    try { setJobs(await api('GetJobs')); } catch (e) { /* shown empty */ }
    try {
      const st = await api('GetSettings');
      if (st) { state.settings = Object.assign({}, state.settings, st); store.set('na-settings', state.settings); applyTheme(state.settings.theme); }
    } catch (e) { /* kept as it was */ }
  }
  function setJobs(s) {
    state.jobs = { jobs: (s && s.jobs) || [], finished: (s && s.finished) || [] };
    renderJobsEverywhere();
  }
  // The library, soon: several changes in a row make one reload.
  let libTimer = 0;
  function reloadSoon() {
    if (!libTimer) libTimer = setTimeout(() => { libTimer = 0; loadLibrary(); }, 400);
  }
  function novelBySlug(slug) { return state.novels.find((n) => n.slug === slug); }
  function readInfo(n) {
    const total = n.totalChapters || 0;
    const last = n.lastRead || 0;
    // Read to the end of every chapter that can be read, not just opened.
    const finished = !!n.finished;
    return {
      started: last > 0, finished, reading: last > 0 && !finished, last, total,
      pct: total ? Math.min(100, Math.round((last / total) * 100)) : 0,
    };
  }
  function bookStatus(n) {
    const s = String(n.status || '').toLowerCase();
    if (s.includes('complet') || s.includes('finish') || s.includes('end')) return 'completed';
    if (s.includes('hiatus') || s.includes('pause')) return 'hiatus';
    if (s.includes('ongoing') || s.includes('active') || s.includes('serial')) return 'ongoing';
    return s ? 'other' : '';
  }
  const STATUS_LABEL = { ongoing: 'Ongoing', completed: 'Completed', hiatus: 'On hiatus', other: '' };
  function isFresh(n) {
    return (n.newCount || 0) > 0;
  }

  // ---------------------------------------------------------------- router
  function route() {
    const h = location.hash.replace(/^#\/?/, '');
    const parts = h.split('/');
    if (parts[0] === 'novel' && parts[1]) return { name: 'novel', slug: decodeURIComponent(parts[1]) };
    if (parts[0] === 'settings') return { name: 'settings' };
    if (parts[0] === 'sites') return { name: 'sites' };
    if (MG() && parts[0] === 'manga' && parts[1]) return { name: 'manga', slug: decodeURIComponent(parts[1]) };
    if (MG() && parts[0] === 'read' && parts[1] && parts[2]) return { name: 'read', slug: decodeURIComponent(parts[1]), key: +parts[2] };
    return { name: 'library' };
  }
  let lastRoute = '';
  // Pages stay alive between visits. Leaving the library, a novel or a
  // series keeps its page as it is; coming back puts that same page back,
  // where you were scrolled to, and updates it in place, instead of building
  // everything again (which reloaded covers and jumped to the top).
  const views = new Map(); // route key -> { nodes, y }
  const keepView = (name) => name === 'library' || name === 'novel' || name === 'manga';
  let lastRouteName = '';
  function render() {
    closeMenu();
    const r = route();
    const key = r.name + (r.slug || '');
    const main = $('#main');
    let kept = null;
    if (key !== lastRoute) {
      if (lastRoute && keepView(lastRouteName) && main.firstChild) {
        views.delete(lastRoute);
        views.set(lastRoute, { nodes: Array.from(main.childNodes), y: window.scrollY });
        while (views.size > 6) views.delete(views.keys().next().value);
      }
      kept = views.get(key) || null;
      if (kept) { views.delete(key); main.replaceChildren(...kept.nodes); }
      else if (keepView(r.name)) main.replaceChildren();
    }
    const sb = $('#settingsBtn'); if (r.name === 'settings') sb.setAttribute('aria-current', 'page'); else sb.removeAttribute('aria-current');
    const sib = $('#sitesBtn'); if (sib) { if (r.name === 'sites') sib.setAttribute('aria-current', 'page'); else sib.removeAttribute('aria-current'); }
    document.body.classList.toggle('reading', r.name === 'read');
    if (window.Manga && window.Manga.leave) window.Manga.leave(r);
    if (r.name === 'settings') renderSettings(main);
    else if (r.name === 'sites') window.Manga ? window.Manga.renderSites(main) : renderLibraryPage(main);
    else if (r.name === 'manga') window.Manga.renderSeries(main, r.slug);
    else if (r.name === 'read') window.Manga.renderReader(main, r.slug, r.key);
    else if (r.name === 'novel') renderNovelPage(main, r.slug);
    else renderLibraryPage(main);
    if (key !== lastRoute) { window.scrollTo(0, kept ? kept.y : 0); lastRoute = key; lastRouteName = r.name; }
  }
  // How many pages of the app are behind this one, kept with each page in
  // the browser's history. Back then goes to the page before, and never
  // adds one.
  let depth = 0;
  if (history.state && history.state.naDepth != null) depth = history.state.naDepth;
  else history.replaceState({ naDepth: 0 }, '');
  window.addEventListener('hashchange', () => {
    if (history.state && history.state.naDepth != null) depth = history.state.naDepth;
    else { depth += 1; history.replaceState({ naDepth: depth }, ''); }
    render();
  });
  function goBackPage() {
    if (depth > 0) { history.back(); return; }
    history.replaceState({ naDepth: 0 }, '', '#/');
    render();
  }

  // ================================================================ LIBRARY
  function renderLibraryPage(main) {
    // Back on a kept library page: update it in place.
    if ($('#shelf', main) && $('#intake', main)) {
      renderIntake();
      renderJobs($('#jobs'));
      renderShelf();
      return;
    }
    main.innerHTML = `<div class="wrap stack gap-40">
      <section class="intake" id="intake" aria-labelledby="addH"></section>
      <section class="jobs" id="jobs" aria-label="Downloads" hidden></section>
      <section class="stack" style="gap:20px" id="shelf" aria-labelledby="libH"></section>
    </div>`;
    renderIntake();
    renderJobs($('#jobs'));
    renderShelf();
  }

  // ---------------------------------------------------------------- intake
  function intakeCount(d, it) {
    const ch = d.chapters || [];
    const free = ch.filter((c) => !c.locked);
    if (it.scope === 'from') return free.filter((c) => c.number >= (d.inputChapter || 1)).length;
    if (it.scope === 'range') {
      const f = parseInt(it.from, 10) || 1, t = parseInt(it.to, 10) || Infinity;
      return free.filter((c) => c.number >= f && c.number <= t).length;
    }
    return free.length;
  }
  function renderIntake() {
    const box = $('#intake');
    if (!box) return;
    const it = state.intake;
    const d = it.data;
    const looking = it.phase === 'looking';
    const hasText = it.url.trim().length > 0;
    const canPaste = !!(navigator.clipboard && navigator.clipboard.readText);
    const s = it.search;
    const searching = !!(s && s.phase === 'searching');
    const showingResults = !!(s && !searching && it.url.trim() === s.query);
    let btn;
    // Once a novel is found (or while looking or searching), the field's
    // button clears it; the card below holds the main action.
    if (looking || searching || (it.phase === 'found' && d) || (showingResults && it.phase === 'idle')) {
      const lbl = looking ? 'Stop looking' : searching ? 'Stop searching' : s ? 'Clear search' : 'Clear link';
      btn = `<button type="button" class="btn btn--ghost" data-act="intake-clear" aria-label="${lbl}" title="${lbl}">${icon('x', 16)}</button>`;
    } else if (it.phase === 'error') btn = `<button type="submit" class="btn">Try again</button>`;
    else if (hasText && !isLink(it.url)) btn = `<button type="submit" class="btn btn--primary">${icon('search', 16)} Search</button>`;
    else if (hasText || !canPaste) btn = `<button type="submit" class="btn btn--primary">Find<span class="wide"> novel</span> ${icon('arrow', 16)}</button>`;
    else btn = `<button type="button" class="btn" data-act="paste">Paste</button>`;

    let panel = '';
    if (looking) {
      panel = `<div class="card skeleton" data-key="sk-${it.token}" aria-live="polite">
        <div class="sk" style="width:88px;height:132px;flex:none;border-radius:6px"></div>
        <div style="flex:1;display:flex;flex-direction:column;gap:10px;padding-top:4px">
          <div style="display:flex;align-items:center;gap:8px;font-size:14px;color:var(--muted)">${spinner(16)} Reading ${esc(hostOf(it.lookupUrl || normaliseUrl(it.url)) || 'the site')}…</div>
          <div class="sk" style="height:20px;width:78%"></div><div class="sk" style="height:12px;width:40%"></div>
          <div class="sk sk--soft" style="height:12px;width:92%;margin-top:8px"></div><div class="sk sk--soft" style="height:12px;width:70%"></div>
        </div></div>`;
    } else if (it.phase === 'error') {
      panel = `<div class="err-box" data-key="err" id="intakeErr" role="alert"><b>${esc(it.err.title)}</b><span>${esc(it.err.body)}</span></div>`;
    } else if (it.phase === 'found' && d) {
      panel = foundCard(d, it);
    }
    // Patched in place: option taps don't rebuild the card, so its entrance
    // plays once and the phone sheet keeps its scroll position.
    morph(box, `
      <h1 class="page-h" id="addH">${MG() ? 'Add a novel or manga' : 'Add a novel'}</h1>
      <form class="linkbox${it.phase === 'error' ? ' is-error' : ''}" id="intakeForm" novalidate>
        <label>${icon(it.phase === 'error' ? 'alert' : hasText && !isLink(it.url) ? 'search' : 'link', 18)}
          <input type="text" id="novelUrl" placeholder="${window.matchMedia('(max-width: 640px)').matches ? 'Link or title' : MG() ? 'Paste a novel or manga link, or search novels by title' : 'Paste a link, or search by title'}" aria-label="${MG() ? 'Novel or manga link, or a novel title to search for' : 'Novel link, or a title to search for'}" autocomplete="off" autocapitalize="off" spellcheck="false" enterkeyhint="${hasText && !isLink(it.url) ? 'search' : 'go'}" value="${esc(it.url)}" ${looking || searching ? 'readonly' : ''} ${it.phase === 'error' ? 'aria-invalid="true" aria-describedby="intakeErr"' : ''}>
        </label>${btn}
      </form>
      ${panel}${s ? searchPanel(s) : ''}
      ${panel || s ? '' : (MG() ? `<p class="hint" data-key="hint">Type a title to search 8 novel sites at once (plus Chinese and Japanese sites, translated to English automatically), or paste a link from 17 novel sites and 12 manga, manhwa and manhua sites. <a href="#/sites">See every supported site</a></p>` : `<p class="hint" data-key="hint">Type a title to search 8 sites at once, plus Chinese and Japanese sites translated to English automatically. Or paste a link from Wattpad, AO3, Royal Road, 69shuba and 13 more. <a href="#/sites">See all</a></p>`)}`);
    // Attributes don't move a field's live value once it's been typed in.
    const input = $('#novelUrl');
    if (input && input.value !== it.url) input.value = it.url;
    const img = $('#optImages', box); if (img) img.checked = it.images !== false;
    const ku = $('#optKeepUp', box); if (ku) ku.checked = keepUpFor(it);
    $$('input[name="scope"]', box).forEach((r) => { r.checked = r.value === it.scope; });
    [['rFrom', it.from || 1], ['rTo', it.to || (d && d.totalChapters) || '']].forEach(([id, v]) => { const el = $('#' + id, box); if (el && document.activeElement !== el && el.value !== String(v)) el.value = v; });
  }
  function focusUrl() { const i = $('#novelUrl'); if (i) { i.focus(); const v = i.value; i.setSelectionRange(v.length, v.length); } }
  function normaliseUrl(u) {
    u = String(u || '').trim();
    if (u && !/^https?:\/\//i.test(u)) u = 'https://' + u;
    return u;
  }
  // fromSearch: the link is a search result. The field keeps the search
  // words, and closing the card goes back to the results.
  async function lookup(raw, fromSearch) {
    const url = normaliseUrl(raw);
    if (!url) return;
    if (MG() && await window.Manga.recognises(url)) {
      cancelIntake();
      window.Manga.openAdd(url);
      return;
    }
    const it = state.intake;
    const token = ++it.token;
    if (!fromSearch) { it.search = null; it.searchToken = (it.searchToken || 0) + 1; }
    Object.assign(it, { phase: 'looking', url: fromSearch ? it.url : raw.trim(), lookupUrl: url, fromSearch: !!fromSearch, data: null, err: '', scope: 'all', from: '', to: '', descOpen: false, speed: state.settings.speed, images: state.settings.keepImages, keepUp: null });
    renderIntake();
    try {
      const d = await api('DiscoverNovel', url);
      if (token !== it.token) return;
      if (d && d.checkUrl) { needVerify(d.checkUrl, () => { if (token === it.token) lookup(raw, fromSearch); }, () => { if (token === it.token) { if (fromSearch) closeFound(); else cancelIntake(); } }); return; }
      if (!d || !d.title) throw new Error('No novel found at that link.');
      it.data = d;
      it.lookupUrl = url;
      it.phase = 'found';
      it.scope = d.inputKind === 'chapter' && (d.inputChapter || 0) > 1 && !d.existingSlug ? 'from' : 'all';
      renderIntake();
      const first = $('.found .btn--primary');
      if (first && window.innerWidth > 640) first.focus();
    } catch (e) {
      if (token !== it.token) return;
      if (fromSearch) {
        const er = explainLookupError(e.message, url);
        closeFound();
        toast(`${er.title} ${er.body}`, { tone: 'bad' });
        return;
      }
      it.phase = 'error';
      it.err = explainLookupError(e.message, url);
      renderIntake();
    }
  }
  // A site wants a human check. Only the person can complete it, in the
  // site window, which opens when they ask.
  async function needVerify(url, then, otherwise) {
    const name = hostOf(url) || 'The site';
    const yes = await confirmDialog({ title: `${name} wants to check you’re human`, body: 'Complete the check in the site window. InkShelfs continues automatically.', ok: 'Verify', cancel: 'Not now' });
    if (!yes) { if (otherwise) otherwise(); return; }
    if (await verifySite(url)) { if (then) then(); } else if (otherwise) otherwise();
  }
  async function verifySite(url) {
    try {
      const ok = await api('Verify', url);
      if (ok) toast(`${hostOf(url) || 'The site'} let InkShelfs in.`, { tone: 'ok' });
      return !!ok;
    } catch (e) { toast(e.message, { tone: 'bad' }); return false; }
  }
  function explainLookupError(msg, url) {
    const m = String(msg || '');
    const host = hostOf(url) || 'that site';
    if (/no such host|dial tcp|connection refused|network|timeout|offline|unreachable/i.test(m)) return { title: `Can’t reach ${host}.`, body: 'Check your internet connection, then try again.' };
    if (/404|doesn't exist/i.test(m)) return { title: 'That page doesn’t exist.', body: 'Check the link, or paste the novel’s main page or any of its chapters.' };
    if (/bot check|refused|blocked/i.test(m)) return { title: `${host} refused the request.`, body: 'Open the site in your browser to check it works, then try again.' };
    if (/no chapters|not a novel|list|couldn't find|could not find|no novel/i.test(m)) return { title: 'That doesn’t look like a novel page.', body: 'Open the novel you want and paste its page, or any of its chapters.' };
    if (/browser fetch failed|failed to fetch/i.test(m)) return { title: `${host} didn’t answer.`, body: 'It may be down or blocking the app right now. Try again in a minute, or paste the link from a different mirror of the site.' };
    return { title: 'Couldn’t read that link.', body: explainJobError(m, url) };
  }
  // Android's Back button asks the page first (MainActivity). Close the
  // topmost thing that's open; say "handled" so the app doesn't go back a
  // page or close.
  window.__naBack = () => {
    if (menuState) { closeMenu(); return 'handled'; }
    if (overlayClose) { closeOverlay(); return 'handled'; }
    if (route().name === 'library' && (state.intake.phase !== 'idle' || state.intake.search)) { stepBackIntake(); return 'handled'; }
    if (route().name !== 'library') { goBackPage(); return 'handled'; }
    return 'exit'; // leave the app; downloads and listening keep going
  };
  function cancelIntake() {
    state.intake.token++;
    state.intake.searchToken = (state.intake.searchToken || 0) + 1;
    Object.assign(state.intake, { phase: 'idle', url: '', data: null, err: '', search: null, fromSearch: false });
    renderIntake();
  }
  // Close the novel card (or stop reading the site) but keep the search
  // results it was opened from.
  function closeFound() {
    const it = state.intake;
    if (!it.search) { cancelIntake(); return; }
    it.token++;
    Object.assign(it, { phase: 'idle', data: null, err: '', fromSearch: false, url: it.search.query });
    renderIntake();
  }
  // Escape / Back: the card first, then the search, then the field.
  function stepBackIntake() {
    const it = state.intake;
    if (it.phase !== 'idle' && it.search) closeFound();
    else cancelIntake();
  }
  // On unless only part of the novel was asked for, until it's changed.
  function keepUpFor(it) { return it.keepUp != null ? it.keepUp : it.scope !== 'range' && state.settings.keepUpNew !== false; }
  function foundCard(d, it) {
    const total = d.totalChapters || 0;
    const crawl = d.tocMode === 'crawl';
    const site = d.siteName || hostOf(d.url);
    const warnings = d.warnings || [];
    const verify = warnings.some((w) => /verify you are human|human check|real browser/i.test(w));
    const notes = warnings.map((w) => {
      if (/paid|locked/i.test(w)) return `<div class="note note--amber">${icon('lock', 16)}<span>${esc(w)}</span></div>`;
      if (/verify you are human|human/i.test(w)) return `<div class="note note--amber">${icon('shield', 16)}<span>${esc(w.replace(/the site browser window pops up so you can tick it once; it's remembered after that/i, 'A site window opens so you can tick it once. It’s remembered after that'))}</span></div>`;
      return `<div class="note">${icon('info', 16)}<span>${esc(w)}</span></div>`;
    });
    const poster = d.coverData || d.cover;
    const en = d.english || null;
    const foreign = d.language && d.language !== 'en';
    const lname = foreign ? ((LANGS[d.language] || {}).name || 'other-language') : '';
    if (foreign) notes.unshift(`<div class="note">${icon('info', 16)}<span>${esc(lname)} novel. Chapters are saved in ${esc(lname)} and translated to English with Google Translate: the first few as they download, the rest in the background, a few a minute. You can switch between the two while reading.</span></div>`);
    const showTitle = (en && en.title) || d.title, showAuthor = (en && en.author) || d.author, showDesc = (en && en.description) || d.description;
    let sub = `${esc(showAuthor || 'Unknown author')}`;
    sub += crawl ? ' · chapter count unknown' : ` · ${plural(total, 'chapter')}`;
    const head = `<div class="found__head">
        <button type="button" class="icon-btn icon-btn--sm found__x" data-act="intake-cancel" aria-label="Close">${icon('x', 16)}</button>
        <div class="found__cover">${coverHTML(poster, d.title, d.author, false)}</div>
        <div class="found__meta">
          <span style="font-size:12px;color:var(--muted)">${esc(site)}${d.status ? ` · ${esc(d.status)}` : ''}</span>
          <span class="found__title" id="foundT">${esc(niceTitle(showTitle))}</span>
          ${foreign && en && en.title && en.title !== d.title ? `<span class="found__orig" lang="${esc(d.language)}">${esc(d.title)}</span>` : ''}
          <span style="font-size:14px;color:var(--muted)">${sub}</span>
          ${showDesc ? `<p class="found__desc${it.descOpen ? ' is-open' : ''}">${esc(showDesc)}</p>` : ''}
        </div></div>`;

    // Already in the library: open it or update it.
    if (d.existingSlug) {
      return `<div class="sheet-scrim" data-key="scrim" data-act="intake-cancel"></div><div class="card found" data-key="found-${it.token}" role="dialog" aria-labelledby="foundT">${head}
        <div class="found__notes"><div class="note note--green">${icon('check', 16, 2.5)}<span><strong>You have this one.</strong> ${num(d.downloaded)} of ${plural(total, 'chapter')} are saved.</span></div>${notes.join('')}</div>
        <div class="found__foot"><button type="button" class="btn btn--ghost" data-act="intake-cancel">Cancel</button>
          <a class="btn" href="#/novel/${encodeURIComponent(d.existingSlug)}" data-act="intake-open">Open novel</a>
          <button type="button" class="btn btn--primary" data-act="intake-update">${icon('refresh', 16)} Update it</button></div></div>`;
    }

    // The same novel from another site.
    if (d.owned) {
      const from = esc(d.owned.site || 'another site');
      notes.unshift(`<div class="note note--green">${icon('check', 16, 2.5)}<span><strong>${d.owned.match === 'same' ? `You have this one, from ${from}.` : `You may already have this, from ${from}.`}</strong> Downloading it here makes a separate copy. <a href="#/novel/${encodeURIComponent(d.owned.slug)}" data-act="intake-open">Open yours</a></span></div>`);
    }

    const chapterLink = d.inputKind === 'chapter' && (d.inputChapter || 0) > 1;
    const count = intakeCount(d, it);
    let scope = '';
    if (!crawl) {
      if (chapterLink) {
        const pasted = (d.chapters || []).find((c) => c.number === d.inputChapter);
        scope = `<fieldset style="margin:0;padding:0;border:0;display:flex;flex-direction:column;gap:8px">
          <legend style="padding:0;margin-bottom:8px;font-size:14px;font-weight:500">You pasted chapter ${num(d.inputChapter)}${pasted && pasted.title ? ` · ${esc(pasted.title)}` : ''}. Download…</legend>
          <label class="choice"><input type="radio" name="scope" value="from" class="check" ${it.scope === 'from' ? 'checked' : ''}><span><b>From chapter ${num(d.inputChapter)} onward</b><small>${plural(intakeCount(d, { scope: 'from' }), 'chapter')} · pick up where you are</small></span></label>
          <label class="choice"><input type="radio" name="scope" value="all" class="check" ${it.scope === 'all' ? 'checked' : ''}><span><b>The whole novel</b><small>${plural(intakeCount(d, { scope: 'all' }), 'chapter')} from chapter 1</small></span></label>
          <label class="choice"><input type="radio" name="scope" value="range" class="check" ${it.scope === 'range' ? 'checked' : ''}><span><b>A range</b><small>Pick the first and last chapter</small></span></label>
        </fieldset>`;
      } else {
        scope = `<div class="opt-row"><span class="lbl">Chapters</span>
          <div class="seg" role="radiogroup" aria-label="Which chapters">
            <button type="button" role="radio" aria-checked="${it.scope !== 'range'}" data-scope="all">All ${num(intakeCount(d, { scope: 'all' }))}</button>
            <button type="button" role="radio" aria-checked="${it.scope === 'range'}" data-scope="range">A range</button>
          </div></div>`;
      }
      if (it.scope === 'range') {
        scope += `<div class="range">
          <label>From<input class="num" type="number" min="1" inputmode="numeric" id="rFrom" value="${esc(it.from || 1)}"></label>
          <label>To<input class="num" type="number" min="1" inputmode="numeric" id="rTo" value="${esc(it.to || total)}" placeholder="${total}"></label>
          <span class="tally" id="rTally">${plural(count, 'chapter')} · get the rest any time from its page</span></div>`;
      }
    }
    const speed = it.speed || state.settings.speed;
    const opts = `<div class="found__opts">${scope}
      <div class="opt-row"><span class="lbl">Speed</span><div>
        <div class="seg" role="radiogroup" aria-label="Download speed">
          ${['gentle', 'balanced', 'fast'].map((s) => `<button type="button" role="radio" aria-checked="${speed === s}" data-speed="${s}">${s[0].toUpperCase() + s.slice(1)}</button>`).join('')}
        </div><div class="sub">${SPEED_HINT[speed] || ''}</div></div></div>
      <div class="opt-row"><span class="lbl" id="imgL">Images</span>
        <label class="opt-check"><input type="checkbox" class="check" id="optImages" aria-describedby="imgL" ${it.images !== false ? 'checked' : ''}>
        <span>Keep chapter images <span class="muted">(text and [System] boxes are always kept)</span></span></label></div>
      <div class="opt-row"><span class="lbl" id="kuL">New chapters</span>
        <label class="opt-check"><input type="checkbox" class="check" id="optKeepUp" aria-describedby="kuL" ${keepUpFor(it) ? 'checked' : ''}>
        <span>Keep up to date <span class="muted">(download new chapters when they’re found)</span></span></label></div>
    </div>`;
    const label = crawl ? 'Start downloading' : count > 0 ? `Download ${plural(count, 'chapter')}` : 'Nothing to download';
    return `<div class="sheet-scrim" data-key="scrim" data-act="intake-cancel"></div><div class="card found" data-key="found-${it.token}" role="dialog" aria-labelledby="foundT">${head}
      ${notes.length ? `<div class="found__notes">${notes.join('')}</div>` : ''}
      ${opts}
      <div class="found__foot">
        <button type="button" class="btn btn--ghost" data-act="intake-cancel">Cancel</button>
        ${verify ? `<button type="button" class="btn" data-act="site-window">Open site window ${icon('external', 15)}</button>` : ''}
        <button type="button" class="btn btn--primary" data-act="intake-start" ${!crawl && count === 0 ? 'disabled' : ''}>${icon('download', 16)} ${label}</button>
      </div></div>`;
  }
  // ---------------------------------------------------------------- search
  // Text with a dot and no spaces ("novelfire.net/book/x") is a link;
  // anything else is a title to search for.
  function isLink(v) {
    v = String(v || '').trim();
    return /^https?:\/\//i.test(v) || (!/\s/.test(v) && /^[\w-]+(\.[\w-]+)+([/?#:]|$)/.test(v));
  }
  // Languages whose sites can be searched, with their names for chips.
  const LANGS = {
    zh: { native: '中文', name: 'Chinese' },
    ja: { native: '日本語', name: 'Japanese' },
    ko: { native: '한국어', name: 'Korean' },
  };
  const CJK_RE = /[\u3040-\u30ff\u3400-\u9fff\uac00-\ud7af]/;
  const langOn = (l) => (store.get('na-search-langs', []) || []).includes(l);
  // Which foreign languages a search covers: the chips that are on, or all
  // of them when the title itself is typed in Chinese / Japanese / Korean.
  function searchLangs(r, query) {
    const avail = (r && r.foreignLanguages) || [];
    return CJK_RE.test(query || '') ? avail : avail.filter(langOn);
  }
  function foreignBusy(langs) { return langs.map((l) => (LANGS[l] ? LANGS[l].name : l) + ' sites'); }
  // "A", "A and B", "A, B and C"
  function listAnd(xs) {
    xs = (xs || []).filter(Boolean);
    return xs.length < 2 ? (xs[0] || '') : `${xs.slice(0, -1).join(', ')} and ${xs[xs.length - 1]}`;
  }
  // Search runs in stages: sites that answer plain HTTP first (shown as soon
  // as they're in), then sites read through the site browser, merged into
  // the same results. "optin" sites run only when asked.
  async function runSearch(query) {
    const it = state.intake;
    query = query.replace(/\s+/g, ' ').trim();
    it.token++;
    const token = it.searchToken = (it.searchToken || 0) + 1;
    const prev = it.search && it.search.query === query ? it.search : null;
    Object.assign(it, { phase: 'idle', data: null, err: '', fromSearch: false, url: query });
    it.search = { query, phase: 'searching', result: null, err: '', more: false, busy: [], counts: prev ? prev.counts : {} };
    renderIntake();
    try {
      const r = await api('SearchNovels', query, 'quick');
      if (token !== it.searchToken) return;
      Object.assign(it.search, { result: r, phase: 'done', busy: r.pending || [] });
      renderIntake();
      if ((r.pending || []).length) await searchStage(token, 'browser', r.pending);
      const langs = searchLangs(it.search.result, query);
      if (langs.length) await searchStage(token, 'foreign:' + langs.join(','), foreignBusy(langs));
    } catch (e) {
      if (token !== it.searchToken) return;
      it.search.phase = 'error';
      it.search.err = e.message;
      renderIntake();
    }
  }
  async function searchStage(token, stage, names) {
    const it = state.intake, s = it.search;
    if (!s || token !== it.searchToken) return;
    s.busy = names || [];
    s.busyStage = stage;
    renderIntake();
    try {
      const r = await api('SearchNovels', s.query, stage);
      if (token !== it.searchToken) return;
      s.result = r;
    } catch (e) {
      if (token !== it.searchToken) return;
      toast(e.message, { tone: 'bad' });
    }
    s.busy = [];
    renderIntake();
  }
  async function countChapters(url) {
    const s = state.intake.search;
    if (!s || !url) return;
    const c = s.counts[url];
    if (c && (c.state === 'loading' || c.state === 'done')) return;
    s.counts[url] = { state: 'loading' };
    renderIntake();
    try {
      const r = await api('CountChapters', url);
      s.counts[url] = Object.assign({ state: 'done' }, r);
    } catch (e) {
      s.counts[url] = { state: 'error', err: e.message };
      toast(explainLookupError(e.message, url).title, { tone: 'bad' });
    }
    if (state.intake.search === s) renderIntake();
  }
  // One site at a time: each count reads the site's whole chapter list.
  async function countGroup(key) {
    const s = state.intake.search;
    const g = s && s.result && (s.result.groups || []).find((x) => x.key === key);
    if (!g) return;
    for (const h of g.hits) {
      if (state.intake.search !== s) return;
      await countChapters(h.url);
    }
  }
  // What a row says about chapters: the exact count once counted, else what
  // the site's search page showed.
  function hitChapters(h, c) {
    if (c && c.state === 'done') {
      if (c.unknown) return { n: 0, text: 'Count unknown', how: 'Found one by one while downloading' };
      const locked = (c.total || 0) - (c.free || 0);
      return { n: c.free, text: plural(c.free, 'chapter'), how: locked > 0 ? `Counted · ${num(locked)} locked` : 'Counted', exact: true };
    }
    if (h.chapters) return { n: h.chapters, text: plural(h.chapters, 'chapter'), how: 'From the site’s listing' };
    return { n: 0, text: 'Not listed', how: '' };
  }
  function searchPanel(s) {
    if (s.phase === 'searching') {
      return `<div class="sresults" data-key="sr" aria-live="polite" aria-busy="true">
        <div class="sresults__head"><span class="sresults__status">${spinner(16)} Searching novel sites for “${esc(s.query)}”…</span></div>
        ${[0, 1].map((i) => `<div class="card sgroup sgroup--sk" data-key="sk-${i}"><div class="sgroup__head"><div class="sk" style="width:56px;height:84px;border-radius:6px;flex:none"></div>
          <div style="flex:1;display:flex;flex-direction:column;gap:10px;padding-top:4px"><div class="sk" style="height:18px;width:${i ? 52 : 68}%"></div><div class="sk sk--soft" style="height:12px;width:30%"></div></div></div>
          <div class="sgroup__rows"><div class="sk sk--soft" style="height:44px;margin:0 16px 16px"></div></div></div>`).join('')}
      </div>`;
    }
    if (s.phase === 'error') {
      return `<div class="sresults" data-key="sr"><div class="err-box" role="alert"><b>Search didn’t work.</b><span>${esc(s.err)}</span></div></div>`;
    }
    const r = s.result || {};
    const cjkQuery = CJK_RE.test(s.query);
    // Hide rows from languages whose chip is off (unless the title was typed in that language).
    const groups = (r.groups || []).map((g) => Object.assign({}, g, { hits: g.hits.filter((h) => !h.language || h.language === 'en' || cjkQuery || langOn(h.language)) })).filter((g) => g.hits.length);
    const sites = r.sites || [];
    const searched = sites.length;
    const failed = sites.filter((x) => x.error);
    const onSites = new Set();
    groups.forEach((g) => g.hits.forEach((h) => onSites.add(h.siteId)));
    const shown = s.more ? groups : groups.slice(0, 6);
    const busy = s.busy || [];
    const stillText = s.busyStage === 'optin'
      ? `Searching ${esc(listAnd(busy))} through the site window. If it asks you to verify you’re human, tick the check there.`
      : String(s.busyStage || '').startsWith('foreign')
        ? `Finding the original title and searching ${esc(listAnd(busy))}. Their novels are translated to English automatically.`
        : `Still waiting for ${esc(listAnd(busy))}. Their results will join these.`;
    const still = busy.length ? `<div class="sresults__still" data-key="still">${spinner(14)} <span>${stillText}</span></div>` : '';
    const avail = r.foreignLanguages || [];
    const chips = avail.length ? `<div class="sresults__langs" data-key="langs" role="group" aria-label="Also search sites in other languages"><span class="muted">Also search</span>${avail.map((l) => `<button type="button" class="chip" data-act="search-lang" data-lang="${esc(l)}" aria-pressed="${cjkQuery || langOn(l)}" ${cjkQuery ? 'disabled' : ''} title="${esc((LANGS[l] || {}).name || l)} sites; their novels are translated to English automatically"><span lang="${esc(l)}">${esc((LANGS[l] || {}).native || l)}</span> ${esc((LANGS[l] || {}).name || l)}</button>`).join('')}</div>` : '';
    const head = groups.length
      ? `<div class="sresults__head"><h2 class="sresults__h">Results for “${esc(s.query)}”</h2><span class="muted">${plural(groups.length, 'novel')} on ${plural(onSites.size, 'site')}</span></div>${chips}${still}`
      : busy.length
        ? `<div class="sresults__head"><h2 class="sresults__h">Nothing yet for “${esc(s.query)}”</h2></div>${chips}${still}`
        : `<div class="sresults__head"><h2 class="sresults__h">Nothing found for “${esc(s.query)}”</h2></div>
         ${chips}<div class="note" data-key="empty">${icon('info', 16)}<span>None of the ${plural(searched - failed.length, 'site')} searched list a novel by that name. Check the spelling, or try fewer words, like just the first two.</span></div>`;
    const foot = [];
    if (failed.length) {
      foot.push(`<details class="note sfail"><summary>${plural(failed.length, 'site')} couldn’t be searched</summary>${failed.map((x) => `<div class="sfail__row"><span><b>${esc(x.name)}</b>: ${esc(x.error)}</span>
        <button type="button" class="btn btn--sm" data-act="search-again" data-id="${esc(x.id)}" data-name="${esc(x.name)}" data-url="${esc(x.checkUrl || '')}">${x.checkUrl ? 'Verify' : 'Try again'}</button></div>`).join('')}</details>`);
    }
    const bs = r.optInSites || [];
    if (bs.length && !busy.length) {
      foot.push(`<div class="sresults__more"><span>${esc(listAnd(bs))} ${bs.length === 1 ? 'isn’t' : 'aren’t'} searched by default because ${bs.length === 1 ? 'its search asks' : 'their search asks'} you to verify you’re human in the site window.</span>
        <button type="button" class="btn btn--sm" data-act="search-optin">Search ${bs.length === 1 ? esc(bs[0]) : 'them'} too</button></div>`);
    }
    const searchedNote = searched ? `<p class="hint">Searched ${esc(listAnd(sites.map((x) => x.name)))}. Other sites don’t have a search the app can read yet; paste their links instead.</p>` : '';
    return `<div class="sresults" data-key="sr" aria-live="polite">${head}
      ${shown.map((g) => groupCard(g, s)).join('')}
      ${groups.length > shown.length ? `<button type="button" class="btn sresults__all" data-act="search-more">Show ${plural(groups.length - shown.length, 'more result')}</button>` : ''}
      ${foot.join('')}${searchedNote}</div>`;
  }
  function groupCard(g, s) {
    const rows = g.hits.map((h) => ({ h, c: s.counts[h.url], ch: hitChapters(h, s.counts[h.url]) }));
    const best = Math.max(0, ...rows.map((x) => x.ch.n));
    // One site ahead gets a badge; sites behind the best get an amber count.
    const atBest = rows.filter((x) => x.ch.n === best).length;
    const markBest = rows.length > 1 && best > 0 && atBest === 1 && rows.some((x) => x.ch.n > 0);
    const uncounted = rows.filter((x) => !(x.c && (x.c.state === 'done' || x.c.state === 'loading'))).length;
    const sitesLine = rows.length > 1 ? `On ${plural(rows.length, 'site')}` : `On ${esc(rows[0].h.siteName)}`;
    return `<article class="card sgroup" data-key="g-${esc(g.key)}" aria-labelledby="gt-${esc(g.key)}">
      <div class="sgroup__head">
        <div class="sgroup__cover">${coverHTML(g.cover, niceTitle(g.title), g.author, true)}</div>
        <div class="sgroup__meta">
          <h3 class="sgroup__title" id="gt-${esc(g.key)}">${esc(niceTitle(g.title))}</h3>
          ${(() => { const o = g.hits.find((h) => h.titleOriginal && h.titleOriginal !== g.title && h.titleOriginal !== h.title); return o ? `<span class="sgroup__orig" lang="${esc(o.language)}">${esc(o.titleOriginal)}</span>` : ''; })()}
          <span class="muted">${g.author ? esc(g.author) + ' · ' : ''}${sitesLine}</span>
        </div>
        ${rows.length > 1 && uncounted > 0 ? `<button type="button" class="btn btn--sm sgroup__countall" data-act="search-count-all" data-key="${esc(g.key)}" title="Read each site’s full chapter list to compare">Compare counts</button>` : ''}
      </div>
      <ul class="sgroup__rows">${rows.map((x) => hitRow(x, markBest && x.ch.n === best, best > 0 && x.ch.n > 0 && x.ch.n < best)).join('')}</ul>
    </article>`;
  }
  function hitRow({ h, c, ch }, isBest, isBehind) {
    const loading = c && c.state === 'loading';
    const latest = (c && c.state === 'done' && c.latest) || h.latest || '';
    const own = h.owned || null;
    const slug = (c && c.existingSlug) || h.existingSlug || (own && own.match === 'same' ? own.slug : '');
    const exact = !!((c && c.existingSlug) || h.existingSlug);
    const maybe = !slug && own ? own : null;
    const count = loading
      ? `<span class="srow__n">${spinner(14)} Counting…</span>`
      : `<span class="srow__n${ch.n ? '' : ' is-none'}${isBehind ? ' is-behind' : ''}">${esc(ch.text)}</span>${ch.how ? `<small>${ch.exact ? icon('check', 12, 2.5) + ' ' : ''}${esc(ch.how)}</small>` : ''}`;
    const countBtn = !loading && !(c && c.state === 'done')
      ? `<button type="button" class="btn btn--sm" data-act="search-count" data-url="${esc(h.url)}" title="Read the site’s full chapter list">Count</button>` : '';
    const main = slug
      ? `<a class="btn btn--sm btn--primary" href="#/novel/${encodeURIComponent(slug)}" data-act="intake-open">Open</a>`
      : `<button type="button" class="btn btn--sm btn--primary" data-act="search-get" data-url="${esc(h.url)}" aria-label="Download from ${esc(h.siteName)}">${icon('download', 15)} Get</button>`;
    return `<li class="srow${isBest ? ' is-best' : ''}" data-key="r-${esc(h.url)}">
      <div class="srow__site"><b>${esc(h.siteName)}</b>${h.language && h.language !== 'en' ? `<span class="pill pill--rust" title="Saved in ${esc((LANGS[h.language] || {}).name || h.language)} and translated to English automatically"><span lang="${esc(h.language)}">${esc((LANGS[h.language] || {}).native || h.language)}</span> → EN</span>` : ''}${isBest ? '<span class="pill pill--green">Most chapters</span>' : ''}${slug ? `<span class="pill pill--green">In library${exact || !own ? '' : ` · from ${esc(own.site)}`}</span>` : maybe ? `<a class="pill" href="#/novel/${encodeURIComponent(maybe.slug)}" data-act="intake-open">You may have this · Open</a>` : ''}</div>
      <div class="srow__count">${count}</div>
      <div class="srow__latest" title="${esc(latest)}">${latest ? 'Latest: ' + esc(latest) : ''}</div>
      <div class="srow__acts">${countBtn}
        <button type="button" class="btn btn--sm" data-act="search-preview" data-url="${esc(h.url)}" aria-label="Preview on ${esc(h.siteName)}" title="Open this page in the site window">Preview ${icon('external', 14)}</button>
        ${slug && !exact ? `<button type="button" class="btn btn--sm btn--ghost" data-act="search-get" data-url="${esc(h.url)}" title="Download this site’s copy as well">Separate copy</button>` : ''}${main}</div>
    </li>`;
  }

  // The intake card is patched in place, so its controls are wired once here.
  document.addEventListener('input', (e) => {
    const el = e.target;
    if (el.id === 'novelUrl') {
      const it = state.intake;
      const was = it.url.trim().length > 0;
      it.url = el.value;
      if (it.phase === 'error') { it.phase = 'idle'; renderIntake(); return; }
      const nowLink = isLink(it.url), nowQuery = !!(it.search && it.url.trim() === it.search.query);
      if ((was !== (el.value.trim().length > 0) || nowLink !== !!it.wasLink || nowQuery !== !!it.wasQuery) && it.phase === 'idle') renderIntake();
      it.wasLink = nowLink; it.wasQuery = nowQuery;
    } else if ((el.id === 'rFrom' || el.id === 'rTo') && state.intake.data) {
      state.intake[el.id === 'rFrom' ? 'from' : 'to'] = el.value;
      const n = intakeCount(state.intake.data, state.intake);
      const t = $('#rTally'); if (t) t.textContent = `${plural(n, 'chapter')} · get the rest any time from its page`;
      const b = $('[data-act="intake-start"]'); if (b) { b.disabled = n === 0; b.lastChild.textContent = ' ' + (n > 0 ? `Download ${plural(n, 'chapter')}` : 'Nothing to download'); }
    }
  });
  document.addEventListener('paste', (e) => {
    const el = e.target;
    if (el.id !== 'novelUrl') return;
    setTimeout(() => {
      state.intake.url = el.value;
      if (state.intake.phase === 'idle') renderIntake();
      focusUrl();
    }, 30);
  });
  document.addEventListener('submit', (e) => {
    if (e.target.id !== 'intakeForm') return;
    e.preventDefault();
    const v = state.intake.url.trim();
    if (!v) return;
    if (isLink(v)) lookup(v);
    else runSearch(v);
  });
  document.addEventListener('change', (e) => {
    const el = e.target;
    if (el.name === 'scope' && el.closest('#intake')) { state.intake.scope = el.value; renderIntake(); }
    if (el.id === 'optImages') state.intake.images = el.checked;
    if (el.id === 'optKeepUp') state.intake.keepUp = el.checked;
  });
  document.addEventListener('click', (e) => {
    if (!e.target.closest('#intake')) return;
    const sc = e.target.closest('[data-scope]');
    if (sc) { state.intake.scope = sc.dataset.scope; renderIntake(); if (sc.dataset.scope === 'range') { const f = $('#rFrom'); if (f) f.focus(); } return; }
    const sp = e.target.closest('[data-speed]');
    if (sp) { state.intake.speed = sp.dataset.speed; renderIntake(); return; }
    if (e.target.closest('.found__desc')) { state.intake.descOpen = !state.intake.descOpen; renderIntake(); }
  });
  // A download started below a long list of search results is out of
  // sight: say so, with a way to it.
  function seeProgress(title) {
    setTimeout(() => {
      const box = $('#jobs');
      if (!box || box.hidden) return;
      const r = box.getBoundingClientRect();
      if (r.top < window.innerHeight && r.bottom > 0) return;
      toast(`Downloading ${title}.`, { action: { label: 'See progress', fn: () => box.scrollIntoView({ behavior: 'smooth', block: 'start' }) } });
    }, 400);
  }
  async function startIntake() {
    const it = state.intake, d = it.data;
    if (!d) return;
    const opts = { url: it.lookupUrl || normaliseUrl(it.url), startChapter: 0, endChapter: 0, concurrency: speedWorkers[it.speed || state.settings.speed] || 4, skipImages: it.images === false, fromPasted: false, force: false, keepUp: keepUpFor(it) };
    if (it.scope === 'from') opts.fromPasted = true;
    if (it.scope === 'range') { opts.startChapter = parseInt(it.from, 10) || 1; opts.endChapter = parseInt(it.to, 10) || 0; if (opts.endChapter && opts.endChapter < opts.startChapter) { toast('The last chapter is before the first one.', { tone: 'bad' }); return; } }
    try {
      const r = await api('StartScrape', opts);
      const title = niceTitle(d.title);
      closeFound();
      reloadSoon();
      if (r && r.status === 'queued') toast(`${title} was added. Its download starts when there’s room.`);
      else if (r && r.status === 'running') toast(`${title} is already downloading.`);
      else seeProgress(title);
      loadActivity();
    } catch (e) { toast(e.message, { tone: 'bad' }); }
  }

  // ---------------------------------------------------------------- jobs
  function renderJobsEverywhere() {
    const lib = $('#jobs'); if (lib) renderJobs(lib);
    const nv = $('#novelJobs'); if (nv) renderJobs(nv, state.novelSlug);
    updateBadges();
  }
  let jobsRaf = 0;
  // Redraw on the next frame, or within 120 ms if frames are paused
  // (minimised window, background WebView).
  function scheduleJobs() {
    if (jobsRaf) return;
    const run = () => { if (!jobsRaf) return; cancelAnimationFrame(jobsRaf.f); clearTimeout(jobsRaf.t); jobsRaf = 0; renderJobsEverywhere(); };
    jobsRaf = { f: requestAnimationFrame(run), t: setTimeout(run, 120) };
  }

  const JOB_DOING = { open: 'Getting a chapter', check: 'Checking', download: 'Downloading', edits: 'Checking for edits' };
  const jobBtn = (todo, id, label, cls = '') => `<button type="button" class="btn btn--md ${cls}" data-act="job" data-do="${todo}" data-id="${id}">${label}</button>`;
  function jobHref(j) { return !j.slug ? '#/' : `#/${j.media === 'manga' ? 'manga' : 'novel'}/${encodeURIComponent(j.slug)}`; }
  function novelJobs(slug) { return state.jobs.jobs.filter((j) => j.media === 'novel' && j.slug === slug); }

  // onlySlug: just this novel's jobs, on its page.
  function renderJobs(box, onlySlug) {
    const jobs = onlySlug ? novelJobs(onlySlug) : state.jobs.jobs;
    // On its own page a clean finish is already visible in the chapter list.
    const finished = state.jobs.finished.filter((f) => !onlySlug || (f.media === 'novel' && f.slug === onlySlug && (f.kind === 'edits' || (f.data && (f.data.failed || f.data.nextLocked)))));
    const busy = (j) => j.state === 'running' || j.state === 'waiting';
    const checks = jobs.filter((j) => j.kind === 'check' && busy(j));
    const list = jobs.filter((j) => !checks.includes(j));
    const of = (st) => list.filter((j) => j.state === st);
    const running = of('running'), waiting = of('waiting'), paused = of('paused');
    box.hidden = !jobs.length && !finished.length;
    if (box.hidden) { box.innerHTML = ''; return; }
    let html = '';
    if (!onlySlug) {
      const active = jobs.some(busy);
      html += `<div class="jobs__head"><h2 class="section-h">${jobs.length ? 'Downloads' : 'Finished'}</h2><span class="spacer" style="margin-left:auto"></span>
        ${active && list.length > 1 ? jobBtn('pauseAll', 0, 'Pause all', 'btn--ghost') : ''}${paused.length > 1 ? jobBtn('resumeAll', 0, 'Resume all', 'btn--ghost') : ''}
        ${!jobs.length && finished.length ? jobBtn('clearAll', 0, 'Clear', 'btn--ghost') : ''}</div>`;
    }
    if (checks.length) {
      const one = checks.length === 1;
      html += `<div class="card job job--line" data-key="checks" aria-live="polite">${spinner(16)}<span>${one ? `Checking ${esc(niceTitle(checks[0].title))} for new chapters…` : `Checking ${plural(checks.length, 'book')} for new chapters…`}${one && checks[0].why === 'offline' ? ' Waiting for internet.' : ''}</span>
        <button type="button" class="btn btn--md" data-act="stop-checks" data-ids="${checks.map((j) => j.id).join(',')}">Stop</button></div>`;
    }
    html += of('needs').map(jobCard).join('') + running.map(jobCard).join('');
    html += (onlySlug || state.showQueue ? waiting : waiting.slice(0, 3)).map((j, i, all) => jobCard(j, i, all.length)).join('');
    if (!onlySlug && waiting.length > 3) html += `<button type="button" class="btn btn--link" data-act="toggle-queue" data-key="more" aria-expanded="${!!state.showQueue}">${state.showQueue ? 'Show fewer' : `Show ${waiting.length - 3} more waiting`}</button>`;
    html += paused.map(jobCard).join('') + of('problem').map(jobCard).join('');
    html += (onlySlug ? finished : finished.slice(0, 3)).map(finishedCard).join('');
    morph(box, html);
    settleJobs(box);
  }
  const pillOf = (tone, text, spin) => `<span class="pill${tone ? ` pill--${tone}` : ''}">${spin ? spinner(12, 'currentColor') : '<span class="dot"></span>'} ${text}</span>`;
  function jobCard(j, i, waitingCount) {
    const pct = j.total ? Math.max(0, Math.min(100, Math.round((j.done / j.total) * 100))) : 0;
    const p = j.progress || {};
    const crawl = p.eta === 'following links…';
    const count = crawl ? `${plural(j.done, 'chapter')} so far` : j.total ? `${num(j.done)} of ${plural(j.total, j.kind === 'edits' ? 'saved chapter' : 'chapter')}` : '';
    const bar = (cls) => `<div class="bar ${cls}" data-k="job-${j.id}"><i style="--p:${pct / 100}"></i></div>`;
    const line = (b, t) => `<div class="job__line job__line--live"><b>${b}</b>${t ? `<span>${t}</span>` : ''}</div>`;
    const cancel = jobBtn('cancel', j.id, 'Cancel');
    const pause = jobBtn('pause', j.id, `${icon('pause', 14)} Pause`);
    const what = { check: 'Check for new chapters', edits: 'Check for edits', open: 'Chapter to read' }[j.kind] || 'Download';
    const card = (pill, mid, foot) => `<div class="card job" data-key="j-${j.id}" aria-live="polite">${jobHead(j, pill)}${mid}<div class="job__foot"><span class="spacer"></span>${foot}</div></div>`;
    if (j.state === 'needs') {
      const site = hostOf(j.checkUrl) || 'The site';
      return card(pillOf('amber', 'Needs you'), `<div class="note note--amber">${icon('shield', 16)}<span><strong>${esc(site)} wants to check you’re human.</strong> Complete the check, and this continues automatically. It waits for as long as you need.</span></div>`,
        `${cancel}<button type="button" class="btn btn--primary btn--md" data-act="verify" data-url="${esc(j.checkUrl)}">Verify</button>`);
    }
    if (j.state === 'problem') {
      return card(pillOf('red', 'Problem'), `<div class="note note--red">${icon('alert', 16)}<span>${esc(what)}: ${esc(explainJobError(j.error, j.url))}${j.kind === 'download' ? ' What’s saved so far is kept.' : ''}</span></div>`,
        `${cancel}${jobBtn('resume', j.id, 'Try again', 'btn--primary')}`);
    }
    if (j.state === 'paused') {
      const why = { storage: 'Storage is full. Free up some space, then resume.', limit: 'Android paused it for today. It continues when you next open the app.', restored: 'It came from your backup.' }[j.why] || 'Everything saved so far is kept.';
      return card(pillOf('', 'Paused'), line(`${esc(what)} paused`, esc(why)), `${cancel}${jobBtn('resume', j.id, 'Resume', 'btn--primary')}`);
    }
    if (j.why === 'wifi') return card(pillOf('', 'Waiting for Wi-Fi'), `${bar('bar--still')}${line(count || esc(what), '“Only on Wi-Fi” is on')}`, `<button type="button" class="btn btn--ghost btn--md" data-act="wifi-setting">Change in Settings</button>${pause}${jobBtn('mobile', j.id, 'Use mobile data once')}`);
    if (j.state === 'waiting') {
      const order = i != null && waitingCount > 1 ? `${jobBtn('up', j.id, 'Earlier', 'btn--ghost')}${jobBtn('down', j.id, 'Later', 'btn--ghost')}` : '';
      return card(pillOf('', j.why === 'offline' ? 'Waiting for internet' : 'Waiting'), line(esc(what), j.why === 'offline' ? 'It continues when you’re back online' : 'Starts when there’s room'), `${order}${cancel}`);
    }
    // Running.
    const speed = j.kind === 'download' && p.speed ? p.speed.replace('ch/s', 'chapters/s') : '';
    const left = crawl ? '' : eta(p.eta);
    const found = j.kind === 'edits' ? `${plural(p.scraped || 0, 'edit')} found` : speed;
    const now = j.message ? trimMsg(j.message) : p.chapterNum ? (/\d/.test(p.chapterTitle || '') ? p.chapterTitle : `Chapter ${num(p.chapterNum)}${p.chapterTitle ? ': ' + p.chapterTitle : ''}`) : 'Starting…';
    const log = state.showLog ? `<pre class="log" aria-label="Details">${esc(state.log.slice(-200).join('\n') || 'Nothing yet.')}</pre>` : '';
    return card(pillOf('rust', JOB_DOING[j.kind] || 'Working', true),
      `${j.total && !crawl ? bar('') : '<div class="bar bar--ind"><i></i></div>'}${line(count || esc(what), [found, left ? left + ' left' : ''].filter(Boolean).join(' · '))}
        <div class="job__line job__line--now"><span>${esc(now)}</span>${j.failed ? `<span style="color:var(--bad)">${num(j.failed)} failed</span>` : ''}</div>${log}`,
      `<button type="button" class="btn btn--ghost btn--md" data-act="toggle-log" aria-expanded="${state.showLog}">${state.showLog ? 'Hide details' : 'Details'}</button>${cancel}${pause}`);
  }
  // "88", "3, 5 and 9", "7 chapters"
  function chapterNames(ns) { return ns.length === 1 ? `Chapter ${num(ns[0])}` : ns.length < 5 ? `Chapters ${listAnd(ns.map(num))}` : plural(ns.length, 'chapter'); }
  function finishedCard(f) {
    const d = f.data || {};
    const clear = `<button type="button" class="icon-btn icon-btn--sm" data-act="job" data-do="clear" data-id="${f.id}" aria-label="Clear ${esc(niceTitle(f.title))}">${icon('x', 15)}</button>`;
    const notes = [];
    let text;
    if (f.kind === 'edits') {
      const edited = d.edited || [], kept = d.kept || [], unread = d.unread || [];
      text = edited.length ? `${chapterNames(edited)} ${edited.length === 1 ? 'was' : 'were'} edited` : `No edits in ${plural(d.checked || 0, 'chapter')}`;
      if (kept.length) notes.push(`Kept your copy of ${chapterNames(kept).replace(/^C/, 'c')} because the site’s version looks incomplete.`);
      if (unread.length) notes.push(`${chapterNames(unread)} couldn’t be read on the site. Your ${unread.length === 1 ? 'copy is' : 'copies are'} kept.`);
    } else {
      text = d.found && d.saved ? `${plural(d.saved, 'new chapter')} saved` : `${plural(d.saved || 0, 'chapter')} saved`;
      if (d.failed) notes.push(`${plural(d.failed, 'chapter')} didn’t download.`);
      if (d.nextLocked) notes.push('The next chapter is paid on the site.');
    }
    const retry = d.failed ? (f.media === 'manga'
      ? `<button type="button" class="btn btn--md" data-act="retry-manga" data-slug="${esc(f.slug)}">Retry ${num(d.failed)}</button>`
      : `<button type="button" class="btn btn--md" data-act="retry" data-slug="${esc(f.slug)}">Retry ${num(d.failed)}</button>`) : '';
    const n = f.media === 'manga' ? null : novelBySlug(f.slug);
    return `<div class="card job job--done" data-key="f-${f.id}"><div class="job__head"><div class="job__thumb">${coverHTML((n && n.cover) || f.cover || '', f.title, n && n.author, true)}</div>
      <div class="job__name"><b>${esc(niceTitle(f.title))}</b><span>${d.failed ? icon('alert', 12, 2.4) : icon('check', 12, 2.5)} ${esc(text)} · ${esc(ago(f.at) || 'just now')}</span></div>
      ${retry}<a class="btn btn--md" href="${jobHref(f)}">Open</a>${clear}</div>${notes.length ? `<div class="note">${icon('info', 16)}<span>${esc(notes.join(' '))}</span></div>` : ''}</div>`;
  }
  // Cards are patched in place on every event, so the entrance plays only
  // the first time a card appears and the bar slides with its transition.
  const seenCards = new WeakMap();
  function settleJobs(box) {
    let seen = seenCards.get(box);
    if (!seen) { seen = new Set(); seenCards.set(box, seen); }
    $$('.job[data-key]', box).forEach((el) => {
      if (!seen.has(el.dataset.key)) { seen.add(el.dataset.key); el.classList.add('job--enter'); }
    });
  }

  function jobHead(item, pill) {
    const n = item.media === 'manga' ? null : novelBySlug(item.slug);
    const cover = (n && n.cover) || item.cover || '';
    const site = n ? n.site : item.media === 'manga' ? 'Manga' : hostOf(item.url);
    return `<div class="job__head"><div class="job__thumb">${coverHTML(cover, item.title, n && n.author, true)}</div>
      <div class="job__name"><b>${item.slug ? `<a href="${jobHref(item)}">${esc(niceTitle(item.title))}</a>` : esc(niceTitle(item.title) || 'Novel')}</b><span>${esc(site || '')}</span></div>${pill}</div>`;
  }
  function cap(m) { m = String(m || ''); return m.charAt(0).toUpperCase() + m.slice(1); }
  // Turn engine errors into something a reader can act on. Raw links are
  // shortened so they never dominate the card.
  function explainJobError(msg, url) {
    const m = String(msg || '');
    const site = hostOf(url) || (m.match(/https?:\/\/([^/\s)]+)/) || [])[1] || 'the site';
    if (/no chapter text found/i.test(m)) {
      const ch = (m.match(/chapter (\d+)/i) || [])[1];
      return `Couldn’t find the text of ${ch ? 'chapter ' + num(+ch) : 'a chapter'} on ${site.replace(/^www\./, '')}. If it showed a “Verify you are human” check, finish it in the site window, then press Try again.`;
    }
    if (/browser fetch failed|failed to fetch/i.test(m)) return `${site.replace(/^www\./, '')} didn’t answer from inside the site window. Check your connection, then try again.`;
    if (/verify you are human|check wasn't completed|challenge/i.test(m)) return `The “Verify you are human” check wasn’t finished in time. Press Try again and tick it in the site window.`;
    if (/deadline exceeded|timeout|timed out/i.test(m)) return `${site.replace(/^www\./, '')} took too long to answer. It may be busy; try again in a minute.`;
    if (/no such host|dial tcp|connection refused|network is unreachable/i.test(m)) return `Couldn’t reach ${site.replace(/^www\./, '')}. Check your internet connection, then try again.`;
    return cap(m.replace(/https?:\/\/\S{60,}/g, (u) => u.slice(0, 48) + '…'));
  }
  function trimMsg(m) { m = String(m || ''); return m.length > 140 ? m.slice(0, 137) + '…' : m; }

  // ---------------------------------------------------------------- shelf
  function badgeFor(n) {
    // One status, the most pressing first.
    const js = novelJobs(n.slug);
    const has = (f) => js.find(f);
    if (has((j) => j.state === 'needs')) return `<span class="book__badge book__badge--amber"><span class="dot" style="background:#8A5A00"></span>Needs you</span>`;
    if (has((j) => j.state === 'problem')) return `<span class="book__badge book__badge--red">${icon('alert', 12, 2.4)} Problem</span>`;
    const run = has((j) => j.state === 'running');
    if (run && !n.failedCount) return run.kind === 'download' && run.total ? `<span class="book__badge"><span class="dot"></span>Downloading ${Math.round((run.done / run.total) * 100)}%</span>` : `<span class="book__badge">${spinner(11, '#E0794F')} ${run.kind === 'download' || run.kind === 'open' ? 'Downloading' : 'Checking'}</span>`;
    const idle = !n.failedCount && has((j) => j.state === 'waiting' || j.state === 'paused');
    if (idle) return `<span class="book__badge"><span class="dot" style="background:#B5AC9E"></span>${idle.state === 'paused' ? 'Paused' : 'Waiting'}</span>`;
    if (n.failedCount) return `<span class="book__badge book__badge--red">${icon('alert', 12, 2.4)} ${num(n.failedCount)} failed</span>`;
    if (isFresh(n)) return `<span class="book__badge book__badge--green"><span class="dot" style="background:#2F6B3F"></span>${plural(n.newCount, 'new chapter')}</span>`;
    return '';
  }
  function updateBadges() {
    $$('.book[data-slug]').forEach((el) => {
      const n = novelBySlug(el.dataset.slug);
      if (!n) return;
      const html = badgeFor(n);
      const slot = $('.book__badge-slot', el);
      if (slot && slot.dataset.h !== html) { morph(slot, html); slot.dataset.h = html; }
    });
  }
  // Everything the shelf shows for the current kind tab: novels, manga
  // series (shaped like novels by manga.js, with _manga set), or both.
  function shelfItems() {
    const kind = MG() ? state.kind : 'novel';
    let list = kind === 'manga' ? [] : state.novels.slice();
    if (kind !== 'novel' && MG()) list = list.concat(window.Manga.items());
    return list;
  }
  function filteredBooks() {
    const q = state.query.trim().toLowerCase();
    let list = shelfItems();
    const f = state.filter;
    list = list.filter((n) => {
      const r = readInfo(n);
      if (f === 'reading' && !r.reading) return false;
      if (f === 'new' && r.started) return false;
      if (f === 'finished' && !r.finished) return false;
      if (f === 'attention' && !n.failedCount) return false;
      if (f === 'fresh' && !isFresh(n)) return false;
      if (state.status !== 'any' && bookStatus(n) !== state.status) return false;
      if (q && !(`${n.title} ${n.author} ${n.site}`.toLowerCase().includes(q))) return false;
      return true;
    });
    const t = (x) => (x ? new Date(x).getTime() || 0 : 0);
    const sorts = {
      read: (a, b) => (t(b.lastReadAt) || t(b.updatedAt) / 1e3) - (t(a.lastReadAt) || t(a.updatedAt) / 1e3),
      added: (a, b) => t(b.addedAt) - t(a.addedAt),
      title: (a, b) => niceTitle(a.title).localeCompare(niceTitle(b.title), undefined, { numeric: true, sensitivity: 'base' }),
      chapters: (a, b) => (b.totalChapters || 0) - (a.totalChapters || 0),
    };
    list.sort(sorts[state.sort] || sorts.read);
    return list;
  }
  function bookCard(n, i) {
    if (n._manga) return window.Manga.card(n, i);
    const r = readInfo(n);
    const href = `#/novel/${encodeURIComponent(n.slug)}`;
    const title = niceTitle(n.title);
    let meta;
    if (r.finished) meta = `Finished · ${num(r.total)} ch.`;
    else if (r.started) meta = `Ch. ${num(r.last)} of ${num(r.total)}`;
    else meta = n.totalChapters ? `${plural(n.totalChapters, 'chapter')} · not started` : 'Not started';
    // Status gets its own line, and only when it tells you something:
    // most web novels are ongoing, and a finished read says it already.
    const bs = bookStatus(n);
    const st = !r.finished && (bs === 'completed' || bs === 'hiatus') ? STATUS_LABEL[bs] : '';
    const cont = r.started && !r.finished ? `/library/${encodeURIComponent(n.slug)}/${r.last}` : `/library/${encodeURIComponent(n.slug)}/`;
    const contLabel = r.started && !r.finished ? `Continue · Ch. ${num(r.last)}` : r.finished ? 'Read again' : 'Start reading';
    const badge = badgeFor(n);
    return `<article class="book" data-slug="${esc(n.slug)}" data-key="b-${esc(n.slug)}">
      <div class="book__art">
        <a class="book__cover" href="${href}" aria-label="Open ${esc(title)}">${coverHTML(n.cover, n.title, n.author, false, i < 12)}<span class="book__badge-slot" data-h="${esc(badge)}">${badge}</span></a>
        <div class="book__hover" aria-hidden="true"><a href="${cont}" tabindex="-1">${icon('book', 14)} ${contLabel}</a></div>
        <button type="button" class="book__more" data-act="book-menu" data-slug="${esc(n.slug)}" aria-label="More actions for ${esc(title)}" aria-haspopup="menu" aria-expanded="false">${icon('more', 16, 2.4)}</button>
      </div>
      <div class="book__info"><a class="book__title" href="${href}">${esc(title)}</a><span class="book__author">${esc(n.author || n.site || '')}</span></div>
      <div class="book__progress"><div class="bar bar--thin${r.started ? '' : ' bar--none'}" aria-hidden="true"><i style="--p:${(r.pct) / 100}"></i></div><span class="book__meta">${esc(meta)}</span>${st ? `<span class="book__meta">${esc(st)}</span>` : ''}</div>
    </article>`;
  }
  // Cover-shaped placeholders while the library loads (no blank flash).
  function shelfSkeleton() {
    const one = '<div class="book sk-book" aria-hidden="true"><div class="sk-cover"></div><div class="sk-line" style="width:85%"></div><div class="sk-line" style="width:55%"></div></div>';
    return `<div class="lib-head"><div class="titles"><h2 id="libH">Library</h2><p>Loading your library…</p></div></div><div class="grid" aria-busy="true">${one.repeat(6)}</div>`;
  }
  function renderShelf() {
    const box = $('#shelf');
    if (!box) return;
    if (!state.loaded) { morph(box, shelfSkeleton()); return; }
    const mangaAll = MG() ? window.Manga.items() : [];
    const all = shelfItems();
    if (!state.novels.length && !mangaAll.length) {
      morph(box, `<div class="empty">
        <div class="shelf-art" aria-hidden="true"><i style="width:22px;height:78px;background:#23344F"></i><i style="width:26px;height:92px;background:#6E2A2A"></i><i style="width:18px;height:70px;background:#2F4A3A"></i><i style="width:24px;height:84px;background:#7A5518;position:relative"><i style="position:absolute;left:7px;top:0;width:10px;height:30px;background:#A8431F;border-radius:0"></i></i></div>
        <h3 id="libH">Your shelf is empty</h3>
        <p>${MG() ? 'Paste a link to a novel, manga, manhwa or manhua, or to any chapter you’re reading.' : 'Paste a link to a novel, or to any chapter you’re reading.'} It’s saved to this device and opens without internet.</p>
        <button type="button" class="btn btn--primary" data-act="focus-url">Paste a link</button></div>`);
      return;
    }
    const counts = { all: all.length, fresh: 0, reading: 0, new: 0, finished: 0, attention: 0 };
    let hasStatus = false;
    let bytes = 0;
    all.forEach((n) => { const r = readInfo(n); if (r.reading) counts.reading++; if (!r.started) counts.new++; if (r.finished) counts.finished++; if (n.failedCount) counts.attention++; if (isFresh(n)) counts.fresh++; if (bookStatus(n)) hasStatus = true; bytes += n.sizeBytes || 0; });
    const chips = [['all', 'All'], ['fresh', 'New chapters'], ['reading', 'Reading'], ['new', 'Not started'], ['finished', 'Finished'], ['attention', 'Needs attention']]
      .filter(([k]) => k === 'all' || counts[k] > 0 || state.filter === k)
      .map(([k, l]) => `<button type="button" class="chip" data-filter="${k}" aria-pressed="${state.filter === k}">${k === 'attention' ? '<span class="dot"></span>' : k === 'fresh' ? '<span class="dot dot--ok"></span>' : ''}${l}${k === 'all' ? '' : ` <span class="n">${counts[k]}</span>`}</button>`).join('');
    const list = filteredBooks();
    const kindWord = !MG() || state.kind === 'novel' ? 'novels' : state.kind === 'manga' ? 'manga' : 'series';
    const emptyKind = !all.length && MG() && state.kind !== 'all';
    const grid = list.length ? `<div class="grid">${list.map((n, i) => bookCard(n, i)).join('')}</div>`
      : emptyKind ? `<div class="empty" style="padding:32px"><h3 style="font-size:22px">No ${state.kind === 'manga' ? 'manga' : 'novels'} yet</h3><p>Paste a ${state.kind === 'manga' ? 'manga, manhwa or manhua' : 'novel'} link above to add one.</p><a class="btn" href="#/sites">See supported sites</a></div>`
      : `<div class="empty" style="padding:32px"><h3 style="font-size:22px">No ${kindWord} match</h3><p>${state.query ? `Nothing in your library matches “${esc(state.query)}”.` : 'Nothing in this view yet.'}</p><button type="button" class="btn" data-act="clear-filters">Show all ${kindWord}</button></div>`;
    const novelN = state.novels.length, mangaN = mangaAll.length;
    const summary = MG() ? `${plural(novelN, 'novel')} · ${plural(mangaN, 'manga series', 'manga series')}` : plural(novelN, 'novel');
    const totalBytes = MG() ? state.novels.concat(mangaAll).reduce((a, n) => a + (n.sizeBytes || 0), 0) : bytes;
    const kindSeg = MG() ? `<div class="seg kind-seg" role="group" aria-label="Show">${[['all', 'All', novelN + mangaN], ['novel', 'Novels', novelN], ['manga', 'Manga', mangaN]].map(([k, l, c]) => `<button type="button" data-kind="${k}" aria-pressed="${state.kind === k}">${l} <span class="n">${c}</span></button>`).join('')}</div>` : '';
    morph(box, `<div class="lib-head">
        <div class="titles"><h2 id="libH">Library</h2><p>${summary} · ${mb(totalBytes)} on this device</p></div>${kindSeg}
        <button type="button" class="btn btn--md" data-act="catch-up" aria-label="Get new chapters" title="Check every ongoing series and download only the chapters that came out since last time">${icon('refresh', 15)}<span class="wide"> Get new chapters</span></button>
        <div class="lib-head__sel">${hasStatus ? `<label>Status <select class="select" id="statusSel">${[['any', 'Any'], ['ongoing', 'Ongoing'], ['completed', 'Completed'], ['hiatus', 'On hiatus']].map(([v, l]) => `<option value="${v}" ${state.status === v ? 'selected' : ''}>${l}</option>`).join('')}</select></label>` : ''}
        <label>Sort <select class="select" id="sortSel">${[['read', 'Last read'], ['added', 'Recently added'], ['title', 'Title'], ['chapters', 'Most chapters']].map(([v, l]) => `<option value="${v}" ${state.sort === v ? 'selected' : ''}>${l}</option>`).join('')}</select></label></div>
      </div>
      <div id="listenStrip">${listenStrip()}</div>
      <div class="chips" role="group" aria-label="Filter library">${chips}</div>${grid}`);
  }

  // "Continue listening": the book last listened to. On Android, while the
  // app is reading a chapter aloud (in its media service), it's a small
  // player instead, kept current by the player's state pushes.
  function listenStrip() {
    if (!state.canListen) return '';
    const ns = state.nowListening;
    if (ns && ns.active) {
      const n = novelBySlug(ns.slug);
      const title = n ? niceTitle(n.title) : ns.book || '';
      const pct = ns.total ? Math.min(1, ns.ms / ns.total) : 0;
      const on = !!ns.want;
      return `<div class="listen-strip" role="region" aria-label="Now listening">
        <a class="listen-strip__cover" href="/library/${encodeURIComponent(ns.slug)}/${ns.ch}" aria-hidden="true" tabindex="-1">${n ? coverHTML(n.cover, n.title, n.author, true) : ''}</a>
        <span class="listen-strip__txt"><b>${esc(title)}</b><span>Ch. ${num(ns.ch)} · ${esc(ns.title || '')}</span>
          <span class="bar bar--thin" aria-hidden="true"><i style="--p:${pct}"></i></span></span>
        <button type="button" class="btn btn--md listen-strip__play" data-act="ls-toggle" aria-label="${on ? 'Pause' : 'Play'}">${icon(on ? 'pause' : 'play', 16)}</button>
        <a class="btn btn--md" href="/library/${encodeURIComponent(ns.slug)}/${ns.ch}">Open</a>
      </div>`;
    }
    const t = (x) => (x ? new Date(x).getTime() || 0 : 0);
    const n = state.novels.filter((x) => t(x.listenedAt) > 0 && x.lastRead)
      .sort((a, b) => t(b.listenedAt) - t(a.listenedAt))[0];
    if (!n || Date.now() - t(n.listenedAt) > 30 * 86400 * 1000 || store.get('na-ls-hide') === n.listenedAt) return '';
    return `<div class="listen-strip" role="region" aria-label="Continue listening">
      <a class="listen-strip__cover" href="#/novel/${encodeURIComponent(n.slug)}" aria-hidden="true" tabindex="-1">${coverHTML(n.cover, n.title, n.author, true)}</a>
      <span class="listen-strip__txt"><b>${esc(niceTitle(n.title))}</b><span>Continue listening · Ch. ${num(n.lastRead)}</span></span>
      <a class="btn btn--primary btn--md" href="/library/${encodeURIComponent(n.slug)}/${n.lastRead}?listen=1">${icon('headphones', 15)} Listen</a>
      <button type="button" class="btn btn--ghost btn--md listen-strip__x" data-act="ls-hide" data-at="${esc(n.listenedAt)}" aria-label="Hide">${icon('x', 15)}</button>
    </div>`;
  }
  function paintListenStrip() {
    const box = $('#listenStrip');
    if (!box) return;
    const h = listenStrip();
    if (box.innerHTML !== h) box.innerHTML = h;
  }
  if (window.NovelBridge && typeof window.NovelBridge.listenState === 'function') {
    try { state.nowListening = JSON.parse(window.NovelBridge.listenState()); } catch (e) { state.nowListening = null; }
    window.__inkListen = (st) => {
      const was = state.nowListening;
      state.nowListening = st;
      // Pushes come twice a second while playing: repaint only what changed.
      if (!was || !st || was.active !== st.active || was.want !== st.want || was.ch !== st.ch || Math.abs((was.ms || 0) - (st.ms || 0)) > 4000) paintListenStrip();
    };
  }
  document.addEventListener('change', (e) => {
    const t = e.target;
    if (t.id === 'sortSel') { state.sort = t.value; store.set('na-sort', t.value); renderShelf(); }
    if (t.id === 'statusSel') { state.status = t.value; renderShelf(); }
    if (t.hasAttribute('data-toc-page')) gotoTocPage(+t.value);
  });
  document.addEventListener('click', (e) => {
    const f = e.target.closest('[data-filter]');
    if (f) { state.filter = f.dataset.filter; store.set('na-filter', state.filter); renderShelf(); }
    const kb = e.target.closest('[data-kind]');
    if (kb) { state.kind = kb.dataset.kind; store.set('na-kind', state.kind); renderShelf(); }
    const c = e.target.closest('[data-toc]');
    if (c) { state.tocFilter = c.dataset.toc; state.tocPage = null; $$('[data-toc]').forEach((x) => x.setAttribute('aria-pressed', x === c)); paintToc(); }
  });
  document.addEventListener('input', (e) => { if (e.target.id === 'tocQ') { state.tocQuery = e.target.value; state.tocPage = null; paintToc(); } });

  function bookMenu(anchor, slug) {
    const n = novelBySlug(slug);
    if (!n) return;
    const items = [
      { label: 'Open novel page', fn: () => { location.hash = `#/novel/${encodeURIComponent(slug)}`; } },
      { label: 'Check for new', fn: () => updateNovel(slug) },
      { label: 'Export EPUB', fn: () => exportEpub(slug) },
    ];
    if (state.canListen && n.cleanCount) {
      items.splice(1, 0, { label: 'Listen', fn: () => { location.href = `/library/${encodeURIComponent(slug)}/${n.lastRead || ''}?listen=1`; } });
    }
    if (n.url) items.push({ label: 'Open original page', fn: () => openExternal(n.url) });
    items.push('sep', { label: 'Remove…', danger: true, fn: () => removeNovel(slug) });
    openMenu(anchor, items);
  }

  // ---------------------------------------------------------------- actions
  async function updateNovel(slug) {
    try { await api('UpdateNovel', slug); } catch (e) { toast(e.message, { tone: 'bad' }); }
  }
  // What a check of one novel found, in one message.
  function checkedMessage(d) {
    const title = niceTitle(d.title);
    const open = { label: 'Open', fn: () => { location.hash = `#/novel/${encodeURIComponent(d.slug)}`; } };
    if (d.error) return toast(`${title}: ${d.error} Your saved chapters are fine.`, { tone: 'bad', timeout: 10000, action: { label: 'Try again', fn: () => updateNovel(d.slug) } });
    const fresh = d.new || [];
    const free = fresh.length - (d.newLocked || 0);
    const parts = [];
    if (free > 0) parts.push(`${plural(free, 'new chapter')}${free > 1 ? ` (${num(fresh[0])}–${num(fresh[fresh.length - 1])})` : ` (${num(fresh[0])})`}`);
    if (d.newLocked) parts.push(`${plural(d.newLocked, 'new chapter')} paid on ${d.site}`);
    if (d.freed) parts.push(`${plural(d.freed, 'chapter')} ${d.freed === 1 ? 'is' : 'are'} now free`);
    if (d.more) parts.push(d.locked ? `the next chapter is paid on ${d.site}` : 'more chapters are available');
    if (!parts.length) return toast(`${title} is up to date.`);
    const want = !d.keepUp && (free > 0 || d.freed || (d.more && !d.locked));
    return toast(`${title}: ${parts.join(', ')}.`, { tone: 'ok', timeout: 10000, action: want ? { label: 'Download', fn: () => downloadFound(d) } : open });
  }
  // The chapters a check found, for a novel that isn't kept up to date.
  function downloadFound(d) {
    const fresh = d.new || [];
    const pick = fresh.length ? { from: fresh[0], to: d.more ? 0 : fresh[fresh.length - 1] } : d.more ? { next: 10000, from: lastNumber(d.slug) + 1 } : {};
    api('DownloadChapters', d.slug, pick).catch((e) => toast(e.message, { tone: 'bad' }));
  }
  function lastNumber(slug) { const n = novelBySlug(slug); return (n && n.totalChapters) || 0; }
  // Only the chapters that aren't saved; no pass over the whole novel.
  async function translateNovel(slug) {
    try {
      const r = await api('TranslateNovel', slug);
      const n = novelBySlug(slug);
      const t = (r && r.translation) || {};
      const name = n ? niceTitle(n.title) : 'This novel';
      if (t.state === 'paused') toast(`${name} is next. Google Translate asked for a break; it starts by itself around ${clock(t.resume)}.`);
      else if (t.state === 'daily') toast(`${name} is next. Today’s ${num(t.daily)} chapters are done; it carries on tomorrow.`);
      else toast(`${name} is translating now, about ${num(t.perMin || 3)} chapters a minute.`);
      loadNovel(slug, true);
    } catch (e) { toast(e.message, { tone: 'bad' }); }
  }
  async function retryMissing(slug) {
    try {
      const r = await api('RetryMissing', slug);
      const n = novelBySlug(slug);
      if (r && r.status === 'queued') toast(`${n ? niceTitle(n.title) : 'Retry'} is queued.`);
      else if (r && r.status === 'running') toast(`${n ? niceTitle(n.title) : 'It'} is already downloading.`);
      loadActivity();
    } catch (e) { toast(e.message, { tone: 'bad' }); }
  }
  // "Check all": every book that isn't completed is checked, and one
  // message says what was found.
  const batch = { on: false, done: 0, books: 0, chapters: 0, failed: [] };
  async function catchUp() {
    const mangaN = MG() ? await window.Manga.checkAll(false) : 0;
    try {
      const r = await api('CatchUp');
      const n = ((r && r.queued) || 0) + mangaN;
      if (!n) { toast('There’s nothing to check. Completed books are left alone; you can check one from its page.'); return; }
      Object.assign(batch, { on: true, done: 0, books: 0, chapters: 0, failed: [] });
      toast(`Checking ${plural(n, 'book')} for new chapters.`);
    } catch (e) { toast(e.message, { tone: 'bad' }); }
  }
  // Each check that ends, novel or manga. Returns true when it belongs to
  // "Check all", or was made by itself when the app opened.
  function batchChecked(d) {
    if (!batch.on) return !!d.auto;
    batch.done += 1;
    const n = (d.new || []).length + (d.freed || 0) + (d.more && !d.locked && !(d.new || []).length ? 1 : 0);
    if (n) { batch.books += 1; batch.chapters += n; }
    if (d.error) batch.failed.push(`${niceTitle(d.title)}: ${d.error}`);
    return true;
  }
  function batchDone() {
    if (!batch.on || !batch.done || state.jobs.jobs.some((j) => j.kind === 'check' && (j.state === 'running' || j.state === 'waiting'))) return;
    batch.on = false;
    const { books, chapters, failed } = batch;
    const see = failed.length ? [{ label: `See ${plural(failed.length, 'problem')}`, fn: () => confirmDialog({ title: `${plural(failed.length, 'book')} couldn’t be checked`, body: failed.map(esc).join('<br>'), ok: 'Check all again', cancel: 'Close' }).then((yes) => { if (yes) catchUp(); }) }] : [];
    if (chapters) {
      const msg = `${plural(chapters, 'new chapter')} in ${plural(books, 'book')}`;
      notify(msg, 'Open InkShelfs to see them.');
      chime();
      toast(msg, { tone: 'ok', timeout: 12000, actions: see.concat({ label: 'Show them', fn: () => { state.filter = 'fresh'; store.set('na-filter', 'fresh'); if (route().name !== 'library') location.hash = '#/'; else renderShelf(); } }) });
    } else {
      toast(failed.length ? `No new chapters. ${plural(failed.length, 'book')} couldn’t be checked.` : 'You’re up to date.', { tone: failed.length ? 'warn' : '', timeout: failed.length ? 12000 : 4500, actions: see });
    }
  }
  let exporting = false;
  // Returns true once the file is saved.
  async function exportEpub(slug) {
    if (exporting) return false;
    exporting = true;
    const n = novelBySlug(slug) || (state.novel && state.novel.slug === slug ? state.novel : null);
    const close = toast(`Building the EPUB${n ? ' for ' + niceTitle(n.title) : ''}…`, { timeout: 0 });
    try {
      const r = await api('ExportEPUB', slug);
      close();
      if (!r) return false; // dialog cancelled
      if (r.uri) savedFileToast(`Saved ${r.fileName} · ${r.sizeMb}${r.path ? ' · ' + r.path : ''}`, r);
      else toast(`Saved ${r.fileName} · ${r.sizeMb}`, { tone: 'ok', action: { label: 'Show in folder', fn: () => api('ShowFileInFolder', r.path).catch(() => {}) } });
      return true;
    } catch (e) { close(); toast(`Couldn’t save the EPUB: ${e.message}`, { tone: 'bad' }); return false; }
    finally { exporting = false; }
  }
  async function removeNovel(slug) {
    const n = novelBySlug(slug) || state.novel;
    if (!n) return;
    const res = await confirmDialog({
      title: `Remove ${niceTitle(n.title)}?`,
      body: `Deletes ${plural(n.cleanCount || 0, 'saved chapter')} and their images (${esc(n.sizeMb || mb(n.sizeBytes))}) from this device. Your reading place is lost too. This can’t be undone.${novelJobs(slug).length ? ' Its download stops.' : ''}`,
      ok: 'Remove novel', cancel: 'Keep it', danger: true,
      cover: coverHTML(n.cover, n.title, n.author, true),
      extra: `<label style="display:flex;align-items:center;gap:10px;font-size:14px"><input type="checkbox" class="check" name="epub"> Export an EPUB copy first</label>`,
    });
    if (!res) return;
    if (res.epub && !(await exportEpub(slug))) {
      toast(`${niceTitle(n.title)} wasn’t removed, because its EPUB wasn’t saved.`, { tone: 'warn', timeout: 8000 });
      return;
    }
    try {
      await api('DeleteNovel', slug);
      toast(`Removed ${niceTitle(n.title)}.`);
      if (route().name === 'novel') location.hash = '#/';
      loadLibrary();
    } catch (e) { toast(e.message, { tone: 'bad' }); }
  }
  async function redownload(slug) {
    const n = novelBySlug(slug) || state.novel;
    const ok = await confirmDialog({ title: 'Download everything again?', body: `Every chapter of ${esc(n ? niceTitle(n.title) : 'this novel')} is downloaded fresh. Each saved copy stays until its new one is saved, or for good if the site’s version looks incomplete. It can take a while.`, ok: 'Download again' });
    if (!ok) return;
    try { await api('RedownloadNovel', slug); loadActivity(); } catch (e) { toast(e.message, { tone: 'bad' }); }
  }
  function openExternal(url) { api('OpenExternalURL', url).catch(() => { window.open(url, '_blank'); }); }
  async function openSiteWindow(url) {
    try { await api('OpenSiteBrowser', url || ''); } catch (e) { toast(e.message, { tone: 'bad' }); }
  }

  // ================================================================ NOVEL PAGE
  function renderNovelPage(main, slug) {
    if (state.novelSlug !== slug) { state.novel = null; state.novelSlug = slug; state.tocFilter = 'all'; state.tocQuery = ''; state.synopsisOpen = false; state.tocPage = null; }
    if (!state.novel) { try { const c = JSON.parse(sessionStorage.getItem('na-novel') || 'null'); if (c && c.slug === slug) state.novel = c; } catch (e) {} }
    // A kept page for this novel stays on screen while it refreshes.
    const keptPage = $('#novelPage', main);
    if (!(keptPage && keptPage.dataset.slug === slug && state.novel)) {
      main.innerHTML = `<div class="wrap stack" style="gap:28px" id="novelPage" data-slug="${esc(slug)}"><a class="back" href="#/">${icon('back', 16)} Library</a><div class="hint">Loading…</div></div>`;
    }
    if (state.novel) paintNovel();
    loadNovel(slug, !!keptPage);
  }
  async function loadNovel(slug, quiet) {
    try {
      const d = await api('GetNovel', slug);
      if (route().name !== 'novel' || route().slug !== slug) return;
      state.novel = d;
      try { sessionStorage.setItem('na-novel', JSON.stringify(d)); } catch (e) {}
      paintNovel();
    } catch (e) {
      if (quiet) return;
      const p = $('#novelPage');
      if (p) p.innerHTML = `<a class="back" href="#/">${icon('back', 16)} Library</a><div class="empty"><h3>This novel isn’t in your library</h3><p>${esc(e.message)}</p><a class="btn" href="#/">Back to library</a></div>`;
    }
  }
  // Chapters that were never asked for (or were deleted), with saved ones
  // on both sides.
  function gapsOf(d) {
    const ch = d.chapters || [];
    const ok = ch.map((c) => c.state === 'ok');
    const a = ok.indexOf(true), b = ok.lastIndexOf(true);
    return ch.slice(a + 1, Math.max(a + 1, b)).filter((c) => c.state === '' && !c.waiting && !c.read);
  }
  function gapCount(d) { return gapsOf(d).length; }
  function checking(slug) { return novelJobs(slug).some((j) => j.kind === 'check' && (j.state === 'running' || j.state === 'waiting')); }
  function paintNovel() {
    const d = state.novel, page = $('#novelPage');
    if (!d || !page) return;
    const r = readInfo(d);
    const okChapters = (d.chapters || []).filter((c) => c.state === 'ok');
    const firstOk = okChapters[0];
    const st = bookStatus(d);
    const readHref = r.started && !r.finished ? `/library/${encodeURIComponent(d.slug)}/${r.last}` : `/library/${encodeURIComponent(d.slug)}/${firstOk ? firstOk.number : 1}`;
    const readLabel = !okChapters.length ? 'Nothing saved yet' : r.started && !r.finished ? `Continue · Ch. ${num(r.last)}` : r.finished ? 'Read again' : 'Start reading';
    const missing = (d.failedCount || 0) + (d.pendingCount || 0);
    const notes = [];
    if (d.failedCount) notes.push(`<div class="note note--red" style="align-items:center;flex-wrap:wrap">${icon('alert', 18)}<span style="flex:1 1 260px"><strong>${plural(d.failedCount, 'chapter')} didn’t download.</strong>${d.lockedCount ? ` ${plural(d.lockedCount, 'paid chapter')} ${d.lockedCount === 1 ? 'was' : 'were'} skipped; ${d.lockedCount === 1 ? 'it stays' : 'they stay'} locked on the site.` : ''}</span><button type="button" class="btn btn--danger btn--sm" data-act="retry" data-slug="${esc(d.slug)}">Retry ${num(d.failedCount)}</button></div>`);
    if (d.translation && (d.untranslatedCount || d.titleUntranslated)) {
      const t = d.translation;
      const what = d.untranslatedCount ? `${plural(d.untranslatedCount, 'saved chapter')} ${d.untranslatedCount === 1 ? 'isn’t' : 'aren’t'} in English yet.` : 'The title and chapter names aren’t in English yet.';
      const how = t.state === 'paused' ? `Google Translate asked for a break; translating carries on by itself around ${clock(t.resume)}.`
        : t.state === 'daily' ? `Today’s ${num(t.daily)} chapters are done; translating carries on tomorrow, so Google doesn’t block the app.`
        : t.state === 'busy' ? 'They’re translated after this download, a few a minute.'
        : `They’re translated in the background, about ${num(t.perMin || 3)} a minute, so Google doesn’t block the app. A chapter you open is translated first.`;
      const btn = t.state === 'queued' ? `<button type="button" class="btn btn--sm" data-act="translate" data-slug="${esc(d.slug)}">Translate this one first</button>` : '';
      notes.push(`<div class="note" style="align-items:center;flex-wrap:wrap">${icon('globe', 16)}<span style="flex:1 1 220px">${what} ${how}</span>${btn}</div>`);
    }
    if (d.goneCount && !d.failedCount) notes.push(`<div class="note">${icon('info', 16)}<span>${esc(d.site)} skips ${d.goneCount === 1 ? 'one chapter number' : `${num(d.goneCount)} chapter numbers`}; ${d.goneCount === 1 ? 'that chapter isn’t' : 'those chapters aren’t'} on the site, so there’s nothing to download.</span></div>`);
    if (d.lockedCount && !d.failedCount) notes.push(`<div class="note">${icon('lock', 16)}<span>${plural(d.lockedCount, 'paid chapter')} ${d.lockedCount === 1 ? 'is' : 'are'} locked on ${esc(d.site)} and ${d.lockedCount === 1 ? 'wasn’t' : 'weren’t'} downloaded.</span></div>`);
    if (d.back) notes.unshift(`<div class="note note--green" style="align-items:center;flex-wrap:wrap">${icon('book', 16)}<span style="flex:1 1 200px">You jumped here from chapter ${num(d.back.chapter)}.</span><button type="button" class="btn btn--sm btn--primary" data-act="go-back" data-slug="${esc(d.slug)}">Back to Ch. ${num(d.back.chapter)}</button><button type="button" class="icon-btn icon-btn--sm" data-act="drop-back" data-slug="${esc(d.slug)}" aria-label="Stay here">${icon('x', 15)}</button></div>`);
    if (d.more && !d.waiting) notes.push(`<div class="note" style="align-items:center;flex-wrap:wrap">${icon('info', 16)}<span style="flex:1 1 220px">More chapters are available on ${esc(d.site)}.</span><button type="button" class="btn btn--sm" data-act="download-more" data-slug="${esc(d.slug)}">Download</button></div>`);
    else if (gapCount(d) && store.get('na-gaps-' + d.slug, 0) !== gapCount(d)) notes.push(`<div class="note" style="align-items:center;flex-wrap:wrap">${icon('info', 16)}<span style="flex:1 1 220px">${plural(gapCount(d), 'chapter')} between your saved ones ${gapCount(d) === 1 ? 'isn’t' : 'aren’t'} saved.</span><button type="button" class="btn btn--sm" data-act="fill-gaps">Download missing chapters</button><button type="button" class="icon-btn icon-btn--sm" data-act="hide-gaps" aria-label="Hide">${icon('x', 15)}</button></div>`);
    if (d.removedCount) notes.push(`<div class="note">${icon('info', 16)}<span>${plural(d.removedCount, 'chapter')} ${d.removedCount === 1 ? 'is' : 'are'} no longer on the site. Your ${d.removedCount === 1 ? 'copy is' : 'copies are'} kept.</span></div>`);
    const imgBytes = d.imageBytes || 0, total = d.sizeBytes || 0, text = Math.max(0, total - imgBytes);
    const imgPct = total ? Math.round((imgBytes / total) * 100) : 0;
    const textPct = total ? 100 - imgPct : 0;
    morph(page, `<a class="back" href="#/">${icon('back', 16)} Library</a>
      <div id="novelJobs" class="jobs" data-morph="keep" hidden></div>
      <section class="novel-hero">
        <div class="novel-hero__cover">${coverHTML(d.cover, d.title, d.author, false)}${d.cover ? '' : `<p>No poster on ${esc(d.site || 'the site')} yet. Check for new swaps in the real one when it appears.</p>`}</div>
        <div class="novel-hero__head">
          <div class="novel-hero__src">${st ? `<span class="status-chip ${st === 'ongoing' ? 'status-chip--ongoing' : ''}">${esc(String(d.status || '').trim() || STATUS_LABEL[st])}</span>` : ''}${d.url ? `<a href="#" data-act="open-source" title="${esc(hostOf(d.url))}">${esc(d.site || hostOf(d.url))}</a>` : `<span>${esc(d.site || '')}</span>`}</div>
          <h1>${esc(niceTitle(d.title))}</h1>
          ${d.author ? `<span class="by">by ${esc(d.author)}</span>` : ''}
        </div>
        <div class="novel-hero__rest">
          <dl class="facts">
            <div><dt>Chapters</dt><dd>${num(d.totalChapters)}</dd></div>
            <div><dt>Saved</dt><dd>${num(d.cleanCount)}</dd></div>
            <div><dt>On disk</dt><dd>${esc(mb(total))}</dd></div>
            <div><dt>Last checked</dt><dd>${esc(ago(d.checkedAt) || '—')}</dd></div>
          </dl>
          ${d.description ? `<div><p class="synopsis${state.synopsisOpen ? ' is-open' : ''}" id="synopsis">${esc(d.description)}</p><button type="button" class="btn btn--link" data-act="synopsis" style="padding-left:0">${state.synopsisOpen ? 'Less' : 'More'}</button></div>` : ''}
          <div class="actions">
            <a class="btn btn--primary btn--lg" href="${readHref}" ${okChapters.length ? '' : 'aria-disabled="true"'}>${icon('book', 17)} ${readLabel}</a>
            ${state.canListen && okChapters.length ? `<a class="btn btn--lg" href="${readHref}?listen=1" title="Listen from where you are (L in the reader)">${icon('headphones', 17)} Listen</a>` : ''}
            ${state.canListen && okChapters.length ? `<button type="button" class="btn btn--ghost btn--lg" data-act="pronunciation" data-slug="${esc(d.slug)}" title="How names are said when listening">Pronunciation</button>` : ''}
            ${state.canListen && okChapters.length ? `<button type="button" class="btn btn--ghost btn--lg" data-act="cast" data-slug="${esc(d.slug)}" title="Voices for the characters (full cast)">Cast</button>` : ''}
            ${state.canListen && okChapters.length ? `<button type="button" class="btn btn--ghost btn--lg" data-act="offline" data-slug="${esc(d.slug)}" title="Prepare chapters to listen to without making them on the spot">${icon('download', 15)} Offline</button>` : ''}
            <button type="button" class="btn btn--lg aa-btn" data-act="reading" aria-label="Reading settings: font, size, theme" title="Reading settings"><span aria-hidden="true">Aa</span><span class="wide">Reading</span></button>
            <button type="button" class="btn btn--lg" id="checkBtn" data-act="update" data-slug="${esc(d.slug)}" ${checking(d.slug) ? 'disabled' : ''}>${checking(d.slug) ? `${spinner(16, 'currentColor')} Checking…` : `${icon('refresh', 16)} Check for new`}</button>
            <button type="button" class="btn btn--lg" data-act="epub" data-slug="${esc(d.slug)}" ${okChapters.length ? '' : 'disabled'}>${icon('download', 16)} <span><span class="wide">Export </span>EPUB</span></button>
            <button type="button" class="icon-btn icon-btn--line" style="width:48px;height:48px" data-act="novel-menu" aria-label="More actions" aria-haspopup="menu" aria-expanded="false">${icon('more', 18, 2.4)}</button>
          </div>
        </div>
      </section>
      <div class="two-col">
        <section class="main" aria-labelledby="chH">
          <div style="display:flex;align-items:center;gap:12px;flex-wrap:wrap">
            <h2 class="h2-serif" id="chH" style="margin-right:auto">Chapters</h2>
            ${r.started ? `<button type="button" class="btn btn--link" data-act="jump">Jump to where you are</button>` : ''}
            <label class="field" style="width:240px;max-width:100%;height:40px">${icon('search', 15)}<input type="search" id="tocQ" placeholder="Number or title" aria-label="Find a chapter" value="${esc(state.tocQuery)}"></label>
          </div>
          ${notes.join('')}
          <div class="chips" role="group" aria-label="Show chapters">
            <button type="button" class="chip" data-toc="all" aria-pressed="${state.tocFilter === 'all'}">All <span class="n">${num(d.totalChapters)}</span></button>
            <button type="button" class="chip" data-toc="unread" aria-pressed="${state.tocFilter === 'unread'}">Unread <span class="n">${num((d.chapters || []).filter(isUnread).length)}</span></button>
            ${d.newCount ? `<button type="button" class="chip" data-toc="new" aria-pressed="${state.tocFilter === 'new'}"><span class="dot dot--ok"></span>New <span class="n">${num(d.newCount)}</span></button>` : ''}
            ${missing || d.lockedCount ? `<button type="button" class="chip" data-toc="missing" aria-pressed="${state.tocFilter === 'missing'}">Not saved <span class="n">${num(missing + (d.lockedCount || 0))}</span></button>` : ''}
            ${d.revisedCount ? `<button type="button" class="chip" data-toc="revised" aria-pressed="${state.tocFilter === 'revised'}">Edited <span class="n">${num(d.revisedCount)}</span></button>` : ''}
          </div>
          <nav class="pager" id="tocPagerTop" data-morph="keep" aria-label="Chapter pages" hidden></nav>
          <ol class="card toc" id="toc" data-morph="keep"></ol>
          <nav class="pager" id="tocPager" data-morph="keep" aria-label="Chapter pages" hidden></nav>
        </section>
        <aside class="side" aria-labelledby="stH">
          <h2 class="h2-serif" id="stH">Storage</h2>
          <div class="card storage">
            <div class="storage__big"><b>${esc(mb(total))}</b><span class="muted" style="font-size:13px">${plural(d.cleanCount || 0, 'chapter')}</span></div>
            <div class="split" aria-hidden="true"><i style="width:${textPct}%;background:var(--ink)"></i><i style="width:${imgPct}%;background:#D4A58E"></i></div>
            <div class="legend"><span><i style="background:var(--ink)"></i>Text ${esc(mb(text))}</span><span><i style="background:#D4A58E"></i>Images ${esc(mb(imgBytes))}</span></div>
            <button type="button" class="btn" data-act="del-images" ${imgBytes ? '' : 'disabled'}>${icon('image', 16)} ${imgBytes ? `Delete images · frees ${esc(mb(imgBytes))}` : 'No images saved'}</button>
            ${okChapters.length ? `<button type="button" class="btn btn--link storage__more" data-act="del-range">Free up chapters you’ve read…</button>` : ''}
          </div>
        </aside>
      </div>`);
    renderJobs($('#novelJobs'), d.slug);
    paintToc();
  }
  const isUnread = (c) => !c.read && c.state !== 'locked' && c.state !== 'gone';
  function paintToc() {
    const d = state.novel, ol = $('#toc');
    if (!d || !ol) return;
    const last = d.lastRead || 0;
    const q = state.tocQuery.trim().toLowerCase();
    let rows = d.chapters || [];
    if (state.tocFilter === 'unread') rows = rows.filter(isUnread);
    if (state.tocFilter === 'new') rows = rows.filter((c) => c.new);
    if (state.tocFilter === 'missing') rows = rows.filter((c) => c.state !== 'ok' && c.state !== 'gone');
    if (state.tocFilter === 'revised') rows = rows.filter((c) => c.revised);
    if (q) rows = rows.filter((c) => String(c.number).startsWith(q) || String(c.title || '').toLowerCase().includes(q));
    // 100 chapters a page. With no page chosen, open the page with the
    // chapter you're on.
    const PAGE = 100;
    const pages = Math.max(1, Math.ceil(rows.length / PAGE));
    let page = state.tocPage;
    if (page == null) {
      page = 0;
      if (!q && state.tocFilter === 'all' && last) { const i = rows.findIndex((c) => c.number >= last); if (i >= 0) page = Math.floor(i / PAGE); }
    }
    page = Math.max(0, Math.min(page, pages - 1));
    state.tocPage = page;
    const start = page * PAGE;
    const shown = rows.slice(start, start + PAGE);
    let pagerHTML = '';
    if (pages > 1) {
      const opts = Array.from({ length: pages }, (_, i) => `<option value="${i}" ${i === page ? 'selected' : ''}>${num(rows[i * PAGE].number)}–${num(rows[Math.min(rows.length, (i + 1) * PAGE) - 1].number)}</option>`).join('');
      pagerHTML = `<button type="button" class="btn btn--md" data-act="toc-page" data-page="${page - 1}" ${page === 0 ? 'disabled' : ''} aria-label="Previous 100 chapters">${icon('back', 15)}<span class="wide">Previous</span></button>
        <span class="pager__mid"><select class="select" data-toc-page aria-label="Show chapters">${opts}</select><span>of ${num(rows.length)}</span></span>
        <button type="button" class="btn btn--md" data-act="toc-page" data-page="${page + 1}" ${page >= pages - 1 ? 'disabled' : ''} aria-label="Next 100 chapters"><span class="wide">Next</span><span class="flip">${icon('back', 15)}</span></button>`;
    }
    $$('#tocPagerTop, #tocPager').forEach((el) => { el.hidden = !pagerHTML; morph(el, pagerHTML); });
    // The number column fits the widest number on this page ("2,301").
    ol.style.setProperty('--nw', shown.reduce((w, c) => Math.max(w, num(c.number).length), 2));
    if (!rows.length) { morph(ol, `<li><span class="t is-dim">No chapters match.</span></li>`); return; }
    morph(ol, shown.map((c) => {
      const ok = c.state === 'ok';
      const cur = last && c.number === last;
      const read = !!c.read;
      const opening = state.opening && state.opening.slug === d.slug && state.opening.number === c.number;
      let s = '';
      if (opening) s = `<span class="s">${spinner(12)} Opening…</span>`;
      else if (cur) s = `<span class="s s--here"><svg width="10" height="13" viewBox="0 0 12 16" aria-hidden="true"><path d="M1 0h10v15l-5-4-5 4z" fill="currentColor"/></svg>You’re here${ok ? '' : ' · not saved'}</span>`;
      else if (c.removed) s = `<span class="s">Removed from site · kept</span>`;
      else if (c.revised && ok) s = `<span class="s s--ok">${icon('pencil', 12, 2.2)} Edited ${esc(shortDate(c.revised))}</span>`;
      else if (c.waiting) s = `<span class="s">${icon('clock', 12)} Waiting</span>`;
      else if (c.state === 'failed') s = `<span class="s s--bad" title="${esc(c.error || '')}">${/^HTTP 40[34]|HTTP 410/.test(c.error || '') ? (/40[4]|410/.test(c.error) ? 'Not found on site' : 'Site refused') : 'Didn’t download'}</span><button type="button" class="btn btn--sm" data-act="retry" data-slug="${esc(d.slug)}" title="Retries every missing chapter">Retry</button>`;
      else if (c.state === 'locked') s = `<span class="s">${icon('lock', 13)} Paid on site</span>`;
      else if (c.state === 'gone') s = `<span class="s" title="${esc(c.error || '')}">Not on the site</span>`;
      else if (!ok) s = `<span class="s">${c.new ? 'New · not saved' : 'Not saved'}</span>`;
      else if (c.new) s = `<span class="s s--ok"><span class="dot dot--ok"></span> New</span>`;
      else if (read) s = `<span class="s">Read</span>`;
      const title = esc(c.title || `Chapter ${c.number}`);
      const tip = (c.title || '').length > 48 ? ` title="${title}"` : '';
      const t = ok ? `<a class="t" href="${esc(c.readerUrl)}"${tip}>${title}</a>` : c.state === 'gone' || c.state === 'locked' ? `<span class="t is-dim"${tip}>${title}</span>`
          : `<button type="button" class="t is-dim toc__get" data-act="open-chapter" data-slug="${esc(d.slug)}" data-n="${c.number}" title="Download and read this chapter">${title}</button>`;
      return `<li class="${cur ? 'is-current' : ''}${read ? ' is-read' : ''}" data-n="${c.number}" data-key="c${c.number}"><span class="n">${num(c.number)}</span>${t}${s}</li>`;
    }).join(''));
  }
  function gotoTocPage(n) {
    state.tocPage = n;
    paintToc();
    const h = $('#chH');
    if (h && h.getBoundingClientRect().top < 0) h.scrollIntoView({ block: 'start' });
  }
  function shortDate(s) { const d = new Date(s); return isNaN(d) ? s : d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' }); }
  function novelMenu(anchor) {
    const d = state.novel;
    if (!d) return;
    const first = (d.chapters || []).find((c) => c.state === 'ok');
    const items = [];
    if (first) items.push({ label: 'Read from chapter 1', fn: () => { location.href = `/library/${encodeURIComponent(d.slug)}/${first.number}`; } });
    items.push({ label: 'Download chapters…', sub: 'The next 10, everything missing, or a range.', fn: () => downloadDialog() });
    items.push({ label: d.keepUp ? 'Keep up to date: on' : 'Keep up to date: off', sub: d.keepUp ? 'New chapters are downloaded when they’re found.' : 'New chapters are only listed.', fn: () => setKeepUp(d.slug, !d.keepUp) });
    if (d.newCount) items.push({ label: 'Clear New labels', fn: () => api('ClearNew', d.slug).then(() => { loadLibrary(); }).catch((e) => toast(e.message, { tone: 'bad' })) });
    if (first) items.push({ label: 'Check for edits…', sub: 'Compare saved chapters with the site.', fn: () => editsDialog() });
    items.push({ label: 'Download everything again…', sub: 'Use if chapters look broken.', fn: () => redownload(d.slug) });
    if (first) items.push({ label: 'Free up chapters you’ve read…', sub: 'Delete saved chapters. You can download them again.', fn: () => deleteRange() });
    if (d.url) items.push({ label: 'Change site…', sub: 'Get new chapters from another site.', fn: () => changeSite(d) });
    if (d.canGoBack) items.push({ label: `Change back to ${d.canGoBack}`, fn: () => changeSiteBack(d) });
    if (d.url) items.push({ label: 'Open original page', fn: () => openExternal(d.url) });
    if (state.platform === 'desktop') items.push({ label: 'Show files in folder', fn: () => api('ShowNovelFolder', d.slug).catch((e) => toast(e.message, { tone: 'bad' })) });
    items.push('sep', { label: 'Remove from library…', danger: true, fn: () => removeNovel(d.slug) });
    openMenu(anchor, items);
  }
  async function setKeepUp(slug, on) {
    try {
      await api('SetKeepUp', slug, on);
      toast(on ? 'New chapters will be downloaded when they’re found.' : 'New chapters will only be listed.');
      loadLibrary();
    } catch (e) { toast(e.message, { tone: 'bad' }); }
  }
  // Which chapters to download, and how many each choice is.
  function downloadDialog() {
    const d = state.novel; if (!d) return;
    const missing = (d.chapters || []).filter((c) => c.state !== 'ok' && c.state !== 'gone' && c.state !== 'locked');
    const from = d.lastRead || (d.chapters.length ? d.chapters[0].number : 1);
    const onward = missing.filter((c) => c.number >= from).length;
    const crawl = d.crawlMode;
    const lastN = d.chapters.length ? d.chapters[d.chapters.length - 1].number : 0;
    const opt = (v, label, sub, on) => `<label class="choice"><input type="radio" name="pick" value="${v}" class="check" ${on ? 'checked' : ''}><span><b>${label}</b><small>${sub}</small></span></label>`;
    const dlg = openOverlay(`<div class="dialog" role="dialog" aria-modal="true" aria-labelledby="dcT"><h2 id="dcT">Download chapters</h2>
      <fieldset style="margin:0;padding:0;border:0;display:flex;flex-direction:column;gap:8px">
        ${opt('next', 'The next 10', crawl ? 'Up to 10 chapters' : plural(Math.min(10, onward || missing.length), 'chapter'), true)}
        ${opt('all', crawl ? 'All available' : 'All missing', crawl ? `${plural(missing.length, 'missing chapter')}, and any after chapter ${num(lastN)}` : plural(missing.length, 'chapter'))}
        ${crawl ? '' : opt('on', `From chapter ${num(from)} onward`, `${plural(onward, 'chapter')} · new ones too`)}
        ${opt('range', crawl ? 'Up to a chapter' : 'A range', crawl ? 'Pick the last chapter' : 'Pick the first and last chapter')}
      </fieldset>
      <div class="pair" id="dcPair" hidden>${crawl ? '' : `<label>From<input class="num" type="number" min="1" inputmode="numeric" id="dcFrom" value="${from}"></label>`}<label>To<input class="num" type="number" min="1" inputmode="numeric" id="dcTo" value="${lastN || ''}"></label></div>
      <label class="opt-check"><input type="checkbox" class="check" id="dcKeep" ${d.keepUp ? 'checked' : ''}><span>Keep up to date <span class="muted">(download new chapters when they’re found)</span></span></label>
      <div class="dialog__foot"><button type="button" class="btn" data-act="close-overlay">Cancel</button><button type="button" class="btn btn--primary" id="dcGo">${icon('download', 16)} Download</button></div></div>`);
    const val = () => $('input[name=pick]:checked', dlg).value;
    $$('input[name=pick]', dlg).forEach((r) => r.addEventListener('change', () => {
      $('#dcPair', dlg).hidden = val() !== 'range';
      if (val() === 'on') $('#dcKeep', dlg).checked = true;
    }));
    $('#dcGo', dlg).addEventListener('click', async () => {
      const n = (id) => { const el = $(id, dlg); return el ? parseInt(el.value, 10) || 0 : 0; };
      const v = val();
      const p = v === 'next' ? { next: 10, from: crawl ? 0 : onward ? from : 0 } : v === 'on' ? { from } : v === 'range' ? { from: n('#dcFrom'), to: n('#dcTo') } : {};
      if (v === 'range' && !p.to) { toast('Enter the last chapter.'); return; }
      p.keepUp = $('#dcKeep', dlg).checked;
      try {
        const r = await api('DownloadChapters', d.slug, p);
        closeOverlay();
        toast(r && r.status === 'nothing' ? 'Those chapters are already saved.' : 'They’re on the way.');
        loadLibrary();
      } catch (e) { toast(e.message, { tone: 'bad' }); }
    });
  }
  // The slower tool: it reads each chapter on the site again.
  function editsDialog() {
    const d = state.novel; if (!d) return;
    const saved = (d.chapters || []).filter((c) => c.state === 'ok' && !c.removed).length;
    const time = (n) => { const m = Math.ceil(n / 150); return m <= 1 ? 'about a minute' : m < 90 ? `about ${m} minutes` : `about ${Math.round(m / 60)} hours`; };
    const dlg = openOverlay(`<div class="dialog" role="dialog" aria-modal="true" aria-labelledby="edT"><h2 id="edT">Check for edits</h2>
      <p>Opens saved chapters on the site again, and replaces those the author changed. If the site’s version looks incomplete, yours is kept. Other downloads go first, and you can pause it.</p>
      <div class="dialog__foot" style="flex-wrap:wrap"><button type="button" class="btn" data-act="close-overlay">Cancel</button>
        ${saved > 100 ? `<button type="button" class="btn" data-n="100">Last 100 · ${time(100)}</button>` : ''}<button type="button" class="btn btn--primary" data-n="0">All ${num(saved)} · ${time(saved)}</button></div></div>`);
    $$('[data-n]', dlg).forEach((b) => b.addEventListener('click', () => {
      closeOverlay();
      api('CheckEdits', d.slug, +b.dataset.n).catch((e) => toast(e.message, { tone: 'bad' }));
    }));
  }
  // Tapping a chapter that isn't saved downloads just that one and opens it.
  async function openChapter(slug, number, mobile) {
    try {
      const r = await api('OpenChapter', slug, number, !!mobile);
      if (r && r.status === 'mobile') {
        if (await confirmDialog({ title: 'Use mobile data for this chapter?', body: '“Only on Wi-Fi” is on, and you’re not on Wi-Fi. Only this chapter is downloaded.', ok: 'Use mobile data' })) openChapter(slug, number, true);
        return;
      }
      const go = () => { location.href = `/library/${encodeURIComponent(slug)}/${number}`; };
      if (r && r.status === 'saved') { go(); return; }
      state.opening = { slug, number, go };
      paintToc();
    } catch (e) { toast(e.message, { tone: 'bad' }); }
  }
  // ---- changing a novel's site
  async function changeSite(d) {
    const dlg = openOverlay(`<div class="dialog" role="dialog" aria-modal="true" aria-labelledby="csT"><h2 id="csT">Change site</h2>
      <p>Paste this novel’s link on another site. Nothing changes until you’ve seen how its chapters match.</p>
      <input class="input" id="csUrl" type="url" placeholder="https://…" aria-label="Link on the other site" autocomplete="off">
      <div class="dialog__foot"><button type="button" class="btn" data-act="close-overlay">Cancel</button><button type="button" class="btn btn--primary" id="csGo">Compare</button></div></div>`);
    $('#csGo', dlg).addEventListener('click', () => compareSite(d, normaliseUrl($('#csUrl', dlg).value), $('#csGo', dlg)));
  }
  async function compareSite(d, url, btn) {
    if (!url) return;
    if (btn) { btn.disabled = true; btn.textContent = 'Comparing…'; }
    let m;
    try { m = await api('PreviewSiteChange', d.slug, url); } catch (e) {
      if (btn) { btn.disabled = false; btn.textContent = 'Compare'; }
      toast(e.message, { tone: 'bad' });
      return;
    }
    if (btn && !document.body.contains(btn)) return; // closed meanwhile
    if (m.checkUrl) { needVerify(m.checkUrl, () => compareSite(d, url)); return; }
    if (m.refused) {
      const copy = await confirmDialog({ title: 'This site can’t be used', body: `${esc(m.refused)} Nothing was changed.`, ok: 'Get a separate copy', cancel: 'Close' });
      if (copy) window.NA.addLink(url);
      return;
    }
    const parts = [`<b>${num(m.matched)} of ${plural(m.known, 'chapter')} match.</b>`];
    if (m.place) parts.push(`Your chapter ${num(m.place)} is chapter ${num(m.placeThere)} there.`);
    if (m.extra) parts.push(`${esc(m.site)} has ${plural(m.extra, 'more chapter')}. They’re listed, not downloaded.`);
    if (m.missing) parts.push(`${plural(m.missing, 'saved chapter')} ${m.missing === 1 ? 'isn’t' : 'aren’t'} there. Your ${m.missing === 1 ? 'copy stays' : 'copies stay'}.`);
    if (m.dropped) parts.push(`${plural(m.dropped, 'chapter')} you haven’t saved ${m.dropped === 1 ? 'isn’t' : 'aren’t'} there.`);
    if (m.busy) parts.push('Its current download stops.');
    parts.push('Your saved chapters, place and read marks stay, and you can change back.');
    if (!(await confirmDialog({ title: `Change to ${esc(m.site)}?`, body: parts.join('<br>'), ok: 'Change site' }))) return;
    try {
      await api('ChangeSite', d.slug, url);
      toast(`New chapters now come from ${m.site}.`, { tone: 'ok', action: { label: 'Change back', fn: () => changeSiteBack(d) } });
      loadLibrary();
    } catch (e) { toast(e.message, { tone: 'bad', timeout: 8000 }); }
  }
  async function changeSiteBack(d) {
    try { await api('ChangeSiteBack', d.slug); toast('Changed back. Nothing you saved was lost.', { tone: 'ok' }); loadLibrary(); } catch (e) { toast(e.message, { tone: 'bad' }); }
  }
  async function deleteImages() {
    const d = state.novel; if (!d) return;
    const ok = await confirmDialog({ title: 'Delete this novel’s images?', body: `Frees ${esc(mb(d.imageBytes))}. The text stays readable; pictures inside chapters will be missing until you download everything again.`, ok: 'Delete images', danger: true });
    if (!ok) return;
    try { await api('DeleteImages', d.slug); toast(`Deleted images · freed ${mb(d.imageBytes)}`); loadNovel(d.slug); loadLibrary(); } catch (e) { toast(e.message, { tone: 'bad' }); }
  }
  // "Free up chapters you've read": a dialog from the ⋯ menu or the storage
  // card, never a form sitting on the page.
  function deleteRange() {
    const d = state.novel; if (!d) return;
    const saved = (d.chapters || []).filter((c) => c.state === 'ok');
    if (!saved.length) { toast('No chapters are saved yet.'); return; }
    const last = d.lastRead || 0;
    const dlg = openOverlay(`<div class="dialog" role="dialog" aria-modal="true" aria-labelledby="frT" aria-describedby="frB">
      <h2 id="frT">Free up chapters you’ve read</h2>
      <p id="frB">Deletes these chapters’ text and images from this device. They stay in the list, with your place and read marks, and are only downloaded again if you ask.</p>
      <div class="pair"><label>From<input class="num" type="number" min="1" inputmode="numeric" id="delFrom" value="${saved[0].number}"></label><label>To<input class="num" type="number" min="1" inputmode="numeric" id="delTo" value="${last > saved[0].number ? last - 1 : ''}" placeholder="${d.totalChapters || ''}"></label></div>
      <p class="tally" id="delTally" aria-live="polite"></p>
      <div class="dialog__foot"><button type="button" class="btn" data-act="close-overlay">Cancel</button><button type="button" class="btn btn--danger" id="delGo">Delete chapters</button></div></div>`);
    const from = $('#delFrom', dlg), to = $('#delTo', dlg), tally = $('#delTally', dlg), go = $('#delGo', dlg);
    const range = () => [parseInt(from.value, 10), parseInt(to.value, 10)];
    const paint = () => {
      const [f, t] = range();
      const n = f && t && t >= f ? saved.filter((c) => c.number >= f && c.number <= t).length : 0;
      go.disabled = !n;
      if (!f || !t) tally.textContent = 'Enter the first and last chapter to delete.';
      else if (t < f) tally.textContent = 'The last chapter is before the first one.';
      else if (!n) tally.textContent = 'None of those chapters are saved.';
      else tally.innerHTML = `${plural(n, 'saved chapter')} · frees about ${esc(mb(((d.sizeBytes || 0) / saved.length) * n))}${last && f <= last && t >= last ? '. <strong>Includes the chapter you’re on.</strong>' : ''}`;
    };
    from.addEventListener('input', paint); to.addEventListener('input', paint);
    paint();
    go.addEventListener('click', async () => {
      const [f, t] = range();
      const before = d.sizeBytes || 0;
      go.disabled = true;
      try {
        const r = await api('DeleteChapters', d.slug, f, t);
        closeOverlay();
        toast(`Deleted ${plural((r && r.deleted) || 0, 'chapter')} · freed ${mb(Math.max(0, before - ((r && r.sizeBytes) || 0)))}`);
        loadNovel(d.slug); loadLibrary();
      } catch (e) { go.disabled = false; toast(e.message, { tone: 'bad' }); }
    });
  }

  // ================================================================ READING
  // How chapters look in the reader. Stored as "na-reader" in localStorage;
  // the reader page (internal/reader) reads the same key and has the same
  // panel behind its Aa button.
  const READ_DEF = { theme: '', font: 'serif', size: 19, lh: 1.75, width: 40, align: 'left' };
  const READ_FONTS = { serif: '"Iowan Old Style","Palatino Linotype",Palatino,Georgia,"Noto Serif",serif', sans: 'system-ui,-apple-system,"Segoe UI",Roboto,sans-serif' };
  function readPrefs() { return Object.assign({}, READ_DEF, store.get('na-reader', {})); }
  function saveRead(patch) {
    const p = Object.assign(store.get('na-reader', {}), patch);
    Object.keys(p).forEach((k) => { if (p[k] === '' || p[k] == null || (k in READ_DEF && String(p[k]) === String(READ_DEF[k]) && k !== 'theme')) delete p[k]; });
    store.set('na-reader', p);
    $$('.rd-panel').forEach((el) => morph(el, readingInner()));
  }
  function readingInner() {
    const p = readPrefs();
    const seg = (key, opts, label) => `<div class="seg" role="radiogroup" aria-label="${esc(label)}">${opts.map(([v, l]) => `<button type="button" role="radio" aria-checked="${String(p[key]) === String(v)}" data-rd="${key}" data-val="${v}">${l}</button>`).join('')}</div>`;
    const row = (label, control, cls = '') => `<div class="rd-row${cls}"><span>${label}</span>${control}</div>`;
    let appTheme = document.documentElement.dataset.theme || 'light';
    if (appTheme === 'system') appTheme = window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
    const t = p.theme || appTheme;
    return `${row('Theme', seg('theme', [['', 'App'], ['light', 'Light'], ['sepia', 'Sepia'], ['dark', 'Dark']], 'Reader theme'))}
      ${row('Font', seg('font', [['serif', 'Serif'], ['sans', 'Sans']], 'Reader font'))}
      ${row('Text size', `<div class="stepper"><button type="button" class="btn btn--md" data-rd="size" data-step="-1" aria-label="Smaller text" ${p.size <= 13 ? 'disabled' : ''}><span style="font-size:13px">A</span>−</button><output aria-live="polite">${p.size} px</output><button type="button" class="btn btn--md" data-rd="size" data-step="1" aria-label="Larger text" ${p.size >= 30 ? 'disabled' : ''}><span style="font-size:18px">A</span>+</button></div>`)}
      ${row('Line spacing', seg('lh', [[1.5, 'Tight'], [1.75, 'Normal'], [2, 'Loose']], 'Line spacing'))}
      ${row('Page width', seg('width', [[34, 'Narrow'], [40, 'Normal'], [48, 'Wide']], 'Page width'), ' rd-row--wide')}
      ${row('Alignment', seg('align', [['left', 'Left'], ['justify', 'Justified']], 'Text alignment'))}
      <div class="rd-preview" data-t="${esc(t)}" aria-hidden="true" style="font-family:${esc(READ_FONTS[p.font] || READ_FONTS.serif)};font-size:${p.size}px;line-height:${p.lh};text-align:${p.align === 'justify' ? 'justify' : 'left'}">The rain had stopped by the time she reached the old bookshop. She pushed the door open, and the bell above it rang once, thin and bright, like something remembered.</div>`;
  }
  function readingPanel() { return `<div class="rd-panel">${readingInner()}</div>`; }
  function readingDialog() {
    openOverlay(`<div class="dialog rd-dialog" role="dialog" aria-modal="true" aria-labelledby="rdT">
      <div style="display:flex;align-items:center;justify-content:space-between;gap:12px"><h2 id="rdT">Reading settings</h2><button type="button" class="icon-btn icon-btn--sm" data-act="close-overlay" aria-label="Close">${icon('x', 16)}</button></div>
      <p class="muted" style="font-size:13px;margin:-4px 0 0">For every novel. You can also change these while reading, with Aa.</p>
      ${readingPanel()}
      <div class="dialog__foot"><button type="button" class="btn btn--primary" data-act="close-overlay">Done</button></div></div>`);
  }
  document.addEventListener('click', (e) => {
    const b = e.target.closest('[data-rd]');
    if (!b || b.disabled) return;
    const key = b.dataset.rd;
    if (key === 'size') { const p = readPrefs(); saveRead({ size: Math.max(13, Math.min(30, p.size + Number(b.dataset.step))) }); return; }
    const v = b.dataset.val;
    saveRead({ [key]: key === 'lh' || key === 'width' ? Number(v) : v });
  });

  // ================================================================ SETTINGS
  const SITES = ['NovelBin', 'NovelFull', 'ReadNovelFull', 'NovelPing', 'Royal Road', 'WuxiaWorld', 'FreeWebNovel', 'NovelFire', 'Webnovel', 'ScribbleHub', 'EmpireNovel', 'Any site in reader mode'];
  async function renderSettings(main) {
    try { state.stats = await api('GetSystemStats'); } catch (e) {}
    try { const s = await api('GetSettings'); if (s) { state.settings = Object.assign({}, state.settings, s); store.set('na-settings', state.settings); } } catch (e) {}
    if (route().name !== 'settings') return;
    const s = state.settings, st = state.stats || {};
    const seg = (key, opts, label) => `<div class="seg" role="radiogroup" aria-label="${esc(label)}">${opts.map(([v, l]) => `<button type="button" role="radio" aria-checked="${String(s[key]) === String(v)}" data-set="${key}" data-val="${v}"${typeof v === 'number' ? ' data-num="1"' : ''}>${l}</button>`).join('')}</div>`;
    const sw = (key, label) => `<span class="switch"><input type="checkbox" role="switch" data-set="${key}" aria-label="${esc(label)}" ${s[key] ? 'checked' : ''}><span></span></span>`;
    const row = (title, hint, control) => `<div class="set-row"><span class="set-row__txt"><b>${title}</b>${hint ? `<span>${hint}</span>` : ''}</span>${control}</div>`;
    const desktop = state.platform === 'desktop';
    main.innerHTML = `<div class="wrap settings">
      <nav aria-label="Settings sections" class="only-wide-nav">
        ${[['appearance', 'Appearance'], ['reading', 'Reading']].concat(state.canListen ? [['listening', 'Listening']] : []).concat([['downloads', 'Downloads'], ['updates', 'Updates']]).concat(MG() ? [['manga', 'Manga']] : []).concat([['storage', 'Storage'], ['about', 'About']]).map(([id, l], i) => `<a href="#/settings" data-jump="${id}" class="${i === 0 ? 'is-on' : ''}">${l}</a>`).join('')}
      </nav>
      <div class="settings__body">
        <div class="stack" style="gap:4px"><a class="back" href="#/">${icon('back', 16)} Library</a><h1 class="page-h" style="font-size:40px">Settings</h1></div>
        <section class="set-group" id="appearance" aria-labelledby="sA"><h2 class="section-h" id="sA">Appearance</h2><div class="card">
          ${row('Theme', 'The reader follows it, unless you pick a reader theme below.', seg('theme', [['light', 'Light'], ['sepia', 'Sepia'], ['dark', 'Dark'], ['system', 'System']], 'Theme'))}
          ${row('Chime when a download finishes', 'A soft two-note sound. Never plays for errors.', sw('chime', 'Chime when a download finishes'))}
          ${row('Notify me when a site needs me', 'A system notification when you’re in another app, so a paused download doesn’t sit unnoticed.', sw('notify', 'System notifications'))}
        </div></section>
        <section class="set-group" id="reading" aria-labelledby="sR"><h2 class="section-h" id="sR">Reading</h2><div class="card" style="padding:6px 18px 18px">${readingPanel()}</div></section>
        ${state.canListen ? `<section class="set-group" id="listening" aria-labelledby="sL"><h2 class="section-h" id="sL">Listening</h2><div class="card">
          <div id="voiceRows">${row('Voice', 'Checking…', '')}</div>
          ${row('Pauses', 'The gaps between sentences and paragraphs. Changing it makes chapters again.', seg('listenPauses', [['short', 'Short'], ['normal', 'Normal'], ['long', 'Long']], 'Pause length'))}
          ${row('Who speaks', 'Full cast gives characters their own voices (with Phonon; set them from a novel’s Cast). Narrator only reads System boxes too.', seg('listenCast', [['narrator', 'Narrator only'], ['system', 'Narrator + System'], ['full', 'Full cast']], 'Who speaks'))}
          ${row('System sound', 'How System boxes sound: a plain voice, a faint speaker, or a speaker in a small room.', seg('listenSound', [['clean', 'Clean'], ['speaker', 'Speaker'], ['room', 'Room']], 'System sound'))}
          ${row('System boxes', 'Auto reads short pop-ups, gives long ones their first line and a chime, and reads only what changed on status sheets. The page always shows the whole box.', seg('listenBoxes', [['auto', 'Auto'], ['full', 'All lines'], ['first', 'First line'], ['skip', 'Skip']], 'System boxes'))}
          ${row('Author’s notes', 'Auto skips notes that repeat earlier chapters’ (Patreon plugs, schedules).', seg('listenNotes', [['auto', 'Auto'], ['read', 'Read'], ['end', 'At the end'], ['skip', 'Skip']], 'Author and translator notes'))}
          ${row('Chime', 'Plays where a box is passed over.', seg('listenChime', [['off', 'Off'], ['subtle', 'Subtle'], ['game', 'Game']], 'Chime'))}
          ${row('Keep audio for', 'Chapters you listen to are turned into audio and kept for a while. Older chapters, starting with ones you finished, are deleted and made again if you play them.', seg('listenChapters', [[5, '5 chapters'], [10, '10'], [20, '20'], [50, '50']], 'Chapters of audio to keep'))}
          ${row('Use at most', 'About 25 MB per chapter. The chapter playing and the next one are always kept.', seg('listenMB', [[250, '250 MB'], [500, '500 MB'], [1000, '1 GB'], [2000, '2 GB']], 'Space for listening audio'))}
          ${row('<span id="listenUse">Listening audio</span>', '<span id="listenUseHint">Checking…</span>', `<button type="button" class="btn btn--ghost btn--md" data-act="clear-audio">Clear</button>`)}
        </div></section>` : ''}
        <section class="set-group" id="downloads" aria-labelledby="sD"><h2 class="section-h" id="sD">Downloads</h2><div class="card">
          ${row('Default speed', 'Gentle is easiest on the site, Fast finishes soonest. Requests to any one site are always limited and spaced out.', seg('speed', [['gentle', 'Gentle'], ['balanced', 'Balanced'], ['fast', 'Fast']], 'Default speed'))}
          ${row('Keep chapter images', 'The default for new novels. You can change it each time you add one.', sw('keepImages', 'Keep chapter images'))}
          ${state.platform === 'android' ? row('Only on Wi-Fi', 'Pause on mobile data, carry on when you’re back on Wi-Fi.', sw('wifiOnly', 'Only on Wi-Fi')) : ''}
        </div></section>
        <section class="set-group" id="updates" aria-labelledby="sU"><h2 class="section-h" id="sU">Updates</h2><div class="card">
          ${row('Check novels when the app opens', 'Looks for new chapters, at most every 12 hours. Completed novels are left alone.', sw('updateOnOpen', 'Check novels when the app opens'))}
          ${row('Keep new novels up to date', 'Downloads new chapters when they’re found. Off at first if you only download part of a novel. You can change it for each novel.', sw('keepUpNew', 'Keep new novels up to date'))}
        </div></section>
        ${MG() ? window.Manga.settingsHTML(row, desktop) : ''}
        <section class="set-group" id="storage" aria-labelledby="sS"><h2 class="section-h" id="sS">Storage</h2><div class="card">
          ${desktop && st.libraryPath ? row('Library folder', esc(st.libraryPath), `<button type="button" class="btn btn--md" data-act="open-library">Open folder</button>`) : ''}
          ${row(`${esc(mb(st.totalBytes || 0))} used`, `${plural(st.totalNovels || 0, 'novel')} · ${plural(st.totalCleanChapters || 0, 'chapter')}. Free up space from each novel’s page.`, '')}
          ${row('Back up library', `One file with your novels${MG() ? ', manga' : ''}, reading places, unfinished downloads and settings. Restore it on a new PC or phone.`, `<div style="display:flex;gap:6px;flex-wrap:wrap"><button type="button" class="btn btn--md" data-act="backup">Back up…</button><button type="button" class="btn btn--ghost btn--md" data-act="restore">Restore…</button></div>`)}
        </div></section>
        <section class="set-group" id="about" aria-labelledby="sAb"><h2 class="section-h" id="sAb">About</h2><div class="card storage">
          <div style="display:flex;align-items:center;gap:12px">${LOGO}<span style="display:flex;flex-direction:column"><b>InkShelfs</b>${state.platform === 'android' ? '' : `<span class="muted" style="font-size:13px"><button type="button" class="btn btn--link" style="padding:0;font-size:13px" data-act="shortcuts">Keyboard shortcuts</button></span>`}</span></div>
          <div class="sites">${SITES.map((x) => `<span>${esc(x)}</span>`).join('')}${MG() ? '<span>+ 12 manga sites</span>' : ''}</div>
          <a class="btn btn--md" href="#/sites" style="align-self:flex-start">${icon('globe', 15)} See every supported site</a>
          <p class="muted" style="font-size:13px;line-height:1.6">For keeping a personal offline copy of stories you read. Please don’t redistribute chapters, and support the authors and translators where you can.</p>
        </div></section>
      </div></div>`;
    $$('[data-set]', main).forEach((el) => {
      const key = el.dataset.set;
      if (el.tagName === 'INPUT') el.addEventListener('change', () => saveSettings({ [key]: el.checked }));
      else el.addEventListener('click', async () => {
        await saveSettings({ [key]: el.dataset.num ? Number(el.dataset.val) : el.dataset.val });
        if (key === 'listenChapters' || key === 'listenMB') paintListenUse();
        $$(`[data-set="${key}"]`, main).forEach((b) => b.setAttribute('aria-checked', b === el));
      });
    });
    if (MG()) window.Manga.wireSettings(main);
    if (state.canListen) { paintListenUse(); paintVoices(); }
    if (state.settingsAt) {
      const at = $(`[data-set="${state.settingsAt}"]`, main);
      state.settingsAt = '';
      if (at) requestAnimationFrame(() => { at.closest('.set-row').scrollIntoView({ block: 'center' }); at.focus({ preventScroll: true }); });
    }
    $$('[data-jump]', main).forEach((a) => a.addEventListener('click', (e) => {
      e.preventDefault();
      const t = $('#' + a.dataset.jump); if (t) t.scrollIntoView({ behavior: 'smooth', block: 'start' });
      $$('[data-jump]', main).forEach((x) => x.classList.toggle('is-on', x === a));
    }));
  }

  // The listening voice: download it once, then pick who reads what.
  let voicePreview = null;
  async function paintVoices(p) {
    const box = $('#voiceRows');
    if (!box) return;
    try { p = p || await api('GetVoices'); } catch (e) { box.innerHTML = ''; return; }
    const row = (title, hint, control) => `<div class="set-row"><span class="set-row__txt"><b>${title}</b>${hint ? `<span>${hint}</span>` : ''}</span>${control}</div>`;
    // Android: Phonon, or the phone's own voice (auto on phones too slow for Phonon).
    let engineRow = '';
    if (state.platform === 'android') {
      try {
        const e = await api('GetListenEngine');
        const speed = e.rtf ? ` (${e.rtf.toFixed(2)} s of work per second of speech)` : '';
        const why = e.tier === 'live' ? `This phone makes speech quickly${speed}: chapters are ready almost at once.`
          : e.tier === 'ahead' ? `This phone only just keeps up${speed}, so the next chapters are prepared while you listen.`
          : e.tier === 'slow' ? `This phone is too slow for Phonon${speed}, so Auto reads with the phone’s own voice.`
          : 'Auto uses Phonon, or the phone’s own voice on phones too slow for it. The phone’s voice needs no download.';
        const opts = [['auto', 'Auto'], ['phonon', 'Phonon'], ['system', 'Phone’s voice']];
        engineRow = row('Who reads', esc(why), `<select class="select" data-engine aria-label="Voice engine">${opts.map(([v, l]) => `<option value="${v}" ${e.choice === v ? 'selected' : ''}>${l}</option>`).join('')}</select>`);
      } catch (err) { engineRow = ''; }
    }
    if (!p.installed) {
      const pct = p.total ? p.done / p.total : 0;
      const hint = p.downloading
        ? `<span style="display:flex;flex-direction:column;gap:6px;margin-top:4px"><span class="bar" style="width:min(320px,100%)"><i style="--p:${pct}"></i></span>${esc(mb(p.done))} of ${esc(mb(p.total || p.sizeBytes))}</span>`
        : `The Phonon voice and the program that runs it, ${esc(mb(p.sizeBytes))}. Downloaded once, then listening works offline.${p.error ? `<br><span style="color:var(--bad)">${esc(p.error)}</span>` : ''}`;
      box.innerHTML = engineRow + row('Voice', hint, p.downloading
        ? `<button type="button" class="btn btn--ghost btn--md" data-voice-act="cancel">Cancel</button>`
        : `<button type="button" class="btn btn--primary btn--md" data-voice-act="download">${icon('download', 15)} ${p.error ? 'Try again' : 'Download'}</button>`);
    } else {
      const groups = {};
      (p.voices || []).forEach((v) => { (groups[v.group] = groups[v.group] || []).push(v); });
      const pick = (key, cur, label) => `<span style="display:flex;gap:6px;align-items:center;flex-wrap:wrap"><select class="select" data-voice="${key}" aria-label="${esc(label)}">${Object.keys(groups).map((g) => `<optgroup label="${esc(g)}">${groups[g].map((v) => `<option value="${esc(v.name)}" ${v.name === cur ? 'selected' : ''} title="${esc(v.description || '')}">${esc(v.name)}</option>`).join('')}</optgroup>`).join('')}</select><button type="button" class="btn btn--ghost btn--md" data-voice-act="preview" data-for="${key}">${icon('headphones', 15)} Preview</button></span>`;
      box.innerHTML = engineRow + row('Narrator', 'Reads the story. Changing it makes chapters again in the new voice.', pick('listenNarrator', p.narrator, 'Narrator voice'))
        + row('System voice', 'Reads status screens and pop-ups, with a light speaker sound. A different accent or gender from the narrator stands out best.', pick('listenSystem', p.system, 'System voice'))
        + (p.program ? '' : row('Voice program missing', 'This build doesn’t include inkshelfs-voice.exe, so chapters can’t be read aloud yet.', ''))
        + row('Voice download', `Phonon, ${esc(mb(p.diskBytes))}. Remove it to free the space; listening needs it downloaded again. Audio already made stays.`,
          `<button type="button" class="btn btn--ghost btn--md" data-voice-act="remove">Remove</button>`);
    }
    $$('[data-voice]', box).forEach((sel) => sel.addEventListener('change', () => saveSettings({ [sel.dataset.voice]: sel.value })));
    $$('[data-engine]', box).forEach((sel) => sel.addEventListener('change', async () => { await saveSettings({ listenEngine: sel.value }); paintVoices(); }));
    $$('[data-voice-act]', box).forEach((b) => b.addEventListener('click', async () => {
      const act = b.dataset.voiceAct;
      if (act === 'download') { try { await api('DownloadVoices'); } catch (e) { toast(e.message, { tone: 'bad' }); } }
      else if (act === 'cancel') { api('CancelVoiceDownload').catch(() => {}); }
      else if (act === 'remove') {
        const yes = await confirmDialog({ title: 'Remove the voice?', body: `This deletes the Phonon voice (${esc(mb(p.diskBytes))}). To listen again you’ll download it again.`, ok: 'Remove', danger: true });
        if (!yes) return;
        try { paintVoices(await api('RemoveVoices')); toast('Voice removed', { tone: 'ok' }); } catch (e) { toast(e.message, { tone: 'bad' }); }
      }
      else if (act === 'preview') {
        const sel = $(`[data-voice="${b.dataset.for}"]`, box);
        if (voicePreview) { voicePreview.pause(); voicePreview = null; }
        const label = b.innerHTML;
        b.disabled = true; b.textContent = 'Preparing…';
        const a = new Audio('/library/_listen/preview?voice=' + encodeURIComponent(sel.value));
        voicePreview = a;
        a.addEventListener('playing', () => { b.textContent = 'Playing…'; });
        a.addEventListener('ended', () => { b.disabled = false; b.innerHTML = label; });
        a.addEventListener('error', () => { b.disabled = false; b.innerHTML = label; toast('Couldn’t play that voice. Is the voice program installed?', { tone: 'bad' }); });
        a.play().catch(() => { b.disabled = false; b.innerHTML = label; });
      }
    }));
  }
  on('voicepack', (p) => { if (route().name === 'settings') paintVoices(p); });

  // Listening audio is a cache: show its size and let it be cleared.
  async function paintListenUse(u) {
    const t = $('#listenUse'), h = $('#listenUseHint');
    if (!t) return;
    try { u = u || await api('GetListeningAudio'); } catch (e) { h.textContent = 'Listening isn’t available in this version.'; return; }
    t.textContent = `${mb(u.bytes || 0)} of listening audio`;
    h.textContent = u.chapters ? `${plural(u.chapters, 'chapter')} kept${u.pinned ? `, ${u.pinned} of them for offline listening` : ''}. Clearing deletes them; they’re made again when you play them.` : 'Nothing stored right now.';
    // Per novel, largest first.
    let box = $('#listenBooks');
    const host = t.closest('.set-row');
    if (!box && host) { box = document.createElement('div'); box.id = 'listenBooks'; host.after(box); }
    if (!box) return;
    box.innerHTML = (u.books || []).map((b) => {
      const n = novelBySlug(b.slug);
      return `<div class="set-row listen-book"><span class="set-row__txt"><b>${esc(n ? niceTitle(n.title) : b.slug)}</b><span>${esc(mb(b.bytes))} · ${plural(b.chapters, 'chapter')}${b.pinned ? ` · ${b.pinned} offline` : ''}</span></span>
        <button type="button" class="btn btn--ghost btn--md" data-act="clear-book-audio" data-slug="${esc(b.slug)}">Clear</button></div>`;
    }).join('');
  }
  async function clearBookAudio(slug) {
    try { const u = await api('ClearBookAudio', slug); paintListenUse(u); toast('Audio cleared', { tone: 'ok' }); }
    catch (e) { toast(e.message, { tone: 'bad' }); }
  }
  async function clearListeningAudio() {
    try { const u = await api('ClearListeningAudio'); paintListenUse(u); toast('Listening audio cleared', { tone: 'ok' }); }
    catch (e) { toast(e.message, { tone: 'bad' }); }
  }

  // ---------------------------------------------------------------- backup
  let backupDlg = null;
  function backupProgress(title, done, total) {
    const pct = total ? Math.min(100, Math.round((done / total) * 100)) : 0;
    const body = `<div style="display:flex;align-items:center;gap:12px">${spinner(18)}<b style="flex:1">${esc(title)}</b><span class="muted" style="font-size:13px">${pct}%</span></div><div class="bar"><i style="--p:${pct / 100}"></i></div>
      <div class="dialog__foot"><button type="button" class="btn" data-act="stop-backup">Cancel</button></div>`;
    if (backupDlg && document.body.contains(backupDlg)) { backupDlg.innerHTML = body; return; }
    backupDlg = openOverlay(`<div class="dialog" role="dialog" aria-modal="true" aria-label="${esc(title)}" aria-live="polite">${body}</div>`, { onClose: () => { backupDlg = null; } });
  }
  // Settings the page keeps itself (reading, listening and so on).
  function clientPrefs() {
    const out = {};
    for (let i = 0; i < localStorage.length; i++) {
      const k = localStorage.key(i);
      if (/^(na-reader|na-text|na-sort|na-kind|na-search-langs|ma-|ink-|lp-|na-listen|na-player)/.test(k) && !/na-last-/.test(k)) out[k] = localStorage.getItem(k);
    }
    return out;
  }
  let backupListener = null;
  let backupStopped = false;
  async function backup() {
    let sizes;
    try { sizes = await api('GetBackupSizes'); } catch (e) { toast(e.message, { tone: 'bad' }); return; }
    let novelsOnly = false;
    const choice = sizes.manga
      ? `<label style="display:flex;align-items:center;gap:10px;font-size:14px"><input type="checkbox" class="check" name="novels"> Novels only (${esc(mb(sizes.novels))})</label>` : '';
    const res = await confirmDialog({ title: 'Back up library', body: `${sizes.manga ? `Novels and ${plural(sizes.manga, 'manga series', 'manga series')}` : 'All your novels'}, up to ${esc(mb(sizes.everything || sizes.novels))}. Downloads wait until it’s done. Made audio, voices and website sign-ins aren’t included.`, ok: 'Back up', extra: choice });
    if (!res) return;
    novelsOnly = !!res.novels;
    backupStopped = false;
    backupListener = (d) => { if (!d.restore) backupProgress('Backing up…', d.done, d.total); };
    try {
      const r = await api('BackupLibrary', { novelsOnly, client: clientPrefs() });
      backupListener = null;
      if (backupDlg) closeOverlay();
      if (!r) return;
      toast(`Backup saved and checked · ${r.fileName} · ${r.sizeMb || mb(r.bytes)}`, state.platform === 'desktop' ? { tone: 'ok', timeout: 9000, action: { label: 'Show in folder', fn: () => api('ShowFileInFolder', r.path).catch(() => {}) } } : { tone: 'ok', timeout: 9000 });
    } catch (e) { backupListener = null; if (backupDlg) closeOverlay(); if (!backupStopped) toast(`Backup failed: ${e.message}`, { tone: 'bad', timeout: 9000 }); else toast('Backup stopped. Nothing was kept.'); }
  }
  async function restore() {
    let info;
    try { info = await api('ChooseBackup'); } catch (e) { toast(e.message, { tone: 'bad', timeout: 8000 }); return; }
    if (!info) return;
    const made = info.createdAt ? new Date(info.createdAt).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' }) : '—';
    const fact = (k, v) => `<span><span class="muted" style="font-size:12px;display:block">${k}</span><b>${esc(v)}</b></span>`;
    const lines = [];
    if (info.novelsOnly) lines.push('This backup has novels only.');
    if (info.noManga) lines.push('It also has manga, which this device can’t show. Only the novels are restored.');
    if (info.newHere) lines.push(`${plural(info.newHere, 'book')} ${info.newHere === 1 ? 'is' : 'are'} new to this device.`);
    if (info.merged) lines.push(`${plural(info.merged, 'book')} you already have ${info.merged === 1 ? 'gets' : 'get'} any missing chapters and read marks. Your most recent place is used.`);
    lines.push('Nothing on this device is deleted, and restored downloads stay paused.');
    if (!info.room) { await confirmDialog({ title: 'There isn’t enough space', body: `Restoring this backup needs up to ${esc(info.sizeMb)}. Nothing was changed.`, ok: 'OK', cancel: 'Close' }); return; }
    const res = await confirmDialog({
      title: 'Restore this backup?',
      body: `<span style="display:flex;gap:24px;flex-wrap:wrap;margin:4px 0 10px">${fact('Made', made)}${fact('Novels', num(info.novels))}${info.manga ? fact('Manga', num(info.manga)) : ''}${fact('Size', info.sizeMb || mb(info.bytes))}</span>${lines.join(' ')}`,
      ok: 'Restore',
      extra: `<label style="display:flex;align-items:center;gap:10px;font-size:14px"><input type="checkbox" class="check" name="settings" ${info.settings ? 'checked' : ''}> Use the settings from the backup</label>`,
    });
    if (!res) return;
    backupStopped = false;
    backupListener = (d) => { if (d.restore) backupProgress('Restoring…', d.done, d.total); };
    try {
      const r = await api('RestoreBackup', info.path, { settings: !!res.settings });
      backupListener = null; if (backupDlg) closeOverlay();
      if (r.client) Object.keys(r.client).forEach((k) => { try { localStorage.setItem(k, r.client[k]); } catch (e) {} });
      const parts = [`${plural(r.added || 0, 'book')} added`];
      if (r.merged) parts.push(`${num(r.merged)} joined with yours`);
      if (r.chapters) parts.push(`${plural(r.chapters, 'missing chapter')} added`);
      toast(`Restored · ${parts.join(', ')}${(r.skipped || []).length ? `. Skipped: ${r.skipped.join('; ')}` : ''}`, { tone: 'ok', timeout: 10000 });
      loadActivity(); loadLibrary();
    } catch (e) { backupListener = null; if (backupDlg) closeOverlay(); if (backupStopped) toast('Restore stopped. Nothing was changed.'); else toast(`Restore failed: ${e.message}`, { tone: 'bad', timeout: 10000 }); }
  }

  // ================================================================ PALETTE & SHORTCUTS
  function paletteItems(q) {
    q = q.trim().toLowerCase();
    const items = [];
    const novels = state.novels.filter((n) => !q || `${n.title} ${n.author}`.toLowerCase().includes(q)).slice(0, 6);
    novels.forEach((n) => {
      const r = readInfo(n);
      items.push({ group: 'Novels', title: r.reading ? `Continue ${n.title}` : `Open ${n.title}`, sub: r.reading ? `Chapter ${num(r.last)}` : `${plural(n.totalChapters, 'chapter')}`, thumb: coverHTML(n.cover, n.title, n.author, true),
        run: () => { if (r.reading) location.href = `/library/${encodeURIComponent(n.slug)}/${r.last}`; else location.hash = `#/novel/${encodeURIComponent(n.slug)}`; } });
    });
    if (MG()) window.Manga.paletteItems(q).forEach((it) => items.push(it));
    const next = THEMES[(THEMES.indexOf(state.settings.theme) + 1) % THEMES.length];
    const actions = [
      { title: MG() ? 'Add a novel or manga' : 'Add a novel', key: '/', run: () => goAdd() },
      { title: 'Supported sites', run: () => { location.hash = '#/sites'; } },
      { title: 'Check all books for new chapters', run: catchUp },
      { title: `Theme: switch to ${THEME_LABEL[next]}`, key: 'T', run: cycleTheme },
      { title: 'Settings', run: () => { location.hash = '#/settings'; } },
      { title: 'Back up library', run: backup },
      { title: 'Keyboard shortcuts', key: '?', run: shortcuts },
    ];
    actions.filter((a) => !q || a.title.toLowerCase().includes(q)).forEach((a) => items.push(Object.assign({ group: 'Actions' }, a)));
    return items;
  }
  function palette() {
    let sel = 0, items = [];
    const dlg = openOverlay(`<div class="dialog palette" role="dialog" aria-modal="true" aria-label="Search novels and actions">
      <label class="palette__in">${icon('search', 18)}<input type="text" id="palQ" placeholder="Search novels and actions" aria-label="Search novels and actions" autocomplete="off" role="combobox" aria-expanded="true" aria-controls="palList"><kbd>Esc</kbd></label>
      <div class="palette__list" id="palList" role="listbox"></div></div>`, { top: true, instant: true });
    const input = $('#palQ', dlg), list = $('#palList', dlg);
    const paint = () => {
      items = paletteItems(input.value);
      if (sel >= items.length) sel = Math.max(0, items.length - 1);
      let g = '';
      list.innerHTML = items.length ? items.map((it, i) => {
        const head = it.group !== g ? `<span class="palette__group">${it.group}</span>` : '';
        g = it.group;
        return `${head}<button type="button" class="palette__item${i === sel ? ' is-on' : ''}" role="option" aria-selected="${i === sel}" data-i="${i}">${it.thumb ? `<span class="th">${it.thumb}</span>` : ''}<span class="lbl"><b>${esc(it.title)}</b>${it.sub ? `<span>${esc(it.sub)}</span>` : ''}</span>${it.key ? `<kbd>${it.key}</kbd>` : i === sel ? '<kbd>Enter</kbd>' : ''}</button>`;
      }).join('') : `<div class="palette__empty">Nothing matches “${esc(input.value)}”.</div>`;
      $$('[data-i]', list).forEach((b) => {
        b.addEventListener('click', () => { const it = items[+b.dataset.i]; closeOverlay(); it.run(); });
        b.addEventListener('mousemove', () => { if (sel !== +b.dataset.i) { sel = +b.dataset.i; paint(); } });
      });
      const on = $('.is-on', list); if (on) on.scrollIntoView({ block: 'nearest' });
    };
    input.addEventListener('input', () => { sel = 0; paint(); });
    input.addEventListener('keydown', (e) => {
      if (e.key === 'ArrowDown') { e.preventDefault(); sel = Math.min(items.length - 1, sel + 1); paint(); }
      else if (e.key === 'ArrowUp') { e.preventDefault(); sel = Math.max(0, sel - 1); paint(); }
      else if (e.key === 'Enter') { e.preventDefault(); const it = items[sel]; if (it) { closeOverlay(); it.run(); } }
    });
    paint();
    input.focus();
  }
  function shortcuts() {
    const rows = (list) => list.map(([l, k]) => `<div><span>${l}</span><kbd>${k}</kbd></div>`).join('');
    openOverlay(`<div class="dialog" role="dialog" aria-modal="true" aria-labelledby="kT" style="width:min(620px,100%)">
      <div style="display:flex;align-items:center;justify-content:space-between"><h2 id="kT">Keyboard shortcuts</h2><button type="button" class="icon-btn icon-btn--sm" data-act="close-overlay" aria-label="Close">${icon('x', 16)}</button></div>
      <div class="keys"><div><h3>Library</h3>${rows([['Search novels and actions', 'Ctrl K'], ['Paste a link', '/'], ['Switch theme', 'T'], ['Show shortcuts', '?'], ['Close or clear', 'Esc']])}</div>
      <div><h3>Novel reader</h3>${rows([['Previous / next chapter', '← →'], ['Text size', '− +'], ['Serif or sans', 'F'], ['Novel page', 'H'], ['Reader theme', 'Aa']])}</div>
      ${MG() ? `<div><h3>Manga reader</h3>${rows([['Turn page (pages modes)', '← →'], ['Next / previous chapter (strip)', '→ ←'], ['Strip, R→L, L→R, two pages', '1 2 3 4'], ['Back to series', 'Esc']])}</div>` : ''}</div></div>`);
  }
  function goAdd() {
    if (route().name !== 'library') { location.hash = '#/'; setTimeout(focusUrl, 50); } else focusUrl();
    const i = $('#novelUrl'); if (i) i.select();
  }

  // ================================================================ GLOBAL EVENTS
  document.addEventListener('click', async (e) => {
    const t = e.target.closest('[data-act]');
    if (!t) return;
    const act = t.dataset.act;
    const slug = t.dataset.slug;
    switch (act) {
      case 'paste':
        try { const v = await navigator.clipboard.readText(); if (v) { state.intake.url = v.trim(); if (state.intake.phase === 'error') state.intake.phase = 'idle'; renderIntake(); const i = $('#novelUrl'); if (i) i.value = state.intake.url; focusUrl(); } else focusUrl(); } catch (er) { focusUrl(); toast(state.platform === 'android' ? 'Long-press the field and choose Paste.' : 'Press Ctrl+V to paste the link.'); }
        break;
      case 'intake-clear': e.preventDefault(); if (state.intake.phase !== 'idle' && state.intake.search) closeFound(); else cancelIntake(); break;
      case 'intake-cancel': e.preventDefault(); closeFound(); break;
      case 'intake-start': startIntake(); break;
      case 'intake-open': setTimeout(cancelIntake, 0); break;
      case 'intake-update': { const s = state.intake.data && state.intake.data.existingSlug; closeFound(); if (s) updateNovel(s); break; }
      case 'search-get': lookup(t.dataset.url, true); break;
      case 'search-preview': openSiteWindow(t.dataset.url); break;
      case 'search-count': countChapters(t.dataset.url); break;
      case 'search-count-all': countGroup(t.dataset.key); break;
      case 'search-more': if (state.intake.search) { state.intake.search.more = true; renderIntake(); } break;
      case 'search-lang': {
        const l = t.dataset.lang, on = new Set(store.get('na-search-langs', []) || []);
        if (on.has(l)) on.delete(l); else on.add(l);
        store.set('na-search-langs', [...on]);
        const sr = state.intake.search;
        const searchedLang = sr && sr.result && (sr.result.sites || []).some((x) => x.language === l || (sr.result.groups || []).some((g) => g.hits.some((h) => h.language === l)));
        if (sr && sr.result && on.has(l) && !searchedLang && !(sr.busy || []).length) searchStage(state.intake.searchToken, 'foreign:' + l, foreignBusy([l]));
        else renderIntake();
        break;
      }
      case 'search-optin': { const s = state.intake.search; if (s && s.result) searchStage(state.intake.searchToken, 'optin', s.result.optInSites); break; }
      case 'site-window': openSiteWindow(t.dataset.url || (state.intake.data && state.intake.data.url) || ''); break;
      case 'job': api('JobAction', t.dataset.do, +t.dataset.id).catch((er) => toast(er.message, { tone: 'bad' })); break;
      case 'stop-checks': batch.on = false; t.dataset.ids.split(',').forEach((id) => api('JobAction', 'cancel', +id).catch(() => {})); break;
      case 'verify': verifySite(t.dataset.url); break;
      case 'search-again': {
        const sr = state.intake.search, token = state.intake.searchToken;
        const again = () => { if (sr && sr === state.intake.search) searchStage(token, 'site:' + t.dataset.id, [t.dataset.name]); };
        if (t.dataset.url) needVerify(t.dataset.url, again); else again();
        break;
      }
      case 'toggle-log': state.showLog = !state.showLog; renderJobsEverywhere(); break;
      case 'toggle-queue': state.showQueue = !state.showQueue; renderJobsEverywhere(); break;
      case 'retry-manga': if (MG()) window.Manga.retry(slug); break;
      case 'open-chapter': openChapter(slug, +t.dataset.n); break;
      case 'download-more': api('DownloadChapters', slug, { from: lastNumber(slug) + 1 }).catch((er) => toast(er.message, { tone: 'bad' })); break;
      case 'fill-gaps': {
        const d = state.novel, g = gapsOf(d);
        if (g.length) api('DownloadChapters', d.slug, { from: g[0].number, to: g[g.length - 1].number }).then(loadLibrary).catch((er) => toast(er.message, { tone: 'bad' }));
        break;
      }
      case 'hide-gaps': store.set('na-gaps-' + state.novel.slug, gapCount(state.novel)); paintNovel(); break;
      case 'go-back': api('GoBack', slug).then((ch) => { if (ch) location.href = `/library/${encodeURIComponent(slug)}/${ch}`; }).catch((er) => toast(er.message, { tone: 'bad' })); break;
      case 'drop-back': api('DropBack', slug).then(loadLibrary).catch((er) => toast(er.message, { tone: 'bad' })); break;
      case 'stop-backup': backupStopped = true; api('StopBackup').catch(() => {}); break;
      case 'update': updateNovel(slug); break;
      case 'retry': retryMissing(slug); break;
      case 'translate': translateNovel(slug); break;
      case 'catch-up': catchUp(); break;
      case 'epub': exportEpub(slug); break;
      case 'book-menu': e.preventDefault(); bookMenu(t, slug); break;
      case 'pronunciation': openPronunciation(t.dataset.slug); break;
      case 'cast': openCast(t.dataset.slug); break;
      case 'offline': openOffline(t.dataset.slug); break;
      case 'clear-book-audio': clearBookAudio(t.dataset.slug); break;
      case 'ls-toggle': {
        const ns = state.nowListening;
        if (ns && ns.active && window.NovelBridge) { if (ns.want) window.NovelBridge.listenPause(); else window.NovelBridge.listenPlay(); }
        break;
      }
      case 'ls-hide': store.set('na-ls-hide', t.dataset.at); paintListenStrip(); break;
      case 'novel-menu': novelMenu(t); break;
      case 'open-source': e.preventDefault(); if (state.novel && state.novel.url) openExternal(state.novel.url); break;
      case 'synopsis': state.synopsisOpen = !state.synopsisOpen; $('#synopsis').classList.toggle('is-open', state.synopsisOpen); t.textContent = state.synopsisOpen ? 'Less' : 'More'; break;
      case 'jump': { state.tocFilter = 'all'; state.tocQuery = ''; state.tocPage = null; const q = $('#tocQ'); if (q) q.value = ''; $$('[data-toc]').forEach((x) => x.setAttribute('aria-pressed', x.dataset.toc === 'all')); paintToc(); const row = $('#toc .is-current'); if (row) row.scrollIntoView({ behavior: 'smooth', block: 'center' }); break; }
      case 'toc-page': gotoTocPage(+t.dataset.page); break;
      case 'del-images': deleteImages(); break;
      case 'del-range': deleteRange(); break;
      case 'open-library': api('OpenLibraryFolder').catch(() => {}); break;
      case 'clear-audio': clearListeningAudio(); break;
      case 'backup': backup(); break;
      case 'restore': restore(); break;
      case 'shortcuts': shortcuts(); break;
      case 'wifi-setting': state.settingsAt = 'wifiOnly'; location.hash = '#/settings'; break;
      case 'close-overlay': closeOverlay(); break;
      case 'reading': readingDialog(); break;
      case 'focus-url': goAdd(); break;
      case 'clear-filters': state.filter = 'all'; state.status = 'any'; state.query = ''; $('#librarySearch').value = ''; store.set('na-filter', 'all'); renderShelf(); break;
    }
  });
  // Links into the reader must navigate in place (Wails & Android).
  document.addEventListener('click', (e) => {
    const a = e.target.closest('a[href]');
    if (!a || a.target === '_blank') return;
    const href = a.getAttribute('href');
    if (a.getAttribute('aria-disabled') === 'true') { e.preventDefault(); return; }
    if (href.startsWith('/library/')) { e.preventDefault(); location.href = href; }
  });

  // Header search filters the shelf.
  const search = $('#librarySearch');
  search.addEventListener('input', () => {
    state.query = search.value;
    if (route().name !== 'library') location.hash = '#/';
    else renderShelf();
  });
  search.addEventListener('keydown', (e) => { if (e.key === 'Escape') { search.value = ''; state.query = ''; renderShelf(); search.blur(); $('#searchBox').classList.remove('is-open'); } });
  search.addEventListener('blur', () => { if (!search.value) $('#searchBox').classList.remove('is-open'); });
  const searchToggle = $('#searchToggle');
  const mq = window.matchMedia('(max-width: 640px)');
  const syncSearch = () => { searchToggle.hidden = !mq.matches; };
  (mq.addEventListener ? mq.addEventListener('change', syncSearch) : mq.addListener(syncSearch));
  syncSearch();
  searchToggle.addEventListener('click', () => { $('#searchBox').classList.add('is-open'); search.focus(); });
  $('#themeBtn').addEventListener('click', cycleTheme);

  document.addEventListener('keydown', (e) => {
    const typing = ['INPUT', 'TEXTAREA', 'SELECT'].includes(document.activeElement && document.activeElement.tagName);
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') { e.preventDefault(); if (overlayClose) closeOverlay(); else palette(); return; }
    if (e.key === 'Escape') {
      if (menuState) { closeMenu(); return; }
      if (overlayClose) { closeOverlay(); return; }
      if ((state.intake.phase !== 'idle' || state.intake.search) && route().name === 'library') { stepBackIntake(); return; }
      return;
    }
    if (typing || e.ctrlKey || e.metaKey || e.altKey || overlayClose) return;
    if (e.key === '/') { e.preventDefault(); goAdd(); }
    else if (e.key === '?') { e.preventDefault(); shortcuts(); }
    else if (e.key === 't' || e.key === 'T') { e.preventDefault(); cycleTheme(); }
  });

  // ================================================================ BACKEND EVENTS
  // "3:40 PM" for a unix-ms time.
  function clock(ms) { return ms ? new Date(ms).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' }) : 'soon'; }
  function logLine(m) { const ts = new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' }); state.log.push(`${ts}  ${m}`); if (state.log.length > 400) state.log.splice(0, 100); }
  let hadNeeds = new Set();
  on('jobs', (snap) => {
    const before = state.jobs.jobs.map((j) => j.id).join();
    const wasChecking = state.novelSlug && checking(state.novelSlug);
    state.jobs = { jobs: snap.jobs || [], finished: snap.finished || [] };
    scheduleJobs();
    if (MG()) window.Manga.jobsChanged();
    if (before !== state.jobs.jobs.map((j) => j.id).join()) reloadSoon();
    if (route().name === 'novel' && state.novel && wasChecking !== checking(state.novelSlug)) paintNovel();
    // A site that has just asked for a check.
    const needs = state.jobs.jobs.filter((j) => j.state === 'needs');
    needs.filter((j) => !hadNeeds.has(j.id)).forEach((j) => {
      const name = hostOf(j.checkUrl) || 'A site';
      notify(`${name} needs you`, `Complete its check to continue${j.title ? ' with ' + niceTitle(j.title) : ''}.`);
      toast(`${name} needs you to continue`, { tone: 'warn', action: { label: 'Verify', fn: () => verifySite(j.checkUrl) }, timeout: 12000 });
    });
    hadNeeds = new Set(needs.map((j) => j.id));
    batchDone();
  });
  // A chapter was saved, or couldn't be: its row changes straight away.
  on('chapter', (c) => {
    logLine(`Ch. ${c.number} ${c.state === 'ok' ? 'saved' : c.state === 'gone' ? 'isn’t on the site' : c.state === 'locked' ? 'is paid on the site' : 'failed'}${c.title ? ' — ' + c.title : ''}${c.error ? ' (' + c.error + ')' : ''}`);
    const d = state.novel;
    if (d && d.slug === c.slug) {
      const row = (d.chapters || []).find((x) => x.id === c.id);
      if (row) {
        if (row.state !== 'ok' && c.state === 'ok') d.cleanCount += 1;
        Object.assign(row, { state: c.state, title: c.title, error: c.error || '', waiting: false, readerUrl: `/library/${c.slug}/${row.number}` });
        if (route().name === 'novel') paintToc();
      }
      reloadSoon();
    }
    const o = state.opening;
    if (o && o.slug === c.slug && o.number === c.number) {
      state.opening = null;
      const here = route().name === 'novel' && route().slug === c.slug && !overlayClose;
      if (c.state !== 'ok') toast(`Chapter ${num(c.number)} couldn’t be opened. ${c.error || ''}`, { tone: 'bad' });
      else if (here) o.go();
      else toast(`Chapter ${num(c.number)} is ready`, { tone: 'ok', action: { label: 'Read', fn: o.go } });
      if (here) paintToc();
    }
  });
  on('status', (d) => { if (d.message) logLine(d.message); });
  on('checked', (d) => { reloadSoon(); if (!batchChecked(d)) checkedMessage(d); });
  on('downloaded', (d) => {
    const r = d.result || {};
    reloadSoon();
    if (!r.saved) return;
    chime();
    const what = r.found ? plural(r.saved, 'new chapter') : `${plural(r.saved, 'chapter')} saved`;
    notify(r.found ? `${niceTitle(d.title)}: ${what}` : `${niceTitle(d.title)} is ready`, r.found ? 'Ready to read offline.' : `${what} for offline reading.`);
    if (route().name !== 'library' && !(route().name === 'novel' && route().slug === d.slug)) toast(`${niceTitle(d.title)}: ${what}`, { tone: 'ok', action: { label: 'Open', fn: () => { location.hash = `#/novel/${encodeURIComponent(d.slug)}`; } } });
  });
  on('edits', () => reloadSoon());
  on('library', (d) => {
    reloadSoon();
    if (d.deleted && route().name === 'novel' && route().slug === d.slug) goBackPage();
  });
  on('backup', (d) => { if (backupListener) backupListener(d); });
  // The background translator finished a chapter: refresh the open novel
  // page now and then (not on every chapter).
  let trTimer = 0;
  on('translated', (d) => {
    if (trTimer || route().name !== 'novel' || state.novelSlug !== d.slug) return;
    trTimer = setTimeout(() => { trTimer = 0; if (route().name === 'novel' && state.novelSlug === d.slug) loadNovel(d.slug, true); }, 4000);
  });

  // ================================================================ BRIDGE
  // manga.js reuses the shell's helpers instead of copying them.
  window.NA = {
    api, on, esc, num, plural, mb, ago, icon, spinner, toast, savedFileToast, notify, chime, morph, sleep,
    openOverlay, closeOverlay, confirmDialog, openMenu, closeMenu, coverHTML, toneOf, niceTitle,
    store, state, route, render, renderShelf, openSiteWindow, openExternal, goAdd, MARK, LOGO,
    isOverlayOpen: () => !!overlayClose,
    needVerify, batchChecked, goBackPage, reloadSoon, confirm: confirmDialog,
    // Paste a link into the Add box and look it up (Sites page examples).
    addLink: (u) => {
      if (route().name !== 'library') location.hash = '#/';
      setTimeout(() => { state.intake.url = u; lookup(u); window.scrollTo({ top: 0, behavior: 'smooth' }); }, 40);
    },
  };
  if (window.Manga) window.Manga.init(window.NA);

  // ================================================================ START
  async function start() {
    applyTheme(state.settings.theme);
    // A running download is drawn above the shelf. Fetch it before the first
    // paint (briefly) so the cached shelf doesn't jump down when it arrives.
    const activity = loadActivity();
    if (route().name === 'library') await Promise.race([activity, sleep(400)]);
    render();
    try { state.canListen = state.platform === 'desktop' || !!(await api('GetVoices')); } catch (e) { state.canListen = false; }
    document.documentElement.dataset.platform = state.platform;
    await Promise.all([activity, loadLibrary()]);
    if (route().name === 'library') { const u = $('#novelUrl'); if (state.intake.phase === 'idle' && !(u && (u.value || document.activeElement === u))) renderIntake(); }
    else if (route().name === 'settings') render();
  }
  window.addEventListener('focus', () => { if (route().name === 'library') loadLibrary(); });
  start();
})();

// ---------------------------------------------------------------- pronunciation
// How names are said when listening, per novel: the novel's own list, and
// names the detector thinks need a check. Play speaks the respelling in the
// narrator's voice; saving re-renders only chapters that contain the name.
(function () {
  const NA = window.NA;
  if (!NA) return;
  let sayAudio = null;
  function play(text, btn) {
    if (!text) return;
    if (sayAudio) sayAudio.pause();
    const a = new Audio('/library/_listen/say?text=' + encodeURIComponent(text));
    sayAudio = a;
    const label = btn.innerHTML;
    btn.disabled = true;
    const done = () => { btn.disabled = false; btn.innerHTML = label; };
    a.addEventListener('ended', done);
    a.addEventListener('error', () => { done(); NA.toast('Couldn’t play it. Is the voice downloaded?', { tone: 'bad' }); });
    a.play().catch(done);
  }
  window.openPronunciation = async function (slug) {
    const { esc, api, toast, openOverlay, icon, num, novelBySlug } = Object.assign({}, NA, { novelBySlug: (s) => NA.state.novels.find((n) => n.slug === s) });
    const n = novelBySlug(slug);
    const dlg = openOverlay(`<div class="dialog pron" role="dialog" aria-modal="true" aria-labelledby="prT">
      <div style="display:flex;align-items:center;justify-content:space-between;gap:12px"><h2 id="prT">How names are said</h2><button type="button" class="icon-btn icon-btn--sm" data-act="close-overlay" aria-label="Close">${icon('x', 16)}</button></div>
      <p class="muted" style="font-size:13px;margin:-4px 0 0">Spell a name the way it sounds (“Xiao” → “Shyow”). It’s used in ${esc(n ? NA.niceTitle(n.title) : 'this novel')}; chapters with that name are made again.</p>
      <form class="pron__add"><input class="input" name="term" placeholder="Name as written" aria-label="Name as written" autocomplete="off">
        <input class="input" name="say" placeholder="Say it like" aria-label="Say it like" autocomplete="off">
        <button type="button" class="btn btn--md" data-pr="play-add">${icon('play', 14)} Play</button><button type="submit" class="btn btn--primary btn--md">Add</button></form>
      <div class="pron__lists" aria-live="polite"><p class="muted">${NA.spinner ? NA.spinner(16) : ''} Looking through the chapters…</p></div>
      <div class="dialog__foot">${n && n.lastRead ? `<a class="btn btn--link" href="/library/${encodeURIComponent(slug)}/${n.lastRead}?spoken=1">See chapter ${num(n.lastRead)} as spoken</a>` : ''}<span class="spacer" style="flex:1"></span><button type="button" class="btn btn--primary" data-act="close-overlay">Done</button></div></div>`, { label: 'How names are said' });
    const lists = dlg.querySelector('.pron__lists');
    const row = (term, say, extra, kind) => `<div class="pron__row" data-term="${esc(term)}">
        <b title="${esc(term)}">${esc(term)}</b>${extra ? `<span class="muted">${esc(extra)}</span>` : '<span></span>'}
        <input class="input" value="${esc(say || '')}" placeholder="Say it like" aria-label="How to say ${esc(term)}">
        <button type="button" class="btn btn--ghost btn--md" data-pr="play" aria-label="Play ${esc(term)}">${icon('play', 14)}</button>
        <button type="button" class="btn btn--md" data-pr="${kind}">${kind === 'remove' ? 'Remove' : 'Save'}</button></div>`;
    const paint = (p) => {
      const mine = p.entries || [];
      const review = (p.review || []).filter((c) => !mine.some((e) => e.term.toLowerCase() === c.term.toLowerCase()));
      lists.innerHTML = (mine.length ? `<h3>Your list</h3>${mine.map((e) => row(e.term, e.respell, '', 'remove')).join('')}` : '')
        + (review.length ? `<h3>Names to check</h3><p class="muted" style="font-size:13px;margin:0 0 6px">Found in the chapters. Play to hear how the narrator says it now; fix it if it’s wrong.</p>${review.map((c) => row(c.term, c.respell, `${num(c.count)}×`, 'save')).join('')}` : '')
        + (!mine.length && !review.length ? '<p class="muted">No names to check. Add one above if the narrator says something wrong.</p>' : '');
    };
    const save = async (term, say) => {
      try { const p = await api('SavePronunciation', slug, term, say); toast(say ? `“${term}” saved` : `“${term}” removed`, { tone: 'ok' }); return p; }
      catch (err) { toast(err.message, { tone: 'bad' }); return null; }
    };
    let current = { entries: [], review: [] };
    try { current = await api('GetPronunciations', slug); paint(current); } catch (err) { lists.innerHTML = `<p class="muted">${esc(err.message)}</p>`; }
    dlg.querySelector('.pron__add').addEventListener('submit', async (e) => {
      e.preventDefault();
      const f = e.target, term = f.term.value.trim(), say = f.say.value.trim();
      if (!term || !say) { toast('Type the name and how to say it.'); return; }
      const p = await save(term, say);
      if (p) { current.entries = p.entries; paint(current); f.reset(); }
    });
    dlg.addEventListener('click', async (e) => {
      const b = e.target.closest('[data-pr]');
      if (!b) return;
      if (b.dataset.pr === 'play-add') { const f = dlg.querySelector('.pron__add'); play(f.say.value.trim() || f.term.value.trim(), b); return; }
      const r = b.closest('.pron__row');
      const term = r.dataset.term, input = r.querySelector('input');
      if (b.dataset.pr === 'play') { play(input.value.trim() || term, b); return; }
      const say = b.dataset.pr === 'remove' && !input.value.trim() ? '' : (b.dataset.pr === 'remove' ? '' : input.value.trim());
      if (b.dataset.pr === 'save' && !say) { toast('Type how to say it first.'); return; }
      const p = await save(term, say);
      if (p) { current.entries = p.entries; paint(current); }
    });
    dlg.addEventListener('change', async (e) => {
      // Editing a saved entry saves it when the field is left.
      const r = e.target.closest('.pron__row');
      if (!r || r.querySelector('[data-pr="remove"]') === null || !e.target.value.trim()) return;
      const p = await save(r.dataset.term, e.target.value.trim());
      if (p) current.entries = p.entries;
    });
  };
})();

// ---------------------------------------------------------------- cast
// Voices for a novel's characters (full cast): who speaks, how often, and
// a voice each, picked automatically or chosen. Play reads one of their
// own lines in that voice.
(function () {
  const NA = window.NA;
  if (!NA) return;
  let audio = null;
  window.openCast = async function (slug) {
    const { esc, api, toast, openOverlay, icon, num } = NA;
    const n = NA.state.novels.find((x) => x.slug === slug);
    const dlg = openOverlay(`<div class="dialog pron cast" role="dialog" aria-modal="true" aria-labelledby="caT">
      <div style="display:flex;align-items:center;justify-content:space-between;gap:12px"><h2 id="caT">Cast</h2><button type="button" class="icon-btn icon-btn--sm" data-act="close-overlay" aria-label="Close">${icon('x', 16)}</button></div>
      <p class="muted cast__mode" style="font-size:13px;margin:-4px 0 0"></p>
      <div class="pron__lists" aria-live="polite"><p class="muted">Finding who speaks in ${esc(n ? NA.niceTitle(n.title) : 'this novel')}…</p></div>
      <div class="dialog__foot"><span class="spacer" style="flex:1"></span><button type="button" class="btn btn--primary" data-act="close-overlay">Done</button></div></div>`, { label: 'Cast' });
    const lists = dlg.querySelector('.pron__lists');
    let cast;
    const voiceOptions = (cur, auto) => {
      const groups = {};
      cast.voices.forEach((v) => { (groups[v.group] = groups[v.group] || []).push(v); });
      return `<option value="" ${!cur ? 'selected' : ''}>Auto (${esc(auto || 'narrator')})</option>` + Object.keys(groups).map((g) => `<optgroup label="${esc(g)}">${groups[g].map((v) => `<option value="${esc(v.name)}" ${v.name === cur ? 'selected' : ''}>${esc(v.name)}</option>`).join('')}</optgroup>`).join('');
    };
    const gender = (g) => (g === 'f' ? 'she' : g === 'm' ? 'he' : '');
    const paint = () => {
      const mode = dlg.querySelector('.cast__mode');
      mode.textContent = !cast.usable ? 'Character voices need the Phonon voice (Settings → Listening).'
        : cast.mode === 'full' ? 'Full cast is on: characters speak in these voices. Changing one makes again only the chapters where they speak.'
        : 'These voices are used when Settings → Listening → Who speaks is Full cast.';
      lists.innerHTML = cast.characters.length ? cast.characters.map((c) => `<div class="pron__row" data-key="${esc(c.key)}" data-sample="${esc(c.sample || '')}">
          <b title="${esc(c.name)}">${esc(c.name)}</b><span class="muted">${num(c.lines)} line${c.lines === 1 ? '' : 's'}${gender(c.gender) ? ' · ' + gender(c.gender) : ''}</span>
          <select class="select" aria-label="Voice for ${esc(c.name)}" ${cast.usable ? '' : 'disabled'}>${voiceOptions(c.voice, c.auto)}</select>
          <button type="button" class="btn btn--ghost btn--md" data-ca="play" aria-label="Play ${esc(c.name)}" ${cast.usable ? '' : 'disabled'}>${icon('play', 14)}</button><span></span></div>`).join('')
        : '<p class="muted">No speakers found yet: lines are given to a character when the text says who speaks ("…," said Alex).</p>';
    };
    try { cast = await api('GetCast', slug); paint(); } catch (err) { lists.innerHTML = `<p class="muted">${esc(err.message)}</p>`; return; }
    dlg.addEventListener('change', async (e) => {
      const r = e.target.closest('.pron__row');
      if (!r || e.target.tagName !== 'SELECT') return;
      try { cast = await api('SaveCast', slug, r.dataset.key, e.target.value); paint(); toast('Voice saved', { tone: 'ok' }); }
      catch (err) { toast(err.message, { tone: 'bad' }); }
    });
    dlg.addEventListener('click', (e) => {
      const b = e.target.closest('[data-ca="play"]');
      if (!b) return;
      const r = b.closest('.pron__row');
      const c = cast.characters.find((x) => x.key === r.dataset.key);
      const voice = r.querySelector('select').value || (c && c.auto) || '';
      const text = r.dataset.sample || ((c && c.name) ? `I am ${c.name}.` : 'Hello.');
      if (audio) audio.pause();
      audio = new Audio('/library/_listen/say?text=' + encodeURIComponent(text) + '&voice=' + encodeURIComponent(voice));
      b.disabled = true;
      const done = () => { b.disabled = false; };
      audio.addEventListener('ended', done);
      audio.addEventListener('error', () => { done(); toast('Couldn’t play that voice.', { tone: 'bad' }); });
      audio.play().catch(done);
    });
  };
})();

// ---------------------------------------------------------------- offline
// Prepare a novel's next chapters for listening without making them on the
// spot (a flight, a phone that only just keeps up). They're kept outside
// the normal audio limit until heard or removed.
(function () {
  const NA = window.NA;
  if (!NA) return;
  let timer = 0;
  window.openOffline = async function (slug) {
    const { esc, api, toast, openOverlay, icon, mb, plural } = NA;
    const dlg = openOverlay(`<div class="dialog" role="dialog" aria-modal="true" aria-labelledby="ofT">
      <div style="display:flex;align-items:center;justify-content:space-between;gap:12px"><h2 id="ofT">Listen offline</h2><button type="button" class="icon-btn icon-btn--sm" data-act="close-overlay" aria-label="Close">${icon('x', 16)}</button></div>
      <p class="muted" style="font-size:13px;margin:-4px 0 0">Makes the next chapters now, so they play straight away and at any speed. They’re kept until you’ve heard them or remove them.</p>
      <div class="offline__body" aria-live="polite"><p class="muted">Checking…</p></div>
      <div class="dialog__foot"><span class="spacer" style="flex:1"></span><button type="button" class="btn btn--primary" data-act="close-overlay">Done</button></div></div>`,
      { label: 'Listen offline', onClose: () => clearTimeout(timer) });
    const body = dlg.querySelector('.offline__body');
    const paint = (o) => {
      const busy = o.queued.length > 0;
      const pct = busy ? o.ready / (o.ready + o.queued.length) : 1;
      body.innerHTML = `${o.ready || busy ? `<div class="set-row"><span class="set-row__txt"><b>${plural(o.ready, 'chapter')} ready${o.ready ? ` · ${esc(mb(o.readyBytes))}` : ''}</b>
          <span>${busy ? `Preparing ${plural(o.queued.length, 'more chapter')}${o.rendering ? ` (now chapter ${o.rendering})` : ''}… it carries on in the background.` : 'Ready to listen without waiting.'}</span>
          ${busy ? `<span class="bar" style="width:min(320px,100%);margin-top:6px"><i style="--p:${pct}"></i></span>` : ''}</span>
          <button type="button" class="btn btn--ghost btn--md" data-of="remove">${busy ? 'Stop' : 'Remove'}</button></div>` : ''}
        <h3 style="font-size:13px;font-weight:600;color:var(--muted);margin:12px 0 6px">Prepare from chapter ${o.from}</h3>
        <div style="display:flex;gap:8px;flex-wrap:wrap">${o.estimates.map((n, i) => `<button type="button" class="btn btn--md" data-of="prep" data-n="${n}">Next ${n} · ~${esc(mb(o.estBytes[i]))}</button>`).join('') || '<span class="muted">No chapters to prepare.</span>'}</div>
        <p class="muted" style="font-size:12px;margin-top:10px">Offline audio uses ${esc(mb(o.usedBytes))} of ${esc(mb(o.budgetBytes))}.</p>`;
      clearTimeout(timer);
      if (busy && document.body.contains(dlg)) timer = setTimeout(refresh, 2500);
    };
    const refresh = async () => { try { paint(await api('GetOffline', slug)); } catch (e) { body.innerHTML = `<p class="muted">${esc(e.message)}</p>`; } };
    await refresh();
    dlg.addEventListener('click', async (e) => {
      const b = e.target.closest('[data-of]');
      if (!b) return;
      try {
        if (b.dataset.of === 'prep') { paint(await api('PrepareOffline', slug, Number(b.dataset.n))); toast('Preparing chapters for offline listening', { tone: 'ok' }); }
        else { paint(await api('RemoveOffline', slug)); toast('Offline audio released', { tone: 'ok' }); }
      } catch (err) { toast(err.message, { tone: 'bad' }); }
    });
  };
})();
