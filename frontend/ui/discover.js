// Discover: find a novel or paste a link, look at it, and add it.
(function () {
  'use strict';
  const { $, $$, el, esc, set, attr, icon, taps, data, store, say, oops, api, manga, num, many, size } = Ink;

  const N = window.NovelBridge || null;
  const isLink = (v) => /^https?:\/\//i.test(v) || (!/\s/.test(v) && /^[\w-]+(\.[\w-]+)+([/?#:]|$)/.test(v));
  const full = (v) => (/^https?:/i.test(v) ? v : 'https://' + v);
  const host = (u) => { try { return new URL(u).hostname.replace(/^www\./, ''); } catch (e) { return String(u || '').slice(0, 40); } };
  // The sites InkShelfs knows, asked for once.
  let sitesGot = null;
  function known() {
    if (!sitesGot) sitesGot = api('NovelSites').then((l) => l || []).catch(() => { sitesGot = null; return []; });
    return sitesGot;
  }
  const EASE = ['verified', 'partial', 'browser-only', 'human-check'];
  const CJK = /[぀-ヿ㐀-鿿가-힯]/;
  const LANGS = { zh: 'Chinese', ja: 'Japanese', ko: 'Korean' };

  // ---------------------------------------------------------------- the page
  const dis = el(`<section class="page dis" aria-label="Discover"><div class="scroll">
    <div class="stack dis-head"><h1 class="title">Discover</h1>
      <form class="dis-find"><input type="text" autocomplete="off" autocapitalize="off" spellcheck="false" enterkeyhint="search" aria-label="Title or link" placeholder="Search titles or paste a link">
        <button type="button" class="text" data-do="paste">Paste</button><button type="button" class="ib" data-do="clear" aria-label="Clear" hidden>${icon('x')}</button><button type="submit" class="ib" aria-label="Search" hidden>${icon('search')}${icon('spin', 'spin')}</button></form>
      <button type="button" class="btn main only-wide" data-do="go">Search</button>
      <p class="muted small" data-at="tip">Titles find novels. For manga, paste a link.</p>
      <div class="dis-recent" data-at="recent" hidden><div class="dis-sub"><h2>Recent</h2><button type="button" class="dis-forget" data-do="forget">Clear</button></div><div class="dis-chips"></div></div></div>
    <div data-at="before" class="dis-before"><button type="button" class="it go dis-row" data-do="options"><span class="dis-ic">${icon('filter')}</span><span class="grow"><b>Search options</b><span class="muted small" data-at="optnote"></span></span>${icon('next')}</button><button type="button" class="it go dis-row" data-do="sites"><span class="dis-ic">${icon('list')}</span><span class="grow"><b>Supported sites</b><span class="muted small">Novels, manga and reader mode</span></span>${icon('next')}</button></div>
    <div class="dis-list"><div class="dis-bar" data-at="bar" hidden></div><div data-at="progress" class="line" style="border:0" hidden><p aria-live="polite"></p><button type="button" class="text" data-do="who">See sites</button></div>
    <div data-at="hits"></div>
    <div data-at="ghosts" class="dis-ghosts" aria-hidden="true" hidden></div>
    <div data-at="more" style="display:flex;justify-content:center;padding:14px 20px;border-top:1px solid var(--line)" hidden><button type="button" class="btn" data-do="more"></button></div>
    <div data-at="wait" class="line" hidden><p></p><button type="button" class="text" data-do="wait"></button></div></div>
    <div class="dis-side" data-at="side" hidden></div>
    <div data-at="state" class="stack dis-state" role="status" hidden></div></div></section>`);
  const at = {};
  $$('[data-at]', dis).forEach((n) => { at[n.dataset.at] = n; });
  const input = $('input', dis), form = $('form', dis);

  // Searching, or reading a link. turn tells an old answer from a new one.
  let turn = 0, find = null, note = null;
  let beside = null; // the preview beside the results, in a wide window
  const choose1 = el('<p class="muted">Choose a novel to see it here.</p>');
  function paint() {
    const typed = !!input.value, split = !!beside || (!!find && find.groups.length > 0);
    dis.classList.toggle('two', split && !note);
    dis.classList.toggle('alone', !!beside && !find);
    at.side.hidden = !Ink.wide() || !split || !!note;
    if (!at.side.hidden && !beside && at.side.firstChild !== choose1) at.side.replaceChildren(choose1);
    $('[data-do="paste"]', form).hidden = typed || !canPaste();
    $('[data-do="clear"]', form).hidden = !typed;
    $('[type="submit"]', form).hidden = !typed;
    at.before.hidden = !!find || !!note;
    at.tip.hidden = (!!find || !!note) && !Ink.wide(); // on a wide window, the links beside it need its line
    const recent = recents();
    at.recent.hidden = !!find || !!note || !recent.length;
    const rkey = recent.join('|');
    if (at.recent.key !== rkey) {
      at.recent.key = rkey;
      $('.dis-chips', at.recent).innerHTML = recent.map((q) => `<button type="button" class="chip" data-do="again" data-q="${esc(q)}">${esc(q)}</button>`).join('');
    }
    set(at.optnote, ['zh', 'ja'].every((l) => langs().includes(l)) ? 'English, Chinese and Japanese sites' : 'English sites');
    const busy = !!find && find.busy && !note;
    at.bar.hidden = !busy;
    $('[type="submit"]', form).classList.toggle('busy', busy);
    // Grey rows where results will be, while sites are still answering.
    const ghosts = busy ? (find.groups.length ? 1 : 4) : 0;
    if (at.ghosts.childElementCount !== ghosts) at.ghosts.innerHTML = '<div class="dis-ghost"><i></i><span><i></i><i></i></span></div>'.repeat(ghosts);
    at.ghosts.hidden = !ghosts;
    at.progress.hidden = !find || !!note;
    at.state.hidden = !note;
    const key = note ? JSON.stringify([note.title, note.text, note.busy, (note.acts || []).map((a) => a[0])]) : '';
    if (at.state.key !== key) {
      at.state.key = key;
      at.state.innerHTML = note ? `${note.busy ? icon('spin', 'spin') : ''}<h2>${esc(note.title)}</h2>${note.text ? `<p>${esc(note.text)}</p>` : ''}<div class="acts">${(note.acts || []).map((a, i) => `<button type="button" class="btn" data-do="act" data-i="${i}">${esc(a[0])}</button>`).join('')}</div>` : '';
    }
    const groups = find && !note ? find.groups : [], shown = find && find.all ? groups : groups.slice(0, 10);
    Ink.keyed(at.hits, shown, (g) => g.key, (g) => {
      const n = el('<button type="button" class="dis-hit" data-do="hit"><span class="grow"><span class="cut2 t"></span><span class="cut muted small"></span><span class="small"></span></span></button>');
      n.prepend(Ink.cover({ title: g.title, cover: g.cover }, 'md'));
      return n;
    }, (n, g) => {
      const [title, author, text] = n.lastElementChild.children, sites = new Set(g.hits.map((h) => h.siteId)).size, own = owned(g);
      Ink.paintCover(n.firstElementChild, { title: g.title, cover: g.cover });
      set(title, Ink.nice(g.title));
      set(author, g.author || '');
      // A novel you have still lists its sites: another one is a separate copy.
      const counts = `${g.mostChapters ? `${sites > 1 ? 'Up to ' : ''}${many(g.mostChapters, 'chapter')}` : 'Chapter count unknown'} · ${many(sites, 'site')}`;
      set(text, own ? `${own.sure ? 'In library' : 'Maybe in library'}${own.site ? ` (${own.site})` : ''} · ${counts}` : counts);
      text.className = 'small ' + (own ? (own.sure ? 't-ok' : 't-warn') : 'muted');
      attr(n, 'aria-pressed', Ink.wide() ? !!beside && beside.key === g.key : null);
    });
    const left = groups.length - shown.length;
    at.more.hidden = left <= 0;
    set($('button', at.more), `Show ${num(left)} more`);
    // A site that's slow, or that took too long.
    const late = find && !find.busy && find.sites.find((s) => /in time/.test(s.error || '')), slow = find && find.busy && find.skip && find.slow && find.pending[0];
    at.wait.hidden = !!note || !(late || slow);
    set($('p', at.wait), slow ? `Waiting for ${slow}` : late ? `${late.name} took too long` : '');
    set($('button', at.wait), slow ? 'Skip' : 'Try again');
    at.wait.run = slow ? find.skip : late ? () => again(late.id) : null;
    if (find) {
      const bad = find.sites.filter((s) => s.error || s.checkUrl).length, left2 = find.pending.length;
      // How many sites there are is known once the first ones answer.
      const all2 = find.sites.length + left2;
      set($('p', at.progress), find.busy ? (all2 ? `Searching… ${num(find.sites.length)} of ${num(all2)} sites` : 'Searching sites…') : [many(groups.length, 'novel'), bad ? `${many(bad, 'site')} didn’t answer` : ''].filter(Boolean).join(' · '));
    }
  }
  // Added since it was found.
  const norm = (u) => String(u || '').replace(/^https?:\/\/(www\.)?/i, '').replace(/[?#].*$/, '').replace(/\/+$/, '').toLowerCase();
  function added(...urls) {
    const want = urls.filter(Boolean).map(norm);
    return data.books.find((b) => b.kind === 'novel' && b.url && want.includes(norm(b.url)));
  }
  // Whether a result is already in the library, by link or by name.
  function owned(g) {
    const link = g.hits.find((h) => h.existingSlug), now = added(...g.hits.map((h) => h.url));
    if (now) return { slug: now.slug, sure: true, site: now.site };
    const o = link ? { slug: link.existingSlug, sure: true } : g.owned ? { slug: g.owned.slug, sure: g.owned.match === 'same' } : null;
    const b = o && Ink.book('novel', o.slug);
    return b ? { slug: o.slug, sure: o.sure, site: b.site } : null;
  }
  function clear() {
    store.put('ink-shared', '');
    shut();
    turn += 1;
    find = null;
    note = null;
    input.value = '';
    paint();
  }
  function go(text) {
    const v = String(text || '').trim();
    if (!v) return;
    store.put('ink-shared', '');
    input.value = v;
    input.blur();
    if (isLink(v)) read(full(v)); else search(v);
  }
  form.addEventListener('submit', (e) => { e.preventDefault(); go(input.value); });
  input.addEventListener('input', () => {
    // What's found stays until there's something else to find.
    if (note && !note.busy) note = null;
    if (!input.value) { turn += 1; find = null; note = null; }
    paint();
  });

  // ------------------------------------------------------------- searching
  const langs = () => store.get('na-search-langs', []) || [];
  const recents = () => (store.get('ink-recent-searches', []) || []).slice(0, 6);
  function remember(text) {
    const t = String(text).trim();
    if (!t || t.length > 80) return;
    store.set('ink-recent-searches', [t].concat(recents().filter((q) => q.toLowerCase() !== t.toLowerCase())).slice(0, 6));
  }
  const optIn = () => store.get('ink-search-more', false);
  async function search(text) {
    shut();
    const mine = ++turn;
    remember(text);
    find = { text, groups: [], sites: [], pending: [], busy: true, all: false, last: null };
    note = null;
    paint();
    await stages(mine, ['quick', 'browser', 'foreign', 'optin']);
  }
  function took(r) {
    // What's on the screen stays where it is. Anything else goes below.
    const all = r.groups || [], shown = (find.all ? find.groups : find.groups.slice(0, 10)).map((g) => g.key);
    const here = shown.map((k) => all.find((g) => g.key === k)).filter(Boolean);
    find.last = r;
    find.groups = here.concat(all.filter((g) => !shown.includes(g.key)));
    find.sites = r.sites || [];
    find.pending = r.pending || [];
  }
  async function stages(mine, list) {
    let error = '';
    for (const s of list) {
      const r = find.last;
      let stage = s;
      if (s === 'browser' && r && !find.pending.length) continue;
      if (s === 'foreign') {
        const can = (r && r.foreignLanguages) || [], want = CJK.test(find.text) ? can : can.filter((l) => langs().includes(l));
        if (!want.length) continue;
        stage = 'foreign:' + want.join(',');
        find.pending = want.map((l) => `${LANGS[l] || l} sites`);
      }
      if (s === 'optin') {
        if (!optIn() || !r || !(r.optInSites || []).length) continue;
        find.pending = r.optInSites;
      }
      paint();
      // Skipped or not, what it finds still counts when it comes.
      const call = api('SearchNovels', find.text, stage).then((x) => { if (mine === turn) { took(x); paint(); } }, (e) => { error = e.message; });
      await new Promise((done) => {
        const slow = setTimeout(() => { if (mine === turn) { find.slow = true; find.skip = stage === 'quick' ? null : done; paint(); } }, 8000);
        call.then(() => { clearTimeout(slow); done(); });
      });
      if (mine !== turn) return;
      find.slow = false;
      find.skip = null;
      paint();
    }
    settle(error);
  }
  function settle(error) {
    find.busy = false;
    find.pending = [];
    if (find.groups.length) note = null;
    else {
      const silent = find.sites.length > 0 && find.sites.every((s) => s.error || s.checkUrl);
      note = !data.online || silent || (error && !find.sites.length)
        ? { title: 'Can’t reach the sites', text: data.online ? error || 'No site answered. They may be busy, or asking you to verify.' : 'You’re offline. Check your internet connection.', acts: [['Try again', () => search(find.text)]].concat(find.sites.length ? [['See sites', who]] : []) }
        : { title: 'Nothing found', text: 'Try fewer words.', acts: [['Search options', options], ['Clear', clear]] };
    }
    paint();
  }
  // One site again, after it's been verified or was too slow.
  async function again(id) {
    const mine = turn, site = find && find.sites.find((s) => s.id === id);
    if (!site) return;
    let error = '';
    note = null;
    find.busy = true;
    find.sites = find.sites.filter((s) => s !== site);
    find.pending = [site.name];
    paint();
    try {
      const r = await api('SearchNovels', find.text, 'site:' + id);
      if (mine === turn) took(r);
    } catch (e) { error = e.message; }
    if (mine === turn) settle(error);
  }
  function who() {
    if (!find) return;
    const a = find;
    Ink.sheet({
      title: 'Sites searched', cancel: 'Close',
      items: a.sites.map((s) => (s.checkUrl ? { two: s.name, hint: 'Asks you to verify', act: 'Verify', run: async () => { if (await Ink.verify(s.checkUrl)) again(s.id); } }
        : s.error ? { two: s.name, hint: s.error, act: 'Try again', run: () => again(s.id) } : { info: s.name, hint: s.found ? many(s.found, 'result') : 'No results' }))
        .concat(a.pending.map((n) => ({ info: n, hint: 'Searching…' }))),
    });
  }
  function options() {
    const before = JSON.stringify([langs(), optIn()]);
    const flip = (codes) => { const on = codes.every((c) => langs().includes(c)); store.set('na-search-langs', on ? langs().filter((l) => !codes.includes(l)) : Array.from(new Set(langs().concat(codes)))); };
    Ink.sheet(() => ({
      title: 'Search options', cancel: 'Done', closed: () => { if (find && JSON.stringify([langs(), optIn()]) !== before) search(find.text); else paint(); },
      items: [
        { sw: 'Chinese and Japanese sites', hint: 'InkShelfs translates after downloading', on: ['zh', 'ja'].every((l) => langs().includes(l)), run: () => flip(['zh', 'ja']) },
        { sw: find && find.last && (find.last.optInSites || []).length ? find.last.optInSites.join(' and ') : 'Royal Road and ScribbleHub', hint: 'You’ll need to verify you’re human', on: optIn(), run: () => store.set('ink-search-more', !optIn()) }],
    }));
  }

  // ---------------------------------------------------------- reading a link
  async function read(url, untested) {
    shut();
    const mine = ++turn;
    note = { title: 'Reading the link…', text: host(url), busy: true, acts: [['Cancel', () => { turn += 1; note = null; paint(); }]] };
    paint();
    const stop = (title, text, acts) => { note = { title, text, acts }; paint(); };
    try {
      let comic = false;
      try { comic = !!(await manga('Recognises', url)); } catch (e) { /* no manga here */ }
      if (mine !== turn) return;
      if (!comic && !untested) {
        const at1 = host(url), l = await known();
        if (mine !== turn) return;
        if (l.length && !l.some((s) => (s.domains || []).some((d) => at1 === d || at1.endsWith('.' + d)))) {
          stop('InkShelfs can try reader mode', 'This site isn’t tested. Reader mode looks for the story text on any page.', [['Try', () => read(url, true)], ['Cancel', () => { note = null; paint(); }]]);
          return;
        }
      }
      const d = comic ? await manga('Preview', url) : await api('DiscoverNovel', url);
      if (mine !== turn) return;
      if (d.checkUrl) {
        stop(`${host(d.checkUrl)} asks you to verify`, 'Complete its check, and the book opens by itself.', [['Verify', async () => { if (await Ink.verify(d.checkUrl) && mine === turn) read(url, true); }], ['Not now', () => { note = null; paint(); }]]);
        return;
      }
      note = null;
      paint();
      if (comic) addManga(d, url); else openPreview({ title: (d.english || d).title, author: (d.english || d).author, cover: d.coverData || d.cover, hits: [{ siteId: d.siteId, siteName: d.siteName || host(url), url, existingSlug: d.existingSlug, owned: d.owned }], owned: d.owned }, d);
    } catch (e) {
      if (mine !== turn) return;
      const m = e.message, retry = ['Try again', () => read(url, untested)];
      if (!data.online || /you.re offline/i.test(m)) stop('You’re offline', 'Check your internet connection, then try again.', [retry]);
      else if (/\b(404|410)\b/.test(m)) stop('That page doesn’t exist', 'Check the link, or search for the title.', [['Clear', clear]]);
      else if (/no chapters found|find the series page|no first chapter|supported site/i.test(m)) stop('This doesn’t look like a book page', 'Paste the link to a novel, a manga series or one of its chapters.', [['Supported sites', () => Ink.openSites()], retry]);
      else if (/bot check|refused|\b(403|429|503)\b/i.test(m)) stop(`${host(url)} refused the request`, 'It may be blocking apps, or too busy.', [retry]);
      else stop('Couldn’t read that link', m, [retry]);
    }
  }
  Ink.openLink = (url) => {
    Ink.goTab('discover', true);
    clear();
    go(url);
  };
  // A link shared from another app. The phone keeps it until it's asked
  // for, which is now or, while the app is starting, when it's ready.
  window.__inkShare = () => {
    const text = N && N.takeShared ? String(N.takeShared() || '') : '';
    if (text) share(text);
    return 'handled';
  };
  function share(text) {
    const links = Array.from(new Set((text.match(/https?:\/\/[^\s<>"'“”]+/gi) || []).map((l) => l.replace(/[).,;:!?\]]+$/, ''))));
    if (!links.length) { say('There’s no link in what you shared'); return; }
    const open = () => {
      const pick = (l) => Ink.openLink(l);
      if (links.length === 1) pick(links[0]);
      else { Ink.goTab('discover', true); Ink.sheet({ title: 'Which link?', cancel: 'Cancel', items: links.slice(0, 20).map((l) => ({ menu: host(l), hint: l.replace(/^https?:\/\/(www\.)?/, '').slice(0, 90), run: () => pick(l) })) }); }
    };
    if (!Ink.layers.length) { open(); return; }
    // Reading, or choosing something: it's kept in Discover's box.
    store.put('ink-shared', links[0]);
    keep();
    say('Link kept in Discover', ['Open', () => {
      for (let i = 0; i < 8 && Ink.layers.length; i++) Ink.back();
      open();
    }]);
  }
  function keep() {
    const link = store.text('ink-shared');
    if (!link || find || (note && note.busy)) return;
    note = null;
    input.value = link;
    paint();
  }

  // ------------------------------------------------------------ the preview
  // Beside the results in a wide window, and a page of its own in others.
  // The one that's open stays open when the window changes.
  function shut() {
    if (!beside) return;
    const p = beside;
    beside = null;
    p.el.remove();
    p.gone();
  }
  function put(page) {
    page.fit(Ink.wide());
    if (!Ink.wide()) { Ink.push(page); return; }
    shut();
    beside = page;
    at.side.replaceChildren(page.el);
    at.side.scrollTop = 0;
    page.shown();
    paint();
  }
  Ink.on('wide', (wide) => {
    if (wide) {
      const p = Ink.stacks.discover.find((x) => x.name === 'preview');
      if (p) { Ink.takePage(p); p.fit(true); beside = p; at.side.replaceChildren(p.el); Ink.showTop(); }
    } else if (beside) {
      const p = beside;
      beside = null;
      p.el.remove();
      p.fit(false);
      Ink.stacks.discover.splice(1, 0, p);
      Ink.showTop();
    }
    paint();
  });
  // g: a result, with every site that has the novel. first: what's already
  // been read for its first site.
  function openPreview(g, first) {
    const hits = g.hits.slice(), o = { i: 0, got: {}, errors: {}, counts: {}, busy: '', comparing: 0, gone: false };
    if (first) o.got[hits[0].url] = first;
    const root = el(`<section class="page pv"><header><button type="button" class="ib" aria-label="Back to Discover" data-do="back">${icon('back')}</button><span class="grow"></span><button type="button" class="ib" aria-label="More" data-do="more">${icon('more', 'b')}</button></header>
      <div class="scroll"><div class="pv-top tint"><div class="grow"><h1></h1><p class="muted"></p><p class="muted"></p></div></div><p class="pv-about"></p>
        <div class="group" style="margin:0;border-top:1px solid var(--line)"><h2 style="font-size:15px;color:var(--ink)">Choose a site</h2><button type="button" class="text" data-do="compare"></button></div><div class="pv-sites lp-rows" role="radiogroup" aria-label="Site"></div></div>
      <footer><p class="small" hidden></p><div class="row" style="gap:8px"></div></footer></section>`);
    const b = { title: Ink.nice(g.title), cover: g.cover || '', kind: 'novel' }, cover = Ink.cover(b);
    $('.pv-top', root).prepend(cover);
    const hit = () => hits[o.i], now = () => o.got[hit().url];
    function countOf(h) {
      const d = o.got[h.url], c = o.counts[h.url];
      if (d) return d.tocMode === 'crawl' ? 'Count unknown' : counted((d.chapters || []).length, (d.chapters || []).filter((x) => x.locked).length);
      if (c === 'busy') return 'Counting…';
      if (c && c.error) return 'Couldn’t count';
      if (c) return c.unknown ? 'Count unknown' : counted(c.total, c.total - c.free);
      return h.chapters ? `About ${num(h.chapters)}` : h.latest || 'Count unknown';
    }
    const counted = (n, paid) => `${many(n, 'chapter')}${paid ? ` · ${num(paid)} paid` : ''}`;
    function paintPage() {
      if (o.gone) return;
      const d = now(), t = d ? d.english || d : null, own = previewOwned(), error = o.errors[hit().url];
      if (t && t.title) b.title = Ink.nice(t.title);
      if (d && d.coverData) b.cover = d.coverData;
      attr(root, 'aria-label', b.title);
      Ink.paintCover(cover, b);
      Ink.tint($('.pv-top', root), b);
      const [h1, who1, meta] = $('.pv-top > .grow', root).children;
      set(h1, b.title);
      set(who1, (t && t.author) || g.author || '');
      set(meta, d ? [d.status, d.tocMode !== 'crawl' && (d.chapters || []).length ? `latest: Ch. ${num(d.chapters[d.chapters.length - 1].number)}` : ''].filter(Boolean).join(' · ') : '');
      set($('.pv-about', root), t ? t.description || 'No description on the site.' : error ? `${hit().siteName} couldn’t be read: ${error}` : 'Loading the description…');
      const cmp = $('[data-do="compare"]', root);
      cmp.hidden = hits.length < 2;
      set(cmp, o.comparing ? 'Stop' : hits.every((h) => o.got[h.url] || o.counts[h.url]) ? 'Compared' : 'Compare sites');
      cmp.disabled = cmp.textContent === 'Compared';
      const sites = $('.pv-sites', root), html = hits.map((h, i) => `<button type="button" class="it" role="radio" aria-checked="${i === o.i}" data-do="site" data-i="${i}"><span class="ring"></span><span class="grow"><b>${esc(h.siteName)}</b></span><small>${esc(countOf(h))}</small></button>`).join('');
      if (sites.last !== html) { sites.last = html; sites.innerHTML = html; }
      // The same novel from another site is a separate book: the site that's
      // picked decides between Open (it's the copy you have) and Get.
      const [text, acts] = $('footer', root).children, sure = own && own.sure, mine = isMine(own);
      text.hidden = !own;
      set(text, !own ? '' : mine ? `In library · from ${own.site}` : sure ? `You have this from ${own.site}. Get makes a separate copy from ${hit().siteName}.` : `You may already have this, from ${own.site}`);
      text.className = 'small ' + (mine ? 't-ok' : sure ? 'muted' : 't-warn');
      const getLabel = error ? 'Try again' : d ? 'Get' : 'Loading…';
      const buttons = mine ? [['open', 'Open', true]]
        : sure ? [['get', getLabel, true], ['open', 'Open yours', false]]
          : [own && ['open', 'Open', false], ['get', getLabel, true]].filter(Boolean);
      const bhtml = buttons.map((x) => `<button type="button" class="btn${x[2] ? ' main' : ''}" data-do="${x[0]}" style="flex:1"${x[0] === 'get' && !d && !error ? ' disabled' : ''}>${x[1]}</button>`).join('')
        + (sure ? `<button type="button" class="ib fill" aria-label="More choices" data-do="choices">${icon('more', 'b')}</button>` : '');
      if (acts.last !== bhtml) { acts.last = bhtml; acts.innerHTML = bhtml; }
    }
    // Whether the picked site is the copy in the library (by its link).
    function isMine(own) {
      const d = now();
      return !!own && !!((d && d.existingSlug) || added(hit().url, d && d.url));
    }
    function previewOwned() {
      const d = now(), got = added(hit().url, d && d.url);
      if (got) return { slug: got.slug, sure: true, site: got.site };
      if (d && d.existingSlug) { const x = Ink.book('novel', d.existingSlug); if (x) return { slug: x.slug, sure: true, site: x.site }; }
      if (d && d.owned) { const x = Ink.book('novel', d.owned.slug); if (x) return { slug: x.slug, sure: d.owned.match === 'same', site: x.site }; }
      return owned(g);
    }
    async function readSite() {
      const h = hit();
      if (o.got[h.url] || o.busy === h.url) return;
      o.busy = h.url;
      delete o.errors[h.url];
      paintPage();
      try {
        const d = await api('DiscoverNovel', h.url);
        if (o.gone) return;
        if (d.checkUrl) {
          o.errors[h.url] = 'it asks you to verify first.';
          say(`${h.siteName} asks you to verify`, ['Verify', async () => { if (await Ink.verify(d.checkUrl)) { delete o.errors[h.url]; o.busy = ''; readSite(); } }]);
        } else o.got[h.url] = d;
      } catch (e) { o.errors[h.url] = e.message; }
      if (o.busy === h.url) o.busy = '';
      paintPage();
    }
    async function compare() {
      if (o.comparing) { o.comparing = 0; Object.keys(o.counts).forEach((k) => { if (o.counts[k] === 'busy') delete o.counts[k]; }); paintPage(); return; }
      const mine = o.comparing = Date.now();
      for (const h of hits) {
        if (mine !== o.comparing || o.gone) return;
        if (o.got[h.url] || o.counts[h.url]) continue;
        o.counts[h.url] = 'busy';
        paintPage();
        let c;
        try { c = await api('CountChapters', h.url); } catch (e) { c = { error: e.message }; }
        if (mine !== o.comparing || o.gone) return;
        o.counts[h.url] = c;
      }
      o.comparing = 0;
      paintPage();
    }
    const page = {
      el: root, name: 'preview', key: g.key || '', shown: paintPage, gone: () => { o.gone = true; off(); },
      // In a wide window its buttons are with its title.
      fit: (wide) => { const f = $('footer', root); if (wide) $('.pv-top > .grow', root).appendChild(f); else root.appendChild(f); },
    };
    const off = Ink.hook('books', paintPage);
    taps(root, {
      back: () => Ink.back(),
      more: () => Ink.sheet({ title: hit().siteName, cancel: 'Close', items: [{ menu: 'Open on site', run: () => Ink.openSite(hit().url) }] }),
      site: (x) => { o.picked = true; o.i = +x.dataset.i; paintPage(); readSite(); },
      compare,
      open: () => { const own = previewOwned(); if (own) Ink.openBook('novel', own.slug); },
      get: () => { if (o.errors[hit().url]) readSite(); else if (now()) addNovel(now(), hit().url, b.title); },
      choices: () => {
        const own = previewOwned(), d = now(), same = (d && d.existingSlug) || added(hit().url, d && d.url);
        Ink.sheet({ title: b.title, cancel: 'Close', items: [
          // Get (a separate copy) is a button of its own; this moves yours instead.
          own && d && !same && { menu: 'Change to this site…', hint: hit().siteName, run: () => Ink.changeSite(own.slug, hit().url) },
          same && { info: 'This is the copy in your library', hint: hit().siteName }].filter(Boolean) });
      },
    });
    paintPage();
    put(page);
    // The most chapters first. If there's a tie, the site that needs its
    // window least.
    if (!first && hits.length > 1) {
      known().then((l) => {
        const ease = (h) => { const s = l.find((x) => x.id === h.siteId); return s ? EASE.indexOf(s.status) : EASE.length; };
        if (!o.gone && !o.picked) { hits.sort((a, c) => (c.chapters || 0) - (a.chapters || 0) || ease(a) - ease(c)); paintPage(); readSite(); }
      });
    } else readSite();
  }

  // --------------------------------------------------------- adding a novel
  // Those the sheets don't already cover in their own words.
  const warnings = (d) => (d.warnings || []).filter((w) => !/paid or locked|verify you are human|real browser|following/i.test(w)).map((w) => ({ box: 'From the site', hint: w, warn: true }));
  function addNovel(d, url, title) {
    const crawl = d.tocMode === 'crawl', all = d.chapters || [], free = all.filter((c) => !c.locked), paid = all.length - free.length, foreign = d.language && d.language !== 'en';
    const last = all.length ? all[all.length - 1].number : 1, from = d.inputKind === 'chapter' && d.inputChapter > 1 ? d.inputChapter : 1;
    const keepAs = (p) => data.settings.keepUpNew !== false && p !== 'range';
    const o = { pick: from > 1 ? 'from' : 'all', a: from, z: Math.min(last, from + 49), keep: false, speed: data.settings.speed || 'balanced', images: data.settings.keepImages !== false };
    o.keep = keepAs(o.pick);
    const warn = warnings(d);
    if (!crawl && !free.length) {
      Ink.sheet({ title, text: d.siteName, cancel: 'Close', items: [{ box: paid ? 'Every chapter is paid' : 'There’s nothing to download', hint: paid ? 'InkShelfs only downloads chapters that are free to read.' : 'This page has no chapters.', bad: true }].concat(warn) });
      return;
    }
    Ink.sheet(() => {
      const a = o.pick === 'all' ? 1 : o.a, z = o.pick === 'range' ? o.z : Infinity, n = free.filter((c) => c.number >= a && c.number <= z).length, wrong = o.pick === 'range' && o.z < o.a;
      return {
        title: 'Which chapters?', text: `${crawl ? '' : `${many(all.length, 'chapter')} on `}${d.siteName || host(url)}`, cancel: 'Cancel',
        go: wrong || (!crawl && !n) ? 'Choose chapters' : crawl ? 'Download' : `Download ${num(n)}`, idle: wrong || (!crawl && !n),
        items: [].concat(
          crawl ? [{ box: 'Chapter count unknown', hint: `${d.siteName || 'This site'} has no full list, so InkShelfs follows its Next links.`, warn: true }] : [],
          paid ? [{ box: `${many(paid, 'chapter')} ${paid === 1 ? 'is' : 'are'} paid`, hint: 'Only free chapters are downloaded.', warn: true }] : [],
          foreign ? [{ box: `Translated from ${LANGS[d.language] || 'the original'}`, hint: 'The original is saved first, then translated a few chapters at a time. You can read the original straight away.', warn: true }] : [], warn,
          [['all', 'All chapters'], ['from', 'From chapter'], ['range', crawl ? 'Up to chapter' : 'Range']].map(([k, label]) => ({ radio: label, on: o.pick === k, run: () => { o.pick = k; o.keep = keepAs(k); } })),
          o.pick === 'from' && from > 1 ? [{ info: 'Starts at', hint: `Ch. ${num(from)}, from your link` }] : [],
          (o.pick === 'from' && from <= 1) || (o.pick === 'range' && !crawl) ? [{ num: 'From chapter', value: o.a, set: (v) => { o.a = Math.max(1, v); } }] : [],
          o.pick === 'range' ? [{ num: 'To chapter', value: o.z, set: (v) => { o.z = v; } }] : [],
          [{ sw: 'Keep up to date', hint: 'Download new chapters when they’re found', on: o.keep, run: () => { o.keep = !o.keep; } }, { head: 'More options' },
            { seg: 'Speed', value: o.speed, opts: [['gentle', 'Gentle'], ['balanced', 'Balanced'], ['fast', 'Fast']], pick: (v) => { o.speed = v; } },
            { sw: 'Keep images', on: o.images, run: () => { o.images = !o.images; } }]),
        run: async () => {
          const link = o.pick === 'from' && from > 1;
          try {
            const r = await api('StartScrape', {
              url, startChapter: link || o.pick === 'all' || (crawl && o.pick === 'range') ? 0 : o.a, endChapter: o.pick === 'range' ? o.z : 0, fromPasted: link,
              concurrency: { gentle: 2, balanced: 4, fast: 8 }[o.speed], skipImages: !o.images, keepUp: o.keep,
            });
            say(r && r.status === 'running' ? 'It’s already downloading' : 'Added', ['View download', () => Ink.goTab('downloads', true)]);
            Ink.soon(300);
          } catch (e) { oops(e); }
        },
      };
    });
  }

  // ----------------------------------------------------------- adding manga
  async function addManga(d, url) {
    const all = d.chapters || [], title = Ink.nice(d.title), here = d.existingSlug && Ink.book('manga', d.existingSlug);
    const where = [d.type || 'Manga', d.siteName, many(all.length, 'chapter')].filter(Boolean).join(' · ');
    if (here) {
      Ink.sheet({ title, text: where, cancel: 'Close', go: 'Open', run: () => Ink.openBook('manga', here.slug), items: [{ box: 'In library', hint: `${num(d.downloaded)} of ${many(all.length, 'chapter')} are saved.` }] });
      return;
    }
    if (!all.length) { Ink.sheet({ title, text: where, cancel: 'Close', items: [{ box: 'There’s nothing to download', hint: 'This series has no chapters on the site.', bad: true }] }); return; }
    let m = null;
    try { m = await manga('GetSettings'); } catch (e) { /* the usual answer */ }
    const first = all[0].number, last = all[all.length - 1].number, keepAs = (p) => (!m || m.autoDownloadNew) && p !== 'range';
    const from = d.inputChapter > 1 ? Math.min(last, d.inputChapter) : 0;
    const o = { pick: from ? 'from' : 'all', a: from || first, z: Math.min(last, (from || first) + 19), keep: keepAs('all') };
    const mb = (n) => (n < 1000 ? `${num(n)} MB` : `${(n / 1000).toFixed(1)} GB`);
    Ink.sheet(() => {
      const n = all.filter((c) => o.pick === 'all' || (c.number >= o.a && (o.pick === 'from' || c.number <= o.z))).length;
      return {
        title, text: where, cancel: 'Cancel', go: n ? `Download ${num(n)}` : 'Choose chapters', idle: !n,
        items: warnings(d).concat([['all', 'All chapters'], ['from', 'From chapter'], ['range', 'Range']].map(([k, label]) => ({ radio: label, on: o.pick === k, run: () => { o.pick = k; o.keep = keepAs(k); } })),
          o.pick === 'all' ? [] : [{ num: 'From chapter', value: o.a, set: (v) => { o.a = Math.max(1, v); } }], o.pick === 'range' ? [{ num: 'To chapter', value: o.z, set: (v) => { o.z = v; } }] : [],
            [{ sw: 'Keep up to date', hint: 'Download new chapters when they’re found', on: o.keep, run: () => { o.keep = !o.keep; } },
              n ? { box: `About ${mb(n * 5)} to ${mb(n * 30)}`, hint: 'Pages are saved as images, usually 5–30 MB a chapter.', warn: true } : { box: 'No chapters in that range', hint: `This series has ${num(first)} to ${num(last)}.`, warn: true }]),
        run: async () => {
          try {
            const r = await manga('Add', url, o.pick === 'all' ? 0 : o.a, o.pick === 'range' ? o.z : 0);
            const slug = typeof r === 'string' ? r : r && r.slug;
            if (slug) await manga('SetKeepUp', slug, o.keep);
            say('Added', ['View download', () => Ink.goTab('downloads', true)]);
            Ink.soon(300);
          } catch (e) { oops(e); }
        },
      };
    });
  }

  // -------------------------------------------------------- supported sites
  const HOW = { verified: 'Works directly', partial: 'Partly uses the site window', 'browser-only': 'Uses the site window', 'human-check': 'May ask you to verify', tested: 'Works directly' };
  Ink.openSites = () => {
    const o = { novels: null, comics: [] };
    const info = (s, comic) => {
      const how = HOW[s.status] || (comic ? 'May ask you to verify' : 'Works directly');
      return { how: [how, LANGS[s.language] ? `${LANGS[s.language]}, translated to English` : ''].filter(Boolean).join(' · '), window: how !== 'Works directly' };
    };
    const row = (s, comic) => {
      const x = info(s, comic);
      return {
        menu: s.name, hint: x.how, run: () => Ink.sheet({
          title: s.name, text: x.how, cancel: 'Close', items: [
            s.example && { menu: 'Try an example', run: () => { Ink.goTab('discover', true); go(s.example); } },
            s.home && { menu: 'Open site', run: () => Ink.openSite(s.home) },
            x.window && s.home && { menu: 'Site window', hint: 'Sign in, or complete its check', run: () => api('OpenSiteBrowser', s.home).catch(oops) }].filter(Boolean),
        }),
      };
    };
    const page = Ink.listPage(() => ({
      title: 'Supported sites', text: 'InkShelfs can also try reader mode on other novel sites. It looks for the story text on the page.',
      items: !o.novels ? [{ info: 'Loading…' }] : [{ head: 'Novels' }].concat(o.novels.map((s) => row(s, false)), o.comics.length ? [{ head: 'Manga' }] : [], o.comics.map((s) => row(s, true))),
    }), { as: { kind: 'sites' } });
    Ink.push(page);
    Promise.all([known(), manga('Sites').catch(() => [])]).then(([a, b]) => { o.novels = a || []; o.comics = b || []; page.paint(); });
  };

  // ---------------------------------------------------------------- pasting
  const canPaste = () => !!((N && N.clipboardText) || (navigator.clipboard && navigator.clipboard.readText));
  async function paste() {
    let t = '';
    try { t = N && N.clipboardText ? N.clipboardText() : await navigator.clipboard.readText(); } catch (e) { say('Press and hold the box to paste'); input.focus(); return; }
    if (!String(t || '').trim()) { say('There’s nothing to paste'); return; }
    go(String(t).trim().slice(0, 500));
  }

  taps(dis, {
    paste, clear, options, who, go: () => go(input.value),
    again: (b) => go(b.dataset.q),
    forget: () => { store.set('ink-recent-searches', []); paint(); },
    wait: () => at.wait.run && at.wait.run(),
    sites: () => Ink.openSites(),
    more: () => { find.all = true; paint(); },
    act: (b) => { const a = note && note.acts[+b.dataset.i]; if (a) a[1](); },
    hit: (b) => { const g = find && find.groups.find((x) => x.key === b.dataset.key); if (g) openPreview(g); },
  });
  ['books', 'hue', 'start'].forEach((name) => Ink.on(name, paint));
  Ink.setPage('discover', {
    el: dis, name: 'discover', shown: () => { keep(); paint(); },
    // Back leaves a message, then what was found.
    esc: () => { if (!note) return false; turn += 1; note = null; if (find && !find.groups.length) find = null; paint(); return true; },
    back: () => {
      if (beside && !find && !note) { shut(); paint(); return true; }
      if (note) { turn += 1; note = null; if (find && !find.groups.length) find = null; paint(); return true; }
      if (find) { clear(); return true; }
      return false;
    },
  });
})();
