package main

import (
	"errors"
	"flag"
	"fmt"
	"math"
	"time"

	"github.com/thousandflowers/skillreaper/internal/clock"
	"github.com/thousandflowers/skillreaper/internal/report"
	"github.com/thousandflowers/skillreaper/internal/scan"
	"github.com/thousandflowers/skillreaper/internal/usage"
)

// namedWindow says the window was given by its dates and not as the last N days.
func (o options) namedWindow() bool { return !o.from.IsZero() }

// resolveWindow reads --since and --until into opts, and sets opts.days to the
// length of the window they name. A window that is still open has no end.
func resolveWindow(fs *flag.FlagSet, opts *options) error {
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if !set["since"] && !set["until"] {
		return nil
	}
	if set["days"] {
		return errors.New("--days is the last N days, and --since and --until name the window: give one or the other")
	}
	now := clock.Now()
	end := now
	if set["until"] {
		at, isDate, err := parseBound("--until", opts.until)
		if err != nil {
			return err
		}
		if isDate {
			at = at.AddDate(0, 0, 1) // the day itself is in the window
		}
		if at.Before(now) {
			end, opts.to = at, at
		}
	}
	from := end.AddDate(0, 0, -opts.days)
	if set["since"] {
		at, _, err := parseBound("--since", opts.since)
		if err != nil {
			return err
		}
		from = at
	}
	if !from.Before(end) {
		if opts.to.IsZero() {
			return fmt.Errorf("--since %s is in the future", opts.since)
		}
		return fmt.Errorf("--since %s is not before --until %s", opts.since, opts.until)
	}
	opts.from = from
	opts.days = int(math.Ceil(end.Sub(from).Hours() / 24))
	if opts.days > maxDays {
		return fmt.Errorf("--since %s is more than a century back", opts.since)
	}
	return nil
}

// parseBound reads a date, as midnight where the reader is, or an exact time.
func parseBound(name, value string) (at time.Time, isDate bool, err error) {
	if at, err = time.ParseInLocation(time.DateOnly, value, time.Local); err == nil {
		return at, true, nil
	}
	if at, err = time.Parse(time.RFC3339, value); err == nil {
		return at, false, nil
	}
	return time.Time{}, false, fmt.Errorf("%s takes a date (2026-06-01) or an RFC 3339 time (2026-06-01T09:00:00Z), got %q", name, value)
}

// evidenceWindow is where the window opens, and the window the parsers read.
func evidenceWindow(opts options) (time.Time, usage.Window) {
	if opts.namedWindow() {
		return opts.from, usage.Window{Start: opts.from, End: opts.to, Days: opts.days}
	}
	cutoff := clock.Now().AddDate(0, 0, -opts.days)
	return cutoff, usage.Window{Start: parseCutoff(cutoff), Days: opts.days}
}

// windowEnd is the moment ages are measured from: the close of a past window,
// as its verdicts are, and otherwise now.
func windowEnd(opts options) time.Time {
	if !opts.to.IsZero() {
		return opts.to
	}
	return clock.Now()
}

// windowWords ends the sentence "no transcripts were found in ...".
func windowWords(opts options) string {
	if opts.namedWindow() {
		return "the window asked for"
	}
	return fmt.Sprintf("the last %d %s", opts.days, report.Plural(opts.days, "day"))
}

func boundOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// corpusWarning says a named window opens before the oldest transcript on disk:
// what fired in between was deleted, and is not known to be unused.
func corpusWarning(opts options, st *usage.Stats) (scan.Warning, bool) {
	if !opts.namedWindow() || st == nil || st.OldestTranscript.IsZero() || !st.OldestTranscript.After(opts.from.AddDate(0, 0, 1)) {
		return scan.Warning{}, false
	}
	return scan.Warning{
		Path: opts.claudeDir,
		Msg: fmt.Sprintf("the oldest transcript on disk is from %s, so nothing that fired before it is counted in this window.",
			st.OldestTranscript.Local().Format(time.DateOnly)),
		Advisory: true,
	}, true
}
