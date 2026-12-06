// Screenshots for the download page, in a headless Edge (no window), from
// the simulator running the showcase library (testlib/make_showcase.py):
//
//   python -I cmd/androidsim/testlib/make_showcase.py <folder>
//   python -I cmd/androidsim/testlib/make_showcase.py --site
//   go run ./cmd/androidsim -root <folder> -port 34160            (phone shots)
//   go run ./cmd/androidsim -root <folder> -port 34161 -desktop   (desk- shots)
//   node cmd/androidsim/showcase.mjs <outDir> phone-library desk-novel ...
//
// Take phone-download-dark last: it downloads a made-up novel into the library.
// The reader shots move your place in The Ninth Lantern to chapter 3.
//
// Phone shots are 1170x2532 (390x844 at 3x); desktop ones 1600x1000 (1280x800 at 1.25x).
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

const PHONE = { port: 34160, w: 390, h: 844, scale: 3, mobile: true };
const DESK = { port: 34161, w: 1280, h: 800, scale: 1.25, mobile: false };
const lib = 'await waitFor(() => Ink.data.books && Ink.data.books.length > 8);';
const tap = 'const tap = (t) => { const b = [...document.querySelectorAll("button")].find((x) => x.offsetParent && x.textContent.trim().startsWith(t)); if (b) b.click(); return !!b; };';
const get = (slug) => `Ink.openLink('http://127.0.0.1:34201/novel/${slug}'); await sleep(4000); await waitFor(() => [...document.images].some((i) => i.offsetParent && i.complete && i.naturalWidth > 100)); await sleep(800); tap('Get'); await sleep(1500);`;
// Each shot: where, style and theme, then steps run in the app's page.
const SHOTS = {
  'phone-library': { ...PHONE, style: 'paper', theme: 'light', js: `${lib} Ink.goTab('library'); await sleep(1200);` },
  'phone-reader': { ...PHONE, style: 'paper', theme: 'light', js: `${lib} await Ink.read('the-ninth-lantern', 3); await sleep(1500); const x = document.querySelector('[data-do="drop-back"]'); if (x && x.offsetParent) x.click(); await sleep(800);` },
  'phone-reader-aa-dark': { ...PHONE, style: 'midnight', theme: 'dark', js: `${lib} await Ink.read('the-ninth-lantern', 3); await sleep(1200); const x = document.querySelector('[data-do="drop-back"]'); if (x && x.offsetParent) x.click(); await sleep(500); document.querySelector('[data-do="aa"]').click(); await sleep(1200);` },
  'phone-lookup': { ...PHONE, style: 'midnight', theme: 'light', js: `${lib} ${get('hollow-moon-inn')}` },
  'phone-download-dark': { ...PHONE, style: 'midnight', theme: 'dark', js: `${lib} ${get('small-hours')} tap('Download 1'); await sleep(9000); ${get('hollow-moon-inn')} tap('Download 1'); await sleep(1500); ${get('the-clockwork-garden')} tap('Download 2'); await sleep(1500); Ink.goTab('downloads'); await sleep(9000);` },
  'phone-manga-series': { ...PHONE, style: 'midnight', theme: 'dark', js: `${lib} Ink.openBook('manga', 'skyward-tide'); await sleep(2000);` },
  'desk-inkshelf-library': { ...DESK, style: 'midnight', theme: 'dark', js: `${lib} Ink.goTab('library'); await sleep(1500);` },
  'desk-novel': { ...DESK, style: 'midnight', theme: 'dark', js: `${lib} Ink.openBook('novel', 'the-ninth-lantern'); await sleep(2000);` },
  'desk-manga-series': { ...DESK, style: 'midnight', theme: 'dark', js: `${lib} Ink.openBook('manga', 'paper-foxes'); await sleep(2000);` },
  'desk-manga-reader': { ...DESK, style: 'midnight', theme: 'dark', js: `${lib} Ink.openBook('manga', 'paper-foxes'); await sleep(1500); await Ink.look('paper-foxes', 5); await sleep(2000); tap('Right to left'); await sleep(500); tap('Two pages'); await sleep(2500);` },
};
if (process.env.SHOTS_JSON) Object.assign(SHOTS, JSON.parse(fs.readFileSync(process.env.SHOTS_JSON, 'utf8')));

