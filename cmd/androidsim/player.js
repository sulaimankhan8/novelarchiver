// Stands in for ChapterPlayer: it makes no sound, but it keeps time through
// a chapter's real sentences and reports like the phone's player does.
// Open the page with ?silent to leave it out.
(function () {
  if (/[?&]silent/.test(location.search)) return;
  var N = window.NovelBridge, KEY = 'sim-player', MS = 55; // a letter
  var s = { active: false, rate: 1, sleepMode: '', sleepLeft: 0 }, timer = 0, savedAt = '', last = 0;
  function call(method, args) {
    return fetch('/__call', { method: 'POST', body: JSON.stringify({ method: method, args: JSON.stringify(args) }) })
      .then(function (r) { return r.json(); }).then(function (o) { return JSON.parse(o.payload || 'null'); });
  }
  function segNow() {
    var t = s.times || [];
    for (var i = t.length - 1; i >= 0; i--) if (t[i][1] <= s.ms) return t[i];
    return t[0] || [-1, 0, 0];
  }
  function state() {
    if (!s.active) return { active: false, rate: s.rate, sleepMode: s.sleepMode, sleepLeft: s.sleepLeft };
    var g = segNow();
    return { active: true, slug: s.slug, ch: s.ch, title: s.title, book: s.book, prev: 0, next: s.next, ms: s.ms, total: s.total,
      rendered: s.total, complete: s.total > 0, ended: !!s.ended, playing: !!s.want && s.total > 0, want: !!s.want, waiting: !!s.want && !s.total,
      pct: 0, waitSec: 0, seg: g[0], segStart: g[1], segEnd: g[2], state: 'ready', err: s.err || '', notice: '',
      rate: s.rate, sleepMode: s.sleepMode, sleepLeft: s.sleepLeft };
  }
  function push() { if (window.__inkListen) window.__inkListen(state()); }
  function save(done) {
    if (!s.active || !s.total) return;
    var at = s.slug + '/' + s.ch + '/' + segNow()[0];
    if (!done && !s.want && at === savedAt) return;
    savedAt = at;
    call('Listen.Position', [s.slug, s.ch, segNow()[0], done ? 1 : 0]);
  }
  function tick() {
    var now = performance.now(), ticks = 0;
    if (s.want && s.total) {
      s.ms += (now - last) * s.rate;
      if (Math.floor(now / 5000) !== Math.floor(last / 5000)) save(false);
      if (s.sleepMode === 'min' && (s.sleepLeft -= now - last) <= 0) { s.sleepMode = ''; N.listenPause(); }
      if (s.ms >= s.total) {
        save(true);
        if (s.next) { N.listenStart(s.slug, s.next, 0, true, s.rate); } else { s.want = false; s.ended = true; s.ms = s.total; }
      }
    }
    last = now;
    push();
    clearTimeout(timer);
    if (s.active && s.want) timer = setTimeout(tick, 500);
  }
  function want(v) { if (v) savedAt = ''; s.want = v; if (!v) save(false); last = performance.now(); tick(); }
  N.listenStart = function (slug, ch, seg, play, rate) {
    s.rate = rate;
    if (s.active && s.slug === slug && s.ch === ch && s.total) {
      var t = s.times.find(function (x) { return x[0] >= seg; });
      s.ms = t ? t[1] : 0;
      s.ended = false;
      want(play);
      return;
    }
    save(false);
    s = { active: true, slug: slug, ch: ch, title: 'Chapter ' + ch, book: '', ms: 0, total: 0, want: play, rate: rate, sleepMode: s.sleepMode, sleepLeft: s.sleepLeft };
    var mine = s;
    push();
    Promise.all([call('Listen.Chapter', [slug, ch]), fetch('/library/' + encodeURIComponent(slug) + '/listen/' + ch + '/script').then(function (r) { return r.json(); })]).then(function (a) {
      if (mine !== s) return;
      var at = 0;
      s.title = a[0].title; s.book = a[0].book; s.next = a[0].nextListen || 0;
      s.times = a[1].segments.map(function (g) { var t = [g[0], at, at + Math.max(400, g[5] * MS)]; at = t[2]; return t; });
      s.total = at;
      var t = s.times.find(function (x) { return x[0] >= seg; });
      s.ms = t ? t[1] : 0;
      want(play);
    }).catch(function (e) { s.err = String(e); s.want = false; push(); });
  };
  N.listenPlay = function () { want(true); };
  N.listenPause = function () { want(false); };
  N.listenSeek = function (ms) { s.ms = Math.max(0, Math.min(ms, s.total - 1)); tick(); };
  N.listenSkip = function (ms) { N.listenSeek(s.ms + ms); };
  N.listenSpeed = function (r) { s.rate = r; push(); };
  N.listenSleep = function (mode, n) { s.sleepMode = mode; s.sleepLeft = mode === 'min' ? n * 60000 : n; push(); };
  N.listenSleepAdd = function (m) { s.sleepLeft += m * 60000; push(); };
  N.listenStop = function () { s.want = false; save(false); s = { active: false, rate: s.rate, sleepMode: '', sleepLeft: 0 }; push(); };
  N.listenTip = function () { return ''; };
  N.listenState = function () { return JSON.stringify(state()); };
  N.setBars = function (top, bottom, topLight, bottomLight) { window.__bars = [top, bottom, topLight, bottomLight]; };
})();
