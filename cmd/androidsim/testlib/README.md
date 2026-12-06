# Test library for the simulator's UI tests

Everything here is invented: 100 novels (one, *The Long Cartographer*, with 2,000 chapters), two manga, a novel with the same short name as a manga, and a small site on this computer that serves some of their chapters. Nothing is downloaded from the internet.

```powershell
python -I cmd/androidsim/testlib/make_root.py $env:TEMP\inkshelfs-test      # a new, clean folder
python -I cmd/androidsim/testlib/site.py                                     # the invented site (127.0.0.1:34200); leave it running
go run ./cmd/androidsim -root $env:TEMP\inkshelfs-test -port 34152           # the phone simulator (add -desktop for the desktop)
node cmd/androidsim/uitest-run.mjs 34152 back tabs kept sheets ends list lost settings options discover notices fresh buttons layout
node cmd/androidsim/uitest-run.mjs 34152 place1 "reload?restored=1" place2 jump1 "reload?restored=1" jump2 listen
node cmd/androidsim/uitest-run.mjs 34152 comic comic1 "reload?restored=1" comic2
```

Desktop groups: run the simulator with `-desktop`, then `WIDE=1 node cmd/androidsim/uitest-run.mjs <port> desk deskkeys desklayout comicwide`.

The tests change the folder as they run (places, downloads, settings), so some groups only pass on a fresh one: make a new folder rather than reusing an old one. `place1`/`place2`, `jump1`/`jump2` and `listen` expect to run before the groups that read other books.

| File | What it makes |
| --- | --- |
| `make_root.py` | A whole test folder: runs the two below, adds the twin novel, the site profile and settings |
| `make_library.py` | The 100 invented novels (seeded, so always the same) |
| `make_manga.py` | The two invented manga (needs Pillow) and their site profile |
| `site.py` | The invented site the tests download from |
| `novels-site.json`, `settings.json` | The novel site's profile, and the settings the tests expect |
| `make_showcase.py` | A small, good-looking invented library and site for the download page's screenshots (see `../showcase.mjs`) |
