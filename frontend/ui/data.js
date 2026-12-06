// What the screens show: the library, a book's chapters, the jobs and the
// settings. Each screen listens for "books", "detail", "jobs" and "online".
(function () {
  'use strict';
  const { api, manga, on, emit, fromApp, store, say, oops, many, num } = Ink;

  const data = Ink.data = {
    books: [], loaded: false, jobs: [], finished: [],
    settings: store.get('na-settings', {}),
    // A novel and a manga can have the same slug, so these go by idOf().
    details: new Map(), // a book with its chapters
    problems: new Map(), // why its last check didn't work
    justChecked: new Map(), // when, while the app is open
    log: new Map(), // what happened to each book's chapters: [when, what]
    pages: new Map(), // what's downloading: manga/slug/key -> [done, total]
    checks: null, // "Check all", while it runs: { total, done, books, chapters, failed }
    failed: [], // what the last one couldn't check
    online: navigator.onLine !== false,
  };

  // ---- books
  // Titles in capitals, as some sites write them, are hard to read.
  const SMALL = new Set(['a', 'an', 'and', 'as', 'at', 'but', 'by', 'for', 'from', 'in', 'into', 'nor', 'of', 'on', 'or', 'the', 'to', 'with']);
  function nice(t) {
    t = String(t || '');
    if (/[a-z]/.test(t) || t.replace(/[^A-Z]/g, '').length < 8) return t;
    return t.toLowerCase().replace(/[\p{L}\p{N}'’]+/gu, (w, i) => (i > 0 && SMALL.has(w) ? w : w.charAt(0).toUpperCase() + w.slice(1)));
  }
  const when = (t) => { const v = Date.parse(t); return v > 0 ? v : 0; };
  function novel(n) {
    return {
      kind: 'novel', slug: n.slug, title: nice(n.title), author: n.author || '', site: n.site || '', url: n.url, cover: n.cover || '',
      status: n.status || '', about: n.description || '', total: n.totalChapters, saved: n.cleanCount, failed: n.failedCount, paid: n.lockedCount, gone: n.goneCount,
      fresh: n.newCount, freshFrom: n.newFirst, freshTo: n.newLast, freshSaved: n.newSaved,
      freshGet: n.newGet || 0, freshPaid: n.newPaid || 0, // how many can be downloaded now, and how many are paid
      place: n.lastRead, read: n.readCount, finished: n.finished, next: n.nextUnread, back: n.back ? n.back.chapter : 0,
      at: Math.max(when(n.lastReadAt), when(n.listenedAt)), heard: when(n.listenedAt), added: when(n.addedAt), checked: when(n.checkedAt),
      keepUp: n.keepUp, waiting: n.waiting, more: n.more, noList: n.crawlMode, original: n.untranslatedCount || 0, translation: n.translation || null, bytes: n.sizeBytes || 0,
    };
  }
  function comic(n) {
    return {
      kind: 'manga', slug: n.slug, title: nice(n.title), author: '', site: n.siteName || '', url: n.url, cover: n.cover || '',
      status: n.status || '', about: n.description || '', total: n.total, saved: n.downloaded, failed: n.failed, paid: 0, gone: 0,
      fresh: n.newChapters, freshFrom: n.newFirst, freshTo: n.newLast, freshSaved: n.newSaved, freshGet: n.newGet || 0, freshPaid: 0,
      place: n.readNumber, key: n.readKey, firstKey: n.firstKey, nextKey: n.nextKey, read: n.readCount, finished: n.finished, back: n.backNumber || 0,
      at: when(n.readAt), added: when(n.addedAt), checked: 0, keepUp: n.keepUp, waiting: n.waiting, bytes: n.bytes || 0, type: n.type || '',
    };
  }
  const idOf = (b) => (b.kind === 'manga' ? 'manga/' + b.slug : b.slug);
  const book = (kind, slug) => data.books.find((b) => b.kind === kind && b.slug === slug);

  const cached = store.get('ink-lib', null);
  if (cached) { data.books = cached; data.loaded = true; }

  let hasManga = null;
  let loading = null, again = false;
  // Asking while it's already loading loads once more afterwards.
  function load() {
    if (loading) { again = true; return loading; }
    loading = (async () => {
      do {
        again = false;
        try {
          const novels = (await api('GetNovels')) || [];
          let comics = [];
          try {
            if (hasManga === null) hasManga = !!(await manga('Available'));
            if (hasManga) comics = (await manga('Library')) || [];
          } catch (e) { if (hasManga) comics = null; }
          data.books = novels.map(novel).concat(comics ? comics.map(comic) : data.books.filter((b) => b.kind === 'manga'));
          data.loaded = true;
          store.set('ink-lib', data.books);
          emit('books');
        } catch (e) {
          if (!data.loaded) { data.loaded = true; emit('books'); }
          oops(e);
        }
      } while (again);
      loading = null;
    })();
    return loading;
  }
  // Soon, and once for several changes in a row.
  let soonTimer = 0;
  function soon(ms) {
    if (!soonTimer) soonTimer = setTimeout(() => { soonTimer = 0; load(); }, ms || 600);
  }

  // ---- one book's chapters
  function fullNovel(d) {
    return Object.assign(novel(d), { about: d.description || '', bytes: d.sizeBytes, imageBytes: d.imageBytes, chapters: d.chapters || [], changeBack: d.canGoBack || '' });
  }
  function fullComic(d) {
    const l = (d.chapters || []).map((c) => ({
      number: c.number, key: c.key, id: c.key, title: c.title, url: c.url, state: c.state || '', error: c.error || '',
      pages: c.pages || 0, bytes: c.bytes || 0, removed: !!c.removed, waiting: !!c.wanted, new: !!c.new, read: !!c.read,
    }));
    const n = (f) => l.filter(f).length, num1 = (key) => { const c = key && l.find((x) => x.key === key); return c ? c.number : 0; };
    const old = book('manga', d.slug) || {}, fresh = l.filter((c) => c.new);
    return Object.assign({}, old, {
      kind: 'manga', slug: d.slug, title: nice(d.title), author: d.author || '', site: d.siteName || '', url: d.url, cover: d.cover || '', status: d.status || '', type: d.type || '',
      total: n((c) => !c.removed), saved: n((c) => c.state === 'ok'), failed: n((c) => c.state === 'failed'), paid: 0, gone: 0,
      fresh: fresh.length, freshFrom: fresh.length ? fresh[0].number : 0, freshTo: fresh.length ? fresh[fresh.length - 1].number : 0,
      freshSaved: fresh.filter((c) => c.state === 'ok').length, freshGet: fresh.filter((c) => c.state !== 'ok' && !c.waiting && !c.removed).length, freshPaid: 0,
      place: num1(d.readKey), key: d.readKey || 0, page: d.readKey ? (d.readPage || 0) + 1 : 0, read: n((c) => c.read), finished: l.length > 0 && l.every((c) => c.read),
      back: d.back ? num1(d.back.key) : 0, at: when(d.readAt), added: when(d.addedAt), checked: when(d.checkedAt),
      keepUp: !!d.keepUp, waiting: n((c) => c.waiting), bytes: l.reduce((t, c) => t + c.bytes, 0), mode: d.effectiveReadMode || 'strip',
      about: d.description || '', chapters: l,
    });
  }
  const asking = new Map();
  function detail(slug) { // or an id
    if (asking.has(slug)) { asking.get(slug).again = true; return asking.get(slug).done; }
    const comic1 = slug.startsWith('manga/');
    const ask = { again: false };
    ask.done = (async () => {
      let d;
      try {
        do {
          ask.again = false;
          d = await (comic1 ? manga('Series', slug.slice(6)) : api('GetNovel', slug));
        } while (ask.again);
      } finally { asking.delete(slug); }
      const full = comic1 ? fullComic(d) : fullNovel(d);
      full.index = new Map(full.chapters.map((c, i) => [c.number, i]));
      data.details.set(slug, full);
      while (data.details.size > 8) data.details.delete(data.details.keys().next().value);
      emit('detail', slug);
      return full;
    })();
    asking.set(slug, ask);
    return ask.done;
  }
  const detailTimers = new Map();
  function detailSoon(slug, ms) {
    if (!data.details.has(slug) || detailTimers.has(slug)) return;
    detailTimers.set(slug, setTimeout(() => { detailTimers.delete(slug); detail(slug).catch(() => {}); }, ms || 500));
  }
  // A change made here shows at once; the app's own answer follows.
  function changed(slug) {
    detailSoon(slug, 150);
    soon(400);
  }

  // ---- jobs
  const jobsOf = (b) => data.jobs.filter((j) => j.slug === b.slug && (j.media === 'manga') === (b.kind === 'manga'));
  // Why a download waits, or (stalled) gets nothing back while it runs.
  const WHY = { wifi: 'Waiting for Wi-Fi', offline: 'Waiting for internet', window: 'Waiting for InkShelfs to open',
    unreachable: 'No response · trying again soon', stalled: 'No response · still trying' };
  // One status for each book, the most pressing first.
  function statusOf(b) {
    const js = jobsOf(b), find = (f) => js.find(f);
    if (find((j) => j.state === 'needs')) return ['Needs you', 't-warn'];
    if (find((j) => j.state === 'problem')) return ['Problem', 't-bad'];
    if (b.failed) return [`${num(b.failed)} failed`, 't-bad'];
    const run = find((j) => j.state === 'running' && j.kind !== 'check');
    if (run && run.why === 'stalled') return ['No response', 't-warn'];
    if (run) return [run.total && run.kind === 'download' ? `${num(run.done || 0)} of ${num(run.total)} saved` : 'Downloading', 't-ok'];
    if (find((j) => j.state === 'running')) return ['Checking…', ''];
    if (find((j) => j.state === 'paused')) return ['Paused', ''];
    const wait = find((j) => j.state === 'waiting');
    if (wait) return [WHY[wait.why] || 'Waiting', ''];
    if (b.fresh) return [`${num(b.fresh)} new`, 't-new'];
    if (b.finished) return ['Finished', ''];
    // If it needs two lines, they're "Ch. 14" and "of 28".
    if (b.place) return [`Ch.\u00a0${num(b.place)} of\u00a0${num(b.total)}`, ''];
    return ['Not started', ''];
  }
  const started = (b) => b.place > 0 || b.read > 0;
  function setJobs(s) {
    const before = data.jobs;
    data.jobs = (s && s.jobs) || [];
    data.finished = (s && s.finished) || [];
    // Nothing is downloading for manga that has no jobs going.
    Array.from(data.pages.keys()).forEach((k) => {
      if (!data.jobs.some((j) => j.media === 'manga' && j.state === 'running' && k.startsWith(`manga/${j.slug}/`))) data.pages.delete(k);
    });
    data.jobs.forEach((j) => {
      if (j.state !== 'needs' || before.some((x) => x.id === j.id && x.state === 'needs')) return;
      notify('muteNeeds', `${nice(j.title)} needs you`, 'A site asks you to verify. Open InkShelfs to continue.');
    });
    emit('jobs');
    checksDone();
  }
  const job = (what, id) => api('JobAction', what, id || 0).catch(oops);
  function verify(url) { return api('Verify', url).catch(oops); }

  function notify(kind, title, text) { // only when you're not looking
    // On desktop the window can be behind another, and still count as shown.
    const away = document.hidden || (Ink.desktop && !document.hasFocus());
    if (data.settings.notify !== false && !data.settings[kind] && away) api('Notify', title, text).catch(() => {});
  }
  function chime() { // a download finished
    const C = window.AudioContext || window.webkitAudioContext;
    if (data.settings.chime === false || !C || (Ink.playing && Ink.playing() && Ink.playing().want)) return;
    try {
      const ctx = new C();
      [659.25, 987.77].forEach((f, i) => {
        const o = ctx.createOscillator(), g = ctx.createGain(), t = ctx.currentTime + i * 0.16;
        o.type = 'sine';
        o.frequency.value = f;
        g.gain.setValueAtTime(0, t);
        g.gain.linearRampToValueAtTime(0.12, t + 0.02);
        g.gain.exponentialRampToValueAtTime(0.0001, t + 0.7);
        o.connect(g);
        g.connect(ctx.destination);
        o.start(t);
        o.stop(t + 0.75);
      });
      setTimeout(() => ctx.close(), 1400);
    } catch (e) { /* no sound here */ }
  }

  // ---- checking for new chapters
  function check(b) {
    data.problems.delete(idOf(b));
    emit('detail', idOf(b));
    return (b.kind === 'manga' ? manga('CheckUpdates', b.slug) : api('UpdateNovel', b.slug)).catch(oops);
  }
  async function checkAll() {
    let n = 0;
    // Counting starts first: a quick check can end before this is told how
    // many there are.
    const c = data.checks = { total: 0, done: 0, books: 0, chapters: 0, failed: [] };
    try {
      const r = await api('CatchUp');
      n = (r && r.queued) || 0;
      if (hasManga) { const m = await manga('CheckAll', false); n += typeof m === 'number' ? m : (m && m.queued) || 0; }
    } catch (e) { oops(e); }
    if (data.checks !== c) return; // stopped
    if (!n) { data.checks = null; say('There’s nothing to check. Completed books are left alone.'); return; }
    c.total = n;
    emit('jobs');
    checksDone();
  }
  function stopChecks() {
    const c = data.checks;
    data.checks = null;
    data.jobs.filter((j) => j.kind === 'check').forEach((j) => job('cancel', j.id));
    emit('jobs');
    if (c) say('Stopped. New chapters found so far are kept.');
  }
  function checked(kind, d) {
    const id = idOf({ kind, slug: d.slug }), found = (d.new || []).length + (d.freed || 0), n = found || (d.more && !d.locked ? 1 : 0);
    if (d.error) data.problems.set(id, d.error); else { data.problems.delete(id); data.justChecked.set(id, Date.now()); }
    const c = data.checks;
    if (c) {
      c.done += 1;
      if (n) { c.books += 1; c.chapters += n; }
      if (d.error) c.failed.push({ slug: d.slug, title: nice(d.title), error: d.error });
      emit('jobs');
      setTimeout(checksDone, 300);
    } else if (!d.auto) {
      if (d.error) say(`${nice(d.title)}: ${d.error}`);
      else if (found) say(`${many(found, 'new chapter')}`, ['Show', () => Ink.openBook(kind, d.slug, { at: (d.new || [])[0] })]);
      else say(d.more && !d.locked ? 'More chapters are available' : 'You’re up to date');
    }
    emit('detail', id);
    changed(id);
  }
  function checksDone() {
    const c = data.checks;
    if (!c || !c.total || data.jobs.some((j) => j.kind === 'check' && (j.state === 'running' || j.state === 'waiting'))) return;
    if (c.done < c.total && Date.now() - (c.idle || (c.idle = Date.now())) < 2500) { setTimeout(checksDone, 800); return; }
    data.checks = null;
    data.failed = c.failed;
    store.set('ink-checked', Date.now());
    emit('jobs');
    if (c.chapters) {
      const text = `${many(c.chapters, 'new chapter')} in ${many(c.books, 'book')}`;
      notify('muteNew', text, 'Open InkShelfs to see them.');
      say(text, ['Show', () => Ink.goTab('updates', true)]);
    } else say(c.failed.length ? `No new chapters. ${num(c.failed.length)} couldn’t be checked.` : 'You’re up to date');
  }

  // What happened to a book's chapters while the app has been open.
  function note(id, text) {
    const l = data.log.get(id) || [];
    l.unshift([Date.now(), text]);
    if (l.length > 60) l.length = 60;
    data.log.delete(id);
    data.log.set(id, l);
    while (data.log.size > 20) data.log.delete(data.log.keys().next().value);
  }
  const how = (n, state, error) => (state === 'ok' ? `Ch. ${num(n)} saved` : state === 'failed' ? `Ch. ${num(n)} failed${error ? ': ' + Ink.plain(error).short : ''}` : state === 'locked' ? `Ch. ${num(n)} is paid on the site` : '');

  // ---- what the app says as it happens
  on('start', async () => {
    fromApp('jobs', setJobs);
    fromApp('chapter', (d) => {
      const full = data.details.get(d.slug);
      const c = full && full.chapters.find((x) => x.id === d.id), said = how(d.number || (c && c.number), d.state, d.error);
      if (said && (d.number || c)) note(d.slug, said);
      if (c) {
        c.state = d.state; c.error = d.error || ''; c.waiting = false;
        if (d.title) c.title = d.title;
        emit('chapter', d.slug);
      } else if (full) detailSoon(d.slug);
      emit('saved', d);
      soon(1500);
    });
    fromApp('checked', (d) => checked('novel', d));
    fromApp('manga:checked', (d) => checked('manga', d));
    fromApp('library', (d) => {
      if (d.deleted) {
        data.details.delete(d.slug);
        Ink.dropPages((p) => p.as && p.as.kind === 'novel' && p.as.slug === d.slug);
      } else if (d.slug) detailSoon(d.slug, 200);
      soon();
    });
    ['downloaded', 'edits'].forEach((name) => fromApp(name, (d) => {
      const r = d.result || {};
      if (name === 'downloaded' && r.saved) {
        notify('muteDone', nice(d.title), `${many(r.saved, 'chapter')} saved`);
        if (!r.failed) chime();
      }
      changed(d.slug);
    }));
    fromApp('translated', (d) => {
      emit('translated', d);
      if (d.slug) detailSoon(d.slug, 1500);
      soon(3000);
    });
    ['library', 'downloaded', 'chapter', 'page'].forEach((name) => fromApp('manga:' + name, (d) => {
      const r = d.result || {}, n = r.saved || r.downloaded || 0;
      if (name === 'downloaded' && n) {
        notify('muteDone', nice(d.title), `${many(n, 'chapter')} saved`);
        if (!r.failed) chime();
      }
      const id = 'manga/' + d.slug, key = d.key || d.chapter, full = data.details.get(id);
      if (name === 'page') {
        data.pages.set(`${id}/${key}`, [d.done, d.total]);
        emit('page', d);
      } else if (name === 'chapter') {
        data.pages.set(`${id}/${key}`, [0, 0]); // it's starting
      } else if (d.deleted) {
        data.details.delete(id);
        Ink.dropPages((p) => p.as && p.as.kind === 'manga' && p.as.slug === d.slug);
      } else if (name === 'library' && key) { // saved, or it failed
        data.pages.delete(`${id}/${key}`);
        // It says which chapter, and the chapter says how it went.
        (full || data.jobs.some((j) => j.media === 'manga' && j.slug === d.slug) ? detail(id) : Promise.resolve(null)).then((x) => {
          const c = x && x.chapters.find((y) => y.key === key), said = c && !c.waiting ? how(c.number, c.state, c.error) : '';
          if (said) note(id, said);
          emit('comic', d);
        }, () => {});
      } else if (full) detailSoon(id, 200);
      if (name === 'chapter') emit('detail', id);
      emit('manga:' + name, d);
      if (name !== 'page') soon(name === 'chapter' ? 2000 : 600);
    }));
    const net = () => { data.online = navigator.onLine !== false; emit('online'); };
    addEventListener('online', net);
    addEventListener('offline', net);
    // What happened while the app was in the background.
    document.addEventListener('visibilitychange', () => {
      if (document.hidden) return;
      net();
      api('GetJobs').then(setJobs).catch(() => {});
      soon(100);
    });

    load();
    api('GetJobs').then(setJobs).catch(() => {});
    api('GetSettings').then((s) => {
      if (!s) return;
      data.settings = Object.assign({}, data.settings, s);
      store.set('na-settings', data.settings);
      if (s.theme && s.theme !== store.text('na-theme')) { store.put('na-theme', s.theme); Ink.applyTheme(); }
      emit('settings');
    }).catch(() => {});
  });

  // Saved one at a time, each with everything as it is by then: two saves
  // at once could end in the wrong order, and lose the newer choice.
  let saves = Promise.resolve();
  function saveSettings(patch) {
    data.settings = Object.assign({}, data.settings, patch);
    store.set('na-settings', data.settings);
    if (patch.theme) { store.put('na-theme', patch.theme); Ink.applyTheme(); }
    emit('settings');
    saves = saves.then(() => api('SaveSettings', data.settings)).catch(oops);
    return saves;
  }

  Object.assign(Ink, { idOf, book, load, soon, detail, detailSoon, changed, jobsOf, statusOf, started, job, verify, check, checkAll, stopChecks, saveSettings, nice, WHY });
})();
