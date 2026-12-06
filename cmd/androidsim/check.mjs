// Screenshots and layout-shift checks of the new screens, in a headless
// Edge (or Chrome) with no window, against a running simulator:
//
//   go run ./cmd/androidsim -root <folder>          (in another terminal)
//   node cmd/androidsim/check.mjs shots <outDir> midnight:dark:library paper:light:book ...
//   node cmd/androidsim/check.mjs shifts library book bookjob manga discover ...
//
// shots: style:theme:screen (screens in shot.html). shifts: one line of JSON
// per screen (shifts.html): its total layout shift and what moved.
// Options (environment): PORT (34145), WIDE=1 for a 1280x800 desktop window
// (run the simulator with -desktop), CPU=4 to slow the CPU like a budget phone.
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

const [, , mode, ...rest] = process.argv;
if (mode !== 'shots' && mode !== 'shifts') { console.error('usage: check.mjs shots <outDir> style:theme:screen ... | shifts <screen> ...'); process.exit(2); }
const port = +(process.env.PORT || 34145), wide = !!process.env.WIDE;
const [w, h, scale] = wide ? [1280, 800, 1] : [375, 812, 2];
const browser = [
  'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe',
  'C:/Program Files/Microsoft/Edge/Application/msedge.exe',
  'C:/Program Files/Google/Chrome/Application/chrome.exe',
].find((p) => fs.existsSync(p));
if (!browser) { console.error('no Edge or Chrome found'); process.exit(2); }
// Its own profile, so it never touches (or waits for) a browser you have open.
const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'inkshelfs-check-'));
const debug = 9400 + Math.floor(Math.random() * 400);
const proc = spawn(browser, ['--headless=new', '--disable-gpu', '--hide-scrollbars', '--mute-audio', `--remote-debugging-port=${debug}`, `--user-data-dir=${profile}`, 'about:blank'], { stdio: 'ignore' });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const done = (code) => { try { proc.kill(); } catch {} setTimeout(() => { try { fs.rmSync(profile, { recursive: true, force: true }); } catch {} process.exit(code); }, 500); };

let targets = [];
for (let i = 0; i < 60 && !targets.some((t) => t.type === 'page'); i++) { try { targets = await (await fetch(`http://127.0.0.1:${debug}/json`)).json(); } catch {} await sleep(500); }
const page = targets.find((t) => t.type === 'page');
if (!page) { console.error('the browser did not start'); done(1); }
const ws = new WebSocket(page.webSocketDebuggerUrl);
await new Promise((r) => { ws.onopen = r; });
let id = 0; const waiting = new Map();
ws.onmessage = (m) => { const d = JSON.parse(m.data); if (waiting.has(d.id)) { waiting.get(d.id)(d.result); waiting.delete(d.id); } };
const send = (method, params = {}) => new Promise((r) => { const i = ++id; waiting.set(i, r); ws.send(JSON.stringify({ id: i, method, params })); });
const value = async (expr) => { const r = await send('Runtime.evaluate', { expression: expr, returnByValue: true }); return r && r.result && r.result.value; };
await send('Emulation.setDeviceMetricsOverride', { width: w, height: h, deviceScaleFactor: scale, mobile: !wide });
if (!wide) await send('Emulation.setTouchEmulationEnabled', { enabled: true });
await send('Emulation.setCPUThrottlingRate', { rate: +(process.env.CPU || 1) });

if (mode === 'shots') {
  const [out, ...combos] = rest;
  fs.mkdirSync(out, { recursive: true });
  for (const c of combos) {
    const [style, theme, screen] = c.split(':');
    await send('Page.navigate', { url: `http://localhost:${port}/__shot.html?style=${style}&theme=${theme}&screen=${screen}` });
    let ready = false;
    for (let i = 0; i < 120 && !ready; i++) { await sleep(250); ready = (await value('document.title')) === 'ready'; }
    const shot = await send('Page.captureScreenshot', { format: 'png', clip: { x: 0, y: 0, width: w, height: h, scale: 1 } });
    const file = path.join(out, `${style}-${theme}-${screen}${wide ? '-wide' : ''}.png`);
    fs.writeFileSync(file, Buffer.from(shot.data, 'base64'));
    console.log(ready ? 'ok  ' : 'LATE', file);
  }
} else {
  for (const screen of rest) {
    await send('Page.navigate', { url: `http://localhost:${port}/__shifts.html?screen=${screen}` });
    let r = null;
    for (let i = 0; i < 200 && !r; i++) { await sleep(250); const v = await value('JSON.stringify(window.result)'); r = v && JSON.parse(v); }
    console.log(JSON.stringify(r || { screen, error: 'no result' }));
  }
}
ws.close();
done(0);
