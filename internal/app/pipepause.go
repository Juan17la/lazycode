package app

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Pausing a pipeline: Pause lets the step working finish, then stops before the next one; Pause now
// interrupts its agents at once. Resume goes on from there, and agents stopped part way are told to
// go on, not given their brief again. A paused pipeline is saved, one per folder, next to the saved
// threads, so it can be resumed after LazyCode closes: quitting while one runs pauses it too.

// freshPipeline is a new pipeline for the folder, asking before what the settings say.
func (a *app) freshPipeline() *pipeline {
	p := newPipeline(a.dirPath())
	// Its agents are Claude Code unless it isn't installed: then the first tool that is.
	if tools := a.pipeProviders(); len(tools) > 0 && !slices.Contains(tools, "Claude Code") {
		for _, st := range p.stages {
			for _, ag := range st.agents {
				ag.provider, ag.model = tools[0], "" // Haiku is Claude's.
			}
		}
	}
	return p
}

// pipeGo goes on to step i (or, with decide, the decision after step i), unless a pause waits for
// this moment: then it pauses here instead.
func (a *app) pipeGo(i int, note string, decide bool) {
	p := a.pipe
	if p.pausing {
		p.pausing = false
		p.state, p.resume = pipePaused, &pipeResume{Step: i, Note: note, Decide: decide}
		a.savePipeline()
		a.pipeTell("The pipeline paused, as asked.")
		return
	}
	if decide {
		a.pipeDecide()
		return
	}
	a.pipeStage(i, note)
}

// pausePipeline pauses: at once with now, interrupting the agents working, else once the step working
// is done. A decision waiting is put away until it resumes.
func (a *app) pausePipeline(now bool) {
	p := a.pipe
	switch p.state {
	case pipeDeciding:
		a.dropPrompt(p.asked)
		p.review = nil
		p.state, p.resume = pipePaused, &pipeResume{Step: p.run, Decide: true}
	case pipeRunning:
		if !now {
			p.pausing = true
			a.message = "Pausing once " + p.name(p.run) + " is done. Pause again to pause now."
			return
		}
		for e := range p.busy {
			p.halted[e] = true
			if e.chat != nil {
				a.interrupt(e.chat)
			}
		}
		clear(p.busy)
		p.state, p.resume = pipePaused, &pipeResume{Step: p.run, Cont: true}
	default:
		return
	}
	p.pausing = false
	a.parkPipeline() // Resume starts them again, and tells the interrupted ones to go on.
	a.savePipeline()
	a.message = "Paused. Resume goes on from here, even after LazyCode closes."
}

// resumePipeline goes on from where the pipeline paused.
func (a *app) resumePipeline() {
	p := a.pipe
	if p.state != pipePaused || p.resume == nil {
		return
	}
	if why := a.pipeToolsMissing(); why != "" {
		a.message = why
		return
	}
	r := *p.resume
	p.resume = nil
	switch {
	case r.Decide:
		p.run = r.Step
		a.pipeDecide()
	case r.Cont:
		p.continuing = true
		a.pipeStage(r.Step, r.Note)
		p.continuing = false
	default:
		a.pipeStage(r.Step, r.Note)
	}
	a.savePipeline()
}

// dropPrompt takes a question off the status line without answering it.
func (a *app) dropPrompt(q *prompt) {
	a.prompts = slices.DeleteFunc(a.prompts, func(p *prompt) bool { return p == q })
}

// savedPipeline is a paused pipeline on disk: its settings, what its steps said, and its agents'
// threads by ID.
type savedPipeline struct {
	ID      string       `json:"id,omitempty"` // The run, as its agents' threads carry it.
	Perm    string       `json:"perm,omitempty"`
	Limit   *int         `json:"limit,omitempty"` // Missing in one saved before there was a limit: the default.
	Full    bool         `json:"full,omitempty"`
	Custom  string       `json:"custom,omitempty"`  // Personalize's table, as a thread keeps it.
	Mode    string       `json:"mode,omitempty"`    // Before Permission: the agents' permission mode,
	Approve string       `json:"approve,omitempty"` // and "risky" or "all".
	Run     int          `json:"run"`
	Failed  int          `json:"failed,omitempty"`
	Resume  pipeResume   `json:"resume"`
	Halted  []string     `json:"halted,omitempty"`
	Stages  []savedStage `json:"stages"`
}

type savedStage struct {
	Kind   int          `json:"kind"`
	Rules  string       `json:"rules,omitempty"`
	Review *bool        `json:"review,omitempty"` // Missing in a pipeline saved before steps had it: their default.
	Out    string       `json:"out,omitempty"`
	Agents []savedAgent `json:"agents"`
}

type savedAgent struct {
	Provider string   `json:"provider,omitempty"`
	Model    string   `json:"model,omitempty"`
	Effort   string   `json:"effort,omitempty"`
	Task     string   `json:"task,omitempty"`
	Rules    string   `json:"rules,omitempty"` // Its own constraints.
	Skills   []string `json:"skills,omitempty"`
	Plugins  []string `json:"plugins,omitempty"`
	Last     string   `json:"last,omitempty"`
	Thread   string   `json:"thread,omitempty"` // Its thread's ID.
}

// pipelinesPath is the file of paused pipelines, by folder, next to the saved threads.
func (a *app) pipelinesPath() string {
	if a.sessions.path == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.sessions.path), "pipelines.json")
}

