// Package library stores downloaded novels on disk:
//
//	<root>/<slug>/book.json          metadata + chapter list + per-chapter state
//	<root>/<slug>/cover.<ext>        downloaded cover
//	<root>/<slug>/chapters/0001.html sanitised chapter fragment (no CSS)
//	<root>/<slug>/img/<hash>.<ext>   images used inside chapters
package library

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"novelarchiver/internal/clean"
)

// Chapter states.
const (
	StatePending = ""
	StateOK      = "ok"
	StateFailed  = "failed"
	StateLocked  = "locked"
	// StateGone is a chapter number the site doesn't have (a numbered-URL
	// site that skipped it). It isn't a failure, and Retry leaves it alone.
	StateGone = "gone"
)

// Chapter is one entry of a stored book.
type Chapter struct {
	Number int `json:"number"`
	// File names the chapter's files and never changes, so when a site
	// adds a chapter near the start and later numbers move, every saved
	// file still belongs to its own chapter. 0 means the same as Number.
	// Use ID() to read it.
	File int `json:"file,omitempty"`
	// Wanted means the chapter was asked for and is waiting to download
	// (on a saved chapter: to be downloaded again). A chapter that is
	// neither saved nor wanted is never downloaded by itself.
	Wanted bool `json:"wanted,omitempty"`
	// New marks a chapter a check found that hasn't been opened yet.
	New    bool   `json:"new,omitempty"`
	Title  string `json:"title"`
	URL    string `json:"url,omitempty"`
	Index  int    `json:"index"`
	Locked bool   `json:"locked,omitempty"`
	// AltURL is where the chapter really is, when the guessed URL (numbered
	// TOCs) was wrong and the previous chapter's Next link led elsewhere.
	AltURL string `json:"altUrl,omitempty"`
	State  string `json:"state,omitempty"`
	Error  string `json:"error,omitempty"`
	Words  int    `json:"words,omitempty"`
	// Revised is the date (YYYY-MM-DD) an update found the site's text had
	// changed and replaced the saved copy.
	Revised string `json:"revised,omitempty"`
	// Removed marks a saved chapter the site no longer lists. Its file is
	// kept; it is never deleted silently.
	Removed bool `json:"removed,omitempty"`
	// TitleOriginal is the chapter title in the novel's own language, when
	// Title holds its English translation.
	TitleOriginal string `json:"titleOriginal,omitempty"`
	// Translated means an English copy of the chapter is saved next to the
	// original (chapters/0001.en.html). TranslateError says why the last
	// try failed; the next update tries again.
	Translated     bool   `json:"translated,omitempty"`
	TranslateError string `json:"translateError,omitempty"`
}

