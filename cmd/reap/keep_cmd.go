package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/thousandflowers/skillreaper/internal/override"
	"github.com/thousandflowers/skillreaper/internal/report"
	"github.com/thousandflowers/skillreaper/internal/scan"
)

func cmdKeepRemove(opts options, name string, stdout, stderr io.Writer) int {
	if !requireClaudeDir(opts, stderr) {
		return 1
	}
	lock, ok := lockState(opts.claudeDir, stateLockWait, stderr)
	if !ok {
		return 1
	}
	defer lock.Release()
	removed, err := override.RemoveKeep(opts.claudeDir, name)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "removed keep: %s\n", scan.SafeText(removed))
	return 0
}

func cmdKeepList(opts options, stdout, stderr io.Writer) int {
	if !requireClaudeDir(opts, stderr) {
		return 1
	}
	items, err := override.ListKeep(opts.claudeDir)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if len(items) == 0 {
		fmt.Fprintln(stdout, "No items kept. Mark items with: reap keep <name>")
		return 0
	}
	fmt.Fprintln(stdout, "Kept items (never pruned):")
	for _, item := range items {
		fmt.Fprintf(stdout, "  %s\n", scan.SafeText(item)) // a name can hold an escape sequence
	}
	return 0
}

func cmdKeep(opts options, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: reap keep <name>")
		return 2
	}
	if !requireClaudeDir(opts, stderr) {
		return 1
	}

	r, err := gather(opts)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	itemKey, err := resolveKeepKey(r, args[0])
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	// Taken after the scan, which can last seconds: the list is read, changed
	// and written back, and two keeps at once used to lose one of the two.
	lock, ok := lockState(opts.claudeDir, stateLockWait, stderr)
	if !ok {
		return 1
	}
	defer lock.Release()
	if err := override.AddKeep(opts.claudeDir, itemKey); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "marked as keep: %s\n", shown(itemKey))
	// The key is one name, so it holds every copy of that name on every platform.
	for _, row := range r.Rows {
		if override.ItemKey(string(row.Category), row.Name) == itemKey {
			fmt.Fprintf(stdout, "  covers %s: %s\n", row.Platform, shown(row.Path))
		}
	}
	fmt.Fprintf(stdout, "This item will be excluded from prune. Undo: reap keep --remove %s%s\n", scan.ShellArg(shown(itemKey)), sameFolder(opts))
	return 0
}

// resolveKeepKey turns what the user typed into the category-qualified key that
// report.Build actually looks up.
//
// keep used to store args[0] verbatim, so only the exact "category:name" form
// ever matched. A bare name, a typo, or an item that does not exist was written
// to overrides.json and answered with "This item will be excluded from prune"
// while matching nothing. keep is the one command whose whole job is protecting
// an item from prune, so failing silently is the worst thing it can do.
func resolveKeepKey(r *report.Report, arg string) (string, error) {
	want := strings.ToLower(strings.TrimSpace(arg))
	if want == "" {
		return "", fmt.Errorf("empty item name")
	}
	// As typed first: a name can end in a space, and the menu locks such an item.
	for _, row := range r.Rows {
		if typed := strings.ToLower(arg); typed != want && strings.ToLower(row.DiskName()) == typed {
			return override.ItemKey(string(row.Category), row.DiskName()), nil
		}
	}
	seen := map[string]bool{}
	var matches []string
	add := func(key string) {
		if !seen[key] {
			seen[key] = true
			matches = append(matches, key)
		}
	}
	for _, row := range r.Rows {
		// The key is the name on disk, which is what the report reads the keep
		// list by; what is typed is the name as the report shows it.
		key := override.ItemKey(string(row.Category), row.DiskName())
		if key == want || override.ItemKey(string(row.Category), row.Name) == want {
			// Already qualified: keep taking it, so existing scripts still work.
			return key, nil
		}
		name := strings.ToLower(row.Name)
		if name == want {
			add(key)
			continue
		}
		// Namespaced items ("ecc:plan") are commonly referred to by their leaf,
		// the same shorthand findItem accepts for why and mute.
		if i := strings.LastIndexByte(name, ':'); i >= 0 && name[i+1:] == want {
			add(key)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return "", fmt.Errorf("no item named %q in the inventory; run reap to list what is there", arg)
	default:
		return "", fmt.Errorf("%q matches %s; use the full key", arg, strings.Join(matches, ", "))
	}
}
