package main

import (
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/thousandflowers/skillreaper/internal/cost"
	"github.com/thousandflowers/skillreaper/internal/flagcheck"
	"github.com/thousandflowers/skillreaper/internal/platform"
	"github.com/thousandflowers/skillreaper/internal/reinvest"
	"github.com/thousandflowers/skillreaper/internal/scan"
)

// helpRequested reports whether the arguments ask for help, as opposed to the
// flag package falling back on the usage text for a bad flag.
func helpRequested(args []string) bool {
	for _, a := range args {
		switch a {
		case "--":
			return false
		case "-h", "-help", "--help":
			return true
		}
	}
	return false
}

// noBannerRequested reports whether --no-banner appears anywhere in args,
// without waiting for the flag package to reach it.
func noBannerRequested(args []string) bool {
	for _, a := range args {
		name, value, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if name != "no-banner" {
			continue
		}
		return !hasValue || (value != "false" && value != "0")
	}
	return false
}

// parseInterspersed parses flags that may appear before, between, or after
// positional arguments. flag.Parse stops at the first non-flag token, so we
// loop: parse, peel off one positional, parse the remainder, until no args are
// left. Returns the positional arguments in order.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positionals []string
	if err := flagcheck.Decimal(fs, args); err != nil {
		fmt.Fprintln(fs.Output(), err) // said as the flag package says its own, then the usage
		if fs.Usage != nil {
			fs.Usage()
		}
		return nil, err
	}
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		consumed := len(args) - fs.NArg()
		terminated := consumed > 0 && args[consumed-1] == "--"
		args = fs.Args()
		// After a literal -- everything is a positional, however it looks.
		if terminated {
			return append(positionals, args...), nil
		}
		if len(args) == 0 {
			return positionals, nil
		}
		positionals = append(positionals, args[0])
		args = args[1:]
	}
}

// flagBound is one numeric flag's accepted range. Keeping the bounds in a table
// rather than a chain of ifs is what stops the next numeric flag from shipping
// unvalidated: --top used to be the only one checked, and every other flag was
// passed straight through to the report.
type flagBound struct {
	name     string
	val      float64
	min, max float64
	// why explains the bound when the number alone does not. Empty when
	// "must be at least N" already says everything.
	why string
	// ceiling is a top that guards the arithmetic, not a range the flag means:
	// a value under it is told the lower bound alone, a value over it the ceiling.
	ceiling    float64
	ceilingWhy string
}

// outOfRangeFlags returns one message per numeric flag whose value falls
// outside its accepted range, in flag order. An empty result means every flag
// is usable.
// maxPrice is $1,000,000 per million tokens: far over any model, and a number JSON holds.
const maxPrice = 1e6

const centuryWraps = "past a century the date arithmetic wraps"

// maxDays is a century: day counts above it make time.AddDate wrap.
const maxDays = 36500

func outOfRangeFlags(opts options) []string {
	unbounded := math.Inf(1)
	bounds := []flagBound{
		// A window of zero or fewer days yields a complete, well-formed,
		// entirely empty report — "0 items never fired" is indistinguishable
		// from a genuinely clean stack, which is the worst way to be wrong.
		{name: "--days", val: float64(opts.days), min: 1, max: unbounded, ceiling: maxDays, ceilingWhy: centuryWraps, why: "a window of zero days produces an empty report that reads like a clean one"},
		{name: "--min-sessions", val: float64(opts.minSessions), min: 0, max: unbounded},
		{name: "--grace-days", val: float64(opts.graceDays), min: 0, max: unbounded, ceiling: maxDays, ceilingWhy: centuryWraps},
		{name: "--min-tokens", val: float64(opts.minTokens), min: 0, max: unbounded},
		{name: "--mute-min-tokens", val: float64(opts.muteMinTokens), min: 0, max: unbounded},
		{name: "--route-min-skills", val: float64(opts.routeMinSkills), min: 0, max: unbounded},
		{name: "--top", val: float64(opts.top), min: 1, max: unbounded, why: "use --json for every row"},
		{name: "--price", val: opts.price, min: 0, max: unbounded, why: "a negative price renders as a negative monthly cost", ceiling: maxPrice, ceilingWhy: "an endless price is no number JSON can hold"},
		// Both thresholds are documented as a fraction of sessions. Above 1.0
		// the comparison is "fired in fewer than 100+% of sessions", which is
		// true of everything, so every used item changes verdict.
		{name: "--mute-threshold", val: opts.muteThreshold, min: 0, max: 1, why: "it is uses per session (0 disables)"},
		{name: "--route-threshold", val: opts.routeThreshold, min: 0, max: 1, why: "it is a fraction of sessions"},
	}

	var msgs []string
	for _, b := range bounds {
		if math.IsNaN(b.val) {
			msgs = append(msgs, b.name+" must be a number, got NaN")
			continue
		}
		if b.ceiling > 0 && b.val > b.ceiling {
			msgs = append(msgs, fmt.Sprintf("%s must be at most %s, got %s — %s",
				b.name, trimFloat(b.ceiling), trimFloat(b.val), b.ceilingWhy))
			continue
		}
		if b.val >= b.min && b.val <= b.max {
			continue
		}
		var rng string
		if math.IsInf(b.max, 1) {
			rng = fmt.Sprintf("must be at least %s", trimFloat(b.min))
		} else {
			rng = fmt.Sprintf("must be between %s and %s", trimFloat(b.min), trimFloat(b.max))
		}
		msg := fmt.Sprintf("%s %s, got %s", b.name, rng, trimFloat(b.val))
		if b.why != "" {
			msg += " — " + b.why
		}
		msgs = append(msgs, msg)
	}
	return msgs
}

