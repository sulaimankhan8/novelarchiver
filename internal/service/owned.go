package service

import "strings"

// Owned is a novel in the library that one found on a site is ("same": its
// title and author match) or may be ("maybe": the title matches, but one of
// the two has no author).
type Owned struct {
	Slug  string `json:"slug"`
	Site  string `json:"site"`
	Match string `json:"match"`
}

// shelf is what the novels in the library are recognised by.
type shelf []shelfBook

type shelfBook struct {
	slug, site string
	titles     map[string]bool
	authors    map[string]bool
}

func (a *Service) shelf() shelf {
	var out shelf
	books, _ := a.store.List()
	for _, b := range books {
		e := shelfBook{slug: b.Slug, site: b.SiteName, titles: map[string]bool{}, authors: map[string]bool{}}
		for _, t := range []string{b.Title, b.OriginalTitle} {
			if k := titleKey(t); k != "" {
				e.titles[k] = true
			}
		}
		for _, n := range []string{b.Author, b.OriginalAuthor} {
			if k := authorKey(n); k != "" {
				e.authors[k] = true
			}
		}
		out = append(out, e)
	}
	return out
}

// authorKey is an author's name without case, spaces or punctuation ("" for
// the ways sites say they don't know).
func authorKey(name string) string {
	k := strings.Join(strings.Fields(nonWord.ReplaceAllString(strings.ToLower(name), " ")), "")
	switch k {
	case "unknown", "unknownauthor", "na", "none", "anonymous", "updating", "author", "various", "admin":
		return ""
	}
	return k
}

// find looks for a novel by any of its titles and its author. The same
// title by another author is another book.
func (s shelf) find(titles []string, author string) *Owned {
	who := authorKey(author)
	var maybe *Owned
	for _, e := range s {
		hit := false
		for _, t := range titles {
			k := titleKey(t)
			hit = hit || k != "" && e.titles[k]
		}
		switch {
		case !hit:
		case who != "" && e.authors[who]:
			return &Owned{e.slug, e.site, "same"}
		case (who == "" || len(e.authors) == 0) && maybe == nil:
			maybe = &Owned{e.slug, e.site, "maybe"}
		}
	}
	return maybe
}

// markOwned says which search results are novels already in the library.
func (s shelf) markOwned(groups []SearchGroup) {
	site := map[string]string{}
	for _, e := range s {
		site[e.slug] = e.site
	}
	for i := range groups {
		g := &groups[i]
		for k := range g.Hits {
			h := &g.Hits[k]
			if h.ExistingSlug != "" {
				h.Owned = &Owned{h.ExistingSlug, site[h.ExistingSlug], "same"}
			} else {
				h.Owned = s.find([]string{h.Title, h.TitleOriginal}, h.Author)
			}
			if h.Owned != nil && (g.Owned == nil || g.Owned.Match == "maybe" && h.Owned.Match == "same") {
				g.Owned = h.Owned
			}
		}
	}
}
