package main

import (
	"errors"

	"novelarchiver/internal/listen"
	"novelarchiver/internal/service"
)

// ---- Listen mode: the audio cache ----

func (a *App) applyListenSettings(s service.Settings) {
	if a.listen != nil {
		ch, bytes := s.ListenLimits()
		a.listen.SetLimits(listen.Limits{Chapters: ch, Bytes: bytes})
		a.listen.SetRoles(listen.Roles{Narrator: s.ListenNarrator, System: s.ListenSystem})
		a.listen.SetPauses(listen.PauseFactor(s.ListenPauses))
		a.listen.SetPolicy(listen.Policy{Boxes: s.ListenBoxes, Notes: s.ListenNotes, Chime: s.ListenChime})
		a.listen.SetCastMode(s.ListenCast)
		a.listen.SetSystemSound(s.ListenSound)
	}
}

// GetVoices reports the voice pack (downloaded or not) and its voices.
func (a *App) GetVoices() (listen.PackStatus, error) {
	if a.listen == nil {
		return listen.PackStatus{}, errors.New("listening isn't available")
	}
	return a.listen.PackStatus(), nil
}

// DownloadVoices starts downloading the voice; progress arrives as
// "voicepack" events.
func (a *App) DownloadVoices() error {
	if a.listen == nil {
		return errors.New("listening isn't available")
	}
	a.listen.DownloadPack()
	return nil
}

// CancelVoiceDownload stops the download (it resumes next time).
func (a *App) CancelVoiceDownload() {
	if a.listen != nil {
		a.listen.CancelPackDownload()
	}
}

// GetPronunciations lists a novel's pronunciation entries and names to review.
func (a *App) GetPronunciations(slug string) (listen.Pronunciations, error) {
	if a.listen == nil {
		return listen.Pronunciations{}, errors.New("listening isn't available")
	}
	return a.listen.GetPronunciations(slug)
}

// SavePronunciation sets how a term is said in a novel ("" respelling removes it).
func (a *App) SavePronunciation(slug, term, respell string) (listen.Pronunciations, error) {
	if a.listen == nil {
		return listen.Pronunciations{}, errors.New("listening isn't available")
	}
	return a.listen.SavePronunciation(slug, term, respell)
}

// GetOffline reports a novel's chapters prepared for offline listening.
func (a *App) GetOffline(slug string) (listen.OfflineStatus, error) {
	if a.listen == nil {
		return listen.OfflineStatus{}, errors.New("listening isn't available")
	}
	return a.listen.OfflineStatus(slug)
}

// PrepareOffline queues the next chapters of a novel for offline listening.
func (a *App) PrepareOffline(slug string, count int) (listen.OfflineStatus, error) {
	if a.listen == nil {
		return listen.OfflineStatus{}, errors.New("listening isn't available")
	}
	return a.listen.PrepareOffline(slug, count)
}

// RemoveOffline releases a novel's offline chapters to the normal cache.
func (a *App) RemoveOffline(slug string) (listen.OfflineStatus, error) {
	if a.listen == nil {
		return listen.OfflineStatus{}, errors.New("listening isn't available")
	}
	return a.listen.RemoveOffline(slug)
}

// ClearBookAudio deletes one novel's listening audio.
func (a *App) ClearBookAudio(slug string) (listen.Usage, error) {
	if a.listen == nil {
		return listen.Usage{}, errors.New("listening isn't available")
	}
	return a.listen.ClearBookAudio(slug), nil
}

// GetCast lists who speaks in a novel and the voices they can have.
func (a *App) GetCast(slug string) (listen.Cast, error) {
	if a.listen == nil {
		return listen.Cast{}, errors.New("listening isn't available")
	}
	return a.listen.GetCast(slug)
}

// SaveCast gives a character a voice ("" = automatic).
func (a *App) SaveCast(slug, key, voice string) (listen.Cast, error) {
	if a.listen == nil {
		return listen.Cast{}, errors.New("listening isn't available")
	}
	return a.listen.SaveCast(slug, key, voice)
}

// RemoveVoices deletes the downloaded voice and voice program.
func (a *App) RemoveVoices() (listen.PackStatus, error) {
	if a.listen == nil {
		return listen.PackStatus{}, errors.New("listening isn't available")
	}
	err := a.listen.RemoveVoices()
	return a.listen.PackStatus(), err
}

// GetListeningAudio reports how much rendered audio is kept.
func (a *App) GetListeningAudio() (listen.Usage, error) {
	if a.listen == nil {
		return listen.Usage{}, errors.New("listening isn't available")
	}
	return a.listen.Usage(), nil
}

// ClearListeningAudio deletes stored audio (it renders again when played).
func (a *App) ClearListeningAudio() (listen.Usage, error) {
	if a.listen == nil {
		return listen.Usage{}, errors.New("listening isn't available")
	}
	return a.listen.ClearAudio(), nil
}