// trimFloat prints a bound without a trailing ".0", so an integer flag reads
// as "1" rather than "1.0" while a fractional one keeps its decimals.
func trimFloat(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e21 { // a huge integer reads as digits, not 9.2e+18
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// reinvestFirst says how to type a reinvest that was not the first word: its
// own flags as typed, wherever they stood, and the folder in the environment,
// where reinvest reads it (it has no --claude-dir).
func reinvestFirst(claudeDir string, args []string) string {
	typed := []string{"reap", reinvestCommand}
	if claudeDir != "" {
		typed = append([]string{"CLAUDE_CONFIG_DIR=" + scan.ShellArg(claudeDir)}, typed...)
	}
	for _, arg := range reinvest.OwnArgs(args) {
		typed = append(typed, scan.ShellArg(arg))
	}
	return "reinvest reads its own flags, so it comes first: " + strings.Join(typed, " ")
}

func fillDefaults(opts *options, stderr io.Writer) error {
	// The state files record full paths: one recorded relative names nothing
	// from another folder, and safepath cannot place it either.
	for _, p := range []*string{&opts.claudeDir, &opts.claudeJSON} {
		if *p == "" {
			continue
		}
		abs, err := filepath.Abs(*p)
		if err != nil {
			return err
		}
		*p = abs
	}
	opts.claudeDirExplicit = opts.claudeDir != ""
	opts.claudeJSONGiven = opts.claudeJSON != ""
	opts.hasClaudeCode = opts.claudeDirExplicit
	if opts.claudeDirExplicit && opts.claudeJSON == "" {
		opts.claudeJSON = configBeside(opts.claudeDir)
	}
	if opts.claudeDir == "" {
		detected := platform.Detect()
		for _, p := range detected {
			if p.ID == platform.ClaudeCode {
				opts.claudeDir = p.ConfigDirAbs
				if !opts.claudeJSONGiven { // a file that was named is the one to read and to edit
					opts.claudeJSON = p.ConfigFileAbs
				}
				opts.hasClaudeCode = true
				break
			}
		}
		// Without Claude Code the report still lists the other tools' items, so
		// the actions it offers need somewhere to keep their undo state.
		if opts.claudeDir == "" && len(detected) > 0 {
			opts.claudeDir = detected[0].ConfigDirAbs
		}
	}
	opts.priceChosen = opts.price > 0
	// Price: --model lookup takes priority, then --price, then default.
	if opts.model != "" {
		if p, ok := cost.LookupPrice(opts.model); ok {
			opts.price = p
			opts.priceChosen = true
		} else {
			// An unknown --model used to fall through in silence, so a typo and
			// a model this build simply does not know produced identical,
			// default-priced reports. Say which model was asked for and which
			// price is standing in for it. Written to stderr rather than added
			// to Report.Warnings because it is a problem with the invocation,
			// not a caveat about the evidence — and stderr keeps --json clean.
			source := fmt.Sprintf("the default model (%s)", cost.DefaultModel)
			if opts.price > 0 {
				source = "--price"
			}
			fmt.Fprintf(stderr, "warning: unknown --model %q; pricing from %s\n", opts.model, source)
		}
	}
	if opts.price == 0 {
		if p, ok := cost.LookupPrice(cost.DefaultModel); ok {
			opts.price = p
		}
	}
	return nil
}

// requireClaudeDir guards commands that read or write skillreaper state under
// the Claude directory. When nothing was detected and none was given, claudeDir
// is empty and filepath.Join would resolve state paths relative to the current
// working directory. Fail clearly instead of silently polluting the cwd.
// configBeside is the config file Claude Code keeps with dir: inside it, as
// under CLAUDE_CONFIG_DIR, or next to it, as ~/.claude.json is to ~/.claude.
// "" when neither is there.
func configBeside(dir string) string {
	places := []string{filepath.Join(dir, ".claude.json")}
	// The file next to the folder is ~/.claude's. Next to ~/.claude-work it is
	// still ~/.claude's, another profile's, and not this folder's to edit.
	if filepath.Base(dir) == ".claude" {
		places = append(places, filepath.Join(filepath.Dir(dir), ".claude.json"))
	}
	for _, p := range places {
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

func requireClaudeDir(opts options, stderr io.Writer) bool {
	if strings.TrimSpace(opts.claudeDir) == "" {
		fmt.Fprintln(stderr, "error: no Claude Code directory found; pass --claude-dir <path>")
		return false
	}
	// a typo in --claude-dir is no empty stack: "Nothing to restore." would hide it
	if info, err := os.Stat(opts.claudeDir); err != nil || !info.IsDir() {
		fmt.Fprintf(stderr, "error: no Claude Code directory at %s\n", opts.claudeDir)
		return false
	}
	return true
}
