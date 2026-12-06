// Runs the simulator's UI tests (uitest.js) in a headless Edge or Chrome, at
// phone size (WIDE=1: a 1280x800 desktop window, with the simulator run with
// -desktop). Make the test folder with testlib/make_root.py first.
//
//   node cmd/androidsim/uitest-run.mjs <port> <group> [group ...]
//
// "reload?restored=1" between groups reloads the page as Android does after
// it closed the app (place1 then place2, jump1 then jump2, comic1 then comic2).
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
const [, , port, ...groups] = process.argv;
const wide = !!process.env.WIDE;
const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'inkshelfs-uitest-'));
const debug = 9800 + Math.floor(Math.random() * 100);
const browser = ['C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe', 'C:/Program Files/Microsoft/Edge/Application/msedge.exe',
  'C:/Program Files/Google/Chrome/Application/chrome.exe'].find((p) => fs.existsSync(p));
if (!browser) { console.error('no Edge or Chrome found'); process.exit(2); }
const proc = spawn(browser, ['--headless=new', '--disable-gpu', '--mute-audio', '--autoplay-policy=no-user-gesture-required', `--remote-debugging-port=${debug}`, `--user-data-dir=${profile}`, 'about:blank'], { stdio: 'ignore' });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
let targets = [];
for (let i = 0; i < 60 && !targets.some((t) => t.type === 'page'); i++) { try { targets = await (await fetch(`http://127.0.0.1:${debug}/json`)).json(); } catch {} await sleep(500); }
const ws = new WebSocket(targets.find((t) => t.type === 'page').webSocketDebuggerUrl);
await new Promise((r) => { ws.onopen = r; });
let id = 0; const waiting = new Map();
ws.onmessage = (m) => { const d = JSON.parse(m.data); if (waiting.has(d.id)) { waiting.get(d.id)(d.result); waiting.delete(d.id); } };
const send = (method, params = {}) => new Promise((r) => { const i = ++id; waiting.set(i, r); ws.send(JSON.stringify({ id: i, method, params })); });
const evalv = async (expr, timeout = 1500000) => { const r = await send('Runtime.evaluate', { expression: expr, awaitPromise: true, returnByValue: true, timeout }); return r && (r.exceptionDetails ? 'EXCEPTION ' + JSON.stringify(r.exceptionDetails.exception && r.exceptionDetails.exception.description) : r.result && r.result.value); };
await send('Emulation.setDeviceMetricsOverride', wide ? { width: 1280, height: 800, deviceScaleFactor: 1, mobile: false } : { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
if (!wide) await send('Emulation.setTouchEmulationEnabled', { enabled: true });
const open = async (query = '') => {
  await send('Page.navigate', { url: `http://localhost:${port}/ui.html${query}` });
  for (let i = 0; i < 120; i++) { await sleep(250); if (await evalv('!!(window.Ink && Ink.data && Ink.data.loaded)', 5000)) break; }
  await sleep(1000);
  await evalv("import('/__test.js')");
};
await open();
for (const g of groups) {
  if (g.startsWith('reload')) { await open(g.slice(6)); continue; } // reload?restored=1
  const t0 = Date.now();
  const r = await evalv(`__test(${JSON.stringify(g)})`);
  console.log(`=== ${g} (${Math.round((Date.now() - t0) / 1000)} s)\n${r}`);
}
ws.close(); try { proc.kill(); } catch {}
setTimeout(() => { try { fs.rmSync(profile, { recursive: true, force: true }); } catch {} process.exit(0); }, 500);
