# Positioning: skillreaper vs /doctor (and /skill-doctor, context-budget)

Internal note, not linked from the README. Checked on 2026-11-18 against
Claude Code 2.1.327 and the `context-budget` skill in everything-claude-code
2.0.0-rc.1. Re-check before quoting this anywhere public: Claude Code changes
often.

**The main competitor is `/doctor`.** It ships with Claude Code, uses real
usage data, covers skills, MCP servers, plugins, hooks and CLAUDE.md, and
applies its fixes after asking, reversibly. `/skill-doctor` is a subset of it
(skills only, report only). `context-budget` is a prompt that estimates sizes
with no usage data. The item-by-item comparison of `/doctor` and reap on the
same setup is in
[`measurements/2026-11-18-doctor-vs-reap.md`](measurements/2026-11-18-doctor-vs-reap.md).

## What each one does

| | skillreaper (`reap`) | `/doctor` (Claude Code) | `/skill-doctor` (Claude Code) | `context-budget` (ECC skill) |
|---|---|---|---|---|
| What it is | Go CLI, installed separately | Built in | Built in (v2.1.252+) | SKILL.md prompt |
| Evidence | Session transcripts | Session history, 30 days, plus subagent runs | Session history | None, static estimates |
| Granularity | Every item, also inside plugins | User skills, MCP servers, whole plugins | User and plugin skills | Files |
| Covers | Skills, MCP servers, subagents, hooks (listed), prose | Skills, MCP servers, plugins, hooks (timed), CLAUDE.md, install health, settings | Skills, plugins not used recently | Agents, skills, rules, MCP, CLAUDE.md |
| Agents | Claude Code, Codex CLI, OpenCode; inventory for Hermes, Gemini CLI, Cursor, OpenClaw | Claude Code | Claude Code | Claude Code |
| Token figures | What the last session's listing actually carried | Estimated from files | Listing line per skill | Estimated from files |
| Acts | Prune, mute, lock, delete; plugin off from the menu | Writes `skillOverrides`, `enabledPlugins`, `disabledMcpServers`, after asking | No | No |
| Undo | `reap restore`, `reap unmute`, backups | Yes, per its report | Nothing to undo | Nothing to undo |
| Per-skill off inside a plugin | Mute (description stripped, skill still callable) | No | No, "can't be turned off individually" | No |
| MCP payload quality | Yes (`reap gap`) | No | No | No |

Measured on one machine, 2026-11-18, nothing changed between runs:

- ecc plugin, as reap sees it: 1 of 261 skills, 2 of 68 subagents and 2 of 6
  MCP servers used in 30 days. `/doctor` keeps the plugin as a whole.
- ecc skill descriptions: 63,032 chars on disk, ~16k tok estimated by
  `/doctor`, ~2,276 tok actually in the last listing per reap.
- `skillOverrides` turns off a user skill but not a plugin skill (tested with a
  throwaway settings file, both `ecc:name` and bare `name`).

## Where /doctor is ahead today

Worth fixing before any comparison goes public:

- reap held 7 user copies of caveman's skills and one personal skill as
  KEEP(claude-md-ref): the caveman plugin's own CLAUDE.md named them. Fixed
  in 0.10.0.
- reap marks 16 skills with `disable-model-invocation` as REAP; they cost
  nothing, so the verdict is noise.
- reap has no Claude Code row for one installed design plugin.
- `/doctor` times hooks (a 12 s `Stop` hook, ~130 ms per tool call), finds
  duplicate skills, stale rules and install problems. reap does none of that.

## Three things only skillreaper does

1. **It looks inside plugins, one item at a time.** `/doctor` keeps or removes
   a whole plugin. reap shows which of a plugin's skills, subagents and MCP
   servers are used, and mutes the rest one by one: the only per-skill lever
   that exists, since Claude Code cannot turn off a single plugin skill.
2. **It works beyond Claude Code.** Codex CLI and OpenCode usage counts; Hermes,
   Gemini CLI, Cursor and OpenClaw are inventoried and held at REVIEW. It also
   scores whether MCP tools return signal or noise, and warns when transcript
   retention is deleting the evidence.
3. **It can turn the freed room into something useful.** `reap reinvest`
   already exists as an experimental command. It reads your sessions through
   `claude -p`, proposes a skill for work none of yours covers, and shows it to
   you. Only for the swaps you pick does it write the SKILL.md and link it into
   `~/.claude/skills`; `--dry-run` writes nothing (`internal/reinvest/apply.go`).

## Why use it if you have /doctor

**Main line:**

> "Claude Code can't turn off a single skill inside a plugin. skillreaper can mute it, and keep the one you use."

**Supporting line:**

> "When the skill list gets cut short, Claude picks the wrong skill. Muting the ones you never use helps it find the ones you do."

The main line rests on the test above: `skillOverrides` does not reach plugin
skills, and `/skill-doctor` says "Plugin skills can't be turned off
individually". The supporting line rests on two facts from 2026-11-18: the
ecc descriptions did not fit (63,032 chars on disk, ~2,276 tok in the last
listing), and `/doctor` itself warns that a truncated list makes Claude choose
skills worse. reap has not measured the better picks yet
([#55](https://github.com/thousandflowers/skillreaper/issues/55)): do not put a
number on it.

## Later, once reinvest is no longer experimental

> "/doctor cleans up Claude Code. skillreaper also measures Codex and OpenCode, and writes you a skill for the work none of yours covers."

Accurate today, but it leans on `reap reinvest`, which is experimental and
writes a skill only after you pick it. Keep it out of public copy until
reinvest ships as stable.

## Sources

- `/doctor`: run by hand on Claude Code 2.1.327, 2026-11-18; figures in
  `measurements/2026-11-18-doctor-vs-reap.md`.
- `/skill-doctor`: `claude -p "/skill-doctor"` on Claude Code 2.1.327,
  2026-11-18; [ClaudeLog FAQ](https://claudelog.com/faqs/what-is-skill-doctor-in-claude-code/);
  [Claude Code docs, skills](https://code.claude.com/docs/en/skills).
- `context-budget`: its SKILL.md in everything-claude-code 2.0.0-rc.1;
  [skills.sh listing](https://skills.sh/affaan-m/everything-claude-code/context-budget).
- skillreaper: `docs/measurements/2026-11-18-summary.md` (the raw text stays
  local), `docs/reference.md`, `docs/measurements/2026-08-23.txt`.
