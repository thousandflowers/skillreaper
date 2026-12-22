package usage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/thousandflowers/skillreaper/internal/scan"
)

// Files are read side by side, and nothing about the answer may show it: the
// same counts as one reader gives, and the durable record told in walk order.
func TestParallelParseGivesWhatOneReaderGives(t *testing.T) {
	const files = 60
	dir := t.TempDir()
	at := time.Now().UTC().Add(-time.Hour)
	for i := range files {
		project := filepath.Join(dir, fmt.Sprintf("p%d", i%4))
		if err := os.MkdirAll(project, 0o755); err != nil {
			t.Fatal(err)
		}
		line := fmt.Sprintf(`{"type":"user","sessionId":"s%d","cwd":"/w/%d","timestamp":%q,"message":{"content":"<command-name>/skill%d</command-name>"}}`,
			i, i, at.Add(time.Duration(i)*time.Second).Format(time.RFC3339), i%7)
		if err := os.WriteFile(filepath.Join(project, fmt.Sprintf("%02d.jsonl", i)), []byte(line+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(procs int) (string, []string) {
		defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(procs))
		var order []string
		st, err := ParseObserving(dir, Window{Start: at.AddDate(0, 0, -30), Days: 30}, nil, func(id string, _ *Stats) { order = append(order, id) })
		if err != nil {
			t.Fatal(err)
		}
		uses := 0
		for _, n := range st.Uses[scan.CatSkill] {
			uses += n
		}
		if st.Sessions != files || uses != files {
			t.Fatalf("%d readers: %d sessions and %d uses, want %d of each", procs, st.Sessions, uses, files)
		}
		b, err := json.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		return string(b), order
	}
	wantStats, wantOrder := read(1)
	if !slices.IsSorted(wantOrder) {
		t.Errorf("observed out of walk order: %v", wantOrder)
	}
	for range 5 {
		gotStats, gotOrder := read(8)
		if gotStats != wantStats {
			t.Fatalf("eight readers disagree with one:\n%s\n%s", gotStats, wantStats)
		}
		if !slices.Equal(gotOrder, wantOrder) {
			t.Fatalf("eight readers observed in another order: %v", gotOrder)
		}
	}
}
