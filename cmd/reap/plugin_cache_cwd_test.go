package main

import (
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// A session can run with its cwd inside a folder where an agent unpacks the
// plugins or extensions it installs, such as Claude Code's plugins/cache. The
// CLAUDE.md there is the plugin author's note to contributors, not the user's
// memory: the skills it names were held at KEEP(claude-md-ref) though nothing
// the user wrote names them. The same file in a real project the user works
// in still protects them.
func TestAPluginInstallFoldersCLAUDEmdProtectsNothing(t *testing.T) {
	home := deleteHome(t)
	installFolders := []string{
		".claude/plugins/cache/vendor/plug/655b7d9c5431", // Claude Code
		".codex/.tmp/plugins/plugins/some-plugin",        // Codex CLI
		".cache/opencode/node_modules/some-plugin",       // OpenCode, npm plugins
		".config/opencode/plugins/some-plugin",           // OpenCode, local plugins
		".gemini/extensions/some-extension",              // Gemini CLI
		".cursor/extensions/some-extension",              // Cursor
		".hermes/desktop-plugins/some-plugin",            // Hermes
	}
	at := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	session := func(id, cwd string) string {
		return `{"type":"user","sessionId":"` + id + `","timestamp":"` + at + `","cwd":"` + cwd + `","message":{"content":"hi"}}`
	}
	var sessions []string
	for i, rel := range installFolders {
		name := "zzqx-plugin-note-" + strconv.Itoa(i)
		putSkill(t, home, name)
		dir := filepath.Join(home, rel)
		mustWriteFile(t, filepath.Join(dir, "CLAUDE.md"), "- `/"+name+"` → `"+name+"`\n")
		sessions = append(sessions, session("inplugin"+strconv.Itoa(i), dir))
	}
	putSkill(t, home, "zzqx-from-project")
	project := filepath.Join(home, "work", "repo")
	mustWriteFile(t, filepath.Join(project, "CLAUDE.md"), "Use `zzqx-from-project` before a release.\n")
	sessions = append(sessions, session("inproject", project))

	verdict, reason := verdictsAfter(t, home, sessions...)

	for i, rel := range installFolders {
		name := "zzqx-plugin-note-" + strconv.Itoa(i)
		if got := verdict[name] + "(" + reason[name] + ")"; got != "REAP(unused)" {
			t.Errorf("a skill named only in %s: %s, want REAP(unused)", rel, got)
		}
	}
	if got := verdict["zzqx-from-project"] + "(" + reason["zzqx-from-project"] + ")"; got != "KEEP(claude-md-ref)" {
		t.Errorf("a skill named in a project's CLAUDE.md: %s, want KEEP(claude-md-ref)", got)
	}
}