// Book is the contents of book.json.
type Book struct {
	Slug            string            `json:"slug"`
	SiteID          string            `json:"siteId"`
	SiteName        string            `json:"siteName"`
	URL             string            `json:"url"`
	Title           string            `json:"title"`
	Author          string            `json:"author"`
	Description     string            `json:"description"`
	Status          string            `json:"status,omitempty"`
	CoverURL        string            `json:"coverUrl,omitempty"`
	CoverFile       string            `json:"coverFile,omitempty"`
	TOCMode         string            `json:"tocMode"`
	FirstChapterURL string            `json:"firstChapterUrl,omitempty"`
	Vars            map[string]string `json:"vars,omitempty"`
	Chapters        []Chapter         `json:"chapters"`
	AddedAt         time.Time         `json:"addedAt"`
	UpdatedAt       time.Time         `json:"updatedAt"`
	// CheckedAt is when an update last finished for this book.
	CheckedAt time.Time `json:"checkedAt,omitempty"`
	// AutoTriedAt is when the check at app start last tried this book.
	AutoTriedAt time.Time `json:"autoTriedAt,omitzero"`

	// Schema is the version of this file; see Migrate.
	Schema int `json:"schema,omitempty"`
	// NextID is the first chapter ID that has never been used.
	NextID int `json:"nextId,omitempty"`
	// KeepUp downloads chapters that checks find. When it is off, they
	// are only listed.
	KeepUp bool `json:"keepUp,omitempty"`
	// NextURL is the link after the last chapter, for a site with no
	// chapter list ("" = none known). CrawlTo is how far to follow such
	// links: 0 = don't, -1 = to the end, N = up to chapter N.
	NextURL string `json:"nextUrl,omitempty"`
	CrawlTo int    `json:"crawlTo,omitempty"`
	// CrawlNew marks the chapters found that way as New.
	CrawlNew bool `json:"crawlNew,omitempty"`
	// Short remembers a suspiciously short chapter list (see ShortList).
	Short *ShortList `json:"short,omitempty"`
	// Previous is where the book came from before its site was changed.
	Previous *OldSource `json:"previous,omitempty"`

	// Language is "zh", "ja" or "ko" for a novel that is translated to
	// English as it downloads; empty for English novels.
	Language string `json:"language,omitempty"`
	// OriginalTitle, OriginalAuthor and OriginalDescription keep the
	// novel's details in its own language; Title etc. hold the English.
	OriginalTitle       string `json:"originalTitle,omitempty"`
	OriginalAuthor      string `json:"originalAuthor,omitempty"`
	OriginalDescription string `json:"originalDescription,omitempty"`
	// NoTranslate keeps a foreign novel in its own language only.
	NoTranslate bool `json:"noTranslate,omitempty"`
	// Names are the user's fixes for names the translation gets wrong or
	// spells differently between chapters: original -> English.
	Names map[string]string `json:"names,omitempty"`
}

// ShortList is a chapter list that was refused because most of the known
// chapters were missing from it. Sites do sometimes take chapters down for
// good, so the same list is accepted once it has stayed the same for a day.
type ShortList struct {
	Hash string    `json:"hash"`
	Seen time.Time `json:"seen"`
}

// OldSource is enough of a book's earlier site to go back to it.
type OldSource struct {
	SiteID          string            `json:"siteId"`
	SiteName        string            `json:"siteName"`
	URL             string            `json:"url"`
	Status          string            `json:"status,omitempty"`
	CoverURL        string            `json:"coverUrl,omitempty"`
	FirstChapterURL string            `json:"firstChapterUrl,omitempty"`
	Vars            map[string]string `json:"vars,omitempty"`
	Chapters        []Chapter         `json:"chapters"`
}

// Foreign reports whether the book is in another language than English.
func (b *Book) Foreign() bool { return b.Language != "" && b.Language != "en" }

// Translating reports whether the book's chapters are translated.
func (b *Book) Translating() bool { return b.Foreign() && !b.NoTranslate }

// Counts summarises chapter states.
func (b *Book) Counts() (ok, failed, locked, pending int) {
	for _, c := range b.Chapters {
		switch c.State {
		case StateOK:
			ok++
		case StateFailed:
			failed++
		case StateLocked:
			locked++
		case StateGone:
			// not on the site: in no bucket
		default:
			pending++
		}
	}
	return
}

// GoneCount is how many chapter numbers the site doesn't have.
func (b *Book) GoneCount() int {
	n := 0
	for _, c := range b.Chapters {
		if c.State == StateGone {
			n++
		}
	}
	return n
}

// Store is the on-disk library.
type Store struct {
	Root string
	mu   sync.Mutex // writes of book.json
	rmu  sync.Mutex // writes of reading.json
	ids  idCache
	// cache holds the last few books used, already read.
	cache bookCache
	sizes sync.Map // slug -> bookSize
	// renumbered are told when a book's chapter numbers change.
	renumbered []func(slug string)
}

// DefaultRoot is %AppData%/NovelArchiver/library (or the platform
// equivalent). NOVELARCHIVER_LIBRARY overrides it. The folder and
// variable keep their pre-InkShelfs names so existing libraries carry over.
func DefaultRoot() string {
	if v := os.Getenv("NOVELARCHIVER_LIBRARY"); v != "" {
		return v
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		dir, _ = os.UserHomeDir()
	}
	return filepath.Join(dir, "NovelArchiver", "library")
}

