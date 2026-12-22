package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/thousandflowers/skillreaper/internal/banner"
	"github.com/thousandflowers/skillreaper/internal/hook"
	"github.com/thousandflowers/skillreaper/internal/prune"
	"github.com/thousandflowers/skillreaper/internal/report"
	"github.com/thousandflowers/skillreaper/internal/scan"
)

func cmdReport(opts options, stdout, stderr io.Writer) int {
	r, err := gather(opts)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	switch {
	case opts.asJSON:
		if err := report.RenderJSON(stdout, r); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
	case opts.asMarkdown:
		report.RenderMarkdown(stdout, r)
	case opts.asAgent:
		// Its own case, like --json and --md: living outside the default branch
		// is what keeps RenderFooter and the star-CTA away from this format
		// without a hand-written gate. RenderAgent writes its own signature.
		report.RenderAgent(stdout, r, opts.top)
	case opts.quiet:
		// audit silently — used to warm caches without printing
	default:
		// The wordmark leads the report, which is what --no-banner has always
		// described ("shown above the default report and the usage text") and
		// what the README shows. Until now it only ever appeared on --help.
		// banner.Print applies its own gate: nothing for --json/--md/--agent,
		// nothing when the output is not a terminal, nothing when NO_COLOR is
		// set, so piped and machine-read output is unaffected.
		banner.Print(stderr, stdout, bannerOptions(opts))
		col := colorEnabled(opts, stdout)
		report.RenderText(stdout, r, col)
		tryShowStarCta(opts, stdout, r, col)
		reinvestDir := "" // reinvest works on Claude Code's folder: another tool's is not it
		if opts.hasClaudeCode {
			reinvestDir = opts.claudeDir
		}
		report.RenderReinvestHint(stdout, report.ReinvestPath(reinvestDir), col)
		// Permanent signature, deliberately outside every nudge gate above.
		// Living in this branch is what excludes it from --json/--md/--quiet.
		report.RenderFooter(stdout, col)
	}
	// Nothing inventoried while warnings were raised is a failed scan, and it
	// renders identically to a genuinely clean stack: the same banner, the same
	// "0 items never fired", the same exit 0. The warnings say otherwise, but the
	// banner is the loudest thing on the page and a wrapping script sees only
	// the status. Name it and exit non-zero so the two can be told apart.
	// Only a warning that means "I could not read this" turns an empty
	// inventory into a failure. An empty directory raises advisory warnings
	// about missing evidence, reads perfectly, and is what a first run looks
	// like: exiting 1 there would make the very first command look broken.
	if scanFailed(r, stderr) {
		return 1
	}
	return 0
}

// scanFailed says so when nothing was inventoried and something could not be
// read, which is a failed scan and not a clean stack. An empty folder raises
// only advisory warnings, reads perfectly, and is what a first run looks like.
func scanFailed(r *report.Report, stderr io.Writer) bool {
	failed := 0
	for _, w := range r.Warnings {
		if !w.Advisory {
			failed++
		}
	}
	if len(r.Rows) > 0 || failed == 0 {
		return false
	}
	fmt.Fprintf(stderr, "error: nothing could be inventoried, with %d read %s. A failed scan, not a clean stack.\n",
		failed, report.Plural(failed, "warning"))
	return true
}

func cmdGap(opts options, stdout, stderr io.Writer) int {
	r, err := gather(opts)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if scanFailed(r, stderr) {
		return 1
	}
	switch {
	case opts.asJSON:
		if err := report.RenderGapJSON(stdout, r); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
	case opts.asMarkdown:
		report.RenderGapMarkdown(stdout, r)
	case opts.asAgent:
		report.RenderGapAgent(stdout, r)
	default:
		report.RenderGap(stdout, r, colorEnabled(opts, stdout))
	}
	return 0
}

