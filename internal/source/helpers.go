package source

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"novelarchiver/internal/fetch"
	"novelarchiver/internal/sites"
)

// ---- helpers ----

func numberRefs(refs []ChapterRef) []ChapterRef {
	seen := map[string]bool{}
	out := make([]ChapterRef, 0, len(refs))
	for _, r := range refs {
		key := r.URL
		if key == "" {
			key = "idx:" + strconv.Itoa(r.Index)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		r.Number = len(out) + 1
		if r.Title == "" {
			r.Title = fmt.Sprintf("Chapter %d", r.Number)
		}
		out = append(out, r)
	}
	return out
}

func copyVars(v map[string]string) map[string]string {
	out := make(map[string]string, len(v)+2)
	for k, val := range v {
		out[k] = val
	}
	return out
}

// evalVarRegex evaluates "varName ~ regex" against n.Vars and returns an int.
func evalVarRegex(expr string, vars map[string]string) int {
	parts := strings.SplitN(expr, " ~ ", 2)
	val := vars[strings.TrimSpace(parts[0])]
	if len(parts) == 2 {
		if m := regexp.MustCompile(strings.TrimSpace(parts[1])).FindStringSubmatch(val); len(m) > 1 {
			val = m[1]
		}
	}
	n, _ := strconv.Atoi(val)
	return n
}

// embeddedJSONNext handles "embedded-json:nextChapter.slug -> /novel/{slug}/{value}".
func embeddedJSONNext(body, expr string, vars map[string]string, base *url.URL) string {
	spec := strings.TrimPrefix(expr, "embedded-json:")
	tmpl := ""
	if i := strings.Index(spec, " -> "); i >= 0 {
		spec, tmpl = strings.TrimSpace(spec[:i]), strings.TrimSpace(spec[i+4:])
	}
	path := strings.Split(spec, ".")
	if len(path) != 2 {
		return ""
	}
	re := regexp.MustCompile(`"` + regexp.QuoteMeta(path[0]) + `":\s*\{[^{}]*?"` + regexp.QuoteMeta(path[1]) + `":"([^"]+)"`)
	m := re.FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	v := copyVars(vars)
	v["value"] = m[1]
	return resolve(base, sites.Expand(tmpl, v))
}

var hiddenClassRe = regexp.MustCompile(`\.([A-Za-z0-9_-]+)\s*\{[^}]*display\s*:\s*none`)

// removeHiddenByCSS drops elements hidden by the page's own <style> rules
// (Royal Road injects hidden "stolen content" decoy paragraphs this way).
func removeHiddenByCSS(doc *goquery.Document, content *goquery.Selection) {
	doc.Find("style").Each(func(_ int, s *goquery.Selection) {
		for _, m := range hiddenClassRe.FindAllStringSubmatch(s.Text(), -1) {
			content.Find("." + m[1]).Remove()
		}
	})
	content.Find(`[style*="display:none"], [style*="display: none"]`).Remove()
}

func resolve(base *url.URL, href string) string {
	href = strings.TrimSpace(href)
	if href == "" || strings.HasPrefix(href, "javascript:") || href == "#" {
		return ""
	}
	if strings.HasPrefix(href, "//") {
		return "https:" + href
	}
	ref, err := url.Parse(href)
	if err != nil {
		return ""
	}
	if base == nil {
		return ref.String()
	}
	return base.ResolveReference(ref).String()
}

func absoluteURL(base, href string) string {
	b, _ := url.Parse(base)
	return resolve(b, href)
}

func sameURL(a, b string) bool {
	norm := func(s string) string {
		s = strings.TrimRight(strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://"), "/")
		return strings.TrimPrefix(s, "www.")
	}
	return norm(a) == norm(b)
}

func hostOf(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return u
	}
	return strings.TrimPrefix(p.Host, "www.")
}

func titleFromURL(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return u
	}
	segs := strings.Split(strings.Trim(p.Path, "/"), "/")
	for i := len(segs) - 1; i >= 0; i-- {
		s := strings.TrimSuffix(segs[i], ".html")
		if s != "" && !strings.HasPrefix(s, "chapter") {
			if _, err := strconv.Atoi(s); err != nil {
				words := strings.Fields(strings.ReplaceAll(s, "-", " "))
				for j, w := range words {
					words[j] = strings.ToUpper(w[:1]) + w[1:]
				}
				return strings.Join(words, " ")
			}
		}
	}
	return p.Host
}

func jsonString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatInt(int64(t), 10)
	case nil:
		return ""
	default:
		return fmt.Sprint(t)
	}
}

func textOf(s *goquery.Selection) string { return strings.Join(strings.Fields(s.Text()), " ") }

// descriptionText keeps paragraph breaks in descriptions.
func descriptionText(doc *goquery.Document, sel *sites.Selector, fallback string) string {
	if sel == nil || len(sel.AttrOf()) > 0 {
		return fallback
	}
	node := sel.Nodes(doc.Selection).First()
	var paras []string
	node.Find("p").Each(func(_ int, p *goquery.Selection) {
		if t := textOf(p); t != "" {
			paras = append(paras, t)
		}
	})
	if len(paras) == 0 {
		return fallback
	}
	return strings.Join(paras, "\n\n")
}

// IsBlocked reports whether err came from a bot check / needs browser.
func IsBlocked(err error) bool {
	return errors.Is(err, fetch.ErrBlocked) || errors.Is(err, fetch.ErrNeedsBrowser)
}

// scriptJSONChapters reads a chapter array assigned in an inline script,
// e.g. Royal Road's `window.chapters = [{"title":..., "url":...}, ...];`.
// lockedField, when set, names a boolean that is false for paid chapters
// (Royal Road: "isUnlocked").
func scriptJSONChapters(doc *goquery.Document, name, lockedField string) []ChapterRef {
	if doc == nil {
		return nil
	}
	re := regexp.MustCompile(regexp.QuoteMeta(name) + `\s*=\s*(\[[\s\S]*?\])\s*;`)
	var refs []ChapterRef
	doc.Find("script").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		m := re.FindStringSubmatch(s.Text())
		if m == nil {
			return true
		}
		var items []map[string]any
		if json.Unmarshal([]byte(m[1]), &items) != nil {
			return true
		}
		for _, it := range items {
			href, _ := it["url"].(string)
			if href == "" {
				continue
			}
			title, _ := it["title"].(string)
			locked := false
			if lockedField != "" {
				if v, ok := it[lockedField].(bool); ok && !v {
					locked = true
				}
			}
			refs = append(refs, ChapterRef{Title: strings.TrimSpace(title), URL: resolve(doc.Url, href), Locked: locked})
		}
		return len(refs) == 0
	})
	return refs
}
