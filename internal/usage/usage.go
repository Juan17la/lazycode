// Package usage reads what the AI tools used from their own records, which are never written: Claude
// Code's and Codex's JSON lines, OpenCode through its command, and LazyCode's own log for the rest.
// Only counts, models, folders and tool names are read: no conversation text is kept or stored. What
// a file adds up to is cached, so a later look only reads the files that changed.
package usage

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The tools whose own records are read. LazyCode's log is only used for the others, or a turn that
// ran in LazyCode would count twice.
const (
	Claude   = "Claude Code"
	Codex    = "Codex"
	OpenCode = "OpenCode"
)

// Rec is one thing a tool did: a model's response, or some tool calls (N is 0). It's what is cached.
type Rec struct {
	Key     string     `json:"k,omitempty"` // The same Key in two files is one thing: a resumed or forked session copies records.
	T       int64      `json:"t"`           // Unix seconds.
	Model   string     `json:"m,omitempty"`
	Project string     `json:"d,omitempty"` // The folder.
	Session string     `json:"s,omitempty"`
	Tok     TokenCount `json:"o"`
	Cost    float64    `json:"c,omitempty"`
	N       int        `json:"n"`            // Turns: model responses.
	CostN   int        `json:"cn,omitempty"` // How many of them have a cost the tool reported.
	Tools   []string   `json:"w,omitempty"`
	Prov    string     `json:"p,omitempty"` // Set once read, as it's the file's.
	DayOnly bool       `json:"-"`           // Only the day is known, as in LazyCode's own log.
}

// Source says where everything is, so that tests and the app are told rather than assuming a home.
type Source struct {
	Claude, Codex string   // The folders of the tools' records, or "" for none.
	OpenCodeBin   string   // The command, or "" for none.
	OpenCodeDirs  []string // The folders it's asked about, which lists one project at a time.
	Lazy          string   // LazyCode's usage.json.
	Cache         string   // Where what was read is kept, or "".
	Loc           *time.Location
	Command       time.Duration // How long one OpenCode command may take.
}

// Default is where the tools keep their records under home. OpenCode is only asked if its data is there.
func Default(home string) Source {
	s := Source{Claude: filepath.Join(home, ".claude", "projects"), Codex: filepath.Join(home, ".codex", "sessions"), Loc: time.Local, Command: 30 * time.Second}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	if _, err := os.Stat(filepath.Join(data, "opencode", "opencode.db")); err == nil {
		s.OpenCodeBin = "opencode"
	}
	return s
}

// Progress is how far a scan is.
type Progress struct {
	Done, Total int64 // Bytes of files, or sessions for OpenCode.
	Phase       string
}

// maxOpenCode is how many of OpenCode's newest sessions are read.
const maxOpenCode = 200

// fileEntry is what one file (or OpenCode session) added up to, with what it was then.
type fileEntry struct {
	Size int64  `json:"s"`
	Mod  int64  `json:"m"`
	Recs []Rec  `json:"r"`
	Prov string `json:"p"`
}

const cacheVersion = 1

type cacheFile struct {
	Version int                   `json:"v"`
	Files   map[string]*fileEntry `json:"f"`
}

func (s Source) readCache() map[string]*fileEntry {
	if s.Cache == "" {
		return map[string]*fileEntry{}
	}
	f, err := os.Open(s.Cache)
	if err != nil {
		return map[string]*fileEntry{}
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return map[string]*fileEntry{}
	}
	var c cacheFile
	if json.NewDecoder(zr).Decode(&c) != nil || c.Version != cacheVersion || c.Files == nil {
		return map[string]*fileEntry{}
	}
	return c.Files
}

func (s Source) writeCache(files map[string]*fileEntry) {
	if s.Cache == "" {
		return
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if json.NewEncoder(zw).Encode(cacheFile{cacheVersion, files}) != nil || zw.Close() != nil {
		return
	}
	os.MkdirAll(filepath.Dir(s.Cache), 0o700) //nolint:errcheck // The write says if it failed.
	tmp := s.Cache + ".tmp"
	if os.WriteFile(tmp, buf.Bytes(), 0o600) == nil {
		os.Rename(tmp, s.Cache) //nolint:errcheck // A cache that can't be kept is read again.
	}
}

// Cached is what was read last time, without reading anything, or nil if nothing was.
func (s Source) Cached() *Data {
	files := s.readCache()
	if len(files) == 0 {
		return nil
	}
	return s.build(files)
}

type found struct {
	path, prov string
	size, mod  int64
}

// list finds a tool's record files.
func list(root, prov string) []found {
	var out []found
	if root == "" {
		return nil
	}
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error { //nolint:errcheck // A missing folder has none.
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		if info, err := d.Info(); err == nil {
			out = append(out, found{path, prov, info.Size(), info.ModTime().UnixNano()})
		}
		return nil
	})
	return out
}