func cmdByProject(opts options, stdout, stderr io.Writer) int {
	r, err := gather(opts)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if scanFailed(r, stderr) {
		return 1
	}
	if opts.asJSON {
		if err := report.RenderByProjectJSON(stdout, r); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		return 0
	}
	report.RenderByProject(stdout, r, colorEnabled(opts, stdout))
	return 0
}

func cmdRoute(opts options, stdout, stderr io.Writer) int {
	r, err := gather(opts)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if scanFailed(r, stderr) {
		return 1
	}
	plan := report.BuildRoutePlan(r, opts.routeThreshold)
	if opts.routeMinSkills > 0 && plan.TotalSkills < opts.routeMinSkills {
		// Flag the skip on the plan so every output format renders it (parity).
		plan.Skipped = true
		plan.MinSkills = opts.routeMinSkills
	}
	switch {
	case opts.asJSON:
		if err := report.RenderRoutePlanJSON(stdout, plan); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
	case opts.asMarkdown:
		report.RenderRoutePlanMarkdown(stdout, plan)
	default:
		report.RenderRoutePlan(stdout, plan, colorEnabled(opts, stdout))
	}
	return 0
}

func cmdApm(opts options, stdout, stderr io.Writer) int {
	r, err := gather(opts)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if scanFailed(r, stderr) {
		return 1
	}
	cwd, _ := os.Getwd()
	declared, lock, err := report.LoadAPMContext(opts.apmDiff, cwd)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	m := report.BuildAPM(r, cwd, lock, declared, opts.apmDiff)
	switch {
	case opts.asJSON:
		if err := report.RenderAPMJSON(stdout, m); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
	case opts.asMarkdown:
		report.RenderAPMMarkdown(stdout, m)
	default:
		report.RenderAPMYAML(stdout, m)
	}
	return 0
}

func cmdManifest(opts options, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" { // an empty name is no item: it matched the first one
		fmt.Fprintln(stderr, "usage: reap manifest <name>")
		return 2
	}
	r, err := gather(opts)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	m, ok := report.BuildManifest(r, args[0], opts.claudeDir, opts.claudeVersion)
	if !ok {
		fmt.Fprintf(stderr, "no skill found: %s\n", args[0])
		return 1
	}
	if opts.asJSON {
		if err := report.RenderManifestJSON(stdout, m); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		return 0
	}
	report.RenderManifestMarkdown(stdout, m)
	return 0
}

func cmdWhy(opts options, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: reap why <name>")
		return 2
	}
	r, err := gather(opts)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	matches := report.MatchItems(r, args[0])
	if len(matches) == 0 {
		fmt.Fprintf(stderr, "no item found: %s\n", args[0])
		warningNote(stderr, r)
		return 1
	}
	if !sameItemOnPlatforms(matches) {
		fmt.Fprintf(stderr, "ambiguous: %q matches multiple items:\n", args[0])
		for _, m := range matches {
			fmt.Fprintf(stderr, "  %s\n", report.CanonicalName(m))
		}
		fmt.Fprintln(stderr, "qualify with a category, e.g. skill:<name>")
		return 1
	}

	claudeLines := r.MemoryLines // the lines the verdicts were made on, projects' files included
	explain := func(row report.Row) report.Explanation {
		muted, _ := mutedSet(opts.claudeDir, []scan.Item{row.Item})
		// A name in CLAUDE.md protects a skill and nothing else.
		isSkill := row.Category == scan.CatSkill
		named := isSkill && report.NamedInClaudeMD(claudeLines, row.Item)
		return report.BuildExplanation(row, r.SessionsOf(row.Platform), report.ExplainInput{
			MinSessions:   opts.minSessions,
			GraceDays:     opts.graceDays,
			MuteThreshold: opts.muteThreshold,
			WindowDays:    opts.days,
			Muted:         muted[row.Path],
			ClaudeMDRef:   named,
			ClaudeMDPlain: isSkill && !named && report.MentionedInClaudeMD(claudeLines, row.Item),
			PastWindow:    !opts.to.IsZero(),
			Now:           windowEnd(opts),
		})
	}
	// One name on several platforms is several items with one answer each, and
	// there is no finer name to ask for: show them all.
	if opts.asJSON {
		var err error
		if len(matches) == 1 {
			err = report.RenderWhyJSON(stdout, explain(matches[0]))
		} else {
			all := make([]report.Explanation, len(matches))
			for i, m := range matches {
				all[i] = explain(m)
			}
			err = report.WriteJSON(stdout, all)
		}
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		return 0
	}
	for _, m := range matches {
		if len(matches) > 1 {
			fmt.Fprintf(stdout, "%s: %s\n", m.Platform, shown(m.Path))
		}
		report.RenderWhy(stdout, explain(m), colorEnabled(opts, stdout))
	}
	return 0
}

