package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/thousandflowers/skillreaper/internal/banner"
	"github.com/thousandflowers/skillreaper/internal/hook"
	"github.com/thousandflowers/skillreaper/internal/platform"
	"github.com/thousandflowers/skillreaper/internal/report"
	"github.com/thousandflowers/skillreaper/internal/scan"
	"github.com/thousandflowers/skillreaper/internal/usage"
)

func TestStateCommandsRequireClaudeDir(t *testing.T) {
	// With no Claude dir resolved, filepath.Join("", ...) yields a relative
	// path that writes into the cwd. State-mutating commands must fail loudly
	// instead of polluting the working directory.
	dir := t.TempDir()
	t.Chdir(dir)
	var out, errb bytes.Buffer
	if code := cmdInstallHook(options{claudeDir: ""}, &out, &errb); code == 0 {
		t.Error("install-hook with no claude dir should fail, not write to cwd")
	}
	if !strings.Contains(strings.ToLower(errb.String()), "claude") {
		t.Errorf("expected a clear error mentioning the claude dir, got %q", errb.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "settings.json")); !os.IsNotExist(err) {
		t.Error("install-hook polluted the cwd with settings.json")
	}

	out.Reset()
	errb.Reset()
	if code := cmdPrune(options{claudeDir: ""}, nil, strings.NewReader(""), &out, &errb); code == 0 {
		t.Error("prune with no claude dir should fail, not write to cwd")
	}
	if _, err := os.Stat(filepath.Join(dir, "reaped")); !os.IsNotExist(err) {
		t.Error("prune polluted the cwd with reaped/")
	}
}

// buildFixture creates a minimal but complete fake installation:
// a used skill, a dead skill, a dead MCP server, and one transcript.
// backdated gives a skill or agent file a date well before any window, as an
// item someone has had for a while: reap dates your own items by their file.
func backdated(t *testing.T, path string) {
	t.Helper()
	if !strings.HasSuffix(path, "SKILL.md") && !strings.Contains(filepath.ToSlash(path), "/agents/") {
		return
	}
	old := time.Now().AddDate(-1, 0, 0)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

func buildFixture(t *testing.T) (claudeDir, claudeJSON string) {
	t.Helper()
	root := t.TempDir()
	claudeDir = filepath.Join(root, ".claude")
	claudeJSON = filepath.Join(root, ".claude.json")

	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		backdated(t, path)
	}

	write(filepath.Join(claudeDir, "skills", "usedskill", "SKILL.md"),
		"---\nname: usedskill\ndescription: I am used\n---\nbody")
	write(filepath.Join(claudeDir, "skills", "deadskill", "SKILL.md"),
		"---\nname: deadskill\ndescription: I am never used\n---\nbody")
	write(claudeJSON, `{"mcpServers":{"deadsrv":{"command":"uvx","args":["deadsrv"]}}}`)
	write(filepath.Join(claudeDir, "CLAUDE.md"), "global prose")

	// One transcript with a usedskill invocation.
	write(filepath.Join(claudeDir, "projects", "p1", "s1.jsonl"),
		`{"type":"assistant","timestamp":"`+time.Now().Add(-24*time.Hour).UTC().Format(time.RFC3339)+`","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"usedskill"}}]}}`+"\n")
	return claudeDir, claudeJSON
}

func TestMuteNamedAgent(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	agent := filepath.Join(claudeDir, "agents", "myagent.md")
	if err := os.MkdirAll(filepath.Dir(agent), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agent, []byte("---\nname: myagent\ndescription: an agent description\n---\nbody"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code := run([]string{"mute", "--yes", "--claude-dir", claudeDir, "--claude-json", claudeJSON, "myagent"},
		strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("mute agent exit = %d, stderr: %s", code, errOut.String())
	}
	b, _ := os.ReadFile(agent)
	if strings.Contains(string(b), "description:") {
		t.Errorf("named agent was not muted: %s", b)
	}
}

func TestMuteBareAbortsOnDecline(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	dead := filepath.Join(claudeDir, "skills", "deadskill", "SKILL.md")
	var out, errOut bytes.Buffer
	// Bare `reap mute` must prompt; answering no leaves files untouched.
	code := run([]string{"mute", "--claude-dir", claudeDir, "--claude-json", claudeJSON, "--min-sessions", "1"},
		strings.NewReader("n\n"), &out, &errOut)
	if code != exitNotDone {
		t.Fatalf("exit = %d, stderr: %s", code, errOut.String())
	}
	b, _ := os.ReadFile(dead)
	if !strings.Contains(string(b), "description:") {
		t.Errorf("declined bulk mute still stripped the description: %s", b)
	}
	if !strings.Contains(out.String(), "aborted") {
		t.Errorf("expected an abort message, got: %s", out.String())
	}
}

func TestMuteBareProceedsOnYes(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	dead := filepath.Join(claudeDir, "skills", "deadskill", "SKILL.md")
	var out, errOut bytes.Buffer
	code := run([]string{"mute", "--claude-dir", claudeDir, "--claude-json", claudeJSON, "--min-sessions", "1"},
		strings.NewReader("y\n"), &out, &errOut)
	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut.String())
	}
	b, _ := os.ReadFile(dead)
	if strings.Contains(string(b), "description:") {
		t.Errorf("confirmed bulk mute did not strip the description: %s", b)
	}
}

func TestRunReport(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	var out, errOut bytes.Buffer

	code := run([]string{
		"--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--days", "30", "--min-sessions", "1",
	}, strings.NewReader(""), &out, &errOut)

	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut.String())
	}
	for _, want := range []string{"usedskill", "deadskill", "deadsrv", "REAP", "KEEP"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q", want)
		}
	}
}

func TestRunReportJSON(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	var out, errOut bytes.Buffer

	code := run([]string{
		"--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1", "--json",
	}, strings.NewReader(""), &out, &errOut)

	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	var decoded map[string]any
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatalf("invalid JSON output: %v", err)
	}
}

func TestRunReportOverlongTranscriptHoldsAbsenceDecisionsAtReview(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	transcript := filepath.Join(claudeDir, "projects", "p1", "s1.jsonl")
	overlong := `{"type":"assistant","timestamp":"` + time.Now().Add(-24*time.Hour).UTC().Format(time.RFC3339) + `","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"missedskill"}}],"pad":"` +
		strings.Repeat("x", 10*1024*1024+1) + `"}}`
	f, err := os.OpenFile(transcript, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(overlong + "\n"); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := run([]string{
		"--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1", "--json",
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut.String())
	}

	var r report.Report
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatalf("invalid JSON output: %v", err)
	}
	if r.MalformedLines != 1 {
		t.Errorf("MalformedLines = %d, want 1", r.MalformedLines)
	}
	byName := map[string]report.Row{}
	for _, row := range r.Rows {
		byName[row.Name] = row
	}
	if row := byName["usedskill"]; row.Verdict != report.VerdictKeep {
		t.Errorf("usedskill verdict = %s(%s), want KEEP from positive evidence", row.Verdict, row.Reason)
	}
	if row := byName["deadskill"]; row.Verdict != report.VerdictReview || row.Reason != report.ReasonNoEvidence {
		t.Errorf("deadskill verdict = %s(%s), want REVIEW(%s)", row.Verdict, row.Reason, report.ReasonNoEvidence)
	}
	foundIncomplete := false
	for _, w := range r.Warnings {
		if strings.Contains(w.Msg, "incomplete") {
			foundIncomplete = true
			break
		}
	}
	if !foundIncomplete {
		t.Errorf("expected incomplete-evidence warning, got %+v", r.Warnings)
	}
}

func TestFindItemRejectsAmbiguousSuffixMatch(t *testing.T) {
	r := &report.Report{Rows: []report.Row{
		{Item: scan.Item{Category: scan.CatSkill, Name: "one:plan", Removable: true}},
		{Item: scan.Item{Category: scan.CatSkill, Name: "two:plan", Removable: true}},
	}}
	if rows, err := findItem(r, "plan"); err == nil {
		t.Fatalf("ambiguous suffix match should not select an arbitrary item: %+v", rows)
	}
}

func TestFindItemAllowsUniqueSuffixMatch(t *testing.T) {
	r := &report.Report{Rows: []report.Row{
		{Item: scan.Item{Category: scan.CatSkill, Name: "one:plan", Removable: true}},
		{Item: scan.Item{Category: scan.CatSkill, Name: "two:build", Removable: true}},
	}}
	rows, err := findItem(r, "plan")
	if err != nil || len(rows) != 1 || rows[0].Name != "one:plan" {
		t.Fatalf("unique suffix match = %+v, %v; want one:plan", rows, err)
	}
}

func TestRunMissingDir(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run([]string{"--claude-dir", "/nonexistent/nope"},
		strings.NewReader(""), &out, &errOut)
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "no Claude Code installation") {
		t.Errorf("stderr = %q", errOut.String())
	}
}

