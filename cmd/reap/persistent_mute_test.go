package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thousandflowers/skillreaper/internal/hook"
)

// installPluginVersion writes plugin plug@mkt at version ver, with two skills,
// and registers it as the installed one, the way an update leaves it.
func installPluginVersion(t *testing.T, home, ver string, backdate bool) string {
	t.Helper()
	root := filepath.Join(home, ".claude", "plugins", "cache", "mkt", "plug", ver)
	for _, s := range []string{"alpha", "beta"} {
		p := filepath.Join(root, "skills", s, "SKILL.md")
		mustWriteFile(t, p, "---\nname: "+s+"\ndescription: a long enough description of what "+s+" does, for the listing\n---\nbody\n")
		if backdate {
			backdated(t, p)
		}
	}
	mustWriteFile(t, filepath.Join(home, ".claude", "plugins", "installed_plugins.json"),
		`{"version":2,"plugins":{"plug@mkt":[{"installPath":"`+root+`","installedAt":"2026-01-01T00:00:00Z"}]}}`)
	mustWriteFile(t, filepath.Join(home, ".claude", "settings.json"), `{"enabledPlugins":{"plug@mkt":true}}`)
	return root
}

func verdictOf(t *testing.T, name string) (verdict, reason string, lost bool) {
	t.Helper()
	for _, r := range reportRows(t) {
		if r.Name == name {
			return r.Verdict, r.Reason, r.MuteLost
		}
	}
	t.Fatalf("no row %s", name)
	return
}

// A plugin update puts a new version folder beside the old one and drops the
// old: the description a mute stripped is back, at a path reap never muted.
// It used to read as a fresh install inside its grace days, out of reach of
// reap mute --all, with the stale entry still listed as muted. Now it is a
// MUTE proposal of its own reason, named in the report and in a group of its
// own in mute --all's question, and re-muted only when the user says yes.
func TestAMuteAPluginUpdateUndidIsProposedAgain(t *testing.T) {
	home := deleteHome(t)
	v1 := installPluginVersion(t, home, "1.0.0", true)
	verdictsAfter(t, home)
	if code, out := reapRun("mute", "plug:alpha", "--yes"); code != 0 {
		t.Fatalf("mute: %d %s", code, out)
	}
	if err := os.RemoveAll(v1); err != nil {
		t.Fatal(err)
	}
	installPluginVersion(t, home, "1.0.1", false)

	if v, r, lost := verdictOf(t, "plug:alpha"); v != "MUTE" || r != "mute-lost" || !lost {
		t.Errorf("after the update: %s(%s) lost=%v, want MUTE(mute-lost) lost=true", v, r, lost)
	}
	if _, r, lost := verdictOf(t, "plug:beta"); r == "mute-lost" || lost {
		t.Errorf("a skill never muted reads as a lost mute: %s", r)
	}
	if _, out := reapRun("--no-color"); !strings.Contains(out, "1 mute undone by a plugin update") || !strings.Contains(out, "reap mute --all") {
		t.Errorf("the report does not say a mute was undone:\n%s", out)
	}
	if _, out := reapRun("unmute"); !strings.Contains(out, "plug:alpha") || !strings.Contains(out, "lost after a plugin update") {
		t.Errorf("reap unmute lists the old entry as if it still held:\n%s", out)
	}

	if _, out := reapRun("why", "plug:alpha"); !strings.Contains(out, "brought its description back") {
		t.Errorf("reap why does not say what happened:\n%s", out)
	}
	if _, out := reapRun("nudge"); !strings.Contains(out, "1 mute undone by a plugin update") {
		t.Errorf("the nudge does not name the undone mute:\n%s", out)
	}

	// Asked, and not answered: the plan names the group, and nothing changes.
	_, out := reapRun("mute", "--all")
	group := strings.Index(out, "re-mute after plugin update")
	if group < 0 || !strings.Contains(out[group:], "plug:alpha") || !strings.Contains(out, "brought the description back") {
		t.Errorf("mute --all does not list the undone mute in its own group:\n%s", out)
	}
	if _, r, _ := verdictOf(t, "plug:alpha"); r != "mute-lost" {
		t.Errorf("an unanswered question muted it: reason %s", r)
	}

	if code, out := reapRun("mute", "--all", "--yes"); code != 0 {
		t.Fatalf("mute --all --yes: %d %s", code, out)
	}
	if v, r, lost := verdictOf(t, "plug:alpha"); r != "muted" || lost {
		t.Errorf("after re-muting: %s(%s) lost=%v, want muted", v, r, lost)
	}
	if _, out := reapRun("unmute"); strings.Count(out, "plug:alpha") != 1 || strings.Contains(out, "lost after a plugin update") {
		t.Errorf("after re-muting, the list should hold plug:alpha once and no lost entry:\n%s", out)
	}
}

// The weekly nudge names what an update undid, apart from what is new to mute.
func TestTheNudgeNamesMutesAnUpdateUndid(t *testing.T) {
	got := nudgeText(0, 2, 2, hook.NudgeState{})
	if !strings.Contains(got, "2 mutes undone by a plugin update") || !strings.Contains(got, "reap mute --all") {
		t.Errorf("nudge: %q", got)
	}
	if got := nudgeText(0, 1, 1, hook.NudgeState{}); !strings.Contains(got, "1 mute undone by a plugin update: `reap mute --all` re-applies it.") {
		t.Errorf("nudge for one: %q", got)
	}
	if got := nudgeText(3, 0, 0, hook.NudgeState{}); strings.Contains(got, "plugin update") {
		t.Errorf("nudge with nothing undone: %q", got)
	}
}

// Two mutes undone read in the plural everywhere they are counted.
func TestTwoMutesAnUpdateUndidReadInThePlural(t *testing.T) {
	home := deleteHome(t)
	v1 := installPluginVersion(t, home, "1.0.0", true)
	verdictsAfter(t, home)
	for _, name := range []string{"plug:alpha", "plug:beta"} {
		if code, out := reapRun("mute", name, "--yes"); code != 0 {
			t.Fatalf("mute %s: %d %s", name, code, out)
		}
	}
	if err := os.RemoveAll(v1); err != nil {
		t.Fatal(err)
	}
	installPluginVersion(t, home, "1.0.1", false)

	if _, out := reapRun("--no-color"); !strings.Contains(out, "2 mutes undone by a plugin update · reap mute --all re-applies them") {
		t.Errorf("report:\n%s", out)
	}
	if _, out := reapRun("mute", "--all"); !strings.Contains(out, "an update brought the descriptions back") {
		t.Errorf("mute --all:\n%s", out)
	}
}
