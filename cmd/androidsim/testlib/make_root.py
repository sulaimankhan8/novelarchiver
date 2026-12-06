"""Makes a folder for the simulator's UI tests (cmd/androidsim/uitest.js): 100
invented novels (one with 2,000 chapters), two invented manga, a novel with
the same short name as a manga, the invented site's profile and settings.

    python -I cmd/androidsim/testlib/make_root.py <folder>
    python -I cmd/androidsim/testlib/site.py        (the invented site, 127.0.0.1:34200)
    go run ./cmd/androidsim -root <folder>          (then: node cmd/androidsim/uitest-run.mjs 34145 back list ...)

The folder must not exist yet. Everything in it is made up; nothing is
downloaded. The tests change it as they run, so make a new one for a clean run.
"""
import json
import os
import shutil
import subprocess
import sys

here = os.path.dirname(os.path.abspath(__file__))
root = sys.argv[1]
if os.path.exists(root):
    sys.exit(f'{root} already exists: give a new folder')
os.makedirs(root)
for script in ('make_library.py', 'make_manga.py'):
    subprocess.run([sys.executable, '-I', os.path.join(here, script), root], check=True)

# A novel with the same short name as the webtoon is another book.
lib = os.path.join(root, 'library')
twin = os.path.join(lib, 'comic-strip')
shutil.copytree(os.path.join(lib, 'book-005'), twin)
p = os.path.join(twin, 'book.json')
b = json.load(open(p, encoding='utf-8'))
b.update(slug='comic-strip', title='The Other Lanterns', url='http://127.0.0.1:34200/novel/ztwin')
with open(p, 'w', encoding='utf-8', newline='\n') as f:
    json.dump(b, f, ensure_ascii=False)

# The invented novel site, and settings as the tests expect them.
os.makedirs(os.path.join(root, 'sites'), exist_ok=True)
shutil.copy(os.path.join(here, 'novels-site.json'), os.path.join(root, 'sites', 'test.json'))
shutil.copy(os.path.join(here, 'settings.json'), os.path.join(root, 'settings.json'))
print('test folder ready:', root)