func TestRunPruneAndRestore(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	var out, errOut bytes.Buffer

	code := run([]string{
		"prune", "--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1", "--yes",
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("prune exit = %d, stderr: %s", code, errOut.String())
	}

	// deadskill moved to quarantine; usedskill untouched.
	if _, err := os.Stat(filepath.Join(claudeDir, "skills", "deadskill")); !os.IsNotExist(err) {
		t.Error("deadskill should be quarantined")
	}
	if _, err := os.Stat(filepath.Join(claudeDir, "skills", "usedskill", "SKILL.md")); err != nil {
		t.Error("usedskill should survive")
	}

	// deadsrv removed from config.
	b, _ := os.ReadFile(claudeJSON)
	if strings.Contains(string(b), "deadsrv") {
		t.Error("deadsrv should be removed from config")
	}

	// Restore everything.
	out.Reset()
	code = run([]string{"restore", "--all", "--yes", "--claude-dir", claudeDir},
		strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("restore exit = %d, stderr: %s", code, errOut.String())
	}
	if _, err := os.Stat(filepath.Join(claudeDir, "skills", "deadskill", "SKILL.md")); err != nil {
		t.Error("deadskill not restored")
	}
	b, _ = os.ReadFile(claudeJSON)
	if !strings.Contains(string(b), "deadsrv") {
		t.Error("deadsrv not restored")
	}
}

func TestRunPruneJSONEmitsValidJSON(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	var out, errOut bytes.Buffer

	// No --yes: the plan, and nothing touched. A prompt here would be
	// unanswerable on a stream headed for jq, so there must not be one.
	code := run([]string{
		"prune", "--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1", "--json",
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut.String())
	}

	var plan struct {
		Candidates []struct {
			Category string `json:"category"`
			Name     string `json:"name"`
			Tokens   int    `json:"tokens"`
		} `json:"candidates"`
		TotalTokens int  `json:"total_tokens"`
		Applied     bool `json:"applied"`
		Pruned      []struct {
			ID string `json:"id"`
		} `json:"pruned"`
	}
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatalf("prune --json did not emit JSON: %v\noutput:\n%s", err, out.String())
	}
	if len(plan.Candidates) == 0 {
		t.Error("plan lists no candidates")
	}
	if plan.Applied {
		t.Error("applied must be false without --yes")
	}
	if len(plan.Pruned) != 0 {
		t.Error("nothing may be pruned without --yes")
	}
	if plan.TotalTokens <= 0 {
		t.Error("total_tokens should sum the candidates")
	}
	if strings.Contains(out.String(), "[y/N]") || strings.Contains(out.String(), "🧹") {
		t.Error("the human plan leaked into the JSON stream")
	}
	if _, err := os.Stat(filepath.Join(claudeDir, "skills", "deadskill", "SKILL.md")); err != nil {
		t.Error("a plan must not move anything")
	}

	// With --yes it acts, and still emits one JSON document.
	out.Reset()
	code = run([]string{
		"prune", "--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1", "--json", "--yes",
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut.String())
	}
	plan.Applied = false
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatalf("prune --json --yes did not emit JSON: %v\noutput:\n%s", err, out.String())
	}
	if !plan.Applied {
		t.Error("applied must be true after --yes")
	}
	if len(plan.Pruned) == 0 {
		t.Error("pruned should list what moved")
	}
	if _, err := os.Stat(filepath.Join(claudeDir, "skills", "deadskill")); !os.IsNotExist(err) {
		t.Error("deadskill should be quarantined")
	}
}

func TestRunPruneQuietPrintsNothing(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	var out, errOut bytes.Buffer

	// Without --yes: nothing on stdout and nothing moved, and it says so where a
	// script looks: exit 3, "not done", and one line on stderr. It used to exit
	// 0, and a script took that for a prune.
	code := run([]string{
		"prune", "--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1", "--quiet",
	}, strings.NewReader(""), &out, &errOut)
	if code != exitNotDone || !strings.Contains(errOut.String(), "nothing done: --quiet needs --yes") {
		t.Fatalf("exit = %d, stderr: %s", code, errOut.String())
	}
	errOut.Reset()
	if out.Len() != 0 {
		t.Errorf("--quiet wrote %d bytes to stdout:\n%s", out.Len(), out.String())
	}
	if _, err := os.Stat(filepath.Join(claudeDir, "skills", "deadskill", "SKILL.md")); err != nil {
		t.Error("--quiet without --yes must not move anything")
	}

	// With --yes: still silent, but it acts.
	code = run([]string{
		"prune", "--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1", "--quiet", "--yes",
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut.String())
	}
	if out.Len() != 0 {
		t.Errorf("--quiet --yes wrote %d bytes to stdout:\n%s", out.Len(), out.String())
	}
	if _, err := os.Stat(filepath.Join(claudeDir, "skills", "deadskill")); !os.IsNotExist(err) {
		t.Error("deadskill should be quarantined")
	}
}

func TestRunPruneInteractiveAbort(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	var out, errOut bytes.Buffer

	code := run([]string{
		"prune", "--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1",
	}, strings.NewReader("n\n"), &out, &errOut)
	if code != exitNotDone {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(out.String(), "aborted") {
		t.Error("empty selection should abort")
	}
	if _, err := os.Stat(filepath.Join(claudeDir, "skills", "deadskill", "SKILL.md")); err != nil {
		t.Error("abort must not touch files")
	}
}

func TestRunHelp(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"-h"}} {
		t.Run(args[0], func(t *testing.T) {
			var out, errOut bytes.Buffer
			if code := run(args, strings.NewReader(""), &out, &errOut); code != 0 {
				t.Errorf("exit = %d, want 0 (help is not a usage error)", code)
			}
		})
	}
}

func TestRunVersion(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "subcommand", args: []string{"version"}},
		{name: "long flag", args: []string{"--version"}},
		{name: "short flag", args: []string{"-v"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			if code := run(tt.args, strings.NewReader(""), &out, &errOut); code != 0 {
				t.Fatalf("exit = %d, stderr = %q", code, errOut.String())
			}
			if got, want := out.String(), "reap "+version()+"\n"; got != want {
				t.Errorf("version output = %q, want %q", got, want)
			}
			if got := errOut.String(); got != "" {
				t.Errorf("stderr = %q, want empty", got)
			}
		})
	}
}

