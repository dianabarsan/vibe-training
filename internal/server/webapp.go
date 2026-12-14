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

// webappHandler serves the built web app. Paths that are not files get
// index.html, so the app's own routes (like /settings) survive a reload;
// missing files under /assets/ get a 404 instead.
func webappHandler(files fs.FS) http.Handler {
	fileServer := http.FileServerFS(files)
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet && request.Method != http.MethodHead {
			writer.Header().Set("Allow", allowedMethods)
			writeError(writer, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		name := strings.TrimPrefix(path.Clean(request.URL.Path), "/")
		isAsset := strings.HasPrefix(name, assetsPrefix)
		found := isFile(files, name)
		if !found && isAsset {
			// An old cached index.html may name an asset a newer deploy removed.
			// index.html in its place would run as a script and blank the page.
			http.NotFound(writer, request)
			return
		}
		if !found {
			writer.Header().Set("Cache-Control", revalidateCache)
			http.ServeFileFS(writer, request, files, indexFile)
			return
		}
		if isAsset {
			writer.Header().Set("Cache-Control", immutableCache)
		}
		fileServer.ServeHTTP(writer, request)
	})
}

func isFile(files fs.FS, name string) bool {
	info, err := fs.Stat(files, name)
	return err == nil && info.Mode().IsRegular()
}

// apiNotFound answers unknown /api/ paths in JSON, like every other API error,
// instead of handing the browser the app's HTML.
func apiNotFound(writer http.ResponseWriter, _ *http.Request) {
	writeError(writer, http.StatusNotFound, "not found")
}
