// A book's page, for novels and manga: what to do next, then every chapter
// in one list.
(function () {
  'use strict';
  const { $, $$, el, esc, set, attr, icon, taps, data, say, oops, api, manga, num, many, ago, size } = Ink;

  const FILTERS = {
    All: () => true,
    Unread: (c) => !c.read,
    Saved: (c) => c.state === 'ok',
    'Not saved': (c) => c.state !== 'ok' && c.state !== 'failed' && c.state !== 'locked' && c.state !== 'gone',
    Failed: (c) => c.state === 'failed',
    New: (c) => c.new,
    Edited: (c) => !!c.revised,
    Paid: (c) => c.state === 'locked',
  };
  const missing = (c) => c.state !== 'ok' && c.state !== 'locked' && c.state !== 'gone';
  const nameOf = (c) => {
    const t = String(c.title || '').trim();
    return !t || t === String(c.number) ? `Chapter ${num(c.number)}` : new RegExp(`(^|\\D)${c.number}(\\D|$)`).test(t) ? t : `${c.number}. ${t}`;
  };
  // What a row says under the chapter's name, and its colour.
  function stateOf(c, opening, pages) {
    const more = (c.original ? ' · Original' : '') + (c.revised ? ' · Edited' : '') + (c.read ? ' · Read' : '');
    if (opening || pages) return ['Downloading' + (pages && pages[1] ? ` · page ${num(pages[0])} of ${num(pages[1])}` : '') + more, 't-ok'];
    if (c.state === 'ok') return [(c.removed ? 'Removed from site · kept' : 'Saved') + (c.pages ? ` · ${many(c.pages, 'page')} · ${size(c.bytes)}` : '') + more, ''];
    if (c.state === 'failed') return [c.waiting ? 'Waiting · failed before' : `Failed${c.error ? ' · ' + Ink.plain(c.error).short : ''}`, 't-bad'];
    if (c.state === 'locked') return ['Paid on site' + more, ''];
    if (c.state === 'gone') return ['Not on the site', ''];
    return [(c.waiting ? 'Waiting' : 'Not saved') + more, ''];
  }
  const openingIds = (b) => Ink.jobsOf(b).filter((j) => j.kind === 'open' && j.state === 'running').map((j) => j.args && (b.kind === 'manga' ? j.args.key : j.args.id));
  const pagesOf = (b, c) => (b.kind === 'manga' ? data.pages.get(`${Ink.idOf(b)}/${c.key}`) : null);

  // The chapter list, on a book's page and in the reader's Contents.
  Ink.chapterList = (scroller, box, o) => { // o: open(c), more(c)?, book(), watch?, above?
    let shown = [], opening = [], picked = null;
    const list = Ink.longList(scroller, box, {
      watch: o.watch, above: o.above,
      make() {
        const r = el(`<div role="listitem"><button type="button" class="row" data-do="open"><span class="pick">${icon('check')}</span><span class="names"><b class="cut"></b><small class="cut"></small></span><span class="tag"></span></button>${o.more ? `<button type="button" class="ib" data-do="more">${icon('more', 's b')}</button>` : ''}</div>`);
        r.parts = { open: $('.row', r), name: $('b', r), sub: $('small', r), tag: $('.tag', r), more: $('.ib', r) };
        return r;
      },
      fill(r, i) {
        const c = shown[i], p = r.parts;
        if (!c) return;
        const here = c.number === o.book().place, name = nameOf(c), [sub, tone] = stateOf(c, opening.includes(c.id), pagesOf(o.book(), c));
        r.number = c.number;
        const cls = (here ? 'here' : '') + (c.read ? ' read' : '') + (picked && picked.has(c.number) ? ' picked' : '');
        if (r.className !== cls) r.className = cls;
        set(p.name, name);
        set(p.sub, sub);
        if (p.sub.className !== 'cut ' + tone) p.sub.className = 'cut ' + tone;
        set(p.tag, here ? 'You’re here' : c.new ? 'New' : '');
        attr(p.open, 'aria-label', `${name}, ${sub}${here ? ', you’re here' : ''}${c.new ? ', new' : ''}`);
        attr(p.open, 'aria-pressed', picked ? picked.has(c.number) : null);
        if (p.more) attr(p.more, 'aria-label', `More for ${name}`);
      },
    });
    const chapter = (b) => o.book().chapters[o.book().index.get(b.closest('[role="listitem"]').number)];
    taps(box, {
      open: (b) => { const c = chapter(b); if (c) o.open(c); },
      more: (b) => { const c = chapter(b); if (c) o.more(c); },
    });
    if (o.more) {
      box.addEventListener('contextmenu', (e) => {
        const r = e.target.closest('[role="listitem"]');
        if (!r) return;
        e.preventDefault();
        const c = chapter(r);
        if (c) o.more(c);
      });
    }
    return {
      show(chapters) { shown = chapters; opening = openingIds(o.book()); list.show(chapters.length); },
      refresh() { opening = openingIds(o.book()); list.refresh(); },
      pick(set) { picked = set; box.classList.toggle('picking', !!set); list.refresh(); },
      index: (n) => shown.findIndex((c) => c.number === n),
      // The chapter, or the nearest one shown (in either order).
      go(n) {
        let i = shown.findIndex((c) => c.number === n);
        if (i < 0) shown.forEach((c, j) => { if (i < 0 || Math.abs(c.number - n) < Math.abs(shown[i].number - n)) i = j; });
        if (i >= 0) list.go(i);
      },
      sees(n) { const i = shown.findIndex((c) => c.number === n); return i < 0 || list.sees(i); },
      size: () => shown.length,
      at: (i) => shown[i],
      first: () => list.first(),
      goAt: (i) => list.go(i),
    };
  };

  function bookPage(kind, slug, opts) {
    const comic = kind === 'manga', id = Ink.idOf({ kind, slug });
    const keys = (l) => l.map((c) => c.key);
    const open = (c) => (comic ? Ink.look(slug, c.key) : Ink.read(slug, c.number));
    const call = (name, ...args) => (comic ? manga : api)(name, slug, ...args);
    const root = el(`<section class="page bk" aria-label="Book">
      <div class="bk-side"><div class="tint" data-at="top">
        <div class="bk-bar"><button type="button" class="ib" aria-label="Back" data-do="back">${icon('back')}<span class="only-wide" aria-hidden="true">Back</span></button><span class="grow"></span>
          <button type="button" class="ib" aria-label="Go to chapter" data-do="goto">${icon('search')}</button>
          <button type="button" class="ib" aria-label="More for this book" data-do="menu">${icon('more', 'b')}</button></div>
        <div class="bk-info"><span data-at="cover"></span><div><h1 class="cut2" data-at="title"></h1><p class="cut muted small" data-at="site"></p><p class="cut muted small" data-at="read"></p>
          <button type="button" class="text only-wide" data-do="about">About this book</button></div></div>
        <div class="bk-desc"><p class="bk-about" data-at="about"></p><button type="button" class="text quiet" data-do="about">More about this book</button></div>
        <div class="bk-do"><button type="button" class="btn main" data-do="main" data-at="main"></button>
          <button type="button" class="ib fill" aria-label="${comic ? 'Download next 10' : 'Listen'}" data-do="${comic ? 'ten' : 'listen'}" data-at="listen">${icon(comic ? 'down' : 'phones')}<span class="only-wide" aria-hidden="true" data-at="listenText">Listen</span></button>
          <button type="button" class="ib fill only-wide" aria-label="More for this book" data-do="menu">${icon('more', 'b')}</button></div></div>
        <div class="line bk-line" data-at="lineBox"><div class="bk-say"><p data-at="line" aria-live="polite"></p><small class="muted" data-at="checked" hidden></small></div>
          <div class="bk-acts"><button type="button" class="text" data-do="line" data-at="lineDo"></button><button type="button" class="text quiet" data-do="check" data-at="checkDo" hidden>Check for new</button></div></div>
        <div class="backline" data-at="back" hidden><button type="button" class="text" data-do="go-back"></button><button type="button" class="ib" aria-label="Stay here and close this" data-do="drop-back">${icon('x')}</button></div></div>
      <div class="bk-main" data-at="chapters"><div class="bk-find" data-at="find">
          <label class="bk-q">${icon('search', 's')}<input type="search" data-at="q" placeholder="Search chapters" aria-label="Search chapters by number or title" enterkeyhint="search" autocomplete="off" spellcheck="false"></label>
          <button type="button" class="bk-pages" data-do="pages" data-at="pages" aria-haspopup="dialog" hidden><span></span>${icon('down2')}</button><i class="bk-break"></i>
          <button type="button" class="text quiet" data-do="here" data-at="here2">You’re here</button>
          <div class="hs" role="group" aria-label="Show chapters" data-at="filters"></div>
          <p class="bk-none" data-at="none" hidden></p></div>
        <div class="bk-list"><div class="scroll" data-at="scroll"><div class="rows" role="list" aria-label="Chapters" data-at="rows"></div></div></div></div></section>`);
    const at = {};
    $$('[data-at]', root).forEach((n) => { at[n.dataset.at] = n; });

    const known = Ink.book(kind, slug);
    let b = data.details.get(id) || null; // with chapters
    const info = () => b || Ink.book(kind, slug) || known || { kind, slug, title: '', chapters: [] };
    let filter = opts.filter || 'All', newest = false, placed = false, jump = opts.at || 0, q = '';
    let picked = null, lineRun = null, coverEl = null, drawn = null;

    // On a phone the whole page scrolls, list and all; on a wide screen the
    // list scrolls beside the book's details.
    // (wide: the list has its own scroller, as on desktop and a phone on its side)
    const wide = () => getComputedStyle(at.scroll).overflowY !== 'visible';
    const scroller = () => (wide() ? at.scroll : root);
    const list = Ink.chapterList(scroller, at.rows, {
      book: () => b || { kind, place: 0, chapters: [], index: new Map(), slug },
      open: (c) => { if (picked) toggle(c); else open(c); },
      more: (c) => chapterMenu(c),
      watch: [root, at.scroll],
      above: () => (wide() ? 0 : at.find.offsetHeight), // the search bar stays at the top
    });
    const hereBtn = () => { at.here2.disabled = !b || !b.place || list.index(b.place) < 0; };
    // The search bar gets a soft shadow once it's pinned over the list.
    root.addEventListener('scroll', () => { at.find.classList.toggle('stuck', !wide() && root.scrollTop >= at.chapters.offsetTop - 1); }, { passive: true });

    // ---- the top
    function paintTop() {
      const x = info(), chapters = b ? b.chapters : [];
      if (!x.title) return;
      if (!coverEl) { coverEl = Ink.cover(x, 'sm'); at.cover.replaceWith(coverEl); } else Ink.paintCover(coverEl, x);
      Ink.tint(at.top, x);
      attr(root, 'aria-label', x.title);
      set(at.title, x.title);
      const about = (b && b.about) || x.about || '';
      set(at.about, about || 'No description on the site.'); // known from the library list too
      at.about.classList.toggle('muted', !about);
      set(at.site, [x.author, x.site, x.status].filter(Boolean).join(' · '));
      set(at.read, `${num(x.read)} of ${num(x.total)} read · ${num(x.saved)} saved`);
      const js = Ink.jobsOf(x), doing = js.some((j) => j.kind !== 'check');
      const none = !x.saved && !doing && !x.waiting;
      set(at.main, none ? (comic && next10().length ? `Download next ${num(next10().length)}` : 'Download chapters') : x.finished ? 'Read again'
        : x.place ? `Continue · Ch. ${num(x.place)}${comic && x.page > 1 ? `, page ${num(x.page)}` : ''}` : 'Start reading');
      at.listen.hidden = comic ? none || !next10().length : !x.saved || !Ink.canListen();
      if (comic && b) { attr(at.listen, 'aria-label', `Download next ${num(next10().length)}`); set(at.listenText, `Next ${num(next10().length)}`); }

      // One line says the most useful thing, with one action.
      const job = (state, f) => js.find((j) => j.state === state && (!f || f(j)));
      const newOnes = chapters.filter((c) => c.new && missing(c) && !c.waiting);
      const checkedAt = Math.max(x.checked || 0, data.justChecked.get(id) || 0);
      let text = checkedAt ? `Checked ${ago(checkedAt)}` : 'Not checked yet', label = 'Check for new', tone = '', off = false;
      lineRun = () => Ink.check(x);
      const view = () => Ink.goTab('downloads', true);
      let j;
      if (Date.now() - (data.justChecked.get(id) || 0) < 60000 && !x.fresh) text = 'Up to date · checked just now';
      if (x.more) { text = 'More chapters are available'; label = 'Download'; tone = 't-ink'; lineRun = downloadSheet; }
      if (newOnes.length && !x.keepUp) { text = many(newOnes.length, 'new chapter'); label = 'Download'; tone = 't-ink'; lineRun = () => get(newOnes); }
      if ((j = job('waiting', (w) => w.kind !== 'check'))) { text = Ink.WHY[j.why] || 'Download waiting'; label = 'View'; tone = ''; lineRun = view; }
      if ((j = job('paused'))) { const jid = j.id; text = 'Download paused'; label = 'Resume'; tone = ''; lineRun = () => Ink.job('resume', jid); }
      if ((j = job('running', (r) => r.kind !== 'check'))) {
        const jid = j.id;
        text = { edits: 'Checking for edits', open: 'Downloading a chapter' }[j.kind] || 'Downloading';
        if (j.total) text += ` ${num(j.done || 0)} of ${num(j.total)}`;
        label = 'Pause'; tone = 't-ok'; lineRun = () => Ink.job('pause', jid);
        if (j.why === 'stalled') { text = Ink.WHY.stalled; tone = 't-warn'; } // nothing has come back for a while
      }
      if ((j = job('problem'))) { const jid = j.id; text = j.error ? Ink.plain(j.error).title : 'The download stopped'; label = 'Try again'; tone = 't-bad'; lineRun = () => Ink.job('resume', jid); }
      if ((j = job('needs'))) { const url = j.checkUrl; text = `${x.site || 'The site'} needs you`; label = 'Verify'; tone = 't-warn'; lineRun = () => Ink.verify(url); }
      if (js.some((c) => c.kind === 'check' && (c.state === 'running' || c.state === 'waiting')) && !job('needs')) { text = 'Reading the chapter list'; label = 'Checking…'; tone = ''; off = true; }
      // Notes about the chapters, and problems, use the same line (so nothing
      // appears above the list and pushes it down) when nothing more
      // pressing is going on.
      const busy = js.length > 0, problem = data.problems.get(id), notes = b ? notesOf() : [];
      if (problem && !job('needs')) { text = Ink.plain(problem).title; label = 'Try again'; tone = 't-bad'; off = false; lineRun = () => Ink.check(info()); }
      else if (notes.length && !busy && !(newOnes.length && !x.keepUp) && !x.more) {
        const one = notes.length === 1 ? notes[0] : { label: `${notes.length} notes about these chapters`, act: 'See', tone: notes[0].tone, run: notesSheet };
        text = one.label; tone = one.tone || ''; label = one.act || 'See'; lineRun = one.act ? one.run : notesSheet;
      }
      set(at.line, text);
      at.line.className = tone;
      Ink.act(at.lineDo, label);
      at.lineDo.disabled = off;
      // Check for new is always there: beside a note or a download, it's a
      // button of its own, with when it last looked under the note.
      const own = label !== 'Check for new' && !off;
      at.checkDo.hidden = !own;
      at.checked.hidden = !own;
      set(at.checked, own ? (checkedAt ? `Checked ${ago(checkedAt)}` : 'Not checked yet') : '');
      at.back.hidden = !x.back;
      set($('.text', at.back), x.back ? `Back to Ch. ${num(x.back)}` : '');
    }
    function notesOf() {
      const ch = b.chapters, n = (f) => ch.filter(f), out = [];
      const failed = n((c) => c.state === 'failed' && !c.waiting);
      let last = 0;
      ch.forEach((c) => { if (c.state === 'ok') last = c.number; });
      const gaps = n((c) => !c.state || c.state === 'pending').filter((c) => !c.waiting && c.number < last);
      const original = n((c) => c.original), paid = n((c) => c.state === 'locked'), kept = n((c) => c.removed);
      if (failed.length) out.push({ label: `${many(failed.length, 'chapter')} failed`, hint: failed[0].error, act: 'Retry', tone: 't-bad', run: () => call(comic ? 'RetryFailed' : 'RetryMissing').catch(oops) });
      if (gaps.length && !hidden().includes(id)) out.push({ label: `${many(gaps.length, 'chapter')} missing between saved ones`, hint: 'Not saved', act: 'Download', run: () => get(gaps), gaps: true });
      if (original.length) out.push({ label: `${many(original.length, 'chapter')} not in English yet`, hint: 'Translated a few at a time', act: 'Translate first', run: () => api('TranslateNovel', slug).then(() => say('This book is next'), oops) });
      if (paid.length) out.push({ label: `${many(paid.length, 'chapter')} paid on the site`, hint: 'Not downloaded' });
      if (kept.length) out.push({ label: `${many(kept.length, 'chapter')} removed from the site`, hint: 'Your copies are kept' });
      return out;
    }
    const hidden = () => Ink.store.get('ink-hide-gaps', []);
    function notesSheet() {
      const notes = notesOf();
      Ink.sheet({
        title: 'About these chapters', cancel: 'Close',
        items: notes.map((x) => ({ two: x.label, hint: x.hint, act: x.act, run: x.run }))
          .concat(notes.some((x) => x.gaps) ? [{ menu: 'Hide the note about missing chapters', run: () => { Ink.store.set('ink-hide-gaps', hidden().concat(id)); paintTop(); } }] : []),
      });
    }

    // ---- the list
    // Search: a number finds chapters starting with it, words find titles.
    function matches(c) {
      const t = q.trim().toLowerCase();
      if (!t) return true;
      if (/^\d+$/.test(t)) return String(c.number).startsWith(t) || String(c.title).toLowerCase().includes(t);
      return String(c.title).toLowerCase().includes(t) || nameOf(c).toLowerCase().includes(t);
    }
    const shownNow = () => b.chapters.filter(FILTERS[filter]).filter(matches);
    function paintList() {
      if (!b) {
        // Room for everything before the chapters arrive, so nothing moves.
        at.rows.style.height = `calc(${info().total || 0} * var(--rowh, 64px))`;
        if (!at.filters.firstChild) at.filters.innerHTML = `<button type="button" class="chip" aria-pressed="true" disabled>All ${num(info().total || 0)}</button>`;
        return;
      }
      const counts = Object.keys(FILTERS).map((k) => [k, b.chapters.filter(FILTERS[k]).length]).filter((x) => x[1] || x[0] === filter || x[0] === 'All');
      const key = JSON.stringify([counts, filter]);
      if (key !== drawn) {
        drawn = key;
        const x = at.filters.scrollLeft;
        at.filters.innerHTML = counts.map(([k, n]) => `<button type="button" class="chip" data-do="filter" data-k="${esc(k)}" aria-pressed="${k === filter}">${esc(k)} ${num(n)}</button>`).join('');
        at.filters.scrollLeft = x;
      }
      let chapters = shownNow();
      if (newest) chapters = chapters.slice().reverse();
      list.show(chapters);
      at.none.hidden = chapters.length > 0;
      set(at.none, q.trim() ? `No chapter matches “${q.trim()}”` : 'No chapters here');
      if (!placed && !root.hidden && root.isConnected) {
        placed = true;
        // A phone opens at the top, where the book's actions are; "You're
        // here" in the search bar goes to your place. A wide screen shows it.
        if (jump || wide()) toChapter(jump || b.place);
        jump = 0;
      }
      hereBtn();
      paintPages();
    }
    // Pages of 100 chapters: the button says which one is at the top, and
    // opens the list of them.
    const PAGE = 100;
    const pageText = (p) => { const n = list.size(), a = list.at(p * PAGE), z = list.at(Math.min(n, (p + 1) * PAGE) - 1); return a && z ? `${num(a.number)}–${num(z.number)}` : ''; };
    function paintPages() {
      const n = b ? list.size() : 0;
      at.pages.hidden = n <= PAGE;
      if (n <= PAGE) return;
      const t = pageText(Math.floor(list.first() / PAGE));
      set($('span', at.pages), t);
      attr(at.pages, 'aria-label', `Chapters ${t}. Choose others`);
    }
    let pageSoon = 0;
    [root, at.scroll].forEach((s) => s.addEventListener('scroll', () => { if (!pageSoon) pageSoon = requestAnimationFrame(() => { pageSoon = 0; paintPages(); }); }, { passive: true }));
    function pagesSheet() {
      const n = list.size(), now = Math.floor(list.first() / PAGE), here = b.place ? Math.floor(list.index(b.place) / PAGE) : -1;
      Ink.sheet({
        title: 'Chapters', cancel: 'Close',
        items: Array.from({ length: Math.ceil(n / PAGE) }, (_, p) => ({
          menu: pageText(p), hint: p === here ? 'You’re here' : p === now ? 'Showing now' : '',
          run: () => { list.goAt(p * PAGE); paintPages(); },
        })),
      });
    }
    function toChapter(n) {
      if (!n) return;
      list.go(n);
      hereBtn();
    }
    // After the list changes on a phone, its start is put under the search
    // bar if you were already down in the list.
    function toListStart() {
      if (wide()) { at.scroll.scrollTop = 0; return; }
      if (root.scrollTop > at.chapters.offsetTop) root.scrollTop = at.chapters.offsetTop;
    }
    function paint() {
      b = data.details.get(id) || b;
      paintTop();
      paintList();
    }

    // ---- choosing several
    function choose(c) {
      picked = new Set([c.number]);
      paintPicked();
    }
    function toggle(c) {
      if (picked.has(c.number)) picked.delete(c.number); else picked.add(c.number);
      paintPicked();
    }
    function paintPicked() {
      list.pick(picked);
      hereBtn();
      Ink.foot(picked && {
        text: `${num(picked.size)} selected`,
        // Every chapter that's shown: the filter decides which those are.
        all: b.chapters.filter(FILTERS[filter]).every((c) => picked.has(c.number)) ? null : () => { b.chapters.filter(FILTERS[filter]).forEach((c) => picked.add(c.number)); paintPicked(); },
        acts: [['Download', () => done((l) => get(l))], ['Mark read', () => done((l) => mark(l, true))], ['Delete', () => done(deleteChapters), 'bad']],
        cancel: unpick,
      });
    }
    function done(fn) {
      const l = b.chapters.filter((c) => picked.has(c.number));
      unpick();
      if (l.length) fn(l);
    }
    function unpick() {
      picked = null;
      paintPicked();
    }
    const runs = (chapters) => Ink.runs(slug, chapters);
    async function get(chapters) {
      const l = chapters.filter(missing);
      if (!l.length) { say('Those chapters are already saved'); return; }
      try {
        if (comic) await manga('DownloadKeys', slug, keys(l));
        else for (const [from, to] of runs(l)) await api('DownloadChapters', slug, { from, to });
        l.forEach((c) => { c.waiting = true; });
        added(l.length);
      } catch (e) { oops(e); }
      paint();
      Ink.changed(id);
    }
    // What "next 10" means: from your place, or anywhere if there's nothing
    // left after it.
    function ahead() {
      const l = b ? b.chapters.filter((c) => missing(c) && !c.waiting && !c.removed) : [], on = l.filter((c) => c.number >= (b.place || 1));
      return { all: l, on };
    }
    function next10() { const a = ahead(); return (a.on.length ? a.on : a.all).slice(0, 10); }
    function added(n) { say(n ? `Added ${many(n, 'chapter')}` : 'Added', ['View', () => Ink.goTab('downloads', true)]); }
    async function mark(chapters, read) {
      try {
        if (comic) await manga('MarkRead', slug, keys(chapters), read);
        else for (const [from, to] of runs(chapters)) await api('MarkRead', slug, from, to, read);
        chapters.forEach((c) => { c.read = read; if (read) c.new = false; });
      } catch (e) { oops(e); }
      paint();
      Ink.changed(id);
    }
    const deleteChapters = (chapters) => Ink.deleteChapters(id, chapters);

    // ---- sheets
    function chapterMenu(c) {
      if (picked) { toggle(c); return; }
      const before = b.chapters.slice(0, b.index.get(c.number)).filter((x) => !x.read && x.state !== 'locked' && x.state !== 'gone');
      Ink.sheet({
        title: nameOf(c), cancel: 'Close', items: [
          missing(c) && !c.waiting && { menu: 'Download', run: () => get([c]) },
          c.state !== 'gone' && { menu: c.read ? 'Mark unread' : 'Mark read', run: () => mark([c], !c.read) },
          before.length && { menu: 'Mark all before this as read', hint: many(before.length, 'chapter'), run: () => mark(before, true) },
          { menu: 'Select', run: () => choose(c) },
          c.state === 'ok' && { menu: 'Delete from this device…', danger: true, run: () => deleteChapters([c]) },
        ].filter(Boolean),
      });
    }
    // The search icon takes you to the search box, above the chapters.
    function findChapter() {
      if (!wide() && root.scrollTop < at.chapters.offsetTop) root.scrollTo({ top: at.chapters.offsetTop, behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' });
      at.q.focus({ preventScroll: true });
    }
    let typing = 0;
    at.q.addEventListener('input', () => {
      clearTimeout(typing);
      typing = setTimeout(() => { q = at.q.value; if (b) { paintList(); toListStart(); Ink.again(at.rows, 'fade'); } }, 120);
    });
    at.q.addEventListener('keydown', (e) => { if (e.key === 'Escape' && at.q.value) { e.preventDefault(); e.stopPropagation(); at.q.value = ''; q = ''; paintList(); } });
    function downloadSheet() {
      if (!b) return;
      const here = b.place || 1, { all: l, on } = ahead();
      const o = { pick: 'next', from: here, to: b.chapters.length ? b.chapters[b.chapters.length - 1].number : 1, keep: true };
      const lists = { next: next10(), all: l, on };
      const names = b.noList ? [['next', 'Next 10'], ['all', 'All available'], ['to', 'Up to a chapter']] : [['next', 'Next 10'], ['all', comic ? 'All remaining' : 'All missing'], ['on', 'From here onward'], ['range', 'Range']];
      Ink.sheet(() => {
        const list2 = o.pick === 'range' || o.pick === 'to' ? l.filter((c) => c.number >= (o.pick === 'to' ? 0 : o.from) && c.number <= o.to) : lists[o.pick], n = list2.length;
        const idle = !n && !b.noList && o.pick !== 'on';
        return {
          title: 'Download chapters', cancel: 'Cancel', idle,
          go: b.noList ? 'Download' : n ? `Download ${num(n)}` : o.pick === 'on' ? 'Keep up to date' : 'Nothing to download',
          items: names.map(([k, label]) => ({ radio: label, hint: b.noList || !lists[k] ? '' : many(lists[k].length, 'chapter'), on: o.pick === k, run: () => { o.pick = k; } }))
            .concat(o.pick === 'range' ? [{ num: 'From chapter', value: o.from, set: (v) => { o.from = v; } }] : [])
            .concat(o.pick === 'range' || o.pick === 'to' ? [{ num: 'To chapter', value: o.to, set: (v) => { o.to = v; } }] : [])
            .concat(o.pick === 'on' ? [{ sw: 'Keep up to date', hint: 'Download new chapters when they’re found', on: o.keep, run: () => { o.keep = !o.keep; } }] : []),
          run: async () => {
            if (comic) {
              if (o.pick === 'on' && o.keep !== b.keepUp) { b.keepUp = o.keep; await manga('SetKeepUp', slug, o.keep).catch(oops); }
              if (n) get(list2); else { say(o.keep ? 'New chapters will be downloaded' : 'Nothing to download'); Ink.changed(id); }
              return;
            }
            const p = o.pick === 'next' ? { next: 10, from: b.noList || !on.length ? 0 : here } : o.pick === 'on' ? { from: here, keepUp: o.keep }
              : o.pick === 'range' ? { from: o.from, to: o.to } : o.pick === 'to' ? { to: o.to } : {};
            try {
              const r = await api('DownloadChapters', slug, p);
              if (r && r.status === 'nothing') say(o.pick === 'on' ? (o.keep ? 'New chapters will be downloaded' : 'Nothing to download') : 'Those chapters are already saved');
              else added(b.noList ? 0 : n);
            } catch (e) { oops(e); }
            Ink.changed(id);
          },
        };
      });
    }
    function menu() {
      if (!b) return;
      Ink.sheet(() => ({
        title: b.title, cancel: 'Close', items: [
          { head: 'Chapters' },
          { menu: 'Download chapters…', run: downloadSheet },
          { sw: 'Keep up to date', hint: 'Download new chapters when they’re found', on: b.keepUp, run: () => { b.keepUp = !b.keepUp; call('SetKeepUp', b.keepUp).then(() => Ink.changed(id), oops); } },
          { menu: newest ? 'Show oldest first' : 'Show newest first', run: () => { newest = !newest; paintList(); toChapter(b.place); } },
          b.fresh > 0 && { menu: 'Clear new', run: () => call('ClearNew').then(() => { b.chapters.forEach((c) => { c.new = false; }); b.fresh = 0; paint(); Ink.changed(id); say('New labels cleared'); }, oops) },
          !comic && { menu: 'Check for edits…', run: () => Ink.checkEdits(b) },
          ...(!comic && Ink.canListen() ? [{ head: 'Listening' }, { menu: 'Pronunciation', run: () => Ink.openNames(slug) }, { menu: 'Cast', run: () => Ink.openCast(slug) }, { menu: 'Prepare offline', run: () => Ink.openOffline(slug) }] : []),
          { head: 'Files and storage' },
          { menu: comic ? 'Save as CBZ…' : 'Export EPUB…', run: () => Ink.exportBook(b) },
          { menu: 'Storage…', run: () => Ink.storageSheet(b) },
          { menu: 'Download everything again…', run: () => Ink.downloadAgain(b) },
          { head: 'Book' },
          { menu: 'Open on site', run: () => Ink.openSite(b.url) },
          !comic && { menu: 'Change site…', run: () => Ink.changeSite(slug) },
          b.changeBack && { menu: `Change back to ${b.changeBack}`, run: () => Ink.changeSiteBack(slug) },
          Ink.desktop && { menu: 'Show files', run: () => Ink.showFiles(b) },
          { menu: 'Remove…', danger: true, run: () => Ink.removeBook(b) },
        ].filter(Boolean),
      }));
    }

    taps(root, {
      back: () => Ink.back(),
      goto: findChapter,
      menu,
      about: () => b && Ink.sheet({
        title: b.title, text: b.about || 'No description on the site.', cancel: 'Close', items: [
          b.author && { info: 'Author', hint: b.author }, { info: 'Site', hint: b.site }, b.status && { info: 'Site status', hint: b.status },
          { info: 'Chapters', hint: `${num(b.total)} · ${num(b.saved)} saved` }, { info: 'On this device', hint: Ink.size(b.bytes) },
          { menu: 'Open on site', accent: true, run: () => Ink.openSite(b.url) },
        ].filter(Boolean),
      }),
      main: () => {
        const x = info();
        if (!x.saved && !x.waiting && !Ink.jobsOf(x).some((j) => j.kind !== 'check')) { if (comic && next10().length) get(next10()); else downloadSheet(); return; }
        if (x.finished && b) { const c = b.chapters.find((y) => y.state === 'ok'); if (c) { open(c); return; } }
        if (!x.place && !x.saved) { say('The first chapter isn’t saved yet'); return; }
        Ink.resume(x);
      },
      listen: () => Ink.listen(slug),
      ten: () => { const l = next10(); if (l.length) get(l); },
      line: () => lineRun && lineRun(),
      check: () => Ink.check(info()),
      pages: pagesSheet,
      'go-back': () => (comic ? Ink.lookBack : Ink.goBackTo)(slug),
      'drop-back': () => { if (b) b.back = 0; at.back.hidden = true; call('DropBack').then(() => Ink.changed(id), oops); },
      filter: (btn) => {
        filter = btn.dataset.k;
        paintList();
        if (picked) paintPicked();
        toListStart();
        Ink.again(at.rows, 'fade');
      },
      here: () => toChapter(b.place),
    });

    const mine = (s) => { if (s === id) paint(); };
    let saveTimer = 0, pageTimer = 0;
    const onPage = (d) => { // a page was just saved
      if (comic && d.slug === slug && !pageTimer) pageTimer = setTimeout(() => { pageTimer = 0; if (!root.hidden) list.refresh(); }, 250);
    };
    const onChapter = (s) => { // a chapter was just saved
      if (s !== id || saveTimer) return;
      saveTimer = setTimeout(() => {
        saveTimer = 0;
        if (!b) return;
        b.saved = b.chapters.filter((c) => c.state === 'ok').length;
        b.failed = b.chapters.filter((c) => c.state === 'failed').length;
        paint();
      }, 250);
    };
    let jobKey = '';
    const onJobs = () => {
      const js = Ink.jobsOf({ kind, slug }), key = js.map((j) => j.id + j.state).join();
      paintTop();
      if (key !== jobKey) { jobKey = key; if (b) list.refresh(); }
    };
    const off = [Ink.hook('detail', mine), Ink.hook('chapter', onChapter), Ink.hook('page', onPage), Ink.hook('jobs', onJobs), Ink.hook('books', paintTop), Ink.hook('hue', paintTop), Ink.hook('wide', () => { const n = b && b.place; paint(); if (n && !root.hidden) toChapter(n); })];

    const page = {
      el: root, name: 'book', as: { kind, slug },
      go(n) { if (b) { filter = 'All'; q = ''; at.q.value = ''; paintList(); toChapter(n); } else { jump = n; } },
      shown() {
        if (b && !placed) paintList();
        else hereBtn();
      },
      back() { if (!picked) return false; unpick(); return true; },
      esc() { if (!picked) return false; unpick(); return true; },
      leave() { if (picked) unpick(); },
      gone() { if (picked) unpick(); off.forEach((f) => f()); clearTimeout(saveTimer); clearTimeout(pageTimer); clearTimeout(typing); },
    };
    paint();
    // What's shown first may be from before you last read or listened.
    let touched = false;
    ['touchstart', 'wheel', 'mousedown', 'keydown'].forEach((ev) => root.addEventListener(ev, () => { touched = true; }, { passive: true, once: true }));
    const before = b && b.place;
    Ink.detail(id).then((d) => {
      if (before && d.place !== before && !touched && !opts.at && filter === 'All' && wide()) toChapter(d.place);
    }, (e) => {
      if (b) return;
      const main = $('.bk-main', root);
      main.innerHTML = `<div class="empty"><p>${esc(Ink.plain(e).title)}</p><button type="button" class="btn main" data-do="back">Back</button></div>`;
    });
    return page;
  }

  Ink.openBook = (kind, slug, opts) => {
    const o = opts || {};
    const open = Ink.findPage((p) => p.as && p.as.kind === kind && p.as.slug === slug);
    if (open) { if (o.at) open.go(o.at); return; }
    Ink.push(bookPage(kind, slug, o));
  };
  // Returns to the place kept when you jumped to another chapter.
  Ink.goBackTo = async (slug) => {
    try {
      if (Ink.leaveLine) await Ink.leaveLine();
      const n = await api('GoBack', slug);
      if (n) Ink.read(slug, n, { back: true });
      else Ink.changed(slug);
    } catch (e) { oops(e); }
  };
  Ink.nameOf = nameOf;
  Ink.missing = missing;
})();
