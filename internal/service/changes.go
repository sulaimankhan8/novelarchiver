package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"novelarchiver/internal/library"
)

// changeSet puts a group of prepared files and folders in place, all or
// none. What it replaces is set aside first, and the list of changes is
// saved before the first one is made. If it stops part way, for any reason,
// undo puts everything back: straight away, or the next time the app
// starts.
type changeSet struct {
	path string // the saved list; it exists only while changes are being made
	list []change
}

// change moves From to To. If something is at To, it's set aside as Old.
type change struct {
	From string `json:"from"`
	To   string `json:"to"`
	Old  string `json:"old"`
}

// add plans a move. from and old have to be on the same disk as to, in
// folders nothing else uses.
func (c *changeSet) add(from, to, oldDir string) {
	c.list = append(c.list, change{From: from, To: to, Old: filepath.Join(oldDir, fmt.Sprint(len(c.list)))})
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// testMove, when tests set it, runs before every move and can fail it.
var testMove func(from, to string) error

// move renames, trying again for a moment if Windows has a file open.
func move(from, to string) error {
	if testMove != nil {
		if err := testMove(from, to); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	var err error
	for i := 0; i < 40; i++ {
		if err = os.Rename(from, to); err == nil || errors.Is(err, fs.ErrNotExist) {
			return err
		}
		time.Sleep(25 * time.Millisecond)
	}
	return err
}

// apply makes every change. If one fails, it undoes the ones made.
func (c *changeSet) apply() error {
	for _, ch := range c.list {
		if !exists(ch.From) {
			return fmt.Errorf("%s is missing", filepath.Base(ch.From))
		}
	}
	data, err := json.Marshal(c.list)
	if err != nil {
		return err
	}
	if err := library.ReplaceFile(c.path, data); err != nil {
		return err
	}
	for _, ch := range c.list {
		if exists(ch.To) {
			if err = move(ch.To, ch.Old); err != nil {
				break
			}
		}
		if err = move(ch.From, ch.To); err != nil {
			break
		}
	}
	if err == nil {
		// This is the moment it becomes final.
		if err = os.Remove(c.path); err == nil {
			return nil
		}
	}
	if uerr := undoChanges(c.path); uerr != nil {
		return errors.Join(err, uerr)
	}
	return err
}

// undoChanges puts back what an unfinished apply changed. It can be run
// again if it's stopped. With no unfinished changes it does nothing.
func undoChanges(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var list []change
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}
	for i := len(list) - 1; i >= 0; i-- {
		ch := list[i]
		// From is gone only if it was moved to To.
		if !exists(ch.From) && exists(ch.To) {
			if err := move(ch.To, ch.From); err != nil {
				return err
			}
		}
		if exists(ch.Old) {
			if err := move(ch.Old, ch.To); err != nil {
				return err
			}
		}
	}
	return os.Remove(path)
}
