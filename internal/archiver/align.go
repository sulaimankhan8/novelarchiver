package archiver

import (
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// linkKey is what two links to the same page share: "http://www.x.com/a/"
// and "https://x.com/a" give the same key.
func linkKey(u string) string {
	p, err := url.Parse(strings.TrimSpace(u))
	if err != nil || p.Host == "" {
		return strings.TrimSpace(u)
	}
	return hostKey(p.Host) + pathKey(p)
}

func hostKey(h string) string { return strings.TrimPrefix(strings.ToLower(h), "www.") }

func pathKey(p *url.URL) string {
	k := strings.TrimRight(p.EscapedPath(), "/")
	if p.RawQuery != "" {
		k += "?" + p.RawQuery
	}
	return k
}

// pathOnly is the link without its site, for a site that moved to another
// address ("" when there's nothing left to go by).
func pathOnly(u string) string {
	p, err := url.Parse(strings.TrimSpace(u))
	if err != nil || p.Host == "" {
		return ""
	}
	return pathKey(p)
}

var (
	titleVolume = regexp.MustCompile(`(?i)^\s*(?:volume|vol|book)\b\.?\s*\d+\s*[-–—:,.]*\s*`)
	titleNumber = regexp.MustCompile(`(?i)^\s*(?:(?:chapter|chap|ch|episode|ep)\b\.?\s*#?\s*(\d+)|第\s*(\d+)\s*[章話话回]|#?(\d+)\s*(?:[-–—:.)]|$))\s*[-–—:.)]*\s*`)
)

// splitTitle separates a chapter title into the number it starts with (0:
// none) and the words after it, without spaces, case or punctuation.
// "Chapter 12: The Fall" gives 12 and "thefall".
func splitTitle(t string) (num int, words string) {
	t = strings.TrimSpace(titleVolume.ReplaceAllString(t, ""))
	for i := 0; i < 2; i++ { // "Chapter 5: Chapter 5 - Dawn"
		m := titleNumber.FindStringSubmatch(t)
		if m == nil {
			break
		}
		for _, g := range m[1:] {
			if n, err := strconv.Atoi(g); err == nil && num == 0 {
				num = n
			}
		}
		t = t[len(m[0]):]
	}
	var b strings.Builder
	for _, r := range strings.ToLower(t) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(r)
		}
	}
	return num, b.String()
}

// wordsKey identifies a chapter by the words of its title, whatever number
// the site gives it ("" for a title that is only a number).
func wordsKey(t string) string {
	_, w := splitTitle(t)
	return w
}

// titleKey identifies a chapter by its whole title. Good enough only
// between two lists from the same site.
func titleKey(t string) string {
	n, w := splitTitle(t)
	if n == 0 && w == "" {
		return ""
	}
	return strconv.Itoa(n) + "|" + w
}

// alignment pairs two chapter lists: match[i] is the index in the new list
// of old chapter i, or -1.
type alignment struct {
	old, fresh []string // titles
	match      []int
	taken      []bool // new chapters already paired
}

func newAlignment(old, fresh []string) *alignment {
	a := &alignment{old: old, fresh: fresh, match: make([]int, len(old)), taken: make([]bool, len(fresh))}
	for i := range a.match {
		a.match[i] = -1
	}
	return a
}

func (a *alignment) pair(i, j int) {
	a.match[i], a.taken[j] = j, true
}

func (a *alignment) count() int {
	n := 0
	for _, j := range a.match {
		if j >= 0 {
			n++
		}
	}
	return n
}

// gap is a run of chapters between two paired ones (exclusive bounds).
type gap struct{ o0, o1, n0, n1 int }

// gaps splits both lists at the pairs that are in the same order in each.
func (a *alignment) gaps() []gap {
	var ps [][2]int
	for i, j := range a.match {
		if j >= 0 {
			ps = append(ps, [2]int{i, j})
		}
	}
	ps = increasing(ps)
	out := make([]gap, 0, len(ps)+1)
	o, n := -1, -1
	for _, p := range ps {
		out = append(out, gap{o, p[0], n, p[1]})
		o, n = p[0], p[1]
	}
	return append(out, gap{o, len(a.old), n, len(a.fresh)})
}

