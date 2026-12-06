package main

import (
	"embed"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"

	"novelarchiver/internal/audio"
	"novelarchiver/internal/listen"
	"novelarchiver/internal/manga"
	"novelarchiver/internal/reader"
)

//go:embed all:frontend
var assets embed.FS

// startPage is what the app opens: ui.html, the new screens, or index.html,
// the old ones. Android has its own setting, start_page in strings.xml. To
// build an app with the old ones:
//
//	go build -tags desktop,production -ldflags "-H windowsgui -X main.startPage=index.html"
var startPage = "ui.html"

// openPage serves a page as the app's first one. It's still asked for as /
// or /index.html, as those are where Wails adds the scripts pages need to
// reach the app.
func openPage(page string) assetserver.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/" || r.URL.Path == "/index.html" {
				r = r.Clone(r.Context())
				r.URL.Path = "/" + page
			}
			next.ServeHTTP(w, r)
		})
	}
}

func main() {
	app := NewApp()

	// The offline reader is served in-process at /library/... — no ports.
	var libHandler http.Handler = http.NotFoundHandler()
	if st := app.svc.Store(); st != nil {
		// Listen mode: chapters are rendered to audio by the Phonon voice
		// program in the background (see internal/listen).
		ls := listen.NewService(st, listen.Config{
			Roles:        listen.Roles{Narrator: "Miles", System: "Maeve"},
			SystemPreset: audio.PresetSpeaker,
		})
		defer ls.Close()
		app.listen = ls
		app.applyListenSettings(app.svc.GetSettings())
		ls.OnPack = func(p listen.PackStatus) {
			if app.svc.Emit != nil {
				app.svc.Emit("voicepack", p)
			}
		}
		// Tidy old audio once the app has settled.
		time.AfterFunc(30*time.Second, func() {
			ls.Maintain()
			ls.ResumeOffline() // chapters still to prepare for offline listening
		})
		libHandler = &reader.Handler{Store: st, Translate: app.svc.TranslateChapter, Paused: app.svc.TranslatePause, Listen: ls}
	}
	var mangaHandler http.Handler = http.NotFoundHandler()
	if st := app.manga.store(); st != nil {
		mangaHandler = &manga.Handler{Store: st}
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, manga.FilePrefix) {
			mangaHandler.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/library/") {
			libHandler.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	})

	err := wails.Run(&options.App{
		Title:     "InkShelfs",
		Width:     1280,
		Height:    840,
		MinWidth:  360,
		MinHeight: 520,
		AssetServer: &assetserver.Options{
			Assets:     assets,
			Handler:    handler,
			Middleware: openPage(startPage),
		},
		BackgroundColour: &options.RGBA{R: 14, G: 18, B: 22, A: 255},
		OnStartup:        app.startup,
		OnBeforeClose:    app.beforeClose,
		OnShutdown:       app.shutdown,
		Bind:             []interface{}{app, app.manga},
		Windows: &windows.Options{
			WebviewUserDataPath: filepath.Join(os.Getenv("LOCALAPPDATA"), "NovelArchiver", "WebView2"),
		},
	})
	if err != nil {
		println("Error:", err.Error())
	}
}
