package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Juan17la/lazycode/internal/session"
)

// Prompts you repeat: what was typed three times or more in this folder's past sessions, with any
// tool, offered as a skill so it's written once. Claude Code (and OpenCode) offer a skill as /name.

// repeatSessions is how many of the folder's latest sessions are read: each is read whole.
const repeatSessions = 200

func (a *app) openRepeats() {
	dir := a.dirPath()
	var found []session.Repeat
	reading := true
	go func() {
		var prompts []string
		n := 0
		for _, p := range readHistory([]string{dir}) { // Newest first.
			if n == repeatSessions {
				break
			}
			if p.Dir != dir && !strings.HasPrefix(p.Dir, dir+string(filepath.Separator)) {
				continue
			}
			n++
			turns, _ := session.Read(p) //nolint:errcheck // One that can't be read has nothing to add.
			var asked []string
			for _, t := range turns {
				if t.Role == "user" {
					asked = append(asked, t.Text)
				}
			}
			prompts = append(asked, prompts...) // Oldest first, so each keeps its latest wording.
		}
		r := session.Repeats(prompts, 3)
		a.post(func() {
			found, reading = r, false
			a.requestRedraw()
		})
	}()
	a.openModal(&modal{title: "↻ Prompts you repeat", hint: "Enter save as a skill   Esc close", width: 76, build: func() []modalRow {
		switch {
		case reading:
			return []modalRow{{label: "Reading this folder's past sessions…"}}
		case len(found) == 0:
			return []modalRow{{label: "Nothing typed three times or more in this folder's sessions."}}
		}
		var rows []modalRow
		for _, r := range found {
			line, _, _ := strings.Cut(r.Text, "\n")
			rows = append(rows, modalRow{label: line, value: fmt.Sprintf("×%d", r.Count), run: func() { a.saveRepeat(dir, r.Text) }})
		}
		return rows
	}})
}

// saveRepeat asks for a name and writes the prompt as a skill in the folder, then opens it to edit.
func (a *app) saveRepeat(dir, text string) {
	name := slugName(text)
	submit := func() {
		path, err := writeSkill(dir, name, text)
		if err != nil {
			a.message = "Can't save the skill: " + err.Error()
			return
		}
		a.closeModal(false)
		a.closeModal(false)
		a.openFile(a.dir(), path)
		a.message = "Saved as /" + slugName(name) + ". Edit it to say when to use it."
	}
	a.openModal(&modal{title: "Save as a skill", hint: "Enter save   Esc cancel", submit: submit, build: func() []modalRow {
		return []modalRow{{label: "Name", input: &name}}
	}})
}

// slugName makes a skill's name from any text: its first words, lower case, joined by dashes.
func slugName(text string) string {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !('a' <= r && r <= 'z' || '0' <= r && r <= '9') })
	return strings.Join(words[:min(len(words), 4)], "-")
}

// writeSkill writes .claude/skills/<name>/SKILL.md under dir, and never replaces one that's there.
func writeSkill(dir, name, text string) (string, error) {
	name = slugName(name)
	if name == "" {
		return "", errors.New("it needs a name")
	}
	folder := filepath.Join(dir, ".claude", "skills", name)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(folder, "SKILL.md")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("/%s already exists", name)
		}
		return "", err
	}
	line, _, _ := strings.Cut(text, "\n")
	desc, _ := json.Marshal(line) // A JSON string is a YAML one, whatever the line holds.
	_, err = fmt.Fprintf(f, "---\nname: %s\ndescription: %s\n---\n\n%s\n", name, desc, text)
	return path, errors.Join(err, f.Close())
}
