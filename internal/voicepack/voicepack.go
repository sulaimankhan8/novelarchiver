// Package voicepack downloads listen mode's voice: the Phonon 31M English
// model and its 37 English voices (Apache-2.0, from Gradium's Hugging Face
// repositories, pinned to one revision). Every file is checked against the
// SHA-256 in the embedded manifest, downloads resume after an interruption,
// and the finished pack replaces the old folder only once it is complete.
package voicepack

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// File is one file of a pack.
type File struct {
	Path   string `json:"path"` // inside the pack folder
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Pack is a downloadable voice.
type Pack struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	License string `json:"license"`
	Source  string `json:"source"`
	Files   []File `json:"files"`
}

var (
	//go:embed phonon-31m-en.json
	phononJSON []byte
	//go:embed voicehost-win-x64.json
	voiceHostJSON []byte
)

func mustPack(data []byte) Pack {
	var p Pack
	if err := json.Unmarshal(data, &p); err != nil {
		panic("voicepack: bad embedded manifest: " + err.Error())
	}
	return p
}

// Phonon is the default English voice: the model and its English voices,
// from Gradium's Hugging Face repositories.
func Phonon() Pack { return mustPack(phononJSON) }

// VoiceHost is the voice program (inkshelfs-voice.exe and Phonon's
// runtime, ptts_ffi.dll), from the InkShelfs GitHub release it names. It is
// a separate download so InkShelfs.exe stays one small file for everyone
// who never listens. scripts/build_voice.ps1 -Release rewrites its manifest.
func VoiceHost() Pack { return mustPack(voiceHostJSON) }

// Bytes is the pack's download size.
func (p Pack) Bytes() int64 {
	var n int64
	for _, f := range p.Files {
		n += f.Size
	}
	return n
}

// Dir is where a pack is installed under base (…\InkShelfs\voices).
func (p Pack) Dir(base string) string { return filepath.Join(base, p.ID) }

// marker records which pack version a folder holds.
const marker = "pack.json"

// Installed reports whether this version of the pack is in dir with every
// file at the right size. (It doesn't hash 75 MB on every start; Download
// verified the hashes.)
func (p Pack) Installed(dir string) bool {
	var m struct{ ID, Version string }
	data, err := os.ReadFile(filepath.Join(dir, marker))
	if err != nil || json.Unmarshal(data, &m) != nil || m.ID != p.ID || m.Version != p.Version {
		return false
	}
	for _, f := range p.Files {
		st, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f.Path)))
		if err != nil || st.Size() != f.Size {
			return false
		}
	}
	return true
}

// Progress reports a download.
type Progress struct {
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
	File  string `json:"file"`
}

// Client is the HTTP client used for downloads (replaceable in tests).
var Client = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	ResponseHeaderTimeout: 30 * time.Second,
	IdleConnTimeout:       30 * time.Second,
}}

// ErrChecksum means a downloaded file didn't match the manifest.
var ErrChecksum = errors.New("a downloaded file was damaged (checksum mismatch); please try again")

// Download installs the pack into dir. Files go into dir+".partial" first;
// a partial file is resumed with a Range request. Progress is reported
// about every 250 ms.
func Download(ctx context.Context, p Pack, dir string, onProgress func(Progress)) error {
	if p.Installed(dir) {
		return nil
	}
	stage := dir + ".partial"
	total := p.Bytes()
	var done int64
	last := time.Time{}
	report := func(file string, force bool) {
		if onProgress != nil && (force || time.Since(last) > 250*time.Millisecond) {
			last = time.Now()
			onProgress(Progress{Done: done, Total: total, File: file})
		}
	}
	for _, f := range p.Files {
		dst := filepath.Join(stage, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		// Reuse a finished file from the old install or an earlier attempt.
		if ok, _ := matches(dst, f); ok {
			done += f.Size
			report(f.Path, false)
			continue
		}
		if old := filepath.Join(dir, filepath.FromSlash(f.Path)); fileExists(old) {
			if ok, _ := matches(old, f); ok {
				if err := copyFile(old, dst); err == nil {
					done += f.Size
					report(f.Path, false)
					continue
				}
			}
		}
		if err := fetch(ctx, f, dst, func(n int64) { done += n; report(f.Path, false) }); err != nil {
			return err
		}
		if ok, err := matches(dst, f); err != nil || !ok {
			_ = os.Remove(dst)
			if err != nil {
				return err
			}
			return fmt.Errorf("%s: %w", f.Path, ErrChecksum)
		}
	}
	report("", true)
	m, _ := json.Marshal(map[string]string{"ID": p.ID, "Version": p.Version})
	if err := os.WriteFile(filepath.Join(stage, marker), m, 0o644); err != nil {
		return err
	}
	// Swap the finished pack in.
	old := dir + ".old"
	_ = os.RemoveAll(old)
	if fileExists(dir) {
		if err := os.Rename(dir, old); err != nil {
			return fmt.Errorf("the old voice files are in use; close InkShelfs' voice and try again: %w", err)
		}
	}
	if err := os.Rename(stage, dir); err != nil {
		_ = os.Rename(old, dir)
		return err
	}
	_ = os.RemoveAll(old)
	return nil
}

// fetch downloads f into dst, resuming a partial file.
func fetch(ctx context.Context, f File, dst string, progress func(int64)) error {
	var have int64
	if st, err := os.Stat(dst); err == nil && st.Size() < f.Size {
		have = st.Size()
	} else if err == nil {
		_ = os.Remove(dst) // too big: start over
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "InkShelfs")
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	resp, err := Client.Do(req)
	if err != nil {
		return friendly(err)
	}
	defer resp.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY
	switch {
	case resp.StatusCode == http.StatusPartialContent && have > 0:
		flags |= os.O_APPEND
		progress(have)
	case resp.StatusCode == http.StatusOK:
		flags |= os.O_TRUNC
	default:
		return fmt.Errorf("download of %s failed: %s", f.Path, resp.Status)
	}
	out, err := os.OpenFile(dst, flags, 0o644)
	if err != nil {
		return err
	}
	buf := make([]byte, 256<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := out.Write(buf[:n]); err != nil {
				out.Close()
				return err
			}
			progress(int64(n))
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			out.Close()
			return friendly(rerr)
		}
	}
	return out.Close()
}

func matches(path string, f File) (bool, error) {
	st, err := os.Stat(path)
	if err != nil || st.Size() != f.Size {
		return false, nil
	}
	in, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer in.Close()
	h := sha256.New()
	if _, err := io.Copy(h, in); err != nil {
		return false, err
	}
	return strings.EqualFold(hex.EncodeToString(h.Sum(nil)), f.SHA256), nil
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func friendly(err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	return fmt.Errorf("couldn't download the voice (check your internet connection): %w", err)
}
