// Settings, Storage, Backup and About.
(function () {
  'use strict';
  const { data, store, say, oops, api, manga, num, many, size, clamp } = Ink;

  const N = window.NovelBridge || null;
  const phone = !!N;
  const here = phone ? 'phone' : 'computer';
  const set = () => data.settings;
  const save = (patch) => Ink.saveSettings(patch);
  const choice = (key, label, opts, hint) => ({ seg: label, hint, opts, value: set()[key], pick: (v) => save({ [key]: v }) });
  const flip = (key, label, hint) => ({ sw: label, hint, on: set()[key] !== false && set()[key] !== undefined, run: () => save({ [key]: !(set()[key] !== false && set()[key] !== undefined) }) });

  // ---- what's loaded for these pages
  const got = { manga: null, voices: null, engine: null, audio: null, sizes: null };
  const load = (key, f) => f().then((v) => { got[key] = v; Ink.emit('got'); }, () => {});
  function refresh() {
    load('manga', () => manga('GetSettings'));
    if (Ink.canListen() || !phone) {
      load('voices', () => api('GetVoices'));
      load('engine', () => api('GetListenEngine'));
      load('audio', () => api('GetListeningAudio'));
    }
  }
  Ink.on('voice', (v) => {
    const done = got.voices && got.voices.downloading && v.installed;
    got.voices = v;
    Ink.emit('got');
    if (done && !Ink.layer('sheet')) say('Voice ready');
  });
  let saves = Promise.resolve(); // one at a time, as in data.js
  function saveManga(patch) {
    if (!got.manga) return;
    got.manga = Object.assign({}, got.manga, patch);
    Ink.emit('got');
    saves = saves.then(() => manga('SaveSettings', got.manga)).catch((e) => { oops(e); load('manga', () => manga('GetSettings')); });
  }

  // ---- listening
  let playing = null;
  function play(url, fail) { // a short sample; a second one replaces it
    if (playing) playing.pause();
    const a = playing = new Audio(url);
    a.addEventListener('error', () => { if (playing === a) say(fail || 'Couldn’t play it. Is the voice downloaded?'); });
    a.play().catch(() => {});
  }
  Ink.playSample = play;
  Ink.stopSample = () => { if (playing) { playing.pause(); playing = null; } };
  function voicePage(key) {
    const main = key === 'listenNarrator';
    Ink.push(Ink.listPage(() => {
      const v = got.voices || {}, now = set()[key] || (main ? v.narrator : v.system), items = [];
      let group = '';
      (v.voices || []).forEach((x) => {
        if (x.group !== group) { group = x.group; items.push({ head: group }); }
        items.push({
          two: x.name, hint: x.description || '', act2: 'Play', run2: () => play('/library/_listen/preview?voice=' + encodeURIComponent(x.name)),
          act: x.name === now ? 'In use' : 'Choose', off: false, stay: true, run: () => { if (x.name !== now) save({ [key]: x.name }); },
        });
      });
      return {
        title: main ? 'Narrator' : 'System voice', items,
        text: main ? 'Reads the story. Changing it makes audio again in the new voice. Your place stays.' : 'Reads status screens and pop-ups. A voice that sounds different from the narrator works best.',
      };
    }, { on: ['settings', 'got'], gone: Ink.stopSample }));
  }
  function voiceRows() {
    const v = got.voices;
    if (!v) return [];
    if (v.installed) {
      return [
        { menu: 'Narrator', hint: set().listenNarrator || v.narrator, run: () => voicePage('listenNarrator') },
        { menu: 'System voice', hint: set().listenSystem || v.system, run: () => voicePage('listenSystem') },
        {
          two: 'Voice pack', hint: `Phonon · ${size(v.diskBytes)}`, act: 'Remove', run: async () => {
            if (!await Ink.ask({ title: 'Remove the voice?', text: `Frees ${size(v.diskBytes)}. Audio already made stays. To use Phonon again, you’ll need to download it.`, go: 'Remove', danger: true })) return;
            api('RemoveVoices').then((x) => { got.voices = x; Ink.emit('got'); say('Voice removed'); }, oops);
          },
        }].concat(v.program === false ? [{ box: 'This version can’t make audio', hint: 'The program that runs the voice isn’t included.', warn: true }] : []);
    }
    if (v.downloading) {
      const total = v.total || v.sizeBytes || 1;
      return [{ prog: `${size(v.done)} of ${size(total)}`, value: v.done / total, hint: 'Downloading the voice' }, { two: 'Voice pack', hint: 'Phonon', act: 'Cancel', stay: true, run: () => { api('CancelVoiceDownload').catch(oops); } }];
    }
    return (v.error ? [{ box: 'The voice didn’t download', hint: v.error, warn: true }] : []).concat([{
      two: 'Voice pack', hint: `Phonon · ${size(v.sizeBytes)}, downloaded once`, act: v.error ? 'Try again' : 'Download', stay: true,
      run: () => { got.voices = Object.assign({}, v, { downloading: true, error: '', done: 0 }); api('DownloadVoices').catch((e) => { got.voices = Object.assign({}, v, { error: e.message }); Ink.emit('got'); }); },
    }]);
  }
  function engineHint() {
    const e = got.engine;
    if (!e || (set().listenEngine || 'auto') !== 'auto') return '';
    return { live: 'This phone makes Phonon speech quickly, so Auto uses it.', ahead: 'This phone only just keeps up with Phonon, so the next chapters are made while you listen.', slow: 'This phone is too slow for Phonon, so Auto uses the phone’s voice.' }[e.tier]
      || 'Auto uses Phonon, or the phone’s voice on phones too slow for it.';
  }
  function clearAudio() {
    const u = got.audio || { books: [] };
    const done = (r, text) => { got.audio = r; Ink.emit('got'); say(text); };
    Ink.sheet({
      title: 'Clear audio', text: 'Audio is made again if you play those chapters. Your place stays.', cancel: 'Close',
      items: [{ menu: 'All books', hint: size(u.bytes), danger: true, run: () => api('ClearListeningAudio').then((r) => done(r, 'All audio cleared'), oops) }]
        .concat((u.books || []).map((b) => {
          const x = Ink.book('novel', b.slug), title = x ? x.title : b.slug;
          return { menu: title, hint: `${size(b.bytes)} · ${many(b.chapters, 'chapter')}${b.pinned ? ` · ${num(b.pinned)} for offline` : ''}`, danger: true, run: () => api('ClearBookAudio', b.slug).then((r) => done(r, `Audio cleared for ${title}`), oops) };
        })),
    });
  }
  const audioRow = () => ({ two: `Audio on this ${here}`, hint: got.audio ? (got.audio.chapters ? `${size(got.audio.bytes)} · ${many(got.audio.chapters, 'chapter')}` : 'None') : 'Checking…', act: got.audio && got.audio.chapters ? 'Clear…' : '', run: clearAudio });

  // ---- notifications
  // "Off" is one switch and what's muted is another, so older settings
  // (one switch for all of them) still mean what they did.
  const KINDS = ['muteNeeds', 'muteNew', 'muteDone'];
  const told = (key) => set().notify !== false && !set()[key];
  function tell(key) {
    const on = !told(key), patch = {};
    if (set().notify === false) KINDS.forEach((k) => { patch[k] = true; });
    patch[key] = !on;
    const after = Object.assign({}, set(), patch);
    patch.notify = KINDS.some((k) => !after[k]);
    if (!patch.notify) KINDS.forEach((k) => { patch[k] = false; });
    save(patch);
  }
  const blocked = () => { try { return !!(N && N.notificationsOn && !N.notificationsOn()); } catch (e) { return false; } };
  const NOTICES = [ // the first two and the last are only on phones
    ['Downloading a book', '84 of 140 · Pause all', 'Downloads'], ['Downloads paused', 'Resume all', 'Downloads'],
    ['A book needs you', 'A site asks you to verify', 'InkShelfs'], ['7 new chapters in 1 book', 'Open InkShelfs to see them', 'InkShelfs'],
    ['A book', '48 chapters saved', 'InkShelfs'], ['Ch. 103', 'Previous, back 15 s, Play, forward 30 s, next', 'the spoken line'],
  ];

  // ---- manga
  const MODES = [['strip', 'Long strip'], ['rtl', 'Right to left'], ['ltr', 'Left to right'], ['spread', 'Two pages']];
  Ink.MANGA_MODES = MODES;

  // ---- storage
  // A book's space, and what can be deleted from it.
  Ink.storageSheet = async (b) => {
    if (b.kind === 'manga') {
      try {
        const id = Ink.idOf(b), c = await Ink.detail(id), done = c.chapters.filter((x) => x.read && x.state === 'ok' && x.number !== c.place);
        Ink.sheet({
          title: 'Storage', text: c.title, cancel: 'Close',
          items: [{ info: 'Pages', hint: size(c.bytes) }].concat(done.length ? [{ menu: 'Delete chapters you’ve read…', hint: `${many(done.length, 'chapter')} · ${size(done.reduce((t, x) => t + x.bytes, 0))}`, danger: true, run: () => Ink.deleteChapters(id, done) }] : []),
        });
      } catch (e) { oops(e); }
      return;
    }
    let d, u;
    try { [d, u] = await Promise.all([Ink.detail(b.slug), api('GetListeningAudio').catch(() => null)]); } catch (e) { oops(e); return; }
    const audio = ((u && u.books) || []).find((x) => x.slug === b.slug);
    const read = d.chapters.filter((c) => c.read && c.state === 'ok' && c.number !== d.place);
    Ink.sheet({
      title: 'Storage', text: d.title, cancel: 'Close', items: [
        { info: 'Text', hint: size(Math.max(0, d.bytes - d.imageBytes)) }, { info: 'Images', hint: d.imageBytes ? size(d.imageBytes) : 'None' },
        (phone ? Ink.canListen() : true) && { info: 'Audio', hint: audio ? size(audio.bytes) : 'None' },
        read.length && { menu: 'Delete chapters you’ve read…', hint: many(read.length, 'chapter'), danger: true, run: () => Ink.deleteChapters(b.slug, read) },
        d.imageBytes > 0 && {
          menu: 'Delete images…', hint: size(d.imageBytes), danger: true, run: async () => {
            if (!await Ink.ask({ title: 'Delete this book’s images?', text: `Frees ${size(d.imageBytes)}. The text stays. Pictures inside chapters will be missing until you download everything again.`, go: 'Delete', danger: true })) return;
            api('DeleteImages', b.slug).then(() => { say('Images deleted'); Ink.changed(b.slug); }, oops);
          },
        },
        audio && { menu: 'Delete audio', hint: `${size(audio.bytes)}. It’s made again if you listen.`, danger: true, run: () => api('ClearBookAudio', b.slug).then((r) => { got.audio = r; Ink.emit('got'); say('Audio deleted'); }, oops) },
      ].filter(Boolean),
    });
  };
  const sum = (kind) => data.books.filter((b) => b.kind === kind).reduce((t, b) => t + (b.bytes || 0), 0);
  const bookRows = (kind) => data.books.filter((b) => b.kind === kind).sort((a, b) => (b.bytes || 0) - (a.bytes || 0))
    .map((b) => ({ menu: b.title, hint: `${size(b.bytes || 0)} · ${many(b.saved, 'saved chapter')}`, run: () => Ink.storageSheet(b) }));

  // ---- backup
  // What the page itself keeps: how text looks, what's hidden and so on.
  // Not what can be worked out again, or where you happened to be.
  const SKIP = new Set(['ink-lib', 'ink-hues', 'ink-at', 'ink-can-listen', 'ink-shelf', 'ink-hint', 'ink-hint-manga', 'ink-shared', 'ink-asked-notices']);
  function clientPrefs() {
    const out = {};
    for (let i = 0; i < localStorage.length; i++) {
      const k = localStorage.key(i);
      if (/^(na-reader|na-text|na-sort|na-kind|na-search-langs|ma-|ink-|lp-|na-listen|na-player)/.test(k) && !/na-last-/.test(k) && !SKIP.has(k)) out[k] = localStorage.getItem(k);
    }
    return out;
  }
  // Follows one backup or restore, and asks before stopping it.
  function working(restore) {
    const w = { done: 0, total: 0, on: true, stopped: false };
    w.off = Ink.hook('backup', (d) => { if (!!d.restore === restore) { w.done = d.done || 0; w.total = d.total || 0; Ink.emit('got'); } });
    w.end = () => { w.on = false; w.off(); };
    w.stop = async () => {
      if (!await Ink.ask({ title: restore ? 'Stop restoring?' : 'Stop the backup?', text: restore ? 'Everything goes back to how it was.' : 'The unfinished file is deleted.', cancel: 'Keep going', go: 'Stop', danger: true }) || !w.on) return;
      w.stopped = true;
      api('StopBackup').catch(oops);
    };
    return w;
  }
  function backupPage() {
    const o = { k: 'pick', novels: false, w: null, r: null, error: '' };
    const start = async () => {
      o.k = 'busy';
      const w = o.w = working(false);
      page.paint();
      try {
        const r = await api('BackupLibrary', { novelsOnly: o.novels, client: clientPrefs() });
        w.end();
        o.r = r;
        o.k = r ? 'done' : 'pick'; // closing Android's own Save window isn't a problem
      } catch (e) {
        w.end();
        if (w.stopped) { say('Backup stopped. No unfinished file was kept.'); page.close(); return; }
        o.error = e.message;
        o.k = 'fail';
      }
      page.paint();
    };
    const page = Ink.listPage(() => {
      const z = got.sizes;
      if (o.k === 'busy') return { title: 'Backing up', text: 'Downloads wait, and continue afterwards. Keep InkShelfs open.', items: [{ prog: o.w.total ? `${Math.floor((100 * o.w.done) / o.w.total)}%` : 'Starting…', value: o.w.total ? o.w.done / o.w.total : 0, hint: 'Then the file is checked' }], cancel: 'Cancel', no: o.w.stop };
      if (o.k === 'done') {
        const r = o.r;
        return {
          title: 'Backup saved', text: 'The file was checked and is complete.', cancel: 'Done', go: r.uri ? 'Share' : !phone && r.path ? 'Show in folder' : '',
          run: () => (r.uri ? api('ShareFile', r.uri, r.mime, r.fileName || '') : api('ShowFileInFolder', r.path)).catch(oops),
          items: [{ info: r.fileName || 'Backup', hint: [r.sizeMb || size(r.bytes), o.novels ? 'Novels only' : 'Everything', r.path === 'Downloads' ? 'In Downloads' : ''].filter(Boolean).join(' · ') }, { info: 'Not included', hint: 'Voice packs, made audio, logs and website sign-ins' }],
        };
      }
      if (o.k === 'fail') {
        return { title: 'The backup didn’t finish', text: `${o.error} The unfinished file was deleted.`, cancel: 'Close', go: 'Try again', run: start,
          items: (o.novels || !z || !z.manga ? [] : [{ menu: 'Back up novels only', hint: size(z.novels), run: () => { o.novels = true; o.k = 'pick'; } }]).concat([{ menu: 'Free up space', run: () => Ink.openSettings('Storage') }]) };
      }
      const all = z ? z.everything || z.novels : 0;
      return {
        title: 'Back up', text: 'Downloads wait while the backup is made. The file is checked before InkShelfs says it’s saved.', cancel: 'Cancel', go: 'Back up', idle: !z, run: start,
        items: (z && z.manga ? [{ radio: 'Everything', hint: `up to ${size(all)}`, on: !o.novels, run: () => { o.novels = false; } }, { radio: 'Novels only', hint: `up to ${size(z.novels)}`, on: o.novels, run: () => { o.novels = true; } }] : [{ info: 'Size', hint: z ? `Up to ${size(all)}` : 'Checking…' }])
          .concat([{ info: 'Includes', hint: `${o.novels || !(z && z.manga) ? 'Novels' : 'Novels, manga'}, covers, places, read marks, New labels, unfinished downloads and settings` }]),
      };
    }, { on: ['got'], step: () => { if (o.k !== 'busy') return false; o.w.stop(); return true; } });
    got.sizes = null;
    load('sizes', () => api('GetBackupSizes'));
    Ink.push(page);
  }
  async function restorePage() {
    const o = { k: 'sum', info: null, settings: false, w: null, r: null, error: '' };
    const choose = async () => {
      try {
        const info = await api('ChooseBackup');
        if (!info) return false; // cancelled
        o.info = info;
        o.k = info.room === false ? 'space' : 'sum';
        o.settings = !data.books.length && !!info.settings;
      } catch (e) { o.error = e.message; o.k = 'bad'; }
      return true;
    };
    if (!await choose()) return;
    const start = async () => {
      o.k = 'busy';
      const w = o.w = working(true);
      page.paint();
      try {
        const r = await api('RestoreBackup', o.info.path, { settings: o.settings });
        w.end();
        Object.keys((o.settings && r.client) || {}).forEach((k) => { try { localStorage.setItem(k, r.client[k]); } catch (e) { /* full */ } });
        o.r = r;
        o.k = 'done';
        Ink.load();
        if (o.settings) {
          api('GetSettings').then((s) => { data.settings = Object.assign({}, data.settings, s); store.set('na-settings', data.settings); store.put('na-theme', s.theme); Ink.applyTheme(); Ink.rereadText(); Ink.emit('settings'); }).catch(() => {});
        }
      } catch (e) {
        w.end();
        if (w.stopped) { say('Restore stopped. Nothing was changed.'); page.close(); return; }
        o.error = `${e.message} Nothing was changed.`;
        o.k = 'fail';
      }
      page.paint();
    };
    const page = Ink.listPage(() => {
      const i = o.info || {}, again = async () => { await choose(); page.paint(); };
      if (o.k === 'busy') return { title: 'Restoring', text: 'If this stops early, everything goes back to how it was. Keep InkShelfs open.', items: [{ prog: o.w.total ? `${Math.floor((100 * o.w.done) / o.w.total)}%` : 'Starting…', value: o.w.total ? o.w.done / o.w.total : 0, hint: 'Restored downloads stay paused' }], cancel: 'Cancel', no: o.w.stop };
      if (o.k === 'bad') return { title: 'This backup can’t be used', text: `${o.error} Nothing was changed.`, items: [], cancel: 'Close', go: 'Choose another file', run: again };
      if (o.k === 'space') return { title: 'There isn’t enough space', text: `Restoring this backup needs up to ${i.sizeMb || size(i.bytes)}. Nothing was changed.`, items: [{ menu: 'Free up space', run: () => Ink.openSettings('Storage') }], cancel: 'Close', go: 'Choose another file', run: again };
      if (o.k === 'fail') return { title: 'The restore didn’t finish', text: o.error, items: [], cancel: 'Close', go: 'Try again', run: start };
      if (o.k === 'done') {
        const r = o.r, skipped = r.skipped || [];
        return {
          title: 'Restore finished', cancel: 'Done', items: [
            { info: 'Added', hint: r.added ? many(r.added, 'book') : 'None' }, r.merged && { info: 'Merged with yours', hint: many(r.merged, 'book') },
            r.chapters && { info: 'Missing chapters added', hint: num(r.chapters) }, { info: 'Downloads', hint: 'Any that were restored are paused' },
            ...skipped.map((x) => ({ box: 'Skipped', hint: x, warn: true }))].filter(Boolean),
        };
      }
      const made = Date.parse(i.createdAt) ? new Date(i.createdAt).toLocaleDateString('en-GB', { day: 'numeric', month: 'long', year: 'numeric' }) : '';
      return {
        title: 'Restore this backup?', text: `${[made, i.sizeMb || size(i.bytes)].filter(Boolean).join(' · ')}. The file is complete, and there’s enough space. Nothing has changed yet.`,
        cancel: 'Cancel', go: 'Restore', run: start, items: [
          i.novelsOnly && { box: 'Novels only', hint: 'This backup has no manga.', warn: true },
          i.noManga && { box: 'Only the novels are restored', hint: 'This backup has manga too, but this device can’t show it.', warn: true },
          { info: 'In the backup', hint: [many(i.novels || 0, 'novel'), i.manga ? `${num(i.manga)} manga` : ''].filter(Boolean).join(' and ') },
          { info: 'New books', hint: i.newHere ? num(i.newHere) : 'None' },
          i.merged && { info: 'Merged with yours', hint: `${many(i.merged, 'book')}. Your saved chapters stay, missing ones are added, and your most recent place is used.` },
          { info: 'Unfinished downloads', hint: 'They stay paused' },
          i.settings && { sw: 'Use settings from backup', on: o.settings, run: () => { o.settings = !o.settings; } }].filter(Boolean),
      };
    }, { on: ['got'], step: () => { if (o.k !== 'busy') return false; o.w.stop(); return true; } });
    Ink.push(page);
  }
  Ink.openRestore = restorePage;
  Ink.on('start', () => { Ink.fromApp('backup', (d) => Ink.emit('backup', d)); });

  // ---- the sections
  const textPage = (title, text, file) => {
    let body = text || '';
    const page = Ink.listPage(() => ({ title, items: [{ say: body || 'Loading…' }] }));
    Ink.push(page);
    if (file) fetch(file).then((r) => (r.ok ? r.text() : Promise.reject())).then((t) => { body = t; page.paint(); }, () => { body = 'This couldn’t be opened.'; page.paint(); });
  };
  const licences = () => Ink.push(Ink.listPage(() => ({
    title: 'Licences', text: 'InkShelfs includes work by other people. These are the terms they share it under.', items: [
      { menu: 'Newsreader', hint: 'Font · SIL Open Font License 1.1', run: () => textPage('Newsreader', '', 'ui/fonts/Newsreader-LICENSE.txt') },
      { menu: 'Inter', hint: 'Font · SIL Open Font License 1.1', run: () => textPage('Inter', '', 'ui/fonts/Inter-LICENSE.txt') },
      ...(phone ? [
        { info: 'Phonon’s runtime (xn-ptts)', hint: 'MIT or Apache License 2.0' },
        { info: 'AndroidX and Media3', hint: 'Apache License 2.0' },
      ] : [{ menu: 'Listening', hint: 'Voices and the program that runs them', run: () => textPage('Listening', '', 'ui/notices.txt') }])],
  })));
  const OPEN = [['both', 'On'], ['novels', 'Novels only'], ['manga', 'Manga only'], ['off', 'Off']];
  const SECTIONS = {
    Appearance: ['Style and theme', () => [
      { seg: 'Style', value: Ink.store.text('ink-style') === 'paper' ? 'paper' : 'midnight', opts: [['midnight', 'Midnight'], ['paper', 'Paper']], pick: (v) => { Ink.store.put('ink-style', v); Ink.applyTheme(); Ink.emit('settings'); }, hint: 'Midnight is blue-black and gold. Paper is black and white, like a printed book.' },
      { seg: 'Theme', value: set().theme || 'system', opts: [['light', 'Light'], ['sepia', 'Sepia'], ['dark', 'Dark'], ['system', 'System']], pick: (v) => save({ theme: v }), hint: Ink.readerTheme() ? `The reader is set to ${Ink.readerTheme()}. You can change that in Reading.` : 'The reader uses the same theme.' }]],
    Reading: ['Font, text size and manga mode', () => [{ head: 'Novels' }].concat(Ink.readingRows(), [
      { say: 'The rain had stopped by the time she reached the old bookshop. She pushed the door open, and the bell above it rang once.', style: Ink.readingStyle() },
      got.manga && { head: 'Manga' },
      got.manga && { seg: 'Starting mode', value: got.manga.readMode, opts: MODES, pick: (v) => saveManga({ readMode: v }), hint: 'Each series remembers its own choice.' }].filter(Boolean))],
    Listening: ['Voices, pauses and audio', () => [
      { head: 'Voice' },
      phone && got.engine && { seg: 'Voice engine', value: set().listenEngine || 'auto', hint: engineHint(), pick: (v) => save({ listenEngine: v }), opts: [['auto', 'Auto'], ['phonon', 'Phonon']].concat(got.engine.hasSystem ? [['system', 'Phone’s voice']] : []) },
      ...voiceRows(),
      { head: 'How it reads' },
      choice('listenPauses', 'Pauses', [['short', 'Short'], ['normal', 'Normal'], ['long', 'Long']], 'Changing this makes audio again. Your place stays.'),
      choice('listenCast', 'Who speaks', [['narrator', 'Narrator only'], ['system', 'Narrator + System'], ['full', 'Full cast']], 'Full cast gives characters their own voices, with Phonon.'),
      choice('listenSound', 'System sound', [['clean', 'Clean'], ['speaker', 'Speaker'], ['room', 'Room']]),
      choice('listenBoxes', 'System boxes', [['auto', 'Auto'], ['full', 'All lines'], ['first', 'First line'], ['skip', 'Skip']], 'Auto shortens long boxes. The page always shows the whole box.'),
      choice('listenNotes', 'Author’s notes', [['auto', 'Auto'], ['read', 'Read'], ['end', 'At the end'], ['skip', 'Skip']], 'Auto skips notes that repeat earlier ones.'),
      choice('listenChime', 'Box chime', [['off', 'Off'], ['subtle', 'Subtle'], ['game', 'Game']], 'Plays when a box is shortened or skipped.'),
      { head: 'Audio storage' },
      choice('listenChapters', 'Keep audio for', [[5, '5'], [10, '10'], [20, '20'], [50, '50']], 'Chapters. Older audio is made again if you play it.'),
      choice('listenMB', 'Use at most', [[250, '250 MB'], [500, '500 MB'], [1000, '1 GB'], [2000, '2 GB']], 'The chapter playing and the next one are always kept.'),
      audioRow()].filter(Boolean)],
    Downloads: [phone ? 'Wi-Fi, speed and images' : 'Speed and images', () => [
      phone && flip('wifiOnly', 'Only on Wi-Fi', 'For novels, manga and voices. Searches and checks for new chapters can still use mobile data.'),
      { head: 'Novels' },
      choice('speed', 'Speed', [['gentle', 'Gentle'], ['balanced', 'Balanced'], ['fast', 'Fast']], 'Gentle is easiest on the site.'),
      flip('keepImages', 'Keep images for new novels', 'You can change this for each novel you add'),
      ...(got.manga ? [{ head: 'Manga' },
        { step: 'Chapters at once', value: got.manga.chapterWorkers, less: () => saveManga({ chapterWorkers: clamp(got.manga.chapterWorkers - 1, 1, 4) }), plus: () => saveManga({ chapterWorkers: clamp(got.manga.chapterWorkers + 1, 1, 4) }) },
        { seg: 'Pages at once in each chapter', value: got.manga.pageWorkers, opts: [[2, '2'], [4, '4'], [6, '6'], [8, '8']], pick: (v) => saveManga({ pageWorkers: v }), hint: 'More is faster, but busier for the site.' }] : [])].filter(Boolean)],
    Updates: ['Checking for new chapters', () => {
      const a = !!set().updateOnOpen, m = got.manga, both = !!(m && m.checkOnOpen);
      const pick = (v) => { save({ updateOnOpen: v === 'both' || v === 'novels' }); if (m) saveManga({ checkOnOpen: v === 'both' || v === 'manga' }); };
      return [
        { seg: 'Check when the app opens', value: m ? (a && both ? 'both' : a ? 'novels' : both ? 'manga' : 'off') : a ? 'both' : 'off', opts: m ? OPEN : [OPEN[0], OPEN[3]], pick, hint: 'At most every 12 hours. Completed books are skipped.' },
        flip('keepUpNew', 'Keep new novels up to date', 'Off at first if you choose a limited range. You can change it for each book.'),
        m && { sw: 'Keep new manga up to date', hint: 'You can change it for each series', on: m.autoDownloadNew, run: () => saveManga({ autoDownloadNew: !m.autoDownloadNew }) }].filter(Boolean);
    }],
    Notifications: ['What InkShelfs tells you', () => [
      { sw: 'A site needs you', on: told('muteNeeds'), run: () => tell('muteNeeds') },
      { sw: 'New chapters', on: told('muteNew'), run: () => tell('muteNew') },
      { sw: 'Finished downloads', on: told('muteDone'), run: () => tell('muteDone') },
      { sw: 'Sound when a download finishes', hint: 'Never plays for problems', on: set().chime !== false, run: () => save({ chime: set().chime === false }) },
      blocked() && set().notify !== false && { box: 'Android is blocking notifications', hint: 'These choices won’t work until you allow them.', warn: true, act: 'Open Android settings', stay: true, run: () => N.openNotificationSettings() },
      { menu: 'See what each one says', run: () => Ink.push(Ink.listPage(() => ({ title: 'Notifications', text: phone ? 'What each one says, and what opens when you tap it.' : 'What each one says. They come when you’re using another window.',
        items: (phone ? NOTICES : NOTICES.slice(2, 5)).map((x) => ({ info: x[0], hint: phone ? `${x[1]} · Opens ${x[2]}` : x[1] })) }))) }].filter(Boolean)],
    Storage: ['Novels, manga and audio', () => {
      const novels = bookRows('novel'), comics = bookRows('manga');
      return [{ info: 'Novels', hint: size(sum('novel')) }, comics.length && { info: 'Manga', hint: size(sum('manga')) }, (Ink.canListen() || !phone) && audioRow(),
        Ink.desktop && { menu: 'Open the novels folder', run: () => api('OpenLibraryFolder').catch(oops) },
        Ink.desktop && comics.length && { menu: 'Open the manga folder', run: () => manga('OpenFolder', '').catch(oops) },
        ...(novels.length ? [{ head: 'Novels' }] : []), ...novels, ...(comics.length ? [{ head: 'Manga' }] : []), ...comics].filter(Boolean);
    }],
    Backup: ['Back up or restore', () => [
      { menu: 'Back up…', hint: 'Novels, manga, places, unfinished downloads and settings', run: backupPage },
      { menu: 'Restore…', hint: 'You’ll see what’s in the backup before anything changes', run: restorePage }]],
    About: ['Version and supported sites', () => [
      { info: 'InkShelfs', hint: (() => { try { return (N && N.appVersion && N.appVersion()) || 'For Windows'; } catch (e) { return ''; } })() },
      { menu: 'Supported sites', hint: 'Novels and manga', run: () => Ink.openSites() },
      Ink.desktop && { menu: 'Keyboard shortcuts', hint: 'Reading, listening and moving around', run: () => Ink.showKeys() },
      { menu: 'Fair use', run: () => textPage('Fair use', 'For keeping a personal offline copy of stories you read. Please don’t redistribute chapters, and support the authors and translators where you can.') },
      { menu: 'Licences', run: licences }].filter(Boolean)],
  };

  Ink.openSettings = (name) => {
    ['full', 'reader', 'manga'].forEach((k) => { const l = Ink.layer(k); if (l) l.back(); });
    refresh();
    if (Ink.wide()) {
      const here1 = Ink.topPage();
      if (here1 && here1.pick) { if (name) here1.pick(name); return; }
      Ink.push(bothPage(name || 'Appearance'));
      return;
    }
    if (name) {
      const open = Ink.findPage((p) => p.as && p.as.kind === 'settings' && p.as.name === name);
      if (!open) Ink.push(section(name));
      return;
    }
    Ink.push(allPage());
  };
  const names = () => Object.keys(SECTIONS).filter((k) => k !== 'Listening' || Ink.canListen() || !phone);
  const section = (name) => Ink.listPage(() => ({ title: name, items: SECTIONS[name][1]() }), { as: { kind: 'settings', name }, on: ['settings', 'got', 'books', 'text'] });
  const allPage = () => Ink.listPage(() => ({
    title: 'Settings', items: names().map((k) => ({ menu: k, hint: SECTIONS[k][0], run: () => Ink.openSettings(k) })),
  }), { as: { kind: 'settings', name: '' } });
  // In a wide window the sections are beside what's in them.
  function bothPage(name) {
    const root = Ink.el('<section class="page set" aria-label="Settings"><nav class="set-names" aria-label="Settings"><h1>Settings</h1></nav><div class="set-in"></div></section>');
    const nav = Ink.$('.set-names', root), box = Ink.$('.set-in', root);
    let now = null;
    const page = {
      el: root, name: 'settings', as: { kind: 'settings', name },
      pick(to) {
        if (!SECTIONS[to] || (now && page.as.name === to)) return;
        if (now) { now.el.remove(); now.gone(); }
        page.as.name = to;
        now = section(to);
        box.replaceChildren(now.el);
        Ink.$$('button', nav).forEach((b) => Ink.attr(b, 'aria-current', b.dataset.k === to ? 'page' : null));
        Ink.remember();
      },
      shown: () => { if (now) now.paint(); },
      gone: () => { if (now) now.gone(); },
    };
    names().forEach((k) => nav.appendChild(Ink.el(`<button type="button" data-do="section" data-k="${k}">${k}</button>`)));
    Ink.taps(nav, { section: (b) => page.pick(b.dataset.k) });
    page.pick(names().includes(name) ? name : 'Appearance');
    return page;
  }
  // What's open stays open when the window changes.
  Ink.on('wide', (wide) => {
    let changed = false;
    Object.keys(Ink.stacks).forEach((t) => {
      const l = Ink.stacks[t], at = l.findIndex((p) => p.as && p.as.kind === 'settings');
      if (at < 0) return;
      let n = 1;
      while (l[at + n] && l[at + n].as && l[at + n].as.kind === 'settings') n += 1;
      const name = l[at + n - 1].as.name;
      Ink.swapPages(t, at, n, wide ? [bothPage(name || 'Appearance')] : [allPage()].concat(name ? [section(name)] : []));
      changed = true;
    });
    if (changed) Ink.showTop();
  });
  document.addEventListener('visibilitychange', () => { if (!document.hidden) Ink.emit('got'); }); // back from Android's settings
})();
