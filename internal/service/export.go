package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"novelarchiver/internal/export"
	"novelarchiver/internal/source"
)

// ExportResult describes a written EPUB.
type ExportResult struct {
	Path     string `json:"path"`
	FileName string `json:"fileName"`
	Chapters int    `json:"chapters"`
	Images   int    `json:"images"`
	SizeMb   string `json:"sizeMb"`
}

// EPUBFileName suggests a file name for a novel's EPUB.
func (a *Service) EPUBFileName(slug string) string {
	if a.store == nil {
		return "novel.epub"
	}
	if b, err := a.store.Load(slug); err == nil {
		return export.FileName(b.Title)
	}
	return export.FileName(slug)
}

// ExportEPUB writes the downloaded chapters (from..to, 0 = all) of a novel
// to dest as an EPUB file.
func (a *Service) ExportEPUB(slug, dest string, from, to int) (*ExportResult, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	res, err := export.EPUBFile(a.store, slug, dest, export.Options{From: from, To: to})
	if err != nil {
		return nil, err
	}
	return &ExportResult{Path: dest, FileName: filepath.Base(dest), Chapters: res.Chapters, Images: res.Images,
		SizeMb: fmt.Sprintf("%.1f MB", float64(res.Bytes)/(1<<20))}, nil
}

// coverData fetches the preview cover (plain HTTP, then the site browser)
// and returns it as a data: URL, or "" if it can't be fetched.
func (a *Service) coverData(n *source.Novel) string {
	if n.Cover == "" || a.arch == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	page, err := a.arch.GetFile(ctx, n.Cover, n.URL)
	if err != nil || len(page.Body) > 3<<20 {
		return ""
	}
	ct := page.Header.Get("Content-Type")
	if i := strings.Index(ct, ";"); i >= 0 {
		ct = ct[:i]
	}
	if !strings.HasPrefix(ct, "image/") {
		ct = http.DetectContentType(page.Body)
	}
	return "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(page.Body)
}
