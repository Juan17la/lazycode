# How people work with AI coding agents (December 2026), and what LazyCode should do about it

Research notes for deciding what replaces the Pipeline in Orchestrator. Sources are at the end. Where a figure comes from a vendor survey or a secondary write-up, it says so.

## 1. How the work actually goes now

**The writing got cheap. Checking it didn't.**

- 66% of developers name "AI solutions that are almost right, but not quite" as their top frustration, and 45% say debugging AI code takes longer than expected. Trust in AI output fell from 43% to 33% in a year (Stack Overflow survey 2025).
- Review is now the bottleneck. 45% of engineers and leaders call review capacity their top constraint, and only 26% are very confident they understand AI changes as well as human ones (LeadDev 2026, sponsored by CodeRabbit). One survey puts review at 11.4 h a week against 9.8 h writing (Digital Applied, single survey). Sonar: 95% spend effort checking AI output, 38% say it's harder than reviewing a colleague's code.
- The makers of Vibe Kanban said it plainly: the limit used to be how fast code was written, and now it's how fast humans can plan, review and keep track of what the agents produce.
- Speed gains are real but smaller than people feel. METR's 2025 trial found experienced developers 19% *slower* with AI while believing they were 20% faster. Their February 2026 follow-up suggests a speed-up now (about 4% to 18% less time), but METR calls those numbers unreliable.

**Where the time goes in a typical day with Claude Code, Codex or Cursor:**

1. **Re-explaining the project.** Each new session starts cold. People paste the same background, the same "use pnpm, not npm", the same "don't touch the generated folder".
2. **Repeating prompts.** "Write tests for this", "review this diff for X", "make a PR description" are typed again and again, slightly differently each time.
3. **Correcting the same mistakes.** The agent adds comments you don't want, uses the wrong pattern, skips a step. You correct it, and next session it does it again.
4. **Checking whether "done" is done.** The agent says it finished. Did the tests run? Did it do all the acceptance criteria? Did the UI really render? (One documented case: an agent passed build and tests and silently skipped a criterion because a grep failed.)
5. **Keeping rules in sync across tools.** CLAUDE.md, AGENTS.md, .cursor/rules, GEMINI.md drift apart, because prose has no compiler.
6. **Planning and tracking.** Spec-driven tools (Spec Kit, Kiro, BMAD, OpenSpec) each bring their own templates and folders. People rebuild a plan template per project.

## 2. What the evidence says about many agents

**Multi-agent setups burn tokens; that's mostly why they work when they work.** Anthropic's own research system uses about 15× the tokens of a chat (a single agent uses about 4×). They say it pays off only where the task is valuable enough, and that coding is *less* parallelisable than research.

**Writers should be single-threaded.** Cognition ("Don't Build Multi-Agents", 2025, and the April 2026 follow-up): decisions get spread across agents, context can't be shared fully, and each action carries implicit decisions the others don't see. What works: one writer, plus read-only helpers and clean-context reviewers. Their reviewer catches about 2 bugs per PR *because* it doesn't carry the writer's context.

**Anthropic's guidance on subagents** (Claude Code docs and blog, 2026): use them for context isolation, parallel independent work, or a fresh pair of eyes. Avoid them for sequential dependent work, same-file edits and small tasks. "Too many specialist agents" is named as a failure mode. Handing the same task to a subagent "doesn't make the answer any better".

A correction to the premise: I found no Anthropic text that says "role-based agents are bad" in those words. Their own subagent article even shows a design → implement → test chain. What they and Cognition do say is close enough to matter: each extra agent costs tokens and loses context, writers shouldn't run in parallel on shared code, and a role split only earns its cost when the stage truly benefits from a clean context (review is the clear case).

**Rules files should be short.** "Only write down what Claude can't find by reading the repo"; keep CLAUDE.md under about 200 lines; spend it on gotchas, not the obvious. Claude 5 models need fewer rules and more judgement (Anthropic cut over 80% of Claude Code's system prompt). Hard rules belong in hooks, linters or deny rules, not in shouting (IMPORTANT doesn't fix it). Research cited by Addy Osmani: LLM-written AGENTS.md files give no benefit and raise cost over 20%.

**Spec-driven development helps, with a cost.** In one benchmark of 50 tickets, a no-spec control cost $2.43 per merged ticket and Kiro $2.35; heavyweight frameworks spend tokens reasoning about their own rules. The lesson: specs pay when they're short and checkable.

## 3. The SpaceX / Grok Bot setup, as far as it can be checked

The engineer is Lauren Tan (a similar essay is credited to Lingxi Li). The numbers are **10 to 20 agents** for her and **200+ cloud agents** for one team, not 100,000. "Thousands" appears only as the axis of her "trust curve" chart. All sources are X posts and secondary blogs; none is an official announcement.

What's worth copying is not the number of agents, it's the discipline around them:

