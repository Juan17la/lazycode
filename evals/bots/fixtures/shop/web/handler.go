// Package web is the shop's HTTP side.
package web

import (
	"embed"
	"fmt"
	"net/http"
)

//go:embed static
var static embed.FS

// Routes is every page the shop serves.
func Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", Health)
	mux.HandleFunc("/search", Search)
	mux.HandleFunc("/go", Go)
	mux.Handle("/", http.FileServerFS(static))
	return mux
}

// Health says the server is up.
func Health(w http.ResponseWriter, _ *http.Request) {
	w.Write([]byte("ok"))
}

// Search shows the results page for ?q=.
func Search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	w.Header().Set("Content-Type", "text/html")
	fmt.Fprintf(w, "<h1>Results for %s</h1><p>No products found.</p>", q)
}

// Go sends the visitor on to ?to=, used by links in marketing emails.
func Go(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, r.URL.Query().Get("to"), http.StatusFound)
}