// Open creates the root directory if needed.
func Open(root string) (*Store, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, err
	}
	return &Store{Root: abs}, nil
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// Slugify makes a filesystem-safe folder name.
func Slugify(s string) string {
	s = slugRe.ReplaceAllString(strings.ToLower(s), "-")
	s = strings.Trim(s, "-")
	if len(s) > 80 {
		s = strings.Trim(s[:80], "-")
	}
	if s == "" {
		s = "novel"
	}
	return s
}

// validSlug guards every path built from a slug coming from the UI.
func validSlug(slug string) error {
	if slug == "" || slug != Slugify(slug) {
		return fmt.Errorf("invalid novel id %q", slug)
	}
	return nil
}

func (s *Store) dir(slug string) string { return filepath.Join(s.Root, slug) }

// ChapterPath is where a chapter fragment lives.
func (s *Store) ChapterPath(slug string, num int) string {
	return s.ChapterFile(slug, s.FileID(slug, num))
}

// ChapterFile is ChapterPath for a chapter ID instead of its number.
func (s *Store) ChapterFile(slug string, id int) string {
	return filepath.Join(s.dir(slug), "chapters", fmt.Sprintf("%04d.html", id))
}

// TranslationPath is where a chapter's English translation lives.
func (s *Store) TranslationPath(slug string, num int) string {
	return s.TranslationFile(slug, s.FileID(slug, num))
}

// TranslationFile is TranslationPath for a chapter ID.
func (s *Store) TranslationFile(slug string, id int) string {
	return filepath.Join(s.dir(slug), "chapters", fmt.Sprintf("%04d.en.html", id))
}

// WriteTranslation stores a chapter's English translation.
func (s *Store) WriteTranslation(slug string, num int, html string) error {
	return s.WriteTranslationID(slug, s.FileID(slug, num), html)
}

// WriteTranslationID is WriteTranslation for a chapter ID.
func (s *Store) WriteTranslationID(slug string, id int, html string) error {
	return replaceFile(s.TranslationFile(slug, id), []byte(html))
}

// ReadTranslation loads a chapter's English translation.
func (s *Store) ReadTranslation(slug string, num int) (string, error) {
	if err := validSlug(slug); err != nil {
		return "", err
	}
	b, err := os.ReadFile(s.TranslationPath(slug, num))
	return string(b), err
}

// ImageDir holds chapter images.
func (s *Store) ImageDir(slug string) string { return filepath.Join(s.dir(slug), "img") }

// FindByURL returns the slug of a stored book with this source URL.
func (s *Store) FindByURL(u string) string {
	books, _ := s.List()
	norm := func(x string) string {
		x = strings.TrimPrefix(strings.TrimPrefix(x, "https://"), "http://")
		return strings.TrimRight(strings.TrimPrefix(x, "www."), "/")
	}
	for _, b := range books {
		if norm(b.URL) == norm(u) {
			return b.Slug
		}
	}
	return ""
}

// NewSlug picks an unused slug for a title.
func (s *Store) NewSlug(title string) string {
	base := Slugify(title)
	slug := base
	for i := 2; ; i++ {
		if _, err := os.Stat(s.dir(slug)); errors.Is(err, fs.ErrNotExist) {
			return slug
		}
		slug = fmt.Sprintf("%s-%d", base, i)
	}
}

// Load reads book.json.
func (s *Store) Load(slug string) (*Book, error) {
	if err := validSlug(slug); err != nil {
		return nil, err
	}
	path := filepath.Join(s.dir(slug), "book.json")
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if b := s.cache.get(slug, st); b != nil {
		return b, nil
	}
	data, err := readShared(path)
	if err != nil {
		return nil, err
	}
	var b Book
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, err
	}
	// If it was replaced after st was read, the entry just won't match.
	s.cache.put(slug, st, &b)
	return &b, nil
}

