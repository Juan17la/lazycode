package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteSkill(t *testing.T) {
	dir := t.TempDir()
	text := "Review: the diff\nfor security problems"
	path, err := writeSkill(dir, "Review the Diff!", text)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, ".claude", "skills", "review-the-diff", "SKILL.md"); path != want {
		t.Fatalf("path %s, want %s", path, want)
	}
	got, _ := os.ReadFile(path)
	want := "---\nname: review-the-diff\ndescription: \"Review: the diff\"\n---\n\n" + text + "\n"
	if string(got) != want {
		t.Errorf("got %q", got)
	}
	if _, err := writeSkill(dir, "review the diff", "other"); err == nil {
		t.Error("replaced a skill that was there")
	}
	if _, err := writeSkill(dir, "¿?", "x"); err == nil {
		t.Error("saved a skill with no name")
	}
}
