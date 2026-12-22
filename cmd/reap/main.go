// Command reap scans a Claude Code installation, reports unused
// skills/MCP servers/agents with evidence from real transcripts, and
// prunes them reversibly.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/thousandflowers/skillreaper/internal/banner"
	"github.com/thousandflowers/skillreaper/internal/platform"
	"github.com/thousandflowers/skillreaper/internal/reinvest"
	"github.com/thousandflowers/skillreaper/internal/report"
	"github.com/thousandflowers/skillreaper/internal/tty"
)

// Version is set via -ldflags at release time.
var Version = "dev"

// version returns the build version. goreleaser injects it via -ldflags; for
// `go install ...@latest` it falls back to the module version recorded in the
// build info, so users see a real version instead of "dev".
func version() string {
	if Version != "dev" {
		return Version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			return v
		}
	}
	return Version
}

// platformNames renders every supported platform as prose for the usage
// banner. Deriving it from platform.All means adding a platform cannot leave
// the banner claiming a shorter list, which is exactly how Gemini CLI went
// missing from it.
func platformNames() string {
	all := platform.All()
	names := make([]string, len(all))
	for i, p := range all {
		names[i] = p.Name
	}
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

const usageText = `reap — evidence-based pruning for your AI-agent stack
Reads %s.

Usage:
  reap [flags]              scan and report (read-only)
  reap menu                 choose what to prune, mute, lock or delete on one screen
                            (skillreaper with no arguments opens it too)
  reap gap [flags]          loaded-vs-fired utilization breakdown
  reap by-project [flags]   skills bucketed by the project that fired them
  reap route [flags]        propose a usage-informed lazy-load routing plan
  reap apm [flags]          emit a proposed APM apm.yml from per-repo firing
  reap manifest <name>      emit a release manifest for one skill
  reap why <name>           explain in detail why an item got its verdict
  reap prune [<name>]       quarantine one item, or every REAP item (reversible)
  reap keep <name>          mark item as keep (never prune)
  reap keep --list          show all kept items
  reap keep --remove <name>  remove item from keep list
  reap mute [<name>]        strip skill/agent descriptions (reversible)
  reap unmute [<name>|<path>|--all]  list muted skills, or restore a description
  reap restore [<id>|<name>|--all]  list pruned items, or undo a prune
  reap delete <name>        remove one item for good (cannot be restored)
  reap share [flags]        print a ready-to-share message about your savings
  reap reinvest [--dry-run] propose a skill for work none of yours covers, written from
                            your sessions, against mutes of the same weight (experimental,
                            asks Claude through claude -p)
  reap snapshot             save this run's --json payload for later comparison
  reap diff [<a> [<b>]]     compare two snapshots (default: newest vs previous)
  reap install-hook         add a weekly SessionStart nudge to settings.json
  reap uninstall-hook       remove skillreaper's SessionStart nudge
  reap version              print version
  reap help                 print this

Flags:
`

type options struct {
	days           int
	since, until   string    // as typed; resolveWindow reads them
	from, to       time.Time // the bounds they name, zero when not given
	minSessions    int
	graceDays      int
	minTokens      int
	muteThreshold  float64
	muteMinTokens  int
	routeThreshold float64
	routeMinSkills int
	top            int
	apmDiff        string
	price          float64
	model          string
	asJSON         bool
	asMarkdown     bool
	asAgent        bool
	noColor        bool
	yes            bool
	all            bool
	dryRun         bool
	quiet          bool
	noNudge        bool
	noBanner       bool
	noCache        bool
	listKeep       bool
	removeKeep     string
	source         string
	claudeDir      string
	claudeJSON     string
	claudeVersion  string

	// claudeDirExplicit records that --claude-dir was passed. claudeDir itself
	// cannot carry that meaning: fillDefaults also fills it from detection so
	// the state commands have a directory, and gather must not read that as a
	// request to scan Claude Code alone.
	claudeDirExplicit bool
	// claudeJSONGiven records that --claude-json was passed: without --claude-dir
	// the folder is detected, and the file must not be swapped for the detected one.
	claudeJSONGiven bool
	// hasClaudeCode says opts.claudeDir is a Claude Code directory. On a machine
	// with only other tools, state lives under the first of those instead, and
	// what only Claude Code reads (settings.json, its retention) does not apply.
	hasClaudeCode bool
	// priceChosen says --price or a known --model set the price by hand.
	priceChosen bool
}

func main() {
	invoked := typedName(os.Args[0], os.Getenv(wrapperEnv))
	shown := shownName(invoked, os.Getenv(wrapperEnv))
	out := &stdoutTracker{f: os.Stdout, rewrite: hintRewriterAs(invoked, shown, os.Args[1:])}
	errOut := &stdoutTracker{f: os.Stderr, rewrite: hintRewriterAs(invoked, shown, nil)}
	args := os.Args[1:]
	if opensMenu(invoked, args) {
		args = []string{menuCommand}
	}
	code := run(args, os.Stdin, out, errOut)
	if code == 0 && out.err != nil {
		fmt.Fprintf(os.Stderr, "error: could not write the output: %v\n", out.err)
		code = 1
	}
	os.Exit(code)
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	// reinvest has flags of its own, so it reads its own command line.
	if len(args) > 0 && args[0] == reinvestCommand {
		return reinvest.Run(args[1:], stdin, stdout, stderr)
	}
	fs := flag.NewFlagSet("reap", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var opts options
	var showVersion bool
	fs.BoolVar(&showVersion, "version", false, "print version")
	fs.BoolVar(&showVersion, "v", false, "print version")
	fs.IntVar(&opts.days, "days", 30, "evidence window in days")
	fs.StringVar(&opts.since, "since", "", "start of the evidence window, a date (2026-06-01) or an RFC 3339 time, in place of --days")
	fs.StringVar(&opts.until, "until", "", "end of the evidence window, that day included; only for commands that report. Without --since, the 30 days up to it")
	fs.IntVar(&opts.minSessions, "min-sessions", 10, "sessions required before REAP verdicts (fewer, in proportion, for an item that has existed for only part of the window)")
	fs.IntVar(&opts.graceDays, "grace-days", 14, "items installed this recently → REVIEW(grace)")
	fs.IntVar(&opts.minTokens, "min-tokens", 3, "items below this token weight → KEEP(tiny)")
	fs.Float64Var(&opts.muteThreshold, "mute-threshold", 0.20, "MUTE used skills whose uses number fewer than this fraction of the sessions: uses ÷ sessions, so 5 uses in one session count 5 (0 disables)")
	fs.IntVar(&opts.muteMinTokens, "mute-min-tokens", 50, "only MUTE skills heavier than this token weight (0 disables)")
	fs.StringVar(&opts.source, "source", "", "prune, mute: act only on items from this source (see the by-source summary)")
	fs.Float64Var(&opts.routeThreshold, "route-threshold", 0.10, "route: skills fired in fewer than this fraction of sessions get routed behind a leaf router")
	fs.IntVar(&opts.routeMinSkills, "route-min-skills", 0, "route: skip the plan unless at least this many skills survive a prune (0 = always show)")
	fs.IntVar(&opts.top, "top", report.AgentMaxRows, "--agent: cap the dead-item table at this many rows")
	fs.StringVar(&opts.apmDiff, "diff", "", "apm: reconcile the proposed manifest against an existing apm.yml at this path")
	fs.StringVar(&opts.model, "model", "", "model ID for pricing and token-ratio lookup (overrides --price)")
	fs.Float64Var(&opts.price, "price", 0, "input price per million tokens (USD) — used when --model is unknown or unset")
	fs.BoolVar(&opts.asJSON, "json", false, "output JSON")
	fs.BoolVar(&opts.asMarkdown, "md", false, "output Markdown")
	fs.BoolVar(&opts.asAgent, "agent", false, "output compact plain text for an agent to paste verbatim")
	fs.BoolVar(&opts.noColor, "no-color", false, "disable colors")
	fs.BoolVar(&opts.noNudge, "no-nudge", false, "suppress the star-CTA prompt")
	fs.BoolVar(&opts.noBanner, "no-banner", false, "suppress the wordmark shown above the default report and the usage text")
	fs.BoolVar(&opts.noCache, "no-cache", false, "re-parse the transcript corpus instead of reusing a cached parse")
	fs.BoolVar(&opts.yes, "yes", false, "prune, mute, delete, restore --all, unmute --all: apply without asking")
	fs.BoolVar(&opts.all, "all", false, "mute, restore, unmute: act on every eligible item")
	fs.BoolVar(&opts.dryRun, "dry-run", false, "install-hook: print the change without writing")
	fs.BoolVar(&opts.quiet, "quiet", false, "suppress the normal text report (prune and mute then need --yes: with nobody to ask they do nothing, and exit 3)")
	fs.BoolVar(&opts.listKeep, "list", false, "keep, snapshot: list what is saved")
	fs.StringVar(&opts.removeKeep, "remove", "", "keep: remove a kept item")
	fs.StringVar(&opts.claudeDir, "claude-dir", "", "Claude Code directory (default ~/.claude)")
	fs.StringVar(&opts.claudeJSON, "claude-json", "", "Claude config file (default ~/.claude.json; with --claude-dir, the .claude.json inside or beside it)")
	fs.StringVar(&opts.claudeVersion, "claude-version", "", "manifest: Claude Code version this skill was tested on")
	// flag calls Usage the moment it sees -h, before any flag written after it
	// has been parsed, so the opt-out has to be legible straight from args or
	// `reap --help --no-banner` would print the thing it just opted out of.
	optedOut := noBannerRequested(args)
	printUsage := func(out io.Writer) {
		o := bannerOptions(opts)
		o.NoBanner = o.NoBanner || optedOut
		banner.Print(stderr, stdout, o)
		fs.SetOutput(out)
		fmt.Fprintf(out, usageText, platformNames())
		fs.PrintDefaults()
		fs.SetOutput(stderr)
	}
	// Help that was asked for is the output, so it goes where output goes and
	// can be read through a pager. Help shown for a mistake stays on stderr.
	fs.Usage = func() {
		if helpRequested(args) {
			printUsage(stdout)
			return
		}
		if slices.Contains(args, reinvestCommand) {
			return // the answer is one line: where reinvest goes
		}
		printUsage(stderr)
	}
	// Go's flag.Parse stops at the first positional argument, so flags placed
	// after a subcommand or its name (e.g. `reap mute foo --claude-dir X`) would
	// be silently dropped and defaults used instead. parseInterspersed allows
	// flags anywhere; the leftover positionals are the subcommand and its args.
	positionals, err := parseInterspersed(fs, args)
	if err != nil {
		// -h/--help is not a usage error: flag already printed usage, exit 0.
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		// A flag only reinvest reads stops here, before reinvest is seen.
		if slices.Contains(args, reinvestCommand) {
			fmt.Fprintf(stderr, "error: %s\n", reinvestFirst(opts.claudeDir, args))
		}
		return 2
	}
	// A folder named with an empty value (a script's unset variable) was
	// named: read as "not given", the command would act on the usual folder.
	emptied := ""
	fs.Visit(func(f *flag.Flag) {
		if (f.Name == "claude-dir" || f.Name == "claude-json") && f.Value.String() == "" {
			emptied = f.Name
		}
	})
	if emptied != "" {
		fmt.Fprintf(stderr, "error: --%s was given an empty value\n", emptied)
		return 2
	}
	if showVersion {
		fmt.Fprintln(stdout, "reap", version())
		return 0
	}
	// Rejected rather than clamped: an out-of-range value has no sensible
	// reading, and clamping would silently answer a different question than
	// the one asked.
	if msgs := outOfRangeFlags(opts); len(msgs) > 0 {
		for _, m := range msgs {
			fmt.Fprintf(stderr, "error: %s\n", m)
		}
		return 1 // as 0.8.0 answers it: scripts may test for it
	}

	cmd := ""
	var rest []string
	if len(positionals) > 0 {
		cmd, rest = positionals[0], positionals[1:]
	}
	if msg := invocationError(fs, cmd, rest); msg != "" {
		fmt.Fprintf(stderr, "error: %s\n", msg)
		return 2
	}
	if cmd == "help" {
		printUsage(stdout)
		return 0
	}
	if err := resolveWindow(fs, &opts); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}

	if err := fillDefaults(&opts, stderr); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	switch cmd {
	case "":
		// No banner here: a bare `reap` is the scan, and the wordmark belongs
		// to the surfaces a user looks at, never in front of working output.
		// The usage text is the only call site.
		return cmdReport(opts, stdout, stderr)
	case menuCommand:
		return cmdMenu(opts, stdout, stderr)
	case "gap":
		return cmdGap(opts, stdout, stderr)
	case "by-project":
		return cmdByProject(opts, stdout, stderr)
	case "route":
		return cmdRoute(opts, stdout, stderr)
	case "apm":
		return cmdApm(opts, stdout, stderr)
	case "manifest":
		return cmdManifest(opts, rest, stdout, stderr)
	case "why":
		return cmdWhy(opts, rest, stdout, stderr)
	case "keep":
		if opts.listKeep {
			return cmdKeepList(opts, stdout, stderr)
		}
		if opts.removeKeep != "" {
			return cmdKeepRemove(opts, opts.removeKeep, stdout, stderr)
		}
		return cmdKeep(opts, rest, stdout, stderr)
	case "mute":
		return cmdMute(opts, rest, stdin, stdout, stderr)
	case "unmute":
		return cmdUnmute(opts, rest, stdin, stdout, stderr)
	case "prune":
		return cmdPrune(opts, rest, stdin, stdout, stderr)
	case "restore":
		return cmdRestore(opts, rest, stdin, stdout, stderr)
	case "delete":
		return cmdDelete(opts, rest, stdin, stdout, stderr)
	case "install-hook":
		return cmdInstallHook(opts, stdout, stderr)
	case "uninstall-hook":
		return cmdUninstallHook(opts, stdout, stderr)
	case "share":
		return cmdShare(opts, stdout, stderr)
	case "snapshot":
		return cmdSnapshot(opts, stdout, stderr)
	case "diff":
		return cmdDiff(opts, rest, stdout, stderr)
	case "nudge":
		return cmdNudge(opts, stdout, stderr)
	case "version":
		fmt.Fprintln(stdout, "reap", version())
		return 0
	case reinvestCommand: // reached only with a flag in front of it
		said := ""
		if opts.claudeDirExplicit {
			said = opts.claudeDir
		}
		fmt.Fprintf(stderr, "error: %s\n", reinvestFirst(said, args))
		return 2
	default:
		fmt.Fprintf(stderr, "unknown command %q\n", cmd)
		fs.Usage()
		return 2
	}
}

// bannerOptions maps the output-format flags onto the banner's own view of
// them, so the suppression rules stay in one package instead of being restated
// at each call site.
func bannerOptions(o options) banner.Options {
	return banner.Options{
		JSON:     o.asJSON,
		Markdown: o.asMarkdown,
		Agent:    o.asAgent,
		NoBanner: o.noBanner,
	}
}

func colorEnabled(opts options, w io.Writer) bool {
	if opts.noColor || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	return tty.IsTerminal(w)
}

// exitNotDone is the status of a question not answered yes: nothing ran, which a
// wrapping script has to be able to tell from a run that did.
const exitNotDone = 3

// openTTY is the terminal to ask on when stdin is something else. It is a variable
// so a test can stand in for having no terminal.
var openTTY = func() (*os.File, error) { return os.OpenFile("/dev/tty", os.O_RDWR, 0) }

// answerSource is where a yes may come from: the person at the terminal, never a
// line of data. A loop's list on stdin is that loop's data, and a line in it
// reading "yes" is not consent. With no terminal there is nobody to ask.
func answerSource(stdin io.Reader) (io.Reader, func()) {
	f, isFile := tty.FileOf(stdin)
	if !isFile {
		return stdin, func() {} // an in-process caller's own reader
	}
	if tty.IsTerminal(f) {
		return f, func() {}
	}
	t, err := openTTY()
	if err != nil {
		return nil, func() {}
	}
	return t, func() { t.Close() }
}

// confirm prints prompt to stderr and reads a yes/no answer from the terminal.
// Only y/yes is a yes: a bare Enter is a no, since this guards actions on many
// items. The question goes to stderr so it is on the screen when stdout is
// redirected, and keys pressed before it appeared do not answer it.
func confirm(stdin io.Reader, stderr io.Writer, prompt string) bool {
	fmt.Fprint(stderr, prompt)
	src, done := answerSource(stdin)
	defer done()
	if src == nil {
		fmt.Fprintln(stderr, "\nno terminal to ask on; pass --yes to go ahead")
		return false
	}
	tty.FlushInput(src)
	sc := bufio.NewScanner(src)
	if !sc.Scan() {
		return false
	}
	line := strings.ToLower(strings.TrimSpace(sc.Text()))
	return line == "y" || line == "yes"
}

// wrapperEnv is how the npm wrapper names itself. The binary it starts lives
// inside the package and is replaced or removed on upgrade, while the wrapper's
// path stays, and the wrapper fetches the binary again when it is missing.
const wrapperEnv = "SKILLREAPER_WRAPPER"