- **Ownership by area, not by role.** Each bot owns a domain (iOS, Android, desktop and CI, infra, the harness), end to end. Not "an architect bot and a tester bot".
- **Done means proof.** No PR reaches review without evidence: screenshots, a reproduction on the commit before the fix. "The build passed" is not accepted.
- **A loop checks the queue.** Every 30 minutes something looks at open PRs for failing CI, review comments and conflicts, and sends work back.
- **Rules harden over time.** A playbook is updated after postmortems. Anything said three times in PR comments becomes a lint rule. 99% of agent-written comments were junk, so a CI rule now fails on them.
- **Humans approve merges.** Routines prepare PRs, never merge them.
- **Trust comes from verification, not stronger models.** Their own line: "Agents guess, and they don't know they're guessing."

## 4. What went wrong with LazyCode's Pipeline

The Pipeline (docs/17-orchestrator.md) runs Plan → Implement → Test → Optimize → Document → Report, each step with up to 50 agents, each agent a full tool session.

1. **It splits by role, which is the expensive split.** Every step is a new agent that has to rebuild context from the step before. "Each step is told what the steps before it said" is a lossy summary hand-off. That's the 15× token bill with none of the research-style parallelism that justifies it.
2. **Parallel writers in one folder.** Implement agents "each take their part, at the same time, in the same folder". This is exactly what Cognition and Anthropic advise against. The Plan step's Shared section (who owns which file, shared names and routes) is a workaround for a problem the design creates.
3. **The plan decides for agents that haven't seen the code.** Plan pre-splits work for agents it can't see working. Implicit decisions made inside one agent never reach the others.
4. **Testing is self-reported.** A Test agent ending with `VERDICT: PASS` is an LLM grading LLM work in words. Nothing deterministic runs. This is the part users most need to be solid, and it's the softest.
5. **Optimize, Document and Report are steps that cost a full session each** for work that is either a one-line request to the same agent or not needed.
6. **It competes where the tools are strongest.** Claude Code has plan mode, subagents, `/batch`, agent teams, worktrees and checkpoints; Codex and Cursor have their own. A wrapper around those will always be a version behind, and it's the part of LazyCode that needed the most fragile code (stream protocols, per-tool permission mapping, a catalog of tools never run).
7. **It asks for set-up before value.** Steps, agents per step, provider, model, effort, constraints per step and per agent: many decisions before anything happens, for a result no better than one good prompt.

What was right, and should stay: worktrees per branch, approvals with a risk table, change tracking and undo, checkpoints where the human decides, pausing and resuming from disk, provider-neutral harnesses, usage tracking. Those are the pieces of a *control* layer. The mistake was putting a *thinking* layer (roles, plans written for other agents) on top of tools that already think better.

## 5. What to build instead

The thesis: **LazyCode shouldn't run the agents' thinking. It should own the three things no single agent tool owns: the project's context, the backlog of work, and the review of what comes back.** All of it as plain text files in the repo, so any tool can read them and no tokens are spent on a format, and drawn visually in LazyCode for the human.

Ordered by value for effort, given what's already in the code.

### 5.1 Repeated-prompt and repeated-correction finder (unique, cheap)

`internal/session` already reads Claude Code, Codex and OpenCode history (`AllHistory`, `Read` → turns with role and text). Scan the user's turns per project:

- Prompts typed several times with small variations → offer to save one as a skill or slash command (`.claude/skills/`, `.claude/commands/`, Codex prompts), written once, readable by every tool.
- Corrections said several times ("don't add comments", "use pnpm") → offer to add one line to AGENTS.md, or better, a hook or lint rule when it's an always/never rule.

This is Lauren Tan's "said three times becomes a lint rule", automated. Nobody ships this, and it answers "I copy the same prompt again and again" directly.

### 5.2 One context file, kept honest

- AGENTS.md as the source; CLAUDE.md as a one-line import of it; other tools' files generated from it. A view that shows drift between them.
- A context check: line count against the ~200-line guide, token cost of what every session loads, paths and commands mentioned that no longer exist, duplicate rules, rules with "always/never" that should be hooks.
- Folder-scoped context for multi-folder projects (LazyCode already groups folders into projects): the API's gotchas load only for the API.

### 5.3 Backlog in the repo, drawn as a board

Tasks as Markdown files (like Backlog.md: one file per task, with status, acceptance criteria and checks in front matter). LazyCode draws them as a board and a checklist; agents just read the file. This is the "make it visual, keep it text" idea: the human sees a kanban, the agent sees 30 lines of Markdown.

Templates for spec, task and decision records ship with LazyCode, short by design (the benchmark above says long ones cost more than they help). A "new spec" action can run the interview pattern Anthropic recommends: the agent asks questions, writes SPEC.md, and the build starts in a fresh session.

### 5.4 Task runs: one task, one agent, one worktree

Replace the Pipeline with this: pick tasks from the board, each starts the user's chosen tool in its own worktree (already built) with the task file as its prompt. Parallelism comes from **independent tasks**, never from splitting one task across writers. That's how Conductor, Vibe Kanban and the Grok Bot setup all work.

