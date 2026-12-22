package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A plugin's version folder can be a 64-character hash, which is the shape the
// redaction net masks in a shown command. The net reads only what is shown: the
// inventory, the verdicts and the match of a mute to its file run on paths and
// names, which keep the hash whole.
func TestAHashInAPluginsVersionFolderChangesNothingButTheShownText(t *testing.T) {
	home := deleteHome(t)
	hash := strings.Repeat("0123456789abcdef", 4)
	root := filepath.Join(home, ".claude", "plugins", "cache", "mkt", "plug", hash)
	for _, s := range []string{"alpha", "beta"} {
		p := filepath.Join(root, "skills", s, "SKILL.md")
		mustWriteFile(t, p, "---\nname: "+s+"\ndescription: a long enough description of "+s+" for the listing\n---\nbody\n")
		backdated(t, p)
	}
	mustWriteFile(t, filepath.Join(root, ".mcp.json"), `{"mcpServers":{"hsrv":{"command":"node","args":["`+root+`/server.js"]}}}`)
	mustWriteFile(t, filepath.Join(home, ".claude", "plugins", "installed_plugins.json"),
		`{"version":2,"plugins":{"plug@mkt":[{"installPath":"`+root+`","installedAt":"2026-01-01T00:00:00Z"}]}}`)
	mustWriteFile(t, filepath.Join(home, ".claude", "settings.json"),
		`{"enabledPlugins":{"plug@mkt":true},"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"node `+root+`/hooks/start.js"}]}]}}`)
	verdictsAfter(t, home) // the sessions every verdict is judged on
	if code, out := reapRun("mute", "plug:alpha", "--yes"); code != 0 {
		t.Fatalf("mute: %d %s", code, out)
	}

	rows := map[string]struct{ verdict, reason, path, source, desc string }{}
	for _, r := range reportRows(t) {
		rows[r.Name] = struct{ verdict, reason, path, source, desc string }{r.Verdict, r.Reason, r.Path, r.Source, r.Description}
	}

	if r := rows["plug:alpha"]; r.reason != "muted" || !strings.Contains(r.path, hash) {
		t.Errorf("the muted skill: %+v, want reason muted and a path with the hash", r)
	}
	if r := rows["plug:beta"]; r.verdict != "REAP" || r.reason != "unused" || r.source != "plugin:plug@mkt" || !strings.Contains(r.path, hash) {
		t.Errorf("the other skill: %+v, want REAP(unused) from plugin:plug@mkt, path with the hash", r)
	}
	if r := rows["SessionStart#0"]; !strings.Contains(r.desc, hash) {
		t.Errorf("the hook's command lost its path: %q", r.desc)
	}
	if _, err := os.Stat(rows["plug:beta"].path); err != nil {
		t.Errorf("the path reported is not the file: %v", err)
	}
}
