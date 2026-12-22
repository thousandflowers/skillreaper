package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/thousandflowers/skillreaper/internal/evidence"
)

// daysAgo is noon that many days back, so a test near midnight reads the same.
func daysAgo(n int) time.Time {
	y, m, d := time.Now().AddDate(0, 0, -n).Date()
	return time.Date(y, m, d, 12, 0, 0, 0, time.Local)
}

func date(t time.Time) string { return t.Format(time.DateOnly) }

// windowHome is a home whose skill "mine" ran 20, 10 and 2 days ago, each time
// in a session of its own.
func windowHome(t *testing.T) string {
	t.Helper()
	home := deleteHome(t)
	for _, n := range []int{20, 10, 2} {
		at := daysAgo(n)
		p := filepath.Join(home, ".claude/projects/p", fmt.Sprintf("d%d.jsonl", n))
		mustWriteFile(t, p, fmt.Sprintf(`{"type":"user","sessionId":"d%d","timestamp":%q,"message":{"content":"<command-name>/mine</command-name>"}}`+"\n", n, at.Format(time.RFC3339)))
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

// usesIn runs reap --json with args and returns the uses of "mine", and sessions.
func usesIn(t *testing.T, args ...string) (uses, sessions int) {
	t.Helper()
	code, out := reapRun(append(args, "--json")...)
	var r struct {
		Sessions int
		Rows     []struct {
			Name string
			Uses int
		}
	}
	if err := json.Unmarshal([]byte(out[strings.Index(out, "{"):]), &r); code != 0 || err != nil {
		t.Fatalf("%v: %d %v\n%s", args, code, err, out)
	}
	for _, row := range r.Rows {
		if row.Name == "mine" {
			uses += row.Uses
		}
	}
	return uses, r.Sessions
}

func TestSinceAndUntilNameTheWindow(t *testing.T) {
	windowHome(t)
	// The fixture has one more session, yesterday, that uses nothing.
	cases := []struct {
		name           string
		args           []string
		uses, sessions int
	}{
		{"the default", nil, 3, 4},
		{"since", []string{"--since", date(daysAgo(12))}, 2, 3},
		{"a past window", []string{"--since", date(daysAgo(12)), "--until", date(daysAgo(5))}, 1, 1},
		{"both days are in it", []string{"--since", date(daysAgo(10)), "--until", date(daysAgo(10))}, 1, 1},
		{"until alone is the 30 days up to it", []string{"--until", date(daysAgo(5))}, 2, 2},
		{"an exact time", []string{"--since", daysAgo(10).Add(time.Minute).Format(time.RFC3339)}, 1, 2},
		{"until today is a window still open", []string{"--since", date(daysAgo(12)), "--until", date(time.Now())}, 2, 3},
	}
	for _, c := range cases {
		if uses, sessions := usesIn(t, c.args...); uses != c.uses || sessions != c.sessions {
			t.Errorf("%s: %d uses in %d sessions, want %d in %d", c.name, uses, sessions, c.uses, c.sessions)
		}
	}
}

// A past window reads part of each history. Recorded as read, the rest of it
// would never be counted, and an item in use would one day read as dead.
func TestANamedWindowLeavesTheRecordOfPastUsesAlone(t *testing.T) {
	home := windowHome(t)
	dir := filepath.Join(home, ".claude")
	usesIn(t, "--until", date(daysAgo(15)))
	if uses, _ := usesIn(t); uses != 3 {
		t.Errorf("an ordinary run after a past window counts %d uses, want 3", uses)
	}
	d, err := evidence.LoadChecked(evidence.Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := d.LookupFold("skill", scopedName("claude-code", "mine")); !ok || r.Uses != 3 {
		t.Errorf("the record holds %+v, want 3 uses", r)
	}
}

// The record of past uses knows a use from after the window too, and reap why
// must not say it came before.
func TestWhyInAPastWindowDoesNotSayBefore(t *testing.T) {
	windowHome(t)
	usesIn(t) // fills the record
	_, out := reapRun("why", "mine", "--min-sessions", "0", "--since", date(daysAgo(18)), "--until", date(daysAgo(15)))
	if strings.Contains(out, "before this window") || !strings.Contains(out, "outside this window") {
		t.Errorf("reap why in a past window:\n%s", out)
	}
}

func TestTheReportSaysWhichWindowItRead(t *testing.T) {
	windowHome(t)
	from, to := date(daysAgo(12)), date(daysAgo(5))
	for _, view := range [][]string{{}, {"--md"}, {"--agent"}, {"gap"}, {"by-project"}} {
		if _, out := reapRun(append(view, "--since", from, "--until", to)...); !strings.Contains(out, from+" to "+to) {
			t.Errorf("%v does not name its window:\n%s", view, out)
		}
	}
	if _, out := reapRun("--since", from); !strings.Contains(out, "since "+from) {
		t.Errorf("an open window is not named:\n%s", out)
	}
	// The warning is wrapped, and where depends on how long the home's path is.
	if _, out := reapRun("--since", date(daysAgo(90))); !strings.Contains(strings.Join(strings.Fields(out), " "), "oldest transcript on disk is from "+date(daysAgo(20))) {
		t.Errorf("a window older than the transcripts is not said:\n%s", out)
	}
}

func TestAWindowThatCannotBeReadIsRefused(t *testing.T) {
	windowHome(t)
	past := date(daysAgo(5))
	for want, args := range map[string][]string{
		"give one or the other":             {"--days", "7", "--since", past},
		"--since takes a date":              {"--since", "last week"},
		"--until takes a date":              {"--until", ""},
		"is in the future":                  {"--since", date(daysAgo(-3))},
		"is not before --until":             {"--since", past, "--until", date(daysAgo(9))},
		"more than a century back":          {"--since", "1800-01-01"},
		"reap prune does not take --until":  {"prune", "--yes", "--until", past},
		"reap mute does not take --until":   {"mute", "--all", "--yes", "--until", past},
		"reap delete does not take --until": {"delete", "mine", "--yes", "--until", past},
	} {
		if code, out := reapRun(args...); code != 2 || !strings.Contains(out, want) {
			t.Errorf("%v: exit %d, want 2 and %q\n%s", args, code, want, firstLine(out))
		}
	}
}
