package usage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Juan17la/lazycode/internal/agent"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func load(s Source) *Data { return s.Load(context.Background(), func(Progress) {}) }

func cLine(id, req, ts string, out int, extra string) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"cwd":"/p/app","sessionId":"s1","requestId":%q,"message":{"id":%q,"model":"claude-opus-5-5","content":[%s],"usage":{"input_tokens":3,"output_tokens":%d,"cache_read_input_tokens":100,"cache_creation_input_tokens":10}}}`+"\n", ts, req, id, extra, out)
}

func TestClaudeCountsAMessageOnce(t *testing.T) {
	dir := t.TempDir()
	text := cLine("m1", "r1", "2026-11-20T10:00:00Z", 5, `{"type":"thinking"}`) + // One response, written for each block, the output growing.
		cLine("m1", "r1", "2026-11-20T10:00:01Z", 40, `{"type":"tool_use","id":"t1","name":"Bash"}`) +
		cLine("m1", "r1", "2026-11-20T10:00:01Z", 40, `{"type":"tool_use","id":"t1","name":"Bash"}`) + // Written twice: still one call.
		"not json at all\n" +
		`{"type":"assistant","message":{"usage":` + "\n" + // Cut off.
		`{"type":"assistant","timestamp":"2026-11-20T10:00:02Z","message":{"id":"x","model":"<synthetic>","usage":{"output_tokens":9}}}` + "\n" +
		cLine("m2", "r2", "2026-11-20T11:00:00Z", 7, `{"type":"tool_use","id":"t2","name":"Read"},{"type":"tool_use","id":"t3","name":"Edit"}`) +
		`{"type":"user","message":{"content":"` + strings.Repeat("x", 3<<20) + `"}}` + "\n" // A long line of the tool's output.
	write(t, filepath.Join(dir, "p", "s1.jsonl"), text)
	d := load(Source{Claude: dir, Loc: time.UTC})
	st := d.Stats(All, time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC))
	if st.Total.Turns != 2 || st.Total.Tok.Out != 47 || st.Total.Tok.In != 6 || st.Total.Tok.CacheRead != 200 || st.Total.Tok.CacheWrite != 20 {
		t.Fatalf("totals %+v", st.Total)
	}
	got := map[string]int{}
	for _, r := range st.Tools {
		got[r.Name] = r.Calls
	}
	if got["Bash"] != 1 || got["Read"] != 1 || got["Edit"] != 1 || len(got) != 3 {
		t.Errorf("tools %v", got)
	}
	if len(st.Providers) != 1 || st.Providers[0].Name != Claude || st.Projects[0].Name != "/p/app" || st.Sessions != 1 {
		t.Errorf("providers %+v projects %+v sessions %d", st.Providers, st.Projects, st.Sessions)
	}
}

func TestClaudeForkedFilesCountOnce(t *testing.T) {
	dir := t.TempDir()
	old := cLine("m1", "r1", "2026-11-20T10:00:00Z", 5, "") + cLine("m2", "r2", "2026-11-20T10:01:00Z", 6, "")
	write(t, filepath.Join(dir, "p", "a.jsonl"), old)
	// The fork copies what was said, and goes on; one copy caught a message part way.
	write(t, filepath.Join(dir, "p", "b.jsonl"), cLine("m1", "r1", "2026-11-20T10:00:00Z", 2, "")+cLine("m2", "r2", "2026-11-20T10:01:00Z", 6, "")+cLine("m3", "r3", "2026-11-20T10:02:00Z", 8, ""))
	old1 := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(dir, "p", "a.jsonl"), old1, old1) //nolint:errcheck // The original is the older.
	st := load(Source{Claude: dir, Loc: time.UTC}).Stats(All, time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC))
	if st.Total.Turns != 3 || st.Total.Tok.Out != 5+6+8 {
		t.Fatalf("totals %+v", st.Total)
	}
}

func TestCodexCountsEachNewTotalOnce(t *testing.T) {
	dir := t.TempDir()
	count := func(ts string, total, in, cached, out int) string {
		return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":%d},"last_token_usage":{"input_tokens":%d,"cached_input_tokens":%d,"output_tokens":%d,"reasoning_output_tokens":4}}}}`+"\n", ts, total, in, cached, out)
	}
	text := `{"timestamp":"2026-11-20T09:00:00Z","type":"session_meta","payload":{"id":"abc","cwd":"/p/x"}}` + "\n" +
		`{"timestamp":"2026-11-20T09:00:01Z","type":"turn_context","payload":{"model":"gpt-5"}}` + "\n" +
		`{"timestamp":"2026-11-20T09:00:02Z","type":"event_msg","payload":{"type":"token_count","info":null}}` + "\n" +
		count("2026-11-20T09:00:03Z", 150, 100, 60, 50) +
		count("2026-11-20T09:00:04Z", 150, 100, 60, 50) + // The same total again.
		`{"timestamp":"2026-11-20T09:00:05Z","type":"response_item","payload":{"type":"function_call","name":"shell"}}` + "\n" +
		"{broken\n" +
		count("2026-11-20T09:00:06Z", 400, 200, 0, 50)
	write(t, filepath.Join(dir, "2026", "11", "20", "r.jsonl"), text)
	st := load(Source{Codex: dir, Loc: time.UTC}).Stats(All, time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC))
	tok := st.Total.Tok
	if st.Total.Turns != 2 || tok.In != 40+200 || tok.CacheRead != 60 || tok.Out != 100 {
		t.Fatalf("totals %+v", st.Total)
	}
	if st.Models[0].Name != "gpt-5" || st.Projects[0].Name != "/p/x" || st.Sessions != 1 || len(st.Tools) != 1 || st.Tools[0].Name != "shell" {
		t.Errorf("%+v %+v %d %+v", st.Models, st.Projects, st.Sessions, st.Tools)
	}
}

