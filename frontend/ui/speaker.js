// Plays chapters aloud on desktop, in the page. On Android the app does it
// instead (ChapterPlayer). Both take the same commands and say what they're
// doing the same way, so everything in player.js and reader.js is shared.
//
// A chapter is made in pieces. It plays only once all of them are made, so it
// can't stop partway. The next chapter is made meanwhile. The pieces play one
// after another on two <audio> elements, so there's no gap: while one plays,
// the other has the next piece ready.
(function () {
  'use strict';
  if (window.NovelBridge) return;

  const A = [new Audio(), new Audio()], notice = new Audio();
  A.forEach((a) => { a.preload = 'auto'; a.preservesPitch = true; });
  let cur = 0;
  const el = () => A[cur], other = () => A[1 - cur];

  const s = { active: false, rate: 1, sleepMode: '', sleepLeft: 0 };
  let blocks = [], times = [], cuts = [], letters = []; // the chapter's pieces, its sentences' times, and their lengths
  let key = '', complete = false, block = -1;
  let pending = null; // a sentence to start at, once it's been made
  let dry = false; // it reached the last piece, and there may be more
  let run = 0; // tells one chapter's answers from another's
  let poll = 0, ticking = 0, savedAt = '', savedWhen = 0, lastTick = 0, saying = null;

  const base = (slug, ch) => `/library/${encodeURIComponent(slug)}/listen/${ch}`;
  const get = async (u) => {
    const r = await fetch(u, { cache: 'no-store' });
    if (!r.ok) throw new Error((await r.text()).trim() || 'It couldn’t be read.');
    return r.json();
  };

  // ---- where it is
  const ready = () => blocks.reduce((t, b) => t + b.durationMs, 0);
  function total() {
    const done = ready();
    if (complete || !times.length || !letters.length) return done;
    // The rest is likely to take as long for each letter.
    const made = new Set(times.map((t) => t.id));
    let some = 0, all = 0;
    letters.forEach(([id, n]) => { all += n; if (made.has(id)) some += n; });
    return some ? Math.max(done, Math.round((done * all) / some)) : done;
  }
  // Until it can play, it's at the sentence it will start from.
  const startOf = (id) => (times.find((t) => t.id === id) || { start: 0 }).start;
  const at = () => (pending ? startOf(pending.seg) : block >= 0 && blocks[block] ? blocks[block].startMs + el().currentTime * 1000 : 0);
  function segAt(ms) {
    let lo = 0, hi = times.length - 1, best = 0;
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      if (times[mid].start <= ms) { best = mid; lo = mid + 1; } else hi = mid - 1;
    }
    return times[best] || null;
  }
  const blockAt = (ms) => { let n = 0; blocks.forEach((b, i) => { if (b.startMs <= ms) n = i; }); return n; };
  const playing = () => !!s.want && !dry && !pending && !saying && !el().paused && block >= 0;

  function state() {
    if (!s.active) return { active: false, rate: s.rate, sleepMode: s.sleepMode, sleepLeft: s.sleepLeft };
    const ms = at(), g = block >= 0 ? segAt(ms) : null;
    return {
      active: true, slug: s.slug, ch: s.ch, title: s.title, book: s.book, next: s.next, ms, total: total(), rendered: ready(), complete, ended: !!s.ended,
      playing: playing(), want: !!s.want, waiting: !!s.want && !s.err && !saying && !playing() && (dry || !!pending || block < 0), pct: s.pct || 0, waitSec: s.waitSec || 0,
      seg: g ? g.id : pending ? pending.seg : -1, segStart: g ? g.start : 0, segEnd: g ? g.end : 0,
      err: s.err || '', notice: s.notice || '', rate: s.rate, sleepMode: s.sleepMode, sleepLeft: s.sleepLeft,
    };
  }
  function tell() {
    media();
    if (window.__inkListen) window.__inkListen(state());
  }

  // ---- your place
  function save(force) {
    const g = block >= 0 && segAt(at());
    if (!s.active || !g) return;
    const here = `${s.slug}/${s.ch}/${g.id}`, now = Date.now();
    // Only where it's played to. Paused, you may have read on since.
    if (here === savedAt || (!force && now - savedWhen < 5000)) return;
    savedAt = here;
    savedWhen = now;
    fetch(`${base(s.slug, s.ch)}/position?seg=${g.id}`, { cache: 'no-store', keepalive: true }).catch(() => {});
  }

  // ---- playing
  const src = (i) => `${base(s.slug, s.ch)}/${blocks[i].file}?k=${key}`;
  function silence() {
    A.forEach((a) => { a.pause(); a.removeAttribute('src'); a.load(); a.file = ''; });
    block = -1;
  }
  function preload() {
    const n = block + 1;
    if (block < 0 || n >= blocks.length || other().file === src(n)) return;
    other().file = other().src = src(n);
    other().load();
  }
  function load(i, sec, play) {
    const u = src(i);
    if (el().file !== u) {
      el().pause();
      if (other().file === u) cur = 1 - cur; else { el().file = el().src = u; }
    }
    block = i;
    dry = false;
    el().playbackRate = s.rate;
    try { el().currentTime = sec; } catch (e) { /* it starts at 0 until it's loaded */ }
    if (play) start();
    preload();
  }
  function start() {
    const p = el().play();
    if (p && p.catch) {
      p.catch((e) => {
        if (!e || e.name !== 'NotAllowedError') return; // stopped, or another piece was loaded
        s.want = false;
        s.notice = 'Press Play to start';
        tell();
      });
    }
  }
  function seek(ms) {
    if (!blocks.length) return;
    const g = segAt(ms);
    if (!complete) { // it starts there once the whole chapter is made
      pending = { seg: g ? g.id : 0 };
      s.ended = false;
      tell();
      return;
    }
    ms = Math.max(0, Math.min(ms, ready() - 250));
    const n = blockAt(ms);
    pending = null;
    s.ended = false;
    load(n, (ms - blocks[n].startMs) / 1000, !!s.want && !saying);
    if (g && s.want) save(true);
    tell();
  }
  // Skips land where a sentence starts, never in the middle of a word.
  function snap(ms, back) {
    const now = at();
    let before = -1, after = -1;
    for (const c of cuts) {
      if (c > ms) { after = c; break; }
      if (back || c > now + 1000) before = c;
    }
    if (back) return Math.max(0, before);
    if (before < 0) return after < 0 ? ms : after;
    return after < 0 || ms - before <= after - ms ? before : after;
  }
  // Goes to the sentence that's wanted, once the whole chapter is made. It
  // waits for that even when it's paused, as Play then starts straight away.
  function begin() {
    if (!pending || !blocks.length || saying || !complete) return;
    const t = times.find((x) => x.id === pending.seg) || times.find((x) => x.id > pending.seg) || times[times.length - 1];
    if (!t) return;
    pending = null;
    const n = blockAt(t.start);
    load(n, Math.max(0, t.start - blocks[n].startMs) / 1000, !!s.want);
    if (s.want) save(true);
  }
  async function status(mine) {
    clearTimeout(poll);
    if (mine !== run) return;
    let r;
    try { r = await get(base(s.slug, s.ch)); } catch (e) {
      if (mine !== run) return;
      poll = setTimeout(() => status(mine), 2000);
      return;
    }
    if (mine !== run) return;
    s.waitSec = r.waitSec || 0;
    s.pct = r.pct || 0;
    s.err = r.state === 'novoice' ? 'Listening needs the Phonon voice. It isn’t installed.' : r.state === 'notext' ? 'This chapter can’t be read aloud'
      : r.state === 'error' ? `The voice stopped: ${r.error || 'it didn’t say why'}` : '';
    if (s.err) { A.forEach((a) => a.pause()); s.want = false; tell(); return; }
    if (r.chapter) {
      if (key && r.chapter.key !== key) { // made again, with another voice or names
        const g = block >= 0 && segAt(at());
        if (g && !pending) pending = { seg: g.id };
        silence();
      }
      key = r.chapter.key;
      blocks = r.chapter.blocks || [];
      complete = r.state === 'ready' && !!r.chapter.complete;
      const of = new Map();
      cuts = [];
      blocks.forEach((b) => b.segs.forEach((g) => {
        if (!g.est) cuts.push(b.startMs + g.start);
        const t = of.get(g.id);
        if (t) t.end = b.startMs + g.end; else of.set(g.id, { id: g.id, start: b.startMs + g.start, end: b.startMs + g.end });
      }));
      times = Array.from(of.values()).sort((x, y) => x.start - y.start);
      cuts.sort((x, y) => x - y);
    }
    begin();
    if (dry) {
      if (complete && block + 1 < blocks.length) load(block + 1, 0, !!s.want && !saying);
      else if (complete && block + 1 >= blocks.length) { finished(); return; }
    }
    preload();
    tell();
    if (!complete) poll = setTimeout(() => status(mine), blocks.length ? 1500 : 400);
  }

  // ---- chapters
  async function open(slug, ch, seg, play, rate) {
    const mine = ++run;
    hush();
    save(true);
    clearTimeout(poll);
    silence();
    blocks = []; times = []; cuts = []; letters = []; key = ''; complete = false; dry = false;
    pending = { seg };
    Object.assign(s, { active: true, slug, ch, title: '', book: '', next: 0, note: '', want: play, rate, ended: false, err: '', notice: '', pct: 0, waitSec: 0 });
    savedAt = '';
    tell();
    tick();
    try {
      // This also makes it your place, as playing it does on the phone.
      const c = await get(`/library/${encodeURIComponent(slug)}/${ch}?part=json`);
      if (mine !== run) return;
      Object.assign(s, { title: c.title, book: c.book, next: c.nextListen || 0, note: c.skipNote || '' });
      if (!c.listen) throw new Error('This chapter can’t be read aloud');
      const script = await get(`${base(slug, ch)}/script`);
      if (mine !== run) return;
      letters = script.segments.map((g) => [g[0], g[5]]);
      status(mine);
    } catch (e) {
      if (mine !== run) return;
      s.err = e.message;
      s.want = false;
      tell();
    }
  }
  function finished() {
    const g = times[times.length - 1];
    // Heard to the end: it's read, and its audio is the first to go.
    fetch(`${base(s.slug, s.ch)}/position?done=1&seg=${g ? g.id : 0}`, { cache: 'no-store', keepalive: true }).catch(() => {});
    if (g) savedAt = `${s.slug}/${s.ch}/${g.id}`;
    const { slug, next, note, rate } = s;
    if (s.sleepMode === 'chapter' && (s.sleepLeft -= 1) <= 0) {
      s.sleepMode = '';
      s.sleepLeft = 0;
      if (next) open(slug, next, 0, false, rate); else stopAtEnd(); // Play carries on from there
      return;
    }
    const mine = run, go = () => { if (mine === run) { if (next) open(slug, next, 0, !!s.want, rate); else stopAtEnd(); } };
    if (note) speak(note, go); else go();
  }
  function stopAtEnd() {
    A.forEach((a) => a.pause());
    dry = false;
    s.want = false;
    s.ended = true;
    tell();
  }
  // Says which chapters are being skipped, then goes on.
  function hush() {
    saying = null;
    notice.onended = notice.onerror = null;
    notice.pause();
    notice.removeAttribute('src');
  }
  function speak(text, then) {
    const mine = saying = { then };
    const done = () => { if (saying !== mine) return; hush(); s.notice = ''; then(); };
    s.notice = text;
    notice.onended = notice.onerror = done;
    notice.src = '/library/_listen/say?text=' + encodeURIComponent(text);
    notice.playbackRate = s.rate;
    if (s.want) { const p = notice.play(); if (p && p.catch) p.catch((e) => { if (e && e.name !== 'AbortError') done(); }); }
    tell();
  }
  A.forEach((a) => {
    a.addEventListener('ended', () => {
      if (a !== el() || !s.active || !a.file) return;
      if (block + 1 < blocks.length) { load(block + 1, 0, !!s.want); tell(); return; }
      dry = true;
      if (complete) finished(); else tell(); // the next piece is still being made
    });
    a.addEventListener('playing', () => { if (a === el()) { s.notice = ''; tell(); tick(); } });
    a.addEventListener('error', () => {
      if (a !== el() || !a.file || !s.active) return;
      s.err = 'Part of this chapter couldn’t be played';
      s.want = false;
      tell();
    });
  });

  // ---- time
  function tick() {
    clearTimeout(ticking);
    const now = performance.now(), gone = now - lastTick;
    lastTick = now;
    if (!s.active) return;
    if (playing()) {
      save(false);
      if (s.sleepMode === 'min' && gone < 5000) {
        s.sleepLeft -= gone;
        // It fades over the last 10 seconds.
        A.forEach((a) => { a.volume = s.sleepLeft < 10000 ? Math.max(0, s.sleepLeft / 10000) : 1; });
        if (s.sleepLeft <= 0) { s.sleepMode = ''; s.sleepLeft = 0; pause(); }
      }
    }
    if (s.want) { tell(); ticking = setTimeout(tick, 500); } else A.forEach((a) => { a.volume = 1; });
  }
  function play() {
    if (!s.active) return;
    s.want = true;
    s.err = '';
    s.notice = saying ? s.notice : '';
    if (saying) { const p = notice.play(); if (p && p.catch) p.catch(() => {}); } else if (s.ended) {
      s.ended = false;
      if (blocks.length) load(0, 0, true);
    } else if (block >= 0 && !dry && !pending) start();
    else begin();
    if (!complete) status(run);
    lastTick = performance.now();
    tell();
    tick();
  }
  function pause() {
    s.want = false;
    A.forEach((a) => a.pause());
    notice.pause();
    save(true);
    A.forEach((a) => { a.volume = 1; });
    tell();
  }
  // To a sentence: the one before or after this one.
  function sentence(by) {
    const g = block >= 0 && segAt(at()), i = g ? times.indexOf(g) : -1;
    if (i < 0) return;
    // Going back partway through a sentence starts it again.
    const to = by < 0 && at() - g.start > 2000 ? i : Math.max(0, Math.min(times.length - 1, i + by));
    seek(times[to].start + 1);
  }

  // ---- Windows' own media controls, and the keyboard's media keys
  let shown = '';
  function media() {
    const m = navigator.mediaSession;
    if (!m) return;
    m.playbackState = !s.active ? 'none' : s.want ? 'playing' : 'paused';
    const now = s.active ? `${s.slug}/${s.ch}/${s.title}` : '';
    if (now !== shown) {
      shown = now;
      const b = s.active && window.Ink.book && window.Ink.book('novel', s.slug);
      m.metadata = !now || !window.MediaMetadata ? null : new MediaMetadata({
        title: s.title || `Chapter ${s.ch}`, artist: (b && b.title) || s.book || 'InkShelfs',
        artwork: b && b.cover ? [{ src: new URL(b.cover, location.href).href }] : [],
      });
    }
    const t = total() / 1000;
    try { if (s.active && t > 0) m.setPositionState({ duration: t, position: Math.min(t, at() / 1000), playbackRate: s.rate }); } catch (e) { /* not supported */ }
  }
  if (navigator.mediaSession) {
    const on = (name, fn) => { try { navigator.mediaSession.setActionHandler(name, fn); } catch (e) { /* not supported */ } };
    on('play', play);
    on('pause', pause);
    on('stop', () => player.listenStop());
    on('seekbackward', () => player.listenSkip(-15000));
    on('seekforward', () => player.listenSkip(30000));
    on('seekto', (d) => seek((d.seekTime || 0) * 1000));
    on('previoustrack', () => { if (window.Ink.playStep) window.Ink.playStep(-1); });
    on('nexttrack', () => { if (window.Ink.playStep) window.Ink.playStep(1); });
  }
  addEventListener('pagehide', () => { if (s.want) save(true); });

  // ---- the commands, as the phone's player has them
  const player = {
    listenStart(slug, ch, seg, go, rate) {
      rate = rate || 1;
      if (s.active && s.slug === slug && s.ch === ch && !s.err && !saying) {
        if (rate !== s.rate) player.listenSpeed(rate);
        s.want = go;
        s.ended = false;
        savedAt = '';
        A.forEach((a) => a.pause());
        pending = { seg };
        begin();
        if (!complete) status(run);
        lastTick = performance.now();
        tell();
        tick();
        return;
      }
      lastTick = performance.now();
      open(slug, ch, seg, go, rate);
    },
    listenPlay: play,
    listenPause: pause,
    listenSeek: seek,
    listenSkip: (ms) => { if (blocks.length) seek(snap(at() + ms, ms < 0)); },
    listenSentence: sentence,
    listenSpeed(rate) {
      s.rate = rate;
      A.forEach((a) => { a.playbackRate = rate; });
      notice.playbackRate = rate;
      tell();
    },
    listenSleep(mode, n) {
      s.sleepMode = mode;
      s.sleepLeft = mode === 'min' ? n * 60000 : mode ? n : 0;
      lastTick = performance.now();
      A.forEach((a) => { a.volume = 1; });
      tell();
    },
    listenSleepAdd(min) { if (s.sleepMode === 'min') { s.sleepLeft += min * 60000; A.forEach((a) => { a.volume = 1; }); tell(); } },
    listenStop() {
      if (s.want) save(true);
      run += 1;
      clearTimeout(poll);
      clearTimeout(ticking);
      hush();
      s.active = s.want = false;
      silence();
      A.forEach((a) => { a.volume = 1; });
      blocks = []; times = []; cuts = []; letters = []; key = ''; pending = null; dry = false;
      s.sleepMode = '';
      s.sleepLeft = 0;
      tell();
    },
    listenState: () => JSON.stringify(state()),
    listenTip: () => '',
    parts: () => ({ audio: A.concat(notice), blocks, times, block }), // for the tests
  };
  window.Ink.speaker = player;
})();
