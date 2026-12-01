// What else can be done with a book: save it as a file, check it for edits,
// download it again, change its site, remove it, and how it's read aloud.
(function () {
  'use strict';
  const { data, say, oops, api, manga, num, many, size } = Ink;

  // ---- deleting chapters
  Ink.deleteChapters = async (id, chapters) => {
    const l = chapters.filter((c) => c.state === 'ok'), d = data.details.get(id), comic = id.startsWith('manga/'), slug = comic ? id.slice(6) : id;
    if (!l.length) { say('None of these are saved'); return; }
    const each = !comic && d && d.saved ? Math.max(0, d.bytes - d.imageBytes) / d.saved : 0, frees = comic ? l.reduce((t, c) => t + c.bytes, 0) : each * l.length;
    if (!await Ink.ask({
      title: `Delete ${l.length === 1 ? Ink.nameOf(l[0]) : many(l.length, 'chapter')} from this device?`, go: 'Delete', danger: true,
      text: `${frees ? `Frees about ${frees < 1048576 ? '1 MB or less' : size(frees)}. ` : ''}Your place and read marks stay. The chapters won’t come back by themselves, but you can download them again while the site still has them.`,
    })) return;
    try {
      if (comic) await manga('FreeKeys', slug, l.map((c) => c.key));
      else for (const [from, to] of Ink.runs(slug, l)) await api('DeleteChapters', slug, from, to);
      say(l.length === 1 ? 'Deleted. It’s now Not saved.' : 'Deleted. They’re now Not saved.');
    } catch (e) { oops(e); }
    Ink.changed(id);
  };
  // Runs of chapters next to each other, as [first, last] numbers.
  Ink.runs = (slug, chapters) => {
    const d = data.details.get(slug), out = [];
    let last = -2;
    chapters.forEach((c) => {
      const i = d ? d.index.get(c.number) : -5;
      if (i >= 0 && i === last + 1) out[out.length - 1][1] = c.number; else out.push([c.number, c.number]);
      last = i;
    });
    return out;
  };

  // ---- saving a file
  let saving = null;
  // Resolves to true only once the file is safely saved.
  async function saveFile(b) {
    const kind = b.kind === 'manga' ? 'CBZ' : 'EPUB';
    if (saving) { say(`The ${saving} is still being saved`); return false; }
    saving = kind;
    let closed = false;
    const l = Ink.sheet({
      title: `Saving the ${kind}`, text: `${b.title}\n\nKeep InkShelfs open. This can take a few minutes for a big book.`, cancel: 'Hide', closed: () => { closed = true; },
      items: [{ info: 'Chapters', hint: num(b.saved) }],
    });
    try {
      const r = await (b.kind === 'manga' ? manga('ExportCBZ', b.slug) : api('ExportEPUB', b.slug));
      if (!closed) l.close();
      if (!r) { say('Cancelled. No file was left behind.'); return false; }
      const text = `Saved ${many(b.saved, 'chapter')} as ${kind}`;
      if (r.uri) say(text, ['Open', () => api('OpenFile', r.uri, r.mime).catch(oops)], ['Share', () => api('ShareFile', r.uri, r.mime, r.fileName || '').catch(oops)]);
      else say(text, ['Show', () => api('ShowFileInFolder', r.path).catch(oops)]);
      return true;
    } catch (e) {
      if (!closed) l.close();
      Ink.sheet({ title: `Couldn’t save the ${kind}`, text: `${e.message}\n\nNo unfinished file was left behind.`, cancel: 'Close', go: 'Try again', run: () => Ink.exportBook(b), items: [{ menu: 'Free up space', run: () => Ink.openSettings('Storage') }] });
      return false;
    } finally { saving = null; }
  }
  Ink.exportBook = (b) => new Promise((done) => {
    const comic = b.kind === 'manga', kind = comic ? 'CBZ' : 'EPUB';
    if (!b.saved) { Ink.sheet({ title: 'No chapters are saved yet', text: 'Download some chapters first.', items: [], cancel: 'Close', closed: () => done(false) }); return; }
    const left = b.total - b.saved;
    Ink.sheet({
      title: comic ? 'Save as CBZ' : 'Export EPUB', text: comic ? 'One file for comic readers.' : 'One file for e-readers and other reading apps.', cancel: 'Cancel', go: 'Save file',
      items: [{ info: 'Chapters', hint: num(b.saved) + (left > 0 ? ` saved, of ${num(b.total)}` : '') }, { info: 'File size', hint: `About ${size(b.bytes || 0)}` }, { info: 'Saved in', hint: 'Downloads' }]
        .concat(left > 0 ? [{ box: 'Only saved chapters are included', hint: `${many(left, 'chapter')} ${left === 1 ? 'isn’t' : 'aren’t'} saved.`, warn: true }] : []),
      closed: (ok) => { if (ok) saveFile(b).then(done); else done(false); },
    });
  });

  // ---- removing a book
  // Nothing is deleted unless Remove is pressed here, after any export.
  Ink.removeBook = async (b) => {
    const comic = b.kind === 'manga', busy = Ink.jobsOf(b).length > 0;
    let first = false;
    const ok = await Ink.ask({
      title: `Remove ${b.title}?`, go: 'Remove', danger: true,
      text: `Deletes ${many(b.saved, 'saved chapter')}, your place and read marks from this device${b.bytes ? `, and frees about ${size(b.bytes)}` : ''}. You can add the book again while the site still has it.${busy ? ' Its download will stop first.' : ''}`,
      items: b.saved ? [{ menu: comic ? 'Save as CBZ first' : 'Export EPUB first', hint: 'If the export fails or you cancel it, nothing is deleted', run: async () => { first = true; if (await Ink.exportBook(b)) Ink.removeBook(b); } }] : [],
    });
    if (!ok || first) return;
    const p = Ink.playing();
    if (p && !comic && p.slug === b.slug) Ink.stopListening();
    try {
      await (comic ? manga('DeleteSeries', b.slug) : api('DeleteNovel', b.slug));
      data.details.delete(Ink.idOf(b));
      data.books = data.books.filter((x) => x.kind !== b.kind || x.slug !== b.slug);
      Ink.dropPages((x) => x.as && x.as.kind === b.kind && x.as.slug === b.slug);
      Ink.emit('books');
      say('Removed');
      Ink.load();
    } catch (e) { oops(e); }
  };

  // ---- reading it all from the site again
  Ink.checkEdits = (b) => {
    const saved = b.chapters.filter((c) => c.state === 'ok' && !c.removed).length, o = { last: saved > 100 ? 100 : 0 };
    if (!saved) { say('No chapters are saved yet'); return; }
    Ink.sheet(() => {
      const n = o.last ? Math.min(o.last, saved) : saved, min = Math.ceil(n / 150);
      return {
        title: 'Check for edits', text: 'Reads saved chapters again to see if the site changed them. If its copy looks incomplete, yours is kept.',
        items: (saved > 100 ? [{ radio: 'Last 100', on: o.last === 100, run: () => { o.last = 100; } }] : []).concat([
          { radio: 'All saved', hint: num(saved), on: !o.last, run: () => { o.last = 0; } },
          { info: 'Chapters to read', hint: num(n) }, { info: 'Time', hint: min < 90 ? `About ${min} min` : `About ${Math.round(min / 60)} hours` }]),
        cancel: 'Cancel', go: 'Start check',
        run: () => api('CheckEdits', b.slug, o.last).then(() => say('The check runs after your other downloads', ['View', () => Ink.goTab('downloads', true)]), oops),
      };
    });
  };
  Ink.downloadAgain = async (b) => {
    if (!await Ink.ask({ title: 'Download everything again?', text: `This replaces ${many(b.saved, 'saved chapter')}. Each copy stays until its new one is safely saved. If the site’s copy looks incomplete, yours is kept.`, go: 'Download again' })) return;
    (b.kind === 'manga' ? manga('Redownload', b.slug) : api('RedownloadNovel', b.slug)).then(() => say('Added to Downloads', ['View', () => Ink.goTab('downloads', true)]), oops);
  };

  // ---- changing a novel's site
  Ink.changeSite = (slug, link) => {
    const b = data.details.get(slug) || Ink.book('novel', slug);
    if (!b) return;
    const o = { k: 'pick', q: link || b.title, url: '', groups: [], searching: false, searched: '', m: null, error: '', turn: 0 };
    const isLink = (v) => /^https?:\/\//i.test(v.trim());
    const compare = async (url) => {
      const mine = ++o.turn;
      Object.assign(o, { k: 'busy', url, error: '' });
      page.paint();
      try {
        const m = await api('PreviewSiteChange', slug, url);
        if (mine !== o.turn) return;
        o.m = m;
        o.k = m.checkUrl ? 'verify' : m.refused ? 'cant' : 'sum';
      } catch (e) {
        if (mine !== o.turn) return;
        o.error = e.message;
        o.k = 'pick';
      }
      page.paint();
    };
    const search = async () => {
      const mine = ++o.turn;
      Object.assign(o, { searching: true, groups: [], error: '', searched: o.q.trim() });
      page.paint();
      try {
        for (const stage of ['quick', 'browser']) {
          const r = await api('SearchNovels', o.searched, stage);
          if (mine !== o.turn) return;
          o.groups = r.groups || [];
          page.paint();
          if (!(r.pending || []).length) break;
        }
      } catch (e) { if (mine === o.turn) o.error = e.message; }
      if (mine !== o.turn) return;
      o.searching = false;
      page.paint();
    };
    const stop = () => { o.turn += 1; o.searching = false; o.k = 'pick'; };
    const page = Ink.listPage(() => {
      const m = o.m || {};
      if (o.k === 'busy') return { title: 'Comparing chapters', text: 'Nothing has changed yet.', items: [{ info: 'Reading the other site’s chapter list', hint: 'Chapters are matched by title and order, not just by number' }], cancel: 'Cancel', no: stop };
      if (o.k === 'verify') return { title: 'This site asks you to verify', text: 'Complete its check, and the comparison continues. Nothing has changed yet.', items: [], cancel: 'Cancel', no: stop, go: 'Verify', run: async () => { if (await Ink.verify(m.checkUrl)) compare(o.url); } };
      if (o.k === 'cant') {
        return { title: 'Can’t switch without losing your place', text: `${m.refused} Nothing has changed.`, cancel: 'Close',
          items: [{ menu: 'Try another site', run: stop }, { menu: 'Get a separate copy', hint: 'It’s added beside this one', run: () => { page.close(); Ink.goTab('discover', true); Ink.openLink(o.url); } }] };
      }
      if (o.k === 'sum') {
        return {
          title: `Change to ${m.site}?`, text: 'Nothing has changed yet. Your saved chapters, place, read marks and audio will stay, and nothing starts downloading. You can change back.', cancel: 'Cancel', no: stop, go: 'Change site',
          items: [
            { info: 'Chapters that match', hint: `${num(m.matched)} of ${num(m.known)}` },
            m.place > 0 && { info: 'Your place', hint: m.placeThere ? `Ch. ${num(m.place)} is Ch. ${num(m.placeThere)} there` : `Ch. ${num(m.place)}` },
            m.extra > 0 && { info: `Only on ${m.site}`, hint: `${many(m.extra, 'chapter')}, listed but not downloaded` },
            m.missing > 0 && { info: 'Saved, but not there', hint: `${many(m.missing, 'chapter')}. Your copies stay.` },
            m.dropped > 0 && { info: 'Not saved, and not there', hint: `${many(m.dropped, 'chapter')}. They leave the list.` },
            m.busy && { box: 'Its download stops', hint: 'The new site’s chapters can be downloaded afterwards.', warn: true }].filter(Boolean),
          run: async () => {
            try {
              await api('ChangeSite', slug, o.url);
              page.close();
              say(`Now using ${m.site}`, ['Change back', () => Ink.changeSiteBack(slug)]);
            } catch (e) { oops(e); }
            Ink.changed(slug);
          },
        };
      }
      // Other sites with this novel, and not the one it's on.
      const hits = o.groups.slice(0, 6).flatMap((g) => g.hits.filter((h) => h.siteName !== b.site).map((h) => ({ menu: h.siteName, hint: [Ink.nice(h.title || g.title), h.chapters ? many(h.chapters, 'chapter') : ''].filter(Boolean).join(' · '), run: () => compare(h.url) }))).slice(0, 12);
      return {
        title: 'Change site', text: 'Find this book on another site. Nothing changes until you confirm.', cancel: 'Cancel',
        go: isLink(o.q) ? 'Compare chapters' : 'Search', idle: !o.q.trim() || o.searching, run: () => (isLink(o.q) ? compare(o.q.trim()) : search()),
        items: [{ field: 'Title or link', value: o.q, set: (v) => { o.q = v; } }]
          .concat(o.error ? [{ box: 'That didn’t work', hint: o.error, warn: true }] : [])
          .concat(o.searching ? [{ info: 'Searching…', hint: hits.length ? 'More may appear' : '' }] : [])
          .concat(hits.length ? [{ head: 'Found on' }].concat(hits) : o.searched && !o.searching && !o.error ? [{ info: 'No other site found', hint: 'Try fewer words, or paste a link.' }] : []),
      };
    }, { step: () => { if (o.k === 'pick') return false; stop(); return true; }, gone: () => { o.turn += 1; } });
    Ink.push(page);
    if (link) compare(link);
  };
  Ink.changeSiteBack = (slug) => api('ChangeSiteBack', slug).then(() => { say('Changed back. Nothing you saved was lost.'); Ink.changed(slug); }, oops);

  // ---- how names are said
  const sample = (text, voice) => Ink.playSample(`/library/_listen/say?text=${encodeURIComponent(text)}${voice ? `&voice=${encodeURIComponent(voice)}` : ''}`);
  Ink.openNames = (slug) => {
    const o = { p: null, name: '', how: '', error: '' };
    const save = async (term, how) => {
      try {
        const p = await api('SavePronunciation', slug, term, how);
        o.p = Object.assign({}, o.p, { entries: p.entries || [] });
        say(how ? `“${term}” saved` : `“${term}” removed`);
        if (how) { o.name = ''; o.how = ''; }
      } catch (e) { oops(e); }
      page.paint();
    };
    const page = Ink.listPage(() => {
      const p = o.p || {}, mine = p.entries || [], b = Ink.book('novel', slug);
      const check = (p.review || []).filter((c) => !mine.some((e) => e.term.toLowerCase() === c.term.toLowerCase()));
      return {
        title: 'Pronunciation', text: 'Spell a name the way it sounds. Only chapters with that name have their audio made again.',
        items: [
          { field: 'Name as written', hint: 'Xiao', value: o.name, set: (v) => { o.name = v; } }, { field: 'Say it like', hint: 'Shyow', value: o.how, set: (v) => { o.how = v; } },
          { two: '', act2: 'Play', run2: () => (o.how.trim() || o.name.trim() ? sample(o.how.trim() || o.name.trim()) : say('Type how to say it first')), act: 'Add', stay: true, run: () => (o.name.trim() && o.how.trim() ? save(o.name.trim(), o.how.trim()) : say('Type the name and how to say it')) },
          ...(mine.length ? [{ head: 'Your list' }] : []), ...mine.map((e) => ({ two: e.term, hint: e.respell, act2: 'Play', run2: () => sample(e.respell), act: 'Remove', stay: true, run: () => save(e.term, '') })),
          ...(check.length ? [{ head: 'Names to check' }] : []),
          ...check.map((c) => ({ two: c.term, hint: `Found ${num(c.count)} times`, act2: 'Play', run2: () => sample(c.term), act: 'Fix', stay: true, run: () => { o.name = c.term; o.how = c.respell || ''; page.el.querySelector('.scroll').scrollTop = 0; } })),
          !o.p && !o.error && { info: 'Looking through the chapters…' }, o.error && { box: 'Names couldn’t be checked', hint: o.error, warn: true },
          b && b.place > 0 && { menu: `See Ch. ${num(b.place)} as it’s spoken`, run: () => spokenPage(slug, b.place) }].filter(Boolean),
      };
    }, { gone: Ink.stopSample });
    Ink.push(page);
    api('GetPronunciations', slug).then((p) => { o.p = p; page.paint(); }, (e) => { o.error = e.message; page.paint(); });
  };
  function spokenPage(slug, n) {
    const o = { rows: null, error: '' };
    const WHO = { narrator: 'Narrator', system: 'System' };
    const page = Ink.listPage(() => ({ title: `Ch. ${num(n)} as it’s spoken`, items: o.error ? [{ box: 'This couldn’t be shown', hint: o.error, warn: true }] : o.rows ? o.rows.map((r) => ({ info: WHO[r[0]] || r[0], hint: r[1] })) : [{ info: 'Loading…' }] }));
    Ink.push(page);
    fetch(`/library/${encodeURIComponent(slug)}/${n}?spoken=1`, { cache: 'no-store' }).then(async (r) => {
      const t = await r.text();
      if (!r.ok) throw new Error(t.trim());
      o.rows = Array.from(new DOMParser().parseFromString(t, 'text/html').querySelectorAll('tbody tr')).map((tr) => {
        const said = tr.lastElementChild;
        return [tr.children[2].textContent.trim(), said.firstChild ? said.firstChild.textContent.trim() : ''];
      }).filter((x) => x[1]);
    }).catch((e) => { o.error = e.message; }).finally(() => page.paint());
  }
  // A name chosen in the chapter being read aloud.
  Ink.sayName = (slug, term) => {
    const o = { how: '' };
    Ink.sheet(() => ({
      title: `How “${term}” is said`, cancel: 'Cancel', go: 'Save', idle: !o.how.trim(), closed: Ink.stopSample,
      items: [{ field: 'Say it like', hint: 'Spell it the way it sounds', value: o.how, set: (v) => { o.how = v; } }, { menu: 'Play', stay: true, run: () => sample(o.how.trim() || term) }],
      run: () => api('SavePronunciation', slug, term, o.how.trim()).then(() => say('Saved. Chapters with this name will be made again.'), oops),
    }));
  };

  // ---- who says what
  Ink.openCast = (slug) => {
    const o = { c: null, error: '' };
    const pick = (x) => {
      const items = [];
      let group = '';
      const choose = (v) => ({ radio: v || `Auto (${x.auto || 'narrator'})`, on: (x.voice || '') === v, run: () => { x.voice = v; l.close(); api('SaveCast', slug, x.key, v).then((c) => { o.c = c; page.paint(); say('Voice saved'); }, oops); } });
      items.push(choose(''));
      (o.c.voices || []).forEach((v) => { if (v.group !== group) { group = v.group; items.push({ head: group }); } items.push(choose(v.name)); });
      const l = Ink.sheet({ title: `Voice for ${x.name}`, cancel: 'Close', items });
    };
    const page = Ink.listPage(() => {
      const c = o.c;
      if (!c) return { title: 'Cast', items: o.error ? [{ box: 'The cast couldn’t be shown', hint: o.error, warn: true }] : [{ info: 'Finding who speaks…' }] };
      const full = c.mode === 'full';
      return {
        title: 'Cast', text: full ? 'Changing a voice only makes audio again for chapters where that character speaks.' : 'These voices are used when Who speaks is set to Full cast.',
        items: (!c.usable ? [{ box: 'Full cast needs the Phonon voice', hint: 'Choose or download it in Listening settings.', warn: true, act: 'Open settings', run: () => Ink.openSettings('Listening') }]
          : full ? [] : [{ box: 'Full cast is off', hint: 'Turn it on to use these voices.', warn: true, act: 'Turn on', stay: true, run: () => Ink.saveSettings({ listenCast: 'full' }).then(() => { c.mode = 'full'; page.paint(); }) }])
          .concat(c.characters.map((x) => ({
            two: x.name, hint: `${many(x.lines, 'line')} · ${x.voice || `Auto (${x.auto || 'narrator'})`}`,
            act2: c.usable ? 'Play' : '', run2: () => sample(x.sample || `I am ${x.name}.`, x.voice || x.auto || ''), act: c.usable ? 'Change' : '', stay: true, run: () => pick(x),
          })), c.characters.length ? [] : [{ info: 'No speakers found yet', hint: 'A line is given to a character when the text says who speaks.' }]),
      };
    }, { gone: Ink.stopSample });
    Ink.push(page);
    api('GetCast', slug).then((c) => { o.c = Object.assign({ characters: [], voices: [] }, c); page.paint(); }, (e) => { o.error = e.message; page.paint(); });
  };

  // ---- audio made ahead of time
  Ink.openOffline = (slug) => {
    const o = { s: null, error: '', timer: 0, gone: false };
    const took = (s) => {
      o.s = s;
      o.error = '';
      clearTimeout(o.timer);
      if (!o.gone) page.paint();
      if (!o.gone && (s.queued || []).length) o.timer = setTimeout(refresh, 2500);
    };
    const refresh = () => api('GetOffline', slug).then(took, (e) => { o.error = e.message; if (!o.gone) page.paint(); });
    const page = Ink.listPage(() => {
      const s = o.s, b = data.details.get(slug);
      if (!s) return { title: 'Prepare offline', items: o.error ? [{ box: 'This couldn’t be checked', hint: o.error, warn: true }] : [{ info: 'Checking…' }] };
      const queued = (s.queued || []).length, all = s.ready + queued;
      const missing = b ? b.chapters.filter((c) => c.number >= s.from && c.state !== 'gone' && (c.state !== 'ok' || c.original)).slice(0, 3).map((c) => num(c.number)) : [];
      return {
        title: 'Prepare offline', text: 'Makes the next chapters now, so they play straight away. They’re kept until you’ve heard them or remove them.',
        items: (all ? [
          { prog: `${num(s.ready)} of ${many(all, 'chapter')} ready`, value: s.ready / all, hint: queued ? 'You can leave this page' : 'Ready to listen' },
          { menu: queued ? 'Stop' : 'Remove', hint: queued ? 'This also removes what’s ready' : `Frees ${size(s.readyBytes)}`, danger: true, run: () => api('RemoveOffline', slug).then(took, oops) }] : [])
          .concat([{ head: `From chapter ${num(s.from)}` }], (s.estimates || []).map((n, i) => ({ menu: `Next ${num(n)}`, hint: `About ${size(s.estBytes[i])}`, run: () => api('PrepareOffline', slug, n).then(took, oops) })),
            (s.estimates || []).length ? [] : [{ info: 'There’s nothing to prepare', hint: 'No saved chapter from here on can be read aloud.' }],
            missing.length ? [{ info: 'Only saved chapters in English are used', hint: `Not Ch. ${missing.join(', ')}${missing.length === 3 ? ' and maybe others' : ''}` }] : [],
            [{ info: 'Space used', hint: `${size(s.usedBytes)} of ${size(s.budgetBytes)}` }]),
      };
    }, { gone: () => { o.gone = true; clearTimeout(o.timer); } });
    Ink.push(page);
    if (!data.details.has(slug)) Ink.detail(slug).then(() => page.paint(), () => {});
    Ink.voice().then((ok) => { if (ok) refresh(); else page.close(); }, (e) => { o.error = e.message; page.paint(); });
  };
})();
