// Updates and Downloads, the tabs, and the line for "You're
// offline" or a full phone.
(function () {
  'use strict';
  const { $, $$, el, esc, set, attr, icon, taps, data, say, oops, api, manga, store, num, many, ago, clamp } = Ink;

  // New rows rise into place, a little apart (only these move: the ones
  // already there stay still).
  const calm = matchMedia('(prefers-reduced-motion: reduce)');
  function enter(n, i) {
    if (calm.matches) return;
    n.classList.add('rise');
    n.style.animationDelay = Math.min(i, 8) * 30 + 'ms';
    n.addEventListener('animationend', () => { n.classList.remove('rise'); n.style.animationDelay = ''; }, { once: true });
  }
  // Puts a list of things on the page, keeping what's already there.
  function list(box, items, keyOf, make, fill) {
    const old = new Map(Array.from(box.children).map((n) => [n.dataset.key, n]));
    let before = box.firstElementChild, fresh = 0;
    items.forEach((it) => {
      const k = keyOf(it);
      let n = old.get(k);
      if (n) old.delete(k); else { n = make(it); n.dataset.key = k; enter(n, fresh++); }
      fill(n, it);
      if (n === before) before = before.nextElementSibling; else box.insertBefore(n, before);
    });
    old.forEach((n) => n.remove());
  }
  Ink.keyed = list;

  // ---------------------------------------------------------------- Updates
  const upd = el(`<section class="page" aria-label="Updates"><div class="scroll">
    <div class="stack" style="gap:16px;padding:28px 20px 20px"><h1 class="title">Updates</h1>
      <div class="row" style="gap:14px"><p class="grow muted" data-at="text" aria-live="polite"></p><button type="button" class="btn" data-do="all" data-at="all"></button></div>
      <div class="row" style="gap:8px" data-at="failed" hidden><p class="grow t-warn"></p><button type="button" class="text quiet" data-do="failed">See</button></div></div>
    <p data-at="none" style="padding:32px 20px;border-top:1px solid var(--line);color:var(--ink2);text-wrap:pretty" hidden></p>
    <div data-at="books"></div></div></section>`);
  const up = {};
  $$('[data-at]', upd).forEach((n) => { up[n.dataset.at] = n; });
  const bookOf = (n) => { const k = n.closest('[data-key]').dataset.key, i = k.indexOf(':'); return Ink.book(k.slice(0, i), k.slice(i + 1)); };
  function paintUpdates() {
    const c = data.checks, last = store.get('ink-checked', 0), fresh = data.books.filter((b) => b.fresh > 0);
    set(up.text, c ? (c.total ? `Checking ${num(Math.min(c.done + 1, c.total))} of ${num(c.total)}` : 'Starting…') : last ? `Checked ${ago(last)}` : 'Not checked yet');
    set(up.all, c ? 'Stop' : 'Check all');
    up.all.classList.toggle('main', !c);
    up.failed.hidden = !!c || !data.failed.length;
    set($('p', up.failed), `${num(data.failed.length)} couldn’t be checked`);
    up.none.hidden = !!c || fresh.length > 0;
    set(up.none, last ? 'You’re up to date.' : 'Check all looks for new chapters in every book that isn’t completed on its site. Books with new chapters appear here.');
    list(up.books, fresh, (b) => `${b.kind}:${b.slug}`, (b) => {
      const n = el(`<div class="row" style="align-items:flex-start;gap:14px;padding:16px 8px 16px 20px;border-top:1px solid var(--line)">
        <div class="grow"><button type="button" style="display:block;width:100%;min-height:44px" data-do="open"><span class="cut2" style="font:500 18px/1.2 var(--serif)"></span><span class="muted small" style="display:block;padding-top:3px"></span><span class="muted small" style="display:block"></span></button>
          <div class="row" style="flex-wrap:wrap;gap:8px;padding-top:8px"><button type="button" class="btn" data-do="read"></button><button type="button" class="btn soft" data-do="get">${Ink.actHTML('Download')}</button></div></div>
        <button type="button" class="ib" data-do="more">${icon('more', 'b')}</button></div>`);
      n.prepend(Ink.cover(b, 'xs'));
      return n;
    }, (n, b) => {
      Ink.paintCover(n.firstElementChild, b);
      const [title, text, state] = $('[data-do="open"]', n).children, range = b.freshFrom && b.freshTo && b.freshFrom !== b.freshTo ? `${num(b.freshFrom)}–${num(b.freshTo)}` : num(b.freshTo || b.freshFrom);
      set(title, b.title);
      // Paid chapters are new too, but they can't be downloaded.
      const free = b.fresh - b.freshPaid, all = free > 0 && b.freshSaved >= free;
      set(text, `${num(b.fresh)} new · ${range}`);
      set(state, [all ? 'All saved' : free > 0 ? `${num(b.freshSaved)} of ${num(free)} saved` : '', b.freshPaid ? `${num(b.freshPaid)} paid` : ''].filter(Boolean).join(' · '));
      state.classList.toggle('t-ok', all);
      const read = $('[data-do="read"]', n);
      set(read, b.next ? `Read Ch. ${num(b.next)}` : 'Read');
      read.classList.toggle('main', all);
      $('[data-do="get"]', n).hidden = b.keepUp || !b.freshGet || Ink.jobsOf(b).some((j) => j.kind === 'download' && j.state !== 'problem');
      attr($('[data-do="more"]', n), 'aria-label', `More for ${b.title}`);
    });
  }
  taps(upd, {
    all: () => (data.checks ? Ink.stopChecks() : Ink.checkAll()),
    failed: () => Ink.sheet({ title: `${num(data.failed.length)} couldn’t be checked`, text: 'Your saved chapters are fine.', cancel: 'Close', go: 'Check all again', run: Ink.checkAll, items: data.failed.map((f) => ({ two: f.title, hint: f.error })) }),
    open: (n) => { const b = bookOf(n); if (b) Ink.openBook(b.kind, b.slug, { at: b.freshFrom }); },
    read: (n) => {
      const b = bookOf(n);
      if (!b) return;
      if (b.kind === 'manga') { if (b.nextKey) Ink.look(b.slug, b.nextKey); else Ink.resume(b); } else Ink.read(b.slug, b.next || b.place || b.freshFrom);
    },
    get: async (n) => {
      const b = bookOf(n);
      if (!b) return;
      try {
        const d = await Ink.detail(Ink.idOf(b)), l = d.chapters.filter((c) => c.new && Ink.missing(c));
        if (b.kind === 'manga') await manga('DownloadKeys', b.slug, l.map((c) => c.key));
        else for (const [from, to] of Ink.runs(b.slug, l)) await api('DownloadChapters', b.slug, { from, to });
        Ink.load(); // so it isn't offered again
        if (l.length) say(`Added ${many(l.length, 'chapter')}`, ['View', () => Ink.goTab('downloads', true)]); else say('There’s nothing left to download');
      } catch (e) { oops(e); }
      Ink.changed(Ink.idOf(b));
    },
    more: (n) => {
      const b = bookOf(n);
      if (!b) return;
      const go = (name, ...args) => (b.kind === 'manga' ? manga : api)(name, b.slug, ...args).then(() => Ink.changed(Ink.idOf(b)), oops);
      Ink.sheet(() => ({
        title: b.title, cancel: 'Close', items: [
          { sw: 'Keep up to date', hint: 'Download new chapters when they’re found', on: b.keepUp, run: () => { b.keepUp = !b.keepUp; go('SetKeepUp', b.keepUp); } },
          { menu: 'Clear new', run: () => go('ClearNew') }],
      }));
    },
  });

  // -------------------------------------------------------------- Downloads
  const dl = el(`<section class="page" aria-label="Downloads"><div class="scroll">
    <div class="head" style="padding-bottom:12px"><h1 class="title">Downloads</h1><button type="button" class="text" data-do="pause-all" hidden>${Ink.actHTML('Pause all')}</button><button type="button" class="text" data-do="resume-all" hidden>${Ink.actHTML('Resume all')}</button></div>
    <div class="empty" data-at="none" hidden><p>No downloads</p><button type="button" class="btn main" data-do="find">Find something to read</button></div>
    <div data-at="groups"></div></div></section>`);
  const dn = {};
  $$('[data-at]', dl).forEach((n) => { dn[n.dataset.at] = n; });
  const GROUPS = [['needs', 'Needs you', 't-warn'], ['running', 'Now', 't-ok'], ['waiting', 'Waiting', ''], ['paused', 'Paused', ''], ['problem', 'Problems', 't-bad'], ['done', 'Finished', '']];
  const KIND = { check: 'Check for new', edits: 'Check for edits', open: 'Chapter to read', download: 'Download' };
  const PAUSED = { storage: 'Storage is full', limit: 'Android paused it for today', restored: 'From your backup' };
  const seen = new Set(); // finished jobs that were already here
  // Finished downloads clear by themselves once you've looked at them and
  // gone elsewhere. Anything that failed stays to be retried, and so does
  // what a check for edits found.
  const looked = new Set();
  const settled = (f) => f.kind !== 'edits' && !(f.data && f.data.failed);
  function clearLooked() {
    data.finished.forEach((f) => { if (looked.has(f.id) && settled(f)) Ink.job('clear', f.id); });
    looked.clear();
  }
  function lineOf(j) {
    const kind = j.kind === 'download' ? '' : KIND[j.kind] || '', b = Ink.book(j.media === 'manga' ? 'manga' : 'novel', j.slug), site = b ? b.site : '';
    const count = j.total ? `${num(j.done || 0)} of ${num(j.total)}` : j.done ? `${num(j.done)} so far` : '';
    const join = (...x) => x.filter(Boolean).join(' · ');
    if (j.done_) {
      const d = j.data || {};
      if (j.kind === 'edits') return (d.edited || []).length ? `${many(d.edited.length, 'chapter')} edited` : `No edits in ${many(d.checked || 0, 'chapter')}`;
      return join(`${many(d.saved || 0, d.found ? 'new chapter' : 'chapter')} saved`, d.failed && `${num(d.failed)} failed`, d.nextLocked && 'The next one is paid');
    }
    if (j.state === 'needs') return join(kind || 'Download', `${site || 'The site'} asks you to verify`);
    if (j.state === 'problem') return j.error ? Ink.plain(j.error).title : 'It stopped';
    if (j.state === 'paused') return join(PAUSED[j.why] || 'Paused by you', kind, count);
    if (j.state === 'waiting') return join(Ink.WHY[j.why], kind, count, site);
    if (j.why === 'stalled') return join(Ink.WHY.stalled, kind, count, site);
    return join(kind, count || j.message || 'Starting…', site, j.failed && `${num(j.failed)} failed`);
  }
  function actsOf(j, i, n) { // [what, label, tone]
    if (j.done_) return [j.data && j.data.failed ? ['retry', `Retry ${num(j.data.failed)}`, ''] : null, ['open', 'Open', ''], ['clear', 'Clear', 'quiet']].filter(Boolean);
    const stop = ['cancel', j.state === 'problem' ? 'Dismiss' : 'Cancel', 'quiet'];
    if (j.state === 'needs') return [['verify', 'Verify', ''], stop];
    if (j.state === 'running') return [['pause', 'Pause', ''], j.slug && ['details', 'Details', 'quiet'], stop].filter(Boolean);
    if (j.state === 'paused') return [['resume', 'Resume', ''], stop];
    if (j.state === 'problem') return [['resume', 'Try again', ''], stop];
    return (j.why === 'wifi' ? [['mobile', 'Use mobile data once', ''], ['wifi', 'Change in Settings', '']] : []).concat(i > 0 ? [['up', 'Move up', '']] : [], i < n - 1 ? [['down', 'Move down', '']] : [], [stop]);
  }
  function details(id) {
    const find = () => data.jobs.find((x) => x.id === id);
    let j = find();
    if (!j) return;
    const now = () => {
      j = find() || j;
      const kind = j.media === 'manga' ? 'manga' : 'novel', b = Ink.book(kind, j.slug), log = data.log.get(Ink.idOf({ kind, slug: j.slug })) || [];
      const speed = j.args && j.args.concurrency ? { 2: 'Gentle', 4: 'Balanced', 8: 'Fast' }[j.args.concurrency] || '' : '';
      return {
        title: 'Download details', text: Ink.nice(j.title), cancel: 'Close', closed: () => off(),
        items: [b && b.site && { info: 'Site', hint: b.site }, { info: j.kind === 'edits' ? 'Checked' : 'Saved', hint: j.total ? `${num(j.done || 0)} of ${num(j.total)}` : num(j.done || 0) },
          j.failed && { info: 'Failed', hint: num(j.failed) }, speed && { info: 'Speed', hint: speed },
          { head: 'Log since InkShelfs opened' }].concat(log.length ? log.map(([t, text]) => ({ info: new Date(t).toLocaleTimeString('en-GB'), hint: text })) : [{ info: 'Nothing yet' }]).filter(Boolean),
      };
    };
    const off = Ink.hook('jobs', () => l.paint());
    const l = Ink.sheet(now);
  }
  let first = true;
  function paintDownloads() {
    const all = data.jobs.concat(data.finished.map((f) => Object.assign({}, f, { done_: true, state: 'done' })));
    const going = data.jobs.filter((j) => j.state === 'running' || j.state === 'waiting'), held = data.jobs.filter((j) => j.state === 'paused');
    $('[data-do="pause-all"]', dl).hidden = !going.length;
    $('[data-do="resume-all"]', dl).hidden = !!going.length || !held.length;
    dn.none.hidden = all.length > 0;
    list(dn.groups, GROUPS.filter((g) => all.some((j) => j.state === g[0])), (g) => g[0], (g) => el(`<section><div class="group"><h2 class="${g[2]}">${g[1]}</h2>${g[0] === 'done' ? '<button type="button" class="text quiet" data-do="clear-all">Clear all</button>' : ''}</div><div></div></section>`), (sec, g) => {
      const mine = all.filter((j) => j.state === g[0]);
      list(sec.lastElementChild, mine, (j) => `${j.media}/${j.id}`, (j) => {
        const n = el(`<div class="job"><div class="grow"><div class="name"><h3 class="cut"></h3>${j.done_ ? icon('check', 's') : ''}</div><p></p><span class="meter" role="progressbar" hidden><i></i></span><div class="acts"></div></div></div>`);
        n.prepend(Ink.cover(Ink.book(j.media === 'manga' ? 'manga' : 'novel', j.slug) || { title: j.title, cover: j.cover }, 'xs'));
        if (j.done_ && !first && !seen.has(j.id)) $('svg', n).classList.add('pop');
        if (j.done_) seen.add(j.id);
        return n;
      }, (n, j) => {
        if (j.done_ && !document.hidden && Ink.topPage().el === dl) looked.add(j.id);
        const i = mine.indexOf(j), line = lineOf(j), bar = $('.meter', n), acts = actsOf(j, i, mine.length), key = JSON.stringify(acts);
        n.job = j;
        set($('h3', n), Ink.nice(j.title));
        set($('p', n), line);
        const tick = $('.name svg', n);
        if (tick) tick.style.display = j.data && j.data.failed ? 'none' : '';
        bar.hidden = j.done_ || !j.total || (j.state !== 'running' && j.state !== 'paused');
        attr(bar, 'aria-label', line);
        attr(bar, 'aria-valuenow', j.total ? Math.round((100 * (j.done || 0)) / j.total) : null);
        bar.firstElementChild.style.transform = `scaleX(${j.total ? clamp((j.done || 0) / j.total, 0, 1).toFixed(4) : 0})`;
        if (n.actKey !== key) {
          n.actKey = key;
          $('.acts', n).innerHTML = acts.map((a) => `<button type="button" class="text ${a[2]}" data-do="job" data-k="${a[0]}">${Ink.actHTML(a[1])}</button>`).join('');
        }
      });
    });
    first = false;
  }
  taps(dl, {
    'pause-all': () => Ink.job('pauseAll'),
    'resume-all': () => Ink.job('resumeAll'),
    'clear-all': () => Ink.job('clearAll'),
    find: () => Ink.goTab('discover', true),
    job: async (btn) => {
      const j = btn.closest('.job').job, k = btn.dataset.k;
      if (k === 'details') details(j.id);
      else if (k === 'verify') Ink.verify(j.checkUrl);
      else if (k === 'wifi') Ink.openSettings('Downloads');
      else if (k === 'open') {
        Ink.openBook(j.media === 'manga' ? 'manga' : 'novel', j.slug);
        if (j.done_ && settled(j)) Ink.job('clear', j.id);
      }
      else if (k === 'retry') (j.media === 'manga' ? manga('RetryFailed', j.slug) : api('RetryMissing', j.slug)).then(() => Ink.job('clear', j.id), oops);
      else if (k === 'cancel' && j.state !== 'problem' && j.kind === 'download'
        && !await Ink.ask({ title: 'Cancel this download?', text: 'Chapters already saved are kept. The rest won’t download unless you ask again.', cancel: 'Keep it', go: 'Cancel download' })) return;
      else Ink.job(k, j.id);
    },
  });

  // ------------------------------------------------------------------- tabs
  const bar = $('#tabs');
  bar.innerHTML = `<p class="side-name">InkShelfs</p>${Ink.TABS.map(([k, label]) => `<button type="button" data-do="tab" data-k="${k}">${icon(k === 'downloads' ? 'down' : k)}<span>${label}</span></button>`).join('')}
    <span class="side-gap"></span><button type="button" class="side-more" data-do="quick">${icon('search')}<span>Quick open</span><kbd>Ctrl+K</kbd></button>
    <button type="button" class="side-more" data-do="settings">${icon('gear')}<span>Settings</span></button>`;
  taps(bar, { tab: (b) => Ink.goTab(b.dataset.k), quick: () => Ink.quickOpen(), settings: () => Ink.openSettings() });
  let counts = { updates: null, downloads: null };
  function paintTabs() {
    const fresh = data.books.filter((b) => b.fresh > 0).length, needs = data.jobs.filter((j) => j.state === 'needs').length;
    const problem = data.jobs.some((j) => j.state === 'problem'), waiting = data.jobs.filter((j) => j.kind === 'download').length;
    const inSettings = Ink.wide() && !!Ink.topPage() && !!Ink.topPage().as && Ink.topPage().as.kind === 'settings';
    attr($('[data-do="settings"]', bar), 'aria-current', inSettings ? 'page' : null);
    $$('[data-do="tab"]', bar).forEach((b) => {
      const k = b.dataset.k, n = k === 'updates' ? fresh : k === 'downloads' ? needs : 0, dot = k === 'downloads' && !needs && problem;
      attr(b, 'aria-current', k === Ink.tab() && !inSettings ? 'page' : null);
      attr(b, 'aria-label', Ink.TABS.find((t) => t[0] === k)[1] + (k === 'updates' && n ? `, ${many(n, 'book')} with new chapters` : k === 'downloads' && n ? `, ${n} need${n === 1 ? 's' : ''} you` : dot ? ', there’s a problem' : ''));
      let i = $('i', b);
      if (!n && !dot) { if (i) i.remove(); return; }
      if (!i) { i = el('<i></i>'); b.appendChild(i); }
      i.className = dot ? 'dot' : i.classList.contains('pop') ? 'pop' : '';
      set(i, n ? String(n) : '');
      if (k === 'updates' && counts.updates !== null && n > counts.updates) Ink.again(i, 'pop');
    });
    if (counts.downloads !== null && waiting > counts.downloads) Ink.again($('[data-k="downloads"] svg', bar), 'dip');
    counts = { updates: data.loaded ? fresh : null, downloads: waiting };
  }

  // ----------------------------------------------------------------- banner
  const banner = $('#banner');
  let bannerKey = '';
  function paintBanner() {
    const on = Ink.tab() === 'downloads' ? data.jobs.find((j) => j.state === 'paused' && (j.why === 'storage' || j.why === 'limit')) : null;
    const key = on ? on.why : !data.online ? 'offline' : '';
    if (key === bannerKey) return;
    bannerKey = key;
    banner.hidden = !key;
    banner.className = key === 'storage' ? 'full' : '';
    banner.innerHTML = {
      storage: '<b>Storage is full</b><p>All downloads are paused. You can still read everything you’ve saved.</p><div class="acts"><button type="button" class="text" data-do="again">Try again</button></div>',
      limit: '<b>Android paused downloads for today</b><p>Apps can download in the background for 6 hours a day. Opening InkShelfs continues them.</p>',
      offline: '<b>You’re offline</b><p>Saved books and audio still work.</p>',
    }[key] || '';
    Ink.bars();
  }
  taps(banner, { again: () => Ink.job('resumeAll') });

  // ---- notifications
  // Android is asked once, after you start your first download or check, and
  // after this says why. Nothing depends on the answer.
  let askTimer = 0;
  function askNotices() {
    const N = window.NovelBridge;
    if (askTimer || !N || !N.askNotifications || !N.notificationsOn || store.get('ink-asked-notices', 0)) return;
    if (!data.jobs.some((j) => !j.auto && (j.kind === 'download' || j.kind === 'check' || j.kind === 'edits'))) return;
    askTimer = setTimeout(() => {
      askTimer = 0;
      if (document.hidden || Ink.layers.length) return; // asks later instead
      store.set('ink-asked-notices', 1);
      if (data.settings.notify === false || N.notificationsOn()) return;
      Ink.sheet({
        title: 'Show notifications?', text: 'They show download progress, new chapters, and when a site needs you. Everything they say is also in InkShelfs. You can change this in Settings.',
        items: [], cancel: 'Not now', go: 'Continue', run: () => N.askNotifications(),
      });
    }, 1500);
  }
  ['jobs', 'moved'].forEach((name) => Ink.on(name, askNotices));

  const paint = () => { paintUpdates(); paintDownloads(); paintTabs(); paintBanner(); };
  ['start', 'books', 'jobs', 'moved', 'online', 'hue', 'wide'].forEach((name) => Ink.on(name, name === 'moved' ? () => { paintTabs(); paintBanner(); } : paint));
  Ink.setPage('updates', { el: upd, name: 'updates', shown: paintUpdates });
  Ink.setPage('downloads', { el: dl, name: 'downloads', shown: paintDownloads, leave: clearLooked });
})();