func TestRunKeep(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	var out, errOut bytes.Buffer

	code := run([]string{
		"keep", "--claude-dir", claudeDir, "--claude-json", claudeJSON, "skill:deadskill",
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("keep exit = %d, stderr: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "marked as keep") {
		t.Errorf("output = %q", out.String())
	}

	out.Reset()
	code = run([]string{
		"--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1",
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("report exit = %d", code)
	}
	// The text report no longer repeats "VERDICT · reason" on every row — the
	// verdict names its own group and the reason sits in the NOTE column, so a
	// group of 289 rows stopped printing the same two words 289 times. The
	// claim under test is unchanged: deadskill is held at KEEP because the
	// user kept it. It is now read off the row rather than out of a joined
	// string.
	if !strings.Contains(out.String(), "KEEP") {
		t.Errorf("deadskill should have KEEP verdict, got: %s", out.String())
	}
	var row string
	for _, l := range strings.Split(out.String(), "\n") {
		if strings.Contains(l, "deadskill") {
			row = l
			break
		}
	}
	if row == "" {
		t.Fatalf("no deadskill row in report: %s", out.String())
	}
	if !strings.HasPrefix(strings.TrimSpace(row), "=") {
		t.Errorf("deadskill row should carry the KEEP glyph, got %q", row)
	}
	if !strings.Contains(row, "keep") {
		t.Errorf("deadskill row should give the keep reason, got %q", row)
	}
}

func TestRunKeepList(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	var discard bytes.Buffer
	_ = run([]string{
		"keep", "--claude-dir", claudeDir, "--claude-json", claudeJSON, "skill:deadskill",
	}, strings.NewReader(""), &discard, &discard)

	var out, errOut bytes.Buffer
	code := run([]string{
		"keep", "--list", "--claude-dir", claudeDir, "--claude-json", claudeJSON,
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("keep --list exit = %d", code)
	}
	if !strings.Contains(out.String(), "skill:deadskill") {
		t.Errorf("list output = %q", out.String())
	}
}

func TestRunPruneSkipsKept(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)

	var discard bytes.Buffer
	_ = run([]string{
		"keep", "--claude-dir", claudeDir, "--claude-json", claudeJSON, "skill:deadskill",
	}, strings.NewReader(""), &discard, &discard)

	var out, errOut bytes.Buffer
	_ = run([]string{
		"prune", "--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1", "--yes",
	}, strings.NewReader(""), &out, &errOut)
	if strings.Contains(out.String(), "deadskill") {
		t.Errorf("kept skill deadskill should not be pruned, got: %s", out.String())
	}
}

func TestRunMuteUnmute(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	skill := filepath.Join(claudeDir, "skills", "usedskill", "SKILL.md")
	var out, errOut bytes.Buffer

	code := run([]string{
		"mute", "--yes", "--claude-dir", claudeDir, "--claude-json", claudeJSON, "usedskill",
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("mute exit = %d, stderr: %s", code, errOut.String())
	}
	b, _ := os.ReadFile(skill)
	if strings.Contains(string(b), "description:") {
		t.Errorf("muted skill still has a description: %s", b)
	}

	out.Reset()
	code = run([]string{"unmute", "--claude-dir", claudeDir, "usedskill"},
		strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("unmute exit = %d, stderr: %s", code, errOut.String())
	}
	b, _ = os.ReadFile(skill)
	if !strings.Contains(string(b), "description:") {
		t.Errorf("unmute did not restore the description: %s", b)
	}
}

// TestRunMuteFlagOrdering guards the parser bug where flags placed after the
// subcommand's positional argument (or a flag placed before the subcommand)
// were silently dropped, so mute ran against the default ~/.claude instead of
// the fixture and reported "no skill found".
func TestRunMuteFlagOrdering(t *testing.T) {
	hasDesc := func(t *testing.T, path string) bool {
		t.Helper()
		b, _ := os.ReadFile(path)
		return strings.Contains(string(b), "description:")
	}

	t.Run("flags after positional", func(t *testing.T) {
		claudeDir, claudeJSON := buildFixture(t)
		skill := filepath.Join(claudeDir, "skills", "usedskill", "SKILL.md")
		var out, errOut bytes.Buffer
		code := run([]string{
			"mute", "usedskill", "--yes",
			"--claude-dir", claudeDir, "--claude-json", claudeJSON, "--no-nudge",
		}, strings.NewReader(""), &out, &errOut)
		if code != 0 {
			t.Fatalf("mute exit = %d, stderr: %s", code, errOut.String())
		}
		if hasDesc(t, skill) {
			t.Errorf("description not stripped — flags after positional were dropped")
		}
	})

	t.Run("flag before subcommand", func(t *testing.T) {
		claudeDir, claudeJSON := buildFixture(t)
		skill := filepath.Join(claudeDir, "skills", "deadskill", "SKILL.md")
		var out, errOut bytes.Buffer
		code := run([]string{
			"--claude-dir", claudeDir, "--claude-json", claudeJSON, "--no-nudge",
			"mute", "deadskill", "--yes",
		}, strings.NewReader(""), &out, &errOut)
		if code != 0 {
			t.Fatalf("mute exit = %d, stderr: %s", code, errOut.String())
		}
		if hasDesc(t, skill) {
			t.Errorf("description not stripped — leading flag hid the subcommand")
		}
	})
}

func TestRunInstallUninstallHook(t *testing.T) {
	claudeDir, _ := buildFixture(t)
	settings := filepath.Join(claudeDir, "settings.json")
	var out, errOut bytes.Buffer

	if code := run([]string{"install-hook", "--claude-dir", claudeDir},
		strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("install-hook exit = %d, stderr: %s", code, errOut.String())
	}
	b, _ := os.ReadFile(settings)
	if !strings.Contains(string(b), "SessionStart") {
		t.Errorf("settings.json missing the hook: %s", b)
	}

	out.Reset()
	if code := run([]string{"uninstall-hook", "--claude-dir", claudeDir},
		strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("uninstall-hook exit = %d", code)
	}
	b, _ = os.ReadFile(settings)
	if strings.Contains(string(b), "skillreaper-weekly-nudge") {
		t.Errorf("uninstall left the nudge hook: %s", b)
	}
}

func TestRunInstallHookDryRun(t *testing.T) {
	claudeDir, _ := buildFixture(t)
	var out, errOut bytes.Buffer

	if code := run([]string{"install-hook", "--dry-run", "--claude-dir", claudeDir},
		strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(out.String(), "dry-run") {
		t.Errorf("expected dry-run output, got: %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(claudeDir, "settings.json")); !os.IsNotExist(err) {
		t.Error("dry-run must not write settings.json")
	}
}

func TestRunByProjectAndManifest(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	var out, errOut bytes.Buffer

	if code := run([]string{
		"by-project", "--claude-dir", claudeDir, "--claude-json", claudeJSON, "--min-sessions", "1",
	}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("by-project exit = %d, stderr: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "skills by project") {
		t.Errorf("by-project output: %s", out.String())
	}

	out.Reset()
	if code := run([]string{
		"manifest", "--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--claude-version", "9.9", "usedskill",
	}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("manifest exit = %d, stderr: %s", code, errOut.String())
	}
	for _, want := range []string{"skillreaper manifest", "usedskill", "9.9", "Tool surface"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("manifest output missing %q: %s", want, out.String())
		}
	}
}

func TestRunWhy(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	var out, errOut bytes.Buffer

	// REAP item, text output.
	code := run([]string{
		"why", "--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1", "skill:deadskill",
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("why exit = %d, stderr: %s", code, errOut.String())
	}
	for _, want := range []string{"REAP", "verdict", "zero uses", "reap prune"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("why text missing %q: %s", want, out.String())
		}
	}

	// Bare name, JSON output.
	out.Reset()
	code = run([]string{
		"why", "--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1", "--json", "deadskill",
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("why --json exit = %d, stderr: %s", code, errOut.String())
	}
	var e map[string]any
	if err := json.Unmarshal(out.Bytes(), &e); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if e["verdict"] != "REAP" {
		t.Errorf("verdict = %v, want REAP", e["verdict"])
	}
	if strings.Contains(out.String(), "\x1b[") {
		t.Error("JSON output must not contain ANSI color codes")
	}

	// Used item → KEEP.
	out.Reset()
	code = run([]string{
		"why", "--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1", "usedskill",
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("why usedskill exit = %d", code)
	}
	if !strings.Contains(out.String(), "KEEP") {
		t.Errorf("usedskill should be KEEP: %s", out.String())
	}

	// Unknown item → error exit.
	out.Reset()
	code = run([]string{
		"why", "--claude-dir", claudeDir, "--claude-json", claudeJSON, "nope-nope",
	}, strings.NewReader(""), &out, &errOut)
	if code != 1 {
		t.Errorf("unknown item exit = %d, want 1", code)
	}
}

func TestRunGap(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	var out, errOut bytes.Buffer

	code := run([]string{
		"gap",
		"--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--days", "30", "--min-sessions", "1",
	}, strings.NewReader(""), &out, &errOut)

	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut.String())
	}
	for _, want := range []string{"loaded vs fired", "skills", "total"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("gap output missing %q", want)
		}
	}
}

// buildStarCtaFixture extends buildFixture with a heavy dead skill so
// DeadTokensPerSession ≥ MinStarCtaTokens (200), triggering the star-CTA.
func buildStarCtaFixture(t *testing.T) (claudeDir, claudeJSON string) {
	t.Helper()
	claudeDir, claudeJSON = buildFixture(t)
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// DescChars = len("heavyskill") + len(desc) => need ≥ 740 for ≥200 tok.
	// 20× "this is a very heavy skill description " = 720; +deadskill's ~7
	// tok gives 205 total → above MinStarCtaTokens.
	desc := strings.Repeat("this is a very heavy skill description ", 20)
	write(filepath.Join(claudeDir, "skills", "heavyskill", "SKILL.md"),
		"---\nname: heavyskill\ndescription: "+desc+"\n---\nbody")
	return claudeDir, claudeJSON
}

func TestTryShowStarCta_ShowsOnSufficientSavings(t *testing.T) {
	claudeDir, _ := buildStarCtaFixture(t)
	var buf bytes.Buffer
	r := &report.Report{DeadTokensPerSession: 250}

	tryShowStarCta(options{claudeDir: claudeDir}, &buf, r, true)
	if !strings.Contains(buf.String(), "github.com/thousandflowers/skillreaper") {
		t.Error("CTA should show with color=true and DeadTokensPerSession ≥ 200")
	}
}

func TestTryShowStarCta_NoColorSuppresses(t *testing.T) {
	var buf bytes.Buffer
	r := &report.Report{DeadTokensPerSession: 250}

	tryShowStarCta(options{}, &buf, r, false)
	if strings.Contains(buf.String(), "github.com/thousandflowers/skillreaper") {
		t.Error("CTA should not show with color=false")
	}
}

func TestTryShowStarCta_NoNudgeFlagSuppresses(t *testing.T) {
	var buf bytes.Buffer
	r := &report.Report{DeadTokensPerSession: 250}

	tryShowStarCta(options{noNudge: true}, &buf, r, true)
	if strings.Contains(buf.String(), "github.com/thousandflowers/skillreaper") {
		t.Error("CTA should not show with --no-nudge")
	}
}

func TestTryShowStarCta_JSONModeSuppresses(t *testing.T) {
	var buf bytes.Buffer
	r := &report.Report{DeadTokensPerSession: 250}

	tryShowStarCta(options{asJSON: true}, &buf, r, true)
	if strings.Contains(buf.String(), "github.com/thousandflowers/skillreaper") {
		t.Error("CTA should not show in JSON mode")
	}
}

func TestTryShowStarCta_MarkdownModeSuppresses(t *testing.T) {
	var buf bytes.Buffer
	r := &report.Report{DeadTokensPerSession: 250}

	tryShowStarCta(options{asMarkdown: true}, &buf, r, true)
	if strings.Contains(buf.String(), "github.com/thousandflowers/skillreaper") {
		t.Error("CTA should not show in Markdown mode")
	}
}

func TestTryShowStarCta_InsufficientTokensSuppresses(t *testing.T) {
	claudeDir, _ := buildStarCtaFixture(t)
	var buf bytes.Buffer
	r := &report.Report{DeadTokensPerSession: 10} // below MinStarCtaTokens

	tryShowStarCta(options{claudeDir: claudeDir}, &buf, r, true)
	if strings.Contains(buf.String(), "github.com/thousandflowers/skillreaper") {
		t.Error("CTA should not show with insufficient dead tokens")
	}
}

func TestTryShowStarCta_ThrottleSuppresses(t *testing.T) {
	claudeDir, _ := buildStarCtaFixture(t)
	var buf bytes.Buffer
	r := &report.Report{DeadTokensPerSession: 250}

	// Seed nudge state with a recent CTA (now = throttled).
	st := hook.NudgeState{LastStarCtaAt: time.Now(), StarCtaCount: 1}
	if err := hook.SaveNudgeState(claudeDir, st); err != nil {
		t.Fatal(err)
	}

	tryShowStarCta(options{claudeDir: claudeDir}, &buf, r, true)
	if strings.Contains(buf.String(), "github.com/thousandflowers/skillreaper") {
		t.Error("CTA should be throttled when LastStarCtaAt is within 30 days")
	}
}

func TestTryShowStarCta_EnvVarSuppresses(t *testing.T) {
	t.Setenv("SKILLREAPER_NO_NUDGE", "1")
	var buf bytes.Buffer
	r := &report.Report{DeadTokensPerSession: 250}

	tryShowStarCta(options{}, &buf, r, true)
	if strings.Contains(buf.String(), "github.com/thousandflowers/skillreaper") {
		t.Error("CTA should not show with SKILLREAPER_NO_NUDGE env var")
	}
}

func TestTryShowStarCta_PersistsStateOnShow(t *testing.T) {
	claudeDir, _ := buildStarCtaFixture(t)
	var buf bytes.Buffer
	r := &report.Report{DeadTokensPerSession: 250}

	tryShowStarCta(options{claudeDir: claudeDir}, &buf, r, true)

	st, err := hook.LoadNudgeState(claudeDir)
	if err != nil {
		t.Fatal(err)
	}
	if st.LastStarCtaAt.IsZero() {
		t.Error("LastStarCtaAt should be set after CTA is shown")
	}
	if st.StarCtaCount != 1 {
		t.Errorf("StarCtaCount = %d, want 1", st.StarCtaCount)
	}
}

func TestRunReportJSONModeSkipsCta(t *testing.T) {
	claudeDir, claudeJSON := buildStarCtaFixture(t)
	var out, errOut bytes.Buffer
	code := run([]string{
		"--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1", "--json",
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	if strings.Contains(out.String(), "github.com/thousandflowers/skillreaper") {
		t.Error("CTA should not appear in JSON output")
	}
}

func TestRunReportMDModeSkipsCta(t *testing.T) {
	claudeDir, claudeJSON := buildStarCtaFixture(t)
	var out, errOut bytes.Buffer
	code := run([]string{
		"--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1", "--md",
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	if strings.Contains(out.String(), "github.com/thousandflowers/skillreaper") {
		t.Error("CTA should not appear in Markdown output")
	}
}

func TestPruneShowsValueFeedback(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	var out, errOut bytes.Buffer

	code := run([]string{
		"prune", "--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1", "--yes",
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("prune exit = %d, stderr: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "✓ pruned") {
		t.Errorf("prune output missing value feedback: %s", out.String())
	}
}

func TestMuteShowsValueFeedback(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	var out, errOut bytes.Buffer

	code := run([]string{
		"mute", "--yes", "--claude-dir", claudeDir, "--claude-json", claudeJSON, "usedskill",
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("mute exit = %d, stderr: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "✓ muted") {
		t.Errorf("mute output missing value feedback: %s", out.String())
	}
}

func TestShareSubcommand(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	var out, errOut bytes.Buffer

	code := run([]string{
		"share", "--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1",
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("share exit = %d, stderr: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "skillreaper") {
		t.Errorf("share output missing skillreaper: %s", out.String())
	}
	if !strings.Contains(out.String(), "brew install") {
		t.Errorf("share output missing install instructions: %s", out.String())
	}
}

func TestShareSubcommandJSON(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	var out, errOut bytes.Buffer

	code := run([]string{
		"share", "--json", "--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1",
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("share --json exit = %d, stderr: %s", code, errOut.String())
	}
	var decoded map[string]any
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if _, ok := decoded["message"]; !ok {
		t.Errorf("share json missing message key: %s", out.String())
	}
	if _, ok := decoded["install"]; !ok {
		t.Errorf("share json missing install key: %s", out.String())
	}
}

func TestShareSubcommandMarkdown(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	var out, errOut bytes.Buffer

	code := run([]string{
		"share", "--md", "--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1",
	}, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("share --md exit = %d, stderr: %s", code, errOut.String())
	}
	if !strings.HasPrefix(out.String(), "```") {
		t.Errorf("share --md should be a code block, got: %s", out.String())
	}
}

func TestTryShowShareHint_Shows(t *testing.T) {
	claudeDir, _ := buildFixture(t)
	var buf bytes.Buffer

	tryShowShareHint(options{claudeDir: claudeDir}, &buf, true)
	if !strings.Contains(buf.String(), "reap share") {
		t.Error("share hint should show with color=true")
	}
}

func TestTryShowShareHint_Throttle(t *testing.T) {
	claudeDir, _ := buildFixture(t)
	var buf bytes.Buffer

	// Seed nudge state with a recent hint (now = throttled).
	st := hook.NudgeState{LastShareHintAt: time.Now(), ShareHintCount: 1}
	if err := hook.SaveNudgeState(claudeDir, st); err != nil {
		t.Fatal(err)
	}

	tryShowShareHint(options{claudeDir: claudeDir}, &buf, true)
	if strings.Contains(buf.String(), "reap share") {
		t.Error("share hint should be throttled when LastShareHintAt is within 30 days")
	}
}

func TestTryShowShareHint_NoNudgeFlag(t *testing.T) {
	var buf bytes.Buffer
	tryShowShareHint(options{noNudge: true}, &buf, true)
	if strings.Contains(buf.String(), "reap share") {
		t.Error("share hint should not show with --no-nudge")
	}
}

func TestTryShowShareHint_NoColor(t *testing.T) {
	var buf bytes.Buffer
	tryShowShareHint(options{}, &buf, false)
	if strings.Contains(buf.String(), "reap share") {
		t.Error("share hint should not show with color=false")
	}
}

func TestTryShowShareHint_EnvVar(t *testing.T) {
	t.Setenv("SKILLREAPER_NO_NUDGE", "1")
	var buf bytes.Buffer
	tryShowShareHint(options{}, &buf, true)
	if strings.Contains(buf.String(), "reap share") {
		t.Error("share hint should not show with SKILLREAPER_NO_NUDGE env var")
	}
}

func TestTryShowShareHint_PersistsState(t *testing.T) {
	claudeDir, _ := buildFixture(t)
	var buf bytes.Buffer

	tryShowShareHint(options{claudeDir: claudeDir}, &buf, true)

	st, err := hook.LoadNudgeState(claudeDir)
	if err != nil {
		t.Fatal(err)
	}
	if st.LastShareHintAt.IsZero() {
		t.Error("LastShareHintAt should be set after hint is shown")
	}
	if st.ShareHintCount != 1 {
		t.Errorf("ShareHintCount = %d, want 1", st.ShareHintCount)
	}
}

func TestRunGapJSON(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	var out, errOut bytes.Buffer

	code := run([]string{
		"gap",
		"--claude-dir", claudeDir, "--claude-json", claudeJSON,
		"--min-sessions", "1", "--json",
	}, strings.NewReader(""), &out, &errOut)

	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	var decoded map[string]any
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if _, ok := decoded["Loaded"]; !ok {
		t.Errorf("gap json missing Loaded key: %s", out.String())
	}
}

// TestFooter_AlwaysPrintsExceptMachineFormats locks the footer's contract: it
// is a signature, not a nudge. It survives --no-nudge and a non-TTY writer
// (which is what colour=false means here), and it is absent from the three
// machine-readable modes. Breaking either half breaks a promise to users.
func TestFooter_AlwaysPrintsExceptMachineFormats(t *testing.T) {
	const url = "github.com/thousandflowers/skillreaper"
	claudeDir, claudeJSON := buildFixture(t)
	base := []string{"--claude-dir", claudeDir, "--claude-json", claudeJSON, "--min-sessions", "1"}

	for _, tc := range []struct {
		name string
		args []string
		want bool
	}{
		{"default", nil, true},
		{"no-nudge still signs", []string{"--no-nudge"}, true},
		{"json", []string{"--json"}, false},
		{"markdown", []string{"--md"}, false},
		{"quiet", []string{"--quiet"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			if code := run(append(base, tc.args...), strings.NewReader(""), &out, &errOut); code != 0 {
				t.Fatalf("exit = %d: %s", code, errOut.String())
			}
			if got := strings.Contains(out.String(), url); got != tc.want {
				t.Errorf("footer URL present = %v, want %v\noutput: %s", got, tc.want, out.String())
			}
		})
	}
}

func TestUsageBannerListsEverySupportedPlatform(t *testing.T) {
	// The banner used to hand-type the platform list, so adding Gemini CLI
	// left it advertising six platforms out of seven. It is derived now, and
	// this fails if anyone types it back.
	var out, errb bytes.Buffer
	run([]string{"--help"}, strings.NewReader(""), &out, &errb)
	banner := out.String() + errb.String()
	for _, p := range platform.All() {
		if !strings.Contains(banner, p.Name) {
			t.Errorf("usage banner does not mention %q:\n%s", p.Name, banner)
		}
	}
}

func TestDedupeByPathKeepsServersSharingAConfigFile(t *testing.T) {
	// Every MCP server declared in ~/.claude.json carries that file as its
	// Path, so a path-only key would collapse them all into one and silently
	// erase most of the inventory.
	items := []scan.Item{
		{Category: scan.CatMCP, Platform: "claude-code", Path: "/c/.claude.json", Name: "server-a"},
		{Category: scan.CatMCP, Platform: "claude-code", Path: "/c/.claude.json", Name: "server-b"},
		{Category: scan.CatProse, Platform: "claude-code", Path: "/c/CLAUDE.md", Name: "~/CLAUDE.md"},
		{Category: scan.CatProse, Platform: "claude-code", Path: "/c/CLAUDE.md", Name: "~/CLAUDE.md"},
	}
	got := dedupeByPath(items)
	if len(got) != 3 {
		t.Fatalf("dedupeByPath returned %d items, want 3: %+v", len(got), got)
	}
	mcp := 0
	for _, it := range got {
		if it.Category == scan.CatMCP {
			mcp++
		}
	}
	if mcp != 2 {
		t.Errorf("kept %d MCP servers, want both", mcp)
	}
}

// stubTerminal makes the banner's terminal probe report an interactive
// terminal of the given width for the duration of one test.
func stubTerminal(t *testing.T, tty bool, cols int) {
	t.Helper()
	original := banner.Detect
	banner.Detect = func(io.Writer) (bool, int, bool) { return tty, cols, tty }
	t.Cleanup(func() { banner.Detect = original })
}

// The usage text is the only place the wordmark belongs: the user is looking
// at the tool rather than running it.
func TestRunBannerOnTerminal(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"-h"}} {
		t.Run(args[0], func(t *testing.T) {
			stubTerminal(t, true, 80)
			t.Setenv("NO_COLOR", "")
			var out, errOut bytes.Buffer

			run(args, strings.NewReader(""), &out, &errOut)

			if !strings.Contains(errOut.String(), banner.Mark) {
				t.Errorf("stderr = %q, want it to contain the wordmark", errOut.String())
			}
			if strings.Contains(out.String(), "----------/") {
				t.Error("wordmark leaked into stdout")
			}
		})
	}
}

func TestRunBannerSuppressed(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	base := []string{"--claude-dir", claudeDir, "--claude-json", claudeJSON, "--min-sessions", "1"}

	tests := []struct {
		name    string
		args    []string
		tty     bool
		noColor string
	}{
		{name: "bare invocation runs the scan", args: base, tty: true},
		{name: "stdout is not a terminal", args: base, tty: false},
		{name: "json", args: append(append([]string{}, base...), "--json"), tty: true},
		{name: "markdown", args: append(append([]string{}, base...), "--md"), tty: true},
		{name: "agent", args: append(append([]string{}, base...), "--agent"), tty: true},
		{name: "no-banner", args: append(append([]string{}, base...), "--no-banner"), tty: true},
		{name: "NO_COLOR", args: base, tty: true, noColor: "1"},
		{name: "narrow terminal", args: base, tty: true},
		{name: "version flag", args: []string{"--version"}, tty: true},
		{name: "version subcommand", args: []string{"version"}, tty: true},
		{name: "help with no-banner", args: []string{"--help", "--no-banner"}, tty: true},
		{name: "named command", args: append(append([]string{}, base...), "gap"), tty: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cols := 80
			if tt.name == "narrow terminal" {
				cols = 19
			}
			stubTerminal(t, tt.tty, cols)
			t.Setenv("NO_COLOR", tt.noColor)
			var out, errOut bytes.Buffer

			run(tt.args, strings.NewReader(""), &out, &errOut)

			if strings.Contains(errOut.String(), "----------/") {
				t.Errorf("wordmark printed anyway; stderr = %q", errOut.String())
			}
			if strings.Contains(out.String(), "----------/") {
				t.Errorf("wordmark reached stdout; stdout = %q", out.String())
			}
		})
	}
}

func TestRunVersionPrintsOnlyTheVersion(t *testing.T) {
	// A banner here would corrupt every pipe, grep and pasted bug report.
	stubTerminal(t, true, 80)
	for _, args := range [][]string{{"--version"}, {"-v"}, {"version"}} {
		t.Run(args[0], func(t *testing.T) {
			var out, errOut bytes.Buffer
			if code := run(args, strings.NewReader(""), &out, &errOut); code != 0 {
				t.Fatalf("exit = %d, stderr = %q", code, errOut.String())
			}
			if got, want := out.String(), "reap "+version()+"\n"; got != want {
				t.Errorf("stdout = %q, want exactly %q", got, want)
			}
			if got := errOut.String(); got != "" {
				t.Errorf("stderr = %q, want empty", got)
			}
		})
	}
}

// Issue #29. On a machine with Claude Code installed, fillDefaults resolves
// opts.claudeDir so the state commands have somewhere to read and write. gather
// then read that same field as "the user passed --claude-dir" and scanned Claude
// Code alone, so every other detected platform was dropped and the six platforms
// promised in --help were never actually read. Every other test in this file
// passes --claude-dir, which is exactly why none of them caught it.
func TestGatherScansEveryDetectedPlatform(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)

	codexDir := t.TempDir()
	skill := filepath.Join(codexDir, "skills", "codexonly")
	if err := os.MkdirAll(skill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"),
		[]byte("---\nname: codexonly\ndescription: lives only on codex\n---\nbody"), 0o644); err != nil {
		t.Fatal(err)
	}

	orig := detectPlatforms
	t.Cleanup(func() { detectPlatforms = orig })
	detectPlatforms = func() []platform.Info {
		return []platform.Info{
			{
				ID: platform.ClaudeCode, Name: "Claude Code",
				HasSkills: true, HasAgents: true, HasMCP: true, HasHooks: true, HasProse: true,
				ConfigDirAbs: claudeDir, ConfigFileAbs: claudeJSON,
				TranscriptType: "jsonl", HasTranscripts: true,
				TranscriptDirs: []string{filepath.Join(claudeDir, "projects")},
			},
			{
				ID: platform.CodexCLI, Name: "Codex CLI",
				HasSkills: true, HasAgents: true, HasMCP: true, HasHooks: true, HasProse: true,
				ConfigDirAbs: codexDir, TranscriptType: "jsonl",
			},
		}
	}

	// Exactly what fillDefaults leaves behind when no --claude-dir was given:
	// claudeDir resolved for state, but never requested by the user.
	opts := options{claudeDir: claudeDir, claudeJSON: claudeJSON, days: 30}

	r, err := gather(opts)
	if err != nil {
		t.Fatal(err)
	}

	var sawCodex, sawClaude bool
	for _, row := range r.Rows {
		switch row.Name {
		case "codexonly":
			sawCodex = true
		case "deadskill":
			sawClaude = true
		}
	}
	if !sawClaude {
		t.Errorf("Claude Code skills missing from the report (%d rows)", len(r.Rows))
	}
	if !sawCodex {
		t.Errorf("codexonly missing: gather scanned Claude Code alone and dropped the other detected platform (%d rows)", len(r.Rows))
	}
}

// Issue #30. A platform is held at REVIEW only when it advertises transcripts
// and none could be parsed. Cursor and OpenClaw declare HasTranscripts: false,
// so they skipped that branch entirely and their items were judged with Uses: 0
// against the merged session count, which Claude Code dominates. The result is
// a REAP verdict built on evidence that cannot exist, and reap prune acts on it.
func TestPlatformWithoutTranscriptsIsNotReapedOnAnotherPlatformsSessions(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)

	blindDir := t.TempDir()
	skill := filepath.Join(blindDir, "skills", "blindskill")
	if err := os.MkdirAll(skill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"),
		[]byte("---\nname: blindskill\ndescription: on a platform we cannot observe\n---\nbody"), 0o644); err != nil {
		t.Fatal(err)
	}

	orig := detectPlatforms
	t.Cleanup(func() { detectPlatforms = orig })
	detectPlatforms = func() []platform.Info {
		return []platform.Info{
			{
				ID: platform.ClaudeCode, Name: "Claude Code",
				HasSkills: true, HasAgents: true, HasMCP: true, HasHooks: true, HasProse: true,
				ConfigDirAbs: claudeDir, ConfigFileAbs: claudeJSON,
				TranscriptType: "jsonl", HasTranscripts: true,
				TranscriptDirs: []string{filepath.Join(claudeDir, "projects")},
			},
			{
				ID: platform.OpenClaw, Name: "OpenClaw",
				HasSkills: true, HasAgents: true, HasMCP: true, HasHooks: true, HasProse: true,
				ConfigDirAbs: blindDir, TranscriptType: "none", HasTranscripts: false,
			},
		}
	}

	opts := options{claudeDir: claudeDir, claudeJSON: claudeJSON, days: 30, minSessions: 1}

	r, err := gather(opts)
	if err != nil {
		t.Fatal(err)
	}

	var found bool
	for _, row := range r.Rows {
		if row.Name != "blindskill" {
			continue
		}
		found = true
		if row.Verdict == "REAP" || row.Verdict == "MUTE" {
			t.Errorf("blindskill got %s/%q, but OpenClaw exposes no transcripts: the verdict rests on Claude Code's sessions, not on evidence about this item",
				row.Verdict, row.Reason)
		}
	}
	if !found {
		t.Fatal("blindskill never reached the report")
	}
}

// Issue #32. With the config directory unreadable, every scanner returns
// nothing and the banner prints "0 items marked REAP · ~$0.00/month" with exit
// 0, which is exactly what a genuinely clean stack prints. The warnings say the
// opposite, but the banner is the loudest thing on the page and a wrapping
// script sees only the exit status.
func TestReportOnUnreadableDirDoesNotLookLikeACleanStack(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: chmod 000 grants access anyway")
	}
	root := t.TempDir()
	dir := filepath.Join(root, ".claude")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	var out, errOut bytes.Buffer
	code := run([]string{"--claude-dir", dir, "--no-nudge", "--no-banner"},
		strings.NewReader(""), &out, &errOut)

	if code == 0 {
		t.Errorf("exit = 0, so a caller cannot tell an unreadable directory from a clean stack")
	}
	if !strings.Contains(errOut.String(), "could not") && !strings.Contains(errOut.String(), "nothing") {
		t.Errorf("stderr does not say the inventory failed: %q", errOut.String())
	}
}

// keep is the one command whose entire job is protecting an item from prune,
// and it took args[0] literally: only the exact "category:name" form ever
// matched the lookup in report.Build. A bare name, or a name with a typo, or a
// name that does not exist at all, was written to overrides.json, answered with
// "This item will be excluded from prune", and matched nothing.
func TestKeepResolvesBareNamesAndRejectsUnknownOnes(t *testing.T) {
	verdictOf := func(t *testing.T, claudeDir, claudeJSON, name string) (string, bool) {
		t.Helper()
		var out bytes.Buffer
		if code := run([]string{"--claude-dir", claudeDir, "--claude-json", claudeJSON, "--json", "--min-sessions", "1"},
			strings.NewReader(""), &out, io.Discard); code != 0 {
			t.Fatalf("report exit = %d", code)
		}
		var r report.Report
		if err := json.Unmarshal(out.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		for _, row := range r.Rows {
			if row.Name == name {
				return row.Verdict, row.Kept
			}
		}
		t.Fatalf("%s not in report", name)
		return "", false
	}

	t.Run("bare name is resolved", func(t *testing.T) {
		claudeDir, claudeJSON := buildFixture(t)
		var out, errOut bytes.Buffer
		if code := run([]string{"keep", "--claude-dir", claudeDir, "--claude-json", claudeJSON, "deadskill"},
			strings.NewReader(""), &out, &errOut); code != 0 {
			t.Fatalf("keep exit = %d, stderr = %q", code, errOut.String())
		}
		v, kept := verdictOf(t, claudeDir, claudeJSON, "deadskill")
		if v != "KEEP" || !kept {
			t.Errorf("verdict = %s kept = %v, want KEEP/true: the keep was written but never matched", v, kept)
		}
	})

	t.Run("unknown name is refused", func(t *testing.T) {
		claudeDir, claudeJSON := buildFixture(t)
		var out, errOut bytes.Buffer
		code := run([]string{"keep", "--claude-dir", claudeDir, "--claude-json", claudeJSON, "no-such-item-anywhere"},
			strings.NewReader(""), &out, &errOut)
		if code == 0 {
			t.Errorf("exit = 0 for an item that does not exist; stdout = %q", out.String())
		}
	})
}

// Issue #43. The fix for #32 exits 1 when nothing was inventoried and warnings
// were raised, so an unreadable directory stops looking like a clean stack. An
// empty Claude directory hits the same condition for the opposite reason: it
// reads perfectly and has nothing in it, which is what a first run looks like.
func TestEmptyDirIsNotAFailedScanButUnreadableOneIs(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: chmod 000 grants access anyway")
	}
	t.Run("empty directory succeeds", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), ".claude")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		var out, errOut bytes.Buffer
		if code := run([]string{"--claude-dir", dir, "--no-nudge", "--no-banner"},
			strings.NewReader(""), &out, &errOut); code != 0 {
			t.Errorf("exit = %d for an empty but perfectly readable directory; stderr = %q", code, errOut.String())
		}
	})
	t.Run("unreadable directory fails", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), ".claude")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		var out, errOut bytes.Buffer
		if code := run([]string{"--claude-dir", dir, "--no-nudge", "--no-banner"},
			strings.NewReader(""), &out, &errOut); code == 0 {
			t.Error("exit = 0 for a directory that could not be read at all")
		}
	})
}

// Issue #63. An unknown --model used to resolve to the default price with no
// output at all, so a typo and an unsupported model were indistinguishable
// from a supported one. The warning goes to stderr, which keeps --json valid.
func TestUnknownModelWarns(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantStderr bool
		wantSource string
	}{
		{name: "unknown model", args: []string{"--model", "no-such-model", "--json"}, wantStderr: true, wantSource: "the default model"},
		{name: "unknown model with explicit price", args: []string{"--model", "no-such-model", "--price", "7", "--json"}, wantStderr: true, wantSource: "--price"},
		{name: "known model stays quiet", args: []string{"--model", "claude-sonnet-4-6", "--json"}, wantStderr: false},
		{name: "no model stays quiet", args: []string{"--json"}, wantStderr: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			args := append([]string{"--claude-dir", t.TempDir()}, tt.args...)
			run(args, strings.NewReader(""), &out, &errOut)

			got := errOut.String()
			if tt.wantStderr {
				if !strings.Contains(got, "unknown --model") {
					t.Errorf("stderr = %q, want it to mention the unknown model", got)
				}
				if !strings.Contains(got, `"no-such-model"`) {
					t.Errorf("stderr = %q, want it to name the requested model", got)
				}
				if !strings.Contains(got, tt.wantSource) {
					t.Errorf("stderr = %q, want it to name %q as the price source", got, tt.wantSource)
				}
			} else if strings.Contains(got, "unknown --model") {
				t.Errorf("stderr = %q, want no unknown-model warning", got)
			}

			// The warning must never reach stdout: --json has to stay parseable.
			if strings.Contains(out.String(), "unknown --model") {
				t.Error("the warning leaked into stdout, which breaks --json")
			}
		})
	}
}

// Issue #31. Every numeric flag except --top was passed through unvalidated.
// The dangerous pair is --days 0 and --days -5: both produced a complete,
// well-formed, entirely empty report, so "0 items never fired" was
// indistinguishable from a genuinely clean stack.
func TestNumericFlagBounds(t *testing.T) {
	rejected := []struct {
		name string
		args []string
		want string
	}{
		{name: "days zero", args: []string{"--days", "0"}, want: "--days must be at least 1"},
		{name: "days negative", args: []string{"--days", "-5"}, want: "--days must be at least 1"},
		{name: "price negative", args: []string{"--price", "-3"}, want: "--price must be at least 0"},
		{name: "mute threshold above one", args: []string{"--mute-threshold", "5"}, want: "--mute-threshold must be between 0 and 1"},
		{name: "route threshold above one", args: []string{"--route-threshold", "1.5"}, want: "--route-threshold must be between 0 and 1"},
		{name: "min sessions negative", args: []string{"--min-sessions", "-1"}, want: "--min-sessions must be at least 0"},
		{name: "grace days negative", args: []string{"--grace-days", "-1"}, want: "--grace-days must be at least 0"},
		{name: "top zero", args: []string{"--top", "0"}, want: "--top must be at least 1"},
	}

	for _, tt := range rejected {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			args := append([]string{"--claude-dir", t.TempDir(), "--json"}, tt.args...)
			if code := run(args, strings.NewReader(""), &out, &errOut); code != 1 {
				t.Errorf("exit = %d, want 1", code)
			}
			if !strings.Contains(errOut.String(), tt.want) {
				t.Errorf("stderr = %q, want it to contain %q", errOut.String(), tt.want)
			}
			// A rejected invocation must not also emit a report: an empty
			// report next to an error is exactly the ambiguity being fixed.
			if out.Len() != 0 {
				t.Errorf("stdout = %q, want nothing written", out.String())
			}
		})
	}

	// Boundary values are legal, and so are the defaults. --mute-threshold 0
	// is documented as "disables", so zero must survive validation.
	accepted := [][]string{
		{},
		{"--days", "1"},
		{"--mute-threshold", "0"},
		{"--mute-threshold", "1"},
		{"--price", "0"},
		{"--min-sessions", "0"},
		{"--route-min-skills", "0"},
	}
	for _, args := range accepted {
		name := "defaults"
		if len(args) > 0 {
			name = strings.Join(args, " ")
		}
		t.Run("accepted/"+name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			full := append([]string{"--claude-dir", t.TempDir(), "--json"}, args...)
			if code := run(full, strings.NewReader(""), &out, &errOut); code != 0 {
				t.Errorf("exit = %d, want 0; stderr = %q", code, errOut.String())
			}
		})
	}
}

