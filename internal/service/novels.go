package service

import (
	"fmt"
	"time"

	"novelarchiver/internal/library"
)

// ---------- Library ----------

// NovelItem is a library card.
type NovelItem struct {
	Slug          string `json:"slug"`
	Title         string `json:"title"`
	Author        string `json:"author"`
	Cover         string `json:"cover"`
	Description   string `json:"description"`
	URL           string `json:"url"`
	Site          string `json:"site"`
	TotalChapters int    `json:"totalChapters"`
	RawCount      int    `json:"rawCount"`
	CleanCount    int    `json:"cleanCount"`
	FailedCount   int    `json:"failedCount"`
	LockedCount   int    `json:"lockedCount"`
	GoneCount     int    `json:"goneCount"`
	// UntranslatedCount is saved chapters of a foreign novel with no
	// English copy yet; TitleUntranslated, its title is still the original.
	UntranslatedCount int  `json:"untranslatedCount"`
	TitleUntranslated bool `json:"titleUntranslated"`
	// Translation says how the background translator is getting on (set
	// while something is left to translate).
	Translation *TranslateStatus `json:"translation,omitempty"`
	HasIndex    bool             `json:"hasIndex"`
	CatalogURL  string           `json:"catalogUrl"`
	SizeBytes   int64            `json:"sizeBytes"`
	SizeMb      string           `json:"sizeMb"`

	Status     string    `json:"status,omitempty"` // Ongoing, Completed, ...
	PendingCnt int       `json:"pendingCount"`
	RemovedCnt int       `json:"removedCount"`
	RevisedCnt int       `json:"revisedCount"`
	LastRead   int       `json:"lastRead"`
	LastReadAt time.Time `json:"lastReadAt"`
	// ListenedAt is when listen mode last played this book (zero: never).
	ListenedAt time.Time `json:"listenedAt,omitempty"`
	AddedAt    time.Time `json:"addedAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
	CheckedAt  time.Time `json:"checkedAt"`
	CrawlMode  bool      `json:"crawlMode"`

	// New chapters: how many, the numbers they run from and to, and how
	// many of them are saved.
	NewCount int `json:"newCount"`
	NewFirst int `json:"newFirst,omitempty"`
	NewLast  int `json:"newLast,omitempty"`
	NewSaved int `json:"newSaved"`
	// NewGet is how many of them can be downloaded now: not saved, paid,
	// gone or already waiting. NewPaid is how many are paid on the site.
	NewGet  int `json:"newGet"`
	NewPaid int `json:"newPaid"`
	// More: the site has no chapter list, and there's at least one more.
	More    bool `json:"more"`
	Waiting int  `json:"waiting"` // chapters waiting to download
	KeepUp  bool `json:"keepUp"`
	// ReadCount is how many chapters were read to the end; Finished, that
	// every chapter that can be read was; NextUnread, what to read next.
	ReadCount  int  `json:"readCount"`
	Finished   bool `json:"finished"`
	NextUnread int  `json:"nextUnread,omitempty"`
	// Para and Off are the line in LastRead; Back is the place left by
	// jumping to another chapter.
	Para int            `json:"para,omitempty"`
	Off  float64        `json:"off,omitempty"`
	Back *library.Place `json:"back,omitempty"`
	// CanGoBack names the site the book was changed from.
	CanGoBack string `json:"canGoBack,omitempty"`
}

func (a *Service) item(b *library.Book) NovelItem {
	ok, failed, locked, pending := b.Counts()
	size := a.store.Size(b.Slug)
	// The saved poster, else the site's poster link (works online; if it
	// fails to load, offline or hot-link blocked, the UI draws a cover).
	cover := a.coverPath(b)
	if cover == "" {
		cover = b.CoverURL
	}
	removed, revised := 0, 0
	for _, c := range b.Chapters {
		if c.Removed {
			removed++
		}
		if c.Revised != "" {
			revised++
		}
	}
	r := a.store.Reading(b.Slug)
	it := NovelItem{
		Slug: b.Slug, Title: b.Title, Author: b.Author, Cover: cover, Description: b.Description,
		URL: b.URL, Site: b.SiteName, TotalChapters: len(b.Chapters),
		RawCount: ok, CleanCount: ok, FailedCount: failed, LockedCount: locked, GoneCount: b.GoneCount(),
		UntranslatedCount: a.untranslated(b), TitleUntranslated: b.Foreign() && b.OriginalTitle != "" && b.Title == b.OriginalTitle,
		HasIndex: ok > 0, CatalogURL: "/library/" + b.Slug + "/",
		SizeBytes: size, SizeMb: fmt.Sprintf("%.1f MB", float64(size)/(1<<20)),
		Status: b.Status, PendingCnt: pending, RemovedCnt: removed, RevisedCnt: revised,
		LastRead: r.Chapter, LastReadAt: r.At, ListenedAt: r.ListenedAt, AddedAt: b.AddedAt, UpdatedAt: b.UpdatedAt, CheckedAt: b.CheckedAt,
		CrawlMode: b.TOCMode == "crawl",
	}
	if b.Translating() && (it.UntranslatedCount > 0 || it.TitleUntranslated) {
		it.Translation = a.translateStatus(b.Slug)
	}
	it.More, it.Waiting, it.KeepUp = b.NextURL != "", b.WantedCount(), b.KeepUp
	it.Para, it.Off, it.Back = r.Para, r.Off, r.Back
	if b.Previous != nil {
		it.CanGoBack = b.Previous.SiteName
	}
	can, read := 0, 0
	first := 0 // the first unread chapter anywhere, for someone who skipped some
	for _, c := range b.Chapters {
		if c.New {
			if it.NewCount == 0 {
				it.NewFirst = c.Number
			}
			it.NewCount, it.NewLast = it.NewCount+1, c.Number
			switch {
			case c.State == library.StateOK:
				it.NewSaved++
			case c.State == library.StateLocked:
				it.NewPaid++
			case c.State != library.StateGone && !c.Wanted:
				it.NewGet++
			}
		}
		if c.State == library.StateLocked || c.State == library.StateGone {
			continue
		}
		can++
		if r.HasRead(c.ID()) {
			read++
			continue
		}
		if first == 0 {
			first = c.Number
		}
		if it.NextUnread == 0 && c.Number >= r.Chapter {
			it.NextUnread = c.Number
		}
	}
	if it.NextUnread == 0 {
		it.NextUnread = first
	}
	it.ReadCount, it.Finished = read, can > 0 && read == can
	return it
}

// GetNovels lists the library.
func (a *Service) GetNovels() ([]NovelItem, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	books, err := a.store.List()
	if err != nil {
		return nil, err
	}
	out := make([]NovelItem, 0, len(books))
	for _, b := range books {
		out = append(out, a.item(b))
	}
	return out, nil
}

// NovelDetail is GetNovel's result.
type NovelDetail struct {
	NovelItem
	ImageBytes int64        `json:"imageBytes"`
	Chapters   []ChapterRow `json:"chapters"`
}

// ChapterRow is one TOC row for the details panel.
type ChapterRow struct {
	ID        int    `json:"id"`
	Number    int    `json:"number"`
	Title     string `json:"title"`
	State     string `json:"state"`
	Error     string `json:"error,omitempty"`
	ReaderURL string `json:"readerUrl"`
	IsClean   bool   `json:"isClean"`
	Words     int    `json:"words,omitempty"`
	Revised   string `json:"revised,omitempty"`
	Removed   bool   `json:"removed,omitempty"`
	Waiting   bool   `json:"waiting,omitempty"`
	New       bool   `json:"new,omitempty"`
	Read      bool   `json:"read,omitempty"`
	Original  bool   `json:"original,omitempty"` // not in English yet
}

// GetNovel returns a book with its chapter list.
func (a *Service) GetNovel(slug string) (*NovelDetail, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	b, err := a.store.Load(slug)
	if err != nil {
		return nil, err
	}
	d := &NovelDetail{NovelItem: a.item(b), ImageBytes: a.store.ImageBytes(b.Slug), Chapters: []ChapterRow{}}
	r := a.store.Reading(b.Slug)
	for _, c := range b.Chapters {
		d.Chapters = append(d.Chapters, ChapterRow{
			ID: c.ID(), Number: c.Number, Title: c.Title, State: c.State, Error: c.Error,
			ReaderURL: fmt.Sprintf("/library/%s/%d", b.Slug, c.Number), IsClean: c.State == library.StateOK,
			Words: c.Words, Revised: c.Revised, Removed: c.Removed,
			Waiting: c.Wanted, New: c.New, Read: r.HasRead(c.ID()),
			Original: c.State == library.StateOK && b.Translating() && !c.Translated,
		})
	}
	return d, nil
}

// SystemStats are library totals.
type SystemStats struct {
	TotalNovels        int    `json:"totalNovels"`
	TotalRawChapters   int    `json:"totalRawChapters"`
	TotalCleanChapters int    `json:"totalCleanChapters"`
	TotalBytes         int64  `json:"totalBytes"`
	SizeMb             string `json:"sizeMb"`
	LibraryPath        string `json:"libraryPath"`
}

// GetSystemStats sums the library.
func (a *Service) GetSystemStats() (*SystemStats, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	books, err := a.store.List()
	if err != nil {
		return nil, err
	}
	s := &SystemStats{TotalNovels: len(books), LibraryPath: a.store.Root}
	for _, b := range books {
		ok, _, _, _ := b.Counts()
		s.TotalRawChapters += ok
		s.TotalCleanChapters += ok
		s.TotalBytes += a.store.Size(b.Slug)
	}
	s.SizeMb = fmt.Sprintf("%.1f MB", float64(s.TotalBytes)/(1<<20))
	return s, nil
}

// SetReading records the chapter that was opened (also done by the reader).
func (a *Service) SetReading(slug string, chapter int) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.store.SetReading(slug, chapter)
}

// SetLine records the line being read: the paragraph at the top of the
// screen, and how far through it the top is (0 to 1).
func (a *Service) SetLine(slug string, chapter, para int, off float64) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.store.SetLine(slug, chapter, para, off)
}

// MarkRead marks chapters from..to (inclusive) read or unread.
func (a *Service) MarkRead(slug string, from, to int, read bool) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.store.MarkRead(slug, from, to, read)
}

// GoBack returns to the place left by jumping to another chapter, and
// returns its chapter number (0: there was none). DropBack forgets it.
func (a *Service) GoBack(slug string) (int, error) {
	if err := a.ready(); err != nil {
		return 0, err
	}
	return a.store.GoBack(slug)
}

// DropBack forgets the place left by jumping to another chapter.
func (a *Service) DropBack(slug string) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.store.DropBack(slug)
}

// ClearNew takes the New label off all of a novel's chapters.
func (a *Service) ClearNew(slug string) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.store.ClearNew(slug)
}

// SetKeepUp sets whether new chapters are downloaded when they're found.
// Turning it on downloads nothing by itself.
func (a *Service) SetKeepUp(slug string, on bool) error {
	if err := a.ready(); err != nil {
		return err
	}
	_, err := a.store.Update(slug, func(b *library.Book) error {
		b.KeepUp = on
		return nil
	})
	return err
}

// AuditNovel reports chapter states.
func (a *Service) AuditNovel(slug string) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	b, err := a.store.Load(slug)
	if err != nil {
		return nil, err
	}
	ok, failed, locked, pending := b.Counts()
	var invalid []int
	for _, c := range b.Chapters {
		if c.State == library.StateFailed || c.State == library.StatePending {
			invalid = append(invalid, c.Number)
		}
	}
	return map[string]any{
		"total": len(b.Chapters), "validCount": ok, "invalidCount": failed + pending,
		"failed": failed, "pending": pending, "locked": locked, "invalid": invalid,
	}, nil
}

func (a *Service) untranslated(b *library.Book) int {
	if a.arch == nil {
		return 0
	}
	return a.arch.Untranslated(b)
}

// DeleteNovel stops a novel's jobs, then removes it and all its files.
func (a *Service) DeleteNovel(slug string) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	a.jobs.Drop(Novel, slug)
	if err := a.store.DeleteBook(slug); err != nil {
		return nil, err
	}
	a.emitRaw("library", map[string]any{"slug": slug, "deleted": true})
	return map[string]any{"success": true, "slug": slug}, nil
}

// DeleteChapters frees space by deleting downloaded chapters from..to.
func (a *Service) DeleteChapters(slug string, from, to int) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	n, err := a.store.DeleteChapters(slug, from, to)
	if err != nil {
		return nil, err
	}
	return map[string]any{"deleted": n, "sizeBytes": a.store.Size(slug)}, nil
}

// DeleteImages removes a novel's chapter images.
func (a *Service) DeleteImages(slug string) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	if err := a.store.DeleteImages(slug); err != nil {
		return nil, err
	}
	return map[string]any{"sizeBytes": a.store.Size(slug)}, nil
}
