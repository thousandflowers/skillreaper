<h1 align="center">
  Most of what your AI agent loads, it never uses.
</h1>
<p align="center">
  skillreaper finds the <b>unused skills, MCP servers and subagents</b> filling
  your <b>context window</b>, proves it from your own session transcripts, and
  removes them reversibly. 100% local: nothing is uploaded.
</p>

<p align="center">
  <a href="https://github.com/thousandflowers/skillreaper/actions/workflows/ci.yml"><img src="https://github.com/thousandflowers/skillreaper/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/thousandflowers/skillreaper/releases"><img src="https://img.shields.io/github/downloads/thousandflowers/skillreaper/total?cacheSeconds=6400&color=success" alt="Downloads"></a>
  <a href="https://www.npmjs.com/package/skillreaper"><img src="https://img.shields.io/npm/v/skillreaper?color=blue" alt="npm"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT"></a>
  <a href="https://github.com/avelino/awesome-go#artificial-intelligence"><img src="https://awesome.re/mentioned-badge.svg" alt="Mentioned in Awesome Go"></a>
  <a href="https://github.com/VoltAgent/awesome-agent-skills#community-skills"><img src="https://awesome.re/mentioned-badge.svg" alt="Mentioned in Awesome Agent Skills"></a>
</p>

<p align="center">
  <img src="docs/menu-demo.gif" alt="The skillreaper menu: choosing what to prune and mute, the number falling, then the receipt" width="900"><br>
  <sub>Recorded against an invented stack
  (<a href="docs/gif-helpers/menu-fixture.sh">menu-fixture.sh</a>), so the
  names and numbers are the fixture's, not a real machine's.</sub>
</p>

```bash
npx skillreaper
```

<!-- readme-mine-headline:start -->
On my own installation, measured 2026-08-23: **382 items loaded, 13 ever fired - 3% utilization.**
That's ~19,755 dead tokens re-sent in every single session, ~1087k a month of
pure token waste, paid for on every request before you type anything.
<!-- readme-mine-headline:end -->

<sub>Raw output in <a href="docs/measurements/">docs/measurements/</a>. Every
"on my own installation" figure on this page comes from that one run.</sub>

<br>

## What's new in 0.9: the menu

```bash
skillreaper
```

One screen instead of three commands. Every skill, MCP server and subagent is a
row, grouped by what reap suggests: prune, mute, not sure, lock. The number at
the top is what you re-send in every session, and it falls as you choose.

- **Nothing changes until you say so.** `shift+enter` shows a receipt with
  every change, the ones that cannot be undone first, and only `y` applies it.
- **Every choice is yours.** `space` takes reap's suggestion, `p` `m` `l` `d`
  choose prune, mute, lock or delete yourself, on a row, a group or a
  selection. Where reap is not sure, it fills in nothing.
- **Ask why before you act.** `enter` opens a row's card: its weight, its last
  use, and the reason for the verdict in one sentence.
- **Change your mind later.** A prune, a mute or a lock already on disk is
  taken back from the same screen with `u`.

