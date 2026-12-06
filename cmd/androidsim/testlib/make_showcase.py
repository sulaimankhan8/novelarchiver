"""Makes a small, good-looking library for the download page's screenshots.

    python -I cmd/androidsim/testlib/make_showcase.py <folder>
    python -I cmd/androidsim/testlib/make_showcase.py --site     (its made-up site, 127.0.0.1:34201)

Every title, author, cover, chapter and manga page is invented here, so the
pictures show nobody's real books or art. Needs Pillow. The folder must not
exist yet. Then: go run ./cmd/androidsim -root <folder> [-desktop], and
node cmd/androidsim/showcase.mjs (see its top).
"""
import io
import json
import math
import os
import random
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlparse

from PIL import Image, ImageDraw, ImageFilter, ImageFont

FONTS = 'C:/Windows/Fonts/'
R = random.Random(11)


def font(name, size):
    for n in (name, 'georgia.ttf', 'arial.ttf'):
        try:
            return ImageFont.truetype(FONTS + n, size)
        except OSError:
            pass
    return ImageFont.load_default(size=size)


def mix(a, b, t):
    return tuple(int(a[i] + (b[i] - a[i]) * t) for i in range(3))


def gradient(w, h, top, bottom):
    im = Image.new('RGB', (w, h))
    d = ImageDraw.Draw(im)
    for y in range(h):
        d.line((0, y, w, y), fill=mix(top, bottom, y / h))
    return im


def wrap(d, text, f, width):
    lines, line = [], ''
    for word in text.split():
        t = (line + ' ' + word).strip()
        if d.textlength(t, font=f) > width and line:
            lines.append(line)
            line = word
        else:
            line = t
    return lines + [line]


# --- covers ---------------------------------------------------------------

