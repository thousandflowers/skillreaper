package scan

import "testing"

// Every secret here is invented. They have the shapes real ones have, which is
// all the net reads.
func TestRedactShownMasksWhatLooksLikeAToken(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"npx @acme/mcp sk-FAKEfakeFAKEfake1234", "npx @acme/mcp <redacted>"},
		{"npx @acme/mcp sk-proj-fakefakefakefake1234", "npx @acme/mcp <redacted>"},
		{"node server.js ghp_FAKEfakeFAKEfake1234567890", "node server.js <redacted>"},
		{"run github_pat_FAKE_fake_FAKE_fake_123456", "run <redacted>"},
		{"run xoxb-0000-fake-fake", "run <redacted>"},
		{"run AKIAFAKEFAKEFAKEFAKE", "run <redacted>"},
		{"run eyJhbGciOiJIUzI1NiJ9.eyJmYWtlIjoxfQ.ZmFrZXNpZ25hdHVyZQ", "run <redacted>"},
		{"run 0123456789abcdef0123456789abcdef", "run <redacted>"},
		{"run FakeBase64Like0123456789abcdefXYZ+=", "run <redacted>"},
		{"env ACME=0123456789abcdef0123456789abcdef npx x", "env ACME=<redacted> npx x"},
		{"npx x --opaque=sk-FAKEfakeFAKEfake1234", "npx x --opaque=<redacted>"},
		{`npx x "sk-FAKEfakeFAKEfake1234"`, "npx x <redacted>"},
		// What RedactSecrets masks by name stays masked.
		{"npx x --api-key FAKEKEY", "npx x --api-key <redacted>"},
	} {
		if got := RedactShown(tc.in); got != tc.want {
			t.Errorf("RedactShown(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// The net reads words, never paths: a plugin's version folder is a 40- or
// 64-character hash, and the path that holds it must come back whole.
func TestRedactShownLeavesPathsPackagesAndPlainWordsAlone(t *testing.T) {
	for _, in := range []string{
		"node ~/.claude/plugins/cache/caveman/caveman/655b7d9c5431e0f1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f70819/hooks/start.js",
		"bash /Users/someone/.claude/plugins/cache/ponytail/ponytail/0123456789abcdef0123456789abcdef01234567/run.sh",
		"npx -y @modelcontextprotocol/server-sequential-thinking@2025.4.8",
		"uvx --from git+https://github.com/acme/agent-mcp agent-mcp start-mcp-server --context ide-assistant",
		"npx some-very-long-but-plain-package-name-without-digits",
		"echo done",
		"",
	} {
		if got := RedactShown(in); got != in {
			t.Errorf("RedactShown(%q) = %q, want it unchanged", in, got)
		}
	}
}
