// Package run works out what :play runs (Q-56): the services remembered for the directory, or those
// detected from the project's files. It also reads what they print.
package run

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// Service is a command that a folder's environment can run.
type Service struct {
	Name    string `toml:"name"`
	Command string `toml:"command"`
	Dir     string `toml:"dir,omitempty"` // Where it runs, under the folder and with forward slashes. Empty is the folder.
	On      bool   `toml:"on"`            // Part of the environment. For a detected one, suggested for it.
	Kind    string `toml:"-"`             // What it was found in, such as npm or make.
}

// Unique is name, or with a number after it if one of services has that name already.
func Unique(services []Service, name string) string {
	taken := func(name string) bool {
		return slices.ContainsFunc(services, func(s Service) bool { return strings.EqualFold(s.Name, name) })
	}
	if !taken(name) {
		return name
	}
	for n := 2; ; n++ {
		if numbered := fmt.Sprintf("%s %d", name, n); !taken(numbered) {
			return numbered
		}
	}
}

// NameFor is what a command typed by the user is called: what it runs, when that's easy to tell.
func NameFor(command string) string {
	words := strings.Fields(command)
	if len(words) == 0 {
		return "command"
	}
	rest := words
	if slices.Contains([]string{"npm", "pnpm", "yarn", "bun", "make", "just", "task", "deno", "go", "uv", "poetry"}, words[0]) {
		rest = words[1:]
		if len(rest) > 0 && (rest[0] == "run" || rest[0] == "task") {
			rest = rest[1:]
		}
	}
	for _, word := range []string{append(rest, words[0])[0], words[0]} {
		name := filepath.Base(filepath.FromSlash(word))
		if safeName.MatchString(name) && name != "." {
			return name
		}
	}
	return "command"
}

// Shell returns how to run a command line that the user wrote or confirmed.
func Shell(command string) []string {
	if runtime.GOOS == "windows" {
		shell := os.Getenv("COMSPEC")
		if shell == "" {
			shell = "cmd.exe"
		}
		return []string{shell, "/C", command}
	}
	return []string{"sh", "-c", command}
}

// Saved holds the directories.toml file, which LazyCode writes (doc 08).
type Saved struct{ path string }

// NewSaved uses the file at path, which may not exist yet.
func NewSaved(path string) *Saved { return &Saved{path} }

type savedFile struct {
	Directory []savedDirectory `toml:"directory"`
}

type savedDirectory struct {
	Path    string    `toml:"path"`
	Play    string    `toml:"play,omitempty"` // Before there were services: the one command. Read, no longer written.
	Service []Service `toml:"service"`
}

func (s *Saved) load() (savedFile, error) {
	var file savedFile
	if _, err := toml.DecodeFile(s.path, &file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return file, fmt.Errorf("%s: %w", filepath.Base(s.path), err)
	}
	return file, nil
}

// Services returns what's remembered for dir: its environment, and whatever else was run there. It's
// empty if nothing is. A play command, from before there were services, is the only one.
func (s *Saved) Services(dir string) ([]Service, error) {
	file, err := s.load()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(file.Directory, func(d savedDirectory) bool { return d.Path == dir })
	if i < 0 {
		return nil, nil
	}
	d := file.Directory[i]
	if len(d.Service) == 0 && d.Play != "" {
		d.Service = []Service{{Command: d.Play, On: true}}
	}
	var out []Service
	for _, one := range d.Service {
		if strings.TrimSpace(one.Command) == "" {
			continue
		}
		if one.Name == "" {
			one.Name = NameFor(one.Command)
		}
		one.Name = Unique(out, one.Name)
		out = append(out, one)
	}
	return out, nil
}

// SetServices saves what's remembered for dir. A broken file is reported and not replaced.
func (s *Saved) SetServices(dir string, services []Service) error {
	file, err := s.load()
	if err != nil {
		return err
	}
	entry := savedDirectory{Path: dir, Service: services}
	if i := slices.IndexFunc(file.Directory, func(d savedDirectory) bool { return d.Path == dir }); i >= 0 {
		file.Directory[i] = entry
	} else {
		file.Directory = append(file.Directory, entry)
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(s.path), ".directories-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name()) //nolint:errcheck // Already renamed, unless something failed.
	if err := toml.NewEncoder(temp).Encode(file); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), s.path)
}
