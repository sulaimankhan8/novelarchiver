package clean

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

// Some sites (EmpireNovel) put a copy of each paragraph's text in its own
// tag, then cut the tag at the first ">", even one inside that copy:
//
//	<p x="[Iron Skin (C) -> Steel Skin (B)]"> [Iron Skin (C) -> Steel Skin (B)]</p>
//
// arrives as
//
//	<p> Steel Skin (B)]"> [Iron Skin (C) -> Steel Skin (B)]</p>
//
// and a paragraph with a reader's annotation as
//
//	<p>It was late.1"> &lt;anno data-title="It was late."&gt;It was late.<sup>1</sup>&lt;/anno&gt;</p>
//
// so the story repeats itself and shows page code. The piece before `">`
// is always the rest of the real text after its first ">", without tags.
// It's removed only when it is exactly that, so nothing but a repeat can
// be lost. Annotation tags go too, and the words inside them stay.

const (
	cutMark  = `&#34;&gt;` // `">` as html.Render and the sanitizer write it
	annoMark = `&lt;anno`
)

var (
	// The title can hold tags and ">" of its own, so it ends at `">`.
	annoOpen  = regexp.MustCompile(`(?s)&lt;anno(?:tations)?(?:\s[^<>]*?data-title=&#34;.*?&#34;&gt;|\s*&gt;)`)
	annoClose = regexp.MustCompile(`(?:<sup>\d+</sup>)?\s*&lt;/anno(?:tations)?&gt;`) // with its number
	annoText  = regexp.MustCompile(`</?anno(?:tations)?\b[^<>]*>`)
	savedPara = regexp.MustCompile(`(?s)<p((?:\s[^>]*)?)>(.*?)</p>`)
)

// Saved repairs a chapter saved before Chapter did this. Only damaged
// paragraphs change; a chapter with none comes back as it is.
func Saved(fragment string) string {
	if !damaged(fragment) {
		return fragment
	}
	return savedPara.ReplaceAllStringFunc(fragment, func(p string) string {
		m := savedPara.FindStringSubmatch(p)
		inner, ok := repair(m[2])
		if !ok {
			return p
		}
		attrs := m[1]
		if attrs == "" && isSystemLine(normSpace(visible(inner))) {
			attrs = ` class="sys"` // Chapter couldn't tell with the repeat in front
		}
		return "<p" + attrs + ">" + inner + "</p>"
	})
}

func damaged(s string) bool {
	return strings.Contains(s, cutMark) || strings.Contains(s, annoMark)
}

// repair fixes the inside of one paragraph, and reports whether it had to.
func repair(inner string) (string, bool) {
	if !damaged(inner) {
		return inner, false
	}
	out := inner
	for at := 0; ; {
		i := strings.Index(inner[at:], cutMark)
		if i < 0 {
			break
		}
		i += at
		at = i + len(cutMark)
		left, right := inner[:i], inner[at:]
		if balanced(left) && balanced(right) && isRepeat(visible(left), visible(right)) {
			out = right
			break
		}
	}
	// Annotation tags, when a whole pair is here to remove.
	if n := len(annoOpen.FindAllString(out, -1)); n > 0 && n == len(annoClose.FindAllString(out, -1)) {
		if s := annoClose.ReplaceAllString(annoOpen.ReplaceAllString(out, ""), ""); balanced(s) && strings.TrimSpace(visible(s)) != "" {
			out = s
		}
	}
	return out, out != inner
}

// isRepeat reports whether cut is what's left of a copy of text that was
// cut after its first ">".
func isRepeat(cut, text string) bool {
	_, rest, ok := strings.Cut(text, ">")
	return ok && bare(cut) == bare(annoText.ReplaceAllString(rest, ""))
}

// bare drops spaces and angle brackets, which the copy doesn't keep.
func bare(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '<' || r == '>' || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

// visible is a fragment's text, with no tags and its entities decoded.
func visible(fragment string) string {
	var b strings.Builder
	z := html.NewTokenizer(strings.NewReader(fragment))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return b.String()
		case html.TextToken:
			b.Write(z.Text())
		}
	}
}

// balanced reports whether every tag opened in a fragment is closed in it,
// in order, so it can be taken out or kept on its own.
func balanced(fragment string) bool {
	var open []string
	z := html.NewTokenizer(strings.NewReader(fragment))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return len(open) == 0
		case html.StartTagToken:
			name, _ := z.TagName()
			switch n := string(name); n {
			case "br", "img", "hr":
			default:
				open = append(open, n)
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			if len(open) == 0 || open[len(open)-1] != string(name) {
				return false
			}
			open = open[:len(open)-1]
		}
	}
}
