package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/thousandflowers/skillreaper/internal/hook"
	"github.com/thousandflowers/skillreaper/internal/report"
)

func cmdInstallHook(opts options, stdout, stderr io.Writer) int {
	if !requireClaudeDir(opts, stderr) {
		return 1
	}
	if !opts.hasClaudeCode {
		fmt.Fprintln(stderr, "error: the nudge hook is a Claude Code feature, and no Claude Code directory was found")
		return 1
	}
	settings := filepath.Join(opts.claudeDir, "settings.json")
	exe, err := hookExecutable(stderr)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	out, change, err := hook.Installed(settings, hook.Command(exe), opts.dryRun)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if change == hook.Unchanged {
		fmt.Fprintf(stdout, "the SessionStart nudge hook in %s already runs this reap: nothing changed\n", settings)
		return 0
	}
	if opts.dryRun {
		fmt.Fprintf(stdout, "dry-run — would write %s:\n%s\n", settings, out)
		return 0
	}
	if change == hook.Updated {
		fmt.Fprintf(stdout, "pointed the SessionStart nudge hook in %s at this reap (it named another one)\n", settings)
	} else {
		fmt.Fprintf(stdout, "installed SessionStart nudge hook in %s\n", settings)
	}
	fmt.Fprintf(stdout, "Undo: reap uninstall-hook%s\n", sameFolder(opts))
	return 0
}

// hookExecutable is the path a hook should call for this install.
func hookExecutable(stderr io.Writer) (string, error) {
	if w := os.Getenv(wrapperEnv); w != "" {
		if strings.Contains(filepath.ToSlash(w), "/_npx/") {
			fmt.Fprintf(stderr, "warning: this is running from npx's cache, which can be cleared at any time, and the hook would then stop working. A permanent install avoids that: npm i -g skillreaper\n")
		}
		return w, nil
	}
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return "reap", nil
	}
	return exe, nil
}

func cmdUninstallHook(opts options, stdout, stderr io.Writer) int {
	if !requireClaudeDir(opts, stderr) {
		return 1
	}
	settings := filepath.Join(opts.claudeDir, "settings.json")
	removed, err := hook.Uninstalled(settings)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if !removed {
		fmt.Fprintf(stdout, "no skillreaper nudge hook in %s: nothing to remove\n", settings)
		return 0
	}
	fmt.Fprintf(stdout, "removed skillreaper nudge hook from %s\n", settings)
	return 0
}

// nudgeText says what the nudge counts: unused items to prune, items to mute,
// or both, whichever is there, and the mutes a plugin update undid among them.
func nudgeText(dead, mute, lost int, was hook.NudgeState) string {
	// The first time there is no last check to be more than; later, only what
	// rose is named: a count that stood still is not "more".
	first := was.LastNudgeAt.IsZero()
	var parts []string
	if dead > 0 && (first || dead > was.LastReapCount) {
		parts = append(parts, fmt.Sprintf("%d unused %s to prune", dead, report.Plural(dead, "item")))
	}
	if mute > 0 && (first || mute > was.LastMuteCount) {
		parts = append(parts, fmt.Sprintf("%d %s to mute", mute, report.Plural(mute, "item")))
	}
	than := ", more than at the last check"
	if first {
		than = ""
	}
	msg := "skillreaper: " + strings.Join(parts, " and ") + than + "."
	if lost > 0 {
		msg += fmt.Sprintf(" %d %s undone by a plugin update: `reap mute --all` re-applies %s.", lost, report.Plural(lost, "mute"), report.Pronoun(lost))
	}
	return msg + " Run `reap` to review."
}

// cmdNudge is the SessionStart hook entry point: a passive, at-most-weekly
// reminder. It never fails loudly — a broken audit must not break a session.
func cmdNudge(opts options, stdout, stderr io.Writer) int {
	r, err := gather(opts)
	if err != nil {
		return 0
	}
	st, err := hook.LoadNudgeState(opts.claudeDir)
	if err != nil {
		return 0
	}
	now := time.Now()
	toPrune := prunable(r.Rows)         // not DeadCount: an unused item inside a plugin is not reap's to prune
	toMute, _ := report.Mutable(r.Rows) // as with prune: what reap mute would take
	if !hook.ShouldNudge(now, toPrune, toMute, st) {
		if lower, changed := hook.Lowered(st, toPrune, toMute); changed {
			_ = hook.SaveNudgeState(opts.claudeDir, lower)
		}
		return 0
	}
	was := st
	st.LastNudgeAt = now
	st.LastReapCount = toPrune
	st.LastMuteCount = toMute
	if err := hook.SaveNudgeState(opts.claudeDir, st); err != nil {
		// It is weekly because it writes down when it spoke. Where that cannot
		// be written it would speak at the start of every session: quiet instead.
		return 0
	}
	lost := 0
	for _, row := range r.Rows {
		if row.MuteLost && row.Verdict == report.VerdictMute && report.MuteEligible(row) {
			lost++
		}
	}
	fmt.Fprintln(stderr, nudgeText(toPrune, toMute, lost, was))
	return 0
}
