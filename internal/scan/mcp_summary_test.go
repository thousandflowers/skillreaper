package scan

import (
	"encoding/json"
	"testing"
)

// An MCP server's command is shown as the command and the package it runs:
// flags by name, every other argument as <arg>, a credential as <redacted>.
// Every value here is invented.
func TestMCPDisplayShowsOnlyTheCommandAndThePackage(t *testing.T) {
	for _, tc := range []struct {
		name    string
		command string
		args    []string
		url     string
		want    string
	}{
		{"secret flag, value apart", `"npx"`, []string{"-y", "@acme/mcp@1.2.3", "--api-key", "FAKEKEY_NAMEDFLAG_111"}, "", "npx -y @acme/mcp@1.2.3 --api-key <redacted>"},
		{"secret flag, value glued", `"npx"`, []string{"@acme/mcp", "--token=FAKEKEY_EQFLAG_222"}, "", "npx @acme/mcp --token=<redacted>"},
		{"plain flag, value glued", `"npx"`, []string{"@acme/mcp", "--region=eu-private-1"}, "", "npx @acme/mcp --region=<arg>"},
		{"token as a bare argument", `"npx"`, []string{"@acme/mcp", "sk-FAKEKEYPOSITIONAL333abcdefghij"}, "", "npx @acme/mcp <redacted>"},
		{"token after a script", `"node"`, []string{"server.js", "ghp_FAKEKEYGHP444abcdefghijklmnopqrstu"}, "", "node server.js <redacted>"},
		{"short flag with a dumb name", `"uvx"`, []string{"acme-mcp", "-k", "FAKEKEY_SHORTFLAG_AAA"}, "", "uvx acme-mcp -k <arg>"},
		{"env wrapper", `"env"`, []string{"ACME_API_KEY=FAKEKEY_ENVINLINE_555", "PLAIN=visible", "npx", "@acme/mcp"}, "", "env ACME_API_KEY=<redacted> PLAIN=<redacted> npx @acme/mcp"},
		{"private paths", `"/Users/somebody/Desktop/clientX-secret-project/run.sh"`, []string{"--db", "/Users/somebody/Documents/clientX.sqlite"}, "", "…/run.sh --db <arg>"},
		{"home path command", `"~/work/clientX/server"`, nil, "", "…/server"},
		{"argv array, OpenCode", `["bunx","@acme/mcp","--key","FAKEKEY_ARGV_BBB"]`, nil, "", "bunx @acme/mcp --key <redacted>"},
		{"package from git", `"uvx"`, []string{"--from", "git+https://github.com/acme/private-repo", "acme", "start", "--context", "ide"}, "", "uvx --from <arg> acme <arg> --context <arg>"},
		// A secret shaped like a package name, where the package would stand:
		// the net reads it first, so it is never kept as the package.
		{"secret shaped like a package", `"npx"`, []string{"sk-proj-fakefakefakefake1234"}, "", "npx <redacted>"},
		{"hex shaped like a package", `"npx"`, []string{"0123456789abcdef0123456789abcdef", "@acme/mcp"}, "", "npx <redacted> @acme/mcp"},
		{"command shaped like a token", `"sk-FAKEKEYASCOMMAND00000000"`, []string{"x"}, "", "<redacted> x"},
		{"relative command path", `"bin/acme-server"`, nil, "", "…/acme-server"},
		{"nothing to show", "", nil, "", ""},
		{"env wrapper around a path", `"env"`, []string{"A=1", "/opt/private/run"}, "", "env A=<redacted> …/run"},
		{"url with credentials", "", nil, "https://user:FAKEKEY_URLPASS_777@mcp.example.com/v1?api_key=FAKEKEY_URLQUERY_888#frag", "https://mcp.example.com/…"},
		{"url with a token in its path", "", nil, "https://mcp.example.com/sk-FAKEKEYINPATH0000000000", "https://mcp.example.com/…"},
		{"url, host only", "", nil, "http://localhost:9999", "http://localhost:9999"},
		{"url that does not parse", "", nil, "::not a url sk-FAKEKEYBADURL00000000", "<redacted url>"},
	} {
		c := mcpServerConfig{Args: tc.args, URL: tc.url}
		if tc.command != "" {
			c.Command = json.RawMessage(tc.command)
		}
		if got := c.display(); got != tc.want {
			t.Errorf("%s: display() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Codex (TOML) and Hermes (YAML) give a command or a URL as one string.
func TestMCPCommandStringIsSummarizedTheSameWay(t *testing.T) {
	for in, want := range map[string]string{
		"/Users/somebody/bin/acme-mcp --token FAKEKEY_TOML_CCC": "…/acme-mcp --token <redacted>",
		"npx @acme/mcp": "npx @acme/mcp",
		"   ":           "",
		"https://user:FAKEKEY_YAML_DDD@mcp.example.com/x": "https://mcp.example.com/…",
	} {
		if got := shownCommand(in); got != want {
			t.Errorf("shownCommand(%q) = %q, want %q", in, got, want)
		}
	}
}
