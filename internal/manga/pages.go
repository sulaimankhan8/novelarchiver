package manga

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"novelarchiver/internal/fetch"
	"novelarchiver/internal/library"
)

// What happens when some of a saved chapter's pages are missing: the ones
// that are there keep their numbers, and one page can be downloaded again
// by itself.

// missingPages is a chapter's error when none of its pages are there.
const missingPages = "its pages are missing from this device"

// pageNumber is the number a page's file is named by (0: it isn't).
func pageNumber(name string) int {
	n, err := strconv.Atoi(strings.TrimSuffix(name, filepath.Ext(name)))
	if err != nil || n < 1 {
		return 0
	}
	return n
}

// inPlace puts each page's file where it belongs, with "" for one that's
// missing. want is how many pages the chapter had when it was saved.
func inPlace(files []string, want int) []string {
	last := want
	for _, f := range files {
		n := pageNumber(f)
		if n == 0 {
			return files // not named by this app
		}
		last = max(last, n)
	}
	if len(files) == 0 || last == len(files) {
		return files
	}
	out := make([]string, last)
	for _, f := range files {
		if n := pageNumber(f); out[n-1] == "" {
			out[n-1] = f
		}
	}
	return out
}

// lostPages reports whether a saved chapter has no pages left. A folder
// that's being replaced, or can't be read just now, isn't lost.
func (s *Service) lostPages(slug string, key int) bool {
	dir := s.store.ChapterDir(slug, key)
	if _, err := os.Stat(dir + ".old"); err == nil {
		return false
	}
	files, err := s.store.PageFiles(slug, key)
	return len(files) == 0 && (err == nil || errors.Is(err, fs.ErrNotExist))
}

// markLost makes a saved chapter whose pages are all gone a failed one, so
// opening it downloads it again.
func (s *Service) markLost(slug string, key int) (*Book, error) {
	b, err := s.update(slug, func(b *Book) error {
		if c := b.ByKey(key); c != nil && c.State == StateOK && s.lostPages(slug, key) {
			c.State, c.Error, c.Pages, c.Bytes = StateFailed, missingPages, 0, 0
		}
		return nil
	})
	if err == nil {
		s.emit("library", map[string]any{"slug": slug, "chapter": key})
	}
	return b, err
}

// PageResult says how downloading one page went: "saved", "mobile" if it
// needs mobile data nobody has allowed yet, or "check" if the site wants
// the person to verify first, at CheckURL.
type PageResult struct {
	Status   string `json:"status"`
	CheckURL string `json:"checkUrl,omitempty"`
}

// DownloadPage downloads one page (1 is the first) of a saved chapter
// again. The copy that's there, if any, stays until the new one is saved.
func (s *Service) DownloadPage(slug string, key, page int, mobile bool) (*PageResult, error) {
	if may := s.jobs.MayDownload; !mobile && may != nil && !may() {
		return &PageResult{Status: "mobile"}, nil
	}
	b, err := s.store.Load(slug)
	if err != nil {
		return nil, err
	}
	c := b.ByKey(key)
	if c == nil || c.State != StateOK {
		return nil, errors.New("that chapter isn't saved")
	}
	files, err := s.store.PageFiles(slug, key)
	if err != nil {
		return nil, err
	}
	total := len(inPlace(files, c.Pages))
	if page < 1 || page > total {
		return nil, fmt.Errorf("that chapter has %d pages", total)
	}
	ctx, cancel := context.WithTimeout(s.ctx, 2*time.Minute)
	defer cancel()
	data, ext, err := s.onePage(ctx, b, c, page, total)
	var check *fetch.CheckError
	if errors.As(err, &check) {
		return &PageResult{Status: "check", CheckURL: check.URL}, nil
	}
	if err != nil {
		return nil, friendly(err)
	}
	saved := c.SavedAt
	_, err = s.update(slug, func(b *Book) error {
		c := b.ByKey(key)
		if c == nil || c.State != StateOK || !c.SavedAt.Equal(saved) {
			return errors.New("that chapter has just changed. Open it again")
		}
		dir := s.store.ChapterDir(slug, key)
		name := fmt.Sprintf("%03d%s", page, ext)
		if err := library.ReplaceFile(filepath.Join(dir, name), data); err != nil {
			return friendly(err)
		}
		now, err := s.store.PageFiles(slug, key)
		if err != nil {
			return err
		}
		c.Bytes = 0
		for _, f := range now {
			p := filepath.Join(dir, f)
			if f != name && pageNumber(f) == page {
				_ = os.Remove(p) // the old copy, of another type
				continue
			}
			if fi, err := os.Stat(p); err == nil {
				c.Bytes += fi.Size()
			}
		}
		c.Pages = total
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.emit("library", map[string]any{"slug": slug, "chapter": key})
	return &PageResult{Status: "saved"}, nil
}

// onePage reads the site's list of pages, and gets one of them. If there
// aren't as many as were saved, it can't tell which page is which.
func (s *Service) onePage(ctx context.Context, b *Book, c *Chapter, page, total int) ([]byte, string, error) {
	imgs, referer, err := s.eng.Pages(ctx, b.SiteID, b.Vars, ChapterRef{Number: c.Number, Title: c.Title, URL: c.URL, ID: c.ID})
	if err != nil {
		return nil, "", err
	}
	if len(imgs) != total {
		return nil, "", fmt.Errorf("this chapter now has %d pages on the site, not %d, so one page can't be matched. Your copy is unchanged", len(imgs), total)
	}
	return s.eng.FetchImage(ctx, s.eng.Sites.ByID(b.SiteID), imgs[page-1], referer)
}