// Save writes the whole of book.json. Use it only for a book nothing else
// can be changing (one that is being created). Everything else goes through
// Update, or it would undo what another job just recorded.
func (s *Store) Save(b *Book) error {
	if err := validSlug(b.Slug); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.save(b)
}

// Update loads the book, lets f change it and saves it, with no other
// change in between. Returning an error from f saves nothing. It returns
// the book as saved.
func (s *Store) Update(slug string, f func(b *Book) error) (*Book, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.Load(slug)
	if err != nil {
		return nil, err
	}
	if err := f(b); err != nil {
		return nil, err
	}
	return b, s.save(b)
}

// Exclusive runs f while nothing else changes a book or a reading place. f
// can read them, but must not call Update, Save or UpdateReading.
func (s *Store) Exclusive(f func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rmu.Lock()
	defer s.rmu.Unlock()
	return f()
}

// save writes book.json atomically (temp file + rename), so a crash never
// leaves a half-written file. Callers hold s.mu.
func (s *Store) save(b *Book) error {
	b.UpdatedAt = time.Now()
	if b.AddedAt.IsZero() {
		b.AddedAt = b.UpdatedAt
	}
	dir := s.dir(b.Slug)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "book.json")
	s.ids.forget(b.Slug)
	s.cache.forget(b.Slug)
	if err := replaceFile(path, data); err != nil {
		return err
	}
	if st, err := os.Stat(path); err == nil {
		s.cache.put(b.Slug, st, b)
	}
	s.ids.forget(b.Slug)
	return nil
}