func TestParseOpenCodeBothShapes(t *testing.T) {
	newer := `{"info":{"location":{"directory":"/p/oc"}},"messages":[
	 {"type":"user","text":"secret"},
	 {"type":"assistant","model":{"id":"m1","providerID":"prov"},"time":{"created":1795389231724},"tokens":{"input":10,"output":5,"reasoning":3,"cache":{"read":7,"write":1}},"cost":0.25,"content":[{"type":"text","text":"hello"},{"type":"tool","name":"shell"}]},
	 {"type":"assistant","model":{"id":"m1","providerID":"prov"},"time":{"created":1795389239086},"finish":"error"}]}`
	recs := parseOpenCode(strings.NewReader(newer), "ses_1", "/fallback")
	if len(recs) != 1 {
		t.Fatalf("%+v", recs)
	}
	r := recs[0]
	if r.Model != "prov/m1" || r.Tok.Out != 8 || r.Tok.CacheRead != 7 || r.Cost != 0.25 || r.CostN != 1 || r.Project != "/p/oc" || len(r.Tools) != 1 || r.T != 1795389231 {
		t.Errorf("%+v", r)
	}
	older := `{"info":{"directory":"/p/old"},"messages":[{"info":{"role":"assistant","modelID":"m2","providerID":"p","tokens":{"input":1,"output":2,"cache":{}},"cost":0,"time":{"created":1795389231000}},"parts":[{"type":"tool","tool":"edit"}]}]}`
	recs = parseOpenCode(strings.NewReader(older), "ses_2", "")
	if len(recs) != 1 || recs[0].Model != "p/m2" || recs[0].CostN != 1 || recs[0].Tools[0] != "edit" || recs[0].Project != "/p/old" {
		t.Errorf("%+v", recs)
	}
}

// A fake opencode: it lists two sessions and exports them, and logs what it was asked.
func fakeOpenCode(t *testing.T, dir string) string {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands in for the command")
	}
	script := filepath.Join(dir, "opencode")
	write(t, script, strings.ReplaceAll(`#!/bin/sh
echo "$@" >> "$(dirname "$0")/calls.log"
case "$1 $2" in
"session list") echo '[{"id":"ses_a","updated":100,"directory":"DIR"},{"id":"ses_b","updated":200,"directory":"DIR"}]' ;;
"session export") echo '{"info":{},"messages":[{"type":"assistant","model":{"id":"m","providerID":"p"},"time":{"created":1795389231724},"tokens":{"input":1,"output":1,"cache":{"read":0,"write":0}},"cost":0.5,"content":[]}]}' ;;
esac
`, "DIR", dir))
	os.Chmod(script, 0o755) //nolint:errcheck
	return script
}

