package report

import "time"

// Verdict labels for inventory rows. Severity descends:
// REAP > MUTE > REVIEW > KEEP > INFO.
const (
	VerdictKeep   = "KEEP"
	VerdictMute   = "MUTE" // keep installed, but strip the injected description
	VerdictReap   = "REAP"
	VerdictReview = "REVIEW"
	VerdictInfo   = "-" // report-only categories (hooks, prose)
)

// Reason strings appended after verdict when meaningful.
const (
	ReasonUsed      = "used"
	ReasonUserKeep  = "keep"
	ReasonTiny      = "tiny"
	ReasonGrace     = "grace"
	ReasonNeedsData = "needs-data"
	ReasonUnused    = "unused"
	// ReasonRare marks an item with no firing inside the window but a firing
	// on record from before it. Not the same as unused, and the difference is
	// invisible without a durable record — see below.
	ReasonRare = "rare"
	// ReasonNoEvidence marks an item whose platform keeps transcripts we
	// cannot parse yet (e.g. OpenCode's SQLite store): there is no usage
	// signal, so it is held at REVIEW rather than REAP.
	ReasonNoEvidence = "no-transcript"
	// ReasonHeavyRare marks a MUTE: the skill is used, but its injected
	// description is heavy and it fires in too few sessions to justify the
	// per-session token cost.
	ReasonHeavyRare = "heavy-rare"
	// ReasonBroken marks a REAP for a skill that was invoked but only ever
	// errored in the window — concrete evidence it is dead weight.
	ReasonBroken = "broken"
	// ReasonClaudeMDRef holds an item at KEEP because its name is referenced
	// in a CLAUDE.md file, so the user clearly relies on it.
	ReasonClaudeMDRef = "claude-md-ref"
	// ReasonMuted sets apart a skill the user muted: reap has no evidence on it.
	ReasonMuted = "muted"
	// ReasonMuteLost marks a MUTE the user chose once, which a plugin update or
	// an edit undid. It is proposed again, grace or not; never applied alone.
	ReasonMuteLost = "mute-lost"
	// ReasonHookLoaded holds a skill at KEEP because its plugin's SessionStart
	// hook injects it: it is in use with no invocation on record.
	ReasonHookLoaded = "hook-loaded"
	// ReasonAgentLoaded holds a skill at KEEP because an agent names it under
	// `skills:`: it is loaded into that agent whenever the agent starts.
	ReasonAgentLoaded = "agent-loaded"
	// ReasonMainAgent holds an agent at KEEP because settings.json runs the
	// session itself as it.
	ReasonMainAgent = "main-agent"
	// ReasonSkillAgent holds an agent at KEEP because a skill names it under
	// `agent:` and runs in it.
	ReasonSkillAgent = "skill-agent"
	// ReasonUsedElsewhere holds a skill at REVIEW because another tool that
	// loads the same folder used it.
	ReasonUsedElsewhere = "used-elsewhere"
)

// VerdictOpts configures the smart verdict logic.
type VerdictOpts struct {
	MinSessions int
	GraceDays   int
	MinTokens   int
	WindowDays  int
	Cutoff      time.Time

	// ErrorCount is how many times this item was invoked but errored in the
	// window. With uses == 0 it yields REAP(broken) instead of REAP(unused).
	ErrorCount int
	// Mutable marks an item whose description can be stripped (skills only).
	Mutable bool
	// MuteThreshold is the per-session firing rate below which a heavy,
	// still-used item becomes a MUTE candidate (0 disables MUTE).
	MuteThreshold float64
	// MuteMinTokens is the minimum injected token weight for a MUTE candidate.
	MuteMinTokens int

	// HistoricalUses is how often this item fired across every session ever
	// recorded, including those whose transcripts have since been deleted.
	//
	// Without it, an item with a cadence longer than the retention period is
	// indistinguishable from one installed and forgotten: the transcript that
	// would prove otherwise no longer exists by the time the next run looks.
	// Zero means either genuinely never used or nothing recorded yet, and both
	// leave the existing behaviour untouched.
	HistoricalUses int
	// HistoricalLast is when it last fired, from the same record. Reported to
	// the reader; it does not affect the verdict.
	HistoricalLast time.Time
}

