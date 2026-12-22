package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/thousandflowers/skillreaper/internal/platform"
	"github.com/thousandflowers/skillreaper/internal/report"
	"github.com/thousandflowers/skillreaper/internal/scan"
)

// findItem locates the row a named prune or delete acts on. See findRow for how a
// name is read. A name that reaches a removable row means that row, as it always
// did; only a name that reaches nothing else goes on to a plugin's item, a link or
// a shared folder. A server of a config reap cannot edit is not offered at all.
func findItem(r *report.Report, name string) ([]report.Row, error) {
	return findPreferring(r, name, func(row report.Row) bool {
		return row.Category == scan.CatSkill || row.Category == scan.CatAgent ||
			row.Category == scan.CatMCP && (row.Removable || report.IsPluginSource(row.Source))
	})
}

// findMutable is findItem for what has a description to strip: skills and agents.
func findMutable(r *report.Report, name string) ([]report.Row, error) {
	return findPreferring(r, name, func(row report.Row) bool {
		return row.Category == scan.CatSkill || row.Category == scan.CatAgent
	})
}

// findPreferring looks among the removable rows first, then among all of them.
func findPreferring(r *report.Report, name string, eligible func(report.Row) bool) ([]report.Row, error) {
	rows, err := findRow(r, name, func(row report.Row) bool { return row.Removable && eligible(row) })
	if err != nil || len(rows) > 0 {
		return rows, err
	}
	return findRow(r, name, eligible)
}

// findRow reads a typed name: a path to the item, or its invocation key with an
// optional platform and category in front ("codex:skill:plan"), or the bare
// suffix of a namespaced key ("plan" for "ecc:plan"). One name can be several
// items, and which one is not this tool's to guess, so several matches come back
// as an error listing how to name each.
func findRow(r *report.Report, typed string, eligible func(report.Row) bool) ([]report.Row, error) {
	plat, cat, name := splitSelector(typed)
	matches := rowsNamed(r, typed, plat, cat, name, eligible)
	if name != typed {
		// "codex:foo" can be a name in its own right, and not foo in Codex. With
		// both there the two stand side by side, and it is asked which.
		for _, row := range rowsNamed(r, typed, "", "", typed, eligible) {
			if !slices.ContainsFunc(matches, func(m report.Row) bool {
				return m.Platform == row.Platform && m.Category == row.Category && m.Name == row.Name && m.Path == row.Path
			}) {
				matches = append(matches, row)
			}
		}
	}
	if len(matches) < 2 {
		return matches, nil
	}
	if matches[0].Path != "" && !slices.ContainsFunc(matches, func(m report.Row) bool { return m.Path != matches[0].Path }) {
		var scopes []string
		for _, m := range matches {
			if !slices.Contains(scopes, m.Source) {
				scopes = append(scopes, m.Source)
			}
		}
		// A shared folder is listed once per tool reading it, and it is one item.
		if len(scopes) == 1 {
			return matches[:1], nil
		}
		// One file, several scopes: a server for every project and one for a single
		// project are two items under one name and one path.
		return nil, fmt.Errorf("%s is defined %d times in %s (%s); by name reap cannot tell which you mean: choose its row in the menu (reap menu)",
			typed, len(scopes), shown(matches[0].Path), shown(strings.Join(scopes, ", ")))
	}
	lines := make([]string, len(matches))
	for i, m := range matches {
		where := scan.ShellArg(shown(m.Path))
		if m.Category == scan.CatMCP {
			where = "(a server in " + shown(m.Path) + ")"
		}
		lines[i] = fmt.Sprintf("  %s  %s", scan.ShellArg(m.Platform+":"+string(m.Category)+":"+m.Name), where)
	}
	return nil, fmt.Errorf("%s matches %d items; name one of them, by this form or by its path:\n%s", typed, len(matches), strings.Join(lines, "\n"))
}

// rowsNamed is the rows of that platform and category whose name is name, or,
// when none is, whose name ends in it after a namespace.
func rowsNamed(r *report.Report, typed, plat, cat, name string, eligible func(report.Row) bool) []report.Row {
	var exact, leaf []report.Row
	for _, row := range r.Rows {
		if !eligible(row) || (plat != "" && row.Platform != plat) || (cat != "" && string(row.Category) != cat) {
			continue
		}
		switch i := strings.LastIndexByte(row.Name, ':'); {
		// A path names a skill or an agent. A config file's path is every
		// server's in it, and names none of them.
		case row.Path == typed && row.Category != scan.CatMCP, row.Name == name:
			exact = append(exact, row)
		case i >= 0 && row.Name[i+1:] == name:
			leaf = append(leaf, row)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return leaf
}

// splitSelector takes a known platform and a known category off the front of a
// typed name. Anything else stays part of the name.
func splitSelector(typed string) (plat, cat, name string) {
	name = typed
	if head, rest, ok := strings.Cut(name, ":"); ok {
		for _, p := range platform.All() {
			if string(p.ID) == head {
				plat, name = head, rest
				break
			}
		}
	}
	if head, rest, ok := strings.Cut(name, ":"); ok {
		for _, c := range []scan.Category{scan.CatSkill, scan.CatAgent, scan.CatMCP} {
			if string(c) == head {
				cat, name = head, rest
				break
			}
		}
	}
	return plat, cat, name
}

// sameItemOnPlatforms reports rows that differ only in where they live.
func sameItemOnPlatforms(rows []report.Row) bool {
	for _, r := range rows {
		if r.Category != rows[0].Category || r.Name != rows[0].Name {
			return false
		}
	}
	return true
}
