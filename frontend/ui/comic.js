// The manga reader: one long strip, or pages. It's dark in every theme.
//
// Only pictures near the page you're on are kept, so a long chapter uses no
// more memory than a short one. Pages turn at once, with no animation.
(function () {
  'use strict';
  const { $, $$, el, esc, set, attr, icon, taps, data, store, say, oops, manga, num, clamp } = Ink;

  const MODES = [['strip', 'Strip'], ['rtl', 'Right to left'], ['ltr', 'Left to right'], ['spread', 'Two pages']];
  const NEAR = 4200, FAR = 9000; // in a strip, pixels away that pictures are loaded, and let go
  const LINE = 0.25; // the page at this part of the screen is the one you're on
  const EDGE = 28; // pixels at each side left for Android's Back gesture
  const MOST = 4; // how far it zooms in

  let R = null; // the open reader
  let asked = 0;

  function open(slug) {
    const id = 'manga/' + slug;
    const root = el(`<section class="cm push" aria-label="Manga">
      <div class="cm-view scroll" tabindex="-1"><div class="cm-pages"></div><div class="rd-end cm-end"></div></div>
      <div class="cm-wait" role="status" hidden></div>
      <button type="button" class="ib cm-side" data-do="left">${icon('back')}</button><button type="button" class="ib cm-side" data-do="right">${icon('next')}</button>
      <div class="cm-keys"><button type="button" data-do="before">Previous page</button><button type="button" data-do="bars">Show or hide the controls</button><button type="button" data-do="after">Next page</button></div>
      <div class="rd-top fade" hidden><button type="button" class="ib" aria-label="Back" data-do="close">${icon('back')}</button><div class="grow"><b class="cut"></b><small class="cut"></small></div><button type="button" class="ib" aria-label="Contents" data-do="contents">${icon('list')}</button></div>
      <div class="cm-low fade" hidden>
        <div class="backline" hidden><button type="button" class="text" data-do="go-back"></button><button type="button" class="ib" aria-label="Stay here and close this" data-do="drop-back">${icon('x')}</button></div>
        <div class="cm-at"><button type="button" class="ib" aria-label="Previous chapter" data-do="prev">${icon('back')}</button><input type="range" aria-label="Page" min="1" step="1"><button type="button" class="ib" aria-label="Next chapter" data-do="next">${icon('next')}</button></div>
        <div class="cm-wide"><span class="grow">Width</span><button type="button" class="ib" aria-label="Narrower" data-do="narrow">${icon('minus')}</button><output aria-live="polite"></output><button type="button" class="ib" aria-label="Wider" data-do="widen">${icon('plus')}</button></div>
        <div class="cm-modes" role="group" aria-label="Reading mode">${MODES.map((m) => `<button type="button" data-do="mode" data-k="${m[0]}">${m[1]}</button>`).join('')}</div></div></section>`);
    const view = $('.cm-view', root), box = $('.cm-pages', root), end = $('.cm-end', root), waitEl = $('.cm-wait', root);
    const top = $('.rd-top', root), low = $('.cm-low', root), slider = $('input', low);

    let v = null; // the chapter
    let wait = null; // or the one being downloaded: { key, number, title, error }
    let mode = 'strip', page = 0, part = 0; // the page you're on, and how far down it
    let past = false; // after the last page, with pages
    let zoom = 1, wide = clamp(store.get('ink-comic-width', 100), 50, 100);
    let bars = false, closed = false, read = false;
    let getting = 0, getError = ''; // the next chapter, downloading from the end
    let sizes = []; // each page's height for its width
    let tops = [0], laid = ''; // a strip's pages, and the screen they're laid out for
    let groups = []; // pages shown together
    const shown = new Map(); // page -> its place on the screen
    const frames = new Map(); // pages shown together -> what holds them
    const bad = new Map(); // page -> { busy, tries }
    const fresh = new Map(); // page -> how many times it's been loaded again
    const book = () => data.details.get(id) || Ink.book('manga', slug) || { title: v ? Ink.nice(v.series) : '', slug, kind: 'manga', chapters: [] };
    const chapter = (key) => (book().chapters || []).find((c) => c.key === key);
    const strip = () => mode === 'strip';

    // ---- your place, saved in order
    let chain = Promise.resolve(), pending = null, timer = 0;
    const queue = (fn) => { chain = chain.then(fn).catch((e) => console.error(e)); return chain; };
    function flush() {
      clearTimeout(timer);
      timer = 0;
      const p = pending;
      pending = null;
      return p ? queue(() => manga('SetReading', slug, p[0], p[1])) : chain;
    }
    function save() {
      if (!v || wait) return;
      pending = [v.key, page];
      if (!timer) timer = setTimeout(flush, 600);
    }
    function markRead() {
      if (read || !v || !v.pages.length) return;
      read = true;
      const key = v.key, c = chapter(key);
      if (c) { c.read = true; c.new = false; Ink.emit('detail', id); }
      queue(() => manga('MarkRead', slug, [key], true)).then(() => Ink.changed(id));
      paintEnd();
    }

    // ---- laying the pages out
    const ratio = (i) => sizes[i] || 1.45;
    const two = () => mode === 'spread' && view.clientWidth > view.clientHeight;
    function group() {
      groups = [];
      for (let i = 0; i < v.pages.length; i++) {
        // A page that's wider than it's tall is already two.
        const pair = two() && ratio(i) > 1 && i + 1 < v.pages.length && ratio(i + 1) > 1;
        groups.push(pair ? [i, i + 1] : [i]);
        if (pair) i += 1;
      }
    }
    const groupAt = (i) => Math.max(0, groups.findIndex((g) => g.includes(i)));
    // Lays it all out, without moving to anywhere.
    function lay() {
      const w = view.clientWidth, h = view.clientHeight;
      if (!w || !h || !v || wait) return false;
      laid = `${w}x${h}`;
      attr(root, 'data-mode', strip() ? 'strip' : 'pages');
      root.classList.toggle('zoomed', zoom > 1);
      end.style.width = w + 'px';
      if (strip()) {
        const pw = Math.round((w * wide * zoom) / 100);
        box.style.cssText = `width:${pw}px`;
        tops = [0];
        v.pages.forEach((_, i) => { tops.push(tops[i] + Math.round(pw * ratio(i))); });
        v.pages.forEach((_, i) => {
          let p = shown.get(i);
          if (!p) { p = make(i); shown.set(i, p); }
          if (p.parentNode !== box || box.children[i] !== p) box.insertBefore(p, box.children[i] || null);
          p.style.cssText = `height:${tops[i + 1] - tops[i]}px`;
        });
        near();
      } else {
        // The pages either side are drawn too, just off the screen, each in
        // a layer of its own. Unpacking a picture and drawing it takes a
        // phone 100 to 300 ms, so a turn only moves what's already drawn.
        group();
        const at = groupAt(page), wideBy = innerWidth >= 700 ? wide / 100 : 1;
        const near1 = groups.slice(Math.max(0, at - 1), at + 3), names = near1.map((g) => g.join()), keep = new Set([].concat(...near1));
        shown.forEach((p, i) => { if (!keep.has(i)) { empty(p); p.remove(); shown.delete(i); } });
        frames.forEach((f, k) => { if (!names.includes(k)) { f.remove(); frames.delete(k); } });
        near1.forEach((g) => {
          const away = groups.indexOf(g) - at, k = g.join();
          let f = frames.get(k);
          if (!f) { f = el('<div class="cm-frame"></div>'); frames.set(k, f); box.appendChild(f); }
          const tall = Math.min(h, w / g.reduce((t, i) => t + 1 / ratio(i), 0)) * wideBy * (away ? 1 : zoom);
          if (!away) {
            const across = g.reduce((t, i) => t + tall / ratio(i), 0);
            box.style.cssText = `width:${Math.max(w, Math.floor(across))}px;height:${Math.max(h, Math.floor(tall))}px`;
          }
          g.forEach((i) => {
            let p = shown.get(i);
            if (!p) { p = make(i); shown.set(i, p); }
            if (p.parentNode !== f) f.appendChild(p);
            const css = `width:${Math.floor(tall / ratio(i))}px;height:${Math.floor(tall)}px`;
            if (p.size !== css) { p.size = css; p.style.cssText = css; }
            fill(p);
          });
          // The first of two is on the right. Zoomed in, only it is there.
          f.style.flexDirection = mode === 'ltr' ? 'row' : 'row-reverse';
          f.style.display = away && zoom > 1 ? 'none' : '';
        });
        place();
      }
      box.hidden = past;
      end.hidden = !strip() && !past;
      return true;
    }
    // Puts each group of pages where it is from the one you're on.
    function place() {
      const at = groupAt(page);
      frames.forEach((f, k) => {
        const away = groups.findIndex((g) => g.join() === k) - at;
        f.style.transform = `translateX(${away * 100}%)`;
        attr(f, 'aria-hidden', away ? 'true' : null);
      });
    }
    const line = () => view.scrollTop + view.clientHeight * LINE;
    function find() { // where you are in a strip
      const y = view.scrollTop;
      let i = 0;
      while (i < v.pages.length - 1 && tops[i + 1] <= y) i += 1;
      const height = tops[i + 1] - tops[i];
      return [i, height ? clamp((y - tops[i]) / height, 0, 1) : 0];
    }
    let spot = [0, 0], preparing = 0;
    function put() { // goes back to it
      if (strip()) view.scrollTop = tops[spot[0]] + (tops[spot[0] + 1] - tops[spot[0]]) * spot[1];
      near();
    }
    function relay() { if (lay()) { put(); paintAt(); } }
    function goTo(i, how) {
      page = clamp(i, 0, Math.max(0, v.pages.length - 1));
      const ready = how === 'turn' && !strip() && !past && zoom === 1 && frames.has((groups[groupAt(page)] || []).join());
      past = false;
      spot = [page, 0];
      if (!strip()) zoom = 1;
      clearTimeout(preparing);
      if (ready) {
        // The page is shown first. Getting others ready would hold it up.
        place();
        preparing = setTimeout(() => { if (!closed && v && !wait && !strip()) lay(); }, 80);
      } else if (lay()) { if (strip()) put(); else view.scrollTop = view.scrollLeft = 0; }
      paintAt();
      if (how !== 'open') { save(); seen(); }
    }
    function seen() { // the last page has been reached
      if (!strip() && !past && groups.length > 0 && groupAt(page) === groups.length - 1) markRead();
    }

    // ---- pictures
    function make(i) {
      const p = el('<div class="cm-page"></div>');
      p.page = i;
      return p;
    }
    function empty(p) {
      const img = $('img', p);
      if (img) { img.onload = img.onerror = null; img.removeAttribute('src'); }
      p.replaceChildren();
      p.now = '';
    }
    function fill(p) {
      const i = p.page, b = bad.get(i), src = v.pages[i];
      const now = b ? `bad ${b.busy ? 'busy' : b.tries}` : src ? `${src}?r=${fresh.get(i) || 0}` : 'lost';
      if (p.now === now) return;
      empty(p);
      p.now = now;
      if (b || !src) { p.appendChild(trouble(i, b)); return; }
      const img = new Image();
      img.alt = `Page ${i + 1} of ${v.pages.length}`;
      img.decoding = strip() ? 'async' : 'sync';
      img.draggable = false;
      img.onload = () => {
        const r = img.naturalWidth ? img.naturalHeight / img.naturalWidth : 0;
        p.classList.add('in');
        if (r && Math.abs(r - ratio(i)) > 0.005) { sizes[i] = r; relay(); }
      };
      img.onerror = () => {
        tried.set(i, (tried.get(i) || 0) + 1);
        bad.set(i, { busy: false, tries: tried.get(i) });
        if (p.isConnected) fill(p);
      };
      p.classList.remove('in');
      img.src = fresh.get(i) ? now : src;
      p.appendChild(img);
    }
    const tried = new Map(); // page -> how many times it couldn't be shown
    function trouble(i, b) {
      const lost = !v.pages[i], n = num(i + 1);
      const text = b && b.busy ? `Downloading page ${n}…` : lost ? `Page ${n} is missing from this device` : `Page ${n} couldn’t load`;
      return el(`<div class="cm-bad" role="status"><div><p>${b && b.busy ? icon('spin', 'spin') : ''}${esc(text)}</p>${b && b.busy ? '' : `${lost ? '' : `<button type="button" class="btn main" data-do="again" data-i="${i}">Try again</button>`}
        ${lost || (b && b.tries > 1) ? `<button type="button" class="btn${lost ? ' main' : ''}" data-do="page" data-i="${i}">Download page again</button>` : ''}`}</div></div>`);
    }
    function refill(i) { const p = shown.get(i); if (p && (!strip() || p.childNodes.length)) fill(p); }
    async function getPage(i, mobile) { // one page, from the site
      const key = v.key, here = () => !closed && v && v.key === key;
      if (!data.online) { say('You’re offline'); return; }
      bad.set(i, { busy: true, tries: tried.get(i) || 0 });
      refill(i);
      let r = null;
      try { r = await manga('DownloadPage', slug, key, i + 1, !!mobile); } catch (e) { if (here()) oops(e); }
      if (!here()) return;
      if (r && r.status === 'saved') {
        bad.delete(i);
        tried.delete(i);
        fresh.set(i, (fresh.get(i) || 0) + 1);
        await renew();
        return;
      }
      if (v.pages[i]) bad.set(i, { busy: false, tries: Math.max(2, tried.get(i) || 0) }); else bad.delete(i);
      refill(i);
      if (r && r.status === 'check') say('The site asks you to verify', ['Verify', async () => { if (await Ink.verify(r.checkUrl) && here()) getPage(i, mobile); }]);
      if (r && r.status === 'mobile' && await useMobile('page') && here()) getPage(i, true);
    }
    // The files may have changed: shows them as they are now.
    async function renew() {
      const key = v && !wait ? v.key : 0;
      if (!key) return;
      let next;
      try { next = await manga('Chapter', slug, key); } catch (e) { return; }
      if (closed || wait || !v || v.key !== key || !next.pages.length) return;
      const same = next.pages.length === v.pages.length;
      Object.assign(v, { pages: next.pages, dims: next.dims, nextKey: next.nextKey, nextSaved: next.nextSaved, prevKey: next.prevKey });
      readSizes();
      if (!same) { clearPages(); page = Math.min(page, v.pages.length - 1); spot = [page, 0]; }
      relay();
      shown.forEach((p) => { if (p.childNodes.length) fill(p); });
      paintAll();
    }
    function readSizes() { sizes = v.pages.map((_, i) => { const [w, h] = (v.dims && v.dims[i]) || [0, 0]; return w && h ? h / w : sizes[i] || 0; }); }
    function clearPages() {
      shown.forEach(empty);
      shown.clear();
      bad.clear();
      fresh.clear();
      tried.clear();
      frames.clear();
      box.replaceChildren();
    }
    // In a strip, loads what's near, and lets go of what's far.
    function near() {
      if (!strip() || !v || wait) return;
      const a = view.scrollTop, b = a + view.clientHeight;
      shown.forEach((p, i) => {
        const gap = Math.max(tops[i] - b, a - tops[i + 1]);
        if (gap < NEAR) fill(p); else if (gap > FAR && p.childNodes.length) empty(p);
      });
    }
    view.addEventListener('scroll', () => {
      if (closed || !v || wait || !strip() || pinch) return;
      if (laid !== `${view.clientWidth}x${view.clientHeight}`) return; // being turned
      spot = find();
      const y = line(), last = v.pages.length - 1;
      let i = 0;
      while (i < last && tops[i + 1] <= y) i += 1;
      const bottom = view.scrollTop + view.clientHeight;
      if (bottom >= tops[last + 1] - 2 && view.scrollTop > 0) { i = last; markRead(); }
      near();
      if (i !== page) { page = i; save(); paintAt(); }
    }, { passive: true });

    // ---- the next and previous page
    function turn(step) {
      if (!v || wait) return;
      if (strip()) { view.scrollTop += step * view.clientHeight * 0.85; return; }
      if (past) {
        if (step < 0) { past = false; goTo(page); } else if (v.nextKey && v.nextSaved) move(1);
        return;
      }
      const at = groupAt(page) + step;
      if (at < 0) { before(); return; }
      if (at >= groups.length) {
        past = true;
        zoom = 1;
        markRead();
        lay();
        view.scrollTop = view.scrollLeft = 0;
        paintAt();
        return;
      }
      goTo(groups[at][0], 'turn');
    }
    // From the first page, to the last page of the chapter before.
    function before() {
      if (!v.prevKey) { say('This is the first page'); return; }
      const c = chapter(v.prevKey), key = v.prevKey, go = () => look(slug, key, { last: true });
      if (c && c.state !== 'ok') say(`Ch. ${num(c.number)} isn’t saved`, ['Download and read', go]);
      else go();
    }
    async function move(step) {
      const from = wait || v, l = book().chapters || [], at = l.findIndex((c) => c.key === from.key);
      const to = wait ? (l[at + step] || {}).key : step < 0 ? v.prevKey : v.nextKey;
      if (!to) { say(step < 0 ? 'This is the first chapter' : 'You’re at the latest chapter'); return; }
      let skipped = false;
      if (step > 0 && !wait) {
        if (strip() ? view.scrollHeight <= view.clientHeight + 8 : past || groupAt(page) === groups.length - 1) markRead();
        const c = chapter(from.key);
        skipped = !read && !(c && c.read);
      }
      const key = from.key, n = from.number;
      if (await look(slug, to) && skipped) say(`Ch. ${num(n)} isn’t marked read`, ['Mark read', () => queue(() => manga('MarkRead', slug, [key], true)).then(() => Ink.changed(id))]);
    }
    async function setMode(m) {
      if (!v || wait || m === mode) return;
      mode = v.readMode = m;
      zoom = 1;
      shown.forEach(empty);
      shown.clear();
      frames.clear();
      box.replaceChildren();
      queue(() => manga('SetReadMode', slug, m));
      goTo(page);
      paintAll();
      if (m === 'spread' && !two()) say(Ink.desktop ? 'Make the window wider to see two pages' : 'Turn your phone to see two pages');
    }
    function setWide(to) {
      to = clamp(to, 50, 100);
      if (to === wide) return;
      wide = to;
      store.set('ink-comic-width', wide);
      relay();
      paintBars();
    }

    // ---- zooming
    const target = () => (strip() ? box : shown.get(groups[groupAt(page)][0]));
    // Zooms so that what was at one point is now at another.
    function zoomTo(to, x, y, x2, y2) {
      if (!v || wait || past) return;
      const a = target().getBoundingClientRect(), fx = (x - a.left) / a.width, fy = (y - a.top) / a.height;
      zoom = to < 1.05 ? 1 : Math.min(MOST, to);
      lay();
      const b = target().getBoundingClientRect();
      view.scrollLeft += b.left + fx * b.width - x2;
      view.scrollTop += b.top + fy * b.height - y2;
      if (strip()) { spot = find(); near(); }
    }
    let pinch = null, finger = null;
    const middle = (t) => [(t[0].clientX + t[1].clientX) / 2, (t[0].clientY + t[1].clientY) / 2, Math.hypot(t[0].clientX - t[1].clientX, t[0].clientY - t[1].clientY)];
    function pinched() {
      const p = pinch;
      pinch = null;
      p.on.forEach((n) => { n.style.transform = n.style.transformOrigin = ''; });
      zoomTo(zoom * p.by, p.x, p.y, p.x2, p.y2);
    }
    view.addEventListener('touchstart', (e) => {
      const t = e.touches;
      finger = t.length === 1 && !pinch ? { x: t[0].clientX, y: t[0].clientY, at: Date.now() } : null;
      if (t.length !== 2 || pinch || !v || wait || past || e.target.closest('.cm-end')) return;
      if (e.cancelable) e.preventDefault();
      const [x, y, d] = middle(t), on = strip() ? [box] : groups[groupAt(page)].map((i) => shown.get(i));
      pinch = { x, y, d: Math.max(20, d), x2: x, y2: y, by: 1, on };
      on.forEach((n) => { const r = n.getBoundingClientRect(); n.style.transformOrigin = `${x - r.left}px ${y - r.top}px`; });
    }, { passive: false });
    view.addEventListener('touchmove', (e) => {
      if (!pinch) return;
      if (e.cancelable) e.preventDefault();
      if (e.touches.length < 2) return;
      const [x, y, d] = middle(e.touches);
      pinch.by = clamp((zoom * d) / pinch.d, 1, MOST) / zoom;
      pinch.x2 = x;
      pinch.y2 = y;
      pinch.on.forEach((n) => { n.style.transform = `translate(${x - pinch.x}px, ${y - pinch.y}px) scale(${pinch.by})`; });
    }, { passive: false });
    view.addEventListener('touchend', (e) => {
      if (pinch) { if (e.touches.length < 2) { pinched(); lastTap = null; ignore = Date.now() + 350; } return; }
      const f = finger, t = e.changedTouches[0];
      finger = null;
      if (!f || !v || wait || strip() || zoom > 1 || e.touches.length) return;
      const dx = t.clientX - f.x, dy = t.clientY - f.y, w = view.clientWidth;
      if (f.x < EDGE || f.x > w - EDGE || Date.now() - f.at > 700 || Math.abs(dx) < 50 || Math.abs(dx) < Math.abs(dy) * 1.4) return;
      ignore = Date.now() + 350;
      turn((mode === 'ltr' ? dx < 0 : dx > 0) ? 1 : -1);
    }, { passive: true });
    view.addEventListener('touchcancel', () => { finger = null; if (pinch) pinched(); }, { passive: true });

    // Ctrl and the wheel, or a laptop's touchpad.
    view.addEventListener('wheel', (e) => {
      if (!e.ctrlKey || !v || wait || past) return;
      e.preventDefault();
      zoomTo(clamp(zoom * Math.exp(-clamp(e.deltaY, -60, 60) / 200), 1, MOST), e.clientX, e.clientY, e.clientX, e.clientY);
    }, { passive: false });

    // ---- tapping
    let lastTap = null, tapTimer = 0, ignore = 0;
    view.addEventListener('click', (e) => {
      if (!v || wait || e.target.closest('button, a, .cm-end') || Date.now() < ignore) return;
      const x = e.clientX, y = e.clientY, across = (x - view.getBoundingClientRect().left) / view.clientWidth;
      if (!strip() && zoom === 1 && (across < 1 / 3 || across > 2 / 3)) {
        turn((across < 1 / 3) === (mode !== 'ltr') ? 1 : -1);
        return;
      }
      const was = lastTap;
      lastTap = { x, y, at: Date.now() };
      clearTimeout(tapTimer);
      if (was && lastTap.at - was.at < 300 && Math.hypot(x - was.x, y - was.y) < 40) {
        lastTap = null;
        zoomTo(zoom > 1 ? 1 : 2.5, x, y, x, y);
        return;
      }
      // It might be the first of two.
      if (!strip() || zoom > 1 || (across > 0.25 && across < 0.75)) tapTimer = setTimeout(() => { if (!closed) setBars(!bars); }, 260);
    });

    // ---- the controls
    function paintAt() {
      sides();
      const n = v && !wait ? v.pages.length : 0, g = n && !strip() && groups.length ? groups[groupAt(page)] : [page];
      const pages = g.length > 1 ? `pages ${num(g[0] + 1)}–${num(g[1] + 1)}` : `page ${num(page + 1)}`;
      set($('small', top), wait || !v ? `Ch. ${num(wait ? wait.number : 0)}` : `Ch. ${num(v.number)} · ${past ? 'the end' : `${pages} of ${num(n)}`}`);
      slider.max = Math.max(1, n);
      slider.disabled = n < 2;
      slider.value = page + 1;
      attr(slider, 'aria-valuetext', n ? `${pages} of ${num(n)}` : null);
      slider.style.direction = mode === 'rtl' || mode === 'spread' ? 'rtl' : 'ltr';
    }
    function paintBars() {
      top.hidden = low.hidden = !bars && !Ink.wide();
      const rtl = mode !== 'ltr';
      $$('.cm-side', root).forEach((b) => {
        b.hidden = strip() || !v || !!wait || past;
        attr(b, 'aria-label', (b.dataset.do === 'left') === rtl ? 'Next page' : 'Previous page');
      });
      $('.cm-wide', low).hidden = !v || !!wait || (!strip() && innerWidth < 700);
      $('.cm-modes', low).hidden = !v || !!wait;
      set($('output', low), wide + '%');
      $('[data-do="narrow"]', low).disabled = wide <= 50;
      $('[data-do="widen"]', low).disabled = wide >= 100;
      $$('.cm-modes button', low).forEach((b) => attr(b, 'aria-pressed', b.dataset.k === mode));
      const back = book().back, here = (wait || v || {}).number;
      $('.backline', low).hidden = !back || back === here || !!wait;
      set($('.backline .text', low), back ? `Back to Ch. ${num(back)}` : '');
      const at = v && !wait ? v.prevKey : 1;
      $('[data-do="prev"]', low).disabled = !at;
      Ink.bars();
    }
    function setBars(on) { if (bars !== on) { bars = on; paintBars(); } }
    function paintAll() {
      const b = book();
      set($('b', top), b.title);
      attr(root, 'aria-label', `${b.title}, chapter ${(wait || v).number}`);
      root.classList.toggle('waits', !!wait);
      waitEl.hidden = !wait;
      view.hidden = !!wait;
      paintAt();
      paintBars();
      paintEnd();
      paintWait();
    }
    function sides() { $$('.cm-side', root).forEach((b) => { b.hidden = strip() || !v || !!wait || past; }); }

    // How a chapter that's being downloaded is doing: [text, busy, action].
    function progress(key, n, error, retry) {
      const j = data.jobs.find((x) => x.media === 'manga' && x.slug === slug && x.kind === 'open' && x.args && x.args.key === key);
      const p = data.pages.get(`${id}/${key}`);
      if (error) return [`Couldn’t download Ch. ${num(n)}: ${error}`, false, ['Try again', retry]];
      if (j && j.state === 'needs') return ['The site asks you to verify.', false, ['Verify', () => Ink.verify(j.checkUrl)]];
      if (j && j.state === 'problem') return [j.error ? Ink.plain(j.error).title : 'It stopped.', false, ['Try again', () => Ink.job('resume', j.id)]];
      if (j && j.state === 'paused') return ['This download is paused.', false, ['Resume', () => Ink.job('resume', j.id)]];
      if (j && j.state === 'waiting' && j.why) return [Ink.WHY[j.why] || `Downloading chapter ${num(n)}…`, true, null];
      return [p && p[1] ? `Downloading chapter ${num(n)} · page ${num(p[0])} of ${num(p[1])}` : `Downloading chapter ${num(n)}…`, true, null];
    }
    let waitRun = null, endRun = null;
    function paintWait() {
      if (!wait) return;
      const [text, busy, act] = progress(wait.key, wait.number, wait.error, () => look(slug, wait.key)), key = text + (act ? act[0] : '');
      waitRun = act && act[1];
      if (waitEl.key === key) return;
      waitEl.key = key;
      waitEl.innerHTML = `<p>${busy ? icon('spin', 'spin') : ''}<span>${esc(text)}</span></p>${act ? `<button type="button" class="btn main" data-do="wait">${esc(act[0])}</button>` : ''}`;
    }
    function paintEnd() {
      if (!v || wait) return;
      const n = v.number + 1, checking = Ink.jobsOf({ kind: 'manga', slug }).some((j) => j.kind === 'check' && (j.state === 'running' || j.state === 'waiting'));
      let text = `End of chapter ${num(v.number)}`, label, off = false, busy = false;
      if (!v.nextKey) {
        text = 'You’re up to date';
        label = checking ? 'Checking…' : 'Check for new';
        off = checking;
        endRun = () => Ink.check(book());
      } else if (v.nextSaved) {
        label = `Next: Ch. ${num(n)}`;
        endRun = () => move(1);
      } else if (getting || getError) {
        const [t, b, act] = progress(v.nextKey, n, getError, () => getNext());
        text = t;
        busy = b;
        label = act ? act[0] : 'Downloading…';
        off = !act;
        endRun = act && act[1];
      } else if (!data.online) {
        text = `Ch. ${num(n)} isn’t saved and you’re offline`;
        label = 'Back to the series';
        endRun = () => { close(); Ink.openBook('manga', slug); };
      } else {
        label = `Download and read Ch. ${num(n)}`;
        endRun = () => getNext();
      }
      const key = JSON.stringify([v.key, text, label, off, busy, read, v.prevKey]);
      if (end.key === key) return;
      end.key = key;
      const focus = end.contains(document.activeElement) && document.activeElement.dataset.do;
      end.innerHTML = `<div class="said" role="status">${busy ? icon('spin', 'spin') : read ? icon('check', 's') : ''}<p>${esc(text)}</p></div>
        <button type="button" class="btn main" data-do="end"${off ? ' disabled' : ''}>${esc(label)}</button>
        <div class="two"><button type="button" class="btn" data-do="prev"${v.prevKey ? '' : ' disabled'}>${icon('back', 's')}<span>Previous</span></button><button type="button" class="btn" data-do="contents">Contents</button></div>`;
      if (focus) { const b = $(`[data-do="${focus}"]`, end); if (b) b.focus({ preventScroll: true }); }
    }
    // Downloads the next chapter. It opens by itself if you're still at the
    // end of this one when it's ready.
    async function getNext(mobile) {
      const key = v.nextKey, from = v.key;
      getError = '';
      getting = key;
      paintEnd();
      let r = '';
      try { r = await manga('OpenChapter', slug, key, !!mobile); } catch (e) { r = ''; if (!closed && v && v.key === from) { getError = e.message; getting = 0; } }
      if (closed || !v || v.key !== from) return;
      if (r === 'saved') { getting = 0; look(slug, key); return; }
      if (r === 'mobile') {
        getting = 0;
        paintEnd();
        if (await useMobile('chapter') && !closed && v && v.key === from) getNext(true);
        return;
      }
      paintEnd();
    }
    const atEnd = () => (strip() ? view.scrollTop + view.clientHeight > tops[v.pages.length] + 40 : past);
    async function arrived(d) { // a chapter was saved, or failed
      if (d.slug !== slug || closed) return;
      const key = d.chapter;
      let b = data.details.get(id);
      if (!b) { try { b = await Ink.detail(id); } catch (e) { return; } }
      const c = b.chapters.find((x) => x.key === key);
      if (closed || !c) return;
      if (wait && wait.key === key) {
        if (c.state === 'ok') look(slug, key, { last: wait.last });
        else if (c.state === 'failed' && !c.waiting) { wait.error = c.error || 'the site didn’t answer'; paintWait(); }
        return;
      }
      if (!v || wait) return;
      if (v.nextKey === key) {
        const mine = getting === key;
        v.nextSaved = c.state === 'ok';
        if (c.state === 'ok' || (c.state === 'failed' && !c.waiting)) getting = 0;
        if (mine && c.state === 'failed' && !c.waiting) getError = c.error || 'the site didn’t answer';
        if (mine && v.nextSaved) {
          if (atEnd() && Ink.layers[Ink.layers.length - 1] === layer) { look(slug, key); return; }
          say(`Ch. ${num(c.number)} is ready`, ['Read', () => look(slug, key)]);
        }
        paintEnd();
      } else if (v.key === key && c.state === 'ok') renew();
    }
    async function contents() {
      const here = (wait || v).key;
      let b = data.details.get(id);
      if (!b) { try { b = await Ink.detail(id); } catch (e) { oops(e); return; } }
      if (closed) return;
      const now = () => { const x = data.details.get(id) || b, c = x.chapters.find((y) => y.key === here); return Object.assign({}, x, { place: c ? c.number : x.place }); };
      Ink.sheet({
        title: 'Contents', cancel: 'Close',
        body(list1, sheet) {
          const rows = el('<div class="rows" role="list" aria-label="Chapters"></div>');
          list1.appendChild(rows);
          const list = Ink.chapterList(list1, rows, { book: now, open: (c) => { sheet.close(); if (c.key !== here) look(slug, c.key); } });
          list.show(now().chapters);
          list.go(now().place);
        },
      });
    }

    taps(root, {
      close: () => close(), contents, bars: () => setBars(!bars), before: () => turn(-1), after: () => turn(1),
      left: () => turn(mode === 'ltr' ? -1 : 1), right: () => turn(mode === 'ltr' ? 1 : -1),
      prev: () => move(-1), next: () => move(1), end: () => endRun && endRun(), wait: () => waitRun && waitRun(),
      narrow: () => setWide(wide - 10), widen: () => setWide(wide + 10), mode: (b) => setMode(b.dataset.k),
      again: (b) => { const i = +b.dataset.i; bad.delete(i); fresh.set(i, (fresh.get(i) || 0) + 1); refill(i); },
      page: (b) => getPage(+b.dataset.i),
      'go-back': () => lookBack(slug),
      'drop-back': () => { const b = data.details.get(id); if (b) b.back = 0; $('.backline', low).hidden = true; queue(() => manga('DropBack', slug)).then(() => Ink.changed(id)); },
    });
    slider.addEventListener('input', () => { if (v && !wait) goTo(+slider.value - 1); });
    const keys = (e) => {
      if (Ink.layers[Ink.layers.length - 1] !== layer || e.ctrlKey || e.metaKey || e.altKey || e.target === slider || !v || wait) return;
      const on = e.target.closest && e.target.closest('button');
      const k = e.key, forward = mode === 'ltr' ? 'ArrowRight' : 'ArrowLeft';
      if (/^[1-4]$/.test(k)) setMode(MODES[+k - 1][0]);
      else if (k === 'ArrowLeft' || k === 'ArrowRight') { if (strip()) move(k === 'ArrowRight' ? 1 : -1); else turn(k === forward ? 1 : -1); } else if (k === 'PageDown' || (k === ' ' && !on)) turn(e.shiftKey ? -1 : 1);
      else if (k === 'PageUp') turn(-1);
      else return;
      e.preventDefault();
    };
    const hide = () => { if (document.hidden) flush(); };
    const turned = () => { if (!closed && v && !wait) { zoom = 1; relay(); paintBars(); } };
    document.addEventListener('keydown', keys);
    document.addEventListener('visibilitychange', hide);
    addEventListener('pagehide', flush);
    addEventListener('resize', turned);
    let painting = 0;
    const soon = () => { if (!painting) painting = setTimeout(() => { painting = 0; if (!closed) { paintWait(); paintEnd(); } }, 100); };
    const off = [
      Ink.hook('wide', () => { if (!closed && (v || wait)) { paintBars(); turned(); } }),
      Ink.hook('comic', arrived), Ink.hook('jobs', soon), Ink.hook('online', soon),
      Ink.hook('page', (d) => { if (d.slug === slug) soon(); }),
      Ink.hook('detail', (x) => { if (x === id && !closed && (v || wait)) { paintBars(); paintEnd(); } }),
    ];

    function show(next, o) {
      clearPages();
      v = next;
      wait = null;
      getting = 0;
      getError = '';
      past = false;
      zoom = 1;
      mode = next.readMode || 'strip';
      read = !!next.read;
      readSizes();
      page = o && o.last ? v.pages.length - 1 : clamp(v.readPage || 0, 0, v.pages.length - 1);
      paintAll();
      goTo(page, 'open');
      const key = v.key, at = page;
      queue(() => manga('SetReading', slug, key, at)).then(() => Ink.changed(id));
      opened(slug, next);
    }
    function showWait(next, o) {
      clearPages();
      wait = { key: next.key, number: next.number, title: next.title, error: '', last: !!(o && o.last) };
      waitEl.key = '';
      bars = true;
      paintAll();
    }
    function close() {
      if (closed) return;
      const done = flush();
      closed = true;
      off.forEach((f) => f());
      [timer, tapTimer, painting, preparing].forEach(clearTimeout);
      document.removeEventListener('keydown', keys);
      document.removeEventListener('visibilitychange', hide);
      removeEventListener('pagehide', flush);
      removeEventListener('resize', turned);
      clearPages();
      R = null;
      Ink.closeLayer(layer);
      Ink.again(Ink.topPage().el, 'pull');
      done.then(() => Ink.changed(id));
    }
    const layer = {
      name: 'manga', el: root, bottom: () => (bars ? low.offsetHeight : 0),
      back: () => { if (zoom > 1) { zoom = 1; relay(); } else close(); },
      as: () => ({ kind: 'manga', slug, key: (wait || v || {}).key || 0 }),
    };
    return {
      slug, layer, show, showWait, close, flush, setBars, turn, setMode, zoomTo,
      focus: () => view.focus({ preventScroll: true }), fit: () => relay(),
      // For the tests.
      state: () => ({ key: (wait || v || {}).key, waiting: !!wait, mode, page, past, zoom, wide, bars, read, groups, tops, loaded: Array.from(shown.values()).filter((p) => $('img', p)).length }),
    };
  }

  const useMobile = (what) => Ink.ask({
    title: `Use mobile data for this ${what}?`, text: `“Only on Wi-Fi” is on, and you’re not on Wi-Fi. Only this ${what} is downloaded.`,
    go: 'Use mobile data', items: [{ menu: 'Change in Settings', run: () => Ink.openSettings('Downloads') }],
  });
  // The Library's Continue follows what you open, without waiting.
  function opened(slug, v) {
    const b = Ink.book('manga', slug);
    if (!b) return;
    const same = b.key === v.key && Date.now() - b.at < 60000;
    Object.assign(b, { place: v.number, key: v.key, at: Date.now() });
    if (!same) Ink.emit('books');
  }

  // Opens a chapter: here if it's this series, or over everything else.
  // Returns true once it's showing, or downloading to be shown.
  async function look(slug, key, o) {
    o = o || {};
    const mine = ++asked;
    const cur = R && R.slug === slug ? R : null;
    try {
      // The page you're leaving must be saved first: Back to Ch. N needs it.
      if (R) await R.flush();
      let v = await manga('Chapter', slug, key);
      if (mine !== asked) return false;
      if (!v.pages.length) {
        if (!data.online) { say(`Chapter ${num(v.number)} isn’t saved and you’re offline`); return false; }
        const r = await manga('OpenChapter', slug, key, !!o.mobile);
        if (mine !== asked) return false;
        if (r === 'mobile') return await useMobile('chapter') ? look(slug, key, Object.assign({}, o, { mobile: true })) : false;
        if (r === 'saved') v = await manga('Chapter', slug, key);
      }
      if (mine !== asked) return false;
      const waits = !v.pages.length;
      if (!cur || R !== cur) {
        if (R) R.close();
        R = open(slug);
        if (waits) R.showWait(v, o);
        Ink.openLayer(R.layer);
        if (!waits) R.show(v, o);
        R.focus();
        if (!waits && !Ink.wide() && !store.get('ink-hint-manga', 0)) { store.set('ink-hint-manga', 1); say('Tap the middle for controls'); }
      } else if (waits) R.showWait(v, o);
      else R.show(v, o);
      if (!data.details.has('manga/' + slug)) Ink.detail('manga/' + slug).catch(() => {});
      Ink.remember();
      return true;
    } catch (e) {
      if (mine === asked) oops(e);
      return false;
    }
  }
  // Returns to the place kept when you jumped to another chapter.
  async function lookBack(slug) {
    try {
      if (R) await R.flush();
      const key = await manga('GoBack', slug);
      if (key) look(slug, key); else Ink.changed('manga/' + slug);
    } catch (e) { oops(e); }
  }
  Ink.look = look;
  Ink.lookBack = lookBack;
  Ink.looking = () => R;
})();