func TestOpenCodeIsReadOncePerUpdate(t *testing.T) {
	dir := t.TempDir()
	s := Source{OpenCodeBin: fakeOpenCode(t, dir), OpenCodeDirs: []string{dir, dir}, Cache: filepath.Join(dir, "cache.gz"), Loc: time.UTC}
	exports := func() int {
		data, _ := os.ReadFile(filepath.Join(dir, "calls.log"))
		return strings.Count(string(data), "session export")
	}
	st := load(s).Stats(All, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if st.Total.Turns != 2 || st.Total.CostN != 2 || st.Total.Cost != 1 || exports() != 2 {
		t.Fatalf("%+v exports %d", st.Total, exports())
	}
	load(s)
	if exports() != 2 {
		t.Errorf("read again: %d exports", exports())
	}
	if cached := s.Cached(); cached == nil || len(cached.Recs) != 2 {
		t.Errorf("cache: %+v", cached)
	}
}

func TestCacheIsUsedUntilTheFileChanges(t *testing.T) {
	dir, cache := t.TempDir(), filepath.Join(t.TempDir(), "usage-cache.json.gz")
	path := filepath.Join(dir, "p", "s.jsonl")
	write(t, path, cLine("m1", "r1", "2026-11-20T10:00:00Z", 5, ""))
	s := Source{Claude: dir, Cache: cache, Loc: time.UTC}
	if d := load(s); len(d.Recs) != 1 {
		t.Fatal(d.Recs)
	}
	info, _ := os.Stat(path)
	// Same size and time: it isn't read again, so the old numbers stay.
	write(t, path, cLine("m1", "r1", "2026-11-20T10:00:00Z", 9, ""))
	os.Chtimes(path, info.ModTime(), info.ModTime()) //nolint:errcheck
	if d := load(s); d.Recs[0].Tok.Out != 5 {
		t.Errorf("read again though unchanged: %+v", d.Recs[0])
	}
	// A different time: it is.
	later := info.ModTime().Add(time.Minute)
	os.Chtimes(path, later, later) //nolint:errcheck
	if d := load(s); d.Recs[0].Tok.Out != 9 {
		t.Errorf("not read again: %+v", d.Recs[0])
	}
	// A bigger file, and then none.
	write(t, path, cLine("m1", "r1", "2026-11-20T10:00:00Z", 9, "")+cLine("m2", "r2", "2026-11-20T10:00:00Z", 1, ""))
	if d := s.Cached(); d == nil || len(d.Recs) != 1 {
		t.Errorf("Cached reads nothing: %+v", d)
	}
	if d := load(s); len(d.Recs) != 2 {
		t.Errorf("grown: %+v", d.Recs)
	}
	os.Remove(path)
	if d := load(s); len(d.Recs) != 0 {
		t.Errorf("removed file still counts: %+v", d.Recs)
	}
	write(t, cache, "garbage")
	if d := s.Cached(); d != nil {
		t.Errorf("bad cache read: %+v", d)
	}
}

func TestLoadStopsWhenCancelled(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "p", "s.jsonl"), cLine("m1", "r1", "2026-11-20T10:00:00Z", 5, ""))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := Source{Claude: dir, Cache: filepath.Join(t.TempDir(), "c.gz")}
	if d := s.Load(ctx, func(Progress) {}); len(d.Recs) != 0 {
		t.Errorf("read after cancelling: %+v", d.Recs)
	}
	if _, err := os.Stat(s.Cache); err == nil {
		t.Error("a cancelled read kept a cache")
	}
}

func TestLazyCountsOnlyTheOtherTools(t *testing.T) {
	dir := t.TempDir()
	lazy := filepath.Join(dir, "usage.json")
	write(t, lazy, `{"daily":{"2026-11-20":{"Gemini|gemini-pro":{"turns":3,"tokens":{"In":10,"Out":5},"cost":0.3},"Claude Code|opus":{"turns":9}}}}`)
	st := load(Source{Lazy: lazy, Loc: time.UTC}).Stats(All, time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC))
	if st.Total.Turns != 3 || st.Total.CostN != 3 || st.Providers[0].Name != "Gemini" || st.Hours != [24]Cell{} {
		t.Errorf("%+v %+v", st.Total, st.Providers)
	}
}

func rec(day string, hour int, prov string, n int) Rec {
	d, _ := time.ParseInLocation(time.DateOnly, day, time.UTC)
	return Rec{T: d.Add(time.Duration(hour) * time.Hour).Unix(), Prov: prov, Model: prov + "-m", N: n, Tok: tokens(10 * n)}
}

func TestRangesStreaksAndHours(t *testing.T) {
	d := &Data{loc: time.UTC, Recs: []Rec{
		rec("2026-11-23", 9, Claude, 2), rec("2026-11-22", 23, Codex, 1), rec("2026-11-21", 1, Claude, 1),
		rec("2026-11-10", 9, Claude, 4), rec("2026-11-09", 9, Claude, 1), rec("2026-09-01", 9, Claude, 1),
	}}
	now := time.Date(2026, 11, 23, 15, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		r           Range
		turns, days int
	}{{Today, 2, 1}, {Week, 4, 7}, {Month, 9, 30}, {All, 10, 84}} {
		st := d.Stats(c.r, now)
		if st.Total.Turns != c.turns || len(st.Days) != c.days {
			t.Errorf("%s: %d turns over %d days", Names[c.r], st.Total.Turns, len(st.Days))
		}
	}
	st := d.Stats(Week, now)
	if st.Streak != 3 || st.BestStreak != 3 || st.ActiveDays != 3 {
		t.Errorf("streak %d best %d active %d", st.Streak, st.BestStreak, st.ActiveDays)
	}
	if st.Hours[9].Turns != 2 || st.Hours[23].Turns != 1 || st.Weekdays[0].Turns != 2 { // 23 Nov 2026 is a Monday.
		t.Errorf("hours %v weekdays %v", st.Hours, st.Weekdays)
	}
	// With nothing today, yesterday's streak still stands; two days without ends it.
	if s := d.Stats(Week, now.AddDate(0, 0, 1)); s.Streak != 3 {
		t.Errorf("streak the day after: %d", s.Streak)
	}
	if s := d.Stats(Week, now.AddDate(0, 0, 2)); s.Streak != 0 {
		t.Errorf("streak two days after: %d", s.Streak)
	}
	if s := d.Stats(All, now); s.Providers[0].Name != Claude || Sorted(s.Providers, Turns)[0].Turns != 9 {
		t.Errorf("%+v", s.Providers)
	}
	if st := (&Data{loc: time.UTC}).Stats(All, now); !st.Empty {
		t.Error("nothing isn't empty")
	}
}

func tokens(n int) agent.Tokens { return agent.Tokens{In: n} }