func cmdShare(opts options, stdout, stderr io.Writer) int {
	r, err := gather(opts)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if scanFailed(r, stderr) {
		return 1
	}
	could := report.ShareCould(r)
	cut := 0
	if entries, err := prune.LoadManifest(opts.claudeDir); err == nil {
		for _, e := range entries {
			if !e.Restored && !prune.NeverMoved(e) { // put back by hand saves nothing
				cut += e.Tokens
			}
		}
	}
	switch {
	case opts.asJSON:
		if err := report.RenderShareJSON(stdout, cut, could); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
	case opts.asMarkdown:
		report.RenderShareMarkdown(stdout, cut, could)
	default:
		report.RenderShareText(stdout, cut, could)
	}
	return 0
}

// tryShowShareHint prints the share-command hint when conditions are met:
// not disabled, not json/md, TTY+color, and throttled to 30 days.
// It shares throttle state between prune and mute via NudgeState.
func tryShowShareHint(opts options, stdout io.Writer, color bool) {
	if isNudgeDisabled(opts) {
		return
	}
	if opts.asJSON || opts.asMarkdown {
		return
	}
	if !color {
		return
	}
	st, err := hook.LoadNudgeState(opts.claudeDir)
	if err != nil {
		return
	}
	now := time.Now()
	if !hook.ShouldShowShareHint(now, st) {
		return
	}
	report.RenderShareHint(stdout, true)
	st.LastShareHintAt = now
	st.ShareHintCount++
	_ = hook.SaveNudgeState(opts.claudeDir, st)
}

// isNudgeDisabled checks whether the user has opted out of the star-CTA
// via the --no-nudge flag or the SKILLREAPER_NO_NUDGE env var.
func isNudgeDisabled(opts options) bool {
	if opts.noNudge {
		return true
	}
	return os.Getenv("SKILLREAPER_NO_NUDGE") != ""
}

// moved, when given, is what a prune just moved: the line then says "saved".
func tryShowStarCta(opts options, stdout io.Writer, r *report.Report, color bool, moved ...int) {
	if isNudgeDisabled(opts) {
		return
	}
	// Every format that must stay clean is named here rather than relied on for
	// living outside the default branch of a switch. cmdPrune calls this too, and
	// a gate that is really just a position in one switch statement is one
	// refactor away from leaking a CTA into --quiet or into pasted --agent bytes.
	if opts.asJSON || opts.asMarkdown || opts.asAgent || opts.quiet {
		return
	}
	if !color {
		return
	}
	if r.DeadTokensPerSession < report.MinStarCtaTokens {
		return
	}
	st, err := hook.LoadNudgeState(opts.claudeDir)
	if err != nil {
		return
	}
	now := time.Now()
	if !hook.ShouldShowStarCta(now, st) {
		return
	}
	if len(moved) > 0 {
		report.RenderStarCta(stdout, moved[0], true, true)
	} else {
		report.RenderStarCta(stdout, r.DeadTokensPerSession, false, true)
	}
	st.LastStarCtaAt = now
	st.StarCtaCount++
	_ = hook.SaveNudgeState(opts.claudeDir, st)
}
