package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"novelarchiver/internal/service"
)

// ---- Backup and restore ----

// GetBackupSizes says how big a backup would be.
func (a *App) GetBackupSizes() (service.BackupSizes, error) { return a.svc.GetBackupSizes() }

// StopBackup stops a backup or restore that's running.
func (a *App) StopBackup() { a.svc.StopBackup() }

// BackupLibrary asks where to save, then writes one zip with everything (or
// just the novels). Returns nil if the dialog is cancelled.
func (a *App) BackupLibrary(o service.BackupOptions) (*service.BackupInfo, error) {
	if a.ctx == nil {
		return nil, errors.New("app not ready")
	}
	home, _ := os.UserHomeDir()
	dest, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:            "Back up library",
		DefaultDirectory: filepath.Join(home, "Documents"),
		DefaultFilename:  service.BackupFileName(),
		Filters:          []runtime.FileFilter{{DisplayName: "InkShelfs backup (*.zip)", Pattern: "*.zip"}},
	})
	if err != nil || dest == "" {
		return nil, err
	}
	if filepath.Ext(dest) == "" {
		dest += ".zip"
	}
	return a.svc.Backup(dest, o)
}

// ChooseBackup picks a backup file and describes what restoring would do.
// Returns nil if the dialog is cancelled.
func (a *App) ChooseBackup() (*service.BackupInfo, error) {
	if a.ctx == nil {
		return nil, errors.New("app not ready")
	}
	home, _ := os.UserHomeDir()
	src, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:            "Restore from backup",
		DefaultDirectory: filepath.Join(home, "Documents"),
		Filters:          []runtime.FileFilter{{DisplayName: "InkShelfs backup (*.zip)", Pattern: "*.zip"}},
	})
	if err != nil || src == "" {
		return nil, err
	}
	return a.svc.InspectBackup(src)
}

// RestoreBackup merges a backup chosen with ChooseBackup.
func (a *App) RestoreBackup(path string, o service.RestoreOptions) (*service.RestoreResult, error) {
	return a.svc.Restore(path, o)
}
