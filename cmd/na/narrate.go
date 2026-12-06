package main

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"novelarchiver/internal/library"
	"novelarchiver/internal/narrate"
	"novelarchiver/internal/narrate/lexicon"
)

// runNarrate prints listen-mode scripts for saved chapters, for tuning the
// segmenter and normalizer against a real library.
func runNarrate(cmd string, store *library.Store, slug string, from, to int, stats bool) {
	b, err := store.Load(slug)
	check(err)
	if from == 0 {
		from = 1
	}
	if to == 0 {
		to = from
		if cmd == "names" || stats {
			to = 1 << 30
		}
	}
	var scripts []*narrate.Script
	for _, c := range b.Chapters {
		if c.Number < from || c.Number > to || c.State != library.StateOK {
			continue
		}
		body, err := readForListen(store, b, c.Number)
		if err != nil {
			continue
		}
		s, err := narrate.Build(body, narrate.Options{Chapter: c.Number, Title: c.Title})
		check(err)
		scripts = append(scripts, s)
	}
	switch {
	case cmd == "names":
		printNames(b, scripts)
	case stats:
		printStats(scripts)
	default:
		for _, s := range scripts {
			printScript(s)
		}
	}
}

// readForListen picks the English copy of a translated chapter.
func readForListen(store *library.Store, b *library.Book, n int) (string, error) {
	if b.Foreign() {
		return store.ReadTranslation(b.Slug, n)
	}
	return store.ReadChapter(b.Slug, n)
}

func printScript(s *narrate.Script) {
	fmt.Printf("=== chapter %d: %s  (%d segments, %d boxes)\n", s.Chapter, s.Title, len(s.Segments), len(s.Boxes))
	for _, g := range s.Segments {
		box := ""
		if g.Box > 0 {
			box = fmt.Sprintf("#%d", g.Box)
		}
		fmt.Printf("%4d %-8s %-4s %-9s | %s\n", g.ID, g.Kind, box, g.Pause, g.Spoken)
		if g.Text != g.Spoken && os.Getenv("NARRATE_SRC") != "" {
			fmt.Printf("%28s<- %s\n", "", g.Text)
		}
	}
}

func printStats(scripts []*narrate.Script) {
	kinds := map[narrate.Kind]int{}
	pauses := map[narrate.Pause]int{}
	boxes, status, segs, long := 0, 0, 0, 0
	odd := map[rune]int{}
	for _, s := range scripts {
		boxes += len(s.Boxes)
		for _, b := range s.Boxes {
			if b.IsStatus {
				status++
				if os.Getenv("NARRATE_BOXES") != "" {
					fmt.Printf("ch %d box %d (%d lines): ", s.Chapter, b.ID, b.Lines)
					for i := b.First; i <= b.Last && i < b.First+4; i++ {
						fmt.Printf(" | %s", s.Segments[i].Spoken)
					}
					fmt.Println()
				}
			}
		}
		for _, g := range s.Segments {
			segs++
			kinds[g.Kind]++
			pauses[g.Pause]++
			if len([]rune(g.Spoken)) > 380 {
				long++
			}
			for _, r := range g.Spoken {
				if r > 127 || strings.ContainsRune("[]<>{}*_|~^=#/", r) {
					odd[r]++
				}
			}
		}
	}
	fmt.Printf("chapters %d  segments %d  boxes %d (status sheets %d)  segments over 380 chars %d\n", len(scripts), segs, boxes, status, long)
	fmt.Println("kinds:", kinds)
	fmt.Println("pauses:", pauses)
	type kv struct {
		r rune
		n int
	}
	var list []kv
	for r, n := range odd {
		list = append(list, kv{r, n})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].n > list[j].n })
	fmt.Print("characters left in spoken text that a voice may not read:")
	for i, e := range list {
		if i == 30 {
			break
		}
		fmt.Printf(" %q×%d", e.r, e.n)
	}
	fmt.Println()
}

func printNames(b *library.Book, scripts []*narrate.Script) {
	var sentences []string
	for _, s := range scripts {
		for _, g := range s.Segments {
			if g.Kind != narrate.KindTitle && g.Kind != narrate.KindNote {
				sentences = append(sentences, g.Text)
			}
		}
	}
	cands := lexicon.Detect(sentences, lexicon.New(lexicon.Starter()), lexicon.DetectOptions{Limit: 80})
	fmt.Printf("%s: %d sentences, %d candidates\n", b.Title, len(sentences), len(cands))
	for _, c := range cands {
		fmt.Printf("%6d  %-7s %-22s %s\n", c.Count, c.Kind, c.Term, c.Respell)
	}
}
