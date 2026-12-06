"""Makes a library of invented books: 100 of them, one with 2,000 chapters.

    python -I make_library.py <folder>     (files go in <folder>/library)
"""
import json
import os
import random
import struct
import sys
import zlib

root = os.path.join(sys.argv[1], 'library')
R = random.Random(7)
A = ['The Salt', 'A Borrowed', 'The Last', 'Under the', 'The Ninth', 'A Quiet', 'The Broken', 'Beyond the', 'The Drowned', 'A Narrow', 'The Copper']
B = ['Stair', 'Lantern', 'Harbour', 'Archive', 'Bell', 'Tide', 'Map', 'Door', 'Witness', 'Garden', 'Bridge', 'Letter', 'Compass']
WORDS = ('the tide had gone out further than anyone in the harbour could remember and it left old streets shining behind it she stood on '
         'last dry step with her instruments wrapped below lay a city that appeared no chart printed lifetime could see doorways quite plainly '
         'brass hands of clock stones were slick green weed every sound made came back moment late as if someone next street repeating').split()


def sentence():
    w = [R.choice(WORDS) for _ in range(R.randint(6, 22))]
    if R.random() < .1:
        w[2] = '<em>' + w[2] + '</em>'
    return (w[0][0].upper() + w[0][1:] + ' ' + ' '.join(w[1:])) + R.choice(['.', '.', '.', '?', '!'])


def para():
    return '<p>' + ' '.join(sentence() for _ in range(R.randint(1, 6))) + '</p>'


def chapter(n, title, paras=0):
    out = ['<h1 class="ch-title">Chapter %d: %s</h1>' % (n, title)]
    for i in range(paras or R.randint(25, 60)):
        out.append(para())
        if i == 8:
            out.append('<p class="sys">[Status: Lv. 12]</p><p class="sys">[Strength +3]</p>')
        if i == 14:
            out.append('<hr>')
    return '\n'.join(out)


def png(w, h, hue):
    """A small, plain picture: two bands of colour."""
    import colorsys
    a = [int(255 * v) for v in colorsys.hsv_to_rgb(hue, .75, .55)]
    b = [int(255 * v) for v in colorsys.hsv_to_rgb((hue + .06) % 1, .5, .85)]
    rows = b''.join(b'\0' + bytes(a if y < h * .6 else b) * w for y in range(h))

    def part(kind, data):
        return struct.pack('>I', len(data)) + kind + data + struct.pack('>I', zlib.crc32(kind + data))
    return b'\x89PNG\r\n\x1a\n' + part(b'IHDR', struct.pack('>IIBBBBB', w, h, 8, 2, 0, 0, 0)) + part(b'IDAT', zlib.compress(rows, 6)) + part(b'IEND', b'')


def book(i):
    big = i == 0
    total = 2000 if big else R.randint(12, 60)
    title = 'The Long Cartographer' if big else '%s %s %d' % (R.choice(A), R.choice(B), i)
    slug = 'book-%03d' % i
    d = os.path.join(root, slug)
    os.makedirs(os.path.join(d, 'chapters'))
    chapters, read = [], []
    for n in range(1, total + 1):
        name = '%s %s' % (R.choice(A), R.choice(B))
        c = {'number': n, 'title': 'Chapter %d: %s' % (n, name), 'url': 'http://127.0.0.1:34200/x/%d/%d' % (i, n), 'file': n}
        if big and n == 450:
            c.update(state='gone')
        elif big and n in (452, 453):
            c.update(state='locked', locked=True)
        elif big and n > 1990:
            c.update(state='', new=True)
        elif big and n in (1200, 1201):
            c.update(state='failed', error='the site didn’t answer')
        else:
            c.update(state='ok', words=900)
            with open(os.path.join(d, 'chapters', '%04d.html' % n), 'w', encoding='utf-8', newline='\n') as f:
                if big and n == 120:
                    f.write('<h1 class="ch-title">Chapter 120: Short</h1><p>It was a short night.</p>')
                else:
                    f.write(chapter(n, name, 160 if big and n in (103, 429) else 0))
        chapters.append(c)
    b = {'slug': slug, 'siteId': 'localtales', 'siteName': 'Local Tales', 'url': 'http://127.0.0.1:34200/novel/z%d' % i, 'title': title,
         'author': 'Invented Author', 'description': 'An invented book, made to test long lists.\n\nIt has two paragraphs.',
         'status': 'Completed' if i == 1 else 'Ongoing', 'tocMode': 'list', 'chapters': chapters, 'schema': 2, 'nextId': total + 1, 'keepUp': False,
         'addedAt': '2026-10-%02dT10:00:00Z' % (1 + i % 28), 'updatedAt': '2026-11-%02dT10:%02d:00Z' % (1 + i % 28, i % 60), 'checkedAt': '2026-11-29T10:00:00Z'}
    if i % 3 == 0:
        b['coverFile'] = 'cover.png'
        with open(os.path.join(d, 'cover.png'), 'wb') as f:
            f.write(png(400, 600, i / 100))
    with open(os.path.join(d, 'book.json'), 'w', encoding='utf-8', newline='\n') as f:
        json.dump(b, f, ensure_ascii=False)
    if big or i % 4 == 1:
        at = 103 if big else total - 1 if i == 1 else max(1, total // 2)
        with open(os.path.join(d, 'reading.json'), 'w', encoding='utf-8') as f:
            json.dump({'chapter': at, 'file': at, 'at': '2026-11-%02dT12:00:00Z' % (30 if big else 1 + i % 28), 'read': list(range(1, at)), 'marked': True}, f)


if os.path.exists(root):
    sys.exit('%s is already there' % root)
for k in range(100):
    book(k)
print('made 100 books in', root)
