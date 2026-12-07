package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Juan17la/lazycode/internal/lsp"
	"github.com/Juan17la/lazycode/internal/plugin"
	"github.com/Juan17la/lazycode/internal/store"
)

// storeState is the plugin store (doc 09). It only connects when the user opens it (doc 11).
type storeState struct {
	client *store.Client
	busy   bool
}

// storeCommand is :store: it fetches the index, then shows it in the switcher.
func (a *app) storeCommand() {
	if a.storeApp.busy {
		a.message = "The store is still working."
		return
	}
	a.storeApp.busy = true
	a.message = "Opening the store..."
	client, ctx := a.storeApp.client, a.upd.ctx
	go func() {
		entries, err := client.List(ctx)
		a.post(func() {
			a.storeApp.busy = false
			a.showStore(entries) // Language support needs no index, so it shows even offline.
			if err != nil {
				a.message = "Couldn't reach the store, so only language support shows: " + err.Error()
			}
		})
	}()
}

func (a *app) showStore(entries []store.Entry) {
	s := &switcher{title: "Plugin store"}
	langs := lsp.Languages
	s.labels = append(s.labels, "All languages  "+languageNames(langs))
	for _, l := range langs {
		status, command := languageStatus(l.Server)
		label := l.Name + " support"
		switch status {
		case "installed":
			label += "  (installed)"
		case "missing":
			label += "  " + command
		default:
			label += "  (" + status + ")"
		}
		s.labels = append(s.labels, label)
	}
	for _, e := range entries {
		label := e.Name + " " + e.Version + "  " + e.Description
		if m, _, err := a.installed(e.Name); err == nil {
			if m.Version == e.Version {
				label += "  (installed)"
			} else {
				label += "  (update from " + m.Version + ")"
			}
		}
		s.labels = append(s.labels, label)
	}
	s.pick = func(i int) {
		switch {
		case i == 0:
			a.installLanguages(langs)
		case i <= len(langs):
			a.installLanguages(langs[i-1 : i])
		default:
			a.storeInstall(entries[i-1-len(langs)])
		}
	}
	a.message = ""
	a.switcher = s
}

// storeInstall downloads first, so that the prompt shows what's really in the plugin. Nothing runs
// or moves into place until the user accepts.
func (a *app) storeInstall(e store.Entry) {
	if m, _, err := a.installed(e.Name); err == nil && m.Version == e.Version && a.plugins.consents.Accepted(m) {
		a.message = e.Name + " " + e.Version + " is already installed."
		return
	}
	a.storeApp.busy = true
	a.message = "Downloading " + e.Name + "..."
	client, ctx, parent := a.storeApp.client, a.upd.ctx, a.pluginsDir()
	go func() {
		dir, m, err := client.Download(ctx, e, parent)
		a.post(func() {
			a.storeApp.busy = false
			if err != nil {
				a.message = "Couldn't install " + e.Name + ": " + err.Error()
				return
			}
			a.askStorePlugin(m, dir)
		})
	}()
}

// askStorePlugin leaves any older copy running if the user declines.
func (a *app) askStorePlugin(m plugin.Manifest, downloaded string) {
	a.askPlugin(m, func() (string, error) {
		target := filepath.Join(a.pluginsDir(), m.Name)
		if err := store.Install(downloaded, target); err != nil {
			return "", fmt.Errorf("can't move it into place: %w", err)
		}
		return target, nil
	}, func() {
		os.RemoveAll(downloaded) //nolint:errcheck // Cleaned at the next start otherwise.
	})
}

func languageNames(langs []lsp.Language) string {
	names := make([]string, len(langs))
	for i, l := range langs {
		names[i] = l.Name
	}
	return strings.Join(names, ", ")
}