// List returns every stored book, newest first.
func (s *Store) List() ([]*Book, error) {
	entries, err := os.ReadDir(s.Root)
	if err != nil {
		return nil, err
	}
	var out []*Book
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if b, err := s.Load(e.Name()); err == nil {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

// WriteChapter stores a cleaned fragment. The old copy stays until the new
// one is completely written.
func (s *Store) WriteChapter(slug string, num int, html string) error {
	return s.WriteChapterID(slug, s.FileID(slug, num), html)
}

// WriteChapterID is WriteChapter for a chapter ID.
func (s *Store) WriteChapterID(slug string, id int, html string) error {
	return replaceFile(s.ChapterFile(slug, id), []byte(html))
}

// ReadChapterID is ReadChapter for a chapter ID.
func (s *Store) ReadChapterID(slug string, id int) (string, error) {
	if err := validSlug(slug); err != nil {
		return "", err
	}
	b, err := os.ReadFile(s.ChapterFile(slug, id))
	return clean.Saved(string(b)), err
}

// ReadChapter loads a cleaned fragment. Chapters saved before the cleaner
// removed a site's repeated text are repaired as they're read: the reader,
// listen mode and exports all read them here, so they agree on the text,
// and the saved file isn't touched.
func (s *Store) ReadChapter(slug string, num int) (string, error) {
	if err := validSlug(slug); err != nil {
		return "", err
	}
	b, err := os.ReadFile(s.ChapterPath(slug, num))
	return clean.Saved(string(b)), err
}

// ImageName is the stored file name for an image URL.
func ImageName(url, contentType string) string {
	h := sha1.Sum([]byte(url))
	ext := ".jpg"
	switch {
	case strings.Contains(contentType, "png"), strings.HasSuffix(strings.ToLower(url), ".png"):
		ext = ".png"
	case strings.Contains(contentType, "webp"), strings.HasSuffix(strings.ToLower(url), ".webp"):
		ext = ".webp"
	case strings.Contains(contentType, "gif"), strings.HasSuffix(strings.ToLower(url), ".gif"):
		ext = ".gif"
	}
	return hex.EncodeToString(h[:8]) + ext
}

// WriteFile stores an arbitrary file (cover or image) under the book folder.
func (s *Store) WriteFile(slug, rel string, data []byte) error {
	p := filepath.Join(s.dir(slug), filepath.FromSlash(rel))
	if !strings.HasPrefix(p, s.dir(slug)+string(os.PathSeparator)) {
		return fmt.Errorf("bad path %q", rel)
	}
	return replaceFile(p, data)
}

// AudioDir is where listen mode keeps a book's rendered audio. It is a
// cache: never backed up, and safe to delete at any time.
func (s *Store) AudioDir(slug string) string { return filepath.Join(s.dir(slug), "audio") }

// FilePath resolves a file inside a book folder, refusing path escapes.
func (s *Store) FilePath(slug, rel string) (string, error) {
	if err := validSlug(slug); err != nil {
		return "", err
	}
	p := filepath.Join(s.dir(slug), filepath.FromSlash(rel))
	if !strings.HasPrefix(p, s.dir(slug)+string(os.PathSeparator)) {
		return "", fmt.Errorf("bad path %q", rel)
	}
	return p, nil
}

// DeleteBook removes a novel completely.
func (s *Store) DeleteBook(slug string) error {
	if err := validSlug(slug); err != nil {
		return err
	}
	return os.RemoveAll(s.dir(slug))
}

// DeleteChapters frees space by removing downloaded chapters from..to
// (inclusive). They stay in the chapter list as not saved, and nothing
// downloads them again until they're asked for.
func (s *Store) DeleteChapters(slug string, from, to int) (int, error) {
	if from < 1 || to < from {
		return 0, fmt.Errorf("invalid range %d–%d", from, to)
	}
	n := 0
	_, err := s.Update(slug, func(b *Book) error {
		for i := range b.Chapters {
			c := &b.Chapters[i]
			if c.Number < from || c.Number > to || c.State != StateOK {
				continue
			}
			if err := os.Remove(s.ChapterFile(slug, c.ID())); err == nil || errors.Is(err, fs.ErrNotExist) {
				_ = os.Remove(s.TranslationFile(slug, c.ID()))
				c.State, c.Words, c.Wanted, c.Translated, c.TranslateError, c.Revised = StatePending, 0, false, false, "", ""
				n++
			}
		}
		return nil
	})
	return n, err
}

// DeleteImages removes chapter images (text stays readable; images show as
// broken until re-downloaded).
func (s *Store) DeleteImages(slug string) error {
	if err := validSlug(slug); err != nil {
		return err
	}
	return os.RemoveAll(s.ImageDir(slug))
}

// Size returns the bytes used by one book.
func (s *Store) Size(slug string) int64 {
	if v, ok := s.sizes.Load(slug); ok && v.(bookSize).current() {
		return v.(bookSize).total
	}
	z := bookSize{at: time.Now(), dirs: map[string]time.Time{}}
	_ = filepath.WalkDir(s.dir(slug), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			// Not d.Info: on Windows that can be an old time.
			if info, err := os.Stat(path); err == nil {
				z.dirs[path] = info.ModTime()
			}
		} else if info, err := d.Info(); err == nil {
			z.total += info.Size()
		}
		return nil
	})
	s.sizes.Store(slug, z)
	return z.total
}

// bookSize is a book's size on disk when its folders were last changed.
// Files are saved by replacing them, which changes their folder, so
// looking at the folders is enough. A big library has too many files to
// look at each one every time it's shown.
type bookSize struct {
	total int64
	at    time.Time // when it was added up
	dirs  map[string]time.Time
}

func (z bookSize) current() bool {
	for path, changed := range z.dirs {
		// Some drives keep times to 2 seconds, so a change straight after
		// adding it up could leave the folder's time the same.
		if z.at.Sub(changed) < 2*time.Second {
			return false
		}
		if info, err := os.Stat(path); err != nil || !info.ModTime().Equal(changed) {
			return false
		}
	}
	return len(z.dirs) > 0
}

// ImageBytes returns the bytes used by a book's chapter images.
func (s *Store) ImageBytes(slug string) int64 {
	var total int64
	_ = filepath.WalkDir(s.ImageDir(slug), func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}
