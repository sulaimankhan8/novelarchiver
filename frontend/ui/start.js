// Shows the first screen, once every part is ready.
(function () {
  'use strict';
  const q = new URLSearchParams(location.search), at = Ink.store.get('ink-at', null);
  // A reload shouldn't open it all again.
  if (location.search) history.replaceState(null, '', location.pathname);

  Ink.applyTheme();
  // So the first chapter doesn't open with another font, or with its
  // italics missing.
  if (document.fonts && document.fonts.load) ['400 22px Newsreader', 'italic 400 22px Newsreader', '500 23px Newsreader', '400 15px Inter'].forEach((f) => document.fonts.load(f).catch(() => {}));
  Ink.emit('start');
  Ink.showTop();

  const [slug, n] = (q.get('open') || '').split('/');
  if (slug && +n > 0) {
    window.__inkOpen(slug, +n);
  } else if (at && (q.get('restored') === '1' || q.get('back') === '1')) {
    // Android closed the app while it was in the background: open what was
    // there.
    Object.keys(at.pages || {}).forEach((t) => {
      if (!Ink.stacks[t] || !(at.pages[t] || []).length) return;
      Ink.goTab(t, true);
      at.pages[t].forEach((p) => { if (p.kind === 'settings') Ink.openSettings(p.name); else if (p.kind === 'sites') Ink.openSites(); else Ink.openBook(p.kind, p.slug); });
    });
    if (Ink.stacks[at.tab] && Ink.tab() !== at.tab) Ink.goTab(at.tab);
    if (at.reader && at.reader.key) Ink.look(at.reader.slug, at.reader.key);
    else if (at.reader && at.reader.number) Ink.read(at.reader.slug, at.reader.number);
  }
  Ink.remembering();
  window.__inkShare();
})();
