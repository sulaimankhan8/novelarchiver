// Listening. On Android the app plays chapters itself (ChapterPlayer), so
// the audio goes on with the screen off. On desktop the page does
// (speaker.js). The mini player, the full player, the desktop bar and the
// reader are its controls: buttons go to the player's listen* commands, and
// what it's doing comes back through window.__inkListen.
(function () {
  'use strict';
  const { $, $$, el, esc, set, attr, icon, taps, data, store, say, oops, api, num, clamp } = Ink;

  const N = window.NovelBridge && typeof window.NovelBridge.listenStart === 'function' ? window.NovelBridge : Ink.speaker || null;
  const SPEEDS = [0.75, 1, 1.1, 1.25, 1.5, 1.75, 2, 2.5, 3];
  const MONTH = 30 * 24 * 3600 * 1000;
  let prefs = Object.assign({ rate: 1, follow: true }, store.get('na-listen', {}));
  const savePrefs = () => store.set('na-listen', prefs);
  let st = null, stAt = 0; // the player's state, and when it arrived
  let able = store.get('ink-can-listen', false);

  Ink.canListen = () => !!N && able;
  Ink.playing = () => (st && st.active ? st : null);
  Ink.listenPrefs = () => prefs;
  Ink.playerTitle = (p) => `Ch. ${num(p.ch)} · ${bookOf(p).title}`;
  Ink.readSince = null; // a book read on in since its audio was paused
  const bookOf = (p) => Ink.book('novel', p.slug) || { kind: 'novel', slug: p.slug, title: Ink.nice(p.book) || 'Listening', cover: '', read: 0, total: 0 };
  // Its position now: it says where it is twice a second.
  const now = () => (st ? Math.min(st.total || Infinity, st.ms + (st.playing ? (performance.now() - stAt) * (st.rate || 1) : 0)) : 0);
  const clock = (ms) => {
    const s = Math.max(0, Math.round(ms / 1000)), h = Math.floor(s / 3600), m = Math.floor(s / 60) % 60;
    return (h ? `${h}:${String(m).padStart(2, '0')}` : String(m)) + ':' + String(s % 60).padStart(2, '0');
  };

  // ---- starting
  // Resolves to true once there's a voice to read with. Ask before asking
  // for a chapter's sentences: how it's split depends on the voice.
  async function voice() {
    let v = await api('GetVoices');
    if (!v || v.installed) return true;
    let phone = false;
    try {
      const e = await api('GetListenEngine');
      phone = e.hasSystem;
      if (e.choice === 'system' || (e.choice === 'auto' && e.tier === 'slow')) return true;
    } catch (e) { /* there's only the one voice */ }
    return new Promise((done) => {
      let ok = false;
      const l = Ink.sheet(() => ({
        title: v.downloading ? 'Downloading the voice' : 'Listening needs a voice',
        text: v.downloading ? 'Listening starts when it’s ready, if this stays open.' : `The Phonon voice is a ${Ink.size(v.sizeBytes)} download. After that, listening works offline.`,
        items: (v.error && !v.downloading ? [{ box: 'The download didn’t work', hint: v.error, warn: true }] : [])
          .concat(v.downloading ? [{ prog: `${Ink.size(v.done)} of ${Ink.size(v.total || v.sizeBytes)}`, value: v.done / Math.max(1, v.total || v.sizeBytes) }] : [])
          .concat(!phone ? [] : [{ menu: 'Use the phone’s voice', hint: 'No download. You can change it in Settings.', run: () => { ok = true; api('CancelVoiceDownload').catch(() => {}); Ink.saveSettings({ listenEngine: 'system' }).then(() => done(true)); } }]),
        cancel: 'Not now', go: v.downloading ? '' : v.error ? 'Try again' : 'Download voice', stay: true,
        run: () => { v = Object.assign({}, v, { downloading: true, error: '', done: 0 }); api('DownloadVoices').catch((e) => { v.downloading = false; v.error = e.message; l.paint(); }); },
        closed: () => { off(); setTimeout(() => { if (!ok) done(false); }, 0); },
      }));
      const off = Ink.hook('voice', (p) => {
        v = p;
        if (p.installed) { ok = true; l.close(); done(true); } else l.paint();
      });
    });
  }
  // Plays a chapter from a sentence.
  function startAt(slug, n, seg) {
    if (!N) return;
    Ink.readSince = null;
    store.put('ink-no-last', '');
    N.listenStart(slug, n, Math.max(0, seg || 0), true, prefs.rate);
  }
  // Plays a book from your place, wherever you last read or listened.
  let starting = 0;
  async function listen(slug, n) {
    if (!N) return;
    const mine = ++starting;
    try {
      if (Ink.leaveLine) await Ink.leaveLine();
      const b = Ink.book('novel', slug);
      let ch = n || (b && b.place);
      if (!ch) {
        const first = (await Ink.detail(slug)).chapters.find((c) => c.state === 'ok');
        ch = first && first.number;
      }
      if (!ch) { say('Download a chapter before listening'); return; }
      const d = await Ink.text.part(slug, ch, '');
      if (!d.saved) { say(`Download Ch. ${num(ch)} before listening`); return; }
      if (!d.listen) { say(d.foreign ? 'This chapter isn’t in English yet' : 'This chapter can’t be read aloud'); return; }
      if (!await voice() || mine !== starting) return;
      const p = d.place || {};
      let seg = 0;
      if (p.spoken) seg = p.seg || 0;
      else if (p.para || p.off) {
        const root = document.createElement('div');
        root.appendChild(document.importNode(Ink.text.parse(slug, d.html), true));
        const [i, pos] = Ink.text.placeToChar(root, p);
        seg = Ink.text.segAt(await Ink.text.script(slug, ch), i, pos);
      }
      if (mine === starting) startAt(slug, ch, seg);
    } catch (e) { oops(e); }
  }
  function toggle() {
    const p = Ink.playing();
    if (!p) { if (last) listen(last.slug); return; }
    if (p.want) N.listenPause();
    else if (Ink.readSince === p.slug) listen(p.slug); // you've read on since
    else N.listenPlay();
  }
  // The next or previous chapter that can be played.
  async function step(by) {
    const p = Ink.playing();
    if (!p) return;
    try {
      const b = data.details.get(p.slug) || await Ink.detail(p.slug), skipped = [];
      let i = b.index.get(p.ch);
      for (i += by; b.chapters[i]; i += by) {
        const c = b.chapters[i];
        if (c.state === 'ok' && !c.original) break;
        if (c.state !== 'gone') skipped.push(c.number);
      }
      const to = b.chapters[i];
      if (!to) { say(by > 0 ? 'There are no more saved chapters to play' : 'There are no earlier saved chapters to play'); return; }
      N.listenStart(p.slug, to.number, 0, !!p.want, prefs.rate);
      if (skipped.length) say(`Skipped ${skipped.length === 1 ? `Ch. ${num(skipped[0])}` : `${num(skipped.length)} chapters`} that can’t be played`);
    } catch (e) { oops(e); }
  }
  function stop() {
    const l = Ink.layer('full');
    if (l) l.back();
    hideLast();
    if (N && Ink.playing()) N.listenStop();
    paint();
  }

  // ---- what it's doing
  function message(p) {
    if (p.err) return [p.err, 't-bad'];
    if (p.notice) return [p.notice, ''];
    if (p.waiting) {
      if (!(p.rendered > 0)) return ['Preparing the voice…', ''];
      const w = p.waitSec || 0;
      return [['Preparing the chapter', p.pct > 0 ? `${p.pct}%` : '', w > 5 ? `about ${w < 90 ? Math.ceil(w / 5) * 5 + ' s' : Math.round(w / 60) + ' min'}` : ''].filter(Boolean).join(' · '), ''];
    }
    if (p.ended) return ['That was the last chapter that can be played', ''];
    return ['', ''];
  }
  let lastNote = '';
  function onState(next) {
    const was = Ink.playing(), before = was && was.slug + was.ch;
    st = next;
    stAt = performance.now();
    const p = Ink.playing();
    if (p && p.want) Ink.readSince = null;
    if (p && before && before !== p.slug + p.ch && was.slug === p.slug) { Ink.readAt(p.slug, p.ch); Ink.detailSoon(p.slug, 1200); }
    if (p && p.want && !was) Ink.readAt(p.slug, p.ch);
    if (was && !p) Ink.changed(was.slug);
    if (p && p.notice && p.notice !== lastNote && !Ink.layer('full')) say(p.notice);
    lastNote = p ? p.notice : '';
    paint();
    Ink.emit('player', p);
    if (p && p.playing) { run(); tip(); }
  }
  // Moves the word and the clock along while something shows them.
  let running = false;
  function run() {
    if (running) return;
    running = true;
    let painted = 0;
    const frame = (t) => {
      const p = Ink.playing();
      if (!p || !p.playing || document.hidden || (!Ink.layers.length && deck.hidden)) { running = false; return; }
      if (p.segEnd > p.segStart) Ink.emit('word', { state: p, share: (now() - p.segStart) / (p.segEnd - p.segStart) });
      if (t - painted > 250) { painted = t; paintTime(); }
      requestAnimationFrame(frame);
    };
    requestAnimationFrame(frame);
  }
  Ink.on('moved', () => { if (Ink.playing()) run(); });
  // Some phones stop the audio when the app is swiped away. Said once.
  function tip() {
    if (Ink.desktop || document.hidden || store.get('na-listen-tip', 0) || typeof N.listenTip !== 'function') return;
    store.set('na-listen-tip', 1);
    const text = N.listenTip();
    if (text) Ink.sheet({ title: 'Keep it playing', text, cancel: 'Got it', items: [] });
  }

  // ---- the mini player
  const mini = $('#mini');
  mini.innerHTML = `<span class="eq" aria-hidden="true"><i></i><i></i><i></i></span><button type="button" class="go" data-do="open"><span class="cut"></span><span class="meter"><i></i></span></button>
    <button type="button" class="ib" data-do="toggle">${icon('play')}</button><button type="button" class="ib" aria-label="Hide the player" data-do="hide">${icon('x')}</button>`;
  taps(mini, {
    open: () => (Ink.playing() ? openFull() : last && Ink.read(last.slug, last.place)),
    toggle,
    hide: () => { hideLast(); if (Ink.playing()) N.listenStop(); paint(); },
  });
  // After a restart, the book you listened to last, for 30 days.
  let last = null;
  function findLast() {
    last = null;
    if (!Ink.canListen() || Ink.playing()) return;
    const b = data.books.reduce((x, y) => ((y.heard || 0) > (x ? x.heard : 0) ? y : x), null);
    if (b && b.saved && b.place && Date.now() - b.heard < MONTH && store.text('ink-no-last') !== `${b.slug}/${b.heard}`) last = b;
  }
  function hideLast() {
    const p = Ink.playing(), b = p ? bookOf(p) : last;
    // Its own place may still be being saved, so hide anything up to now.
    if (b) { hidden = b.slug; store.put('ink-no-last', `${b.slug}/${b.heard || 0}`); }
    last = null;
  }
  let hidden = ''; // hidden while the app has been open
  function paint() {
    const p = Ink.playing();
    if (p) { last = null; if (p.want) hidden = ''; } else findLast();
    if (!p && last && last.slug === hidden) { store.put('ink-no-last', `${last.slug}/${last.heard}`); last = null; }
    const show = !!p || !!last, changed = mini.hidden === show;
    mini.hidden = !show;
    if (show) {
      const b = p ? bookOf(p) : last, title = p ? Ink.playerTitle(p) : `Continue listening · Ch. ${num(last.place)} · ${last.title}`, on = !!p && p.want;
      Ink.tint(mini, b);
      set($('.go > span', mini), title);
      attr($('.go', mini), 'aria-label', p ? `${title}. Open the player` : title);
      $('.eq', mini).classList.toggle('on', !!p && p.playing);
      const t = $('[data-do="toggle"]', mini);
      attr(t, 'aria-label', on ? 'Pause' : 'Play');
      Ink.setIcon(t, on ? 'pause' : 'play');
      $('[data-do="hide"]', mini).hidden = on;
      $('.meter', mini).hidden = !p;
      if (p) $('.meter i', mini).style.transform = `scaleX(${(p.total ? clamp(p.ms / p.total, 0, 1) : 0).toFixed(4)})`;
    }
    if (changed) Ink.bars();
    paintFull();
    paintDeck();
  }

  // ---- the full player
  let full = null;
  function openFull() {
    const p = Ink.playing();
    if (!p || Ink.layer('full') || Ink.wide()) return; // a wide window has the bar
    const root = el(`<section class="layer full tint" aria-label="Player" tabindex="-1">
      <button type="button" class="ib" aria-label="Shrink the player" data-do="back">${icon('down2')}</button>
      <div class="what"><div><h1></h1><p class="muted" data-at="chapter"></p><p class="said" role="status"></p></div></div>
      <div class="ctl"><input type="range" min="0" step="1" aria-label="Position in the chapter"><div class="times"><span></span><span></span></div>
        <div class="keys"><button type="button" class="ib" aria-label="Previous chapter" data-do="prev">${icon('back')}</button><button type="button" class="ib" aria-label="Back 15 seconds" data-do="less">−15</button>
          <button type="button" class="big" data-do="toggle">${icon('play')}</button><button type="button" class="ib" aria-label="Forward 30 seconds" data-do="plus">+30</button><button type="button" class="ib" aria-label="Next chapter" data-do="next">${icon('next')}</button></div>
        <div class="opts"><button type="button" class="btn" data-do="speed"></button><button type="button" class="btn" data-do="sleep"></button><button type="button" class="btn" data-do="along">Follow along</button><button type="button" class="btn" data-do="more">More</button></div>
        <button type="button" class="text quiet" data-do="stop">Stop listening</button></div></section>`);
    const b = bookOf(p), cover = Ink.cover(b, 'lg'), range = $('input', root);
    $('.what', root).prepend(cover);
    full = { root, cover, range, dragging: false };
    range.addEventListener('input', () => { full.dragging = true; paintTime(); });
    range.addEventListener('change', () => { if (full) full.dragging = false; N.listenSeek(Number(range.value) * 1000); });
    const l = { name: 'full', el: root, bottom: () => $('.ctl', root).offsetHeight + 28 };
    l.back = () => { if (Ink.closeLayer(l, 200)) full = null; };
    taps(root, {
      back: l.back,
      prev: () => step(-1),
      next: () => step(1),
      less: () => N.listenSkip(-15000),
      plus: () => N.listenSkip(30000),
      toggle,
      speed: speedSheet,
      sleep: sleepSheet,
      along: () => { const x = Ink.playing(); l.back(); if (x) Ink.read(x.slug, x.ch, { along: true, seg: x.seg >= 0 ? x.seg : null }); },
      more: moreSheet,
      stop,
    });
    Ink.openLayer(l);
    root.focus({ preventScroll: true });
    paintFull();
    run();
  }
  function speed(r) { prefs.rate = r; savePrefs(); if (N) N.listenSpeed(r); paint(); }
  const speedSheet = () => Ink.sheet(() => ({
    title: 'Speed', cancel: 'Done', items: SPEEDS.map((r) => ({ radio: `${r}×`, hint: r === 1 ? 'Normal' : '', on: r === prefs.rate, run: () => speed(r) })),
  }));
  const moreSheet = () => Ink.sheet(() => ({
    title: 'Listening', cancel: 'Close', items: [
      { sw: 'Highlight words', hint: 'As well as the sentence', on: prefs.words !== false, run: () => { prefs.words = prefs.words === false; savePrefs(); } },
      ...[['Pronunciation', 'openNames'], ['Cast', 'openCast'], ['Prepare offline', 'openOffline']].map(([label, open]) => ({ menu: label, run: () => leaveTo(open) })),
      { menu: 'Listening settings', run: () => Ink.openSettings('Listening') }],
  }));
  // Pages are under the players and the reader, so those close first.
  function leaveTo(open) {
    const p = Ink.playing();
    if (!p) return;
    ['full', 'reader'].forEach((k) => { const l = Ink.layer(k); if (l) l.back(); });
    Ink[open](p.slug);
  }
  function sleepLabel() {
    const left = st ? st.sleepLeft : 0;
    if (!st || !st.sleepMode) return 'Sleep timer';
    if (st.sleepMode === 'chapter') return left <= 1 ? 'End of chapter' : left === 2 ? 'End of next chapter' : `After ${left} chapters`;
    return left < 60000 ? `${Math.ceil(left / 1000)} s` : `${Math.ceil(left / 60000)} min`;
  }
  function sleepSheet() {
    const o = { custom: 20 };
    let chose = null; // shown at once, until the player answers
    const off = Ink.hook('player', () => { chose = null; l.paint(); });
    const pick = (label, mode, n) => ({
      radio: label, run: () => { chose = label; N.listenSleep(mode, n); },
      on: chose ? chose === label : mode === (st ? st.sleepMode : '') && (mode === '' || (mode === 'chapter' && n === st.sleepLeft)),
    });
    const l = Ink.sheet(() => {
      const timed = st && st.sleepMode === 'min';
      return {
        title: 'Sleep timer', text: timed ? `${sleepLabel()} left` : '', cancel: 'Done', closed: off,
        go: o.custom > 0 ? `Set ${num(Math.min(600, o.custom))} min` : '', stay: true, run: () => { chose = ''; N.listenSleep('min', Math.min(600, o.custom)); },
        items: (timed ? [{ seg: 'Add more time', value: '', opts: [[5, '+5 min'], [15, '+15 min'], [30, '+30 min']], pick: (v) => N.listenSleepAdd(v) }] : [])
          .concat([pick('Off', '', 0)], [5, 10, 15, 30, 45, 60].map((m) => pick(`${m} min`, 'min', m)),
            [pick('End of chapter', 'chapter', 1), pick('End of next chapter', 'chapter', 2), pick('After 3 chapters', 'chapter', 3),
              { num: 'Custom minutes', value: o.custom, set: (v) => { o.custom = v; } }]),
      };
    });
  }
  // ---- the bar along the bottom of a wide window
  // It's beside the pages and the readers, never over them.
  const deck = $('#bar');
  let deckCover = null, dragging = false;
  deck.innerHTML = `<div class="deck"><span class="eq" aria-hidden="true"><i></i><i></i><i></i></span><button type="button" class="go cut" data-do="follow"></button>
    <button type="button" class="ib" aria-label="Previous chapter" data-do="prev">${icon('back')}</button><button type="button" class="ib" aria-label="Back 15 seconds" data-do="less">−15</button>
    <button type="button" class="ib play" data-do="toggle">${icon('play')}</button><button type="button" class="ib" aria-label="Forward 30 seconds" data-do="plus">+30</button><button type="button" class="ib" aria-label="Next chapter" data-do="next">${icon('next')}</button>
    <span class="deck-at"><span></span><input type="range" min="0" step="1" aria-label="Position in the chapter"><span></span></span>
    <button type="button" class="text quiet" aria-haspopup="true" data-do="speed"></button><button type="button" class="text quiet" data-do="sleep"></button>
    <button type="button" class="ib" aria-label="More for listening" aria-haspopup="true" data-do="more">${icon('more', 'b')}</button><button type="button" class="text quiet" data-do="stop">Stop</button></div><p class="said" role="status" hidden></p>`;
  const deckRange = $('input', deck);
  deckRange.addEventListener('input', () => { dragging = true; paintTime(); });
  deckRange.addEventListener('change', () => { dragging = false; N.listenSeek(Number(deckRange.value) * 1000); });
  taps(deck, {
    follow: () => { const p = Ink.playing(); if (p) Ink.read(p.slug, p.ch, { along: true, seg: p.seg >= 0 ? p.seg : null }); else if (last) Ink.read(last.slug, last.place); },
    prev: () => step(-1), next: () => step(1), less: () => N.listenSkip(-15000), plus: () => N.listenSkip(30000), toggle, speed: speedSheet, sleep: sleepSheet, more: moreSheet,
    stop: () => { if (Ink.playing()) stop(); else { hideLast(); paint(); } },
  });
  function deckSize() {
    const h = Ink.wide() && !deck.hidden ? deck.offsetHeight : 0;
    document.documentElement.style.setProperty('--barh', h + 'px');
    Ink.placeSay();
  }
  new ResizeObserver(deckSize).observe(deck);
  function paintDeck() {
    const p = Ink.playing(), b = p ? bookOf(p) : last, show = Ink.wide() && !!b;
    if (deck.hidden === show) { deck.hidden = !show; deckSize(); }
    if (!show) return;
    const [text, tone] = p ? message(p) : ['', ''], on = !!p && p.want;
    if (!deckCover) { deckCover = Ink.cover(b, 'xs'); $('.deck', deck).prepend(deckCover); } else Ink.paintCover(deckCover, b);
    const title = p ? Ink.playerTitle(p) : `Continue listening · Ch. ${num(b.place)} · ${b.title}`;
    set($('.go', deck), title);
    attr($('.go', deck), 'aria-label', `${title}. Open the chapter`);
    $('.eq', deck).classList.toggle('on', !!p && p.playing);
    const t = $('[data-do="toggle"]', deck), said = $('.said', deck);
    attr(t, 'aria-label', on ? 'Pause' : 'Play');
    Ink.setIcon(t, on ? 'pause' : 'play');
    ['prev', 'less', 'plus', 'next', 'speed', 'sleep', 'more'].forEach((k) => { $(`[data-do="${k}"]`, deck).hidden = !p; });
    $('.deck-at', deck).hidden = !p;
    set($('[data-do="speed"]', deck), `${(p && p.rate) || prefs.rate}×`);
    attr($('[data-do="speed"]', deck), 'aria-label', `Speed ${(p && p.rate) || prefs.rate}×`);
    set($('[data-do="sleep"]', deck), sleepLabel());
    set($('[data-do="stop"]', deck), p ? 'Stop' : 'Hide');
    const changed = said.hidden === !!text;
    said.hidden = !text;
    set(said, text);
    said.className = 'said ' + tone;
    if (changed) deckSize(); // at once, so it's never over the page
    paintTime();
  }
  Ink.on('wide', (wide) => {
    const l = wide && Ink.layer('full');
    if (l) l.back();
    paint();
    deckSize();
  });

  function paintFull() {
    if (!full) return;
    const p = Ink.playing(), root = full.root;
    if (!p) { const l = Ink.layer('full'); if (l) l.back(); return; }
    const b = bookOf(p), [text, tone] = message(p);
    Ink.tint(root, b);
    Ink.paintCover(full.cover, b);
    set($('h1', root), b.title);
    set($('[data-at="chapter"]', root), Ink.nameOf({ number: p.ch, title: p.title }));
    const said = $('.said', root);
    set(said, text);
    said.className = 'said ' + tone;
    const t = $('.big', root);
    attr(t, 'aria-label', p.want ? 'Pause' : 'Play');
    Ink.setIcon(t, p.want ? 'pause' : 'play');
    set($('[data-do="speed"]', root), `Speed ${p.rate || prefs.rate}×`);
    set($('[data-do="sleep"]', root), sleepLabel());
    paintTime();
  }
  function paintTime() {
    const p = Ink.playing();
    if (!p) return;
    if (full) paintClock(p, full.range, full.dragging, $('.times', full.root).children);
    else if (!deck.hidden) { const l = $('.deck-at', deck).children; paintClock(p, deckRange, dragging, [l[0], l[2]]); }
  }
  function paintClock(p, range, held, [a, b]) {
    const total = Math.max(1, Math.round((p.total || 0) / 1000));
    attr(range, 'max', total);
    if (!held) range.value = Math.round(now() / 1000);
    const at = Number(range.value) * 1000;
    set(a, clock(at));
    set(b, (p.complete ? '' : 'about ') + clock(p.total || 0));
    attr(range, 'aria-valuetext', `${clock(at)} of ${clock(p.total || 0)}`);
  }

  Object.assign(Ink, {
    voice, startAt, listen, togglePlay: toggle, openPlayer: openFull, playStep: step, stopListening: () => { if (N && Ink.playing()) stop(); },
    speedStep: (by) => { const i = SPEEDS.indexOf(prefs.rate); speed(SPEEDS[clamp((i < 0 ? 1 : i) + by, 0, SPEEDS.length - 1)]); },
    skip: (ms) => N && N.listenSkip(ms), sentence: (by) => N && N.listenSentence && N.listenSentence(by),
  });

  // ---- from the app
  if (N) window.__inkListen = onState;
  // The listening notification: the reader, at the line being spoken. Back
  // from it goes to the book.
  window.__inkOpen = (slug, n) => {
    ['sheet', 'full'].forEach((name) => { for (let l = Ink.layer(name); l; l = Ink.layer(name)) { l.back(); if (Ink.layer(name) === l) break; } });
    const r = Ink.reading();
    if (!r || r.slug !== slug) { if (r) r.close(); Ink.openBook('novel', slug, { at: n }); }
    const p = Ink.playing();
    Ink.read(slug, n, { along: true, seg: p && p.slug === slug && p.ch === n && p.seg >= 0 ? p.seg : null });
    return 'handled';
  };
  Ink.on('books', paint);
  Ink.on('hue', paint);
  Ink.on('start', async () => {
    if (!N) return;
    Ink.fromApp('voicepack', (p) => Ink.emit('voice', p));
    try { onState(JSON.parse(N.listenState())); } catch (e) { /* nothing has played */ }
    try { able = !!(await api('GetVoices')); } catch (e) { able = false; }
    store.set('ink-can-listen', able);
    Ink.emit('books');
  });
  document.addEventListener('visibilitychange', () => {
    if (!N || document.hidden) return;
    try { onState(JSON.parse(N.listenState())); } catch (e) { /* as above */ }
  });
})();
