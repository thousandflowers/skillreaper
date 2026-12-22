package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"

	"github.com/thousandflowers/skillreaper/internal/clock"
	"github.com/thousandflowers/skillreaper/internal/report"
	"github.com/thousandflowers/skillreaper/internal/snapshot"
)

// cmdSnapshot writes this run's report where diff can find it later. It takes
// no measurement of its own: the payload is exactly what --json prints, so a
// snapshot can never disagree with the run that produced it.
func cmdSnapshot(opts options, stdout, stderr io.Writer) int {
	if opts.listKeep {
		if !requireClaudeDir(opts, stderr) {
			return 1
		}
		saved, err := snapshot.List(opts.claudeDir)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		names := make([]string, len(saved))
		for i, p := range saved {
			names[i] = snapshot.Name(p)
		}
		if opts.asJSON {
			if err := json.NewEncoder(stdout).Encode(names); err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
			return 0
		}
		for _, name := range names {
			fmt.Fprintln(stdout, name)
		}
		return 0
	}
	r, err := gather(opts)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if scanFailed(r, stderr) {
		return 1
	}
	path, err := snapshot.Save(opts.claudeDir, r, clock.Now(), snapshotSettings(opts))
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if opts.asJSON {
		if err := report.WriteJSON(stdout, map[string]string{"path": path, "name": snapshot.Name(path)}); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		return 0
	}
	fmt.Fprintf(stdout, "snapshot written: %s\n", path)
	return 0
}

// snapshotSettings are the options that decide a verdict, kept with a snapshot so
// a diff can say when two were judged differently.
func snapshotSettings(opts options) map[string]string {
	return map[string]string{
		"--days":            strconv.Itoa(opts.days),
		"--min-sessions":    strconv.Itoa(opts.minSessions),
		"--grace-days":      strconv.Itoa(opts.graceDays),
		"--min-tokens":      strconv.Itoa(opts.minTokens),
		"--mute-threshold":  trimFloat(opts.muteThreshold),
		"--mute-min-tokens": strconv.Itoa(opts.muteMinTokens),
	}
}

// cmdDiff compares two snapshots. With no arguments it takes the newest two,
// which is the question people actually have; naming both is for going further
// back. A name is what the diff itself prints, or a path. Snapshots are never
// taken automatically - unasked-for state is the disease this tool treats - so
// an empty history says how to start one rather than reporting nothing.
func cmdDiff(opts options, args []string, stdout, stderr io.Writer) int {
	var from, to string
	if len(args) == 2 {
		from, to = snapshot.Resolve(opts.claudeDir, args[0]), snapshot.Resolve(opts.claudeDir, args[1])
	} else {
		want := 2 - len(args)
		saved, skipped, err := snapshot.Newest(opts.claudeDir, want, clock.Now())
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		for _, msg := range skipped {
			fmt.Fprintf(stderr, "warning: skipped %s\n", msg)
		}
		if len(saved) < want {
			missing := want - len(saved)
			fmt.Fprintf(stderr, "need %d %s to compare, found %d. take one with: reap snapshot\n", missing, report.Plural(missing, "more snapshot"), len(saved))
			return 1
		}
		if len(args) == 1 {
			from, to = snapshot.Resolve(opts.claudeDir, args[0]), saved[0]
		} else {
			from, to = saved[0], saved[1]
		}
	}

	a, err := snapshot.Load(from)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	b, err := snapshot.Load(to)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	d := snapshot.Compare(a.Report, b.Report, from, to, snapshot.PrunedAt(opts.claudeDir))
	d.Warnings = snapshot.Warnings(a, b)
	if opts.asJSON {
		if err := snapshot.RenderJSON(stdout, d); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		return 0
	}
	snapshot.RenderText(stdout, d)
	return 0
}
