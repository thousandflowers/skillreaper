package report

import (
	"fmt"
	"strings"
)

// Headline is the one place the report's opening figures are named.
//
// They were named in four: the boxed figures in the terminal report, the
// Markdown export, the agent block, and the README generator each wrote their
// own wording over the same two fields. That is how the same defect shipped in
// all four at once - every one of them printed DeadCount, which counts REAP
// verdicts, under the words "items never used", and the terminal report went
// further and appended ", of N loaded", so the page read "367 items never used,
// of 382 loaded" while the line under it read "13/382 items fired". A reader who
// subtracts finds 369, not 367, and concludes the tool cannot count.
//
// It can. The two numbers answer different questions: 369 items never fired,
// and of those, 367 are ones reap is willing to condemn. The other two it holds
// back - one on a platform that publishes no transcript, where absence of a use
// is not evidence of no use, and one referred to from CLAUDE.md. Refusing to
// condemn what it cannot see is the product's argument, so the figure that
// names it belongs on the front page rather than in a footnote.
//
// Everything above is derived here and only here, so the wording can be wrong
// in one place instead of four.
type Headline struct {
	Loaded     int
	Fired      int
	NeverFired int  // Loaded - Fired: the count "never fired" actually means
	Reaped     int  // DeadCount: the subset reap will condemn
	HeldBack   int  // never fired, not condemned
	KnowsFired bool // false when no gap was measured; then only Reaped is safe to state
	// The dead weight by what reap prune can do about it. Unremovable items sit
	// inside plugins, and are usually most of the total.
	RemovableTokens int
	PluginTokens    int
	Muted           int
	MuteLost        int // mutes a plugin update or an edit undid
	ByHandTokens    int // unused items outside plugins that reap cannot edit
	mutedIdle       int // the muted that never fired: the ones among NeverFired
	// removableUnmeasured counts what reap prune takes whose weight is unknown.
	removableUnmeasured int
}

// NewHeadline derives the opening figures from a finished report.
func NewHeadline(r *Report) Headline {
	h := Headline{Reaped: r.DeadCount, Muted: r.MutedCount, MuteLost: r.MuteLostCount}
	for _, row := range r.Rows {
		if row.Reason == ReasonMuted && row.Uses == 0 {
			h.mutedIdle++ // muted and never fired: the ones that are among the never-fired
		}
		switch {
		case row.Verdict != VerdictReap:
		case row.Removable:
			h.RemovableTokens += row.Tokens
			if row.WeightUnknown {
				h.removableUnmeasured++
			}
		case IsPluginSource(row.Source):
			h.PluginTokens += row.Tokens
		default:
			h.ByHandTokens += row.Tokens
		}
	}
	if r.Gap == nil || r.Gap.Loaded <= 0 {
		return h
	}
	h.Loaded, h.Fired = r.Gap.Loaded, r.Gap.Fired
	h.NeverFired = h.Loaded - h.Fired
	h.KnowsFired = true
	// Clamped, not trusted: the two counts come from different passes, and a
	// negative "held back" would be printed as a fact.
	if held := h.NeverFired - h.Reaped - h.mutedIdle; held > 0 {
		h.HeldBack = held
	}
	return h
}

// Figure returns the count and its unit for the stacked figures at the top of
// the report. With no gap measured there is no honest "never fired" to state,
// so the verdict count is named as what it is instead.
func (h Headline) Figure() (val, unit string) {
	if !h.KnowsFired {
		return HumanNum(h.Reaped), Plural(h.Reaped, "item") + " marked REAP"
	}
	return HumanNum(h.NeverFired), fmt.Sprintf("%s never fired, of %s loaded", Plural(h.NeverFired, "item"), HumanNum(h.Loaded))
}

// Verdict is the line under the figures: how many of the never-fired reap will
// condemn, and how many it holds back.
func (h Headline) Verdict() string {
	if !h.KnowsFired {
		return ""
	}
	s := fmt.Sprintf("%s of them marked REAP", HumanNum(h.Reaped))
	if h.HeldBack > 0 {
		s += fmt.Sprintf(", %d held back rather than condemned", h.HeldBack)
	}
	return s
}

// Split says how much of the dead weight reap prune can take. Empty when it can
// take all of it, because the total already says so.
func (h Headline) Split() string {
	if h.PluginTokens == 0 && h.ByHandTokens == 0 {
		return ""
	}
	parts := []string{fmt.Sprintf("~%s removable with reap prune", HumanNum(h.RemovableTokens))}
	if h.RemovableTokens == 0 && h.removableUnmeasured > 0 { // "~0" would be a number
		parts[0] = fmt.Sprintf("%d removable with reap prune, weight not measured", h.removableUnmeasured)
	}
	if h.PluginTokens > 0 {
		parts = append(parts, fmt.Sprintf("~%s inside plugins", HumanNum(h.PluginTokens)))
	}
	if h.ByHandTokens > 0 {
		parts = append(parts, fmt.Sprintf("~%s to remove by hand", HumanNum(h.ByHandTokens)))
	}
	return strings.Join(parts, ", ")
}

// MuteLostLine names the mutes an update undid, and the command that puts
// them back. reap never does that by itself.
func (h Headline) MuteLostLine() string {
	if h.MuteLost == 0 {
		return ""
	}
	return fmt.Sprintf("%d %s undone by a plugin update · reap mute --all re-applies %s", h.MuteLost, Plural(h.MuteLost, "mute"), Pronoun(h.MuteLost))
}

// MutedLine counts the muted skills, which the tables no longer show.
func (h Headline) MutedLine() string {
	if h.Muted == 0 {
		return ""
	}
	if h.KnowsFired && h.mutedIdle < h.Muted {
		// The three figures above close with the muted that never fired, not
		// with all of them.
		return fmt.Sprintf("%d muted, %d of them never fired · reap unmute to list", h.Muted, h.mutedIdle)
	}
	return fmt.Sprintf("%d muted · reap unmute to list", h.Muted)
}

// Line is the same two counts on one line, for the renderers with no room to
// stack them.
func (h Headline) Line() string {
	if !h.KnowsFired {
		return fmt.Sprintf("%d marked REAP", h.Reaped)
	}
	return fmt.Sprintf("%d never fired · %d marked REAP", h.NeverFired, h.Reaped)
}