// byTitle pairs chapters whose title appears exactly once on each side of
// a gap, as long as they are in the same order in both lists.
func (a *alignment) byTitle(key func(string) string) {
	for _, g := range a.gaps() {
		type seen struct{ at, n int }
		olds, news := map[string]*seen{}, map[string]*seen{}
		add := func(m map[string]*seen, k string, i int) {
			if k == "" {
				return
			}
			if s := m[k]; s != nil {
				s.n++
				return
			}
			m[k] = &seen{i, 1}
		}
		for i := g.o0 + 1; i < g.o1; i++ {
			if a.match[i] < 0 {
				add(olds, key(a.old[i]), i)
			}
		}
		for j := g.n0 + 1; j < g.n1; j++ {
			if !a.taken[j] {
				add(news, key(a.fresh[j]), j)
			}
		}
		var ps [][2]int
		for k, o := range olds {
			if n := news[k]; n != nil && o.n == 1 && n.n == 1 {
				ps = append(ps, [2]int{o.at, n.at})
			}
		}
		sort.Slice(ps, func(x, y int) bool { return ps[x][0] < ps[y][0] })
		for _, p := range increasing(ps) {
			a.pair(p[0], p[1])
		}
	}
}

// byPosition pairs the chapters left in a gap between two pairs, when both
// sides have the same number of them and nothing about their titles
// disagrees.
func (a *alignment) byPosition() {
	for _, g := range a.gaps() {
		n := g.o1 - g.o0 - 1
		if n <= 0 || n != g.n1-g.n0-1 || g.o0 < 0 || g.o1 >= len(a.old) {
			continue
		}
		ok := true
		for k := 1; k <= n && ok; k++ {
			i, j := g.o0+k, g.n0+k
			ok = a.match[i] < 0 && !a.taken[j] && a.agree(g, i, j)
		}
		for k := 1; k <= n && ok; k++ {
			a.pair(g.o0+k, g.n0+k)
		}
	}
	// Before the first pair and after the last there's only one side to go
	// by, so each chapter has to agree on its own.
	if gs := a.gaps(); len(gs) > 1 {
		a.walk(gs[0].o1, gs[0].n1, -1)
		a.walk(gs[len(gs)-1].o0, gs[len(gs)-1].n0, 1)
	}
}

// walk pairs chapters one by one going away from the pair (i, j), as long
// as both have numbers that keep the pair's difference and their words
// match or are missing.
func (a *alignment) walk(i, j, step int) {
	bo, _ := splitTitle(a.old[i])
	bn, _ := splitTitle(a.fresh[j])
	for i, j = i+step, j+step; i >= 0 && j >= 0 && i < len(a.old) && j < len(a.fresh); i, j = i+step, j+step {
		on, ow := splitTitle(a.old[i])
		nn, nw := splitTitle(a.fresh[j])
		if a.match[i] >= 0 || a.taken[j] || bo == 0 || bn == 0 || on == 0 || nn == 0 ||
			on-nn != bo-bn || ow != nw && ow != "" && nw != "" {
			return
		}
		a.pair(i, j)
	}
}

// agree reports whether old chapter i and new chapter j can be the same
// one. Their numbers must differ by as much as the numbers of the pair
// before them do; without numbers, their words must match or be missing.
func (a *alignment) agree(g gap, i, j int) bool {
	on, ow := splitTitle(a.old[i])
	nn, nw := splitTitle(a.fresh[j])
	if on > 0 && nn > 0 {
		lo, _ := splitTitle(a.old[g.o0])
		ln, _ := splitTitle(a.fresh[g.n0])
		if lo > 0 && ln > 0 {
			return on-nn == lo-ln
		}
	}
	return ow == nw || ow == "" || nw == ""
}

// increasing keeps the longest run of pairs (already sorted by their first
// number) whose second numbers also increase.
func increasing(ps [][2]int) [][2]int {
	if len(ps) == 0 {
		return nil
	}
	var tails []int // index in ps of the smallest end of a run of each length
	prev := make([]int, len(ps))
	for i, p := range ps {
		k := sort.Search(len(tails), func(k int) bool { return ps[tails[k]][1] >= p[1] })
		prev[i] = -1
		if k > 0 {
			prev[i] = tails[k-1]
		}
		if k == len(tails) {
			tails = append(tails, i)
		} else {
			tails[k] = i
		}
	}
	out := make([][2]int, len(tails))
	for i, k := tails[len(tails)-1], len(tails)-1; k >= 0; i, k = prev[i], k-1 {
		out[k] = ps[i]
	}
	return out
}
