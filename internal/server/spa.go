package server

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

const (
	indexFile = "index.html"
	// Vite puts a content hash in every file name under assets/, so a file
	// there never changes and browsers may keep it for a year.
	assetsPrefix   = "assets/"
	immutableCache = "public, max-age=31536000, immutable"
	// index.html names the current assets, so browsers must check it each time.
	revalidateCache = "no-cache"
	allowedMethods  = "GET, HEAD"
)

// spaHandler serves the built web app. Paths that are not files get
// index.html, so the app's own routes (like /settings) survive a reload;
// missing files under /assets/ get a 404 instead.
func spaHandler(files fs.FS) http.Handler {
	fileServer := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", allowedMethods)
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		isAsset := strings.HasPrefix(name, assetsPrefix)
		found := isFile(files, name)
		if !found && isAsset {
			// An old cached index.html may name an asset a newer deploy removed.
			// index.html in its place would run as a script and blank the page.
			http.NotFound(w, r)
			return
		}
		if !found {
			w.Header().Set("Cache-Control", revalidateCache)
			http.ServeFileFS(w, r, files, indexFile)
			return
		}
		if isAsset {
			w.Header().Set("Cache-Control", immutableCache)
		}
		fileServer.ServeHTTP(w, r)
	})
}

func isFile(files fs.FS, name string) bool {
	info, err := fs.Stat(files, name)
	return err == nil && info.Mode().IsRegular()
}

// apiNotFound answers unknown /api/ paths in JSON, like every other API error,
// instead of handing the browser the app's HTML.
func apiNotFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, "not found")
}