// outOfRangeFlags reports every bad flag, not just the first, so one run tells
// the user everything that needs fixing.
func TestOutOfRangeFlagsReportsAll(t *testing.T) {
	opts := options{days: 0, top: 0, price: -1, muteThreshold: 9, minSessions: 0, graceDays: 0}
	msgs := outOfRangeFlags(opts)
	if len(msgs) != 4 {
		t.Fatalf("got %d messages, want 4: %q", len(msgs), msgs)
	}
}

// Issue #61. Claude Code deletes transcripts older than cleanupPeriodDays, so
// that setting — not --days — is the ceiling on how far back "never used" can
// reach. Nothing in the report said so.
func TestRetentionWarning(t *testing.T) {
	corpus := func(spanDays int) *usage.Stats {
		st := usage.NewStats(30)
		now := time.Now()
		if spanDays > 0 {
			st.ObserveCorpus(now.AddDate(0, 0, -spanDays), now)
		}
		return st
	}

	tests := []struct {
		name     string
		settings string
		days     int
		corpus   *usage.Stats
		wantWarn bool
		wantText string
	}{
		{
			// A window longer than the retention cannot be filled by anything
			// on disk, however long the tool waits.
			name:     "window longer than retention",
			days:     60,
			corpus:   corpus(20),
			wantWarn: true,
			wantText: "cannot be filled",
		},
		{
			// The corpus reaching the horizon means the sweep is trimming it:
			// files older than this existed and are gone.
			name:     "corpus reaches the horizon",
			days:     30,
			corpus:   corpus(29),
			wantWarn: true,
			wantText: "deleting evidence",
		},
		{
			// A corpus far shorter than the horizon is a young installation,
			// not a trimmed one. Warning here would be a false alarm.
			name:     "young installation stays silent",
			days:     30,
			corpus:   corpus(5),
			wantWarn: false,
		},
		{
			// With retention raised, neither a 30-day window nor a 29-day
			// corpus is remarkable any more.
			name:     "raised retention silences both cases",
			settings: `{"cleanupPeriodDays": 365}`,
			days:     30,
			corpus:   corpus(29),
			wantWarn: false,
		},
		{
			name:     "no transcripts at all stays silent",
			days:     30,
			corpus:   corpus(0),
			wantWarn: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.settings != "" {
				if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(tt.settings), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			w, ok := retentionWarning(options{claudeDir: dir, days: tt.days, hasClaudeCode: true}, tt.corpus)
			if ok != tt.wantWarn {
				t.Fatalf("warned = %v, want %v (msg: %q)", ok, tt.wantWarn, w.Msg)
			}
			if !ok {
				return
			}
			if !w.Advisory {
				t.Error("want Advisory: this is a caveat about the evidence, not a read failure")
			}
			if !strings.Contains(w.Msg, tt.wantText) {
				t.Errorf("msg = %q, want it to contain %q", w.Msg, tt.wantText)
			}
			if !strings.Contains(w.Msg, "cleanupPeriodDays") {
				t.Error("the warning must name the setting that controls the horizon")
			}
		})
	}
}

