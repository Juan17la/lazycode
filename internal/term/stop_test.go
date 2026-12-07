package term

import (
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTeeGetsTheOutput(t *testing.T) {
	t.Setenv("LAZYCODE_TERM_HELPER", "lines")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got strings.Builder
	tab, err := StartTee(t.TempDir(), []string{exe}, 80, 24, func() {}, func(b []byte) {
		mu.Lock()
		defer mu.Unlock()
		got.Write(b)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tab.Close)
	waitFor(t, tab, "helper ready")
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(got.String(), "line 0") || !strings.Contains(got.String(), "line 199") {
		t.Fatalf("got %q", got.String())
	}
}

func TestClearAndScroll(t *testing.T) {
	tab := startHelper(t, "lines")
	tab.ScrollView(50)
	if got := tab.ScrolledBack(); got != 50 {
		t.Fatalf("%d back", got)
	}
	tab.Clear()
	if text := strings.TrimSpace(tab.Text()); text != "" {
		t.Fatalf("left %q", text)
	}
	tab.ScrollView(50)
	if got := tab.ScrolledBack(); got != 0 {
		t.Fatalf("%d back after clearing", got)
	}
}

func TestResizeKeepingKeepsTheLastLines(t *testing.T) {
	tab := startHelper(t, "lines")
	tab.ResizeKeeping(60, 10)
	if text := tab.Text(); !strings.Contains(text, "line 199") || !strings.Contains(text, "helper ready") {
		t.Fatalf("lost the end:\n%s", text)
	}
	tab.ScrollView(1000)
	if tab.ScrolledBack() < 180 {
		t.Fatalf("only %d lines back", tab.ScrolledBack())
	}
	tab.ResizeKeeping(60, 30)
	if text := tab.Text(); !strings.Contains(text, "line 199") {
		t.Fatalf("lost growing:\n%s", text)
	}
}
