// Desktop only: Quick open, keyboard shortcuts, and asking before the
// window closes.
(function () {
  'use strict';
  if (!Ink.desktop) return;
  const { $, $$, el, esc, attr, data, api, oops } = Ink;

  // ---- Quick open
  // It opens at once, as it's used with the keyboard.
  Ink.quickOpen = () => {
    if (Ink.layers.some((l) => l.quick)) return;
    // Readers close when something else is opened from here, not before.
    const leave = () => { for (let i = 0; i < 8 && Ink.layers.length; i++) Ink.back(); };
    const go = (k) => () => { leave(); Ink.goTab(k, true); };
    const places = Ink.TABS.map(([k, label]) => [label, go(k)]).concat([
      ['Settings', () => { leave(); Ink.openSettings(); }],
      ['Supported sites', () => { leave(); Ink.openSites(); }],
      ['Check all for new chapters', () => { go('updates')(); if (!data.checks) Ink.checkAll(); }],
      ['Keyboard shortcuts', () => Ink.showKeys()]]);
    let now = [], at = 0;
    const l = Ink.sheet({
      title: 'Quick open', dialog: true, cancel: 'Close',
      body(box, sheet) {
        const root = el(`<div class="quick"><input class="field square" type="text" role="combobox" aria-expanded="true" aria-controls="quick-list" aria-label="Book or place" placeholder="Book or place" autocomplete="off" spellcheck="false">
          <div class="scroll" id="quick-list" role="listbox" aria-label="Results"></div></div>`);
        const input = $('input', root), list = $('.scroll', root);
        function paint() {
          const q = input.value.trim().toLowerCase(), words = q.split(/\s+/).filter(Boolean);
          const has = (t) => words.every((w) => t.toLowerCase().includes(w));
          const books = data.books.filter((b) => has(`${b.title} ${b.author}`))
            .sort((a, b) => (q ? Number(b.title.toLowerCase().startsWith(q)) - Number(a.title.toLowerCase().startsWith(q)) : 0) || b.at - a.at).slice(0, q ? 30 : 8)
            .map((b) => ({ label: b.title, hint: b.kind === 'manga' ? 'Manga' : '', run: () => { leave(); Ink.openBook(b.kind, b.slug); } }));
          const to = places.filter((p) => has(p[0])).map((p) => ({ label: p[0], run: p[1] }));
          now = books.concat(to);
          at = Math.min(at, Math.max(0, now.length - 1));
          const row = (x, i) => `<div class="it go" role="option" id="quick-${i}" data-n="${i}" aria-selected="${i === at}"><span class="grow cut"><b>${esc(x.label)}</b></span><small>${esc(x.hint || '')}</small></div>`;
          list.innerHTML = (books.length ? `<h3 role="presentation">Books</h3>${books.map(row).join('')}` : '')
            + (to.length ? `<h3 role="presentation">Go to</h3>${to.map((x, i) => row(x, books.length + i)).join('')}` : '')
            + (now.length ? '' : '<p class="muted" role="status">Nothing matches</p>');
          attr(input, 'aria-activedescendant', now.length ? `quick-${at}` : null);
        }
        function move(by) {
          if (!now.length) return;
          at = (at + by + now.length) % now.length;
          $$('[role="option"]', list).forEach((n) => attr(n, 'aria-selected', String(+n.dataset.n === at)));
          attr(input, 'aria-activedescendant', `quick-${at}`);
          $(`#quick-${at}`, list).scrollIntoView({ block: 'nearest' });
        }
        const run = (i) => { const x = now[i]; if (x) { sheet.close(); x.run(); } };
        input.addEventListener('input', () => { at = 0; paint(); });
        input.addEventListener('keydown', (e) => {
          if (e.key === 'ArrowDown' || e.key === 'ArrowUp') move(e.key === 'ArrowDown' ? 1 : -1);
          else if (e.key === 'Enter' && !e.isComposing) run(at);
          else return;
          e.preventDefault();
        });
        // The box keeps the focus, so the keys go on working.
        list.addEventListener('mousedown', (e) => e.preventDefault());
        list.addEventListener('click', (e) => { const r = e.target.closest('[data-n]'); if (r) run(+r.dataset.n); });
        box.appendChild(root);
        paint();
      },
    });
    l.quick = true;
    l.el.classList.add('instant');
    $('input', l.el).focus();
  };

  // ---- the list of shortcuts
  const KEYS = [
    ['Everywhere', [['Quick open', 'Ctrl + K'], ['Find a title, or paste a link', '/'], ['Switch theme', 'T'], ['Show shortcuts', '?'], ['Back', 'Alt + ←'], ['Close', 'Esc']]],
    ['Reading a novel', [['Previous or next chapter', '← →'], ['Smaller or larger text', '− +'], ['Change font', 'F'], ['Open its page', 'H'], ['Start listening', 'L'], ['Back', 'Esc']]],
    ['Listening', [['Play or pause', 'Space or K'], ['Back 15 or forward 30 seconds', '← →'], ['Previous or next sentence', 'Shift + ← →'], ['Slower or faster', '[ ]'], ['Stop', 'L']]],
    ['Reading manga', [['Turn the page (chapter, in a strip)', '← →'], ['Next or previous page', 'Space, Page Up, Page Down'], ['Change mode', '1 2 3 4'], ['Zoom', 'Ctrl + wheel'], ['Back', 'Esc']]],
  ];
  Ink.showKeys = () => {
    if (Ink.layers.some((l) => l.keys)) return;
    const l = Ink.sheet({
      title: 'Keyboard shortcuts', text: 'While a novel is open, the listening keys come first when something is playing.', cancel: 'Close',
      items: [].concat(...KEYS.map(([name, list]) => [{ head: name }].concat(list.map(([label, k]) => ({ info: label, hint: k }))))),
    });
    l.keys = true;
  };

  // ---- the shortcuts
  const THEMES = ['dark', 'light', 'sepia'];
  function theme() {
    const now = document.documentElement.dataset.theme;
    Ink.saveSettings({ theme: THEMES[(THEMES.indexOf(now) + 1) % THEMES.length] });
  }
  function find() {
    if (Ink.tab() !== 'discover' || Ink.stacks.discover.length > 1) Ink.goTab('discover', true);
    const input = $('.dis-find input');
    if (input) { input.focus(); input.select(); }
  }
  function listen() {
    const r = Ink.layer('reader') && Ink.reading(), p = Ink.playing();
    if (p) { Ink.stopListening(); return; }
    if (r) { if (!r.waiting()) r.listen(); return; }
    const page = Ink.layers.length ? null : Ink.topPage(), b = page && page.as && page.as.kind === 'novel' && Ink.book('novel', page.as.slug);
    if (b && b.saved) Ink.listen(b.slug);
  }
  // Each returns whether it used the key.
  function listening(e, inNovel) {
    const k = e.key;
    if (k === '[' || k === ']') Ink.speedStep(k === ']' ? 1 : -1);
    else if (k === 'k' || k === 'K') Ink.togglePlay();
    else if (!inNovel) return false;
    else if (k === ' ') Ink.togglePlay();
    else if (k === 'ArrowLeft') { if (e.shiftKey) Ink.sentence(-1); else Ink.skip(-15000); } else if (k === 'ArrowRight') { if (e.shiftKey) Ink.sentence(1); else Ink.skip(30000); } else return false;
    return true;
  }
  function reading(e, r) {
    const k = e.key;
    if (e.shiftKey && k !== '+') return false;
    if (k === 'ArrowLeft' || k === 'ArrowRight') r.move(k === 'ArrowRight' ? 1 : -1);
    else if (k === '-' || k === '+' || k === '=') Ink.textStep(k === '-' ? -1 : 1);
    else if (k === 'f' || k === 'F') Ink.textFont();
    else if (k === 'h' || k === 'H') { const { slug } = r; r.close(); Ink.openBook('novel', slug); } else return false;
    return true;
  }
  addEventListener('keydown', (e) => {
    if (e.defaultPrevented || e.isComposing) return;
    const top = Ink.layers[Ink.layers.length - 1], sheet = !!top && top.name === 'sheet';
    if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'k') {
      e.preventDefault();
      if (sheet && top.quick) top.back(); else if (!sheet) Ink.quickOpen();
      return;
    }
    const t = e.target, box = t.closest && t.closest('input, textarea, select, [contenteditable]');
    if (e.ctrlKey || e.metaKey || e.altKey || sheet || box) return; // typing, or moving a slider
    const onButton = t.closest('button, a[href], [role="option"]'), r = top && top.name === 'reader' ? Ink.reading() : null;
    if ((e.key === ' ' || e.key === 'Enter') && onButton) return; // presses it
    const hold = e.repeat && !/^(Arrow|\[|\]|-|\+|=)/.test(e.key);
    if (hold) return;
    if (Ink.playing() && listening(e, !!r)) { e.preventDefault(); return; }
    if (r && reading(e, r)) { e.preventDefault(); return; }
    const k = e.key;
    if (k === '?') Ink.showKeys();
    else if (e.shiftKey) return;
    else if (k === 't' || k === 'T') theme();
    else if (k === 'l' || k === 'L') listen();
    else if (k === '/' && !Ink.layers.length) find();
    else return;
    e.preventDefault();
  });

  // ---- closing the window
  // While something's running, the app asks here. If this page can't, it
  // asks with Windows' own message.
  let closing = null;
  Ink.on('start', () => {
    Ink.fromApp('closing', async (asked) => {
      if (asked && Date.now() - asked > 1800) return; // Windows is asking, or has (closeWait in app.go)
      api('ClosingShown').catch(() => {});
      if (closing) return;
      closing = Ink.ask({ title: 'A download is running', text: 'If you close InkShelfs, it pauses and continues the next time you open it.', cancel: 'Keep open', go: 'Pause and close' });
      const ok = await closing;
      closing = null;
      if (ok) api('CloseApp').catch(oops);
    });
    api('AskBeforeClosing').catch(() => {}); // an older app asks by itself
  });
})();
