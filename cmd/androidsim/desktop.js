// Stands in for the desktop app (androidsim -desktop): the same screens and
// the same core, without the phone's parts.
//
// The simulator's voice is a tone, not silence, and here the page really
// plays it. So nothing in this page can be heard: every player is muted as
// soon as it's made and again before it plays, and refuses to play if it
// isn't muted.
(function () {
  'use strict';
  var proto = HTMLMediaElement.prototype, play = proto.play, muted = Object.getOwnPropertyDescriptor(proto, 'muted');
  Object.defineProperty(proto, 'muted', { configurable: false, get: muted.get, set: function () { muted.set.call(this, true); } });
  Object.defineProperty(proto, 'play', { configurable: false, writable: false, value: function () {
    muted.set.call(this, true);
    if (muted.get.call(this) !== true) return Promise.reject(new Error('not muted, so it wasn’t played'));
    return play.call(this);
  } });
  // Made by new Audio(), by createElement, or given a file some other way.
  var RealAudio = window.Audio, hush = function (a) { muted.set.call(a, true); return a; };
  function QuietAudio(src) { return hush(arguments.length ? new RealAudio(src) : new RealAudio()); }
  QuietAudio.prototype = RealAudio.prototype;
  Object.defineProperty(window, 'Audio', { configurable: false, writable: false, value: QuietAudio });
  var create = Document.prototype.createElement;
  Document.prototype.createElement = function () {
    var n = create.apply(this, arguments);
    return n instanceof HTMLMediaElement ? hush(n) : n;
  };
  ['src', 'srcObject', 'autoplay'].forEach(function (name) {
    var d = Object.getOwnPropertyDescriptor(proto, name);
    Object.defineProperty(proto, name, { configurable: false, enumerable: d.enumerable, get: d.get, set: function (v) { hush(this); d.set.call(this, v); } });
  });
  Object.defineProperty(window, 'AudioContext', { configurable: false, value: undefined });
  Object.defineProperty(window, 'webkitAudioContext', { configurable: false, value: undefined });
  Object.defineProperty(window, 'speechSynthesis', { configurable: false, value: undefined });
  window.__silent = true;

  var listeners = {}, did = window.__did = [];
  // Things only Windows can do. What was asked for is kept for the tests.
  var WINDOWS = ['ShowNovelFolder', 'OpenLibraryFolder', 'ShowFileInFolder', 'OpenExternalURL', 'AskBeforeClosing', 'ClosingShown', 'CloseApp', 'Notify',
    'Manga.OpenFolder'];
  function call(method, args) {
    if (WINDOWS.indexOf(method) >= 0) { did.push([method].concat(args)); return Promise.resolve(null); }
    return fetch('/__call', { method: 'POST', body: JSON.stringify({ method: method, args: JSON.stringify(args) }) })
      .then(function (r) { return r.json(); })
      .then(function (o) {
        if (!o.ok) throw String(o.payload); // as Wails does
        return o.payload ? JSON.parse(o.payload) : null;
      });
  }
  function group(prefix) {
    return new Proxy({}, { get: function (_, m) {
      if (typeof m !== 'string' || m === 'then' || m === 'toJSON') return undefined;
      if (m === 'GetListenEngine') return undefined; // the phone's own
      return function () { return call(prefix + m, Array.prototype.slice.call(arguments)); };
    } });
  }
  window.go = { main: { App: group(''), MangaApp: group('Manga.') } };
  window.runtime = {
    EventsOn: function (name, fn) { (listeners[name] = listeners[name] || []).push(fn); },
    BrowserOpenURL: function (u) { did.push(['BrowserOpenURL', u]); },
  };
  window.__emit = function (name, data) { (listeners[name] || []).forEach(function (f) { f(data); }); };
  new EventSource('/__events').onmessage = function (e) {
    var m = JSON.parse(e.data), d = m.payload;
    try { d = JSON.parse(d); } catch (x) { /* text */ }
    window.__emit(m.event, d);
  };
})();