// Load reads what changed since last time, keeps it, and returns everything. It stops when ctx does,
// returning what it has. report is called as it goes, from this goroutine.
func (s Source) Load(ctx context.Context, report func(Progress)) *Data {
	cache := s.readCache()
	files := append(list(s.Claude, Claude), list(s.Codex, Codex)...)
	next := map[string]*fileEntry{}
	var todo []found
	var total int64
	for _, f := range files {
		if e := cache[f.path]; e != nil && e.Size == f.size && e.Mod == f.mod && e.Prov == f.prov {
			next[f.path] = e
			continue
		}
		todo = append(todo, f)
		total += f.size
	}
	var done int64
	say := func(phase string) { report(Progress{done, total, phase}) }
	changed := len(todo) > 0
	for _, f := range todo {
		if ctx.Err() != nil {
			return s.build(next)
		}
		say(filepath.Base(f.path))
		recs := readFile(ctx, f, func(n int64) {
			done += n
			say(filepath.Base(f.path))
		})
		if ctx.Err() != nil {
			return s.build(next)
		}
		next[f.path] = &fileEntry{Size: f.size, Mod: f.mod, Recs: recs, Prov: f.prov}
	}
	if s.OpenCodeBin != "" && ctx.Err() == nil {
		if s.loadOpenCode(ctx, cache, next, report) {
			changed = true
		}
	}
	if ctx.Err() != nil {
		return s.build(next)
	}
	if changed || len(next) != len(cache) {
		s.writeCache(next)
	}
	return s.build(next)
}

// counted reports the bytes read through it.
type counted struct {
	r  io.Reader
	on func(int64)
}

func (c counted) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.on(int64(n))
	}
	return n, err
}

// maxLine is the longest line looked at: a line of a tool's output can be megabytes, and is skipped.
const maxLine = 64 << 20

// eachLine calls f with each line of r, however long. A line over maxLine is skipped.
func eachLine(r io.Reader, f func(line []byte) bool) {
	br := bufio.NewReaderSize(r, 1<<20)
	var long []byte
	skipping := false
	for {
		chunk, err := br.ReadSlice('\n')
		switch {
		case err == bufio.ErrBufferFull:
			if !skipping {
				long = append(long, chunk...)
				skipping = len(long) > maxLine
			}
			continue
		case len(chunk) > 0 || len(long) > 0:
			if !skipping {
				line := chunk
				if len(long) > 0 {
					line = append(long, chunk...)
				}
				if !f(bytes.TrimRight(line, "\r\n")) {
					return
				}
			}
			long, skipping = long[:0], false
		}
		if err != nil && err != bufio.ErrBufferFull {
			return
		}
	}
}

func readFile(ctx context.Context, f found, progress func(int64)) []Rec {
	file, err := os.Open(f.path)
	if err != nil {
		return nil
	}
	defer file.Close()
	var recs []Rec
	r := counted{file, progress}
	switch f.prov {
	case Claude:
		recs = parseClaude(ctx, r, f.path)
	case Codex:
		recs = parseCodex(ctx, r, f.path)
	}
	return recs
}

// Data is everything read, each thing once.
type Data struct {
	Recs  []Rec
	Files map[string]int // How many files or sessions each tool's records came from.
	loc   *time.Location
}

// Providers are the tools with anything in the data, the three read from their own records first.
func (d *Data) Providers() []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range d.Recs {
		if r.Prov != "" && !seen[r.Prov] {
			seen[r.Prov] = true
			out = append(out, r.Prov)
		}
	}
	known := []string{Claude, Codex, OpenCode}
	rank := func(p string) int {
		if i := slices.Index(known, p); i >= 0 {
			return i
		}
		return len(known)
	}
	slices.SortFunc(out, func(a, b string) int { return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(a, b)) })
	return out
}

// build puts the files' records together, the same thing in two files counting once, with the most
// tokens either gave: a record is written again as it grows.
func (s Source) build(files map[string]*fileEntry) *Data {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	slices.SortFunc(paths, func(a, b string) int { // The oldest file first: it's the original.
		return cmp.Or(cmp.Compare(files[a].Mod, files[b].Mod), strings.Compare(a, b))
	})
	d := &Data{loc: s.Loc, Files: map[string]int{}}
	if d.loc == nil {
		d.loc = time.Local
	}
	seen := map[string]int{}
	for _, p := range paths {
		e := files[p]
		d.Files[e.Prov]++
		for _, r := range e.Recs {
			r.Prov = e.Prov
			if r.Key != "" {
				if i, ok := seen[r.Key]; ok {
					o := &d.Recs[i]
					o.Tok.In, o.Tok.Out = max(o.Tok.In, r.Tok.In), max(o.Tok.Out, r.Tok.Out)
					o.Tok.CacheRead, o.Tok.CacheWrite = max(o.Tok.CacheRead, r.Tok.CacheRead), max(o.Tok.CacheWrite, r.Tok.CacheWrite)
					if len(o.Tools) == 0 {
						o.Tools = r.Tools
					}
					continue
				}
				seen[r.Key] = len(d.Recs)
			}
			d.Recs = append(d.Recs, r)
		}
	}
	d.Recs = append(d.Recs, s.readLazy()...)
	return d
}

// TokenCount is tokens used, by kind.
type TokenCount struct {
	In, Out, CacheRead, CacheWrite int
}

// Add adds o to t.
func (t *TokenCount) Add(o TokenCount) {
	t.In, t.Out, t.CacheRead, t.CacheWrite = t.In+o.In, t.Out+o.Out, t.CacheRead+o.CacheRead, t.CacheWrite+o.CacheWrite
}

// Total is every token, read from the cache or not.
func (t TokenCount) Total() int { return t.In + t.Out + t.CacheRead + t.CacheWrite }
