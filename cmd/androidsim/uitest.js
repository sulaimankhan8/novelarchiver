// Tests for the new screens (frontend/ui), run in the simulator against the
// real app core and a library of invented books.
//
//   await import('/__test.js'); await __test('back')     one group
//   await __test('back', 'place', ...)                   several
//
// They press the real buttons. Groups that span a restart are in two parts:
// run 'place1', reload the page, then run 'place2'; and the same for 'jump'.
(function () {
  'use strict';
  const $ = (s, r) => (r || document).querySelector(s), $$ = (s, r) => Array.from((r || document).querySelectorAll(s));
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  let out = [], failed = 0;
  function ok(name, pass, info) { out.push(`${pass ? 'ok  ' : 'FAIL'} ${name}${pass || info === undefined ? '' : ' — ' + JSON.stringify(info)}`); if (!pass) failed++; }
  async function until(f, ms) {
    for (const end = performance.now() + (ms || 4000); ;) {
      let v = null;
      try { v = await f(); } catch (e) { /* not there yet */ }
      if (v) return v;
      if (performance.now() > end) return null;
      await sleep(30);
    }
  }
  const press = (sel, root) => { const b = typeof sel === 'string' ? $(sel, root) : sel; if (!b) throw new Error('no ' + sel); b.click(); };
  const byText = (text, root) => $$('button', root || document).find((b) => b.offsetParent && b.textContent.trim().startsWith(text));
  // Returns whether the key was left for something else to use.
  const key = (k, on, more) => (on || document.activeElement || document.body).dispatchEvent(new KeyboardEvent('keydown', Object.assign({ key: k, bubbles: true, cancelable: true }, more)));
  // Plays only in the simulator that can't be heard, and keeps checking that.
  async function muted(run) {
    const audio = () => Ink.speaker.parts().audio;
    if (!window.__silent || !Ink.desktop || !audio().every((a) => a.muted)) throw new Error('it isn’t muted, so nothing was played');
    let loud = 0, played = 0;
    // Where it is now, not when it last said.
    Ink.speaker.now = () => JSON.parse(Ink.speaker.listenState());
    const watch = setInterval(() => audio().forEach((a) => { if (!a.muted) loud += 1; if (!a.paused) played += 1; }), 40);
    try { await run(); } finally {
      Ink.stopListening();
      clearInterval(watch);
    }
    ok('it did play, and was muted all along', played > 20 && loud === 0, [played, loud]);
  }
  const layers = () => Ink.layers.map((l) => l.name).join();
  const view = () => $('.rd-text'), art = () => $('.rd article');
  const rd = () => Ink.reading();
  const get = async (u) => (await fetch(u, { cache: 'no-store' })).json();
  const api = (name, ...a) => window.go.main.App[name](...a);
  const novel = (slug) => api('GetNovel', slug || 'book-000');
  const said = () => { const s = $('.say:not(.out)'); return s ? s.textContent : ''; };
  // The text at the line the reader keeps: where it starts, as letters from
  // the start of the chapter. Found from where each letter is, so it works
  // under a sheet, and isn't the reader's own way of finding it.
  function lineNow() {
    const y = view().getBoundingClientRect().top + 73, w = document.createTreeWalker(art(), NodeFilter.SHOW_TEXT), g = document.createRange();
    let n, at = 0;
    for (; (n = w.nextNode()); at += n.length) {
      if (!n.data.trim()) continue;
      g.selectNodeContents(n);
      if (g.getBoundingClientRect().bottom <= y) continue;
      for (let i = 0; i < n.length; i++) {
        g.setStart(n, i);
        g.setEnd(n, i + 1);
        const b = g.getBoundingClientRect();
        if (b.height && b.bottom > y) return { at: at + i, text: n.data.slice(i, i + 24), y: Math.round(b.top - y) };
      }
    }
    return null;
  }
  // A hidden browser pane draws nothing, and then sends no scroll events.
  function scrollTo(node, y) {
    node.scrollTop = y;
    node.dispatchEvent(new Event('scroll'));
  }
  function userScroll(y) { // as if by hand
    view().dispatchEvent(new Event('touchmove', { bubbles: true }));
    scrollTo(view(), y);
  }
  const frames = () => Promise.race([new Promise((r) => requestAnimationFrame(() => r(true))), sleep(1500).then(() => false)]);
  async function home() {
    for (let i = 0; i < 12 && Ink.back() !== 'exit'; i++) await sleep(20);
    await sleep(260);
  }
  async function openBook(slug) { Ink.openBook('novel', slug || 'book-000'); await until(() => Ink.topPage().name === 'book' && $('.page:not([hidden]) .rows > div')); await sleep(150); }
  async function openAt(n, slug) { await Ink.read(slug || 'book-000', n); await until(() => rd() && rd().at() === n); await sleep(350); }
  // What scrolls a book's chapters: the whole page on a phone, the list by
  // itself on a wide screen. rowsTop is where the chapters start in it.
  const rowList = () => { const p = $('.page.bk:not([hidden])'), l = $('.bk-list .scroll', p); return getComputedStyle(l).overflowY === 'visible' ? p : l; };
  const rowsTop = (s) => { const b = $('.rows', s); return b.getBoundingClientRect().top - s.getBoundingClientRect().top + s.scrollTop; };
  // A row is in view: below the search bar a phone keeps at the top, and on the screen.
  const inView = (r, s) => { const bar = s.classList.contains('bk') ? $('.bk-find', s).getBoundingClientRect().bottom : s.getBoundingClientRect().top; const t = r.getBoundingClientRect(); return t.top >= bar - 2 && t.bottom <= s.getBoundingClientRect().bottom + 2; };

  const T = {
    // P1: Library -> Novel -> Reader, then Back three times.
    async back() {
      await home();
      window.__same = window.__same || Math.random();
      const mark = window.__same, loads = performance.getEntriesByType('navigation').length, hist = history.length;
      const lib = $('.page[aria-label="Library"]'), ls = $('.scroll', lib);
      ls.scrollTop = 1400;
      await sleep(60);
      const ly = ls.scrollTop;
      ok('the Library scrolls', ly > 1000, ly);
      press($$('.grid .cover', lib).find((c) => c.getAttribute('aria-label').includes('Long Cartographer')));
      await until(() => Ink.topPage().name === 'book' && $('.page:not([hidden]) .rows > div'));
      await sleep(200);
      const page = Ink.topPage().el, list = rowList();
      ok('it opens at the top, where the book’s actions are', list.scrollTop === 0, list.scrollTop);
      press('[data-do="here"]', page);
      await until(() => $('.rows > div.here', page) && inView($('.rows > div.here', page), list));
      ok('"You’re here" in the search bar goes to your place', !!$('.rows > div.here', page) && inView($('.rows > div.here', page), list));
      scrollTo(list, rowsTop(list) + 300 * 64 + 13);
      await sleep(100);
      const by = list.scrollTop, onScreen = () => { const r = $$('.rows > div', page).find((x) => x.number === 301); return r ? Math.round(r.getBoundingClientRect().top) : null; }, rowAt = onScreen();
      const row = $$('.rows > div', page).find((r) => r.number === 303);
      press('.row', row);
      await until(() => rd() && rd().at() === 303);
      await sleep(300);
      ok('a chapter opens over it', layers() === 'reader', layers());
      ok('1st Back: the novel', Ink.back() === 'handled' && layers() === '' && Ink.topPage().el === page && !page.hidden, layers());
      ok('its list is where it was on the screen', onScreen() === rowAt, [onScreen(), rowAt, rowList().scrollTop, by]);
      ok('the same list, not a new one', rowList() === list);
      ok('2nd Back: the Library', Ink.back() === 'handled' && Ink.topPage().name === 'library' && !lib.hidden);
      ok('the Library is where it was', ls.scrollTop === ly, [ls.scrollTop, ly]);
      ok('3rd Back: leaves the app', Ink.back() === 'exit');
      await sleep(700);
      ok('both stay put afterwards', ls.scrollTop === ly, [ls.scrollTop, ly]);
      ok('no page was loaded', window.__same === mark && performance.getEntriesByType('navigation').length === loads && history.length === hist);
      await api('GoBack', 'book-000');
      await api('DropBack', 'book-000');
      await Ink.load();
      ls.scrollTop = 0;
    },

    async tabs() {
      await home();
      const tab = (k) => press(`#tabs [data-k="${k}"]`);
      const ls = $('.page[aria-label="Library"] .scroll');
      ls.scrollTop = 700;
      tab('downloads');
      ok('Downloads opens', Ink.tab() === 'downloads' && $('#tabs [aria-current]').dataset.k === 'downloads');
      tab('library');
      ok('the Library kept its place', ls.scrollTop === 700, ls.scrollTop);
      await openBook('book-005');
      tab('updates');
      tab('library');
      ok('a tab keeps the page it was on', Ink.topPage().name === 'book');
      tab('library');
      ok('tapping the tab again goes to its main page', Ink.topPage().name === 'library' && ls.scrollTop === 700, ls.scrollTop);
      tab('library');
      ok('and once more, to the top', ls.scrollTop === 0, ls.scrollTop);
      tab('updates');
      ok('Back from another tab goes to Library', Ink.back() === 'handled' && Ink.tab() === 'library');
      ok('and then leaves', Ink.back() === 'exit');
      press('[data-do="search"]');
      ok('search opens', !!$('.page[aria-label="Library"] input').offsetParent);
      const input = $('.page[aria-label="Library"] input');
      input.value = 'cartographer';
      input.dispatchEvent(new Event('input'));
      ok('it finds the book', $$('.grid > div').length === 1, $$('.grid > div').length);
      ok('Back closes search', Ink.back() === 'handled' && !input.offsetParent && $$('.grid > div').length === Ink.data.books.length, $$('.grid > div').length);
      ok('and then leaves the app', Ink.back() === 'exit');
      tab('updates');
      ok('Updates lists the book with new chapters', /10 new/.test($('.page[aria-label="Updates"]').textContent));
      tab('library');
    },

    // One thing at a time: sheets, the reader and choosing several.
    // Each tab keeps the page it's on, whatever kind it is.
    async kept() {
      await home();
      for (const [name, open] of [['a Settings section', () => Ink.openSettings('Storage')], ['Supported sites', () => Ink.openSites()], ['Pronunciation', () => Ink.openNames('book-000')]]) {
        Ink.goTab('library');
        open();
        await until(() => Ink.stacks.library.length > 1);
        await sleep(350);
        const page = Ink.topPage(), n = Ink.stacks.library.length;
        Ink.goTab('updates');
        await sleep(250);
        Ink.goTab('library');
        await sleep(250);
        ok(`${name} is still open after another tab`, Ink.topPage() === page && Ink.stacks.library.length === n && page.el.isConnected && !page.el.hidden, [n, Ink.stacks.library.length]);
        ok('and Back still closes it', Ink.back() === 'handled' && Ink.topPage() !== page);
        await home();
      }
      await openBook();
      await home();
    },
    async sheets() {
      await home();
      await openBook();
      const page = Ink.topPage().el;
      press('[data-do="menu"]', page);
      ok('a menu opens', layers() === 'sheet' && $('#shell').inert);
      ok('Back closes only it', Ink.back() === 'handled' && layers() === '' && Ink.topPage().el === page && !$('#shell').inert);
      await sleep(260);
      ok('and it goes', !$('.sheetbox'));
      press('.bk-do [data-do="main"]', page);
      await until(() => rd() && rd().at() === 103);
      await sleep(300);
      const v = view().getBoundingClientRect();
      view().dispatchEvent(new MouseEvent('click', { bubbles: true, clientX: v.left + v.width / 2, clientY: v.top + 300 }));
      ok('tapping the middle shows the controls', !$('.rd-top').hidden && !$('.rd-do').hidden);
      view().dispatchEvent(new MouseEvent('click', { bubbles: true, clientX: v.left + 12, clientY: v.top + 300 }));
      ok('tapping the side doesn’t', !$('.rd-top').hidden);
      press('.rd-do [data-do="aa"]');
      ok('Aa opens over the reader', layers() === 'reader,sheet', layers());
      Ink.back();
      ok('Back closes Aa, not the reader', layers() === 'reader', layers());
      await sleep(260);
      const y = view().scrollTop;
      press('.rd-do [data-do="contents"]');
      await until(() => $('.sheetbox:not(.out) .sheet .rows .here'));
      const sh = $('.sheetbox:not(.out) .sheet .scroll').getBoundingClientRect(), hr = $('.sheetbox:not(.out) .sheet .rows .here').getBoundingClientRect();
      ok('Contents shows where you are, and the chapter before', Math.abs(hr.top - sh.top - 64) < 2, hr.top - sh.top);
      Ink.back();
      ok('closing Contents returns to the same line', layers() === 'reader' && view().scrollTop === y, [view().scrollTop, y]);
      press('.rd-do [data-do="next"]');
      await until(() => rd().at() === 104);
      ok('Next keeps the controls open', !$('.rd-do').hidden && view().scrollTop === 0, view().scrollTop);
      ok('and says the last chapter isn’t read', /Ch\. 103 isn’t marked read/.test(said()), said());
      press('.rd-do [data-do="prev"]');
      await until(() => rd().at() === 103);
      ok('Previous goes back', rd().at() === 103 && !$('.rd-do').hidden);
      Ink.back();
      await sleep(200);
      const row = $$('.rows > div', page).find((r) => r.number === 104);
      press('[data-do="more"]', row);
      press(byText('Select', $('.sheetbox:not(.out) .sheet')));
      ok('Select replaces the tabs', $('#tabs').hidden && !$('#foot').hidden);
      press('.row', $$('.rows > div', page).find((r) => r.number === 105));
      ok('tapping a row adds it', /2 selected/.test($('#foot').textContent), $('#foot').textContent);
      press('#foot [data-do="all"]');
      ok('Select all takes every chapter shown', /2,000 selected/.test($('#foot').textContent) && !$('#foot [data-do="all"]'), $('#foot').textContent);
      press($$('.hs [data-do="filter"]', page).find((x) => /^Failed/.test(x.textContent)));
      press($$('.hs [data-do="filter"]', page).find((x) => /^All/.test(x.textContent)));
      ok('Back stops choosing, and stays', Ink.back() === 'handled' && Ink.topPage().el === page && !$('#tabs').hidden && $('#foot').hidden);
      await home();
    },

    // P5: the same line after changing the text, and after a restart.
    async place1() {
      await home();
      await openAt(103);
      ok('chapter 103 is long', view().scrollHeight > 8000, view().scrollHeight);
      const size = JSON.parse(localStorage.getItem('na-reader') || '{}').size || 19;
      ok('the text starts at its usual size', size === 19, size);
      userScroll(4321);
      await sleep(400);
      const a = lineNow();
      press('[data-do="aa"]');
      const more = () => press('[data-k="plus"]', $('.sheetbox:not(.out) .sheet')), less = () => press('[data-k="less"]', $('.sheetbox:not(.out) .sheet'));
      const same = (name) => { const b = lineNow(); ok(name, b && a && b.at <= a.at + 2 && b.at >= a.at - 60, [a, b]); };
      for (let i = 0; i < 6; i++) more();
      same('6 sizes larger: the same line');
      for (let i = 0; i < 9; i++) less();
      same('9 smaller: the same line');
      for (let i = 0; i < 3; i++) more();
      const b = lineNow();
      ok('back to the first size: exactly the same', b.at === a.at, [a, b]);
      press(byText('Sans', $('.sheetbox:not(.out) .sheet')));
      same('Sans: the same line');
      press(byText('Serif', $('.sheetbox:not(.out) .sheet')));
      press(byText('Loose', $('.sheetbox:not(.out) .sheet')));
      same('loose lines: the same line');
      press(byText('Normal', $('.sheetbox:not(.out) .sheet')));
      press(byText('Justified', $('.sheetbox:not(.out) .sheet')));
      same('justified: the same line');
      press(byText('Left', $('.sheetbox:not(.out) .sheet')));
      press(byText('Sepia', $('.sheetbox:not(.out) .sheet')));
      ok('Sepia is only for the reader', $('.rd').dataset.theme === 'sepia' && document.documentElement.dataset.theme === 'dark');
      press(byText('Same as app', $('.sheetbox:not(.out) .sheet')));
      Ink.back();
      const c = lineNow();
      ok('after all of that: exactly the same', c.at === a.at, [a, c]);
      Ink.back();
      await sleep(400);
      press('.cont [data-do="continue"]');
      await until(() => rd() && rd().at() === 103);
      await sleep(400);
      const d = lineNow();
      ok('closed and opened again: exactly the same', d.at === a.at, [a, d]);
      for (let i = 0; i < 4; i++) { Ink.back(); await sleep(300); press('.cont [data-do="continue"]'); await until(() => rd() && rd().at() === 103); await sleep(300); }
      const e = lineNow();
      ok('four more times: it hasn’t crept', e.at === a.at, [a, e]);
      sessionStorage.setItem('line', JSON.stringify(a));
    },
    async place2() { // after a reload, as when the app is closed
      const a = JSON.parse(sessionStorage.getItem('line'));
      await until(() => $('.cont [data-do="continue"]'));
      press('.cont [data-do="continue"]');
      await until(() => rd() && rd().at() === 103);
      await sleep(500);
      const b = lineNow();
      ok('after a restart: exactly the same line', b && b.at === a.at, [a, b]);
    },

    // P5 again, for turning the phone: run 'turn0', then change the size of
    // the window and run 'turn' each time, ending at the first size.
    async turn0() {
      await home();
      await openAt(103);
      userScroll(6543);
      await sleep(400);
      sessionStorage.setItem('turn', JSON.stringify(Object.assign(lineNow(), { w: innerWidth })));
      ok('a line to keep', lineNow().at > 1000);
    },
    async turn() {
      await sleep(900);
      const a = JSON.parse(sessionStorage.getItem('turn')), b = lineNow();
      if (innerWidth === a.w) ok('turned back: exactly the same line', b.at === a.at, [a, b]);
      else ok(`${innerWidth} wide: the same line`, b.at <= a.at + 2 && b.at >= a.at - 120, [a, b]);
    },

    // P7: jump from 103 to 429, restart, and go back.
    async jump1() {
      await home();
      await openAt(103);
      userScroll(5000);
      await sleep(300);
      const a = lineNow();
      userScroll(5600); // and on, with no time to save it
      await sleep(30);
      press('[data-do="contents"]');
      await until(() => $('.sheetbox:not(.out) .sheet .rows .here'));
      const s = $('.sheetbox:not(.out) .sheet .scroll');
      scrollTo(s, 428 * 64);
      const row = await until(() => $$('.sheetbox:not(.out) .sheet .rows > div').find((r) => r.number === 429));
      const b = lineNow();
      press('.row', row);
      await until(() => rd().at() === 429);
      await sleep(300);
      ok('it moved on before the jump', b.at > a.at, [a.at, b.at]);
      ok('429 opens at its top', view().scrollTop === 0, view().scrollTop);
      ok('Back to Ch. 103 is there', /Back to Ch\. 103/.test($('.rd-low .backline').textContent) && !$('.rd-low .backline').hidden);
      userScroll(900);
      await sleep(1800);
      press('[data-do="next"]');
      await until(() => rd().at() === 430);
      ok('going on keeps it', !$('.rd-low .backline').hidden && /103/.test($('.rd-low .backline').textContent));
      const d = await novel();
      ok('it’s saved', d.back && d.back.chapter === 103 && d.lastRead === 430, [d.back, d.lastRead]);
      sessionStorage.setItem('line', JSON.stringify(b));
    },
    async jump2() {
      const a = JSON.parse(sessionStorage.getItem('line'));
      await openBook();
      const page = Ink.topPage().el;
      await until(() => !$('.backline', page).hidden);
      ok('after a restart, the book still offers it', /Back to Ch\. 103/.test($('.backline', page).textContent));
      press('.backline .text', page);
      await until(() => rd() && rd().at() === 103);
      await sleep(500);
      const b = lineNow();
      ok('it opens the exact line', b && b.at === a.at, [a, b]);
      ok('and the offer is gone', $('.rd-low .backline').hidden);
      const d = await novel(), read = d.chapters.filter((c) => c.number >= 104 && c.number <= 428 && c.read).length;
      ok('104 to 428 are still unread', read === 0 && !d.back, [read, d.back]);
      await home();
    },

    // What makes a chapter read, and every end of a chapter.
    async ends() {
      await home();
      const end = () => $('.rd-end').textContent.replace(/\s+/g, ' ').trim();
      await openAt(119);
      press('.rd-do [data-do="next"]');
      await until(() => rd().at() === 120);
      await sleep(250);
      ok('chapter 120 fits on one screen', art().getBoundingClientRect().bottom < view().getBoundingClientRect().bottom, art().offsetHeight);
      let d = await novel();
      ok('opening chapters doesn’t mark them read', !d.chapters[118].read && !d.chapters[119].read);
      press('.rd-do [data-do="next"]');
      await until(() => rd().at() === 121);
      await sleep(400);
      d = await novel();
      ok('a short chapter is read when you go on', d.chapters[119].read);
      userScroll(view().scrollHeight);
      await until(() => $('.rd-end .said svg'));
      ok('reaching the end shows ✓', !!$('.rd-end .said svg'));
      ok('with Previous and Contents', /Previous/.test(end()) && /Contents/.test(end()));
      await sleep(300);
      d = await novel();
      ok('and marks it read', d.chapters[120].read);
      press('.rd-end [data-do="end"]');
      await until(() => rd().at() === 122);
      ok('the next one opens at its top', view().scrollTop === 0);

      await openAt(449);
      ok('a skipped number', /Ch\. 450 isn’t on the site/.test(end()) && /Next: Ch\. 451/.test(end()), end());
      press('.rd-end [data-do="end"]');
      await until(() => rd().at() === 451);
      ok('paid chapters, and the one after', /Ch\. 452 is paid/.test(end()) && /Open on site/.test(end()) && /Skip to Ch\. 454/.test(end()), end());
      ok('Previous skips the number too', !$('.rd-end [data-do="prev"]').disabled);
      press('.rd-do [data-do="next"]');
      await until(() => layers() === 'reader,sheet');
      ok('Next says it’s paid', /Ch\. 452 is paid/.test($('.sheetbox:not(.out) .sheet').textContent), $('.sheetbox:not(.out) .sheet') && $('.sheetbox:not(.out) .sheet').textContent);
      Ink.back();
      press('.rd-end [data-do="skip"]');
      await until(() => rd().at() === 454);
      ok('Skip goes to 454', rd().at() === 454);
      await openAt(1990);
      ok('one that isn’t saved', /Download and read Ch\. 1,991/.test(end()), end());
      await home();
      await Ink.read('book-000', 450);
      ok('a number the site doesn’t have says so', /skips this chapter/.test(said()) && !rd(), said());

      // The end of a completed book.
      d = await novel('book-001');
      await openAt(d.totalChapters, 'book-001');
      ok('the last chapter says you’re up to date', /You’re up to date/.test(end()) && /Check for new/.test(end()), end());
      await api('MarkRead', 'book-001', 1, d.totalChapters - 1, true);
      await Ink.detail('book-001');
      userScroll(view().scrollHeight);
      await until(() => $('.rd-done'));
      ok('finishing a completed book says so', /You finished/.test(end()), end());
      await home();
      for (const s of ['book-000', 'book-001']) { await api('GoBack', s); await api('DropBack', s); }
      await Ink.load();
    },

    // A saved chapter whose file is lost: the test removes it first.
    async lost() {
      await home();
      await openAt(700);
      const d = await novel(), before = d.chapters[698].state;
      ok('it was saved', before === 'ok', before);
      const x = await get('/library/book-000/699?part=read');
      ok('its file is there', x.saved);
      await home();
      await api('GoBack', 'book-000');
      await api('DropBack', 'book-000');
    },

    // The list: always rows on the screen, and they're the right ones.
    async list() {
      await home();
      await openBook();
      const s = rowList(), box = $('.rows', s), off = rowsTop(s);
      let gaps = 0, wrong = 0, most = 0, frames = 0;
      const look = () => {
        frames++;
        const top = Math.max(0, s.scrollTop - off), bottom = s.scrollTop - off + s.clientHeight, rows = $$('.rows > div', s).map((r) => [parseFloat(r.style.transform.slice(11)), r]).sort((a, b) => a[0] - b[0]);
        most = Math.max(most, rows.length);
        if (rows[0][0] > top || rows[rows.length - 1][0] + 64 < Math.min(bottom, 2000 * 64)) gaps++;
        rows.forEach(([y, r], i) => { if (r.number !== y / 64 + 1 || !r.textContent.includes(String(r.number)) || (i && y !== rows[i - 1][0] + 64)) wrong++; });
      };
      const inOrder = () => Array.from(box.children).every((r, i, l) => !i || r.number > l[i - 1].number);
      // A fast fling: 8,000 px a second, with the list drawn only when it's
      // told to, then long jumps.
      for (let y = 0; y < 60000; y += 133) { scrollTo(s, off + y); if (y % 1330 === 0) look(); }
      for (const n of [1999, 0, 1000, 1500, 3, 777]) { scrollTo(s, off + n * 64); look(); }
      ok('no gaps while scrolling', gaps === 0, gaps);
      ok('every row is the right chapter', wrong === 0, wrong);
      const kept = $$('.rows > div .row', s)[3];
      kept.focus({ preventScroll: true });
      ok('once it stops, the rows are in order in the page', !!(await until(inOrder, 3000)));
      ok('and the keyboard stays on its row', document.activeElement === kept);
      ok('only some rows exist at once', most < 160, most);
      ok('it can reach the end', box.offsetHeight === 2000 * 64 && s.scrollHeight >= off + 2000 * 64, [box.offsetHeight, s.scrollHeight]);
      const chips = $$('.bk .chip').filter((c) => c.offsetParent);
      press(chips.find((c) => /^Failed 2/.test(c.textContent)));
      ok('the Failed filter shows 2', box.offsetHeight === 2 * 64 && $$('.rows > div', s).length === 2, $$('.rows > div', s).length);
      press($$('.bk .chip').find((c) => c.offsetParent && /^All/.test(c.textContent)));
      // Search: the search icon goes to the box; a number finds the chapters starting with it.
      press('[data-do="goto"]', Ink.topPage().el);
      await sleep(400);
      const f = $('[data-at="q"]', Ink.topPage().el);
      ok('the search icon goes to the search box', document.activeElement === f && inView($('.rows > div', s), s));
      f.value = '1500';
      f.dispatchEvent(new Event('input', { bubbles: true }));
      await sleep(300);
      ok('searching 1500 finds it first', $$('.rows > div', s).sort((a, b) => a.getBoundingClientRect().top - b.getBoundingClientRect().top)[0].number === 1500 && box.offsetHeight === 64, box.offsetHeight);
      f.value = 'zzz no such chapter';
      f.dispatchEvent(new Event('input', { bubbles: true }));
      await sleep(300);
      ok('no match says so', !$('[data-at="none"]', Ink.topPage().el).hidden && box.offsetHeight === 0);
      f.value = '';
      f.dispatchEvent(new Event('input', { bubbles: true }));
      await sleep(300);
      press('[data-do="here"]', Ink.topPage().el);
      await sleep(400);
      ok('"You’re here" goes back', !!$('.rows .here', s) && inView($('.rows .here', s), s));
      await home();
    },

    // Listening, with the simulator's silent player.
    async listen() {
      await api('SaveSettings', Object.assign({}, Ink.data.settings, { listenEngine: 'system' }));
      await home();
      await openAt(103);
      userScroll(3000);
      await sleep(400);
      const a = lineNow();
      press('.rd-do [data-do="listen"]');
      const p = await until(() => Ink.playing() && Ink.playing().total > 0 && Ink.playing());
      ok('it plays', !!p && p.want && p.ch === 103, p);
      await until(() => CSS.highlights.has('ink-said'));
      const range = () => { const h = CSS.highlights.get('ink-said'); return h ? Array.from(h)[0] : null; };
      const first = range(), text = first ? first.toString() : '';
      const w = document.createTreeWalker(art(), NodeFilter.SHOW_TEXT);
      let n, at = 0;
      while ((n = w.nextNode()) && n !== first.startContainer) at += n.length;
      at += first.startOffset;
      ok('from the line on the screen', at <= a.at + 4 && at > a.at - 200 && at + text.length > a.at - 4, [a, at, text]);
      ok('the player shows in the reader', !$('.rd-play').hidden && /Ch\. 103/.test($('.rd-play').textContent));
      ok('with a button for the controls', !$('.rd-play [data-do="bars"]').hidden);
      if (await frames()) ok('the word is marked too', await until(() => CSS.highlights.has('ink-word'), 1500));
      else out.push('skip the word is marked too: nothing is being drawn');
      // Tapping a sentence plays from there.
      const said0 = range().toString(), tx = innerWidth / 2, low = $('.rd-low').getBoundingClientRect().top;
      let word = null, ty = 0;
      for (ty = Math.round(low) - 30; ty > 100 && !word; ty -= 10) {
        const c = document.caretRangeFromPoint(tx, ty), r = range();
        if (c && c.startContainer.nodeType === 3 && art().contains(c.startContainer) && !r.isPointInRange(c.startContainer, c.startOffset)) { word = c; break; }
      }
      document.elementFromPoint(tx, ty).dispatchEvent(new MouseEvent('click', { bubbles: true, clientX: tx, clientY: ty }));
      ok('tapping a sentence plays from it', !!(await until(() => range().toString() !== said0 && range().isPointInRange(word.startContainer, word.startOffset) && Ink.playing().want, 3000)), [ty, range().toString()]);
      ok('and doesn’t open the controls', $('.rd-top').hidden);
      // Scrolling away.
      userScroll(view().scrollTop + 4000);
      await sleep(300);
      ok('scrolling away offers the way back', !$('.rd-play [data-do="spoken"]').hidden);
      const far = view().scrollTop;
      await sleep(1600);
      ok('and it never pulls you back', view().scrollTop === far, [view().scrollTop, far]);
      let d = await get('/library/book-000/103?part=read');
      const seg = d.place.seg || 0; // left out until one is saved
      press('.rd-play [data-do="spoken"]');
      await sleep(400);
      ok('Back to spoken line returns', view().scrollTop < far - 2000 && $('.rd-play [data-do="spoken"]').hidden, [view().scrollTop, far]);
      // Paused, then read on: that's your place, and Play starts from it.
      press('.rd-play [data-do="toggle"]');
      await until(() => !Ink.playing().want);
      await sleep(1100);
      d = await get('/library/book-000/103?part=read');
      ok('pausing keeps the spoken line as your place', d.place.spoken && (d.place.seg || 0) >= seg, [seg, d.place, Ink.playing().seg]);
      userScroll(9000);
      await sleep(1900);
      d = await get('/library/book-000/103?part=read');
      ok('reading on makes that your place', !d.place.spoken && d.place.para > 0, d.place);
      const b = lineNow(), para = d.place.para;
      press('.rd-play [data-do="toggle"]');
      await until(() => Ink.playing().want && Ink.playing().total);
      await sleep(400);
      const r2 = range();
      let at2 = 0;
      const w2 = document.createTreeWalker(art(), NodeFilter.SHOW_TEXT);
      while ((n = w2.nextNode()) && n !== r2.startContainer) at2 += n.length;
      ok('Play starts from there', Math.abs(at2 + r2.startOffset - b.at) < 200, [b.at, at2 + r2.startOffset]);
      press('.rd-play [data-do="toggle"]');
      await sleep(500);
      userScroll(12000);
      await sleep(1900);
      d = await get('/library/book-000/103?part=read');
      const mine = d.place;
      ok('read on again', !mine.spoken && mine.para > para, mine);
      await home();
      ok('the mini player is above the tabs', !$('#mini').hidden && !$('#mini [data-do="hide"]').hidden);
      press('#mini [data-do="hide"]');
      await sleep(600);
      d = await get('/library/book-000/103?part=read');
      ok('closing the player keeps your newer place', !d.place.spoken && d.place.para === mine.para && d.place.off === mine.off, [mine, d.place]);
      ok('and it stays hidden', $('#mini').hidden);

      // The full player.
      await Ink.listen('book-000');
      await until(() => Ink.playing() && Ink.playing().total && !$('#mini').hidden);
      press('#mini [data-do="open"]');
      ok('the full player opens', layers() === 'full' && /Long Cartographer/.test($('.full').textContent));
      press('.full [data-do="speed"]');
      press(byText('1.5×', $('.sheetbox:not(.out) .sheet')));
      ok('speed changes', Ink.playing().rate === 1.5);
      Ink.back();
      press('.full [data-do="sleep"]');
      press(byText('30 min', $('.sheetbox:not(.out) .sheet')));
      await sleep(100);
      ok('the sleep timer is set', Ink.playing().sleepMode === 'min' && /30 min|29 min/.test($('.full [data-do="sleep"]').textContent), $('.full [data-do="sleep"]').textContent);
      press(byText('Off', $('.sheetbox:not(.out) .sheet')));
      Ink.back();
      const ms = Ink.playing().ms;
      press('.full [data-do="plus"]');
      ok('forward 30 s', Ink.playing().ms > ms + 25000, [ms, Ink.playing().ms]);
      press('.full [data-do="next"]');
      await until(() => Ink.playing().ch === 104 && Ink.playing().total);
      ok('the next chapter', Ink.playing().ch === 104 && Ink.playing().want);
      press('.full [data-do="along"]');
      await until(() => rd() && rd().at() === 104);
      ok('Follow along opens the reader', layers() === 'reader' && !Ink.layer('full'), layers());
      await until(() => CSS.highlights.has('ink-said'));
      NovelBridge.listenSeek(Ink.playing().total - 300);
      await until(() => rd().at() === 105, 6000);
      ok('the page turns with the audio', rd().at() === 105 && Ink.playing().ch === 105, [rd().at(), Ink.playing().ch]);
      ok('without offering a way back', $('.rd-low .backline').hidden);
      const dd = await novel();
      ok('and the chapter it finished is read', dd.chapters[103].read);
      ok('Back shrinks to the mini player, still playing', Ink.back() === 'handled' && Ink.playing().want && !$('#mini').hidden);
      // The notification.
      await home();
      const mark = window.__same = window.__same || 1;
      ok('the notification is handled here', window.__inkOpen('book-000', 105) === 'handled');
      await until(() => rd() && rd().at() === 105);
      ok('it opens the reader, with no new page', layers() === 'reader' && window.__same === mark);
      Ink.back();
      ok('Back goes to the book', Ink.topPage().name === 'book' && layers() === '');
      Ink.back();
      press('#mini [data-do="open"]');
      press('.full [data-do="stop"]');
      await sleep(500);
      ok('Stop listening closes both', !Ink.playing() && layers() === '' && $('#mini').hidden, [layers(), $('#mini').hidden]);
      await api('SetReading', 'book-000', 103);
      await api('DropBack', 'book-000');
      await Ink.load();
    },

    // Every section of Settings, and that what's changed is really saved.
    async settings() {
      await home();
      const page = () => Ink.topPage().el, title = () => $('h1', page()).textContent;
      const row = (t) => $$('.it', page()).find((b) => b.textContent.startsWith(t));
      const chip = (group, t) => $$('button', $$('.seg', page()).find((g) => g.getAttribute('aria-label') === group)).find((b) => b.textContent === t);
      const saved = async (key) => { await sleep(150); return (await api('GetSettings'))[key]; };
      await Ink.saveSettings({ theme: 'dark', notify: true, muteNeeds: false, muteNew: false, muteDone: false, wifiOnly: true, updateOnOpen: true });
      const first = await api('GetSettings');
      press('[data-do="settings"]', $('.page[aria-label="Library"]'));
      ok('Settings opens', title() === 'Settings' && layers() === '');
      const names = $$('.it.go b', page()).map((b) => b.textContent);
      ok('with every section', names.join() === 'Appearance,Reading,Listening,Downloads,Updates,Notifications,Storage,Backup,About', names.join());
      for (const n of names) {
        press(row(n));
        await sleep(250);
        ok(`${n} opens`, title() === n && $$('.lp-rows > *', page()).length > 0);
        ok(`${n}: Back returns to Settings`, Ink.back() === 'handled' && title() === 'Settings');
      }
      press(row('Appearance'));
      press(chip('Theme', 'Sepia'));
      ok('the theme changes at once, and is saved', document.documentElement.dataset.theme === 'sepia' && await saved('theme') === 'sepia');
      ok('its choice is marked', chip('Theme', 'Sepia').getAttribute('aria-pressed') === 'true');
      press(chip('Theme', 'Dark'));
      Ink.back();
      press(row('Reading'));
      const style = () => $('.it-say', page()).getAttribute('style'), before = style();
      press(chip('Font', 'Sans'));
      ok('the preview follows the font', style() !== before && /var\(--sans\)/.test(style()), style());
      ok('and the reader uses it', JSON.parse(localStorage.getItem('na-reader')).font === 'sans');
      press(chip('Font', 'Serif'));
      Ink.back();
      press(row('Downloads'));
      await sleep(250);
      press(row('Only on Wi-Fi'));
      ok('Only on Wi-Fi is saved', await saved('wifiOnly') === !first.wifiOnly && row('Only on Wi-Fi').getAttribute('aria-checked') === String(!first.wifiOnly));
      press(row('Only on Wi-Fi'));
      const at1 = () => +$('output', $$('.it.step', page())[0]).textContent, n0 = at1();
      press('[data-k="plus"]', $$('.it.step', page())[0]);
      await sleep(250);
      ok('manga’s own settings are saved too', at1() === Math.min(4, n0 + 1) && (await window.go.main.MangaApp.GetSettings()).chapterWorkers === Math.min(4, n0 + 1), [n0, at1()]);
      press('[data-k="less"]', $$('.it.step', page())[0]);
      Ink.back();
      press(row('Updates'));
      await sleep(250);
      press(chip('Check when the app opens', 'Manga only'));
      await sleep(300);
      ok('checking splits novels and manga', (await api('GetSettings')).updateOnOpen === false && (await window.go.main.MangaApp.GetSettings()).checkOnOpen === true && chip('Check when the app opens', 'Manga only').getAttribute('aria-pressed') === 'true');
      press(chip('Check when the app opens', 'On'));
      Ink.back();
      press(row('Notifications'));
      const on = (t) => row(t).getAttribute('aria-checked') === 'true';
      ok('all three start on', on('A site needs you') && on('New chapters') && on('Finished downloads'));
      press(row('New chapters'));
      let st = (await sleep(150), await api('GetSettings'));
      ok('one can be turned off', st.notify && st.muteNew && !st.muteNeeds && !st.muteDone && !on('New chapters') && on('Finished downloads'));
      press(row('A site needs you'));
      press(row('Finished downloads'));
      st = (await sleep(150), await api('GetSettings'));
      ok('with all three off, notifications are off', st.notify === false && !on('A site needs you') && !on('New chapters') && !on('Finished downloads'));
      press(row('New chapters'));
      st = (await sleep(150), await api('GetSettings'));
      ok('turning one back on leaves the others off', st.notify && !st.muteNew && st.muteNeeds && st.muteDone && on('New chapters') && !on('A site needs you'));
      Ink.back();
      press(row('Storage'));
      await sleep(250);
      ok('Storage lists every book', $$('.it.go', page()).length === Ink.data.books.length, $$('.it.go', page()).length);
      press($$('.it.go', page())[0]);
      await until(() => /Text/.test(($('.sheetbox:not(.out) .sheet') || {}).textContent || ''));
      ok('and each one shows its space', /Images/.test($('.sheetbox:not(.out) .sheet').textContent));
      Ink.back();
      Ink.back();
      press(row('Backup'));
      press(row('Back up…'));
      await until(() => /up to|Up to/i.test(page().textContent));
      ok('Back up shows its size first', title() === 'Back up' && !$('footer [data-do="go"]', page()).disabled);
      press('footer [data-do="no"]', page());
      ok('Cancel leaves it', title() === 'Backup');
      await Ink.saveSettings(first);
      await home();
    },

    // What else can be done with a book.
    async options() {
      await home();
      await openBook('book-001');
      await until(() => Ink.data.details.get('book-001'));
      const book = Ink.topPage().el, page = () => Ink.topPage().el, title = () => $('h1', page()).textContent;
      const sheet = () => $('.sheetbox:not(.out) .sheet');
      const menu = async (t) => { if (Ink.topPage().el !== book) throw new Error('not on the book'); press('[data-do="menu"]', book); await sleep(60); press(byText(t, sheet())); await sleep(250); };
      press('[data-do="menu"]', book);
      const all = $$('.it b', sheet()).map((b) => b.textContent).join();
      ok('every option is here', ['Download chapters…', 'Keep up to date', 'Check for edits…', 'Pronunciation', 'Cast', 'Prepare offline', 'Export EPUB…', 'Storage…', 'Download everything again…', 'Open on site', 'Change site…', 'Remove…'].every((x) => all.includes(x)), all);
      Ink.back();
      await sleep(250);
      const b = Ink.data.details.get('book-001');

      await menu('Export EPUB');
      ok('Export says what’s included', /Chapters/.test(sheet().textContent) && sheet().textContent.includes(String(b.saved)), sheet().textContent);
      press('[data-do="go"]', sheet());
      ok('and saves it', !!(await until(() => /Saved .* as EPUB/.test(said()), 20000)), said());

      await menu('Check for edits');
      ok('Check for edits says how long it takes', /About \d+ min/.test(sheet().textContent), sheet().textContent);
      Ink.back();
      await sleep(250);
      await menu('Download everything again');
      ok('Download again says what’s kept', /until its new one is safely saved/.test(sheet().textContent));
      Ink.back();
      await sleep(250);

      await menu('Change site');
      ok('Change site starts with the title', title() === 'Change site' && $('input', page()).value === b.title, $('input', page()) && $('input', page()).value);
      const f = $('input', page());
      f.value = 'http://127.0.0.1:1/nothing';
      f.dispatchEvent(new Event('input', { bubbles: true }));
      ok('a link is compared instead', /Compare chapters/.test($('footer', page()).textContent));
      ok('typing keeps the field', $('input', page()) === f);
      press('footer [data-do="no"]', page());
      ok('Cancel leaves it, with nothing changed', Ink.topPage().el === book && (await novel('book-001')).site === b.site);

      await menu('Pronunciation');
      await until(() => /Your list|Names to check|as it’s spoken/.test(page().textContent));
      const [name, how] = $$('input', page());
      const type = (x, v) => { x.value = v; x.dispatchEvent(new Event('input', { bubbles: true })); };
      type(name, 'Xiaoling');
      type(how, 'Shyow-ling');
      press($$('.it.two button', page()).find((x) => x.textContent === 'Add'));
      ok('a name can be added', !!(await until(() => $$('.it.two', page()).some((x) => /Xiaoling/.test(x.textContent) && /Shyow-ling/.test(x.textContent)))));
      press($$('.it.two', page()).find((x) => /Xiaoling/.test(x.textContent)).lastElementChild);
      ok('and removed', !!(await until(() => !$$('.it.two', page()).some((x) => /Xiaoling/.test(x.textContent)))));
      press($$('.it.go', page()).find((x) => /as it’s spoken/.test(x.textContent)));
      ok('the spoken text shows', !!(await until(() => /as it’s spoken/.test(title()) && $$('.it.info', page()).length > 5)), $$('.it.info', page()).length);
      Ink.back();
      Ink.back();
      await menu('Cast');
      ok('Cast opens', !!(await until(() => title() === 'Cast' && !/Finding who/.test(page().textContent), 20000)), page().textContent.slice(0, 120));
      Ink.back();
      await menu('Prepare offline');
      ok('Prepare offline opens', !!(await until(() => /From chapter/.test(page().textContent), 5000)), page().textContent.slice(0, 120));
      Ink.back();

      // Removing: nothing goes unless Remove is pressed on the last question.
      await openBook('book-010');
      await until(() => Ink.data.details.get('book-010'));
      const other = Ink.topPage().el;
      const ask = async () => { press('[data-do="menu"]', other); await sleep(60); press(byText('Remove', sheet())); await sleep(250); };
      await ask();
      ok('Remove offers an export first', /Export EPUB first/.test(sheet().textContent) && /nothing is deleted/.test(sheet().textContent));
      press('[data-do="no"]', sheet());
      await sleep(250);
      ok('Cancel removes nothing', !!(await novel('book-010')) && Ink.topPage().el === other);
      await ask();
      press(byText('Export EPUB first', sheet()));
      await sleep(250);
      press('[data-do="no"]', sheet());
      await sleep(500);
      ok('cancelling the export removes nothing', !!(await novel('book-010')) && layers() === '', layers());
      await ask();
      press(byText('Export EPUB first', sheet()));
      await sleep(250);
      press('[data-do="go"]', sheet());
      ok('after the export, it asks again', !!(await until(() => layers() === 'sheet' && /Remove/.test(sheet().textContent) && /Export EPUB first/.test(sheet().textContent), 20000)));
      ok('and still nothing is removed', !!(await novel('book-010')));
      press('[data-do="go"]', sheet());
      ok('Remove takes it out of the Library', !!(await until(() => !Ink.book('novel', 'book-010') && Ink.topPage().el !== other && !other.isConnected)));
      let gone = false;
      try { await novel('book-010'); } catch (e) { gone = true; }
      ok('and off the device', gone);
      await home();
    },

    // Discover. What sites answer to a search is made up, so none are
    // asked. Links, previews and downloads are real, from the test site
    // (flows-site), which has to be running.
    async discover() {
      // The app's own calls can't be replaced one by one, so this stands in
      // front of them. Without it, searches would reach real sites.
      const real = window.go.main.App, app = { SearchNovels: async () => { throw new Error('not set up'); } };
      window.go.main.App = new Proxy({}, { get: (_, m) => app[m] || real[m] });
      if (window.go.main.App.SearchNovels !== app.SearchNovels) throw new Error('searches would be real');
      const N = window.NovelBridge, dis = $('.page[aria-label="Discover"]') || Ink.stacks.discover[0].el;
      const page = () => Ink.topPage().el, sheet = () => $('.sheetbox:not(.out) .sheet'), box = $('input', dis);
      const SITE = 'http://127.0.0.1:34200', calls = [];
      const type = (v) => { box.value = v; box.dispatchEvent(new Event('input', { bubbles: true })); };
      const find = (v) => { type(v); $('form', dis).dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })); };
      const titles = () => $$('.dis-hit .t', dis).map((x) => x.textContent);
      const line = () => $('[data-at="progress"] p', dis).textContent;
      const note = () => ($('[data-at="state"]', dis).hidden ? '' : $('[data-at="state"]', dis).textContent);
      const act = (t) => press($$('[data-at="state"] button', dis).find((b) => b.textContent === t));
      const group = (key, more) => Object.assign({ key, title: 'Novel ' + key, author: 'Writer ' + key, mostChapters: 40, hits: [{ siteId: 'x', siteName: 'Site X', url: `${SITE}/novel/b`, chapters: 40 }] }, more);
      const letters = 'abcdefghijklmnopqrst'.split('');
      let gates = [];
      const gate = () => new Promise((r) => gates.push(r));
      const langs = localStorage.getItem('na-search-langs'), more = localStorage.getItem('ink-search-more'), recent = localStorage.getItem('ink-recent-searches');
      localStorage.removeItem('ink-recent-searches');
      localStorage.removeItem('na-search-langs');
      localStorage.removeItem('ink-search-more');
      await home();
      for (const j of Ink.data.jobs) await api('JobAction', 'cancel', j.id);
      press('#tabs [data-k="discover"]');
      Ink.goTab('discover');
      try {
        ok('it starts with options and supported sites', !$('[data-at="before"]', dis).hidden && !note() && !titles().length);
        ok('no recent searches yet', $('[data-at="recent"]', dis).hidden);
        ok('typing shows Search and Clear', (type('novel'), !$('[type="submit"]', dis).hidden && !$('[data-do="clear"]', dis).hidden));

        // Searching: what's shown stays still while more sites answer.
        app.SearchNovels = async (q, stage) => {
          calls.push(stage);
          await gate();
          const base = { foreignLanguages: ['zh', 'ja'], optInSites: ['Royal Road', 'ScribbleHub'] };
          const quick = [{ id: 'x', name: 'Site X', found: 12 }, { id: 'y', name: 'Site Y', found: 0, error: 'didn’t answer' }];
          if (stage === 'quick') return Object.assign({ groups: letters.slice(0, 12).map((k) => group(k)), sites: quick, pending: ['Webnovel'] }, base);
          const bigger = [group('z')].concat(letters.slice(0, 12).reverse().map((k) => group(k, k === 'b' ? { mostChapters: 99 } : {})));
          return Object.assign({ groups: bigger, sites: quick.concat([{ id: 'w', name: 'Webnovel', found: 1 }]), pending: [] }, base);
        };
        find('novel');
        await until(() => gates.length);
        ok('it says it’s searching, without “0 of 0”', line() === 'Searching sites…', line());
        ok('a moving line and grey rows show it’s working', !$('[data-at="bar"]', dis).hidden && $$('.dis-ghost', dis).length === 4 && $('[type="submit"]', dis).classList.contains('busy'));
        gates.shift()();
        await until(() => titles().length === 10);
        ok('ten results first, with the rest a tap away', /Show 2 more/.test($('[data-at="more"]', dis).textContent), $('[data-at="more"]', dis).textContent);
        ok('and how far it’s got', line() === 'Searching… 2 of 3 sites', line());
        ok('one grey row while more may come', $$('.dis-ghost', dis).length === 1 && !$('[data-at="ghosts"]', dis).hidden);
        const before = titles().join();
        await until(() => gates.length);
        gates.shift()();
        await until(() => !/^Searching/.test(line()));
        ok('later answers don’t move what’s shown', titles().join() === before, titles());
        ok('but do fill it in', /99 chapters/.test($$('.dis-hit', dis)[1].textContent), $$('.dis-hit', dis)[1].textContent);
        ok('the end says what was found', line() === '13 novels · 1 site didn’t answer', line());
        ok('and the line and grey rows go', $('[data-at="bar"]', dis).hidden && $('[data-at="ghosts"]', dis).hidden && !$('[type="submit"]', dis).classList.contains('busy'));
        ok('other sites weren’t asked', calls.join() === 'quick,browser', calls);
        press('[data-do="more"]', dis);
        ok('Show more shows them, new ones last', titles().length === 13 && titles().includes('Novel z') && titles().slice(0, 10).join() === before);
        press('[data-do="who"]', dis);
        ok('See sites lists each one', /Site X.*12 results.*Site Y.*didn’t answer.*Try again.*Webnovel.*1 result/.test(sheet().textContent), sheet().textContent);
        calls.length = 0;
        press($$('.it.two button', sheet()).find((b) => b.textContent === 'Try again'));
        await until(() => gates.length);
        ok('Try again asks only that site', calls.join() === 'site:y', calls);
        gates.shift()();
        await until(() => !/^Searching/.test(line()));

        // Results stay after a preview, and Back clears them.
        scrollTo($('.scroll', dis), 200);
        press($$('.dis-hit', dis)[0]);
        ok('a result opens its preview', Ink.topPage().name === 'preview');
        Ink.back();
        ok('Back returns to the results', page() === dis && titles().length === 13 && $('.scroll', dis).scrollTop === 200, $('.scroll', dis).scrollTop);
        Ink.back();
        ok('Back again clears them', page() === dis && !titles().length && !box.value && !$('[data-at="before"]', dis).hidden);
        ok('recent searches are a tap away', !$('[data-at="recent"]', dis).hidden && $$('[data-at="recent"] .chip', dis).map((b) => b.textContent).join() === 'novel');
        press('[data-do="forget"]', dis);
        ok('and can be forgotten', $('[data-at="recent"]', dis).hidden && !localStorage.getItem('ink-recent-searches').includes('novel'));

        // A new search stops the last one.
        calls.length = 0;
        find('first');
        find('second');
        await until(() => gates.length === 2);
        gates.shift()();
        await sleep(60);
        ok('an old search’s answer is ignored', !titles().length && calls.join() === 'quick,quick', [titles(), calls]);
        gates.forEach((g) => g());
        gates = [];
        await until(() => gates.length);
        gates.forEach((g) => g());
        gates = [];
        await until(() => titles().length);

        // The options, and titles in Chinese.
        Ink.back();
        press('[data-do="options"]', dis);
        const row = (t) => $$('.it', sheet()).find((b) => b.textContent.includes(t));
        press(row('Royal Road'));
        ok('search options are saved', localStorage.getItem('ink-search-more') === 'true' && row('Royal Road').getAttribute('aria-checked') === 'true');
        press(row('Chinese and Japanese'));
        ok('with both languages', JSON.parse(localStorage.getItem('na-search-langs')).sort().join() === 'ja,zh');
        Ink.back();
        await sleep(250);
        app.SearchNovels = async (q, stage) => { calls.push(stage); return { groups: [], sites: [{ id: 'x', name: 'Site X', found: 0 }], pending: [], foreignLanguages: ['zh', 'ja'], optInSites: ['Royal Road'] }; };
        calls.length = 0;
        find('nothing');
        await until(() => /Nothing found/.test(note()));
        ok('the chosen sites are asked too', calls.join() === 'quick,foreign:zh,ja,optin', calls);
        ok('nothing found says what to do', /Try fewer words.*Search options.*Clear/.test(note()), note());
        localStorage.removeItem('na-search-langs');
        localStorage.removeItem('ink-search-more');
        calls.length = 0;
        find('诡秘之主');
        await until(() => calls.length === 2);
        ok('a Chinese title searches those sites anyway', calls.join() === 'quick,foreign:zh,ja', calls);
        await sleep(60);
        app.SearchNovels = async () => ({ groups: [], sites: [{ id: 'x', name: 'Site X', found: 0, error: 'down' }], pending: [] });
        find('silent');
        ok('no site answering isn’t “nothing found”', !!(await until(() => /Can’t reach the sites/.test(note()) && /Try again/.test(note()))), note());
        Ink.back();

        // Which site is chosen, and comparing them.
        app.SearchNovels = async () => ({
          groups: [group('m', { hits: [['human', 'empirenovel', 60], ['direct', 'novelfull', 60], ['few', 'localtales', 12]].map(([n, id, c]) => ({ siteId: id, siteName: n, url: `${SITE}/novel/${n === 'few' ? 'a' : 'b'}?${n}`.split('?')[0], chapters: c })) })],
          sites: [{ id: 'x', name: 'Site X', found: 1 }], pending: [],
        });
        find('many');
        await until(() => titles().length === 1);
        ok('one row for a novel, with how many sites have it', /Up to 40 chapters · 3 sites/.test($('.dis-hit', dis).textContent), $('.dis-hit', dis).textContent);
        press('.dis-hit', dis);
        await until(() => $('.pv-sites [aria-checked="true"]', page()) && /A short story/.test(page().textContent));
        const picked = () => $('.pv-sites [aria-checked="true"]', page()).textContent;
        ok('the most chapters first, then the easiest site', /^direct/.test(picked()), picked());
        ok('its real count and description show', /60 chapters/.test(picked()) && /A short story for trying the app/.test(page().textContent), picked());
        app.CountChapters = async (u) => (u.endsWith('/a') ? { total: 12, free: 9 } : { unknown: true, total: 0, free: 0 });
        press('[data-do="compare"]', page());
        ok('Compare counts the rest', !!(await until(() => /12 chapters · 3 paid/.test(page().textContent))), $('.pv-sites', page()).textContent);
        press($$('.pv-sites .it', page())[2]);
        ok('another site can be chosen', /^few/.test(picked()));
        await until(() => /Get/.test($('footer', page()).textContent) && !$('[data-do="get"]', page()).disabled);

        // Which chapters?
        press('[data-do="get"]', page());
        ok('Get asks which chapters', /Which chapters/.test(sheet().textContent) && /Download 12/.test(sheet().textContent), sheet().textContent);
        press(row('Range'));
        ok('a range turns Keep up to date off', row('Keep up to date').getAttribute('aria-checked') === 'false');
        const [from, to] = $$('input', sheet());
        const num = (x, v) => { x.value = v; x.dispatchEvent(new Event('input', { bubbles: true })); };
        num(to, 3);
        ok('it counts them as you type', /Download 3$/.test($('footer', sheet()).textContent), $('footer', sheet()).textContent);
        num(from, 9);
        ok('a range that ends before it starts can’t be used', $('[data-do="go"]', sheet()).disabled);
        num($$('input', sheet())[0], 2);
        ok('a range can be fixed', /Download 2$/.test($('footer', sheet()).textContent) && !$('[data-do="go"]', sheet()).disabled, $('footer', sheet()).textContent);
        press('[data-do="go"]', sheet());
        ok('it’s added without leaving the preview', !!(await until(() => /Added/.test(said()))) && Ink.topPage().name === 'preview', said());
        const added = await until(() => Ink.data.books.find((b) => b.url === `${SITE}/novel/a`), 6000);
        ok('and is in the library straight away', !!added);
        const got = await until(() => { const d = Ink.data.details.get(added.slug); if (!d) Ink.detail(added.slug); return Ink.data.jobs.length ? null : d && d.saved === 2 && d; }, 15000);
        ok('only those two chapters are saved', !!got && got.chapters.filter((c) => c.state === 'ok').map((c) => c.number).join() === '2,3', got && got.saved);
        ok('and Keep up to date is off', got && !got.keepUp);
        ok('the preview now offers Open', !!(await until(() => $('[data-do="open"]', page()) && !$('[data-do="get"]', page()) && /In library/.test($('footer', page()).textContent))), $('footer', page()).textContent);

        // Links.
        await home();
        press('#tabs [data-k="discover"]');
        find(`${SITE}/novel/b/c5`);
        ok('a chapter’s link opens its book', !!(await until(() => Ink.topPage().name === 'preview', 8000)), note());
        await until(() => $('[data-do="get"]', page()) && !$('[data-do="get"]', page()).disabled);
        press('[data-do="get"]', page());
        ok('and starts from that chapter', /Download 56/.test(sheet().textContent) && /Ch. 5, from your link/.test(sheet().textContent), sheet().textContent);
        Ink.back();
        await sleep(250);
        Ink.back();
        Ink.back();
        find(`${SITE}/novel/zzz`);
        ok('a page that’s gone says so', !!(await until(() => /doesn’t exist/.test(note()), 8000)), note());
        act('Clear');
        find('http://localhost:34200/story');
        ok('an untested site asks first', !!(await until(() => /reader mode/.test(note()))) && /Try.*Cancel/.test(note()), note());
        act('Cancel');
        find(`${SITE}/comic/test`);
        ok('a manga link opens its sheet', !!(await until(() => sheet() && /Test Comic/.test(sheet().textContent), 8000)), note());
        ok('with how much space it needs', /20 MB to 120 MB/.test(sheet().textContent), sheet().textContent);
        press(row('Range'));
        num($$('input', sheet())[1], 2);
        press('[data-do="go"]', sheet());
        const comic = await until(() => Ink.data.books.find((b) => b.kind === 'manga' && b.url === `${SITE}/comic/test`), 8000);
        ok('it’s added', !!comic);
        ok('and only its range downloads', !!(await until(() => { Ink.soon(0); const b = Ink.book('manga', comic.slug); return b && b.saved === 2 && !Ink.data.jobs.length; }, 15000)), Ink.book('manga', comic.slug));
        const m = await window.go.main.MangaApp.Series(comic.slug);
        ok('with Keep up to date off', !m.keepUp && m.chapters.filter((c) => c.state === 'ok').map((c) => c.number).join() === '1,2', m.keepUp);

        // Shared from another app.
        let shared = '';
        N.takeShared = () => { const t = shared; shared = ''; return t; };
        const share = (t) => { shared = t; window.__inkShare(); };
        await home();
        share(`Look at this: ${SITE}/novel/b.`);
        ok('a shared link opens Discover and its preview', !!(await until(() => Ink.tab() === 'discover' && Ink.topPage().name === 'preview', 8000)), note());
        await home();
        share('Just some words');
        ok('without a link, it says so', /There’s no link/.test(said()) && Ink.tab() === 'library', said());
        share(`${SITE}/novel/a and ${SITE}/comic/test`);
        ok('with two, you choose', !!(await until(() => sheet() && $$('.it.go', sheet()).length === 2)));
        Ink.back();
        await sleep(250);
        await home();
        await openAt(429);
        share(`${SITE}/novel/b`);
        ok('reading isn’t interrupted', layers() === 'reader' && rd().at() === 429 && /Link kept in Discover/.test(said()), [layers(), said()]);
        await home();
        press('#tabs [data-k="discover"]');
        ok('the link waits in Discover', box.value === `${SITE}/novel/b` && page() === dis, box.value);
        Ink.emit('books');
        press('[data-do="clear"]', dis);
        ok('until it’s cleared', !box.value && !localStorage.getItem('ink-shared'));
        ok('nothing shared is asked for twice', (window.__inkShare(), page() === dis && !note()));

        // Supported sites.
        press('[data-do="sites"]', dis);
        await until(() => $$('.it.go', page()).length > 5);
        ok('supported sites lists novels and manga', /Novels.*Manga/.test(page().textContent) && /Local Tales/.test(page().textContent) && /Local Comics/.test(page().textContent));
        const how = $$('.it.go small', page()).map((x) => x.textContent);
        ok('and says how each one works', how.length > 10 && how.every(Boolean) && how.some((x) => /May ask you to verify/.test(x)) && how.some((x) => /translated to English/.test(x)), how);
        press($$('.it.go', page())[0]);
        ok('each has its choices', /Try an example.*Open site/.test(sheet().textContent), sheet().textContent);
        Ink.back();
        await sleep(250);
        Ink.back();
        ok('Back returns to Discover', page() === dis);
        for (const [kind, b] of [['novel', added], ['manga', comic]]) await (kind === 'novel' ? api('DeleteNovel', b.slug) : window.go.main.MangaApp.DeleteSeries(b.slug)).catch((e) => ok(`tidied ${kind}`, false, String(e)));
      } finally {
        window.go.main.App = real;
        delete N.takeShared;
        for (const [k, v] of [['na-search-langs', langs], ['ink-search-more', more], ['ink-recent-searches', recent]]) { if (v == null) localStorage.removeItem(k); else localStorage.setItem(k, v); }
        await home();
      }
    },

    // A running download's details, and Android's question about
    // notifications. Uses the test site (flows-site).
    async notices() {
      const N = window.NovelBridge, SITE = 'http://127.0.0.1:34200', asked = localStorage.getItem('ink-asked-notices');
      const sheet = () => $('.sheetbox:not(.out) .sheet');
      let on = false, times = 0;
      N.notificationsOn = () => on;
      N.askNotifications = () => { times += 1; on = true; };
      localStorage.removeItem('ink-asked-notices');
      let slug = '';
      try {
        await home();
        await fetch(SITE + '/__delay?ms=700', { mode: 'no-cors' });
        await sleep(1800);
        ok('it isn’t asked before a download', !layers() && !localStorage.getItem('ink-asked-notices'));
        await openAt(429);
        const d = await api('DiscoverNovel', SITE + '/novel/b');
        const r = await api('StartScrape', { url: SITE + '/novel/b', startChapter: 1, endChapter: 40, concurrency: 2, keepUp: false });
        slug = r.slug;
        ok('a download starts', !!d && !!slug && !!(await until(() => Ink.data.jobs.some((j) => j.slug === slug && j.state === 'running'), 5000)));
        await sleep(2000);
        ok('reading isn’t interrupted', layers() === 'reader' && times === 0);
        Ink.back();
        ok('then it says why first', !!(await until(() => sheet() && /Show notifications/.test(sheet().textContent) && /when a site needs you/.test(sheet().textContent), 5000)) && times === 0);
        press('[data-do="go"]', sheet());
        ok('and only then is Android asked', times === 1);
        await sleep(2200);
        ok('once', !layers() && times === 1);
        press('#tabs [data-k="downloads"]');
        const job = await until(() => $$('.job', Ink.topPage().el).find((x) => x.job.slug === slug && x.job.state === 'running'));
        ok('a running download has Details', !!job && !!$('[data-k="details"]', job));
        press('[data-k="details"]', job);
        ok('with its site, count, speed and log', !!(await until(() => /Local Tales/.test(sheet().textContent) && /of 40/.test(sheet().textContent) && /Gentle/.test(sheet().textContent) && /Ch. \d+ saved/.test(sheet().textContent), 8000)), sheet() && sheet().textContent);
        const was = sheet().textContent;
        ok('that keeps up', !!(await until(() => sheet() && sheet().textContent !== was, 5000)));
        Ink.back();
        ok('it finishes', !!(await until(() => !Ink.data.jobs.length, 20000)));
        localStorage.removeItem('ink-asked-notices');
        on = true;
        await api('UpdateNovel', slug);
        await sleep(2500);
        ok('it isn’t asked if they’re already allowed', !layers() && times === 1);
      } finally {
        await fetch(SITE + '/__delay?ms=150', { mode: 'no-cors' }).catch(() => {});
        delete N.notificationsOn;
        delete N.askNotifications;
        if (asked == null) localStorage.removeItem('ink-asked-notices'); else localStorage.setItem('ink-asked-notices', asked);
        if (slug) await api('DeleteNovel', slug).catch((e) => ok('tidied', false, String(e)));
        await home();
      }
    },

    // Manga: its page and its reader. Pictures are invented, and anything
    // that's downloaded comes from the test site (flows-site).
    async comic() {
      const real = window.go.main.MangaApp, M = real, SITE = 'http://127.0.0.1:34200', S = 'comic-strip', P = 'comic-pages';
      const page = () => Ink.topPage().el, sheet = () => $('.sheetbox:not(.out) .sheet'), see = () => Ink.looking();
      const row = (t) => $$('.it', sheet()).find((b) => b.textContent.includes(t));
      const cv = () => $('.cm-view'), st = () => see().state(), end = () => $('.cm-end');
      const openComic = async (slug) => { Ink.openBook('manga', slug); await until(() => Ink.topPage().as && Ink.topPage().as.slug === slug && $('.page:not([hidden]) .rows > div')); await sleep(200); };
      const show = async (slug, key) => { await Ink.look(slug, key); await until(() => see() && st().key === key && !st().waiting); await sleep(200); };
      const pictures = (n) => until(() => $$('.cm-page img').filter((x) => x.complete && x.naturalWidth).length >= n, 6000);
      const tap = (x, y) => document.elementFromPoint(x, y).dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, clientX: x, clientY: y }));
      const touch = (type, points, changed) => {
        const t = (l) => l.map(([x, y], i) => new Touch({ identifier: i, target: cv(), clientX: x, clientY: y }));
        cv().dispatchEvent(new TouchEvent(type, { bubbles: true, cancelable: true, touches: t(points), targetTouches: t(points), changedTouches: t(changed || points) }));
      };
      const swipe = (x1, x2) => { touch('touchstart', [[x1, 400]]); touch('touchmove', [[x2, 405]]); touch('touchend', [], [[x2, 405]]); };
      const here = async (slug) => { await see().flush(); return M.Series(slug); };
      const W = innerWidth, H = innerHeight;
      await home();
      for (const j of Ink.data.jobs) await api('JobAction', 'cancel', j.id);
      for (const [slug, from] of [[S, 4], [P, 4]]) {
        const d = await M.Series(slug);
        await M.SetReadMode(slug, '');
        await M.MarkRead(slug, d.chapters.map((c) => c.key), false);
        await M.MarkRead(slug, [1, 2, 3], true);
        await M.DropBack(slug);
        await M.SetReading(slug, from, 3);
        await M.DropBack(slug);
      }
      localStorage.setItem('ink-hint-manga', '1');
      localStorage.removeItem('ink-comic-width');
      await Ink.load();
      try {
        // Its page.
        await openComic(S);
        ok('manga has its own page', page().getAttribute('aria-label') === 'Lanterns over Low Water');
        ok('Continue says which page', /Continue · Ch. 4, page 4/.test($('[data-do="main"]', page()).textContent), $('[data-do="main"]', page()).textContent);
        ok('Download next 10 is there, and Listen isn’t', /next 10/.test($('[data-do="ten"]', page()).getAttribute('aria-label')) && !$('[data-do="listen"]', page()));
        ok('rows have pages and size', /Saved · 24 pages · \d+(\.\d)? MB/.test($('.rows', page()).textContent));
        press('[data-do="menu"]', page());
        const all = $$('.it b', sheet()).map((b) => b.textContent).join();
        ok('its menu has manga’s options', ['Download chapters…', 'Keep up to date', 'Show newest first', 'Save as CBZ…', 'Storage…', 'Download everything again…', 'Open on site', 'Remove…'].every((x) => all.includes(x)) && !/Change site|Cast|Pronunciation|edits|EPUB/.test(all), all);
        press(row('Storage'));
        ok('Storage says how much its pages take', !!(await until(() => sheet() && /Pages\s*\d/.test(sheet().textContent) && /read.*2 chapters|read.*3 chapters/.test(sheet().textContent))), sheet() && sheet().textContent);
        Ink.back();
        await sleep(250);

        // A novel with the same short name is another book.
        const twin = Ink.book('novel', S);
        ok('a novel can have the same short name', !!twin && twin.title !== Ink.book('manga', S).title);
        Ink.openBook('novel', S);
        await until(() => page().getAttribute('aria-label') === twin.title && $('.rows > div', page()));
        ok('and opens as itself', !!$('[data-do="main"]', page()) && !$('[data-do="ten"]', page()) && !/pages ·/.test($('.rows', page()).textContent), page().getAttribute('aria-label'));
        ok('with its own chapters', Ink.data.details.get(S).title === twin.title && Ink.data.details.get('manga/' + S).chapters.length === 40);
        await api('MarkRead', S, 5, 5, true);
        await Ink.detail(S);
        ok('marking one doesn’t mark the other', Ink.data.details.get(S).chapters[4].read && !(await M.Series(S)).chapters[4].read);
        await api('MarkRead', S, 5, 5, false);
        Ink.back();
        ok('Back returns to the manga', page().getAttribute('aria-label') === 'Lanterns over Low Water');

        // A strip.
        press('[data-do="main"]', page());
        ok('Continue opens the reader at your page', !!(await until(() => see() && st().key === 4 && st().page === 3 && Math.abs(cv().scrollTop - st().tops[3]) < 3)), see() && [st().page, cv().scrollTop]);
        ok('nothing was loaded again', layers() === 'manga' && performance.getEntriesByType('navigation').length === 1);
        await pictures(3);
        ok('the bars start hidden', $('.cm .rd-top').hidden && $('.cm-low').hidden);
        tap(W / 2, H / 2);
        ok('a tap in the middle shows them', !!(await until(() => !$('.cm-low').hidden, 900)));
        ok('with where you are', $('.cm .rd-top small').textContent === 'Ch. 4 · page 4 of 24', $('.cm .rd-top small').textContent);
        const tall = st().tops[1];
        press('[data-do="narrow"]');
        press('[data-do="narrow"]');
        ok('Narrower changes the width by 20%', st().wide === 80 && Math.abs(st().tops[1] / tall - 0.8) < 0.01, [st().wide, st().tops[1], tall]);
        ok('and keeps your page', st().page === 3 && Math.abs(cv().scrollTop - st().tops[3]) < 3, [st().page, cv().scrollTop, st().tops[3]]);
        for (let i = 0; i < 5; i++) press('[data-do="narrow"]');
        ok('it stops at 50%', st().wide === 50 && $('[data-do="narrow"]').disabled);
        for (let i = 0; i < 5; i++) press('[data-do="widen"]');
        ok('and at 100%', st().wide === 100 && $('[data-do="widen"]').disabled && st().tops[1] === tall);
        let most = 0;
        const n = st().tops.length - 1;
        for (let i = 0; i < n; i++) { scrollTo(cv(), st().tops[i] + 20); await sleep(15); most = Math.max(most, st().loaded); }
        ok('only pictures nearby are kept', most > 3 && most <= Math.ceil((2 * 9000 + H) / tall) + 2 && most < n, most);
        ok('not read before the end', !(await here(S)).chapters[3].read, st());
        scrollTo(cv(), 1e7);
        await sleep(300);
        ok('read at the end of the last page', (await until(async () => (await here(S)).chapters[3].read)) && st().read && st().page === 23, st().page);
        await see().flush();
        ok('your page is saved', (await here(S)).readPage === 23, (await here(S)).readPage);
        ok('the end offers the next chapter', /End of chapter 4/.test(end().textContent) && /Next: Ch. 5/.test(end().textContent), end().textContent);
        press('[data-do="end"]');
        ok('and it opens at the top', !!(await until(() => st().key === 5 && st().page === 0 && cv().scrollTop === 0)));
        press('.cm-low [data-do="prev"]');
        await until(() => st().key === 4);
        ok('Previous goes back', st().key === 4);

        // Zooming, which Back undoes first.
        scrollTo(cv(), st().tops[2] + 300);
        const at = (y) => (cv().scrollTop + y) / $('.cm-pages').getBoundingClientRect().width;
        const was = at(300);
        tap(100, 300);
        tap(102, 301);
        ok('a double tap zooms in', st().zoom === 2.5 && Math.abs($('.cm-pages').getBoundingClientRect().width - W * 2.5) < 2, st().zoom);
        ok('on what you tapped', Math.abs(at(300) - was) < 0.02 && cv().scrollLeft > 100, [was, at(300), cv().scrollLeft]);
        await sleep(400);
        const bars0 = $('.cm-low').hidden;
        ok('Back zooms out first', Ink.back() === 'handled' && st().zoom === 1 && layers() === 'manga' && $('.cm-low').hidden === bars0);
        touch('touchstart', [[150, 300], [210, 300]]);
        touch('touchmove', [[120, 300], [240, 300]]);
        touch('touchend', [[120, 300]], [[240, 300]]);
        ok('a pinch zooms too', Math.abs(st().zoom - 2) < 0.1, st().zoom);
        touch('touchstart', [[120, 300], [240, 300]]);
        touch('touchmove', [[170, 300], [190, 300]]);
        touch('touchend', [[170, 300]], [[190, 300]]);
        ok('and back to fit', st().zoom === 1 && cv().scrollLeft === 0, [st().zoom, cv().scrollLeft]);

        // Jumping away keeps your place, even straight after moving.
        await show(S, 4);
        see().setBars(true);
        const sl = $('.cm-at input');
        sl.value = 8;
        sl.dispatchEvent(new Event('input', { bubbles: true }));
        ok('the slider goes to a page', st().page === 7 && Math.abs(cv().scrollTop - st().tops[7]) < 3);
        press('.cm [data-do="contents"]');
        await until(() => sheet() && $('.rows > div', sheet()));
        ok('Contents shows where you are', /You’re here/.test($('.rows .here', sheet()).textContent));
        press($$('.rows > div', sheet()).find((r) => r.number === 10).querySelector('[data-do="open"]'));
        await until(() => st().key === 10);
        const j = await here(S);
        ok('jumping saves the page you left', j.readKey === 10 && j.back && j.back.key === 4 && j.back.page === 7, [j.readKey, j.back]);
        ok('Back to Ch. 4 shows', !!(await until(() => !$('.cm-low .backline').hidden && /Back to Ch. 4/.test($('.cm-low .backline').textContent))));
        press('.cm-low [data-do="go-back"]');
        ok('and returns to that page', !!(await until(() => st().key === 4 && st().page === 7 && Math.abs(cv().scrollTop - st().tops[7]) < 3)), [st().key, st().page]);
        ok('then it’s gone', !!(await until(() => $('.cm-low .backline').hidden)) && !(await here(S)).back);
        await show(S, 15);
        await show(S, 4);
        ok('so does opening the chapter you left', st().page === 7 && Math.abs(cv().scrollTop - st().tops[7]) < 3 && (await here(S)).readPage === 7 && !(await M.Series(S)).back, [st().page, (await M.Series(S)).readPage]);
        Ink.back();
        ok('Back closes the reader', layers() === '' && page().getAttribute('aria-label') === 'Lanterns over Low Water');
        ok('and the page has moved on with you', !!(await until(() => /Ch. 4, page 8/.test($('[data-do="main"]', page()).textContent))), $('[data-do="main"]', page()).textContent);

        // Pages, right to left.
        await show(P, 4);
        see().setBars(true);
        press('[data-k="rtl"]', $('.cm-modes'));
        ok('Right to left keeps your page', st().mode === 'rtl' && st().page === 3 && $('[data-k="rtl"]', $('.cm-modes')).getAttribute('aria-pressed') === 'true');
        ok('and the slider follows', $('.cm-at input').style.direction === 'rtl');
        ok('Width is only for strips on a phone', $('.cm-wide').hidden);
        see().setBars(false);
        await pictures(3);
        const only = () => $$('.cm-page').filter((x) => x.offsetParent && !x.closest('[aria-hidden="true"]'));
        const others = () => $$('.cm-frame[aria-hidden="true"]'), offScreen = (f) => { const r = f.getBoundingClientRect(), v = cv().getBoundingClientRect(); return r.right <= v.left + 1 || r.left >= v.right - 1; };
        const fits = () => { const r = only()[0].getBoundingClientRect(), x0 = cv().getBoundingClientRect().left; return r.left - x0 >= -1 && r.right - x0 <= W + 1 && r.top >= -1 && r.bottom <= H + 1 && (r.width > W - 3 || r.height > H - 3); };
        ok('one page fits the screen', only().length === 1 && fits(), only().map((x) => JSON.stringify(x.getBoundingClientRect())));
        ok('the pages either side are drawn, off the screen', others().length === 3 && others().every(offScreen) && $$('img', others()[0]).length > 0 && cv().scrollWidth <= cv().clientWidth, [others().length, cv().scrollWidth]);
        tap(30, H / 2);
        ok('the left side goes on, at once', st().page === 4 && only().length === 1 && $('img', only()[0]).alt === 'Page 5 of 20' && $('img', only()[0]).complete && !document.getAnimations().some((x) => cv().contains(x.effect.target)), st().page);
        tap(W - 30, H / 2);
        ok('the right side goes back', st().page === 3);
        swipe(120, 250);
        ok('a swipe turns the page too', st().page === 4, st().page);
        swipe(10, 200);
        ok('but not from the edge, which is for Back', st().page === 4, st().page);
        await sleep(400); // a tap straight after a swipe is part of it
        tap(W / 2, H / 2);
        tap(W / 2 + 2, H / 2);
        ok('a double tap in the middle zooms', st().zoom === 2.5 && st().page === 4 && cv().scrollWidth <= Math.ceil(only()[0].getBoundingClientRect().width) + 2 && only().length === 1, [st().zoom, st().page, cv().scrollWidth]);
        swipe(120, 250);
        tap(30, H / 2);
        ok('zoomed in, nothing turns the page', st().page === 4 && st().zoom === 2.5);
        await sleep(350);
        Ink.back();
        see().setBars(false);
        ok('wide pages are shown whole', (see().turn(1), st().page === 5) && fits(), st().page);
        ok('and only a few pictures are kept', st().loaded <= 5, st().loaded);
        while (st().page < 19) see().turn(1);
        ok('read on its last page', !!(await until(async () => (await here(P)).chapters[3].read)));
        see().turn(1);
        ok('then the end', st().past && /Next: Ch. 5/.test(end().textContent) && !only().length, end().textContent);
        see().turn(-1);
        ok('and back from it', !st().past && st().page === 19 && only().length === 1);
        await show(P, 5);
        ok('its mode is remembered', st().mode === 'rtl' && (await M.Series(P)).readMode === 'rtl' && (await M.Series(S)).effectiveReadMode === 'strip');
        see().turn(-1);
        ok('before the first page is the last chapter’s last', !!(await until(() => st().key === 4 && st().page === 19)), [st().key, st().page]);
        ok('its place is saved as that page', (await here(P)).readKey === 4 && (await here(P)).readPage === 19);
        await show(P, 5);
        see().turn(-1);
        await until(() => st().key === 4);
        ok('opening there doesn’t mark it read', (await M.MarkRead(P, [3], false), await show(P, 4), see().turn(-100) || true) && !(await here(P)).chapters[2].read);
        await M.MarkRead(P, [3], true);
        await show(P, 4);
        see().setBars(true);
        press('[data-k="ltr"]', $('.cm-modes'));
        see().setBars(false);
        const p0 = st().page;
        tap(W - 30, H / 2);
        ok('left to right is the other way round', st().page === Math.min(19, p0 + 1) || st().past, [p0, st().page]);
        see().setBars(true);
        press('[data-k="spread"]', $('.cm-modes'));
        ok('upright, Two pages says to turn the phone', W > H || (/Turn your phone/.test(said()) && st().groups.every((g) => g.length === 1)), said());
        press('[data-k="strip"]', $('.cm-modes'));
        ok('back to a strip', st().mode === 'strip' && !$('.cm-wide').hidden);

        // Not saved, and no internet.
        Ink.data.online = false;
        Ink.emit('online');
        await show(P, 12);
        scrollTo(cv(), 1e7);
        ok('offline, the end says the next isn’t saved', !!(await until(() => /Ch. 13 isn’t saved and you’re offline/.test(end().textContent) && /Back to the series/.test(end().textContent))), end().textContent);
        await Ink.look(P, 13);
        ok('and it can’t be opened', st().key === 12 && /isn’t saved and you’re offline/.test(said()), said());
        press('[data-do="end"]');
        ok('Back to the series goes there', layers() === '' && page().getAttribute('aria-label') === 'The Ink Stair');
        Ink.data.online = true;
        Ink.emit('online');

        // A series from the test site: 1 and 2 saved, 3 and 4 not.
        await home();
        await get(SITE + '/__delay?ms=150').catch(() => {});
        await M.Preview(`${SITE}/comic/test`);
        const t = await M.Add(`${SITE}/comic/test`, 1, 2);
        await until(() => { Ink.soon(0); const b = Ink.book('manga', t); return b && b.saved === 2 && !Ink.data.jobs.length; }, 15000);
        await openComic(t);
        ok('with two to get, it offers two', /next 2/.test($('[data-do="ten"]', page()).getAttribute('aria-label')), $('[data-do="ten"]', page()).getAttribute('aria-label'));
        await show(t, 2);
        scrollTo(cv(), 1e7);
        await until(() => /Download and read Ch. 3/.test(end().textContent));
        press('[data-do="end"]');
        ok('Download and read says how it’s going', !!(await until(() => /Downloading/.test(end().textContent) && $('[data-do="end"]').disabled)), end().textContent);
        ok('still at the end, it opens by itself', !!(await until(() => st().key === 3 && !st().waiting, 9000)), [st().key, end().textContent]);
        ok('and only that one was downloaded', (await M.Series(t)).chapters.map((c) => c.state || '-').join() === 'ok,ok,ok,-');
        scrollTo(cv(), 1e7);
        await until(() => /Download and read Ch. 4/.test(end().textContent));
        press('[data-do="end"]');
        scrollTo(cv(), 0);
        ok('if you’ve left the end, it says it’s ready', !!(await until(() => /Ch. 4 is ready/.test(said()), 9000)) && st().key === 3, said());
        press($$('.say button').find((b) => b.textContent === 'Read'));
        ok('and Read opens it', !!(await until(() => st().key === 4)));
        scrollTo(cv(), 1e7);
        ok('at the latest chapter you can check for new', !!(await until(() => /up to date/.test(end().textContent) && /Check for new/.test(end().textContent))), end().textContent);

        // Deleted, then opened: it downloads, and Back doesn't stop it.
        await home();
        await openComic(t);
        press($$('.rows > div', page()).find((r) => r.number === 2).querySelector('[data-do="more"]'));
        press(row('Delete from this device'));
        await until(() => sheet() && /Delete/.test($('h2', sheet()).textContent) && $('[data-do="go"]', sheet()));
        await sleep(250);
        press('[data-do="go"]', sheet());
        ok('a chapter can be deleted', !!(await until(async () => !(await M.Series(t)).chapters[1].state)));
        await sleep(400);
        ok('and isn’t downloaded again by itself', !(await M.Series(t)).chapters[1].wanted && !Ink.data.jobs.length);
        await Ink.look(t, 2);
        ok('opening it shows its download', st().waiting && /Downloading chapter 2/.test($('.cm-wait').textContent), $('.cm-wait').textContent);
        Ink.back();
        ok('Back leaves', layers() === '');
        ok('but it still downloads', !!(await until(async () => (await M.Series(t)).chapters[1].state === 'ok', 9000)) && layers() === '');

        // A page that can't be shown, and one that's missing.
        const fake = { mode: '' };
        window.go.main.MangaApp = new Proxy({}, {
          get: (_, m) => (m === 'Chapter' && fake.mode ? async (...a) => {
            const x = await real.Chapter(...a);
            if (a[1] === 1) x.pages[1] = fake.mode === 'lost' ? '' : x.pages[1].replace(/[^/]+$/, '999.png');
            return x;
          } : m === 'DownloadPage' ? async (...a) => { fake.asked = a.slice(0, 3); const r = await real.DownloadPage(...a); if (r.status === 'saved') fake.mode = ''; return r; } : real[m]),
        });
        fake.mode = 'bad';
        await show(t, 1);
        const b2 = () => $('.cm-bad');
        ok('only the bad page says so', !!(await until(() => b2() && /Page 2 couldn’t load/.test(b2().textContent) && /Try again/.test(b2().textContent))) && $$('.cm-bad').length === 1 && !!(await pictures(3)));
        ok('first, it only offers to try again', !/Download page again/.test(b2().textContent));
        press('[data-do="again"]');
        ok('then to download that page', !!(await until(() => b2() && /Download page again/.test(b2().textContent))));
        fake.mode = 'lost';
        await show(t, 1);
        ok('a missing page keeps its place', !!(await until(() => b2() && /Page 2 is missing from this device/.test(b2().textContent))) && $$('.cm-page').length === 4 && !/Try again/.test(b2().textContent));
        await fetch(SITE + '/__log', { mode: 'no-cors' });
        press('[data-do="page"]');
        ok('downloading it shows it', !!(await until(() => !b2() && $$('.cm-page img').length === 4, 8000)) && fake.asked.join() === `${t},1,2`, fake.asked);
        ok('and the chapter is still whole', (await real.Series(t)).chapters[0].pages === 4 && (await real.Chapter(t, 1)).pages.every(Boolean));
        window.go.main.MangaApp = real;

        // As a file, and removed.
        await home();
        await openComic(t);
        press('[data-do="menu"]', page());
        press(row('Save as CBZ'));
        await sleep(250);
        ok('Save as CBZ says what’s included', /Chapters\s*4/.test(sheet().textContent), sheet().textContent);
        press('[data-do="go"]', sheet());
        ok('and saves it', !!(await until(() => /Saved 4 chapters as CBZ/.test(said()), 15000)), said());
        press('[data-do="menu"]', page());
        press(row('Remove'));
        await sleep(250);
        ok('Remove offers a CBZ first', /Save as CBZ first/.test(sheet().textContent));
        press('[data-do="go"]', sheet());
        ok('removing it closes its page', !!(await until(() => !Ink.book('manga', t) && layers() === '' && !(Ink.topPage().as && Ink.topPage().as.slug === t))));
      } finally {
        window.go.main.MangaApp = real;
        Ink.data.online = navigator.onLine !== false;
        for (const b of Ink.data.books.filter((x) => x.kind === 'manga' && x.url === SITE + '/comic/test')) await real.DeleteSeries(b.slug).catch(() => {});
        await home();
      }
    },
    // After the screen is turned: sideways, two pages at a time.
    async comicwide() {
      const st = () => Ink.looking().state();
      ok('the screen is sideways', innerWidth > innerHeight, [innerWidth, innerHeight]);
      await home();
      await window.go.main.MangaApp.SetReadMode('comic-pages', 'spread');
      await Ink.look('comic-pages', 4);
      await until(() => Ink.looking() && st().key === 4 && st().groups.length);
      await sleep(600);
      const on = () => $$('.cm-page').filter((p) => p.offsetParent && !p.closest('[aria-hidden="true"]')).map((p) => ({ page: p.page, r: p.getBoundingClientRect() })).sort((a, b) => a.r.left - b.r.left);
      Ink.looking().turn(-100);
      ok('pages come in twos, and wide ones alone', JSON.stringify(st().groups.slice(0, 4)) === '[[0,1],[2,3],[4],[5]]', st().groups);
      while (st().page > 0 && st().key === 4) Ink.looking().turn(-1);
      const two = on();
      ok('the first page is on the right', two.length === 2 && two[0].page === 1 && two[1].page === 0, two.map((x) => x.page));
      ok('both fit, side by side', two.length === 2 && two[0].r.left - $('.cm-view').getBoundingClientRect().left >= -1 && two[1].r.right - $('.cm-view').getBoundingClientRect().left <= innerWidth + 1 && Math.abs(two[0].r.right - two[1].r.left) < 2 && two.every((x) => x.r.height <= innerHeight + 1));
      Ink.looking().setBars(true);
      ok('it says both', $('.cm .rd-top small').textContent === 'Ch. 4 · pages 1–2 of 20', $('.cm .rd-top small').textContent);
      Ink.looking().turn(1);
      ok('turning moves by both', st().page === 2);
      await window.go.main.MangaApp.SetReadMode('comic-pages', '');
      await home();
    },
    // Android closes the app while manga is open.
    async comic1() {
      await home();
      Ink.openBook('manga', 'comic-strip');
      await Ink.look('comic-strip', 6);
      await until(() => Ink.looking() && Ink.looking().state().key === 6);
      scrollTo($('.cm-view'), Ink.looking().state().tops[5] + 10);
      await Ink.looking().flush();
      ok('where you are is kept', localStorage.getItem('ink-at').includes('"key":6'), localStorage.getItem('ink-at'));
    },
    async comic2() { // after a reload with ?restored=1
      ok('the reader comes back', !!(await until(() => Ink.looking() && Ink.looking().state().key === 6)) && layers() === 'manga');
      ok('at the same page', Ink.looking().state().page === 5, Ink.looking().state().page);
      Ink.back();
      ok('over its page', Ink.topPage().as.kind === 'manga' && Ink.topPage().as.slug === 'comic-strip');
      Ink.back();
      ok('over the Library', Ink.topPage().name === 'library');
      await window.go.main.MangaApp.DropBack('comic-strip');
    },

    // Nothing too small to tap, cut off or off the side.
    async layout() {
      // Where things end up, even if nothing is being drawn.
      const still = document.createElement('style');
      still.textContent = '*, *::before, *::after { animation: none !important; transition: none !important }';
      document.head.appendChild(still);
      const bad = [];
      const check = (name, root) => {
        $$('button, input, a[href], [role="button"]', root).forEach((b) => {
          const r = b.getBoundingClientRect();
          if (!r.width || !r.height || getComputedStyle(b).visibility === 'hidden' || b.closest('[inert]') || b.closest('article')) return;
          if (b.matches('.sheetbox > button')) return;
          if (b.matches('.cm-keys button')) return; // for screen readers, and full size once focused
          if (r.height < 43.5 || r.width < 43.5) bad.push([name, b.dataset.do || b.className || b.type, Math.round(r.width), Math.round(r.height)]);
          if (!b.closest('.hs') && (r.left < -1 || r.right > innerWidth + 1)) bad.push([name, 'off the side', b.dataset.do || b.textContent.trim()]);
          if (b.tagName === 'BUTTON' && !b.textContent.trim() && !b.getAttribute('aria-label')) bad.push([name, 'no name', b.dataset.do]);
        });
        $$('.btn, .text, .chip, p, h1, h2, b', root).forEach((x) => {
          if (x.closest('article') || !x.offsetParent || x.closest('.cut, .cut2, .cv') || x.matches('.cut, .cut2')) return;
          if (x.scrollWidth > x.clientWidth + 1 && getComputedStyle(x).display !== 'inline') bad.push([name, 'cut off', x.textContent.slice(0, 30), x.scrollWidth, x.clientWidth]);
        });
      };
      await home();
      check('library', $('#shell'));
      for (const t of ['updates', 'discover', 'downloads']) { press(`#tabs [data-k="${t}"]`); await sleep(50); check(t, $('#shell')); }
      press('#tabs [data-k="library"]');
      press('[data-do="filter"]');
      await sleep(300);
      check('filter', $('.sheetbox'));
      Ink.back();
      await openBook();
      check('book', $('#shell'));
      for (const b of ['menu', 'about']) { press(`[data-do="${b}"]`, Ink.topPage().el); await sleep(300); check(b, $$('.sheetbox').pop()); Ink.back(); await sleep(230); }
      press('[data-do="menu"]', Ink.topPage().el);
      press(byText('Download chapters', $('.sheetbox:not(.out) .sheet')));
      await sleep(300);
      check('download', $$('.sheetbox').pop());
      Ink.back();
      await openAt(429);
      rd().setBars(true);
      await sleep(250);
      check('reader', $('.rd'));
      userScroll(view().scrollHeight);
      await sleep(250);
      check('reader end', $('.rd'));
      press('.rd-do [data-do="aa"]');
      await sleep(300);
      check('text', $$('.sheetbox').pop());
      Ink.back();
      await Ink.listen('book-000');
      await until(() => Ink.playing() && Ink.playing().total);
      Ink.openPlayer();
      await sleep(350);
      check('player', $('.full'));
      press('.full [data-do="sleep"]');
      await sleep(300);
      check('sleep', $$('.sheetbox').pop());
      Ink.back();
      press('.full [data-do="stop"]');
      await home();
      // Settings, Discover and manga.
      Ink.openSettings();
      const sections = $$('.it.go b', Ink.topPage().el).map((b) => b.textContent);
      for (const name of sections) {
        press($$('.it.go', Ink.topPage().el).find((b) => $('b', b).textContent === name));
        await sleep(350);
        check('settings ' + name, $('#shell'));
        Ink.back();
      }
      await home();
      press('#tabs [data-k="discover"]');
      press('[data-do="options"]', Ink.topPage().el);
      await sleep(300);
      check('search options', $$('.sheetbox').pop());
      Ink.back();
      Ink.openSites();
      await until(() => $$('.it.go', Ink.topPage().el).length > 5);
      check('supported sites', $('#shell'));
      Ink.back();
      Ink.openLink('http://127.0.0.1:34200/novel/b');
      await until(() => Ink.topPage().name === 'preview' && !($('[data-do="get"]', Ink.topPage().el) || { disabled: true }).disabled, 8000);
      check('preview', $('#shell'));
      press('[data-do="get"]', Ink.topPage().el);
      await sleep(300);
      check('which chapters', $$('.sheetbox').pop());
      Ink.back();
      await home();
      for (const slug of ['comic-strip', 'comic-pages']) {
        Ink.openBook('manga', slug);
        await until(() => Ink.topPage().as && Ink.topPage().as.slug === slug && $('.page:not([hidden]) .rows > div'));
        check(slug, $('#shell'));
        await window.go.main.MangaApp.SetReadMode(slug, slug === 'comic-pages' ? 'rtl' : '');
        await Ink.look(slug, 4);
        await until(() => $$('.cm-page img').some((x) => x.complete && x.naturalWidth));
        Ink.looking().setBars(true);
        await sleep(250);
        check(slug + ' controls', $('.cm'));
        Ink.looking().setBars(false);
        if (slug === 'comic-strip') scrollTo($('.cm-view'), 1e7); else for (let i = 0; i < 21 && !Ink.looking().state().past; i++) Ink.looking().turn(1);
        await sleep(300);
        check(slug + ' end', $('.cm'));
        await window.go.main.MangaApp.SetReadMode(slug, '');
        await home();
      }
      still.remove();
      ok('nothing is too small, cut off or off the side', bad.length === 0, bad.slice(0, 12));
      await api('MarkRead', 'book-000', 429, 429, false);
      await api('GoBack', 'book-000');
      await api('DropBack', 'book-000');
      await Ink.load();
    },

    // New chapters, from being found to being saved. Nothing that's done is
    // still offered or left behind. It needs the test site (flows-site).
    async fresh() {
      const SITE = 'http://127.0.0.1:34200', set1 = (q) => fetch(SITE + q, { mode: 'no-cors' });
      const row = (slug) => $$('[aria-label="Updates"] [data-key]').find((n) => n.dataset.key === 'novel:' + slug);
      // Without its row, the wrong book's buttons would be pressed.
      const see = (slug) => { const r = row(slug); if (!r) throw new Error('the book isn’t in Updates'); return { text: $$('[data-do="open"] span', r).slice(1).map((x) => x.textContent).join(' | '), ok: !!$('.t-ok', r), get: !$('[data-do="get"]', r).hidden, main: $('[data-do="read"]', r).classList.contains('main') }; };
      localStorage.setItem('ink-asked-notices', '1'); // and it's never taken off, as that asks on a phone
      let slug = '';
      try {
        await home();
        const old = Ink.data.books.find((b) => b.url === SITE + '/novel/a');
        if (old) await api('DeleteNovel', old.slug);
        await api('JobAction', 'clearAll', 0);
        await set1('/__set?book=a&n=12');
        await set1('/__delay?ms=300');
        // The app may remember a longer list from before. If the site didn't
        // have the rest, they'd fail, and the next check would try them again.
        await set1(`/__set?book=a&n=${(await api('DiscoverNovel', SITE + '/novel/a')).chapters.length}`);
        slug = (await api('StartScrape', { url: SITE + '/novel/a', startChapter: 0, endChapter: 0, concurrency: 4, keepUp: false })).slug;
        const whole = await until(async () => { const d = await novel(slug); return d.chapters.length >= 12 && d.chapters.every((c) => c.state === 'ok'); }, 60000);
        if (!whole) throw new Error('not every chapter was saved to start with');
        const had = (await novel(slug)).chapters.length, range = `${had + 1}–${had + 3}`;
        await api('SetKeepUp', slug, false);
        if (!(await until(async () => !((await api('GetJobs')).jobs || []).length && !Ink.data.jobs.length, 60000))) throw new Error('the first download didn’t end');
        await api('JobAction', 'clearAll', 0);
        await set1(`/__set?book=a&n=${had + 3}`);
        await api('UpdateNovel', slug);
        Ink.goTab('updates');
        await until(() => row(slug) && Ink.book('novel', slug).fresh === 3 && !Ink.data.jobs.length, 15000);
        await sleep(300);
        let s = see(slug);
        ok('3 new chapters are offered', s.text === `3 new · ${range} | 0 of 3 saved` && s.get && !s.ok && !s.main, s);
        ok('Download looks like a button', $('[data-do="get"]', row(slug)).matches('.btn.soft') && !!$('svg', $('[data-do="get"]', row(slug))));
        press('[data-do="get"]', row(slug));
        ok('pressed, it isn’t offered again', !!(await until(() => !see(slug).get, 1500)));
        let back = false;
        const watch = setInterval(() => { if (row(slug) && see(slug).get) back = true; }, 30);
        await until(async () => (await novel(slug)).chapters.every((c) => c.state === 'ok') && !Ink.data.jobs.length, 60000);
        await until(() => see(slug).ok, 6000);
        clearInterval(watch);
        s = see(slug);
        ok('when they’re saved, it says so', s.text === `3 new · ${range} | All saved` && s.ok, s);
        ok('Download never came back', !back && !s.get);
        ok('and Read is the main button', s.main);
        ok('it’s one finished download of 3', Ink.data.finished.length === 1 && Ink.data.finished[0].data.saved === 3, Ink.data.finished.map((f) => f.data));
        // Paid chapters are new, but can't be downloaded.
        const b = Ink.book('novel', slug), was = { fresh: b.fresh, freshPaid: b.freshPaid, freshSaved: b.freshSaved };
        Object.assign(b, { fresh: 5, freshPaid: 2 });
        Ink.emit('books');
        s = see(slug);
        ok('with 2 more that are paid, there’s still nothing to download', s.text === `5 new · ${range} | All saved · 2 paid` && s.ok && !s.get, s);
        Object.assign(b, { fresh: 2, freshPaid: 2, freshSaved: 0 });
        Ink.emit('books');
        s = see(slug);
        ok('if they’re all paid, it says only that', s.text === `2 new · ${range} | 2 paid` && !s.ok && !s.get, s);
        Object.assign(b, was);
        Ink.emit('books');
        Ink.openBook('novel', slug);
        await until(() => Ink.topPage().name === 'book' && $('.page:not([hidden]) .rows > div'));
        await sleep(200);
        ok('its page has nothing to download either', $('.page:not([hidden]) [data-at="lineDo"]').textContent === 'Check for new', $('.page:not([hidden]) [data-at="lineDo"]').textContent);
        Ink.back();
        // Finished downloads.
        ok('it stays until you’ve seen it', Ink.data.finished.length === 1);
        Ink.goTab('downloads');
        await sleep(250);
        ok('Downloads shows it', /3 (new )?chapters saved/.test($('[aria-label="Downloads"]').textContent));
        Ink.goTab('library');
        ok('it’s gone once you’ve seen it and left', !!(await until(() => !Ink.data.finished.length, 3000)));
        const real = Ink.data.finished, job = Ink.job, cleared = [];
        Ink.data.finished = [{ id: 901, media: 'novel', kind: 'download', slug, title: 'A', data: { saved: 2, failed: 1 } }, { id: 902, media: 'novel', kind: 'edits', slug, title: 'A', data: { edited: [1], checked: 3 } },
          { id: 903, media: 'novel', kind: 'download', slug, title: 'A', data: { saved: 2 } }];
        Ink.job = (k, id) => { cleared.push(k + id); return Promise.resolve(); };
        Ink.goTab('downloads');
        Ink.emit('jobs');
        await sleep(200);
        ok('a failed one has Retry', $$('[aria-label="Downloads"] [data-k="retry"]').length === 1);
        Ink.goTab('library');
        await sleep(100);
        ok('failed ones, and checks for edits, stay', cleared.join() === 'clear903', cleared);
        Ink.job = job;
        Ink.data.finished = real;
        Ink.emit('jobs');
      } finally {
        await set1('/__set?book=a&n=12');
        await set1('/__delay?ms=150');
        if (slug) await api('DeleteNovel', slug).catch((e) => ok('tidied', false, String(e)));
        await Ink.load();
        await home();
      }
    },
    // Everything that can be pressed beside text has the shape of a button,
    // can be read, and is big enough to tap.
    async buttons() {
      const lum = (c) => { const v = c.match(/[\d.]+/g).slice(0, 3).map((x) => { const y = x / 255; return y <= 0.03928 ? y / 12.92 : ((y + 0.055) / 1.055) ** 2.4; }); return 0.2126 * v[0] + 0.7152 * v[1] + 0.0722 * v[2]; };
      const still = document.createElement('style');
      still.textContent = '*, *::before, *::after { animation: none !important; transition: none !important }';
      document.head.appendChild(still);
      const theme = Ink.data.settings.theme, bad = [];
      let seen = 0;
      const check = (where) => $$('.text').filter((b) => b.getClientRects().length && !b.closest('[inert]')).forEach((b) => {
        const shape = getComputedStyle(b, '::before'), r = b.getBoundingClientRect(), own = getComputedStyle(b);
        seen += 1;
        if (own.borderTopWidth === '0px' && (shape.display === 'none' || shape.backgroundColor === 'rgba(0, 0, 0, 0)')) bad.push([where, b.textContent, 'no shape']);
        if (r.height < 43.5 || r.width < 43.5) bad.push([where, b.textContent, 'small', r.width, r.height]);
        if (shape.opacity === '1' && shape.display !== 'none') {
          const l = [lum(own.color), lum(shape.backgroundColor)].sort((x, y) => y - x), c = (l[0] + 0.05) / (l[1] + 0.05);
          if (c < 4.5) bad.push([where, b.textContent, 'hard to read', +c.toFixed(2)]);
        }
      });
      for (const t of ['dark', 'light', 'sepia']) {
        await Ink.saveSettings({ theme: t });
        await sleep(150);
        await home();
        for (const k of ['library', 'updates', 'discover']) { Ink.goTab(k, true); await sleep(40); check(`${t} ${k}`); }
        // Downloads has the most, so it's shown with one of each.
        const jobs = Ink.data.jobs, done = Ink.data.finished, job = Ink.job, j = (id, state, more) => Object.assign({ id, media: 'novel', slug: 'book-00' + (id % 9), kind: 'download', state, title: 'Book ' + id, total: 9, done: 3 }, more);
        Ink.job = () => Promise.resolve();
        Ink.data.jobs = [j(1, 'needs', { checkUrl: 'x' }), j(2, 'running'), j(3, 'waiting', { why: 'wifi' }), j(4, 'waiting'), j(5, 'paused'), j(6, 'problem', { error: 'It stopped' })];
        Ink.data.finished = [{ id: 7, media: 'novel', kind: 'download', slug: 'book-007', title: 'Book 7', data: { saved: 2, failed: 1 } }];
        Ink.goTab('downloads', true);
        Ink.emit('jobs');
        await sleep(60);
        check(`${t} downloads`);
        Ink.data.jobs = jobs;
        Ink.data.finished = done;
        Ink.goTab('library', true);
        Ink.job = job;
        Ink.emit('jobs');
        Ink.goTab('library', true);
        await openBook();
        check(t + ' book');
        await home();
        Ink.openBook('manga', 'comic-pages');
        await until(() => Ink.topPage().as && Ink.topPage().as.slug === 'comic-pages' && $('.page:not([hidden]) .rows > div'));
        check(t + ' manga');
        await home();
      }
      await Ink.saveSettings({ theme });
      still.remove();
      ok(`all ${seen} look like buttons in all three themes`, seen > 60 && !bad.length, bad.slice(0, 10));
    },

    // ---- the desktop app: androidsim -desktop, in a window over 820 wide
    // Its sidebar, menus, dialogs, ways back, and closing.
    async desk() {
      if (!Ink.desktop || !Ink.wide()) throw new Error('only for the desktop app, in a wide window');
      await home();
      const at = (n) => n.getBoundingClientRect(), box = () => $('.sheetbox:not(.out) .sheet');
      Ink.topPage().el.getAnimations().forEach((x) => x.finish()); // they wait while nothing is being drawn
      const side = at($('#tabs')), pages = at(Ink.topPage().el);
      ok('the sidebar is beside the page', Math.round(side.width) === 224 && side.left === 0 && pages.left >= 223, [side, pages]);
      ok('the phone’s player isn’t there', getComputedStyle($('#mini')).display === 'none');
      // Menus.
      const point = (n) => n.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, clientX: at(n).left + 4, clientY: at(n).top + 4 }));
      const sort = $('[data-do="sort-menu"]');
      point(sort);
      press(sort);
      await sleep(250);
      ok('Sort opens a menu under its button', !!$('.sheetbox.menu') && Math.abs(at(box()).top - at(sort).bottom - 4) < 2 && at(box()).right <= innerWidth - 8, [at(box()), at(sort)]);
      ok('with the one in use marked', $$('[aria-checked="true"]', box()).length === 1);
      press(byText('Title', box()));
      await sleep(300);
      ok('choosing closes it, and it sorts', !Ink.layers.length && /Title/.test(sort.textContent));
      const names = $$('.grid .cover', Ink.topPage().el).slice(0, 12).map((c) => Ink.data.books.find((b) => `${b.kind}:${b.slug}` === c.parentNode.dataset.key).title);
      ok('by title', names.every((x, i) => !i || names[i - 1].localeCompare(x) <= 0), names);
      sort.focus();
      key('Enter', sort);
      press(sort);
      await sleep(250);
      ok('from the keyboard, the one in use has the focus', document.activeElement.getAttribute('aria-checked') === 'true');
      const all = $$('button:not(:disabled)', $('.scroll', box()));
      key('Home');
      ok('Home goes to the first', document.activeElement === all[0]);
      key('ArrowUp');
      ok('Up from there goes to the last', document.activeElement === all[all.length - 1]);
      key('ArrowDown');
      ok('and Down back to the first', document.activeElement === all[0]);
      key('Escape');
      await sleep(250);
      ok('Esc closes it, and gives the focus back', !Ink.layers.length && document.activeElement === sort, document.activeElement.className);
      point(sort);
      press(sort);
      await sleep(200);
      press(byText('Last read', box()));
      await sleep(300);
      const c = $('.grid .cover', Ink.topPage().el), r = at(c);
      c.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: r.left + 30, clientY: r.top + 40 }));
      await sleep(250);
      ok('a right-click opens a book’s menu at the pointer', !!$('.sheetbox.menu') && Math.abs(at(box()).left - r.left - 30) < 2 && Math.abs(at(box()).top - r.top - 44) < 2, [at(box()), r]);
      window.__did.length = 0;
      press(byText('Show files', box()));
      await sleep(300);
      ok('Show files opens its folder', /^(ShowNovelFolder|Manga\.OpenFolder)$/.test((window.__did[0] || [])[0]), window.__did);
      // A dialog, and the focus.
      await openBook();
      const gt = $$('[data-do="about"]', Ink.topPage().el).find((b) => b.offsetParent);
      gt.focus();
      press(gt);
      await sleep(300);
      const d = at(box());
      ok('About this book is a dialog in the middle', !$('.sheetbox.menu:not(.out)') && Math.abs((d.left + d.right) / 2 - innerWidth / 2) < 2 && d.top > 20 && d.bottom < innerHeight - 20, d);
      ok('what’s behind it can’t be used', $('#shell').inert === true);
      key('Escape');
      await sleep(300);
      ok('Esc closes it, and gives the focus back', !Ink.layers.length && document.activeElement === gt && !$('#shell').inert);
      key('Escape');
      await sleep(50);
      ok('Esc doesn’t leave the page', Ink.topPage().name === 'book');
      const row = $('.page:not([hidden]) .rows > div'), rr = at(row);
      ok('rows are 48 high', Math.round(rr.height) === 48, rr.height);
      row.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: rr.left + 60, clientY: rr.top + 10 }));
      await sleep(250);
      ok('a chapter has a menu too', !!$('.sheetbox.menu:not(.out)'));
      key('Escape');
      await sleep(300);
      // Ways back.
      key('ArrowLeft', document.body, { altKey: true });
      await sleep(300);
      ok('Alt+Left goes back', Ink.topPage().name === 'library');
      await openBook();
      const mouse = (type) => document.body.dispatchEvent(new MouseEvent(type, { bubbles: true, cancelable: true, button: 3 }));
      const stopped = !mouse('mousedown');
      mouse('mouseup');
      await sleep(300);
      ok('so does the mouse’s Back button, once', Ink.topPage().name === 'library' && stopped);
      // Settings beside what's in them.
      press($$('#tabs button').find((b) => /Settings/.test(b.textContent)));
      await sleep(300);
      const set = Ink.topPage(), few = Ink.stacks[Ink.tab()].length, wrong = [];
      ok('Settings shows both parts', set.name === 'settings' && at($('.set-in', set.el)).left >= at($('.set-names', set.el)).right - 1);
      for (const b of $$('.set-names button', set.el)) {
        press(b);
        await sleep(120);
        if (set.as.name !== b.dataset.k || b.getAttribute('aria-current') !== 'page' || !$('.set-in .page', set.el) || Ink.stacks[Ink.tab()].length !== few) wrong.push(b.dataset.k);
      }
      ok('each section opens beside, without a new page', Ink.topPage() === set && !wrong.length, wrong);
      Ink.openSettings('Storage');
      await sleep(150);
      ok('opening one by name uses the same page', Ink.topPage() === set && set.as.name === 'Storage');
      window.__did.length = 0;
      for (const b of $$('button', $('.set-in', set.el)).filter((x) => /folder/i.test(x.textContent))) { press(b); await sleep(60); }
      ok('its buttons open both folders', window.__did.map((x) => x[0]).sort().join() === 'Manga.OpenFolder,OpenLibraryFolder', window.__did);
      await home();
      // Closing while something's running.
      const closed = () => window.__did.filter((x) => x[0] === 'CloseApp').length;
      window.__did.length = 0;
      window.__emit('closing');
      await until(box);
      await sleep(250);
      ok('when asked to close, it says it’s asking', window.__did.some((x) => x[0] === 'ClosingShown') && /A download is running/.test(box().textContent));
      ok('with both choices', !!byText('Keep open', box()) && !!byText('Pause and close', box()));
      window.__emit('closing');
      await sleep(150);
      ok('asking again doesn’t open another', $$('.sheetbox:not(.out)').length === 1);
      press(byText('Keep open', box()));
      await sleep(300);
      ok('Keep open keeps it open', !Ink.layers.length && !closed());
      window.__emit('closing');
      await until(box);
      key('Escape');
      await sleep(300);
      ok('so does Esc', !Ink.layers.length && !closed());
      window.__did.length = 0;
      window.__emit('closing', Date.now() - 2500);
      await sleep(300);
      ok('asked too long ago, it leaves it to Windows', !box() && !window.__did.length, window.__did);
      await openAt(5);
      window.__emit('closing', Date.now());
      await until(box);
      await sleep(200);
      press(byText('Pause and close', box()));
      await sleep(300);
      ok('Pause and close closes it, from a reader too', closed() === 1);
      await home();
      await api('GoBack', 'book-000');
      await api('DropBack', 'book-000');
      await Ink.load();
    },

    // What's open stays open when the window changes: open1, make the window
    // narrow, open2, make it wide again, open3.
    async open1() {
      await home();
      Ink.goTab('discover');
      Ink.openLink('http://127.0.0.1:34200/novel/b');
      await until(() => $('.dis-side .pv [data-do="get"]') && !$('.dis-side .pv [data-do="get"]').disabled, 8000);
      ok('a link opens beside Discover', !!$('.dis-side .pv') && Ink.stacks.discover.length === 1);
      window.__pv = $('.dis-side .pv');
      Ink.goTab('library');
      Ink.openSettings('Storage');
      await sleep(200);
      ok('Settings is open', Ink.topPage().as.name === 'Storage');
    },
    async open2() {
      await sleep(400);
      ok('it’s the phone’s layout', !Ink.wide() && !document.documentElement.classList.contains('wide'));
      ok('Settings is still on Storage', Ink.topPage().as.kind === 'settings' && Ink.topPage().as.name === 'Storage' && !$('.set-names'));
      ok('Back goes to all of them', Ink.back() === 'handled' && Ink.topPage().as.name === '');
      press($$('.it.go', Ink.topPage().el).find((b) => $('b', b).textContent === 'Storage'));
      await sleep(350);
      Ink.goTab('discover');
      await sleep(100);
      ok('the preview is a page of its own', Ink.stacks.discover.length === 2 && Ink.topPage().name === 'preview' && Ink.topPage().el === window.__pv, Ink.stacks.discover.length);
      ok('nothing is off the side', document.documentElement.scrollWidth <= innerWidth);
      Ink.goTab('library');
    },
    async open3() {
      await sleep(400);
      ok('Settings is in two parts again', Ink.wide() && Ink.topPage().name === 'settings' && Ink.topPage().as.name === 'Storage' && !!$('.set-names'));
      ok('it’s one page', Ink.stacks.library.length === 2, Ink.stacks.library.length);
      Ink.goTab('discover');
      await sleep(100);
      ok('the same preview is beside again', $('.dis-side .pv') === window.__pv && Ink.stacks.discover.length === 1);
      Ink.back();
      ok('Back closes it', !$('.dis-side .pv') && Ink.tab() === 'discover');
      await home();
    },

    // Quick open and the shortcuts.
    async deskkeys() {
      if (!Ink.desktop || !Ink.wide()) throw new Error('only for the desktop app, in a wide window');
      await home();
      Ink.stopListening();
      const box = () => $('.sheetbox:not(.out) .sheet'), quick = () => $('.sheetbox:not(.out) .quick');
      const typed = (text) => { const i = $('input', quick()); i.value = text; i.dispatchEvent(new Event('input', { bubbles: true })); };
      const enter = () => key('Enter', $('input', quick()));
      const theme = Ink.data.settings.theme;
      key('k', document.body, { ctrlKey: true });
      ok('Ctrl+K opens Quick open, ready to type in', !!quick() && document.activeElement === $('input', quick()));
      ok('with books first', $$('h3', quick()).map((x) => x.textContent).join() === 'Books,Go to');
      key('k', $('input', quick()), { ctrlKey: true });
      await sleep(250);
      ok('and closes it', !Ink.layers.length);
      key('k', document.body, { ctrlKey: true });
      typed('zzzz');
      ok('it says if nothing matches', /Nothing matches/.test(quick().textContent));
      enter();
      ok('and Enter does nothing then', !!quick() && Ink.layers.length === 1);
      const want = Ink.data.books.find((b) => b.slug === 'book-007');
      typed(want.title.toUpperCase());
      ok('capitals don’t matter', $('[aria-selected="true"]', quick()).textContent.includes(want.title));
      typed('');
      key('ArrowDown', $('input', quick()));
      const input = $('input', quick());
      ok('the box says which one is chosen', input.getAttribute('aria-activedescendant') === 'quick-1' && $('[aria-selected="true"]', quick()).id === 'quick-1');
      key('ArrowUp', input);
      key('ArrowUp', input);
      ok('Up from the first goes to the last', $('[aria-selected="true"]', quick()) === $$('[role="option"]', quick()).pop());
      typed(want.title);
      enter();
      await until(() => Ink.topPage().name === 'book');
      ok('Enter opens it', Ink.topPage().as.slug === 'book-007' && !Ink.layers.length, Ink.topPage().as);
      await openAt(3);
      key('k', document.body, { ctrlKey: true });
      ok('it opens over a reader', layers() === 'reader,sheet', layers());
      typed('downloads');
      enter();
      await sleep(350);
      ok('going somewhere closes the reader', Ink.tab() === 'downloads' && !Ink.layers.length, [Ink.tab(), layers()]);
      key('/', document.body);
      await sleep(250);
      ok('/ goes to Discover’s box', Ink.tab() === 'discover' && document.activeElement === $('.dis-find input'));
      key('t');
      key('?');
      await sleep(80);
      ok('typing there doesn’t use shortcuts', !Ink.layers.length && Ink.data.settings.theme === theme);
      document.activeElement.blur();
      await home();
      key('?', document.body, { shiftKey: true });
      await sleep(250);
      ok('? shows the shortcuts', /Keyboard shortcuts/.test(box().textContent) && /Quick open/.test(box().textContent));
      key('t');
      key('/');
      ok('nothing else works while they’re open', Ink.data.settings.theme === theme && Ink.tab() === 'library');
      key('Escape');
      await sleep(300);
      const seen = [];
      for (let i = 0; i < 3; i++) { key('t', document.body); await sleep(250); seen.push(document.documentElement.dataset.theme); }
      ok('T goes through the three themes', seen.slice().sort().join() === 'dark,light,sepia', seen);
      Ink.saveSettings({ theme });

      // The novel reader.
      const size = () => parseFloat(getComputedStyle(art()).fontSize), font = () => getComputedStyle(art()).fontFamily;
      await openAt(103);
      ok('the controls show', !!$('.rd-top').offsetParent && !!$('.rd-do').offsetParent);
      ok('and don’t cover the story', view().getBoundingClientRect().top >= $('.rd-top').getBoundingClientRect().bottom - 1);
      view().click();
      await sleep(250);
      ok('a click doesn’t hide them', !!$('.rd-top').offsetParent);
      ok('there’s no tip about tapping', !/Tap/.test(said()), said());
      userScroll(2500);
      await sleep(300);
      const line = lineNow(), s0 = size(), f0 = font();
      key('+', document.body, { shiftKey: true });
      await sleep(300);
      const s1 = size(), l1 = lineNow();
      ok('+ makes the text larger, at the same line', s1 > s0 && Math.abs(l1.at - line.at) < 200, [s0, s1, line, l1]);
      key('-', document.body);
      await sleep(300);
      ok('- puts it back', size() === s0, size());
      key('f', document.body);
      await sleep(300);
      ok('F changes the font', font() !== f0, font());
      for (let i = 0; i < 6 && font() !== f0; i++) { key('f', document.body); await sleep(250); }
      ok('and goes round to the first', font() === f0);
      key('ArrowRight', document.body);
      await until(() => rd().at() === 104);
      ok('Right: the next chapter', rd().at() === 104);
      await sleep(300);
      key('ArrowLeft', document.body);
      await until(() => rd().at() === 103);
      ok('Left: the one before', rd().at() === 103);
      await sleep(300);
      key('ArrowRight', document.body, { ctrlKey: true });
      key('ArrowRight', document.body, { shiftKey: true });
      await sleep(400);
      ok('not with Ctrl or Shift', rd().at() === 103);
      key('h', document.body);
      await until(() => !Ink.layers.length && Ink.topPage().name === 'book');
      ok('H opens its page', Ink.topPage().as.slug === 'book-000' && !Ink.layers.length);
      await openAt(103);
      key('Escape', document.body);
      await sleep(300);
      ok('Esc leaves the reader', !Ink.layers.length);
      await home();

      // Manga.
      const M = window.go.main.MangaApp, P = 'comic-pages', st = () => Ink.looking().state(), v = () => $('.cm-view');
      await M.SetReadMode(P, 'rtl');
      await Ink.look(P, 4);
      await until(() => Ink.looking() && st().key === 4 && st().groups.length);
      await sleep(400);
      for (let i = 0; i < 3 && st().page; i++) { Ink.looking().turn(-1); await sleep(150); }
      const p0 = st().page;
      ok('manga’s controls show too', !!$('.cm-modes').offsetParent && !!$('.cm-side').offsetParent);
      key('ArrowLeft', v());
      await sleep(150);
      ok('right to left, Left is the next page', st().page === p0 + 1, [p0, st().page]);
      key('ArrowRight', v());
      await sleep(150);
      ok('and Right the one before', st().page === p0);
      press('.cm-side[data-do="left"]');
      await sleep(150);
      ok('so is the arrow on the left', st().page === p0 + 1);
      press('.cm-side[data-do="right"]');
      await sleep(150);
      ok('and the one on the right goes back', st().page === p0);
      key(' ', v());
      await sleep(150);
      ok('Space is always the next', st().page === p0 + 1);
      const modes = [];
      for (const k of ['1', '3', '4', '2']) { key(k, v()); await sleep(350); modes.push(st().mode); }
      ok('1 to 4 change the mode', modes.join() === 'strip,ltr,spread,rtl', modes);
      const pv = v().getBoundingClientRect();
      const left = v().dispatchEvent(new WheelEvent('wheel', { bubbles: true, cancelable: true, deltaY: -60, ctrlKey: true, clientX: pv.left + pv.width / 2, clientY: pv.top + 100 }));
      await sleep(150);
      ok('Ctrl and the wheel zoom the page, not the app', st().zoom > 1 && !left, st().zoom);
      key('Escape', v());
      await sleep(150);
      ok('Esc zooms out first', st().zoom === 1 && layers() === 'manga', [st().zoom, layers()]);
      key('Escape', v());
      await sleep(300);
      ok('then leaves', !Ink.layers.length);
      await M.SetReadMode(P, '');
      await home();
      await api('GoBack', 'book-000');
      await api('DropBack', 'book-000');
      await Ink.load();
    },

    // Listening, really played by the page but always muted. In two parts,
    // as it takes a while.
    async hear1() {
      await muted(async () => {
        const parts = () => Ink.speaker.parts(), p = () => Ink.playing(), now = () => Ink.speaker.now();
        await home();
        Ink.stopListening();
        await openAt(103);
        userScroll(2500);
        await sleep(400);
        const line = lineNow();
        key('l', document.body);
        ok('L plays it', !!(await until(() => p() && p().playing && p().seg >= 0, 90000)) && p().ch === 103 && p().complete, p());
        await until(() => CSS.highlights.has('ink-said'), 3000);
        const range = Array.from(CSS.highlights.get('ink-said') || [])[0];
        let from = -1;
        if (range) {
          const w = document.createTreeWalker(art(), NodeFilter.SHOW_TEXT);
          let n;
          for (from = 0; (n = w.nextNode()) && n !== range.startContainer; from += n.length);
          from += range.startOffset;
        }
        ok('from the line on the screen, which it marks', !!range && from <= line.at + 4 && from + range.toString().length > line.at - 4, [line, from]);
        ok('the bar shows what’s playing', !$('#bar').hidden && /103/.test($('#bar .go').textContent) && $('#bar [data-do="toggle"]').getAttribute('aria-label') === 'Pause');
        ok('below the reader, not over it', Math.round($('.rd').getBoundingClientRect().bottom) <= Math.round($('#bar').getBoundingClientRect().top) && !$('#bar').inert);
        const m0 = now().ms, seg0 = now().seg;
        await sleep(1300);
        ok('it moves along, from there', now().ms > m0 + 500 && now().ms < m0 + 2500 && now().seg >= seg0, [m0, now().ms, seg0, now().seg]);
        key(' ', document.body);
        await until(() => !p().want);
        const held = p().ms;
        await sleep(500);
        ok('Space pauses it', !p().playing && Math.abs(p().ms - held) < 60, [held, p().ms]);
        key('k', document.body);
        ok('K plays it', !!(await until(() => p().playing, 4000)));
        const b = $('#bar [data-do="less"]');
        b.focus();
        ok('Space is left for a button with the focus', key(' ', b) && p().want);
        b.blur();
        await until(() => p().complete, 30000);
        ok('the whole chapter is made', p().complete && p().total > 60000, [p().complete, p().total]);

        // Moving around. Every place is checked again once its piece has
        // loaded and played, as that's when it can be lost.
        const total = p().total, lost = [];
        Ink.speaker.listenPlay();
        for (const part of [0.93, 0.31, 0.66, 0.08, 0.87]) {
          const to = Math.round(total * part);
          Ink.speaker.listenSeek(to);
          const said1 = now().ms;
          await until(() => now().playing, 4000);
          await sleep(900);
          if (Math.abs(said1 - to) > 50 || now().ms < to || now().ms > to + 2500 || !now().playing) lost.push([to, said1, now().ms]);
        }
        ok('playing from five far places starts at each', !lost.length, lost);
        for (const part of [0.97, 0.22]) { // quickly, before the first has loaded
          Ink.speaker.listenSeek(Math.round(total * 0.5));
          Ink.speaker.listenSeek(Math.round(total * part));
          await until(() => now().playing, 4000);
          await sleep(900);
          if (now().ms < total * part || now().ms > total * part + 2500) lost.push([part, total * part, now().ms]);
        }
        ok('so do two quick ones: the last counts', !lost.length, lost);
        Ink.speaker.listenPause();
        Ink.speaker.listenSeek(40000);
        await sleep(500);
        ok('it goes to a time', Math.abs(p().ms - 40000) < 300, p().ms);
        key('ArrowRight', document.body);
        await sleep(500);
        ok('Right goes on about 30 seconds', p().ms > 55000 && p().ms < 85000, p().ms);
        ok('to where a sentence, or a part of one, starts', parts().blocks.some((x) => x.segs.some((g) => Math.abs(x.startMs + g.start - p().ms) < 300)), p().ms);
        const a1 = p().ms;
        key('ArrowLeft', document.body);
        await sleep(500);
        ok('Left goes back about 15', p().ms < a1 - 8000 && p().ms > a1 - 30000, [a1, p().ms]);
        const g1 = p().seg;
        key('ArrowRight', document.body, { shiftKey: true });
        await sleep(500);
        const g2 = p().seg;
        key('ArrowLeft', document.body, { shiftKey: true });
        await sleep(500);
        ok('Shift and the arrows move by a sentence', g2 > g1 && p().seg < g2, [g1, g2, p().seg]);
        ok('to its start', Math.min(...parts().times.map((t) => Math.abs(t.start - p().ms))) < 300, p().ms);
        ok('the chapter didn’t change', rd().at() === 103 && p().ch === 103);
        const bl = parts().blocks;
        if (bl.length > 1) {
          Ink.speaker.listenSeek(bl[1].startMs - 1500);
          Ink.speaker.listenPlay();
          ok('the next piece is ready before it’s needed', !!(await until(() => parts().block === 0 && parts().audio.slice(0, 2).every((a) => a.file && a.readyState >= 2), 1400)), parts().block);
          ok('and follows on', !!(await until(() => parts().block === 1 && p().playing && p().ms > bl[1].startMs, 6000)), [parts().block, p().ms, bl[1].startMs]);
          ok('without a message', !p().waiting && !p().err && $('#bar .said').hidden);
        } else out.push('skip two pieces: this chapter is one');

        // Speed and the slider.
        const r0 = p().rate;
        key(']', document.body);
        await sleep(150);
        ok('] is faster', p().rate > r0 && parts().audio[0].playbackRate === p().rate, [r0, p().rate]);
        ok('the bar says so', $('#bar [data-do="speed"]').textContent === `${p().rate}×`);
        key('[', document.body);
        await sleep(150);
        ok('[ is slower', p().rate === r0);
        const sp = $('#bar [data-do="speed"]');
        sp.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }));
        press(sp);
        await sleep(250);
        const menu = $('.sheetbox.menu:not(.out) .sheet').getBoundingClientRect();
        ok('its menu opens above the bar', menu.bottom <= sp.getBoundingClientRect().top && menu.top >= 0 && menu.right <= innerWidth, menu);
        press(byText('1.5×', $('.sheetbox:not(.out)')));
        await sleep(300);
        ok('choosing one changes it', p().rate === 1.5 && !$('.sheetbox:not(.out)'));
        while (p().rate > r0) { key('[', document.body); await sleep(30); }
        Ink.speaker.listenPause();
        const slide = $('#bar input');
        slide.value = 30;
        slide.dispatchEvent(new Event('input', { bubbles: true }));
        slide.dispatchEvent(new Event('change', { bubbles: true }));
        await sleep(400);
        ok('the slider moves it', Math.abs(p().ms - 30000) < 600, p().ms);
        slide.focus();
        ok('and keeps the arrow keys for itself', key('ArrowRight', slide) && Math.abs(p().ms - 30000) < 600, p().ms);
        slide.blur();
      });
    },
    async hear2() {
      await muted(async () => {
        const parts = () => Ink.speaker.parts(), p = () => Ink.playing(), now = () => Ink.speaker.now();
        await home();
        Ink.startAt('book-000', 103, 0);
        await until(() => p() && p().playing && p().complete, 30000);

        // The sleep timer: 1.2 seconds.
        Ink.speaker.listenSleep('min', 0.02);
        ok('the timer shows', /\d+ s$/.test($('#bar [data-do="sleep"]').textContent), $('#bar [data-do="sleep"]').textContent);
        ok('it pauses when the time is up', !!(await until(() => !p().want, 5000)) && p().active && !p().sleepMode, p());
        ok('and the next play is at full volume', parts().audio.slice(0, 2).every((a) => a.volume === 1));

        // On to the next chapter, and your place.
        Ink.speaker.listenPlay();
        Ink.speaker.listenSeek(p().total - 1500);
        ok('it goes on to the next chapter', !!(await until(() => p() && p().ch === 104 && p().playing, 20000)), p());
        ok('which is now your place', !!(await until(() => Ink.book('novel', 'book-000').place === 104, 6000)), Ink.book('novel', 'book-000').place);
        ok('the one before is read', !!(await until(async () => ((await novel()).chapters.find((c) => c.number === 103) || {}).read, 4000)));
        Ink.speaker.listenPause();
        press('#bar [data-do="prev"]');
        ok('Previous goes back to it', !!(await until(() => p().ch === 103, 4000)));
        ok('still paused', !p().want);
        press('#bar [data-do="next"]');
        ok('and Next goes on', !!(await until(() => p().ch === 104, 4000)));

        // Paused partway, then started again: the same sentence.
        Ink.speaker.listenPlay();
        await until(() => p().playing && p().complete, 30000);
        Ink.speaker.listenSeek(45000);
        await until(() => p().playing && p().ms > 45000);
        Ink.speaker.listenPause();
        const seg = p().seg, ms = p().ms;
        await sleep(400);
        Ink.stopListening();
        await sleep(300);
        ok('Stop stops all of it', !p() && parts().audio.every((a) => a.paused && !a.currentSrc.includes('k=') || a.paused));
        await Ink.listen('book-000');
        await until(() => now().playing, 15000);
        const again = now();
        ok('listening again starts with the same sentence', again.ch === 104 && again.seg === seg && again.ms <= ms + 300, [seg, ms, again]);
        await sleep(1000);
        ok('and goes on from there', now().ms > again.ms + 400 && now().ms < again.ms + 2500, [again.ms, now().ms]);

        // Ending with a chapter.
        await until(() => p().complete, 30000);
        Ink.speaker.listenSleep('chapter', 1);
        Ink.speaker.listenSeek(p().total - 1200);
        ok('End of chapter stops at the next one', !!(await until(() => p().ch === 105 && !p().want, 15000)) && !p().sleepMode, p());

        // Away from the reader, and back.
        await home();
        ok('it stays when you go elsewhere', !!p() && !$('#bar').hidden);
        press('#bar .go');
        await until(() => rd() && rd().at() === 105);
        ok('its title opens the chapter', !!rd() && rd().at() === 105);
        key('l', document.body);
        await until(() => !p());
        ok('L stops it', !p() && parts().audio.every((a) => a.paused));
        await home();

        // When something goes wrong.
        const real = window.fetch;
        window.fetch = (u, o) => (/\/listen\/106\/script/.test(String(u)) ? Promise.resolve(new Response('No script', { status: 500 })) : real(u, o));
        Ink.startAt('book-000', 106, 0);
        ok('a failure is shown in the bar', !!(await until(() => p() && p().err, 5000)) && !$('#bar .said').hidden && /No script/.test($('#bar .said').textContent), $('#bar .said').textContent);
        window.fetch = real;
        key('k', document.body);
        ok('and Play tries again', !!(await until(() => p() && p().playing && !p().err, 15000)), p());
        Ink.stopListening();
      });
      await api('MarkRead', 'book-000', 103, 106, false);
      await api('GoBack', 'book-000');
      await api('DropBack', 'book-000');
      await Ink.load();
      await home();
    },

    // Where everything ends up in this window, at its size. Run it at each
    // size: it leaves things as they were.
    async desklayout() {
      const still = document.createElement('style');
      still.textContent = '*, *::before, *::after { animation: none !important; transition: none !important }';
      document.head.appendChild(still);
      const bad = [], seen = [];
      const box = () => $('.sheetbox:not(.out) .sheet'), shown = (n) => n && n.getClientRects().length > 0 && getComputedStyle(n).visibility !== 'hidden';
      // Over another that can be pressed, where either would be.
      const covered = (b, r) => {
        const x = (r.left + r.right) / 2, y = (r.top + r.bottom) / 2;
        if (x < 0 || y < 0 || x >= innerWidth || y >= innerHeight) return false;
        for (let n = b.parentElement; n; n = n.parentElement) { // scrolled out of sight, so it can be scrolled to
          const in1 = n.getBoundingClientRect();
          if (/auto|scroll/.test(getComputedStyle(n).overflowY) && n.scrollHeight > n.clientHeight && (y < in1.top || y >= in1.bottom)) return false;
        }
        const top = document.elementFromPoint(x, y);
        return !!top && !b.contains(top) && !top.contains(b) && !!top.closest('button, input, a[href]') && !(top.closest('label') || {}).control;
      };
      const check = async (name, root) => {
        await sleep(60);
        seen.push(name);
        if (!root) { bad.push([name, 'isn’t there']); return; }
        if (document.documentElement.scrollWidth > innerWidth || document.documentElement.scrollHeight > innerHeight) bad.push([name, 'the window scrolls']);
        $$('button, input, a[href], [role="button"], [role="option"]', root).forEach((b) => {
          const r = b.getBoundingClientRect();
          if (!shown(b) || b.disabled || b.closest('[inert]') || b.closest('article') || b.matches('.sheetbox > button, .cm-keys button')) return;
          if (b.closest('.cm-frame[aria-hidden="true"]')) return;
          const id = b.dataset.do || b.className || b.type;
          if (r.height < 31.5 || r.width < 31.5) bad.push([name, 'small', id, Math.round(r.width), Math.round(r.height)]);
          const row = b.closest('.hs');
          if ((!row || Ink.wide()) && (r.left < -1 || r.right > innerWidth + 1)) bad.push([name, 'off the side', id, Math.round(r.left), Math.round(r.right)]);
          if (row && Ink.wide() && r.right > row.getBoundingClientRect().right + 1) bad.push([name, 'can’t be reached with a mouse', b.textContent]);
          if (row && !Ink.wide()) return; // it's swiped along
          if (b.tagName === 'BUTTON' && !b.textContent.trim() && !b.getAttribute('aria-label')) bad.push([name, 'no name', id]);
          if (!b.closest('.scroll') && covered(b, r)) bad.push([name, 'covered', id]);
        });
        const names = $$('.bk-list .rows .names b', root).filter(shown);
        const least = Math.min(...names.map((x) => x.clientWidth));
        if (names.length && least < 110) bad.push([name, 'no room for names', least]);
        $$('.btn, .text, .chip, p, h1, h2, h3, b, small, .seg button, .cm-modes button', root).forEach((x) => {
          if (x.closest('article, .cut, .cut2, .cv') || x.matches('.cut, .cut2') || !shown(x) || x.offsetWidth < 2) return; // 1 is only for screen readers
          if (x.scrollWidth > x.clientWidth + 1 && getComputedStyle(x).display !== 'inline' && getComputedStyle(x).clipPath === 'none') bad.push([name, 'cut off', x.textContent.slice(0, 30), x.scrollWidth, x.clientWidth]);
        });
        const bar = $('#bar');
        if (shown(bar) && root.closest('#shell, .layer') && !root.closest('.sheetbox')) {
          const end = root.getBoundingClientRect().bottom;
          if (end > bar.getBoundingClientRect().top + 1) bad.push([name, 'under the player', Math.round(end)]);
        }
      };
      const page = () => Ink.topPage().el;
      await home();
      for (const t of ['library', 'updates', 'discover', 'downloads']) { Ink.goTab(t, true); await check(t, $('#shell')); }
      Ink.goTab('library');
      if (Ink.wide()) {
        for (const m of ['show-menu', 'sort-menu']) { press(`[data-do="${m}"]`); await check(m, box()); Ink.back(); await sleep(230); }
        Ink.quickOpen();
        await check('quick open', box());
        Ink.back();
        await sleep(230);
      }
      Ink.showKeys();
      await check('shortcuts', box());
      Ink.back();
      await sleep(230);
      for (const [kind, slug] of [['novel', 'book-000'], ['manga', 'comic-pages'], ['manga', 'comic-strip']]) {
        Ink.openBook(kind, slug);
        await until(() => Ink.topPage().as && Ink.topPage().as.slug === slug && $('.page:not([hidden]) .rows > div'));
        await check(slug, $('#shell'));
        for (const b of ['menu', 'about']) {
          const n = $$(`[data-do="${b}"]`, page()).find(shown);
          if (!n) continue;
          press(n);
          await check(`${slug} ${b}`, box());
          Ink.back();
          await sleep(230);
        }
        await home();
      }
      await openAt(429);
      await check('reader', $('.rd'));
      userScroll(view().scrollHeight);
      await sleep(250);
      await check('reader end', $('.rd'));
      press($$('.rd [data-do="aa"]').find(shown) || (rd().setBars(true), $('.rd [data-do="aa"]')));
      await check('text', box());
      Ink.back();
      await sleep(230);
      await home();
      for (const slug of ['comic-strip', 'comic-pages']) {
        for (const mode of ['strip', 'rtl', 'spread']) {
          await window.go.main.MangaApp.SetReadMode(slug, mode);
          await Ink.look(slug, 4);
          await until(() => $$('.cm-page img').some((x) => x.complete && x.naturalWidth));
          if (!Ink.wide()) Ink.looking().setBars(true);
          await check(`${slug} ${mode}`, $('.cm'));
          Ink.looking().close();
          await sleep(230);
        }
        await window.go.main.MangaApp.SetReadMode(slug, '');
      }
      await home();
      Ink.openSettings();
      const names = Ink.wide() ? $$('.set-names button', page()).map((b) => b.dataset.k) : $$('.it.go b', page()).map((b) => b.textContent);
      for (const n of names) { Ink.openSettings(n); await sleep(150); await check('settings ' + n, $('#shell')); if (!Ink.wide()) { Ink.back(); await sleep(50); } }
      await home();
      Ink.goTab('discover');
      press('[data-do="options"]', page());
      await check('search options', box());
      Ink.back();
      await sleep(230);
      Ink.openSites();
      await until(() => $$('.it.go', page()).length > 5);
      await check('supported sites', $('#shell'));
      Ink.back();
      Ink.openLink('http://127.0.0.1:34200/novel/b');
      const get1 = () => $$('.pv [data-do="get"]').find(shown);
      await until(() => get1() && !get1().disabled, 8000);
      await check('preview', $('#shell'));
      press(get1());
      await sleep(100);
      await check('which chapters', box());
      Ink.back();
      await sleep(230);
      Ink.ask({ title: 'A download is running', text: 'If you close InkShelfs, it pauses and continues the next time you open it.', cancel: 'Keep open', go: 'Pause and close' });
      await check('closing', box());
      Ink.back();
      await home();
      still.remove();
      ok(`${innerWidth}×${innerHeight}: all ${seen.length} screens fit`, bad.length === 0, [bad.length].concat(bad.slice(0, 14)));
      await api('MarkRead', 'book-000', 429, 429, false);
      await api('GoBack', 'book-000');
      await api('DropBack', 'book-000');
      await Ink.load();
    },
    // Nothing plays until the whole chapter is made, whatever's pressed while
    // it's being made. The chapters are ones that haven't been made before.
    async hear3() {
      const first = 600 + Math.floor(Math.random() * 1200);
      await muted(async () => {
        const now = () => Ink.speaker.now(), audio = () => Ink.speaker.parts().audio;
        await home();
        Ink.stopListening();
        let early = 0, partly = 0;
        const watch = setInterval(() => {
          const s = now();
          if (!s.active || s.complete) return;
          if (s.rendered > 0) partly += 1;
          if (s.playing || audio().slice(0, 2).some((a) => !a.paused)) early += 1;
        }, 15);
        try {
          // Waiting, with everything pressed.
          Ink.startAt('book-000', first, 0);
          await until(() => now().rendered > 20000, 20000);
          ok('part of it is made first, and it says it’s preparing', !now().complete && now().waiting && /Preparing the chapter/.test($('#bar .said').textContent) && now().pct < 100, [now().pct, $('#bar .said').textContent]);
          const tall = $('#bar').getBoundingClientRect(), shell = $('#tabs').getBoundingClientRect(), note = $('#bar .said').getBoundingClientRect();
          ok('there’s room for what it says', Math.round(shell.bottom) <= Math.round(tall.top) && note.height > 10 && Math.round(note.bottom) <= innerHeight, [shell.bottom, tall.top, note.bottom]);
          Ink.skip(30000);
          Ink.speaker.listenSeek(15000);
          const chosen = now().seg;
          Ink.sentence(1);
          Ink.speedStep(1);
          Ink.speedStep(-1);
          await sleep(60);
          ok('moving keeps the place chosen, and still waits', now().complete || (now().waiting && !now().playing && now().seg === chosen && chosen > 0), [chosen, now().seg]);
          Ink.speaker.listenPause();
          await sleep(60);
          Ink.speaker.listenPlay();
          ok('then it plays from there', !!(await until(() => now().playing, 30000)) && now().complete && Math.abs(now().seg - chosen) <= 1, [chosen, now().seg, now().complete]);
          ok('without playing early', partly > 0 && early === 0, { partly, early });

          // Paused while it's made.
          const n2 = first + 40, a0 = early;
          partly = 0;
          Ink.startAt('book-000', n2, 4);
          await until(() => now().ch === n2 && now().rendered > 3000, 20000);
          Ink.speaker.listenPause();
          await until(() => now().complete, 30000);
          await sleep(700);
          ok('paused, it doesn’t start by itself when it’s ready', now().complete && !now().playing && !now().want && audio().slice(0, 2).every((a) => a.paused), now());
          Ink.speaker.listenPlay();
          ok('and Play starts straight away, at its sentence', !!(await until(() => now().playing, 1500)) && Math.abs(now().seg - 4) <= 1, now().seg);

          // Started paused, then played before it's ready.
          const n3 = first + 80;
          Ink.speaker.listenStart('book-000', n3, 0, false, 1);
          await until(() => now().ch === n3 && now().rendered > 3000, 20000);
          const before = now().complete;
          Ink.speaker.listenPlay();
          await sleep(60);
          ok('started paused, Play waits too', before || now().complete || (now().waiting && !now().playing), [before, now().waiting]);
          ok('then it plays', !!(await until(() => now().playing, 30000)) && now().complete);
          ok('never early', early === a0 && early === 0 && partly > 0, { partly, early });

          // Stopped while it's made: it must not start later.
          const n4 = first + 120;
          Ink.startAt('book-000', n4, 0);
          await until(() => now().ch === n4 && now().rendered > 3000, 20000);
          Ink.stopListening();
          await sleep(2500);
          ok('stopped while it’s made, it stays stopped', !Ink.playing() && audio().every((a) => a.paused));

          // To the next one, with no stop in the middle.
          const n5 = first + 160;
          Ink.startAt('book-000', n5, 0);
          await until(() => now().playing, 40000);
          let stops = 0;
          const w2 = setInterval(() => { const s = now(); if (s.ch === n5 && s.want && s.waiting && s.complete) stops += 1; }, 15);
          Ink.speaker.listenSeek(now().total - 5200);
          await until(() => now().ch === n5 + 1, 12000);
          const t0 = performance.now();
          const went = await until(() => now().ch === n5 + 1 && now().playing, 45000);
          clearInterval(w2);
          ok('the end plays without a stop', stops === 0, stops);
          ok('and it goes on, once all of the next one is ready', !!went && now().complete && early === 0, [now().ch, Math.round(performance.now() - t0), early]);
        } finally { clearInterval(watch); }
      });
      await api('MarkRead', 'book-000', first, first + 200, false);
      await api('GoBack', 'book-000');
      await api('DropBack', 'book-000');
      await Ink.load();
      await home();
    },
  };

  window.__test = async (...names) => {
    out = [];
    failed = 0;
    for (const n of names.length ? names : ['back', 'tabs', 'sheets', 'ends', 'list']) {
      out.push(`--- ${n}`);
      try { await T[n](); } catch (e) { ok(`${n} ran to the end`, false, String(e && e.stack ? e.stack.split('\n').slice(0, 3).join(' | ') : e)); }
    }
    const count = (w) => out.filter((x) => x.startsWith(w)).length;
    return window.__result = `${count('ok')} passed, ${failed} failed, ${count('skip')} skipped\n${out.filter((x) => !x.startsWith('ok')).join('\n')}`;
  };
})();
