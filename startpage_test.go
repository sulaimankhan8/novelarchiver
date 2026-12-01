package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v2/pkg/assetserver"
	options "github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

// Either page can be the first one, and nothing else is changed.
func TestOpenPage(t *testing.T) {
	var asked []string
	other := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path+"?"+r.URL.RawQuery+" "+r.Header.Get("Range"))
		w.WriteHeader(http.StatusNoContent)
	})
	for page, has := range map[string]string{"index.html": `src="app.js"`, "ui.html": `src="ui/core.js"`} {
		h, err := assetserver.NewAssetHandler(options.Options{Assets: assets, Handler: other, Middleware: openPage(page)}, nil)
		if err != nil {
			t.Fatal(err)
		}
		get := func(path string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(http.MethodGet, path, nil)
			r.Header.Set("Range", "bytes=5-9")
			if !strings.HasPrefix(path, "/library/") {
				r.Header.Del("Range")
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			return w
		}
		for _, path := range []string{"/", "/index.html"} {
			if w := get(path); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), has) {
				t.Errorf("%s as %s: %d, without %s", path, page, w.Code, has)
			}
		}
		for _, path := range []string{"/ui/core.js", "/app.js"} {
			if w := get(path); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "<html") {
				t.Errorf("%s: %d", path, w.Code)
			}
		}
		asked = nil
		get("/library/a/listen/1/block_000.flac?k=1")
		if len(asked) != 1 || asked[0] != "/library/a/listen/1/block_000.flac?k=1 bytes=5-9" {
			t.Errorf("audio was asked for as %q", asked)
		}
	}
	if startPage != "ui.html" {
		t.Errorf("the app opens %s, not the new screens", startPage)
	}
}
