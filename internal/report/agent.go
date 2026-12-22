package report

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// AgentMaxRows is the default cap on the dead-item table in the agent format.
// The point of this format is to spend as little of an agent's context as
// possible, so a full inventory would defeat it — anyone who needs every row
// uses --json. Overridable per invocation via RenderAgent's top argument.
const AgentMaxRows = 10

// agentSignature closes every agent report. Unlike RenderFooter this is not
// reached through a branch of cmdReport: it is written unconditionally here,
// with no colour, no cooldown and no NudgeState, because the whole purpose of
// this format is a SKILL.md with zero rendering rules. If the signature were
// the skill's job, one formatting instruction would survive in the prompt —
// and that is the crack a prose spec grows back through.
const agentSignature = "measured by skillreaper · github.com/thousandflowers/skillreaper"

// pctOf renders a percentage for a ratio that may legitimately have no
// denominator. A zero denominator is not an error: MCP items carry their weight
// in tool schemas rather than in an injected description, so their token counts
// are genuinely 0 and must not be reported as 0%.
// PctOf is part/whole as a whole percent, "<1%" for a sliver, "n/a" for none.
func PctOf(part, whole int) string {
	if whole == 0 {
		return "n/a"
	}
	p := part * 100 / whole
	if p == 0 && part > 0 {
		return "<1%"
	}
	return fmt.Sprintf("%d%%", p)
}

// pctSeen is PctOf for a ratio of what fired: with no session in the window
// nothing was read, so there is no measurement to give, and "0%" would read as
// "none of it is used".
func pctSeen(part, whole, sessions int) string {
	if sessions == 0 {
		return "n/a"
	}
	return PctOf(part, whole)
}

// RenderAgent writes the report as compact plain text meant to be pasted
// verbatim by an agent: no ANSI, no bars, no box drawing, no terminal-width
// padding. Deterministic for a given Report — the same input always yields the
// same bytes, which is what makes it testable in a way a prose render spec
// never was. GeneratedAt is deliberately omitted for the same reason.
//
// top caps the dead-item table. Column widths are computed from the rows
// actually printed, so a smaller top yields a narrower table rather than one
// still sized for rows the reader cannot see — which is what made hand-trimming
// the block detectable. top <= 0 falls back to AgentMaxRows; rejecting it is the
// caller's job, since "show everything" is --json, not a small number.
func RenderAgent(w io.Writer, r *Report, top int) {
	if top <= 0 {
		top = AgentMaxRows
	}
	window := fmt.Sprintf("last %dd", r.WindowDays)
	if r.Since != nil {
		window = r.windowSpan()
	}
	fmt.Fprintf(w, "skillreaper · %s · %s\n", window, nOf(r.Sessions, "session"))

	if r.Gap != nil && r.Gap.Loaded > 0 {
		fmt.Fprintf(w, "%d/%d items fired · %s utilization\n",
			r.Gap.Fired, r.Gap.Loaded, pctSeen(r.Gap.Fired, r.Gap.Loaded, r.Sessions))
	} else {
		fmt.Fprintln(w, "no items loaded")
	}
	defer func() { // last, so that the figure never travels without it
		if r.DeadUnknownWeight > 0 {
			fmt.Fprintf(w, "\nThe dead-token figure is a floor: %s (MCP servers) %s weight that was never measured.\n",
				nOf(r.DeadUnknownWeight, "unused item"), map[bool]string{true: "carries", false: "carry"}[r.DeadUnknownWeight == 1])
		}
	}()

	// No money line here, unlike every other renderer. A dollar figure is a
	// token count multiplied by a price we do not control and that moves when a
	// provider updates its list; a format whose whole contract is "paste this
	// verbatim" must not carry the one number that ages badly. The item count
	// and the token count are measured facts and survive a price change.
	fmt.Fprintf(w, "%s · ~%d dead tokens/session\n",
		NewHeadline(r).Line(), r.DeadTokensPerSession)
	if note := averageNote(r); note != "" {
		fmt.Fprintln(w, sentence(note)) // or the rows below do not add up to it
	}

	dead := deadRows(r)
	if len(dead) == 0 {
		// "unused" was the same conflation as the headline: what is empty here
		// is the list of items reap will condemn, and items that never fired
		// can still be held back from it.
		fmt.Fprintln(w, "\nNothing to prune in this window.")
	} else {
		shown := dead
		if len(shown) > top {
			shown = shown[:top]
		}
		fmt.Fprintln(w)
		tw := newTable(w)
		tw.row("TOKENS", "CATEGORY", "NAME", "VERDICT", "REASON")
		for _, row := range shown {
			// Names are never truncated: a clipped identifier is not something
			// the reader can act on, and the column is sized to the content.
			tok := fmt.Sprintf("%d", row.Tokens)
			if row.WeightUnknown {
				tok = "?"
			}
			tw.row(tok, string(row.Category), agentName(row.Name), row.Verdict, row.Reason)
		}
		tw.flush()
		if len(dead) > top {
			fmt.Fprintf(w, "(%d more marked REAP not shown — use --json for all)\n", len(dead)-top)
		}
		if prunable := removableDead(dead); prunable > 0 {
			fmt.Fprintln(w, "\nTo prune: reap prune   (interactive, reversible via reap restore --all)")
		} else {
			// Nothing here is reap prune's to take: it would answer "Nothing to reap".
			fmt.Fprintf(w, "\nA bare reap prune takes none of these (inside a plugin, or reached through a link): reap why <name> says what can be done.\n")
		}
	}

	// held back only when some were: a warning alone may be an advisory
	held := 0
	for _, row := range r.Rows {
		if row.Reason == ReasonNoEvidence {
			held++
		}
	}
	if held > 0 {
		its := "its usage"
		if held > 1 {
			its = "their usage"
		}
		fmt.Fprintf(w, "\n%d %s held back from a REAP or MUTE verdict: %s could not be read.\n", held, Plural(held, "item"), its)
	}
	if len(r.Warnings) > 0 {
		fmt.Fprintf(w, "\n%d %s — run reap for details.\n", len(r.Warnings), Plural(len(r.Warnings), "warning"))
	}

	fmt.Fprintf(w, "\n%s\n", agentSignature)
}