`reap menu` opens the same screen. It runs on macOS and Linux; elsewhere, and
in a pipe, `skillreaper` prints the report. Every key →
[reference](https://github.com/thousandflowers/skillreaper/blob/main/docs/reference.md#menu-keys).

Upgrading from 0.8? Some defaults changed (questions now default to no,
`reap prune <name>` prunes only that item): see the
[CHANGELOG](CHANGELOG.md#upgrading-from-08).

<br>

## First 60 seconds

Measure, decide, act. Only the third command writes anything, and it prints its
own undo line.

```bash
reap                        # what is loaded, what fired, what the rest costs
reap why import-timesheet   # the whole case for one verdict
reap prune                  # quarantine what you confirm; undo: reap restore --all
```

`import-timesheet` stands for any name in your own report. With `npx` and
nothing installed, write `npx skillreaper` where these lines say `reap`.

`reap why` is how you argue with a verdict before acting on it:

<!-- readme-why:start -->
```
skill:import-timesheet

verdict      REAP(unused)
reason       zero uses in the evidence window
token weight ~185 tok  (description: 684 chars)
sessions     34 total in window
uses         0
last seen    never
installed    2026-07-01 (60 days ago)
             grace period expired (grace: 14 days)
keep-list    no
claude-md    not referenced
→ safe to prune. run: reap prune
```
<!-- readme-why:end -->

If a verdict looks wrong, `reap keep <name>` protects the item for good.

<details>
<summary><b>What the full report looks like</b></summary>

<!-- readme-numbers:start -->
```
S           K           I          L          L
######  #######   ###   ######  ####### ###### 
##   ## ##       ## ##  ##   ## ##      ##   ##
######  #####   ####### ######  #####   ###### 
##  ##  ##      ##   ## ##      ##      ##  ## 
##   ## ####### ##   ## ##      ####### ##   ##

a generated sample stack, not a real install - run reap for your own numbers

skillreaper · last 30d · 34 sessions
7/378 items fired · 1% utilization
371 never fired · 371 marked REAP · ~22720 dead tokens/session

TOKENS  CATEGORY  NAME                 VERDICT  REASON
185     skill     import-timesheet     REAP     unused
185     skill     render-playlist      REAP     unused
177     skill     review-sitemap       REAP     unused
163     skill     deploy-dataset       REAP     unused
159     skill     validate-manifest    REAP     unused
157     skill     parse-contract       REAP     unused
149     skill     extract-receipt      REAP     unused
145     skill     sync-changelog       REAP     unused
111     skill     summarise-timesheet  REAP     unused
110     skill     export-timesheet     REAP     unused
(361 more marked REAP not shown — use --json for all)

To prune: reap prune   (interactive, reversible via reap restore --all)

1 warning — run reap for details.

measured by skillreaper · github.com/thousandflowers/skillreaper

The dead-token figure is a floor: 11 unused items (MCP servers) carry weight that was never measured.
```
<!-- readme-numbers:end -->

<sub>Real <code>reap --agent</code> output, run against a generated sample stack
(<a href="docs/gif-helpers/hero-fixture.sh">hero-fixture.sh</a>), not anyone's
install. The <code>why</code> block above comes from the same run.</sub>

</details>

<br>

## Verdicts

Every row gets one verdict, and every verdict a reason you can read with
`reap why`.

| Verdict | Meaning |
|---|---|
| **`REAP`** | Zero uses with enough sessions to judge, or (`REAP(broken)`) invoked and only ever errored |
| **`MUTE`** | Used, but rarely and heavy: the description is stripped, the skill stays callable |
| **`KEEP`** | Used, tiny, protected by you, named in your CLAUDE.md, or loaded by a hook or an agent |
| **`REVIEW`** | Too new, too few sessions, or evidence reap could not read |

**When the evidence is incomplete, the answer is REVIEW, never REAP.** A
transcript reap cannot read, a platform with no history, a skill installed in
the last 14 days: all of them wait. Every reason →
[reference](https://github.com/thousandflowers/skillreaper/blob/main/docs/reference.md#verdicts-and-reasons).

<br>

## Safe by design

- **Read-only by default.** `reap`, `why`, `gap`, `by-project`, `route`, `apm`,
  `share` and `diff` change nothing in your stack.
- **Reversible.** `reap prune` moves files into a `reaped/` folder with a
  manifest (`reap restore --all` brings them back); `reap mute` keeps a backup
  of what it strips (`reap unmute`). Removing an MCP server keeps a copy of
  `~/.claude.json`.
- **Nothing is deleted unless you name it.** `reap delete <name>`, or `d` in the
  menu, is the one permanent removal: it says so in red and asks first.
- **Atomic and confined.** Every edit is temp file + rename, and every write
  stays in your home folder, in the files of the tools it reads.
- **Local.** No telemetry, no uploads, no network. The one exception is
  `reap reinvest`, experimental, which you start by hand and which says on its
  first line what it sends to Claude
  ([details](https://github.com/thousandflowers/skillreaper/blob/main/docs/reference.md#reinvest-experimental)).

Exactly which files each command reads and writes →
[reference](https://github.com/thousandflowers/skillreaper/blob/main/docs/reference.md#what-it-reads-what-it-writes).

<br>

## Install

**Try it, nothing installed:**

```bash
npx skillreaper
```

**Install permanently** (pick one). Homebrew and npm give you both names,
`reap` and `skillreaper`; `go install` gives you `reap`.

```bash
brew install thousandflowers/tap/skillreaper                       # macOS
npm install -g skillreaper                                         # any platform, checksum-verified prebuilt
go install github.com/thousandflowers/skillreaper/cmd/reap@latest  # Go 1.24+
```

**Inside Claude Code**, add `/skillreaper:reap` and `/skillreaper:gap`, so the
report renders in the conversation. The plugin drives the same binary, so
install that too:

```
/plugin marketplace add thousandflowers/skillreaper
/plugin install skillreaper@skillreaper
```

Static binaries for macOS, Linux and Windows (amd64 + arm64) are on the
[releases page](https://github.com/thousandflowers/skillreaper/releases).
Upgrading, uninstalling, and why brew and `npm -g` should not be mixed →
[INSTALL.md](INSTALL.md).

<br>

## Works with

| Platform | Support |
|---|---|
| **Claude Code** | Full |
| **Codex CLI** | Full for what was used; an item with no use there stays REVIEW |
| **OpenCode** | Full, with the `sqlite3` CLI on your PATH |
| **Hermes, Gemini CLI, Cursor, OpenClaw** | Inventory only: their items stay REVIEW |

<br>

## Why this exists

I was running out of context on every session. Over months I had collected
skills, MCP servers and agents, most of them experiments I had forgotten, and
every new session loaded all of them before I typed a word. Nothing told me
which ones were actually firing, from evidence. So I built it.

Context bloat costs twice:

- **Wrong-tool picks.** Buried in irrelevant options, the agent reaches for the
  wrong tool and wastes turns. That is work quality, not pennies.
- **Wasted tokens.** Dead instructions are re-sent every session and hurt the
  prompt-cache hit rate. On my stack:

<!-- readme-mine-costs:start -->
- 382 items loaded
- 369 never fired (96 %), of which 367 marked REAP
- 19 755 tok/session dead
- ~1 087 000 tok/month burned on irrelevant instructions
- ~$3.26/month, ~$39/year - the same waste priced instead of counted

<p align="center"><sub>The money line is one measurement of one stack, n=1, and the
weakest number here: <code>19 755 × 55 × $3.00 ÷ 1e6</code> - input tokens only, at
<code>claude-sonnet-4-6</code>'s $3.00/MTok default, with tokens estimated as
<code>ceil(chars / 3.7)</code> and the monthly session count extrapolated from a
30-day window. Change the model, the price, or how much you work and it moves;
the item and token counts do not. See <a href="https://github.com/thousandflowers/skillreaper/blob/main/docs/reference.md#limitations">Limitations</a>.</sub></p>

<p align="center"><em>Measured on my own setup - 55 sessions over 30 days, 2026-08-23. Run <code>reap</code> to see yours.</em></p>
<!-- readme-mine-costs:end -->

<!-- readme-mine-table:start -->
| Before skillreaper | After skillreaper |
|---|---|
| 382 items loaded every session | 15 kept · 13 actually fire |
| 19 755 tok/session dead | Full context budget for real work |
| ≈ 73 000 dead chars ≈ 29 pages every session (at 500 words/pg) | Zero |
| Lower cache hit rate = higher latency | Smaller prompt fits in cache |

<sub>My own installation, measured 2026-08-23.</sub>
<!-- readme-mine-table:end -->

> `reap` points at the waste. You decide what goes.

<br>

## More than pruning

| Command | What it answers |
|---|---|
| `reap gap` | What share of each category is ever used, and which MCP tools fire but return noise? |
| `reap by-project` | Which project actually fires each skill? A skill alive in one repo is not dead weight |
| `reap route` | For a library too big to prune flat: which skills stay exposed, which load on demand |
| `reap apm` | A proposed APM `apm.yml`, so a team reproduces one lean set |
| `reap snapshot` / `reap diff` | What changed since last time, and did a pruned item come back with an update? |
| `reap install-hook` | A weekly one-line nudge when the dead weight grows |
| `reap share` | One line about what you reclaimed, ready to paste |

All of them, every flag, and what the numbers cannot tell you →
**[docs/reference.md](https://github.com/thousandflowers/skillreaper/blob/main/docs/reference.md)**.

<br>

## Roadmap

- **The menu, next:** `reap reinvest` as its last step (what you removed becomes
  room for a skill that covers work none of yours does), and the menu on Windows.
- **Better verdicts:** `--since` / `--until`
  ([#53](https://github.com/thousandflowers/skillreaper/issues/53)), measuring
  wrong-tool picks ([#55](https://github.com/thousandflowers/skillreaper/issues/55)),
  and separate counters for the uses you made and the automatic ones.
- **More stack shapes:** act on a group of skills by domain
  ([#101](https://github.com/thousandflowers/skillreaper/issues/101)), move a
  skill between user and workspace scope
  ([#102](https://github.com/thousandflowers/skillreaper/issues/102)).
- **Teams:** shared policy with verdicts that stay on each machine
  ([#89](https://github.com/thousandflowers/skillreaper/issues/89)), and a
  hosted view of them ([#90](https://github.com/thousandflowers/skillreaper/issues/90)).

Not planned: a CI job running `reap` (a runner has no session transcripts, so it
would measure nothing; the periodic loop is `reap install-hook`).

<br>

## Where it is used

Listed in [awesome-go](https://github.com/avelino/awesome-go#artificial-intelligence)
and [awesome-agent-skills](https://github.com/VoltAgent/awesome-agent-skills#community-skills).
Four external contributors. The verdict logic has been ported, with
attribution, into [lean-agency](https://github.com/badithya-ms/lean-agency).

Ideas from the r/claudeskills community shaped 0.2:
[groundskeeper](https://github.com/zvoque/groundskeeper) (the weekly nudge),
[optimize](https://github.com/codeprakhar25/optimize) (the name-only middle
state, now MUTE, and CLAUDE.md protection), and the broken-vs-cold distinction.

💬 Curious what `reap` finds on other setups?
[Share your output →](https://github.com/thousandflowers/skillreaper/discussions)

<p align="center">
  <a href="https://github.com/thousandflowers/skillreaper/issues">Issues</a>
  ·
  <a href="https://github.com/thousandflowers/skillreaper/discussions">Discussions</a>
  ·
  <a href="https://github.com/thousandflowers/skillreaper/releases">Releases</a>
  ·
  <a href="docs/reference.md">Reference</a>
  ·
  <a href="LICENSE">MIT</a>
</p>