### 5.5 Deterministic checks as the definition of done

Each task (or the project) lists commands: tests, lint, type check, build, a screenshot script. When the agent stops, LazyCode runs them itself, not an LLM. If they fail, the output goes back to the same agent, with a retry cap (Osmani suggests stopping after three stuck rounds). Optionally, one read-only reviewer with a clean context, which is the one place a second agent is proven to pay.

### 5.6 A review inbox

Because review is the bottleneck, this is where LazyCode can be better than the agent tools. One list of finished tasks, each with: the diff (Git view exists), which checks passed, the evidence, the tokens and cost (usage page exists), and the acceptance criteria ticked or not. Actions: approve and commit or open a PR, send back with a note, discard the worktree. Merging stays human.

### 5.7 Smaller ideas

- **Decision log the agents can search**: ADRs in `docs/decisions/`, linked from AGENTS.md, so "why is it like this" doesn't need re-explaining (LazyCode already keeps one in docs/16-decisions.md).
- **Hooks manager**: show and edit the guardrails each tool enforces, in one place.
- **Cost per merged task** rather than per thread: the number teams actually care about.

### What to skip

Roles (architect, tester, optimizer agents), a planner that writes briefs for other agents, parallel writers in one folder, an LLM verdict standing in for tests, and anything that re-implements what Claude Code or Codex already do in their own screens.

## 6. Suggested order

1. Repeated-prompt finder (5.1): small, uses existing code, shows the new direction immediately.
2. Context check and AGENTS.md sync (5.2).
3. Backlog files and board (5.3).
4. Task runs in worktrees with deterministic checks (5.4, 5.5), reusing the Pipeline's run, pause, approval and checkpoint code.
5. Review inbox (5.6). Then retire the Pipeline.

## Sources

- [Stack Overflow Developer Survey 2025, AI section](https://stackoverflow.blog/2025/07/29/developers-remain-willing-but-reluctant-to-use-ai-the-2025-developer-survey-results-are-here)
- [METR 2025 study](https://metr.org/blog/2025-07-10-early-2025-ai-experienced-os-dev-study/) and [February 2026 update](https://metr.org/blog/2026-02-24-uplift-update/)
- [LeadDev survey via VentureBeat](https://venturebeat.com/technology/nearly-half-of-surveyed-engineers-and-leaders-say-the-ai-agents-that-write-their-code-also-review-it), [Sonar State of Code 2026](https://www.sonarsource.com/state-of-code-developer-survey-report.pdf), [Digital Applied survey](https://www.digitalapplied.com/blog/ai-coding-tool-adoption-2026-developer-survey)
- [Anthropic: multi-agent research system](https://www.anthropic.com/engineering/multi-agent-research-system)
- [Anthropic: effective context engineering](https://www.anthropic.com/engineering/effective-context-engineering-for-ai-agents), [the new rules of context engineering for Claude 5](https://claude.com/blog/the-new-rules-of-context-engineering-for-claude-5-generation-models), [subagents in Claude Code](https://claude.com/blog/subagents-in-claude-code), [Claude Code best practices](https://code.claude.com/docs/en/best-practices), [hooks guide](https://code.claude.com/docs/en/hooks-guide), [verification loops with skills](https://claude.com/blog/building-verification-loops-in-claude-code-with-skills)
- [Cognition: Don't Build Multi-Agents](https://cognition.ai/blog/dont-build-multi-agents) and [Multi-Agents: What's Actually Working](https://cognition.com/blog/multi-agents-working)
- [Addy Osmani: The Code Agent Orchestra](https://addyosmani.com/blog/code-agent-orchestra/)
- [Spec Kit vs BMAD vs OpenSpec](https://dev.to/willtorber/spec-kit-vs-bmad-vs-openspec-choosing-an-sdd-framework-in-2026-d3j), [Uvik SDD benchmark](https://uvik.net/?p=7598)
- [Keeping CLAUDE.md, AGENTS.md and .cursorrules in sync](https://getunblocked.com/blog/keeping-claude-md-agents-md-cursorrules-in-sync/)
- [Vibe Kanban launch](https://www.ycombinator.com/launches/Nwy-vibe-kanban-10x-your-claude-code-usage), [Conductor overview](https://madewithlove.com/blog/conductor-running-multiple-ai-coding-agents-in-parallel.md), [Backlog.md](https://github.com/MrLesk/Backlog.md)
- Grok Bot / SpaceX (secondary sources, unverified): [happyrock.cloud deep dive](https://happyrock.cloud/blog/2026-09-02_b_en/), [explainx.ai on 200+ agents](https://explainx.ai/blog/grok-bot-engineering-org-200-cloud-agents-lingxi-li-2026), [devenkoai guide](https://devenkoai.substack.com/p/how-spacex-ai-engineers-actually)