func readPipelines(path string) map[string]savedPipeline {
	all := map[string]savedPipeline{}
	data, err := os.ReadFile(path)
	if err == nil {
		json.Unmarshal(data, &all) //nolint:errcheck // A broken file is as good as none.
	}
	return all
}

// savePipeline keeps the pipeline on disk while it's paused, and forgets it once it isn't.
func (a *app) savePipeline() {
	p, path := a.pipe, a.pipelinesPath()
	if p == nil || path == "" {
		return
	}
	all := readPipelines(path)
	if _, had := all[p.dir]; !had && p.state != pipePaused {
		return
	}
	delete(all, p.dir)
	if p.state == pipePaused && p.resume != nil {
		limit := p.limit
		sp := savedPipeline{ID: p.id, Perm: p.perm, Limit: &limit, Full: p.full, Custom: encodePerms(p.custom), Run: p.run, Failed: p.failed, Resume: *p.resume}
		for e := range p.halted {
			sp.Halted = append(sp.Halted, e.ID)
		}
		for _, st := range p.stages {
			review := st.review
			ss := savedStage{Kind: st.kind, Rules: st.rules, Out: st.out, Review: &review}
			for _, ag := range st.agents {
				sa := savedAgent{Provider: ag.provider, Model: ag.model, Effort: ag.effort, Task: ag.task, Rules: ag.rules, Skills: ag.skills, Plugins: ag.plugins, Last: ag.reply()}
				if ag.e != nil {
					sa.Thread = ag.e.ID
				}
				ss.Agents = append(ss.Agents, sa)
			}
			sp.Stages = append(sp.Stages, ss)
		}
		all[p.dir] = sp
	}
	a.writePipelines(all)
}

// writePipelines saves the paused pipelines, by folder.
func (a *app) writePipelines(all map[string]savedPipeline) {
	a.sessions.pausedAt = time.Time{}
	data, err := json.MarshalIndent(all, "", "  ")
	if err == nil {
		err = os.WriteFile(a.pipelinesPath(), data, 0o600)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		a.message = "The paused pipeline wasn't saved: " + err.Error()
	}
}

// loadPipeline is the paused pipeline saved for dir, with its agents joined to their threads, or nil.
func (a *app) loadPipeline(dir string) *pipeline {
	path := a.pipelinesPath()
	if path == "" {
		return nil
	}
	sp, ok := readPipelines(path)[dir]
	if !ok || len(sp.Stages) < 2 {
		return nil
	}
	p := newPipeline(dir)
	if sp.ID != "" {
		p.id = sp.ID
	}
	p.perm, p.run, p.failed, p.state = savedPerm(sp), sp.Run, sp.Failed, pipePaused
	if sp.Limit != nil {
		p.limit = *sp.Limit
	}
	p.full = sp.Full
	if sp.Custom != "" {
		p.custom = decodePerms(sp.Custom)
	}
	resume := sp.Resume
	p.resume = &resume
	thread := func(id string) *sessionEntry {
		for _, e := range a.sessions.entries {
			if id != "" && e.ID == id {
				return e
			}
		}
		return nil
	}
	p.stages = nil
	for _, ss := range sp.Stages {
		st := newStage(ss.Kind)
		st.rules, st.out, st.agents = ss.Rules, ss.Out, nil
		if ss.Review != nil {
			st.review = *ss.Review
		}
		for _, sa := range ss.Agents {
			st.agents = append(st.agents, &pipeAgent{provider: sa.Provider, model: sa.Model, effort: sa.Effort, task: sa.Task, rules: sa.Rules, skills: sa.Skills, plugins: sa.Plugins, last: sa.Last, e: thread(sa.Thread)})
		}
		if len(st.agents) == 0 || ss.Kind < 0 || ss.Kind >= len(stageKinds) {
			return nil
		}
		p.stages = append(p.stages, st)
	}
	for _, st := range p.stages { // Threads saved before runs had an ID join this one.
		for _, ag := range st.agents {
			if ag.e != nil && ag.e.Pipeline == "" {
				ag.e.Pipeline, ag.e.PipeTitle = p.id, p.title()
			}
		}
	}
	for _, id := range sp.Halted {
		if e := thread(id); e != nil {
			p.halted[e] = true
		}
	}
	p.run = max(0, min(p.run, len(p.stages)-1))
	p.resume.Step = max(0, min(p.resume.Step, len(p.stages)-1))
	p.sel = p.run
	return p
}

// savedPerm is a saved pipeline's Permission, or the nearest one to what one saved before there was
// one: bypassing them all is everything, asking about every command is ask, and risky is critical.
func savedPerm(sp savedPipeline) string {
	switch {
	case slices.Contains(permChoices, sp.Perm):
		return sp.Perm
	case sp.Mode == "bypassPermissions":
		return permAll
	case sp.Approve == "risky":
		return permCritical
	}
	return permAsk
}

// pausePipelineOnQuit keeps a pipeline that's running or waiting on a decision, paused where it is,
// so it can go on next time. Its agents stop with LazyCode.
func (a *app) pausePipelineOnQuit() {
	p := a.pipe
	if p == nil {
		return
	}
	switch p.state {
	case pipeRunning:
		for e := range p.busy {
			p.halted[e] = true
		}
		next := pipeResume{Step: p.run, Cont: len(p.halted) > 0}
		if p.resume != nil {
			next = *p.resume
		}
		p.state, p.resume = pipePaused, &next
	case pipeDeciding:
		p.state, p.resume = pipePaused, &pipeResume{Step: p.run, Decide: true}
	default:
		return
	}
	a.savePipeline()
}
