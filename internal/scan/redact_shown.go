package scan

import (
	"regexp"
	"strings"
	"unicode"
)

// knownTokenShape is a credential by its prefix: OpenAI and Anthropic keys,
// GitHub tokens, Slack tokens, AWS access key ids, Google API keys and JWTs.
var knownTokenShape = regexp.MustCompile(`^(?:sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_\w{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{35}|eyJ[\w-]+\.[\w-]+\.[\w-]+)$`)

var (
	longHex  = regexp.MustCompile(`^[A-Fa-f0-9]{32,}$`)
	longB64  = regexp.MustCompile(`^[A-Za-z0-9+_=-]{32,}$`)
	shownArg = regexp.MustCompile(`\S+`)
)

// tokenLike says whether one word reads as a credential by its shape alone.
// A word with a "/" is a path or a URL, never a token here: a plugin's
// version folder is a 40- or 64-character hash, and its path must stay whole.
// ponytail: shape only, so a secret with a "/" in it or under 32 plain
// characters passes; RedactSecrets catches the ones that come with a name.
func tokenLike(w string) bool {
	if knownTokenShape.MatchString(w) {
		return true
	}
	if strings.Contains(w, "/") {
		return false
	}
	if longHex.MatchString(w) {
		return true
	}
	return longB64.MatchString(w) && strings.IndexFunc(w, unicode.IsUpper) >= 0 &&
		strings.IndexFunc(w, unicode.IsLower) >= 0 && strings.IndexFunc(w, unicode.IsDigit) >= 0
}

// RedactShown is what a command line shown to the user goes through: the
// masks by name of RedactSecrets, then a net for values that look like a
// token wherever they stand, a bare argument or the value of NAME=. It is
// for text that is displayed (an MCP server's command, a hook's command),
// never for paths, ids or keys anything is matched by.
func RedactShown(s string) string {
	return shownArg.ReplaceAllStringFunc(RedactSecrets(s), func(w string) string {
		core := strings.Trim(w, `"'`)
		// NAME=value first: the whole word would read as one token and take
		// the name with it.
		if i := strings.Index(core, "="); i > 0 && tokenLike(core[i+1:]) {
			return core[:i+1] + "<redacted>"
		}
		if tokenLike(core) {
			return "<redacted>"
		}
		return w
	})
}
