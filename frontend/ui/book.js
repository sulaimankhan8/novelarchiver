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
    if (c.state === 'failed') return [c.waiting ? 'Waiting · failed before' : `Failed${c.error ? ' · ' + c.error : ''}`, 't-bad'];
    if (c.state === 'locked') return ['Paid on site' + more, ''];
    if (c.state === 'gone') return ['Not on the site', ''];
    return [(c.waiting ? 'Waiting' : 'Not saved') + more, ''];
  }
  const openingIds = (b) => Ink.jobsOf(b).filter((j) => j.kind === 'open' && j.state === 'running').map((j) => j.args && (b.kind === 'manga' ? j.args.key : j.args.id));
  const pagesOf = (b, c) => (b.kind === 'manga' ? data.pages.get(`${Ink.idOf(b)}/${c.key}`) : null);

  // The chapter list, on a book's page and in the reader's Contents.
  Ink.chapterList = (scroller, box, o) => { // o: open(c), more(c)?, book()
    let shown = [], opening = [], picked = null;
    const list = Ink.longList(scroller, box, {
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
      go(n) { const i = shown.findIndex((c) => c.number >= n); if (i >= 0) list.go(i); },
      sees(n) { const i = shown.findIndex((c) => c.number === n); return i < 0 || list.sees(i); },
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
          <button type="button" class="text" data-do="about">About this book</button></div></div>
        <p class="bk-about only-wide" data-at="about"></p>
        <div class="bk-do"><button type="button" class="btn main" data-do="main" data-at="main"></button>
          <button type="button" class="ib fill" aria-label="${comic ? 'Download next 10' : 'Listen'}" data-do="${comic ? 'ten' : 'listen'}" data-at="listen">${icon(comic ? 'down' : 'phones')}<span class="only-wide" aria-hidden="true" data-at="listenText">Listen</span></button>
          <button type="button" class="ib fill only-wide" aria-label="More for this book" data-do="menu">${icon('more', 'b')}</button></div></div>
        <div class="line bk-line"><p class="cut" data-at="line" aria-live="polite"></p><button type="button" class="text" data-do="line" data-at="lineDo"></button></div>
        <div class="line warn" role="status" data-at="problem" hidden><p></p><button type="button" class="text" data-do="check">${Ink.actHTML('Try again')}</button></div>
        <div class="line" data-at="note" hidden><p class="cut"></p><button type="button" class="text" data-do="note"></button></div>
        <div class="backline" data-at="back" hidden><button type="button" class="text" data-do="go-back"></button><button type="button" class="ib" aria-label="Stay here and close this" data-do="drop-back">${icon('x')}</button></div></div>
      <div class="bk-main"><div class="bk-find"><div class="hs" role="group" aria-label="Show chapters" data-at="filters"></div>
          <button type="button" class="text quiet only-wide" data-do="goto">Go to chapter</button><button type="button" class="text quiet only-wide" data-do="here" data-at="here2">You’re here</button></div>
        <div class="bk-list"><div class="scroll" data-at="scroll"><div class="rows" role="list" aria-label="Chapters" data-at="rows"></div></div>
          <button type="button" class="btn bk-here" data-do="here" data-at="here" hidden>You’re here</button></div></div></section>`);
    const at = {};
    $$('[data-at]', root).forEach((n) => { at[n.dataset.at] = n; });

    const known = Ink.book(kind, slug);
    let b = data.details.get(id) || null; // with chapters
    const info = () => b || Ink.book(kind, slug) || known || { kind, slug, title: '', chapters: [] };
    let filter = opts.filter || 'All', newest = false, placed = false, jump = opts.at || 0;
    let picked = null, lineRun = null, noteRun = null, coverEl = null, drawn = null;

    const list = Ink.chapterList(at.scroll, at.rows, {
      book: () => b || { kind, place: 0, chapters: [], index: new Map(), slug },
      open: (c) => { if (picked) toggle(c); else open(c); },
      more: (c) => chapterMenu(c),
    });
    const hereBtn = () => { at.here2.disabled = !b || !b.place || list.index(b.place) < 0; at.here.hidden = !b || !b.place || !!picked || list.index(b.place) < 0 || list.sees(b.place); };
    let hereTimer = 0;
    at.scroll.addEventListener('scroll', () => { if (!hereTimer) hereTimer = setTimeout(() => { hereTimer = 0; hereBtn(); }, 120); }, { passive: true });

    // ---- the top
    function paintTop() {
      const x = info(), chapters = b ? b.chapters : [];
      if (!x.title) return;
      if (!coverEl) { coverEl = Ink.cover(x, 'sm'); at.cover.replaceWith(coverEl); } else Ink.paintCover(coverEl, x);
      Ink.tint(at.top, x);
      attr(root, 'aria-label', x.title);
      set(at.title, x.title);
      set(at.about, (b && b.about) || '');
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
      }
      if ((j = job('problem'))) { const jid = j.id; text = `Problem: ${j.error || 'the download stopped'}`; label = 'Try again'; tone = 't-bad'; lineRun = () => Ink.job('resume', jid); }
      if ((j = job('needs'))) { const url = j.checkUrl; text = `${x.site || 'The site'} needs you`; label = 'Verify'; tone = 't-warn'; lineRun = () => Ink.verify(url); }
      if (js.some((c) => c.kind === 'check' && (c.state === 'running' || c.state === 'waiting')) && !job('needs')) { text = 'Reading the chapter list'; label = 'Checking…'; tone = ''; off = true; }
      set(at.line, text);
      at.line.className = 'cut ' + tone;
      Ink.act(at.lineDo, label);
      at.lineDo.disabled = off;

      const problem = data.problems.get(id);
      at.problem.hidden = !problem;
      set($('p', at.problem), problem || '');
      const notes = b ? notesOf() : [];
      at.note.hidden = !notes.length || !!problem;
      if (notes.length) {
        const one = notes.length === 1 ? notes[0] : { label: `${notes.length} notes about these chapters`, act: 'See', tone: notes[0].tone, run: notesSheet };
        const p = $('p', at.note), btn = $('button', at.note);
        set(p, one.label);
        p.className = 'cut ' + (one.tone || '');
        Ink.act(btn, one.act || '');
        btn.hidden = !one.act;
        noteRun = one.run;
      }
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
    function paintList() {
      if (!b) { at.rows.style.height = `calc(${info().total || 0} * var(--rowh, 64px))`; return; }
      const counts = Object.keys(FILTERS).map((k) => [k, b.chapters.filter(FILTERS[k]).length]).filter((x) => x[1] || x[0] === filter || x[0] === 'All');
      const key = JSON.stringify([counts, filter]);
      if (key !== drawn) {
        drawn = key;
        const x = at.filters.scrollLeft;
        at.filters.innerHTML = counts.map(([k, n]) => `<button type="button" class="chip" data-do="filter" data-k="${esc(k)}" aria-pressed="${k === filter}">${esc(k)} ${num(n)}</button>`).join('');
        at.filters.scrollLeft = x;
      }
      let chapters = b.chapters.filter(FILTERS[filter]);
      if (newest) chapters = chapters.slice().reverse();
      list.show(chapters);
      if (!placed && !root.hidden && root.isConnected) {
        placed = true;
        toChapter(jump || b.place);
        jump = 0;
      }
      hereBtn();
    }
    function toChapter(n) {
      if (!n) return;
      const i = list.index(n);
      if (newest) { if (i >= 0) at.scroll.scrollTop = Math.max(0, at.rows.offsetTop + (i - 1) * at.rows.offsetHeight / Math.max(1, b.chapters.filter(FILTERS[filter]).length)); } else list.go(n);
      hereBtn();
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
    function goTo() {
      if (!b) return;
      const o = { q: '' };
      const match = () => {
        const q = o.q.trim().toLowerCase();
        if (!q) return null;
        if (/^\d+$/.test(q)) return b.chapters[b.index.get(+q)] || null;
        return b.chapters.find((c) => String(c.title).toLowerCase().includes(q)) || null;
      };
      const first = b.chapters[0], last = b.chapters[b.chapters.length - 1];
      Ink.sheet(() => {
        const c = match();
        return {
          title: 'Go to chapter', text: c ? nameOf(c) : o.q.trim() ? 'No chapter matches' : `${first ? num(first.number) : 0} to ${last ? num(last.number) : 0}, or words from a title`,
          items: [{ field: 'Number or title', value: o.q, set: (v) => { o.q = v; } }], cancel: 'Cancel', go: 'Go', idle: !c,
          run: () => { filter = 'All'; paintList(); toChapter(c.number); },
        };
      });
    }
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
      goto: goTo,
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
      note: () => noteRun && noteRun(),
      'go-back': () => (comic ? Ink.lookBack : Ink.goBackTo)(slug),
      'drop-back': () => { if (b) b.back = 0; at.back.hidden = true; call('DropBack').then(() => Ink.changed(id), oops); },
      filter: (btn) => {
        filter = btn.dataset.k;
        paintList();
        if (picked) paintPicked();
        at.scroll.scrollTop = 0;
        if (filter === 'All') toChapter(b.place);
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
      go(n) { if (b) { filter = 'All'; paintList(); toChapter(n); } else { jump = n; } },
      shown() {
        if (b && !placed) paintList();
        else hereBtn();
      },
      back() { if (!picked) return false; unpick(); return true; },
      esc() { if (!picked) return false; unpick(); return true; },
      leave() { if (picked) unpick(); },
      gone() { if (picked) unpick(); off.forEach((f) => f()); clearTimeout(saveTimer); clearTimeout(pageTimer); clearTimeout(hereTimer); },
    };
    paint();
    // What's shown first may be from before you last read or listened.
    let touched = false;
    ['touchstart', 'wheel', 'mousedown', 'keydown'].forEach((ev) => root.addEventListener(ev, () => { touched = true; }, { passive: true, once: true }));
    const before = b && b.place;
    Ink.detail(id).then((d) => {
      if (before && d.place !== before && !touched && !opts.at && filter === 'All') toChapter(d.place);
    }, (e) => {
      if (b) return;
      const main = $('.bk-main', root);
      main.innerHTML = `<div class="empty"><p>${esc(e.message)}</p><button type="button" class="btn main" data-do="back">Back</button></div>`;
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