// The warning describes Claude Code's retention, so it must be measured
// against Claude Code's own transcripts. Other agents keep history under their
// own rules, and merging their spans in reports a horizon that is not theirs.
func TestRetentionWarningIgnoresOtherPlatforms(t *testing.T) {
	st := usage.NewStats(30)
	now := time.Now()
	st.ObserveCorpus(now.AddDate(0, 0, -5), now) // Claude Code: 5 days
	if _, ok := retentionWarning(options{claudeDir: t.TempDir(), days: 30, hasClaudeCode: true}, st); ok {
		t.Fatal("warned on a 5-day Claude Code corpus")
	}
}

// Bare restore answers "what would I be restoring": every item still in
// quarantine, newest first, with the id restore takes. It restores nothing.
func TestRestoreWithNoArgsListsWhatIsPruned(t *testing.T) {
	claudeDir := t.TempDir()
	reaped := filepath.Join(claudeDir, "reaped")
	if err := os.MkdirAll(reaped, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"version":1,"entries":[
	 {"id":"001","category":"skill","name":"old-skill","from":"` + claudeDir + `/skills/old-skill","to":"` + reaped + `/skill/old-skill","timestamp":"2026-10-01T09:30:00Z"},
	 {"id":"002","category":"skill","name":"back-again","from":"` + claudeDir + `/skills/back-again","to":"` + reaped + `/skill/back-again","timestamp":"2026-10-02T09:30:00Z","restored":true},
	 {"id":"003","category":"mcp","name":"new-server","configPath":"` + claudeDir + `/.claude.json","payload":{},"timestamp":"2026-11-03T18:05:00Z"}
	]}`
	if err := os.WriteFile(filepath.Join(reaped, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	// The dates below are read in local time; pin it so any timezone passes.
	local := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = local })
	code := run([]string{"restore", "--claude-dir", claudeDir}, strings.NewReader(""), &out, &errOut)

	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut.String())
	}
	got := out.String()
	for _, want := range []string{"001", "old-skill", "2026-10-01", "003", "new-server", "2026-11-03", "reap restore <id>"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "back-again") {
		t.Errorf("an item already restored must not be listed:\n%s", got)
	}
	if strings.Index(got, "new-server") > strings.Index(got, "old-skill") {
		t.Errorf("newest must come first:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(reaped, "manifest.json")); err != nil {
		t.Error(err)
	}
	var again bytes.Buffer
	if code := run([]string{"restore", "--claude-dir", t.TempDir()}, strings.NewReader(""), &again, &errOut); code != 0 {
		t.Fatalf("empty exit = %d", code)
	}
	if !strings.Contains(again.String(), "Nothing to restore") {
		t.Errorf("empty quarantine output: %s", again.String())
	}
}

// Naming an item prunes that item and nothing else, whatever its verdict: the
// user decided. Bare prune was what ran before, on every REAP item.
func TestPruneByNameTouchesOnlyThatItem(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	base := []string{"--claude-dir", claudeDir, "--claude-json", claudeJSON, "--min-sessions", "1"}
	exists := func(name string) bool {
		_, err := os.Stat(filepath.Join(claudeDir, "skills", name))
		return err == nil
	}
	var out, errOut bytes.Buffer

	code := run(append([]string{"prune", "nosuchskill", "--yes"}, base...), strings.NewReader(""), &out, &errOut)
	if code != 1 || !exists("usedskill") || !exists("deadskill") {
		t.Fatalf("unknown name: exit = %d, used=%v dead=%v", code, exists("usedskill"), exists("deadskill"))
	}
	if !strings.Contains(errOut.String(), "nosuchskill") {
		t.Errorf("stderr should name what was not found: %s", errOut.String())
	}

	out.Reset()
	code = run(append([]string{"prune", "usedskill"}, base...), strings.NewReader("n\n"), &out, &errOut)
	if code != exitNotDone || !exists("usedskill") {
		t.Fatalf("declined: exit = %d, used=%v", code, exists("usedskill"))
	}
	if !strings.Contains(out.String(), "KEEP") {
		t.Errorf("the prompt should say what reap thinks of it:\n%s", out.String())
	}

	code = run(append([]string{"prune", "usedskill", "--yes"}, base...), strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("exit = %d, stderr: %s", code, errOut.String())
	}
	if exists("usedskill") {
		t.Error("the named skill should be quarantined, even at KEEP")
	}
	if !exists("deadskill") {
		t.Error("a REAP skill nobody named must stay")
	}

	code = run(append([]string{"prune", "a", "b"}, base...), strings.NewReader(""), &out, &errOut)
	if code != 2 {
		t.Errorf("two names: exit = %d, want 2", code)
	}
}

// Enter is no: an action on hundreds of items must not start from one key.
func TestConfirmDefaultsToNo(t *testing.T) {
	cases := map[string]bool{"\n": false, "": false, "n\n": false, "x\n": false, "y\n": true, "YES\n": true}
	for input, want := range cases {
		var out bytes.Buffer
		if got := confirm(strings.NewReader(input), &out, "? "); got != want {
			t.Errorf("confirm(%q) = %v, want %v", input, got, want)
		}
	}
}

// restore --all brings back everything ever pruned, which can include a server
// removed months ago on purpose: it shows the list and waits for a yes.
func TestRestoreAllShowsTheListAndAsks(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	base := []string{"--claude-dir", claudeDir, "--claude-json", claudeJSON, "--min-sessions", "1"}
	var out, errOut bytes.Buffer
	if code := run(append([]string{"prune", "--yes"}, base...), strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("prune exit = %d: %s", code, errOut.String())
	}
	back := func() bool {
		_, err := os.Stat(filepath.Join(claudeDir, "skills", "deadskill"))
		return err == nil
	}

	for _, input := range []string{"\n", "n\n"} {
		out.Reset()
		if code := run([]string{"restore", "--all", "--claude-dir", claudeDir}, strings.NewReader(input), &out, &errOut); code != exitNotDone {
			t.Fatalf("exit = %d", code)
		}
		if back() {
			t.Fatalf("answer %q restored the item", input)
		}
		if !strings.Contains(out.String(), "deadskill") || !strings.Contains(errOut.String(), "[y/N]") {
			t.Errorf("should list and ask:\n%s%s", out.String(), errOut.String())
		}
	}

	if code := run([]string{"restore", "--all", "--claude-dir", claudeDir}, strings.NewReader("y\n"), &out, &errOut); code != 0 || !back() {
		t.Fatalf("yes: exit = %d, back = %v", code, back())
	}

	out.Reset()
	if code := run([]string{"restore", "--all", "--claude-dir", claudeDir}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("empty: exit = %d", code)
	}
	if !strings.Contains(out.String(), "Nothing to restore") {
		t.Errorf("empty quarantine: %s", out.String())
	}
}

// Bare unmute answers "what have I muted", as bare restore does for prune.
func TestUnmuteWithNoArgsListsWhatIsMuted(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	var out, errOut bytes.Buffer

	if code := run([]string{"unmute", "--claude-dir", claudeDir}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("empty: exit = %d, stderr: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Nothing is muted") {
		t.Errorf("empty output: %s", out.String())
	}

	args := []string{"mute", "usedskill", "--yes", "--claude-dir", claudeDir, "--claude-json", claudeJSON}
	if code := run(args, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("mute exit = %d, stderr: %s", code, errOut.String())
	}
	out.Reset()
	if code := run([]string{"unmute", "--claude-dir", claudeDir}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("exit = %d", code)
	}
	for _, want := range []string{"usedskill", "reap unmute <name>"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	b, err := os.ReadFile(filepath.Join(claudeDir, "skills", "usedskill", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "description:") {
		t.Error("listing must not unmute anything")
	}
}

// A plugin skill can be muted by naming it, and only so: the bulk command leaves
// plugin files alone. Prune still refuses, the file would return with an update.
func TestMutePluginSkillByNameOnly(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	root := filepath.Join(claudeDir, "plugins", "cache", "mkt", "plug", "1.0.0")
	skill := filepath.Join(root, "skills", "wanted", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skill), 0o755); err != nil {
		t.Fatal(err)
	}
	const body = "---\nname: wanted\ndescription: " + "a plugin skill nobody fires, described at length. " + "\n---\nbody\n"
	if err := os.WriteFile(skill, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := `{"version":2,"plugins":{"plug@mkt":[{"installPath":"` + root + `"}]}}`
	if err := os.WriteFile(filepath.Join(claudeDir, "plugins", "installed_plugins.json"), []byte(reg), 0o644); err != nil {
		t.Fatal(err)
	}
	base := []string{"--claude-dir", claudeDir, "--claude-json", claudeJSON, "--min-sessions", "1"}
	read := func() string {
		b, err := os.ReadFile(skill)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	var out, errOut bytes.Buffer

	if code := run(append([]string{"mute", "--yes"}, base...), strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("bulk exit = %d, stderr: %s", code, errOut.String())
	}
	if read() != body {
		t.Fatal("bulk mute must not touch a plugin file")
	}
	if code := run(append([]string{"prune", "--yes"}, base...), strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("bulk prune exit = %d, stderr: %s", code, errOut.String())
	}
	if read() != body {
		t.Fatal("bulk prune must not touch a plugin file")
	}

	if code := run(append([]string{"mute", "plug:wanted", "--yes"}, base...), strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("mute exit = %d, stderr: %s", code, errOut.String())
	}
	if strings.Contains(read(), "description:") {
		t.Fatalf("description should be stripped:\n%s", read())
	}
	if code := run([]string{"unmute", "plug:wanted", "--claude-dir", claudeDir}, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("unmute exit = %d, stderr: %s", code, errOut.String())
	}
	if read() != body {
		t.Fatalf("unmute should restore the file exactly:\n%s", read())
	}
}

func TestResolveMutedAcceptsAUniqueShortName(t *testing.T) {
	names := []string{"one:plan", "two:plan", "p:always", "own"}
	cases := []struct {
		in, want string
		wantErr  bool
	}{
		{"p:always", "p:always", false},
		{"always", "p:always", false},
		{"own", "own", false},
		{"one:plan", "one:plan", false},
		{"plan", "", true},
		{"nosuch", "nosuch", false}, // left to Unmute, which says it is not muted
	}
	for _, c := range cases {
		got, err := resolveMuted(names, c.in)
		if (err != nil) != c.wantErr || got != c.want {
			t.Errorf("resolveMuted(%q) = %q, %v; want %q, err=%v", c.in, got, err, c.want, c.wantErr)
		}
	}
}

// One name on several platforms, or in two categories, is refused until one is
// named; the platform, the category and the path each select it.
func TestFindRowSelectors(t *testing.T) {
	r := &report.Report{Rows: []report.Row{
		{Item: scan.Item{Category: scan.CatSkill, Name: "dup", Platform: "claude-code", Path: "/c/skills/dup/SKILL.md", Removable: true}},
		{Item: scan.Item{Category: scan.CatSkill, Name: "dup", Platform: "codex", Path: "/x/skills/dup/SKILL.md", Removable: true}},
		{Item: scan.Item{Category: scan.CatAgent, Name: "dup", Platform: "codex", Path: "/x/agents/dup.md", Removable: true}},
	}}
	if _, err := findItem(r, "dup"); err == nil || !strings.Contains(err.Error(), "codex:agent:dup") {
		t.Fatalf("bare name: %v", err)
	}
	for typed, want := range map[string]string{
		"claude-code:dup":        "/c/skills/dup/SKILL.md",
		"agent:dup":              "/x/agents/dup.md",
		"codex:skill:dup":        "/x/skills/dup/SKILL.md",
		"/x/skills/dup/SKILL.md": "/x/skills/dup/SKILL.md",
	} {
		rows, err := findItem(r, typed)
		if err != nil || len(rows) != 1 || rows[0].Path != want {
			t.Errorf("%s = %+v, %v; want %s", typed, rows, err, want)
		}
	}
}

// A question nobody can answer is a no, and a line of data on a pipe is not a yes.
func TestConfirmNeedsATerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	fmt.Fprintln(w, "yes")
	w.Close()
	orig := openTTY
	openTTY = func() (*os.File, error) { return nil, errors.New("no tty") }
	t.Cleanup(func() { openTTY = orig })
	var errOut bytes.Buffer
	if confirm(r, &errOut, "go? ") {
		t.Error("a piped line counted as consent")
	}
	if !strings.Contains(errOut.String(), "--yes") {
		t.Errorf("should say how to go ahead: %q", errOut.String())
	}
}

func TestHintsUseTheInvokedName(t *testing.T) {
	rw := hintRewriter("skillreaper", nil)
	in := "run `reap prune` or reap mute x; the reap of it. Usage: reap [flags]\n"
	want := "run `skillreaper prune` or skillreaper mute x; the reap of it. Usage: skillreaper [flags]\n"
	if got := string(rw([]byte(in))); got != want {
		t.Errorf("got %q", got)
	}
	if hintRewriter("reap", nil) != nil || hintRewriter("reap-after", nil) != nil || hintRewriter("skillreaper", []string{"--json"}) != nil {
		t.Error("reap itself, scratch names and JSON stay as they are")
	}
}

// A kept item stays put when named, with --yes too, until the keep is removed.
func TestKeepProtectsAgainstNamedActions(t *testing.T) {
	claudeDir, claudeJSON := buildFixture(t)
	base := []string{"--claude-dir", claudeDir, "--claude-json", claudeJSON, "--min-sessions", "1"}
	md := filepath.Join(claudeDir, "skills", "deadskill", "SKILL.md")
	before, _ := os.ReadFile(md)
	var out, errOut bytes.Buffer
	if code := run(append([]string{"keep", "deadskill"}, base...), strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("keep: %d %s", code, errOut.String())
	}
	for _, cmd := range []string{"prune", "mute"} {
		errOut.Reset()
		code := run(append([]string{cmd, "deadskill", "--yes"}, base...), strings.NewReader(""), &out, &errOut)
		if code == 0 || !strings.Contains(errOut.String(), "deadskill is kept: run reap keep --remove deadskill --claude-dir ") || !strings.HasSuffix(errOut.String(), " first\n") {
			t.Errorf("%s: exit %d, %q", cmd, code, errOut.String())
		}
		if b, err := os.ReadFile(md); err != nil || !bytes.Equal(b, before) {
			t.Errorf("%s touched a kept item: %v", cmd, err)
		}
	}
	if code := run(append([]string{"keep", "--remove", "deadskill"}, base...), strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("keep --remove: %d", code)
	}
	if code := run(append([]string{"prune", "deadskill", "--yes"}, base...), strings.NewReader(""), &out, &errOut); code != 0 {
		t.Errorf("prune after --remove: %d %s", code, errOut.String())
	}
}
