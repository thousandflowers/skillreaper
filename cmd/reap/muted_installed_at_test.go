package main

import (
	"os"
	"testing"
	"time"
)

// A muted skill is dated by the last look that found it muted, so an unmute
// starts its grace days. That date is reap's own record, not when the skill
// was installed: shown as InstalledAt, every muted row read as installed at
// the moment of the run.
func TestAMutedSkillShowsTheDateItWasInstalled(t *testing.T) {
	home := deleteHome(t)
	path := putSkill(t, home, "quiet-one")
	verdictsAfter(t, home)
	var before time.Time
	for _, r := range reportRows(t) {
		if r.Name == "quiet-one" {
			before = r.InstalledAt
		}
	}
	if before.IsZero() || time.Since(before) < 24*time.Hour {
		t.Fatalf("fixture: InstalledAt before the mute is %s, want a date long past", before)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if code, out := reapRun("mute", "quiet-one", "--yes"); code != 0 {
		t.Fatalf("mute: %d %s", code, out)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil { // the mute rewrote the file
		t.Fatal(err)
	}

	for range 2 { // the second run reads the record the first one wrote
		for _, r := range reportRows(t) {
			if r.Name != "quiet-one" {
				continue
			}
			if r.Reason != "muted" {
				t.Fatalf("reason %s, want muted", r.Reason)
			}
			if !r.InstalledAt.Equal(before) {
				t.Errorf("InstalledAt = %s, want %s, the date it had before the mute", r.InstalledAt.Format(time.RFC3339), before.Format(time.RFC3339))
			}
		}
	}
}
