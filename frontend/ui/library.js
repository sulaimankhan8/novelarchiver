// Library: what you're reading, then every book.
(function () {
  'use strict';
  const { $, el, set, attr, icon, taps, store, data, oops, api, num } = Ink;

  const saved = store.get('ink-shelf', {});
  const view = { kind: saved.kind || 'all', show: 'All', state: 'Any', sort: saved.sort || 'Last read', q: '', searching: false };

  const page = el(`<section class="page lib" aria-label="Library"><div class="scroll">
    <div class="head"><h1 class="title">Library</h1>
      <button type="button" class="ib" aria-label="Search your library" aria-expanded="false" data-do="search">${icon('search')}</button>
      <button type="button" class="ib" aria-label="Filter and sort" data-do="filter">${icon('filter')}</button>
      <button type="button" class="ib" aria-label="Settings" data-do="settings">${icon('gear')}</button></div>
    <div data-at="q" style="padding:0 20px 12px" hidden><input class="field" type="search" enterkeyhint="search" autocomplete="off" aria-label="Search your library by title, author or site" placeholder="Title, author or site"></div>
    <div data-at="cont" class="cont tint" hidden></div>
    <div data-at="first" class="first" hidden>
      <div class="shelf" aria-hidden="true"><i style="width:34px;height:148px;background:#1F4E79"></i><i style="width:26px;height:132px;background:#8C2F39"></i><i style="width:42px;height:156px;background:#2C6148"></i><i style="width:30px;height:140px;background:#85560F"></i></div>
      <h2>Your books will be here, ready to read offline.</h2>
      <div class="stack"><button type="button" class="btn main" data-do="find">Find something to read</button><button type="button" class="btn" data-do="restore">Restore a backup</button></div></div>
    <div data-at="kinds" class="kinds" role="group" aria-label="Show" hidden></div>
    <div class="lib-tools" data-at="tools"><button type="button" class="text quiet" aria-haspopup="true" data-do="show-menu"></button><button type="button" class="text quiet" aria-haspopup="true" data-do="sort-menu"></button></div>
    <div data-at="filtered" class="line" style="border:0;padding-top:8px" hidden><p></p><button type="button" class="text" data-do="clear">Clear filters</button></div>
    <p data-at="none" class="muted" style="padding:40px 20px;text-align:center" hidden>No books match.</p>
    <div data-at="grid" class="grid"></div></div></section>`);
  const at = {};
  page.querySelectorAll('[data-at]').forEach((n) => { at[n.dataset.at] = n; });
  const input = $('input', at.q);
  at.kinds.innerHTML = [['all', 'All'], ['novel', 'Novels'], ['manga', 'Manga']].map((k) => `<button type="button" data-do="kind" data-k="${k[0]}">${k[1]}</button>`).join('');

  const TESTS = {
    New: (b) => b.fresh > 0,
    Reading: (b) => Ink.started(b) && !b.finished,
    'Not started': (b) => !Ink.started(b),
    Finished: (b) => b.finished,
    'Needs attention': (b) => b.failed > 0 || Ink.jobsOf(b).some((j) => j.state === 'needs' || j.state === 'problem'),
  };
  const siteState = (b) => (/complet|finish|ended/i.test(b.status) ? 'Completed' : /ongoing|active|serial|publishing/i.test(b.status) ? 'Ongoing' : '');
  const SORTS = {
    'Last read': (a, b) => b.at - a.at || b.added - a.added,
    'Recently added': (a, b) => b.added - a.added,
    Title: (a, b) => a.title.localeCompare(b.title),
    'Most chapters': (a, b) => b.total - a.total,
  };

  // Each book keeps its place in the page: only what changed is touched, so
  // covers never reload and the page never jumps.
  const cells = new Map(); // key -> { el, cover, status, more }
  const keyOf = (b) => b.kind + ':' + b.slug;
  function cell(b) {
    const c = { el: el(`<div><button type="button" class="cover" data-do="open"></button><div class="under"><span></span><button type="button" class="ib" data-do="more">${icon('more', 's b')}</button></div></div>`) };
    c.el.dataset.key = keyOf(b);
    c.open = $('.cover', c.el);
    c.cover = Ink.cover(b);
    c.open.appendChild(c.cover);
    c.status = $('span', $('.under', c.el));
    c.more = $('.ib', c.el);
    return c;
  }
  let intro = true, cont = null, contKey = '';
  function paint() {
    const all = data.books, some = all.length > 0, q = view.q.trim().toLowerCase();
    const plain = view.show === 'All' && view.state === 'Any' && !q;
    at.q.hidden = !view.searching;
    attr($('[data-do="search"]', page), 'aria-expanded', view.searching);
    at.first.hidden = some || !data.loaded;
    at.kinds.hidden = !some;
    at.tools.hidden = !some;
    set(at.tools.children[0], view.show === 'All' && view.state === 'Any' ? 'All books' : [view.show !== 'All' ? view.show : '', view.state !== 'Any' ? view.state : ''].filter(Boolean).join(', '));
    set(at.tools.children[1], view.sort);
    attr(at.tools.children[0], 'aria-label', `Show: ${at.tools.children[0].textContent}`);
    attr(at.tools.children[1], 'aria-label', `Sort by: ${view.sort}`);
    at.kinds.childNodes.forEach((b) => attr(b, 'aria-pressed', b.dataset.k === view.kind));

    let list = all.filter((b) => (view.kind === 'all' || b.kind === view.kind) && (!q || `${b.title} ${b.author} ${b.site}`.toLowerCase().includes(q)));
    if (TESTS[view.show]) list = list.filter(TESTS[view.show]);
    if (view.state !== 'Any') list = list.filter((b) => siteState(b) === view.state);
    list = list.slice().sort(SORTS[view.sort] || SORTS['Last read']);
    at.filtered.hidden = plain || !some;
    set($('p', at.filtered), [view.show !== 'All' ? view.show : '', view.state !== 'Any' ? view.state : '', q ? `“${view.q.trim()}”` : ''].filter(Boolean).join(' · '));
    at.none.hidden = !some || list.length > 0;

    paintContinue(plain && !view.searching);

    if (!data.loaded) {
      if (!at.grid.firstChild) at.grid.innerHTML = '<div class="blank"></div>'.repeat(6);
      return;
    }
    at.grid.querySelectorAll('.blank').forEach((n) => n.remove());
    const keep = new Set();
    let before = at.grid.firstElementChild;
    list.forEach((b, i) => {
      const k = keyOf(b);
      let c = cells.get(k);
      if (!c) {
        c = cell(b);
        cells.set(k, c);
        if (intro) { // covers rise once, when the app starts
          c.el.classList.add('rise');
          c.el.style.animationDelay = Math.min(i, 8) * 40 + 'ms';
          c.el.addEventListener('animationend', () => { c.el.classList.remove('rise'); c.el.style.animationDelay = ''; }, { once: true });
        }
      }
      keep.add(k);
      paintCell(c, b);
      if (c.el === before) before = before.nextElementSibling;
      else at.grid.insertBefore(c.el, before);
    });
    cells.forEach((c, k) => {
      if (keep.has(k)) return;
      c.el.remove();
      if (!all.some((b) => keyOf(b) === k)) cells.delete(k);
    });
    intro = false;
  }
  function paintCell(c, b) {
    Ink.paintCover(c.cover, b);
    const [state, tone] = Ink.statusOf(b);
    // Copies of one novel from different sites are told apart by their site.
    const twin = b.site && data.books.some((x) => x !== b && x.kind === b.kind && String(x.title).toLowerCase() === String(b.title).toLowerCase());
    const text = twin ? `${b.site} · ${state}` : state;
    set(c.status, text);
    if (c.status.className !== tone) c.status.className = tone;
    attr(c.open, 'aria-label', `${b.title}${b.kind === 'manga' ? ', manga' : ''}, ${text}`);
    attr(c.more, 'aria-label', `More for ${b.title}`);
  }
  // The book you read or listened to last, unless you finished it.
  function paintContinue(show) {
    const b = data.books.reduce((x, y) => (y.at > (x ? x.at : 0) && Ink.started(y) ? y : x), null);
    at.cont.hidden = !show || !b;
    cont = b;
    if (!b) return;
    if (contKey !== keyOf(b)) {
      if (contKey) Ink.again(at.cont, 'rise'); // another book to continue
      contKey = keyOf(b);
      at.cont.replaceChildren(el('<button type="button" class="cover" data-do="open-cont"></button>'), el('<div><div><h2 class="cut2"></h2><p class="muted small cut2"></p></div><button type="button" class="btn main" data-do="continue"></button></div>'));
      $('.cover', at.cont).appendChild(Ink.cover(b));
    } else Ink.paintCover($('.cv', at.cont), b);
    Ink.tint(at.cont, b);
    attr($('.cover', at.cont), 'aria-label', `Open ${b.title}`);
    set($('h2', at.cont), b.title);
    set($('p', at.cont), b.finished ? 'Finished' : `Ch. ${num(b.place)} of ${num(b.total)}`);
    set($('.btn', at.cont), b.finished ? 'Open' : 'Continue');
  }

  const find = (b) => { const [kind, slug] = [b.closest('[data-key]').dataset.key.split(':')[0], b.closest('[data-key]').dataset.key.replace(/^[^:]*:/, '')]; return Ink.book(kind, slug); };
  taps(page, {
    search: () => search(!view.searching),
    filter: () => Ink.sheet(() => ({
      title: 'Filter and sort', cancel: 'Done', items: [
        pick('Show', ['All'].concat(Object.keys(TESTS)), 'show'), pick('Site status', ['Any', 'Ongoing', 'Completed'], 'state'), pick('Sort by', Object.keys(SORTS), 'sort')],
    })),
    'show-menu': () => Ink.sheet(() => ({
      title: 'Show', cancel: 'Close', items: ['All'].concat(Object.keys(TESTS)).map((k) => choose(k === 'All' ? 'All books' : k, 'show', k))
        .concat([{ head: 'Site status' }], ['Any', 'Ongoing', 'Completed'].map((k) => choose(k, 'state', k))),
    })),
    'sort-menu': () => Ink.sheet(() => ({ title: 'Sort by', cancel: 'Close', items: Object.keys(SORTS).map((k) => choose(k, 'sort', k)) })),
    settings: () => Ink.openSettings(),
    restore: () => Ink.openRestore(),
    find: () => Ink.goTab('discover', true),
    clear: () => { Object.assign(view, { show: 'All', state: 'Any', q: '' }); input.value = ''; paint(); },
    kind: (b) => { view.kind = b.dataset.k; keepView(); paint(); Ink.again(at.grid, 'fade'); },
    open: (b) => { const x = find(b); if (x) Ink.openBook(x.kind, x.slug); },
    more: (b) => { const x = find(b); if (x) menu(x); },
    'open-cont': () => cont && Ink.openBook(cont.kind, cont.slug),
    continue: () => { if (cont && cont.finished) Ink.openBook(cont.kind, cont.slug); else if (cont) Ink.resume(cont); },
  });
  page.addEventListener('contextmenu', (e) => { // a long press
    const c = e.target.closest('.grid .cover');
    if (!c) return;
    e.preventDefault();
    const x = find(c);
    if (x) menu(x);
  });
  const pick = (label, list, key) => ({ seg: label, value: view[key], opts: list.map((x) => [x, x]), pick: (v) => { view[key] = v; keepView(); paint(); } });
  const choose = (label, key, v) => ({ radio: label, on: view[key] === v, run: () => { view[key] = v; keepView(); paint(); } });
  const keepView = () => store.set('ink-shelf', { kind: view.kind, sort: view.sort });
  function search(open) {
    view.searching = open;
    if (!open) { view.q = ''; input.value = ''; }
    paint();
    if (open) input.focus(); else input.blur();
  }
  input.addEventListener('input', () => { view.q = input.value; paint(); });

  // Starts reading a book from your place.
  Ink.resume = (b) => {
    if (b.kind === 'manga') {
      const here = Ink.book('manga', b.slug) || b, key = b.key || here.key || here.firstKey;
      if (key) Ink.look(b.slug, key); else Ink.openBook('manga', b.slug);
      return;
    }
    if (b.place) { Ink.read(b.slug, b.place); return; }
    if (!b.saved) { Ink.openBook(b.kind, b.slug); return; }
    Ink.detail(b.slug).then((d) => { const c = d.chapters.find((x) => x.state === 'ok'); if (c) Ink.read(b.slug, c.number); }).catch(oops);
  };
  function menu(b) {
    const going = Ink.started(b) && !b.finished;
    Ink.sheet({
      title: b.title, cancel: 'Close', items: [
        { menu: going ? `Continue · Ch. ${num(b.place)}` : 'Start reading', run: () => Ink.resume(b) },
        b.kind === 'novel' && b.saved && Ink.canListen() && { menu: 'Listen', run: () => Ink.listen(b.slug) },
        { menu: 'Check for new', run: () => Ink.check(b) },
        { menu: b.kind === 'manga' ? 'Save as CBZ…' : 'Export EPUB…', run: () => Ink.exportBook(b) },
        { menu: 'Open on site', run: () => Ink.openSite(b.url) },
        Ink.desktop && { menu: 'Show files', run: () => Ink.showFiles(b) },
        { menu: 'Remove…', danger: true, run: () => Ink.removeBook(b) },
      ].filter(Boolean),
    });
  }
  Ink.showFiles = (b) => (b.kind === 'manga' ? Ink.manga('OpenFolder', b.slug) : api('ShowNovelFolder', b.slug)).catch(oops);
  Ink.openSite = (url) => { if (url) api('OpenExternalURL', url).catch(() => { location.href = url; }); };
  Ink.on('books', paint);
  Ink.on('jobs', paint);
  Ink.on('hue', paint);
  Ink.on('start', paint);
  const leaveSearch = () => { if (!view.searching && !view.q) return false; search(false); return true; };
  Ink.setPage('library', { el: page, name: 'library', back: leaveSearch, esc: leaveSearch });
})();
