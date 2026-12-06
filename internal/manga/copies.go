package manga

// Copies is how another copy of a series was merged into one (a restore).
type Copies struct {
	// Keys turns a chapter's key in the other copy into its key here.
	Keys map[int]int
	// Pages are the chapters (keys in the other copy) whose pages this one
	// was missing. It now counts them as saved, so they have to be put in
	// place.
	Pages []int
}

// MergeCopy adds what another copy of the same series has and b doesn't,
// with its read marks. Nothing b has is replaced, and nothing becomes
// waiting to download. The most recent place is used. When it can't be
// told which that is, b's is kept, and the other one is in Back if nothing
// else is. have reports whether the other copy really has a chapter's
// pages.
func MergeCopy(b, other *Book, have func(key int) bool) Copies {
	mine := map[string]int{}
	for i, c := range b.Chapters {
		mine[chKey(c.URL, c.ID)] = i
		b.NextKey = max(b.NextKey, c.Key+1)
	}
	out := Copies{Keys: map[int]int{}}
	added := make([][]Chapter, len(b.Chapters)+1)
	after := -1
	for _, c := range other.Chapters {
		saved := c.State == StateOK && have(c.Key)
		if i, ok := mine[chKey(c.URL, c.ID)]; ok {
			after = i
			m := &b.Chapters[i]
			out.Keys[c.Key] = m.Key
			m.Read = m.Read || c.Read
			m.New = m.New && !c.Read
			if saved && m.State != StateOK {
				m.State, m.Error, m.Pages, m.Bytes, m.SavedAt, m.Wanted = StateOK, "", c.Pages, c.Bytes, c.SavedAt, false
				out.Pages = append(out.Pages, c.Key)
			}
			continue
		}
		key := c.Key
		c.Key, c.Wanted, c.New = b.NextKey, false, false
		b.NextKey++
		out.Keys[key] = c.Key
		if saved {
			out.Pages = append(out.Pages, key)
		} else if c.State == StateOK {
			c.State, c.Pages, c.Bytes = StatePending, 0, 0
		}
		added[after+1] = append(added[after+1], c)
	}
	list := append([]Chapter{}, added[0]...)
	for i, c := range b.Chapters {
		list = append(append(list, c), added[i+1]...)
	}
	for i := range list {
		list[i].Number = i + 1
	}
	b.Chapters = list

	if key, ok := out.Keys[other.ReadKey]; ok && other.ReadKey != 0 {
		there := Place{key, other.ReadPage}
		switch {
		case b.ReadKey == 0 || other.ReadAt.After(b.ReadAt) && !b.ReadAt.IsZero():
			b.ReadKey, b.ReadPage, b.ReadAt = there.Key, there.Page, other.ReadAt
		case (other.ReadAt.IsZero() || b.ReadAt.IsZero() || other.ReadAt.Equal(b.ReadAt)) && b.Back == nil && b.ReadKey != there.Key:
			b.Back = &there
		}
	}
	return out
}

// Exclusive runs f while nothing else changes a series.
func (s *Service) Exclusive(f func() error) error {
	s.bookMu.Lock()
	defer s.bookMu.Unlock()
	return f()
}
