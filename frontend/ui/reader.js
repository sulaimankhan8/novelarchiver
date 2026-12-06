// The novel reader. It opens over the screens without loading a page, at
// the line you stopped at, and keeps that line when the text size changes
// or the phone is turned.
(function () {
  'use strict';
  const { $, $$, el, esc, set, attr, icon, taps, data, store, say, oops, api, num, clamp } = Ink;

  // ---- places in a chapter's text
  // A place is a block (a paragraph, heading, picture…) and how far through
  // its letters you are. That finds the same line at any text size or
  // width, even when a site puts the whole chapter in one block.
  //
  // Spoken sentences are kept differently: an element directly inside the
  // text, and the letters from its start. These turn one into the other.
  const BLOCK = 'p,h1,h2,h3,h4,h5,h6,li,pre,blockquote,table,figure,div,section,ul,ol';
  function blocks(root) {
    const out = [];
    (function walk(node) {
      for (let c = node.firstElementChild; c; c = c.nextElementSibling) {
        if (c.tagName === 'TABLE' || !c.querySelector(BLOCK)) out.push(c); else walk(c);
      }
    })(root);
    return out;
  }
  function texts(node) { // its text nodes, and where each starts
    const w = document.createTreeWalker(node, NodeFilter.SHOW_TEXT), out = [];
    let n, len = 0;
    while ((n = w.nextNode())) { out.push([len, n]); len += n.length; }
    out.len = len;
    return out;
  }
  function topOf(root, node) {
    while (node && node.parentNode !== root) node = node.parentNode;
    return node;
  }
  function before(top, node) { // letters in top before node
    for (const [at, n] of texts(top)) if (node.contains(n)) return at;
    return 0;
  }
  function placeToChar(root, place) { // { para, off } -> [element, letters]
    const b = blocks(root)[place.para], top = b && topOf(root, b);
    if (!top) return [0, 0];
    return [Array.prototype.indexOf.call(root.children, top), before(top, b) + Math.round((place.off || 0) * texts(b).len)];
  }
  function charToPlace(root, index, pos) {
    const top = root.children[index], all = blocks(root);
    if (!top) return { para: 0, off: 0 };
    let best = null;
    for (let i = 0; i < all.length; i++) {
      if (!top.contains(all[i])) { if (best) break; continue; }
      const at = before(top, all[i]), len = texts(all[i]).len;
      if (best && at > pos) break;
      best = { para: i, off: len ? clamp((pos - at) / len, 0, 1) : 0 };
    }
    return best || { para: 0, off: 0 };
  }
  // The sentence at that point in the text.
  function segAt(segs, index, pos) {
    let best = 0;
    for (const s of segs) {
      if (s.block < index || (s.block === index && s.end <= pos)) { best = s.id; continue; }
      return s.id;
    }
    return best;
  }
  async function script(slug, n) {
    const r = await fetch(`/library/${encodeURIComponent(slug)}/listen/${n}/script`, { cache: 'no-store' });
    if (!r.ok) throw new Error((await r.text()) || 'This chapter can’t be read aloud.');
    const j = await r.json();
    return (j.segments || []).map((a) => ({ id: a[0], block: a[1], start: a[2], end: a[3] }));
  }
  async function part(slug, n, query) {
    const r = await fetch(`/library/${encodeURIComponent(slug)}/${n}?part=read${query || ''}`, { cache: 'no-store' });
    if (!r.ok) throw new Error((await r.text()).trim() || 'Couldn’t open this chapter.');
    return r.json();
  }
  // The text as elements, with nothing loaded or run.
  function parse(slug, html) {
    const t = document.createElement('template');
    t.innerHTML = html;
    const base = `${location.origin}/library/${encodeURIComponent(slug)}/`;
    t.content.querySelectorAll('img').forEach((img) => {
      try { img.src = new URL(img.getAttribute('src'), base).href; } catch (e) { img.removeAttribute('src'); }
    });
    t.content.querySelectorAll('a[href]').forEach((a) => {
      let u = null;
      try { u = new URL(a.getAttribute('href'), base); } catch (e) { /* not a link */ }
      if (!u || u.origin === location.origin || !/^https?:$/.test(u.protocol)) a.removeAttribute('href');
    });
    return t.content;
  }
  Ink.text = { script, part, parse, placeToChar, segAt };

  // ---- text settings, shared with the rest of the app
  const prefs = Object.assign({}, store.get('na-reader', {}));
  const LH = { 1.5: 1.45, 1.75: 1.65, 2: 1.9 }; // Tight, Normal, Loose
  // Newsreader's small letters are short for its size (0.43 of it; Georgia's
  // are 0.49 and Inter's 0.55), and small text is tiring over hours of
  // reading. So it's drawn larger than the size chosen.
  const SERIF = 1.15;
  function dress(root) {
    root.dataset.theme = prefs.theme ? Ink.themeOf(prefs.theme) : document.documentElement.dataset.theme;
    root.style.setProperty('--rd-font', prefs.font === 'sans' ? 'var(--sans)' : 'var(--serif)');
    root.style.setProperty('--rd-size', ((prefs.size || 19) * (prefs.font === 'sans' ? 1 : SERIF)).toFixed(2) + 'px');
    root.style.setProperty('--rd-lh', LH[prefs.lh || 1.75] || prefs.lh);
    root.dataset.align = prefs.align === 'justify' ? 'justify' : 'left';
  }

  // Changes one. The open reader keeps its line.
  function change(k, v, plain) {
    if (v === plain) delete prefs[k]; else prefs[k] = v;
    if (R) R.redress();
    store.set('na-reader', prefs);
    Ink.emit('text');
  }
  const THEMES = [['', 'Same as app'], ['light', 'Light'], ['sepia', 'Sepia'], ['dark', 'Dark']];
  Ink.readingRows = () => {
    const step = (by) => change('size', clamp((prefs.size || 19) + by, 13, 30), 19);
    return [
      { seg: 'Theme', value: prefs.theme || '', opts: THEMES, pick: (v) => change('theme', v, '') },
      { seg: 'Font', value: prefs.font || 'serif', opts: [['serif', 'Serif'], ['sans', 'Sans']], pick: (v) => change('font', v, 'serif') },
      { step: 'Text size', value: prefs.size || 19, less: () => step(-1), plus: () => step(1) },
      { seg: 'Line spacing', value: prefs.lh || 1.75, opts: [[1.5, 'Tight'], [1.75, 'Normal'], [2, 'Loose']], pick: (v) => change('lh', v, 1.75) },
      { seg: 'Alignment', value: prefs.align || 'left', opts: [['left', 'Left'], ['justify', 'Justified']], pick: (v) => change('align', v, 'left') },
    ];
  };
  // For the keyboard.
  Ink.textStep = (by) => change('size', clamp((prefs.size || 19) + by, 13, 30), 19);
  Ink.textFont = () => change('font', prefs.font === 'sans' ? 'serif' : 'sans', 'serif');
  Ink.on('wide', () => { if (R) R.repaint(); });
  Ink.readerTheme = () => { const t = THEMES.find((x) => x[0] && x[0] === prefs.theme); return t ? t[1] : ''; };
  Ink.readingStyle = () => `color:var(--ink);font-family:${prefs.font === 'sans' ? 'var(--sans)' : 'var(--serif)'};font-size:${((prefs.size || 19) * (prefs.font === 'sans' ? 1 : SERIF)).toFixed(2)}px;line-height:${LH[prefs.lh || 1.75] || prefs.lh};text-align:${prefs.align === 'justify' ? 'justify' : 'left'}`;
  Ink.rereadText = () => { // after a restore
    Object.keys(prefs).forEach((k) => delete prefs[k]);
    Object.assign(prefs, store.get('na-reader', {}));
    Ink.emit('text');
  };

  // ---- the reader
  const LINE = 72; // the line you're at is this far down, clear of the top bar
  let R = null; // the open reader
  let asked = 0;

  function open(slug) {
    const root = el(`<section class="layer rd push" aria-label="Reader">
      <div class="rd-text scroll" tabindex="-1"><article></article><div class="rd-end"></div></div>
      <div class="rd-note" role="status" hidden><div><p></p><button type="button" class="text" data-do="note"></button></div></div>
      <div class="rd-top fade" hidden><button type="button" class="ib" aria-label="Back" data-do="back">${icon('back')}</button>
        <div class="grow"><b class="cut" data-at="book"></b><small class="cut" data-at="chapter"></small></div>
        <button type="button" class="text" data-do="lang" data-at="lang" hidden></button></div>
      <div class="rd-low">
        <div class="backline" data-at="back" hidden><button type="button" class="text" data-do="go-back"></button><button type="button" class="ib" aria-label="Stay here and close this" data-do="drop-back">${icon('x')}</button></div>
        <div class="rd-play" data-at="play" hidden><button type="button" class="cut" data-do="full"></button><button type="button" class="text" data-do="spoken" hidden>Back to spoken line</button>
          <button type="button" class="ib" data-do="bars" hidden>${icon('up2')}</button><button type="button" class="ib" data-do="toggle">${icon('play')}</button></div>
        <div class="rd-do fade" data-at="do" hidden><button type="button" class="ib" aria-label="Previous chapter" data-do="prev">${icon('back')}</button>
          <button type="button" class="ib" aria-label="Contents" data-do="contents">${icon('list')}</button>
          <button type="button" class="ib" aria-label="Listen from here" data-do="listen">${icon('phones')}</button>
          <button type="button" class="ib aa" aria-label="Text settings" data-do="aa">Aa</button>
          <button type="button" class="ib" aria-label="Next chapter" data-do="next">${icon('next')}</button></div></div></section>`);
    const at = {};
    $$('[data-at]', root).forEach((n) => { at[n.dataset.at] = n; });
    const view = $('.rd-text', root), art = $('article', root), end = $('.rd-end', root), note = $('.rd-note', root), top = $('.rd-top', root), low = $('.rd-low', root);
    const base = `/library/${encodeURIComponent(slug)}/`;

    let d = null; // the chapter being shown
    let wait = null; // the chapter being downloaded instead: { number, error }
    let bars = false, noteRun = null, endRun = null, skipRun = null;
    let closed = false, moved = false, justRead = false, finished = false, popped = 0;

    // ---- your place
    let here = null, saved = '', still = '', noting = 0, saving = 0, width = innerWidth;
    let sent = Promise.resolve(); // saved one at a time, so they arrive in order
    const get = (q) => {
      sent = sent.then(() => fetch(base + q, { keepalive: true })).catch(() => {});
      return sent;
    };
    const where = () => `${d && d.number}@${Math.round(view.scrollTop)}@${view.clientWidth}`;
    const lineY = () => view.getBoundingClientRect().top + LINE;
    function letters(node) { // where each letter is on the screen
      const t = texts(node);
      const one = (k) => {
        for (let i = t.length - 1; i >= 0; i--) {
          if (t[i][0] > k) continue;
          if (k - t[i][0] >= t[i][1].length) return null;
          const g = document.createRange();
          g.setStart(t[i][1], k - t[i][0]);
          g.setEnd(t[i][1], k - t[i][0] + 1);
          const b = g.getBoundingClientRect();
          return b.height ? b : null;
        }
        return null;
      };
      return {
        length: t.len,
        at(k) { // spaces at a line's end aren't anywhere: use the next letter
          for (let i = k; i < t.len && i < k + 80; i++) { const b = one(i); if (b) return b; }
          for (let i = k - 1; i >= 0 && i > k - 80; i--) { const b = one(i); if (b) return b; }
          return null;
        },
      };
    }
    // Finds the line you're at. It keeps the one it has when the page
    // hasn't moved since it was put there: finding it again at another text
    // size would move it back a little each time.
    function find() {
      clearTimeout(noting);
      noting = 0;
      if (!d || wait || innerWidth !== width || still === where()) return;
      still = where();
      const t = lineY() + 1, all = blocks(art);
      for (let i = 0; i < all.length; i++) {
        const r = all[i].getBoundingClientRect();
        if (!r.height || r.bottom <= t) continue;
        let off = 0;
        if (r.top < t) {
          const x = letters(all[i]);
          if (x.length) { // the first letter on a line that shows
            let lo = 0, hi = x.length - 1;
            while (lo < hi) {
              const mid = (lo + hi) >> 1, q = x.at(mid);
              if (q && q.bottom > t) hi = mid; else lo = mid + 1;
            }
            off = lo / x.length;
          } else off = (t - r.top) / r.height;
        }
        here = { para: i, off };
        return;
      }
    }
    // Puts that line back where it was.
    function put() {
      if (!here || !d) return;
      const b = blocks(art)[here.para];
      if (b && (here.para || here.off)) {
        const r = b.getBoundingClientRect();
        let y = r.top;
        if (here.off) {
          const x = letters(b), q = x.length ? x.at(Math.min(x.length - 1, Math.round(here.off * x.length))) : null;
          y = q ? q.top : r.top + r.height * here.off;
        }
        view.scrollTop = Math.ceil(view.scrollTop + y - lineY());
      } else view.scrollTop = 0;
      still = where();
    }
    const placeKey = () => `${d.number},${here.para},${here.off.toFixed(6)}`;
    // While it's being read aloud, the spoken line is your place instead.
    const speaking = () => { const p = Ink.playing(); return !!(p && p.slug === slug && p.want); };
    function save() {
      clearTimeout(saving);
      saving = 0;
      find();
      if (!here || !d || wait || speaking()) return sent;
      const key = placeKey();
      if (key === saved) return sent;
      saved = key;
      Ink.readAt(slug, d.number);
      Ink.readSince = slug; // Play starts from here now
      return get(`place?ch=${d.number}&para=${here.para}&off=${here.off.toFixed(6)}`);
    }
    function keep(change) { find(); change(); put(); }
    // Pictures and fonts that arrive late can move the text.
    function settle() { if (!closed && !moved && !auto) put(); }
    const ended = () => !!d && !wait && art.getBoundingClientRect().bottom <= view.getBoundingClientRect().bottom + 8;
    function markRead(n) {
      if (d && d.number === n) { if (d.read) return sent; d.read = true; justRead = true; paintEnd(); }
      patch((b) => { const c = b.chapters[b.index.get(n)]; if (c) { if (!c.read) b.read += 1; c.read = true; c.new = false; } });
      return get(`read?ch=${n}`).then(() => Ink.detail(slug).catch(() => {}));
    }
    function patch(change) { // shows on the book's page at once
      const b = data.details.get(slug);
      if (b) { change(b); Ink.emit('detail', slug); }
    }
    view.addEventListener('scroll', () => {
      if (!noting) noting = setTimeout(find, 200);
      if (!saving) saving = setTimeout(save, 1500);
      if (moved && ended()) markRead(d.number);
      if (justRead) finale();
      if (moved && !auto) checkAway();
    }, { passive: true });
    ['wheel', 'touchmove', 'keydown', 'mousedown'].forEach((ev) => view.addEventListener(ev, () => { moved = true; auto = 0; }, { passive: true }));

    // ---- what it shows
    function show(next, o) {
      const same = d && d.number === next.number && !wait;
      d = next;
      wait = null;
      moved = false;
      if (!same) { justRead = false; finished = false; }
      segs = null;
      unmark();
      art.lang = d.lang;
      art.replaceChildren(parse(slug, d.html));
      // A title the text doesn't have is drawn, not added: places and
      // spoken sentences are counted from the text's own elements.
      attr(art, 'data-title', art.querySelector('h1,h2,h3') ? null : d.title);
      art.querySelectorAll('img').forEach((img) => {
        img.addEventListener('load', settle, { once: true });
        img.addEventListener('error', () => { img.replaceWith(el('<span class="rd-lost">This image is missing</span>')); settle(); }, { once: true });
      });
      const p = d.place || {};
      here = o.here || { para: p.para || 0, off: p.off || 0 };
      saved = placeKey();
      put();
      const live = Ink.playing();
      const seg = o.seg != null ? o.seg : live && live.want && live.slug === slug && live.ch === d.number && live.seg >= 0 ? live.seg : p.spoken ? p.seg || 0 : null;
      if (!o.here && seg != null) putSeg(seg);
      document.fonts.ready.then(settle);
      paintAll();
      if (o.open !== false) {
        Ink.readAt(slug, d.number);
        patch((b) => { b.place = d.number; b.back = d.back || 0; const c = b.chapters[b.index.get(d.number)]; if (c) c.new = false; });
      }
      along = !!(o.along || (Ink.playing() && Ink.playing().slug === slug && Ink.playing().ch === d.number));
      away = false;
      if (d.translate && !d.english) translate();
      hear(Ink.playing());
    }
    // Opens at a sentence: the one being spoken, or the last one that was.
    async function putSeg(id) {
      const n = d.number;
      try {
        if (!segs) { const l = await script(slug, n); if (closed || !d || d.number !== n) return; segs = l; }
        const s = segs.find((x) => x.id === id);
        if (!s || moved) return;
        here = s.block < 0 ? { para: 0, off: 0 } : charToPlace(art, s.block, s.start);
        saved = placeKey();
        put();
        hear(Ink.playing());
      } catch (e) { /* it stays at the line it has */ }
    }
    function showWait(n, text) {
      wait = { number: n, error: '' };
      here = null;
      unmark();
      art.lang = 'en';
      attr(art, 'data-title', null);
      art.innerHTML = `<h1>${esc(text)}</h1><div class="rd-wait" role="status"></div>`;
      view.scrollTop = 0;
      paintWait();
      paintAll();
    }
    function paintWait() {
      if (!wait) return;
      const j = data.jobs.find((x) => x.slug === slug && x.media !== 'manga' && x.kind === 'open');
      let text = `Downloading chapter ${num(wait.number)}…`, act = null, busy = true;
      if (wait.error) { text = `Couldn’t download it · ${Ink.plain(wait.error).short}`; busy = false; act = ['Try again', () => read(slug, wait.number)]; }
      else if (j && j.state === 'needs') { text = 'The site asks you to verify.'; busy = false; act = ['Verify', () => Ink.verify(j.checkUrl)]; }
      else if (j && j.state === 'problem') { text = j.error ? Ink.plain(j.error).title : 'It stopped.'; busy = false; act = ['Try again', () => Ink.job('resume', j.id)]; }
      else if (j && j.state === 'paused') { text = 'This download is paused.'; busy = false; act = ['Resume', () => Ink.job('resume', j.id)]; }
      else if (j && j.state === 'waiting' && j.why) text = Ink.WHY[j.why] || text;
      else if (j && j.why === 'stalled') text = Ink.WHY.stalled;
      const box = $('.rd-wait', art), key = text + (act ? act[0] : '');
      if (!box || box.key === key) return;
      box.key = key;
      box.innerHTML = `<span>${busy ? icon('spin', 'spin') : ''}<span>${esc(text)}</span></span>${act ? `<button type="button" class="btn main">${esc(act[0])}</button>` : ''}`;
      if (act) $('button', box).addEventListener('click', act[1]);
    }
    const bookInfo = () => data.details.get(slug) || Ink.book('novel', slug) || { title: d ? d.book : '', slug };
    function paintAll() {
      set(at.book, d ? Ink.nice(d.book) : bookInfo().title);
      const n = wait ? wait.number : d.number, total = d ? d.total : bookInfo().total;
      set(at.chapter, `Ch. ${num(n)} of ${num(total)}`);
      attr(root, 'aria-label', `${bookInfo().title}, chapter ${n}`);
      at.lang.hidden = !d || !d.foreign || !d.english || !!wait;
      set(at.lang, d && d.lang === 'en' ? 'Original' : 'English');
      $('[data-do="prev"]', at.do).disabled = !(wait ? prevOf(wait.number) : d.prev);
      $('[data-do="listen"]', at.do).hidden = !Ink.canListen();
      $('[data-do="listen"]', at.do).disabled = !!wait || !d.listen;
      $('[data-do="aa"]', at.do).disabled = !!wait;
      const back = d && !wait ? d.back : 0;
      at.back.hidden = !back;
      set($('.text', at.back), back ? `Back to Ch. ${num(back)}` : '');
      paintBars();
      paintEnd();
      if (!d || wait || !d.translate) tell('');
    }
    // The chapter before one that's being downloaded.
    function prevOf(n) {
      const b = data.details.get(slug), l = b ? b.chapters : [];
      for (let i = l.length - 1; i >= 0; i--) if (l[i].number < n && l[i].state !== 'gone') return l[i].number;
      return 0;
    }
    function paintBars() {
      const on = bars || Ink.wide(); // a wide window always has room for them
      top.hidden = at.do.hidden = !on;
      root.classList.toggle('bars', on);
      const b = $('[data-do="bars"]', at.play);
      attr(b, 'aria-label', bars ? 'Hide the reading controls' : 'Show the reading controls');
      Ink.setIcon(b, bars ? 'down2' : 'up2');
      Ink.bars();
    }
    function setBars(v) { if (bars !== v) { bars = v; paintBars(); } }
    function tell(text, act, run, warn) {
      note.hidden = !text;
      note.classList.toggle('warn', !!warn);
      set($('p', note), text);
      const b = $('button', note);
      b.hidden = !act;
      set(b, act || '');
      noteRun = run;
    }

    // ---- the end of a chapter
    function paintEnd() {
      end.hidden = !d || !!wait;
      if (end.hidden) return;
      const n = d.next, gap = d.gap ? `Ch. ${num(d.gap)} isn’t on the site` : '', checking = data.jobs.some((j) => j.slug === slug && j.kind === 'check' && (j.state === 'running' || j.state === 'waiting'));
      let text = gap || `End of chapter ${num(d.number)}`, label, skip = '', off = false;
      skipRun = null;
      if (!n) {
        text = d.noList ? 'There may be more chapters' : 'You’re up to date';
        label = checking ? 'Checking…' : 'Check for new';
        off = checking;
        endRun = () => Ink.check(bookInfo());
      } else if (n.state === 'locked') {
        text = `Ch. ${num(n.number)} is paid on the site`;
        label = 'Open on site';
        endRun = () => Ink.openSite(n.url);
        if (d.skip) { skip = `Skip to Ch. ${num(d.skip)}`; const to = d.skip; skipRun = () => read(slug, to); }
      } else if (n.state !== 'ok' && !data.online) {
        text = `Ch. ${num(n.number)} isn’t saved and you’re offline`;
        label = 'Back to the book';
        endRun = () => { close(); Ink.openBook('novel', slug); };
      } else {
        label = (n.state === 'ok' ? 'Next: Ch. ' : 'Download and read Ch. ') + num(n.number);
        endRun = () => move(1);
      }
      const b = bookInfo(), done = d.read && !n && !d.noList && /complet|finish|ended/i.test(d.status || '') && b.finished;
      const key = JSON.stringify([d.number, text, label, off, skip, d.read, d.prev, done]);
      if (end.key === key) return;
      end.key = key;
      const pop = justRead && popped !== d.number;
      if (pop) popped = d.number;
      end.innerHTML = `${done ? '<div class="rd-done tint"><p></p></div>' : ''}
        <div class="said">${d.read ? icon('check', 's' + (pop ? ' pop' : '')) : ''}<p>${esc(text)}</p></div>
        <button type="button" class="btn main" data-do="end"${off ? ' disabled' : ''}>${esc(label)}</button>
        ${skip ? `<button type="button" class="btn" data-do="skip">${esc(skip)}</button>` : ''}
        <div class="two"><button type="button" class="btn" data-do="prev"${d.prev ? '' : ' disabled'}>${icon('back', 's')}<span>Previous</span></button><button type="button" class="btn" data-do="contents">Contents</button></div>`;
      if (done) {
        const box = $('.rd-done', end), c = Ink.cover(b, 'sm');
        Ink.tint(box, b);
        box.prepend(c);
        set($('p', box), `You finished ${b.title}`);
        if (justRead && !finished) { $('.rib', c).classList.add('tucked'); finale(); }
      }
    }
    // When the last chapter of a completed book is read, its ribbon drops,
    // once it can be seen.
    function finale() {
      const rib = $('.rd-done .rib', end);
      if (!rib || finished) return;
      if (rib.getBoundingClientRect().bottom > view.getBoundingClientRect().bottom - low.offsetHeight) return;
      finished = true;
      rib.classList.remove('tucked');
      rib.classList.add('finale');
    }

    // ---- English and the original
    const langKey = 'ink-text-' + slug;
    const wants = () => (store.text(langKey) === 'original' ? '&text=original' : '');
    async function translate() {
      const n = d.number;
      if (wants()) return;
      if (d.pausedMin > 0) {
        const t = new Date(Date.now() + d.pausedMin * 60000);
        tell(`Google asked for a break. Translation continues around ${t.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}.`);
        return;
      }
      tell('Translating…');
      let r;
      try { r = await (await fetch(`${base}${n}?part=translate`, { cache: 'no-store' })).json(); } catch (e) { r = { ok: false }; }
      if (closed || !d || d.number !== n || wait || d.english) return;
      if (r.ok) english();
      else if (r.pausedMin > 0) { d.pausedMin = r.pausedMin; translate(); } else tell('Translation didn’t work. The original is kept.', 'Try again', translate, true);
    }
    function english() { tell('English is ready', 'Show English', () => swap('')); }
    // Roughly the same place: the two have about the same paragraphs.
    async function swap(to) {
      find();
      const n = d.number, share = here ? (here.para + here.off) / Math.max(1, blocks(art).length) : 0;
      store.put(langKey, to);
      try {
        const next = await part(slug, n, to ? '&text=original' : '');
        if (closed || !d || d.number !== n) return;
        tell('');
        const count = blocks(parse(slug, next.html)).length, para = Math.min(Math.max(0, count - 1), Math.floor(share * count));
        show(next, { here: { para, off: 0 }, open: false });
        saved = '';
      } catch (e) { oops(e); }
    }

    // ---- moving between chapters
    async function move(step) {
      const from = wait ? wait.number : d.number, to = step < 0 ? (wait ? prevOf(from) : d.prev) : wait ? nextOf(from) : d.next && d.next.number;
      if (!to) { say(step < 0 ? 'This is the first chapter' : d && d.noList ? 'There may be more. Check for new from the end of the chapter.' : 'You’re at the latest chapter'); return; }
      let skipped = false;
      if (step > 0 && !wait && d.saved) {
        // A chapter that fits on one screen is read when you go on.
        if (!d.read && (ended() || view.scrollHeight <= view.clientHeight + 8)) markRead(from);
        skipped = !d.read;
      }
      if (await read(slug, to) && skipped) say(`Ch. ${num(from)} isn’t marked read`, ['Mark read', () => markRead(from)]);
    }
    function nextOf(n) {
      const b = data.details.get(slug), c = b && b.chapters.find((x) => x.number > n && x.state !== 'gone');
      return c ? c.number : 0;
    }
    async function contents() {
      setBars(true);
      const n = wait ? wait.number : d.number;
      let b = data.details.get(slug);
      if (!b) { try { b = await Ink.detail(slug); } catch (e) { oops(e); return; } }
      if (closed) return;
      const look = () => Object.assign({}, data.details.get(slug) || b, { place: n });
      Ink.sheet({
        title: 'Contents', cancel: 'Close',
        body(box, sheet) {
          const rows = el('<div class="rows" role="list" aria-label="Chapters"></div>');
          box.appendChild(rows);
          const list = Ink.chapterList(box, rows, {
            book: look,
            open: (c) => { sheet.close(); if (c.number !== n) read(slug, c.number); },
          });
          list.show(look().chapters);
          list.go(n);
        },
      });
    }
    function settings() {
      Ink.sheet(() => ({ title: 'Text', cancel: 'Done', items: Ink.readingRows() }));
      Ink.bars();
    }

    // ---- listening
    const canMark = typeof Highlight === 'function' && CSS.highlights;
    let segs = null, loadingSegs = 0, marked = -1, wordKey = '';
    let along = false; // turn the pages with the audio
    let away = false; // you've scrolled away from the spoken line
    let auto = 0; // when the page last scrolled by itself
    function unmark() {
      marked = -1;
      wordKey = '';
      if (canMark) { CSS.highlights.delete('ink-said'); CSS.highlights.delete('ink-word'); }
    }
    function rangeOf(s, from, to) {
      const t = s && s.block >= 0 && art.children[s.block];
      if (!t) return null;
      const r = document.createRange(), a = from == null ? s.start : from, b = to == null ? s.end : to;
      let started = false;
      for (const [at0, n] of texts(t)) {
        const until = at0 + n.length;
        if (!started && a < until) { r.setStart(n, Math.max(0, a - at0)); started = true; }
        if (started && b <= until) { r.setEnd(n, Math.max(0, b - at0)); return r; }
      }
      if (!started) return null;
      r.setEnd(t, t.childNodes.length);
      return r;
    }
    const spokenHere = (p) => !!(p && p.slug === slug && d && !wait && p.ch === d.number);
    function hear(p) { // what the player is doing
      const mine = !!(p && p.slug === slug);
      at.play.hidden = !p;
      if (p) {
        set($('[data-do="full"]', at.play), Ink.playerTitle(p));
        attr($('[data-do="full"]', at.play), 'aria-label', `${Ink.playerTitle(p)}. Open the player`);
        const t = $('[data-do="toggle"]', at.play);
        attr(t, 'aria-label', p.want ? 'Pause' : 'Play');
        Ink.setIcon(t, p.want ? 'pause' : 'play');
      }
      $('[data-do="bars"]', at.play).hidden = !spokenHere(p) || !p.want;
      if (mine && along && !away && d && !wait && p.ch !== d.number && p.ch) { follow(p.ch); return; }
      if (!spokenHere(p)) { if (marked >= 0) unmark(); away = false; $('[data-do="spoken"]', at.play).hidden = true; return; }
      if (!segs) {
        const n = d.number;
        if (loadingSegs === n) return;
        loadingSegs = n;
        script(slug, n).then((l) => { if (!closed && d && d.number === n) { segs = l; hear(Ink.playing()); } }, () => {}).finally(() => { loadingSegs = 0; });
        return;
      }
      if (p.seg >= 0 && p.seg !== marked) {
        marked = p.seg;
        const r = rangeOf(segs.find((s) => s.id === marked));
        if (canMark) { if (r) CSS.highlights.set('ink-said', new Highlight(r)); else CSS.highlights.delete('ink-said'); }
        if (r && along && p.want) toSpoken(r, false);
      }
      $('[data-do="spoken"]', at.play).hidden = !away;
    }
    const sees = (r) => {
      const b = r.getBoundingClientRect(), v = view.getBoundingClientRect();
      return b.bottom > v.top + (bars ? top.offsetHeight : 0) + 12 && b.top < v.bottom - low.offsetHeight - 12;
    };
    function toSpoken(r, force) {
      if (away && !force) return;
      const b = r.getBoundingClientRect(), v = view.getBoundingClientRect(), from = v.top + (bars ? top.offsetHeight : 0), to = v.bottom - low.offsetHeight;
      if (!b.height || (!force && b.top >= from + 12 && b.bottom <= to - 12)) return;
      moved = false;
      const mine = auto = performance.now();
      view.scrollTo({ top: view.scrollTop + b.top - from - (to - from) * 0.3, behavior: force || matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' });
      // It's the page that moved, not you: there's nothing to save.
      setTimeout(() => { if (auto !== mine) return; auto = 0; find(); if (here) saved = placeKey(); }, 900);
    }
    function checkAway() {
      const p = Ink.playing();
      if (!spokenHere(p) || !segs || marked < 0) return;
      const r = rangeOf(segs.find((s) => s.id === marked));
      const gone = !!r && !sees(r);
      if (gone !== away) { away = gone; $('[data-do="spoken"]', at.play).hidden = !away; }
    }
    let following = 0;
    async function follow(n) { // the audio went on to another chapter
      if (following === n) return;
      following = n;
      try {
        await sent;
        const next = await part(slug, n, wants());
        const p = Ink.playing();
        if (!closed && next.saved && p && p.slug === slug && p.ch === n) show(next, { along: true, here: { para: 0, off: 0 } });
      } catch (e) { /* it stays on this chapter */ } finally { following = 0; }
    }
    // Where each word is, from how far through the sentence the audio is.
    function word(p, share) {
      if (!canMark || !spokenHere(p) || !segs || Ink.listenPrefs().words === false) { if (wordKey) { wordKey = ''; if (canMark) CSS.highlights.delete('ink-word'); } return; }
      const s = segs.find((x) => x.id === p.seg), t = s && s.block >= 0 && art.children[s.block];
      if (!t || !(share >= 0)) return;
      const text = t.textContent.slice(s.start, s.end), re = /[\p{L}\p{N}][\p{L}\p{N}'’-]*/gu, words = [];
      let m, total = 0;
      while ((m = re.exec(text))) { words.push([m.index, m[0].length]); total += m[0].length + 1; }
      if (!words.length) return;
      let sum = 0, w = words[words.length - 1];
      for (const x of words) { sum += x[1] + 1; if (sum > Math.min(0.999, share) * total) { w = x; break; } }
      const key = `${p.seg}:${w[0]}`;
      if (key === wordKey) return;
      wordKey = key;
      const r = rangeOf(s, s.start + w[0], s.start + w[0] + w[1]);
      if (r) CSS.highlights.set('ink-word', new Highlight(r));
    }
    async function listenHere() {
      find();
      const n = d.number;
      try {
        if (!await Ink.voice() || closed || !d || wait || d.number !== n) return;
        if (!segs) segs = await script(slug, n);
        if (closed || d.number !== n) return;
        const [i, pos] = placeToChar(art, here || { para: 0, off: 0 });
        along = true;
        away = false;
        await save();
        Ink.startAt(slug, n, segAt(segs, i, pos));
      } catch (e) { oops(e); }
    }
    // Tapping a sentence while it's being read aloud plays from there.
    function sentenceAt(x, y) {
      let node, pos;
      if (document.caretPositionFromPoint) { const p = document.caretPositionFromPoint(x, y); if (!p) return -1; node = p.offsetNode; pos = p.offset; } else { const r = document.caretRangeFromPoint(x, y); if (!r) return -1; node = r.startContainer; pos = r.startOffset; }
      const t = art.contains(node) && topOf(art, node);
      if (!t || t.nodeType !== 1 || !segs) return -1;
      return segAt(segs, Array.prototype.indexOf.call(art.children, t), (node.nodeType === 3 ? before(t, node) + pos : 0));
    }
    view.addEventListener('click', (e) => {
      if (e.target.closest('button, a[href], .rd-end')) return;
      const sel = getSelection();
      if (sel && !sel.isCollapsed) return;
      const p = Ink.playing();
      if (spokenHere(p) && p.want && e.target.closest('article')) {
        const id = sentenceAt(e.clientX, e.clientY);
        if (id >= 0) { away = false; along = true; Ink.startAt(slug, d.number, id); }
        return;
      }
      const w = view.clientWidth, x = e.clientX - view.getBoundingClientRect().left;
      if (x > w * 0.25 && x < w * 0.75) setBars(!bars);
    });

    // A name selected while listening can be given a different sound.
    let picking = 0, picked = '';
    const choosing = () => {
      clearTimeout(picking);
      picking = setTimeout(() => {
        const s = getSelection(), t = s && !s.isCollapsed && art.contains(s.anchorNode) ? s.toString().trim() : '';
        const name = spokenHere(Ink.playing()) && t.length <= 40 && !/[\n.!?]/.test(t) && t.split(/\s+/).length <= 3 ? t.replace(/^[^\p{L}]+|[^\p{L}]+$/gu, '') : '';
        if (name && name !== picked) say(`“${name}”`, ['How it’s said…', () => { s.removeAllRanges(); Ink.sayName(slug, name); }]);
        picked = name;
      }, 500);
    };
    document.addEventListener('selectionchange', choosing);

    taps(root, {
      back: () => Ink.back(),
      prev: () => move(-1),
      next: () => move(1),
      contents,
      aa: settings,
      listen: listenHere,
      lang: () => swap(d.lang === 'en' ? 'original' : ''),
      note: () => noteRun && noteRun(),
      end: () => endRun && endRun(),
      skip: () => skipRun && skipRun(),
      'go-back': () => Ink.goBackTo(slug),
      'drop-back': () => { d.back = 0; at.back.hidden = true; patch((b) => { b.back = 0; }); api('DropBack', slug).then(() => Ink.changed(slug), oops); },
      full: () => Ink.openPlayer(),
      toggle: () => Ink.togglePlay(),
      bars: () => setBars(!bars),
      spoken: () => {
        const p = Ink.playing();
        away = false;
        along = true;
        if (p && p.slug === slug && d && p.ch !== d.number) { follow(p.ch); return; }
        const r = segs && rangeOf(segs.find((s) => s.id === marked));
        if (r) toSpoken(r, true);
        $('[data-do="spoken"]', at.play).hidden = true;
      },
    });
    root.addEventListener('keydown', (e) => {
      if (e.ctrlKey || e.metaKey || e.altKey || e.target.tagName === 'INPUT') return;
      const size = (by) => change('size', clamp((prefs.size || 19) + by, 13, 30), 19);
      const run = { ArrowRight: () => move(1), ArrowLeft: () => move(-1), '+': () => size(1), '=': () => size(1), '-': () => size(-1), f: () => change('font', prefs.font === 'sans' ? 'serif' : 'sans', 'serif'), h: () => { close(); Ink.openBook('novel', slug); } }[e.key];
      if (run) { e.preventDefault(); run(); }
    });

    const off = [
      Ink.hook('saved', (s) => { // the chapter being waited for, or the next one
        if (s.slug !== slug) return;
        if (wait && s.number === wait.number) { if (s.state === 'ok') read(slug, s.number, { waited: true }); else { wait.error = s.error || 'the site didn’t answer'; paintWait(); } } else if (d && d.next && d.next.number === s.number) { d.next.state = s.state; paintEnd(); }
      }),
      Ink.hook('detail', (s) => {
        if (s !== slug || !d || wait) return;
        const b = data.details.get(slug);
        if (!d.next && b.chapters.length > d.total) part(slug, d.number, wants()).then((x) => { if (!closed && d.number === x.number && !wait) { d.next = x.next; d.gap = x.gap; d.total = x.total; paintAll(); } }, () => {});
        else paintEnd();
      }),
      Ink.hook('jobs', () => { paintWait(); paintEnd(); }),
      Ink.hook('online', () => { paintEnd(); }),
      Ink.hook('player', hear),
      Ink.hook('word', (x) => word(x.state, x.share)),
      Ink.hook('translated', (x) => { if (d && !wait && x.slug === slug && x.number === d.number && x.ok && !d.english && !wants()) english(); }),
      Ink.hook('theme', () => dress(root)),
    ];
    const hide = () => { if (document.hidden) save(); };
    document.addEventListener('visibilitychange', hide);
    addEventListener('pagehide', save);
    const turned = () => {
      if (innerWidth === width) return;
      width = innerWidth;
      put();
      requestAnimationFrame(() => { if (!closed && innerWidth === width) put(); });
    };
    addEventListener('resize', turned);

    function close() {
      if (closed) return;
      const done = save();
      closed = true;
      off.forEach((f) => f());
      document.removeEventListener('visibilitychange', hide);
      document.removeEventListener('selectionchange', choosing);
      clearTimeout(picking);
      removeEventListener('pagehide', save);
      removeEventListener('resize', turned);
      clearTimeout(noting);
      clearTimeout(saving);
      unmark();
      R = null;
      Ink.leaveLine = null;
      Ink.closeLayer(layer);
      Ink.again(Ink.topPage().el, 'pull');
      done.then(() => Ink.changed(slug));
    }
    const layer = {
      name: 'reader', el: root, back: close, bottom: () => low.offsetHeight,
      as: () => ({ slug, number: wait ? wait.number : d ? d.number : 0 }),
    };
    dress(root);
    return {
      slug, layer, show, showWait, close, wants,
      failed: (n, e) => { if (wait && wait.number === n && !wait.error) { wait.error = e || 'the site didn’t answer'; paintWait(); } },
      shown: () => Ink.layers.includes(layer),
      at: () => (wait ? 0 : d && d.number), waiting: () => (wait ? wait.number : 0), saveLine: save,
      focus: () => view.focus({ preventScroll: true }), setBars,
      redress: () => keep(() => dress(root)),
      move, listen: listenHere, repaint: paintBars,
    };
  }

  // A chapter being waited for may have finished before the reader began
  // waiting (the site said "not found" at once): if nothing is getting it
  // any more, show what happened instead of "Downloading" for ever.
  async function settle(slug, n, query, mine) {
    try {
      await new Promise((f) => setTimeout(f, 400));
      const jobs = (await api('GetJobs')).jobs || [];
      if (mine !== asked || !R || R.slug !== slug || R.waiting() !== n) return;
      if (jobs.some((j) => j.slug === slug && j.media !== 'manga' && j.state !== 'paused' && j.state !== 'problem' && j.state !== 'needs')) return; // still coming: the event will say
      const d = await Ink.text.part(slug, n, query);
      if (mine !== asked || !R || R.waiting() !== n) return;
      if (d.saved) read(slug, n, { waited: true });
      else R.failed(n, d.error || (d.state === 'gone' ? 'HTTP 404' : ''));
    } catch (e) { /* the event may still come */ }
  }

  // Opens a chapter: here if it's this book, or over everything else.
  // Returns true once it's showing, or downloading to be shown.
  async function read(slug, n, o) {
    o = o || {};
    const mine = ++asked;
    const cur = R && R.slug === slug ? R : null;
    try {
      // The line you're leaving must be saved first: Back to Ch. N needs it.
      if (R) await R.saveLine();
      const query = '&open=1' + (store.text('ink-text-' + slug) === 'original' ? '&text=original' : '');
      let d = await Ink.text.part(slug, n, query);
      if (mine !== asked) return false;
      let waits = false;
      if (!d.saved) {
        if (d.state === 'gone') { say('The site skips this chapter'); return false; }
        if (d.state === 'locked') { paid(d); return false; }
        if (!data.online) { say(`Chapter ${num(n)} isn’t saved and you’re offline`); return false; }
        const r = await api('OpenChapter', slug, n, !!o.mobile);
        if (mine !== asked) return false;
        if (r && r.status === 'mobile') {
          const ok = await Ink.ask({
            title: 'Use mobile data for this chapter?', text: '“Only on Wi-Fi” is on, and you’re not on Wi-Fi. Only this chapter is downloaded.',
            go: 'Use mobile data', items: [{ menu: 'Change in Settings', run: () => Ink.openSettings('Downloads') }],
          });
          return ok ? read(slug, n, Object.assign({}, o, { mobile: true })) : false;
        }
        if (r && r.status === 'saved') d = await Ink.text.part(slug, n, query);
        waits = !d.saved;
      }
      if (mine !== asked) return false;
      if (!cur || R !== cur) {
        if (R) R.close();
        R = open(slug);
        Ink.leaveLine = () => R && R.saveLine();
        if (waits) R.showWait(n, d.title || `Chapter ${n}`);
        Ink.openLayer(R.layer);
        if (!waits) R.show(d, o);
        R.focus();
        if (!Ink.wide() && !store.get('ink-hint', 0)) { store.set('ink-hint', 1); say('Tap the middle of the page for controls'); }
      } else if (waits) R.showWait(n, d.title || `Chapter ${n}`);
      else R.show(d, o);
      if (!data.details.has(slug)) Ink.detail(slug).catch(() => {});
      if (waits) settle(slug, n, query, mine);
      Ink.emit('moved');
      Ink.remember();
      return true;
    } catch (e) {
      if (mine === asked) oops(e);
      return false;
    }
  }
  function paid(d) {
    const b = data.details.get(d.slug), next = b && b.chapters.find((c) => c.number > d.number && c.state !== 'locked' && c.state !== 'gone');
    Ink.sheet({
      title: `Ch. ${num(d.number)} is paid on the site`, text: 'InkShelfs only downloads chapters that are free to read.', cancel: 'Close',
      items: [{ menu: 'Open on site', run: () => Ink.openSite(d.url) }].concat(next ? [{ menu: `Skip to Ch. ${num(next.number)}`, run: () => read(d.slug, next.number) }] : []),
    });
  }
  // The Library's Continue follows what you open, without waiting.
  Ink.readAt = (slug, n) => {
    const b = Ink.book('novel', slug);
    if (!b) return;
    const same = b.place === n && Date.now() - b.at < 60000;
    b.place = n;
    b.at = Date.now();
    if (!same) Ink.emit('books');
  };
  Ink.read = (slug, n, o) => read(slug, n, o);
  Ink.reading = () => R;
})();