def cover(title, author, top, bottom, motif, ink=(250, 244, 230), at='top'):
    w, h = 600, 900
    im = gradient(w, h, top, bottom)
    d = ImageDraw.Draw(im, 'RGBA')
    rnd = random.Random(title)
    if motif == 'lanterns':
        for _ in range(60):
            x, y = rnd.randint(0, w), rnd.randint(0, h // 2)
            d.ellipse((x, y, x + 2, y + 2), fill=(255, 255, 255, 120))
        d.ellipse((390, 330, 510, 450), fill=(250, 226, 170, 255))
        d.polygon([(0, 760), (140, 700), (300, 740), (460, 690), (600, 730), (600, 900), (0, 900)], fill=(10, 16, 34, 255))
        for i in range(9):
            x, y = 70 + i * 55, 520 + int(40 * math.sin(i))
            d.line((x + 12, y - 40, x + 12, y), fill=(30, 30, 40, 255), width=2)
            d.rounded_rectangle((x, y, x + 24, y + 34), 6, fill=(255, 176, 80, 255) if i < 8 else (255, 225, 150, 255))
            g = Image.new('RGBA', (w, h))
            ImageDraw.Draw(g).ellipse((x - 18, y - 14, x + 42, y + 48), fill=(255, 170, 70, 70))
            im.paste(Image.alpha_composite(im.convert('RGBA'), g.filter(ImageFilter.GaussianBlur(10))).convert('RGB'))
            d = ImageDraw.Draw(im, 'RGBA')
        d.rectangle((268, 560, 282, 760), fill=(10, 16, 34, 255))
        d.ellipse((262, 532, 288, 560), fill=(10, 16, 34, 255))
    elif motif == 'towers':
        for i in range(9):
            x = 20 + i * 64
            top_y = rnd.randint(320, 620)
            d.rectangle((x, top_y, x + 52, h), fill=(255, 255, 255, 40 + i * 6), outline=(255, 255, 255, 90))
            for yy in range(top_y + 16, h, 28):
                d.line((x + 8, yy, x + 44, yy), fill=(255, 255, 255, 60))
    elif motif == 'dunes':
        d.ellipse((90, 230, 230, 370), fill=(255, 244, 214, 255))
        for i, col in enumerate([(214, 148, 84), (190, 120, 62), (160, 92, 46)]):
            base = 560 + i * 110
            pts = [(x, base + int(50 * math.sin(x / 90 + i * 2))) for x in range(0, w + 20, 20)]
            d.polygon(pts + [(w, h), (0, h)], fill=col + (255,))
        for i in range(7):
            x = 330 + i * 26
            d.ellipse((x, 600 - i * 6, x + 10, 612 - i * 6), fill=(60, 34, 20, 255))
    elif motif == 'sun':
        d.ellipse((160, 380, 440, 660), fill=(255, 214, 160, 255))
        for i in range(6):
            d.rectangle((160, 540 + i * 22, 440, 548 + i * 22), fill=bottom + (255,))
        d.polygon([(0, 700), (600, 640), (600, 900), (0, 900)], fill=(70, 40, 80, 255))
    elif motif == 'moon':
        d.ellipse((150, 330, 450, 630), fill=(230, 220, 255, 255))
        d.ellipse((205, 330, 505, 630), fill=top + (255,))
        d.polygon([(120, 900), (180, 700), (420, 700), (480, 900)], fill=(30, 20, 60, 255))
        d.ellipse((180, 680, 420, 730), fill=(150, 140, 255, 200))
        for _ in range(40):
            x, y = rnd.randint(0, w), rnd.randint(0, h)
            d.ellipse((x, y, x + 3, y + 3), fill=(255, 255, 255, 140))
    elif motif == 'embers':
        for _ in range(120):
            x, y = rnd.randint(0, w), rnd.randint(250, h)
            r = rnd.randint(2, 6)
            d.ellipse((x, y, x + r, y + r), fill=(255, rnd.randint(90, 180), 40, rnd.randint(120, 230)))
        d.polygon([(300, 380), (360, 560), (300, 760), (240, 560)], fill=(20, 10, 10, 255))
        d.rectangle((292, 420, 308, 720), fill=(255, 120, 50, 255))
    elif motif == 'orchard':
        for i in range(4):
            x = 60 + i * 140
            d.rectangle((x + 40, 560, x + 56, 820), fill=(40, 44, 42, 255))
            d.ellipse((x, 400, x + 100, 600), fill=(60 + i * 10, 110, 80, 255), outline=(30, 40, 36, 255), width=4)
            for _ in range(6):
                ax, ay = x + rnd.randint(10, 80), 420 + rnd.randint(10, 150)
                d.ellipse((ax, ay, ax + 14, ay + 14), fill=(170, 180, 190, 255))
        d.rectangle((0, 820, w, h), fill=(34, 40, 36, 255))
    elif motif == 'map':
        for i in range(14):
            pts = [(rnd.randint(40, 560), rnd.randint(320, 820)) for _ in range(3)]
            d.line(pts, fill=(110, 80, 50, 120), width=2)
        d.ellipse((380, 600, 520, 740), outline=(110, 70, 40, 255), width=4)
        d.line((450, 600, 450, 740), fill=(110, 70, 40, 255), width=3)
        d.line((380, 670, 520, 670), fill=(110, 70, 40, 255), width=3)
        d.polygon([(120, 520), (200, 470), (260, 540), (230, 640), (140, 640)], outline=(110, 70, 40, 255), width=4)
    elif motif == 'mountains':
        for i, col in enumerate([(150, 160, 168), (110, 122, 132), (70, 80, 92)]):
            base = 560 + i * 90
            d.polygon([(-50, base + 200), (120 + i * 60, base - 120 + i * 20), (300, base + 60), (480 - i * 40, base - 160 + i * 30), (650, base + 200)], fill=col + (255,))
        d.line((300, 380, 300, 640), fill=(235, 235, 235, 255), width=4)
        d.rectangle((286, 620, 314, 632), fill=(235, 235, 235, 255))
    # title and author
    size = 64
    while True:
        ft, fa = font('georgiab.ttf', size), font('georgia.ttf', 28)
        lines = wrap(d, title.upper(), ft, 500)
        if size <= 40 or max(d.textlength(ln, font=ft) for ln in lines) <= 520:
            break
        size -= 4
    y = 70 if at == 'top' else h - 110 - (size + 8) * len(lines)
    for ln in lines:
        d.text(((w - d.textlength(ln, font=ft)) / 2, y), ln, font=ft, fill=ink, stroke_width=2, stroke_fill=(0, 0, 0, 90))
        y += size + 8
    d.text(((w - d.textlength(author.upper(), font=fa)) / 2, y + 14), author.upper(), font=fa, fill=ink + (220,))
    out = io.BytesIO()
    im.save(out, 'JPEG', quality=88)
    return out.getvalue()


# --- chapter text ---------------------------------------------------------

LANTERN = [
    ('The Lamplighter’s Debt', [
        'Shen Yuhe had lit the canal lanterns for eleven years, and in eleven years none of them had ever spoken to him.',
        'He started at the Moon Gate, as his father had, and worked east along the water with a pole, a tin of oil and a pocket of matches that were always one short.',
        'The city liked to pretend it did not need him. It had gas in the merchants’ quarter and electric bulbs in the governor’s house. But the canals were old, and the old things wanted flame.',
        'By the sixth lantern the fog had come in off the river, thick enough to swallow the far bank. By the eighth he could hear the boats only by their bells.',
        'The ninth lantern caught on the first try. Yuhe hooked it onto the iron arm above the water and waited.',
    ]),
    ('A Ledger in the Fog', [
        'Nothing happened, which was the first strange thing. The ninth lantern usually sulked, guttered and needed a second match.',
        'Then the light changed colour, from oil-yellow to the pale green of new leaves, and words hung in the air in front of him, neat as a clerk’s hand.',
        '[Lantern Ledger updated]',
        'He read the words twice. The ledger had never spoken to him before. He had not known there was a ledger.',
        'Somewhere behind him, a boat bell rang once and stopped.',
    ]),
    ('The Ninth Light', [
        'The ninth lantern caught on the first try. Yuhe hooked it onto the iron arm above the water and waited.',
        '[Lantern Ledger updated]\nLanterns lit tonight: 9\nLanterns recorded: 8',
        'He read the words twice. The ledger had never spoken to him before.',
        'Eight. He counted on his fingers, the way his mother had taught him to count fish at the market, and came to nine every time.',
        'One of them, then, the ledger did not believe in. Or one of them was not a lantern.',
        'He walked back along the canal with the pole on his shoulder. The first lantern burned at the Moon Gate. The second, the third, the fourth, each in its iron arm, each reflected twice in the black water.',
        'At the fifth he stopped. It was lit. It was hung where it always hung. But it threw no reflection at all.',
        'Yuhe stood very still, the way you stand when a dog you do not know has noticed you. The fog moved around the light and did not touch it.',
        '“You’re late,” said a voice from the bridge above him. It was a girl’s voice, impatient and amused. “I’ve been waiting since the sixth bell.”',
        'He looked up. There was no one on the bridge. There was only the fifth lantern, swaying a little, though there was no wind.',
        'It occurred to him, distantly, that he should be afraid. Instead he found himself thinking about the oil, and how much the fifth lantern had always burned, and how he had blamed the wick for years.',
        '“Who are you?” he said.',
        '“Your first customer,” said the lantern. “Light me properly this time, Lamplighter. I’ll pay.”',
    ]),
]

FILL = [
    'The canal smelled of rain and cold iron.', 'Somewhere a door closed, and the street went quiet again.',
    'She counted the steps under her breath, the way she always did when she was nervous.', 'He had expected the archive to be larger.',
    'The bells on the far shore rang the hour, late as usual.', 'Nobody in the market would meet her eye.',
    'It was the kind of morning that made promises it did not intend to keep.', 'The letter was still in his coat, unopened.',
    '“We should go back,” she said, not moving.', '“Not yet,” he said. “Not until we know.”',
    'The lamp threw their shadows long against the wall.', 'For a while neither of them spoke.',
    'Far below, the tide was turning.', 'She folded the map along creases older than she was.',
    'There were stories about this road, and none of them ended well.', 'The old man laughed, and it turned into a cough.',
    'Light came through the shutters in thin gold bars.', 'He wrote the name down so he would not forget it.',
    'The stair went down further than it had any right to.', 'Every window in the street was dark but one.',
]


def text_chapter(title, seed):
    rnd = random.Random(str(seed))
    paras = []
    for _ in range(rnd.randint(18, 30)):
        paras.append(' '.join(rnd.choice(FILL) for _ in range(rnd.randint(2, 5))))
    return title, paras


def chapter_html(n, title, paras, system=False):
    out = ['<h1 class="ch-title">Chapter %d: %s</h1>' % (n, title)]
    for i, p in enumerate(paras):
        if p.startswith('['):
            out.append('<div class="sys">%s</div>' % p.replace('\n', '<br>'))
        else:
            out.append('<p>%s</p>' % p)
        if system and i == 4:
            out.append('<div class="sys">[Quest updated: The Ash Ledger]<br>Embers gathered: 12 / 40<br>Reward: Kiln Sight (Rare)</div>')
    return '\n'.join(out)


# --- manga pages ----------------------------------------------------------

LINES = ['Did you hear that?', 'The tide is wrong tonight.', 'Run!', 'Wait for me!', 'It’s only paper.', 'Then why is it moving?',
         'Hold the rope!', 'We’re too high...', 'Look. The foxes.', 'Don’t let go.', '...', 'Again?!', 'Over here!', 'Hm.']


def panel(d, box, rnd, hue):
    x0, y0, x1, y1 = box
    sky = [(200, 220, 240), (240, 210, 190), (60, 70, 110), (230, 230, 225)][hue % 4]
    for y in range(y0, y1):
        d.line((x0, y, x1, y), fill=mix(sky, (255, 255, 255), (y - y0) / max(1, y1 - y0) * .6))
    w, h = x1 - x0, y1 - y0
    d.polygon([(x0, y1), (x0, y0 + h * .7), (x0 + w * .3, y0 + h * .55), (x0 + w * .6, y0 + h * .72), (x1, y0 + h * .6), (x1, y1)], fill=(70, 80, 90))
    cx = x0 + rnd.randint(int(w * .25), int(w * .75))
    s = min(w, h) * rnd.uniform(.18, .28)
    d.ellipse((cx - s * .35, y1 - s * 2.1, cx + s * .35, y1 - s * 1.4), fill=(30, 30, 34))
    d.polygon([(cx - s * .5, y1), (cx - s * .3, y1 - s * 1.45), (cx + s * .3, y1 - s * 1.45), (cx + s * .5, y1)], fill=(30, 30, 34))
    if rnd.random() < .75:
        line = rnd.choice(LINES)
        f = font('segoeuib.ttf', max(26, int(min(w, h) * .07)))
        tw = d.textlength(line, font=f)
        bx, by = x0 + 60 + rnd.randint(0, max(1, int(w - tw - 140))), y0 + 40
        d.ellipse((bx - 46, by - 26, bx + tw + 46, by + f.size + 30), fill=(255, 255, 255), outline=(20, 20, 20), width=4)
        d.text((bx, by), line, font=f, fill=(15, 15, 15))
    d.rectangle(box, outline=(15, 15, 15), width=8)


def page(w, h, seed, tall=False):
    rnd = random.Random(str(seed))
    im = Image.new('RGB', (w, h), (250, 249, 245))
    d = ImageDraw.Draw(im)
    m = 40
    if tall:
        y = m
        while y < h - 400:
            ph = rnd.randint(700, 1100)
            panel(d, (m, y, w - m, min(h - m, y + ph)), rnd, rnd.randint(0, 3))
            y += ph + rnd.randint(140, 360)
    else:
        rows = rnd.choice([[1, 2, 1], [2, 1], [1, 1, 2]])
        rh = (h - m * (len(rows) + 1)) // len(rows)
        for r, cols in enumerate(rows):
            cw = (w - m * (cols + 1)) // cols
            for c in range(cols):
                x, y = m + c * (cw + m), m + r * (rh + m)
                panel(d, (x, y, x + cw, y + rh), rnd, rnd.randint(0, 3))
    out = io.BytesIO()
    im.save(out, 'JPEG', quality=80)
    return out.getvalue()


# --- the library ----------------------------------------------------------

NOVELS = [
    # slug, title, author, total, read at, status, cover colours, motif, new, system
    ('the-ninth-lantern', 'The Ninth Lantern', 'Shen Yuhe', 1432, 389, 'Ongoing', ((18, 28, 60), (40, 56, 102)), 'lanterns', 2, True),
    ('seven-days-in-the-glass-city', 'Seven Days in the Glass City', 'Hana Ilse', 64, 12, 'Ongoing', ((24, 108, 120), (14, 52, 70)), 'towers', 0, False),
    ('the-salt-road', 'The Salt Road', 'Tomas Vey', 210, 210, 'Completed', ((252, 214, 150), (232, 160, 90)), 'dunes', 0, False),
    ('a-gentle-apocalypse', 'A Gentle Apocalypse', 'Mira Okafor', 88, 85, 'Ongoing', ((246, 160, 170), (120, 70, 120)), 'sun', 3, False),
    ('moonwell-academy', 'Moonwell Academy', 'Aria Senn', 340, 120, 'Ongoing', ((40, 26, 84), (90, 60, 150)), 'moon', 0, False),
    ('the-ledger-of-ashes', 'The Ledger of Ashes', 'Kade Rowan', 512, 0, 'Ongoing', ((40, 12, 12), (110, 30, 20)), 'embers', 4, True),
    ('the-iron-orchard', 'The Iron Orchard', 'Lio Brandt', 156, 40, 'Completed', ((170, 200, 180), (90, 130, 110)), 'orchard', 0, False),
    ('the-last-cartographer-of-vael', 'The Last Cartographer of Vael', 'Ines Moreau', 77, 0, 'Ongoing', ((240, 226, 196), (214, 190, 150)), 'map', 0, False),
    ('a-quiet-sword', 'A Quiet Sword', 'Wen Liang', 1104, 640, 'Ongoing', ((200, 206, 212), (150, 160, 170)), 'mountains', 1, False),
]
SITE = ('inkwell', 'Inkwell Serials', 'https://inkwell.example/')


def make(root):
    if os.path.exists(root):
        sys.exit(f'{root} already exists: give a new folder')
    lib = os.path.join(root, 'library')
    for i, (slug, title, author, total, at, status, (c1, c2), motif, new, system) in enumerate(NOVELS):
        d = os.path.join(lib, slug)
        os.makedirs(os.path.join(d, 'chapters'))
        dark_ink = motif in ('dunes', 'map', 'orchard', 'mountains')
        with open(os.path.join(d, 'cover.jpg'), 'wb') as f:
            f.write(cover(title, author, c1, c2, motif, (40, 30, 24) if dark_ink else (250, 244, 230), 'bottom' if motif in ('towers',) else 'top'))
        chapters = []
        saved = total if total < 300 else max(at + 30, 120)
        for n in range(1, total + 1):
            if slug == 'the-ninth-lantern' and n <= len(LANTERN):
                name, paras = LANTERN[n - 1]
            else:
                name, paras = text_chapter(R.choice(['The Long Way Down', 'Salt and Iron', 'A Borrowed Name', 'What the River Kept', 'Morning Bells',
                                                     'The Narrow Stair', 'Small Mercies', 'A Door in the Fog', 'Old Debts', 'Night Market']), (slug, n))
            c = {'number': n, 'title': 'Chapter %d: %s' % (n, name), 'url': '%snovel/%s/%d' % (SITE[2], slug, n), 'file': n}
            if n <= saved:
                c.update(state='ok', words=1800 + (n * 37) % 900)
                with open(os.path.join(d, 'chapters', '%04d.html' % n), 'w', encoding='utf-8', newline='\n') as f:
                    f.write(chapter_html(n, name, paras, system and n > 3))
            else:
                c.update(state='')
            if n > total - new:
                c.update(new=True)
            chapters.append(c)
        b = {'slug': slug, 'siteId': SITE[0], 'siteName': SITE[1], 'url': '%snovel/%s' % (SITE[2], slug), 'title': title, 'author': author,
             'description': DESC.get(slug, 'An invented story, made for these pictures.'), 'status': status, 'tocMode': 'list', 'chapters': chapters,
             'schema': 2, 'nextId': total + 1, 'keepUp': status == 'Ongoing', 'coverFile': 'cover.jpg',
             'addedAt': '2026-10-%02dT10:00:00Z' % (2 + i), 'updatedAt': '2026-12-%02dT09:%02d:00Z' % (6 - i % 5, i * 7), 'checkedAt': '2026-12-06T09:00:00Z'}
        with open(os.path.join(d, 'book.json'), 'w', encoding='utf-8', newline='\n') as f:
            json.dump(b, f, ensure_ascii=False)
        if at:
            with open(os.path.join(d, 'reading.json'), 'w', encoding='utf-8') as f:
                json.dump({'chapter': at, 'file': at, 'at': '2026-12-%02dT%02d:00:00Z' % (6 - i % 4, 20 - i), 'read': list(range(1, at)), 'marked': True}, f)
    # manga
    mlib = os.path.join(root, 'manga', 'library')
    for slug, title, author, kind, total, saved, pages, size, tall, (c1, c2), motif in [
        ('skyward-tide', 'Skyward Tide', 'Oh Seri', 'Manhwa', 60, 18, 6, (1080, 3600), True, ((120, 190, 230), (30, 70, 130)), 'towers'),
        ('paper-foxes', 'Paper Foxes', 'Kana Mori', 'Manga', 42, 10, 16, (1200, 1800), False, ((250, 236, 214), (226, 120, 70)), 'sun'),
    ]:
        d = os.path.join(mlib, slug)
        os.makedirs(d)
        with open(os.path.join(d, 'cover.jpg'), 'wb') as f:
            f.write(cover(title, author, c1, c2, motif, (250, 244, 230) if tall else (60, 30, 20)))
        chapters = []
        for n in range(1, total + 1):
            c = {'key': n, 'number': n, 'title': 'Chapter %d' % n, 'url': 'https://panels.example/%s/%d' % (slug, n)}
            if n <= saved:
                f = os.path.join(d, 'ch', '%05d' % n)
                os.makedirs(f)
                for p in range(1, pages + 1):
                    with open(os.path.join(f, '%03d.jpg' % p), 'wb') as out:
                        out.write(page(size[0], size[1], (slug, n, p), tall))
                c.update(state='ok', pages=pages, bytes=sum(os.path.getsize(os.path.join(f, x)) for x in os.listdir(f)), savedAt='2026-12-05T10:00:00Z')
            if n > total - 2:
                c['new'] = True
            if n < 5:
                c['read'] = True
            chapters.append(c)
        b = {'slug': slug, 'siteId': 'panels', 'siteName': 'Panel House', 'type': kind, 'url': 'https://panels.example/' + slug, 'title': title,
             'author': author, 'description': DESC[slug], 'status': 'Ongoing', 'coverFile': 'cover.jpg', 'chapters': chapters, 'nextKey': total + 1,
             'schema': 2, 'readKey': 5, 'readPage': 2, 'readAt': '2026-12-05T21:00:00Z', 'addedAt': '2026-10-20T10:00:00Z',
             'updatedAt': '2026-12-05T10:00:00Z', 'checkedAt': '2026-12-06T09:00:00Z'}
        with open(os.path.join(d, 'series.json'), 'w', encoding='utf-8') as f:
            json.dump(b, f, ensure_ascii=False)
    # the made-up site, for the lookup and a download
    os.makedirs(os.path.join(root, 'sites'))
    with open(os.path.join(root, 'sites', 'showcase.json'), 'w', encoding='utf-8') as f:
        json.dump({'sites': [{
            'id': 'hollow', 'name': 'Hollow Moon Fiction', 'domains': ['127.0.0.1'], 'status': 'verified', 'fetchMode': 'http',
            'input': {'novelUrl': r'^https?://127\.0\.0\.1:34201/novel/(?<slug>[a-z-]+)/?$',
                      'chapterUrl': r'^https?://127\.0\.0\.1:34201/novel/(?<slug>[a-z-]+)/c(?<ch>\d+)$', 'novelFromChapter': 'a.up@href'},
            'novel': {'title': 'h1', 'author': '.by', 'status': '.status', 'description': '.desc', 'cover': '.book img@src'},
            'toc': {'strategy': 'inline', 'items': '#list a'}, 'chapter': {'content': '#text'}}]}, f, ensure_ascii=False)
    settings = {'theme': 'dark', 'chime': False, 'notify': False, 'speed': 'balanced', 'keepImages': True, 'updateOnOpen': False, 'keepUpNew': True, 'wifiOnly': False}
    with open(os.path.join(root, 'settings.json'), 'w', encoding='utf-8') as f:
        json.dump(settings, f)
    print('showcase library ready:', root)


DESC = {
    'the-ninth-lantern': 'Shen Yuhe has lit the canal lanterns of Liuhe for eleven years. Tonight, the ninth one answers back.\n\nA slow-burning tale of debts, ghosts and a city that runs on light.',
    'seven-days-in-the-glass-city': 'A courier has seven days to deliver a letter in a city where every wall is a window.',
    'the-salt-road': 'Two sisters cross the salt flats with a caravan that may not exist.',
    'a-gentle-apocalypse': 'The world is ending very politely, and Ama has been put in charge of the guest list.',
    'moonwell-academy': 'The academy only admits students the moon has spoken to. Wren is sure it was a mistake.',
    'the-ledger-of-ashes': 'Every fire Kael puts out is written down in a ledger only he can see. The ledger wants more.',
    'skyward-tide': 'When the sea rose into the sky, Haneul learned to sail upwards.',
    'paper-foxes': 'In a town of folded paper, a fox spirit loses its tail and asks a schoolgirl for help.',
    'hollow-moon-inn': 'An inn at the edge of the world takes in guests no one else will. Its new cook is one of them.\n\nCozy fantasy with a slow mystery underneath.',
}


# --- the made-up site -----------------------------------------------------

def serve():
    import time
    # slug: title, author, chapters, cover colours, motif
    books = {
        'hollow-moon-inn': ('Hollow Moon Inn', 'Rhea Calloway', 186, ((34, 46, 76), (196, 140, 90)), 'moon'),
        'the-clockwork-garden': ('The Clockwork Garden', 'Ottilie Marsh', 240, ((40, 70, 60), (150, 190, 150)), 'orchard'),
        'small-hours': ('Small Hours', 'June Arden', 12, ((30, 30, 60), (220, 130, 120)), 'sun'),
    }
    covers = {k: cover(t, a, c[0], c[1], m) for k, (t, a, n, c, m) in books.items()}

    class H(BaseHTTPRequestHandler):
        def log_message(self, *a):
            pass

        def out(self, body, ctype='text/html; charset=utf-8', code=200):
            body = body.encode() if isinstance(body, str) else body
            self.send_response(code)
            self.send_header('Content-Type', ctype)
            self.send_header('Content-Length', str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def do_GET(self):
            parts = [p for p in urlparse(self.path).path.split('/') if p]
            if parts[:1] == ['cover'] and len(parts) == 2 and parts[1] in covers:
                return self.out(covers[parts[1]], 'image/jpeg')
            if parts[:1] == ['novel'] and len(parts) > 1 and parts[1] in books:
                slug = parts[1]
                title, author, total, _, _ = books[slug]
                if len(parts) == 2:
                    links = ''.join(f'<a href="/novel/{slug}/c{i}">Chapter {i}: {R.choice(["Soup for Strangers", "The Back Stair", "A Guest at Midnight", "Bread and Salt"])}</a>' for i in range(1, total + 1))
                    desc = DESC.get(slug, 'An invented story, made for these pictures.').replace(chr(10) * 2, ' ')
                    return self.out(f'<title>{title}</title><div class="book"><img src="/cover/{slug}"></div><h1>{title}</h1><p class="by">{author}</p>'
                                    f'<p class="status">Ongoing</p><div class="desc">{desc}</div><div id="list">{links}</div>')
                n = int(parts[2][1:])
                time.sleep(0.3 if slug == 'small-hours' else 1.2)
                name, paras = text_chapter('Soup for Strangers', (slug, n))
                return self.out(f'<a class="up" href="/novel/{slug}">up</a><div id="text">' + ''.join(f'<p>{p}</p>' for p in paras) + '</div>')
            self.out('not found', code=404)

    print('the made-up site: http://127.0.0.1:34201/novel/hollow-moon-inn')
    ThreadingHTTPServer(('127.0.0.1', 34201), H).serve_forever()


if __name__ == '__main__':
    if sys.argv[1:] == ['--site']:
        serve()
    else:
        make(sys.argv[1])
