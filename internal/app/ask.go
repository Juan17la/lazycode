package app

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Juan17la/lazycode/internal/session"
)

// Claude's questions: AskUserQuestion comes as an approval, with questions that each have options.
// They're shown in the chat one at a time, a number picks an option, and the answers go back in the
// tool's input, which is how Claude Code takes them.

type question struct {
	text, header string
	options      []option
	multi        bool
	picked       []bool
	other        string // Typed instead of picking an option.
}

type option struct{ label, description string }

// parseQuestions reads AskUserQuestion's input. None means it isn't one this understands.
func parseQuestions(raw json.RawMessage) []*question {
	var in struct {
		Questions []struct {
			Question    string `json:"question"`
			Header      string `json:"header"`
			MultiSelect bool   `json:"multiSelect"`
			Options     []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
			} `json:"options"`
		} `json:"questions"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return nil
	}
	var out []*question
	for _, q := range in.Questions {
		if q.Question == "" || len(q.Options) == 0 || len(q.Options) > 9 {
			return nil
		}
		one := &question{text: q.Question, header: q.Header, multi: q.MultiSelect, picked: make([]bool, len(q.Options))}
		for _, o := range q.Options {
			one.options = append(one.options, option{o.Label, o.Description})
		}
		out = append(out, one)
	}
	return out
}

// askKey is a key while a question waits: a number picks (or, with several allowed, ticks) an option,
// Enter goes on from ticked ones, and n or Esc declines to answer.
func (a *app) askKey(e *sessionEntry, it *chatItem, name string) {
	q := it.questions[it.at]
	switch {
	case name == "n" || name == "esc":
		a.answerTool(e, it, false, false)
	case len(name) == 1 && name[0] >= '1' && name[0] <= '9':
		a.pickOption(e, it, int(name[0]-'1'))
	case name == "enter" && q.multi && slices.Contains(q.picked, true):
		a.nextQuestion(e, it)
	default:
		a.message = pick(q.multi, "A number ticks an option, Enter goes on, n declines.", "A number picks an option, n declines.")
	}
}

func (a *app) pickOption(e *sessionEntry, it *chatItem, i int) {
	q := it.questions[it.at]
	if i < 0 || i >= len(q.options) {
		return
	}
	if q.multi {
		q.picked[i] = !q.picked[i]
		return
	}
	q.picked[i] = true
	a.nextQuestion(e, it)
}

// nextQuestion goes to the next question, or sends the answers once they're all in.
func (a *app) nextQuestion(e *sessionEntry, it *chatItem) {
	it.at++
	if it.at < len(it.questions) {
		return
	}
	c := e.chat
	if c == nil || c.drv == nil {
		return
	}
	answers := map[string]string{}
	var said []string
	for _, q := range it.questions {
		var labels []string
		for i, o := range q.options {
			if q.picked[i] {
				labels = append(labels, o.label)
			}
		}
		if q.other != "" {
			labels = []string{q.other}
		}
		answers[q.text] = strings.Join(labels, ", ")
		said = append(said, answers[q.text])
	}
	var input map[string]any
	if json.Unmarshal(it.raw, &input) != nil || input == nil {
		input = map[string]any{}
	}
	input["answers"] = answers
	data, err := json.Marshal(input)
	if err != nil {
		return
	}
	c.drv.AnswerWith(it.id, data)
	it.answer = "Answered: " + strings.Join(said, "; ")
	if c.pendingApproval() == nil {
		e.status = session.Running
	}
}

// answerOther answers the question waiting with what was typed, instead of one of its options.
func (a *app) answerOther(e *sessionEntry, it *chatItem, text string) {
	it.questions[it.at].other = text
	a.nextQuestion(e, it)
}

// questionLines draws the question that waits: what it asks, then its options, which a click picks.
func (a *app) questionLines(e *sessionEntry, it *chatItem, width int) []chatLine {
	q := it.questions[it.at]
	var out []chatLine
	head := "◆ "
	if q.header != "" {
		head += q.header + ": "
	}
	if len(it.questions) > 1 {
		head += fmt.Sprintf("(%d of %d) ", it.at+1, len(it.questions))
	}
	for _, line := range wrapText(head+q.text, width) {
		out = append(out, chatLine{text: line, style: a.th.success})
	}
	for i, o := range q.options {
		box := fmt.Sprintf("[%d] ", i+1)
		if q.multi {
			box += pick(q.picked[i], "☑ ", "☐ ")
		}
		text := box + o.label
		if o.description != "" {
			text += " · " + o.description
		}
		i := i
		for j, line := range wrapText(text, width) {
			out = append(out, chatLine{text: pick(j == 0, line, "    "+line), style: pick(q.picked[i], a.th.active, a.th.accent),
				click: func() { a.pickOption(e, it, i) }})
		}
	}
	out = append(out, chatLine{text: pick(q.multi, "Numbers tick options · Enter goes on · n declines", "A number picks · n declines"), style: a.th.muted})
	return out
}
