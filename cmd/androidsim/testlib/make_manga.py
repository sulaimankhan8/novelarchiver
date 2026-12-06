"""Makes invented manga beside the invented novels, and their test site.

    python make_manga.py <folder>     (files go in <folder>/manga)

  strip   a webtoon: 40 chapters, 1-20 saved, 24 tall pictures each
  pages   a manga:   30 chapters, 1-12 saved, 20 pages each, some wide
"""
import json
import os
import sys

from PIL import Image, ImageDraw, ImageFont

root = os.path.join(sys.argv[1], 'manga')
lib = os.path.join(root, 'library')
if os.path.exists(os.path.join(lib, 'comic-strip')):
    sys.exit('already made')
big = ImageFont.load_default(size=150)
small = ImageFont.load_default(size=44)


def picture(path, w, h, ch, pg, hue):
    im = Image.new('RGB', (w, h), (238, 234, 226))
    d = ImageDraw.Draw(im)
    for y in range(40, h - 300, 560):
        c = ((hue * 3 + y // 9) % 200 + 30, (hue * 7 + y // 13) % 180 + 40, (hue * 11 + y // 17) % 170 + 50)
        d.rectangle((40, y, w - 40, y + 500), fill=c, outline=(20, 20, 20), width=8)
        d.ellipse((w // 2 - 150, y + 90, w // 2 + 150, y + 390), fill=(255, 250, 240), outline=(20, 20, 20), width=6)
        d.text((60, y + 30), 'Ch. %d   page %d   line %d' % (ch, pg, y), font=small, fill=(255, 255, 255))
    d.text((w // 2 - 130, h // 2 - 90), '%d' % pg, font=big, fill=(10, 10, 10))
    im.save(path, quality=82)


def series(slug, title, kind, total, saved, pages, size, gone=0):
    d = os.path.join(lib, slug)
    os.makedirs(d)
    picture(os.path.join(d, 'cover.jpg'), 600, 900, 0, 1, len(title))
    name = slug.split('-')[1]
    chapters = []
    for n in range(1, total + 1):
        c = {'key': n, 'number': n, 'title': 'Chapter %d' % n, 'url': 'http://127.0.0.1:34200/page/%s/c%d' % (name, n)}
        if n <= saved:
            f = os.path.join(d, 'ch', '%05d' % n)
            os.makedirs(f)
            for p in range(1, pages + 1):
                w, h = size
                if slug == 'comic-pages' and p in (6, 13):
                    w *= 2
                picture(os.path.join(f, '%03d.jpg' % p), w, h, n, p, n * 5 + p)
            c.update(state='ok', pages=pages, bytes=sum(os.path.getsize(os.path.join(f, x)) for x in os.listdir(f)), savedAt='2026-11-20T10:00:00Z')
        elif n == saved + 2:
            c.update(state='failed', error='the site didn’t answer')
        if n > total - 3:
            c['new'] = True
        if n < 4:
            c['read'] = True
        if n == gone:
            c['removed'] = True
        chapters.append(c)
    b = {'slug': slug, 'siteId': 'localcomics', 'siteName': 'Local Comics', 'type': kind, 'url': 'http://127.0.0.1:34200/comic/' + name, 'title': title,
         'author': 'Invented Artist', 'description': 'Invented pictures, made to test the manga reader.', 'status': 'Ongoing', 'coverFile': 'cover.jpg',
         'chapters': chapters, 'nextKey': total + 1, 'schema': 2, 'readKey': 4, 'readPage': 3, 'readAt': '2026-11-28T10:00:00Z',
         'addedAt': '2026-10-01T10:00:00Z', 'updatedAt': '2026-11-20T10:00:00Z', 'checkedAt': '2026-11-29T10:00:00Z'}
    with open(os.path.join(d, 'series.json'), 'w', encoding='utf-8') as f:
        json.dump(b, f, ensure_ascii=False)


series('comic-strip', 'Lanterns over Low Water', 'Manhwa', 40, 20, 24, (1080, 4200))
series('comic-pages', 'The Ink Stair', 'Manga', 30, 12, 20, (1500, 2200), gone=2)
os.makedirs(os.path.join(root, 'sites'), exist_ok=True)
with open(os.path.join(root, 'sites', 'test.json'), 'w', encoding='utf-8') as f:
    json.dump({'sites': [{
        'id': 'localcomics', 'name': 'Local Comics', 'type': 'Manga', 'home': 'http://127.0.0.1:34200/', 'domains': ['127.0.0.1'], 'status': 'tested',
        'seriesUrl': r'^http://127\.0\.0\.1:34200/comic/(?<id>[a-z]+)$', 'chapterUrl': r'^http://127\.0\.0\.1:34200/page/(?<id>[a-z]+)/c(?<ch>\d+)$',
        'seriesFromChapter': 'http://127.0.0.1:34200/comic/{id}',
        'series': {'title': 'h1'}, 'chapters': {'items': '#list a', 'order': 'oldest-first'}, 'pages': {'images': 'img.page@src'}}]}, f)
total = sum(os.path.getsize(os.path.join(a, x)) for a, _, c in os.walk(lib) for x in c)
print('made 2 series, %.0f MB' % (total / 1048576))