const [, , out, ...names] = process.argv;
if (!out || !names.length) { console.error('usage: showcase.mjs <outDir> ' + Object.keys(SHOTS).join(' ')); process.exit(2); }
const browser = [
  'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe',
  'C:/Program Files/Microsoft/Edge/Application/msedge.exe',
  'C:/Program Files/Google/Chrome/Application/chrome.exe',
].find((p) => fs.existsSync(p));
const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'inkshelfs-shots-'));
const debug = 9400 + Math.floor(Math.random() * 400);
const proc = spawn(browser, ['--headless=new', '--disable-gpu', '--hide-scrollbars', '--mute-audio', `--remote-debugging-port=${debug}`, `--user-data-dir=${profile}`, 'about:blank'], { stdio: 'ignore' });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const done = (code) => { try { proc.kill(); } catch {} setTimeout(() => { try { fs.rmSync(profile, { recursive: true, force: true }); } catch {} process.exit(code); }, 500); };

let targets = [];
for (let i = 0; i < 60 && !targets.some((t) => t.type === 'page'); i++) { try { targets = await (await fetch(`http://127.0.0.1:${debug}/json`)).json(); } catch {} await sleep(500); }
const ws = new WebSocket(targets.find((t) => t.type === 'page').webSocketDebuggerUrl);
await new Promise((r) => { ws.onopen = r; });
let id = 0; const waiting = new Map();
ws.onmessage = (m) => { const d = JSON.parse(m.data); if (waiting.has(d.id)) { waiting.get(d.id)(d.result || d.error); waiting.delete(d.id); } };
const send = (method, params = {}) => new Promise((r) => { const i = ++id; waiting.set(i, r); ws.send(JSON.stringify({ id: i, method, params })); });
const run = async (expr) => {
  const r = await Promise.race([send('Runtime.evaluate', { expression: expr, awaitPromise: true, returnByValue: true }), sleep(90000).then(() => ({ exceptionDetails: { text: 'timed out' } }))]);
  if (r && r.exceptionDetails) throw new Error(r.exceptionDetails.exception ? r.exceptionDetails.exception.description : r.exceptionDetails.text);
  return r && r.result && r.result.value;
};
fs.mkdirSync(out, { recursive: true });
let failed = 0;
for (const name of names) {
  const s = SHOTS[name];
  if (!s) { console.error('no such shot:', name); failed++; continue; }
  await send('Emulation.setDeviceMetricsOverride', { width: s.w, height: s.h, deviceScaleFactor: s.scale, mobile: s.mobile });
  await send('Emulation.setTouchEmulationEnabled', { enabled: s.mobile });
  await send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-reduced-motion', value: 'reduce' }] });
  await send('Page.navigate', { url: `http://localhost:${s.port}/ui.html` });
  await sleep(800);
  try {
    await run(`(async () => {
      const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
      const waitFor = async (f) => { for (let i = 0; i < 100 && !f(); i++) await sleep(150); };
      ${tap}
      await waitFor(() => window.Ink && Ink.data);
      localStorage.setItem('ink-style', ${JSON.stringify(s.style)});
      localStorage.setItem('ink-hint', '1'); localStorage.setItem('ink-hint-manga', '1');
      document.documentElement.dataset.style = ${JSON.stringify(s.style)};
      document.documentElement.dataset.theme = ${JSON.stringify(s.theme)};
      if (Ink.bars) Ink.bars();
      ${s.js}
      document.documentElement.dataset.theme = ${JSON.stringify(s.theme)};
      if (Ink.bars) Ink.bars();
      await sleep(600);
    })()`);
  } catch (e) { console.error(name, 'step failed:', e.message); failed++; }
  const shot = await send('Page.captureScreenshot', { format: 'png', captureBeyondViewport: false });
  const file = path.join(out, name + '.png');
  fs.writeFileSync(file, Buffer.from(shot.data, 'base64'));
  console.log('saved', file);
}
ws.close();
done(failed ? 1 : 0);
