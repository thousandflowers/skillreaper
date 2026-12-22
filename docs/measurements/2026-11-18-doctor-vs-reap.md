# /doctor vs reap, item by item - 2026-11-18

Same machine, same day, same setup. Nothing was changed between the two runs:
the cleanup /doctor proposed was not applied.

- **/doctor**: Claude Code 2.1.327, run by hand in an interactive session. Its
  report is not saved here word for word; the figures below are the ones it
  printed.
- **reap**: 0.9.0, read-only. Counts in `2026-11-18-summary.md`. Every reap
  figure below is a line of the run's text output or a field of its JSON
  payload, both of which stay on the machine.

Two public plugins are named because the comparison turns on them: **ecc**
(everything-claude-code), the heaviest part of the stack, and **caveman**.
Everything else is described, not named.

Both looked at the same evidence: **641 sessions in the last 30 days**
(/doctor adds 178 subagent runs).

## Found by both, same verdict

| Item | /doctor | reap |
|---|---|---|
| 21 personal skills | 0 uses in 30 days, turn off | REAP(unused), 0 uses |
| 2 personal skills in daily use | keep, used | KEEP, 8 and 5 uses |
| 4 personal skills named in the user's `~/.claude/CLAUDE.md` | keep | KEEP(claude-md-ref) |
| 2 MCP servers, one in the user config and one in a project | 0 calls, turn off (cost ~0, deferred) | REAP(unused), 26 and 44 tok |
| 1 ecc subagent | 144 uses in 30 days | KEEP(used), 144 uses |
| 2 ecc MCP servers | 15 and 3 uses | KEEP(used), 15 and 3 uses |
| Always-loaded prose under `~/.claude/rules/ecc/` | ~5k tok est. for `common/`, flagged as heavy | listed as info, 24 prose files ~8,375 tok/session in total |

## Found only by reap

| Item | reap |
|---|---|
| 66 of the 68 ecc subagents | REAP(unused), ~4,082 tok/session. /doctor keeps ecc as a whole and does not look inside it |
| 255 of the 261 ecc skills reap sees | REAP(unused). /doctor flags their weight, not which ones are used |
| 4 more ecc MCP servers | REAP(unused), 295 + 96 + 52 + 16 tok/session |
| 1 MCP server of a browser plugin | REAP(unused), 14 tok. /doctor reaches the same end by removing the plugin |
| Skills in `~/.agents/skills` for Codex CLI and OpenClaw, and Hermes and OpenCode items (217 rows) | REVIEW(no-transcript): reap sees these agents and says it has no evidence for them |
| Transcript retention | warning: oldest transcript is 69 days old, `cleanupPeriodDays` is unset, so the 30-day default deletes evidence as fast as it builds up |
| MCP payload quality | the 2 ecc servers in use score 93% to 100%: nothing noisy |
| What actually reaches the prompt | ecc skill descriptions are 63,032 chars on disk, but only ~2,276 tok of them were in the last session's listing (Claude Code truncates it). reap counts what was sent; /doctor estimates from the files (~16k tok) |

## Found only by /doctor

| Item | /doctor |
|---|---|
| Install health | one native launcher, PATH ok, settings valid, no broken agents, all skill frontmatter valid, version current |
| Slow hooks | one plugin's `Stop` hook: median 12 s, max 29 s over 188 runs, blocks every turn end |
| Per-call hook cost | ecc hooks ~130 ms per tool call, ~20 min a day; one of them blocks the first Bash of each session |
| Duplicates | 7 personal copies of skills the caveman plugin ships |
| Skills with `disable-model-invocation` | 16 skills of a third-party set cost nothing in context |
| An installed design plugin | 1 use ever, remove. reap has no Claude Code row for it at all |
| Plugin-level verdicts | 3 plugins (two for design, one for the browser): remove the whole plugin |
| Stale content | `rules/ecc/common/performance.md` names Sonnet 4.6 and Haiku 4.5 |
| Session habits from /usage | long sessions (87%), use `/clear` when switching task |
| Applies the fix | writes `skillOverrides`, `enabledPlugins` and `disabledMcpServers`, after asking |

## Verdicts that differ

| Item | /doctor | reap | Who is right |
|---|---|---|---|
| 7 personal copies of caveman's skills | turn off, duplicates | KEEP(claude-md-ref) | /doctor. The caveman plugin's own CLAUDE.md named them: a session had run inside the plugin's install folder, and reap read that file as the user's. **Fixed in 0.10.0**: install folders are not projects. 4 of the 7 were already muted (3 to 6 tok each) |
| 1 more personal skill | turn off | KEEP(claude-md-ref) | /doctor, same cause, same fix |
| 2 personal skills, already muted | turn off | KEEP(tiny): 2 tok each | Both defensible. reap keeps them because they cost almost nothing |
| 16 skills with `disable-model-invocation` | cost nothing, leave | REAP(unused) | /doctor. They are not in the listing, so pruning them saves nothing. reap does not read that frontmatter flag |
| caveman and a workflow plugin | keep, "used every day" | 0 uses of their skills in 30 days; two other plugins' skills KEEP(hook-loaded) | Both. The plugins inject text through SessionStart hooks, which is use, but none of their skills was invoked. reap counts invocations, /doctor counts the plugin as active |
| Plugin ecc as a whole | keep, it is the heaviest part | inside it: 1 of 261 skills, 2 of 68 agents, 2 of 6 MCP servers used | Not a contradiction: /doctor judges the plugin, reap judges each item. The gap is the problem below |

## Can reap turn off single skills inside a plugin?

Not fully, and neither can Claude Code. What reap can do:

- **`reap mute <plugin>:<skill>`** strips the description of one skill inside a
  plugin and keeps the skill callable by name. That removes almost all of its
  listing cost. The muted skills on this machine list at 3 to 6 tok each.
- **`o` in the menu** turns the whole plugin off through `claude plugin disable`.
- **`reap prune`** does not move plugin skills: the report says ~7,044 of the
  dead tokens are "inside plugins", out of reach for prune.

`skillOverrides` is not a way around it. Tested on Claude Code 2.1.327 with a
throwaway settings file (`claude -p --settings <file> "/skill-doctor"`, the
real settings untouched):

- a personal skill set to `"off"`: its listing cost went from ~250 to `-`, so
  it left the listing.
- an ecc skill set to `"off"`, by its `ecc:` name and by its bare name: it
  stayed at ~80.

So inside a plugin, mute is the only per-skill lever. Its limit was that a
plugin update puts the files back, description included, and the mute was
lost without a word (checked by simulating an update from one version folder
to the next). **Since 0.10.0** reap matches the new file to the old mute,
proposes it again as MUTE(mute-lost), and lists it under "re-mute after plugin
update" in `reap mute --all`. It never re-mutes by itself.
