package reader

import (
	"html/template"
	"net/http"
	"sync"

	"novelarchiver/internal/library"
	"novelarchiver/internal/narrate"
	"novelarchiver/internal/narrate/lexicon"
	"novelarchiver/internal/narrate/normalize"
	"novelarchiver/internal/narrate/phonemize"
)

// kokoroLex is the installed Kokoro lexicon, loaded once (nil when the
// voice pack isn't installed).
var kokoroLex = sync.OnceValue(func() *phonemize.Lexicon {
	l, err := phonemize.LoadKokoro(phonemize.DefaultKokoroDir())
	if err != nil {
		return nil
	}
	return l
})

// spoken serves /library/{slug}/{n}?spoken=1: what listen mode will say for
// the chapter, segment by segment. It is a tuning view for the narration
// script (kinds, voices, pauses, System boxes, respellings, likely names),
// reachable only by URL until listen mode ships.
func (h *Handler) spoken(w http.ResponseWriter, b *library.Book, n int) {
	var c *library.Chapter
	for i := range b.Chapters {
		if b.Chapters[i].Number == n {
			c = &b.Chapters[i]
		}
	}
	if c == nil {
		http.Error(w, "No such chapter.", http.StatusNotFound)
		return
	}
	body, err := h.Store.ReadChapter(b.Slug, n)
	source := "chapter"
	if b.Foreign() {
		body, err = h.Store.ReadTranslation(b.Slug, n)
		source = "English translation"
	}
	if err != nil {
		http.Error(w, "This chapter has no saved English text to narrate yet.", http.StatusNotFound)
		return
	}
	lex := kokoroLex()
	opts := narrate.Options{Chapter: n, Title: c.Title}
	if lex != nil {
		opts.Normalize = normalize.Options{Known: lex.Known}
	}
	s, err := narrate.Build(body, opts)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var novel []lexicon.Entry
	if p, err := h.Store.FilePath(b.Slug, "pronunciation.json"); err == nil {
		novel, _ = lexicon.Load(p)
	}
	g := lexicon.New(novel, lexicon.Starter())

	type row struct {
		narrate.Segment
		Respelled string
		Changed   bool
		Phonemes  string
		Guessed   []phonemize.Word
	}
	rows := make([]row, len(s.Segments))
	var sentences []string
	ph := &phonemize.Phonemizer{Lex: lex, Glossary: g}
	guessed := 0
	for i, seg := range s.Segments {
		r := g.Respell(seg.Spoken)
		rows[i] = row{Segment: seg, Respelled: r, Changed: r != seg.Text}
		if lex != nil {
			res := ph.Sentence(seg.Spoken)
			rows[i].Phonemes, rows[i].Guessed = res.Phonemes, res.Guessed()
			guessed += len(rows[i].Guessed)
		}
		if seg.Kind != narrate.KindTitle && seg.Kind != narrate.KindNote {
			sentences = append(sentences, seg.Text)
		}
	}
	units := narrate.Units(s, 0, narrate.DefaultChunk)
	render(w, spokenTmpl, map[string]any{
		"Book": b, "Ch": c, "Source": source, "Rows": rows, "Boxes": s.Boxes, "Units": len(units),
		"Names": lexicon.Detect(sentences, g, lexicon.DetectOptions{Limit: 40}), "Glossary": g.Len(),
		"Kokoro": lex != nil, "KokoroDir": phonemize.DefaultKokoroDir(), "GuessedCount": guessed,
	})
}

var spokenTmpl = template.Must(template.New("spoken").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Spoken text · {{.Ch.Title}}</title>
<script>
(function(){try{var s=JSON.parse(localStorage.getItem('na-reader')||'{}'),app=localStorage.getItem('na-theme')||'',r=document.documentElement;
if(s.theme)r.dataset.theme=s.theme;else if(app&&app!=='system')r.dataset.theme=app;}catch(e){}})();
</script>
<style>` + baseCSS + `
main{max-width:72rem;font:14px/1.45 system-ui,-apple-system,"Segoe UI",sans-serif}
h1{font:600 1.4em/1.2 var(--font);margin:0 0 4px}
.meta{color:var(--muted);margin:0 0 16px}
table{border-collapse:collapse;width:100%}
th,td{text-align:left;vertical-align:top;padding:6px 8px;border-bottom:1px solid var(--line)}
th{color:var(--muted);font-weight:600;font-size:12px;position:sticky;top:57px;background:var(--bg)}
td.n,td.k{white-space:nowrap;color:var(--muted);font-variant-numeric:tabular-nums}
tr.system td{background:var(--sys-bg);color:var(--sys-ink)}
tr.note td{opacity:.7}
tr.title td{font-weight:600}
.src{color:var(--muted);font-size:12px;margin-top:2px}
.pause-scene td,.pause-end td{border-bottom:3px double var(--line)}
.names{display:flex;flex-wrap:wrap;gap:6px;margin:8px 0 20px;padding:0;list-style:none}
.names li{border:1px solid var(--line);border-radius:999px;padding:3px 10px;background:var(--panel)}
.names small{color:var(--muted)}
.ph{font:13px/1.4 "Segoe UI","Noto Sans",sans-serif;color:var(--muted);margin-top:2px}
.guess{color:var(--accent);font-size:12px;margin-top:2px}
</style></head><body>
<div class="bar"><a href="{{.Ch.Number}}" aria-label="Back to the chapter">← Chapter</a><span class="title">Spoken text</span><span></span></div>
<main>
<h1>{{.Ch.Title}}</h1>
<p class="meta">{{.Book.Title}} · narrated from the saved {{.Source}} · {{len .Rows}} segments, {{len .Boxes}} System boxes, {{.Units}} voice calls · {{.Glossary}} glossary terms
{{if .Kokoro}} · Kokoro phonemes shown; {{.GuessedCount}} words guessed by pronunciation rules{{else}} · Kokoro voice pack not found in {{.KokoroDir}}, so no phonemes{{end}}</p>
{{if .Names}}<h2 style="font-size:14px;margin:0">Names the voice may need help with</h2>
<ul class="names">{{range .Names}}<li>{{.Term}} <small>×{{.Count}}{{if .Respell}} → {{.Respell}}{{end}}</small></li>{{end}}</ul>{{end}}
<table>
<thead><tr><th>#</th><th>Kind</th><th>Voice</th><th>Pause after</th><th>Spoken</th></tr></thead>
<tbody>{{range .Rows}}<tr class="{{.Kind}} pause-{{.Pause}}"><td class="n">{{.ID}}</td><td class="k">{{.Kind}}{{if .Box}} #{{.Box}}{{end}}</td><td class="k">{{.Speaker}}</td><td class="k">{{.Pause}}</td>
<td>{{.Respelled}}{{if .Changed}}<div class="src">{{.Text}}</div>{{end}}{{if .Phonemes}}<div class="ph" lang="und">/{{.Phonemes}}/</div>{{end}}{{if .Guessed}}<div class="guess">guessed: {{range $i, $w := .Guessed}}{{if $i}}, {{end}}{{$w.Text}} /{{$w.Phonemes}}/{{end}}</div>{{end}}</td></tr>{{end}}</tbody>
</table>
</main></body></html>`))
