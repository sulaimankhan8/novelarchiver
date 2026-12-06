"""A made-up novel and manga site for trying InkShelfs against.

/__set?book=a&n=12      how many chapters a book has
/__delay?ms=500         wait before each chapter
/__log                  chapters asked for since the last /__log
"""
import struct
import time
import zlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

BOOKS = {'a': 12, 'b': 60}
COMIC = {'n': 4}
STATE = {'delay': 0.15}
LOG = []
GUARD = {'on': False, 'served': [], 'asked': 0}


def png(shade):
    w, h = 300, 420
    raw = b''.join(b'\0' + bytes([shade, 120, 160]) * w for _ in range(h))

    def chunk(t, d):
        return struct.pack('>I', len(d)) + t + d + struct.pack('>I', zlib.crc32(t + d))
    return b'\x89PNG\r\n\x1a\n' + chunk(b'IHDR', struct.pack('>IIBBBBB', w, h, 8, 2, 0, 0, 0)) + chunk(b'IDAT', zlib.compress(raw)) + chunk(b'IEND', b'')


class H(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def out(self, body, ctype='text/html; charset=utf-8', code=200):
        if isinstance(body, str):
            body = body.encode()
        self.send_response(code)
        self.send_header('Content-Type', ctype)
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        u = urlparse(self.path)
        q = {k: v[0] for k, v in parse_qs(u.query).items()}
        parts = [p for p in u.path.split('/') if p]
        if u.path == '/__set':
            if q.get('book') == 'comic':
                COMIC['n'] = int(q['n'])
            else:
                BOOKS[q['book']] = int(q['n'])
            return self.out('ok')
        if u.path == '/__delay':
            STATE['delay'] = int(q['ms']) / 1000
            return self.out('ok')
        if u.path == '/__log':
            body = '\n'.join(LOG)
            LOG.clear()
            return self.out(body or '(none)', 'text/plain')
        # A made-up site whose check is only a button on this page.
        if u.path == '/__guard':
            if 'on' in q:
                GUARD['on'] = q['on'] == '1'
            if 'clear' in q:
                GUARD['served'].clear()
                GUARD['asked'] = 0
            return self.out(','.join(GUARD['served']) + ' | on=%d asked=%d' % (GUARD['on'], GUARD['asked']), 'text/plain')
        if parts[:1] == ['guard']:
            if u.path == '/guard/__pass':
                GUARD['on'] = False
                return self.out('ok')
            if GUARD['on']:
                GUARD['asked'] += 1
                return self.out('<!doctype html><title>Just a moment...</title><meta name="viewport" content="width=device-width">'
                                '<body style="margin:0;font:20px sans-serif"><button style="width:100vw;height:100vh;border:0;background:#dfe9f5;font:inherit" '
                                'onclick="fetch(\'/guard/__pass\').then(() => location.reload())">A made-up check, for testing InkShelfs.<br><br>Tap to pass it.</button>', code=403)
            if len(parts) == 2:
                links = ''.join(f'<a href="/guard/{parts[1]}/c{i}">Chapter {i}: Part {i}</a>' for i in range(1, 11))
                return self.out(f'<title>Guarded</title><h1>The Guarded Tale</h1><p class="by">Test Writer</p><p class="status">Ongoing</p><div class="desc">For testing a check.</div><div id="list">{links}</div>')
            if len(parts) == 3:
                time.sleep(STATE['delay'])
                GUARD['served'].append(parts[2] + ':' + ('shown' if self.headers.get('Sec-Fetch-Dest') == 'document' else 'fetched'))
                text = ''.join(f'<p>{parts[2]}, paragraph {i}. ' + 'The gate stood open and the road went on. ' * 4 + '</p>' for i in range(1, 25))
                return self.out(f'<title>Guarded {parts[2]}</title><a class="up" href="/guard/{parts[1]}">up</a><div id="text">{text}</div>')
        if parts[:1] == ['img']:
            return self.out(png(40 + (hash(u.path) % 180)), 'image/png')
        if parts[:1] == ['comic']:
            name = parts[1] if len(parts) > 1 else 'test'
            count = {'strip': 40, 'pages': 30}.get(name, COMIC['n'])
            title = {'strip': 'Lanterns over Low Water', 'pages': 'The Ink Stair'}.get(name, 'Test Comic')
            links = ''.join(f'<a href="/page/{name}/c{i}">Chapter {i}</a>' for i in range(1, count + 1))
            return self.out(f'<h1>{title}</h1><div id="list">{links}</div>')
        if parts[:1] == ['page']:
            LOG.append(u.path)
            time.sleep(STATE['delay'])
            return self.out(''.join(f'<img class="page" src="/img/{'-'.join(parts[1:])}/{i}.png">' for i in range(4)))
        if len(parts) == 2 and parts[0] == 'novel' and parts[1] in BOOKS:
            b = parts[1]
            links = ''.join(f'<a href="/novel/{b}/c{i}">Chapter {i}: Part {i} of the tale</a>' for i in range(1, BOOKS[b] + 1))
            return self.out(f'<h1>The Tale of {b.upper()}</h1><p class="by">Test Writer</p><p class="status">Ongoing</p>'
                            f'<div class="desc">A short story for trying the app.</div><div id="list">{links}</div>')
        if len(parts) == 3 and parts[0] == 'novel' and parts[1] in BOOKS:
            n = int(parts[2][1:])
            LOG.append(u.path)
            time.sleep(STATE['delay'])
            if n > BOOKS[parts[1]]:
                return self.out('gone', code=404)
            text = ''.join(f'<p>Chapter {n}, paragraph {i}. ' + 'The road went on past the old mill and down to the river. ' * 4 + '</p>' for i in range(1, 31))
            return self.out(f'<a class="up" href="/novel/{parts[1]}">up</a><div id="text">{text}</div>')
        self.out('not found', code=404)


ThreadingHTTPServer(('127.0.0.1', 34200), H).serve_forever()