// Verdict decides whether an item is safe to reap. Returns (verdict, reason).
//
// Logic (in order):
//  1. Used → KEEP(used), or MUTE(heavy-rare) when heavy and rarely fired
//  3. Tiny weight → KEEP(tiny)
//  4. Installed within grace period → REVIEW(grace)
//  5. No sessions → REVIEW(needs-data)
//  6. Proportional minSessions if installed mid-window
//  7. Not enough sessions → REVIEW(needs-data)
//  8. Fired before the window, per the durable record → REVIEW(rare)
//  9. Invoked, and only ever errored, more than once → REAP(broken)
//  10. Unused with enough evidence → REAP(unused)
//
// minErrorsForBroken is how many real failures it takes to call an item broken.
const minErrorsForBroken = 2

func Verdict(uses, sessions, tokens int, installedAt time.Time, opts VerdictOpts) (string, string) {
	// 1. Used — keep items that have been invoked, unless the item is heavy
	//    and fires in too few sessions to justify the per-session weight.
	if uses > 0 {
		if opts.Mutable && opts.MuteThreshold > 0 && opts.MuteMinTokens > 0 &&
			tokens >= opts.MuteMinTokens && sessions > 0 &&
			float64(uses) < opts.MuteThreshold*float64(sessions) {
			return VerdictMute, ReasonHeavyRare
		}
		return VerdictKeep, ReasonUsed
	}

	// 3. Tiny weight — negligible cost, not worth pruning
	//    Only applies when we actually measured the weight (tokens > 0).
	//    Items with 0 tokens have unknown weight (e.g. MCP servers).
	if tokens > 0 && tokens < opts.MinTokens {
		return VerdictKeep, ReasonTiny
	}

	// 4. Grace period — installed too recently to make a judgment.
	//    The last opts.GraceDays of the window are the grace zone.
	windowEnd := opts.Cutoff.AddDate(0, 0, opts.WindowDays)
	graceCutoff := windowEnd.AddDate(0, 0, -opts.GraceDays)
	if !installedAt.IsZero() && installedAt.After(graceCutoff) {
		return VerdictReview, ReasonGrace
	}

	// 5. No sessions at all → no evidence
	if sessions == 0 {
		return VerdictReview, ReasonNeedsData
	}

	// 6. Proportional threshold
	//    If item was installed mid-window, scale minSessions down
	//    proportionally so newer items aren't unfairly REAP'd.
	// 7. Not enough sessions for this item's age
	if sessions < minSessionsFor(installedAt, opts.Cutoff, opts.MinSessions, opts.WindowDays) {
		return VerdictReview, ReasonNeedsData
	}

	// 8. Rare, not dead. The window says nothing fired; the durable record
	//    says something did, before the retention sweep removed the proof.
	//    An item used every six weeks looks identical to an abandoned one
	//    through a thirty-day window, and pruning it is the mistake that
	//    costs a user's trust permanently — they lose something they needed
	//    and do not come back.
	//
	//    This can only move an item out of REAP, never into it, which is why
	//    it is safe to apply the moment any record exists.
	if opts.HistoricalUses > 0 {
		return VerdictReview, ReasonRare
	}

	// 9. Broken — invoked and only ever failed, more than once. One failure can
	//    be a bad day. It comes after the gates above because a new item, thin
	//    evidence or a history of real use each outrank it.
	if opts.ErrorCount >= minErrorsForBroken {
		return VerdictReap, ReasonBroken
	}

	// 10. Unused with sufficient evidence → safe to reap
	return VerdictReap, ReasonUnused
}

// minSessionsFor is the session count a verdict asks of an item: the minimum,
// scaled down for one installed inside the window. The verdict and the hint of
// `reap why` both read it, so the hint counts against what the verdict uses.
func minSessionsFor(installedAt, windowStart time.Time, minSessions, windowDays int) int {
	if installedAt.IsZero() {
		return minSessions
	}
	// The part of the window the item was there for. It was the part before
	// the install that scaled the bar: an item 29 days old needed one session
	// and one 31 days old ten.
	before := installedAt.Sub(windowStart).Hours() / 24
	if before <= 0 || before >= float64(windowDays) {
		return minSessions
	}
	existed := float64(windowDays) - before
	scaled := max(1, int(float64(minSessions)*existed/float64(windowDays)))
	return min(scaled, minSessions)
}
