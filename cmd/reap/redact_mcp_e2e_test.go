package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thousandflowers/skillreaper/internal/snapshot"
)

// No credential in an MCP server's definition reaches what reap prints or
// saves: not in its arguments, its environment, its headers or its URL.
// Every value is invented; each carries the marker FAKEKEY so a leak is found
// wherever it lands.
func TestNoMCPCredentialReachesTheJSONOrASnapshot(t *testing.T) {
	home := deleteHome(t)
	mustWriteFile(t, filepath.Join(home, ".claude.json"), `{"mcpServers":{
 "named":{"command":"npx","args":["-y","@acme/mcp","--api-key","FAKEKEY1"]},
 "bare":{"command":"npx","args":["@acme/mcp","sk-FAKEKEY2abcdefghijklmnop"]},
 "short":{"command":"uvx","args":["acme","-k","FAKEKEY3"]},
 "envblock":{"command":"npx","args":["@acme/mcp"],"env":{"ACME_TOKEN":"FAKEKEY4"}},
 "envinline":{"command":"env","args":["ACME=FAKEKEY5","npx","@acme/mcp"]},
 "url":{"type":"http","url":"https://u:FAKEKEY6@mcp.example.com/p?k=FAKEKEY7"},
 "header":{"type":"http","url":"https://mcp.example.com","headers":{"Authorization":"Bearer FAKEKEY8"}},
 "path":{"command":"/Users/somebody/FAKEKEY9-client/run.sh"}
}}`)
	verdictsAfter(t, home)

	code, out := reapRun("--json")
	if code != 0 {
		t.Fatalf("report: %d %s", code, out)
	}
	if strings.Contains(out, "FAKEKEY") {
		t.Errorf("the JSON shows a credential:\n%s", leakLines(out))
	}
	if code, out := reapRun("snapshot"); code != 0 {
		t.Fatalf("snapshot: %d %s", code, out)
	}
	found := 0
	_ = filepath.WalkDir(snapshot.Dir(filepath.Join(home, ".claude")), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		found++
		if b, _ := os.ReadFile(p); strings.Contains(string(b), "FAKEKEY") {
			t.Errorf("snapshot %s holds a credential:\n%s", p, leakLines(string(b)))
		}
		return nil
	})
	if found == 0 {
		t.Error("no snapshot was written to check")
	}
}

func leakLines(s string) string {
	var hit []string
	for _, line := range strings.Split(s, "\n") {
		if strings.Contains(line, "FAKEKEY") {
			hit = append(hit, strings.TrimSpace(line))
		}
	}
	return strings.Join(hit, "\n")
}