// agentName quotes a name that could pass for more than one table cell, so a name
// can only ever read as a name when this output is pasted to an agent.
func agentName(name string) string {
	if strings.ContainsAny(name, " \t|`") {
		return strconv.Quote(name)
	}
	return name
}

// mdCell makes text safe inside a Markdown table cell or code span.
func mdCell(s string) string {
	return strings.NewReplacer("|", `\|`, "`", "'").Replace(s)
}

// mdText is mdCell for text outside a code span, where a name could read as a
// tag or as a link.
func mdText(s string) string {
	// The backslash first and in the same pass: one left alone would un-escape
	// the "|" written after it.
	return strings.NewReplacer(`\`, `\\`, "|", `\|`, "`", "'", "<", "&lt;", "[", `\[`).Replace(s)
}

// deadRows returns the REAP rows heaviest first. Ties break on name so the
// order never depends on scan order.
func deadRows(r *Report) []Row {
	var dead []Row
	for _, row := range r.Rows {
		if row.Verdict == VerdictReap {
			dead = append(dead, row)
		}
	}
	sort.SliceStable(dead, func(i, j int) bool {
		if dead[i].Tokens != dead[j].Tokens {
			return dead[i].Tokens > dead[j].Tokens
		}
		return dead[i].Name < dead[j].Name
	})
	return dead
}

// RenderGapAgent writes the loaded-versus-fired breakdown in the same
// paste-verbatim form as RenderAgent.
func RenderGapAgent(w io.Writer, r *Report) {
	fmt.Fprintln(w, "skillreaper · loaded vs fired")

	if r.Gap == nil || r.Gap.Loaded == 0 {
		fmt.Fprintln(w, "\nno items loaded")
		fmt.Fprintf(w, "\n%s\n", agentSignature)
		return
	}

	g := r.Gap
	if r.Sessions == 0 {
		fmt.Fprintf(w, "no sessions %s: nothing was read, so nothing is measured\n", r.spanInWords())
	}
	fmt.Fprintf(w, "%d/%d items fired · %s utilization\n", g.Fired, g.Loaded, pctSeen(g.Fired, g.Loaded, r.Sessions))
	fmt.Fprintf(w, "%d/%d tokens touched · %s token reach\n", g.FiredTok, g.LoadedTok, pctSeen(g.FiredTok, g.LoadedTok, r.Sessions))

	fmt.Fprintln(w)
	tw := newTable(w)
	tw.row("CATEGORY", "LOADED", "FIRED", "UTIL", "LOADED TOK", "TOUCHED TOK", "REACH")
	zeroWeight := false
	for _, c := range g.PerCat {
		if c.Loaded == 0 {
			continue // nothing of that kind here: no row, as in the plain view
		}
		if c.LoadedTok == 0 {
			zeroWeight = true
		}
		tw.row(
			string(c.Category),
			fmt.Sprintf("%d", c.Loaded),
			fmt.Sprintf("%d", c.Fired),
			pctSeen(c.Fired, c.Loaded, r.Sessions),
			fmt.Sprintf("%d", c.LoadedTok),
			fmt.Sprintf("%d", c.FiredTok),
			pctSeen(c.FiredTok, c.LoadedTok, r.Sessions),
		)
	}
	tw.flush()

	if zeroWeight && r.Sessions > 0 {
		fmt.Fprintln(w, "\nREACH n/a means there are no loaded tokens to divide by: that weight lives")
		fmt.Fprintln(w, "in tool schemas rather than in an injected description, so it is not counted.")
	}

	if noisy := noisyPayload(r); len(noisy) > 0 {
		fmt.Fprintln(w, "\nNOISY TOOLS (fires often, mostly returns noise)")
		nt := newTable(w)
		nt.row("TOOL", "CALLS", "SIGNAL")
		for _, p := range noisy {
			nt.row(p.Tool, fmt.Sprintf("%d", p.Calls), fmt.Sprintf("%d%%", p.QualityPct))
		}
		nt.flush()
	} else if len(r.MCPPayload) > 0 {
		fmt.Fprintf(w, "\n%s measured, none flagged noisy.\n", nOf(len(r.MCPPayload), "tool"))
	}

	fmt.Fprintf(w, "\n%s\n", agentSignature)
}

// noisyPayload returns the flagged payload rows in the order the report
// carries them, which computePayload has already made deterministic.
func noisyPayload(r *Report) []PayloadRow {
	var out []PayloadRow
	for _, p := range r.MCPPayload {
		if p.Noisy {
			out = append(out, p)
		}
	}
	return out
}

// removableDead counts the unused rows a bare reap prune takes.
func removableDead(dead []Row) int {
	n := 0
	for _, row := range dead {
		if row.Removable {
			n++
		}
	}
	return n
}
