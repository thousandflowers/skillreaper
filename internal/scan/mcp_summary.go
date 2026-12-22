package scan

import (
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	// secretFlag is a flag whose name says the next word is a credential.
	secretFlag = regexp.MustCompile(`(?i)^-{1,2}` + secretWord + `$`)
	// assignment is NAME=value, as env and shells take it.
	assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	// packageLike is what a package is written as: an npm spec with its scope
	// and version, a PyPI name, or a script beside the command.
	packageLike = regexp.MustCompile(`^(?:@[a-z0-9][\w.-]*/)?[A-Za-z0-9][\w.-]*(?:@[\w.^~<>=*+-]+)?$`)
)

// shownWords is an MCP server's argv as it is shown: the command, the flags
// by name, the first word that reads as the package, and every other word as
// <arg>. A credential is <redacted>: the value of a flag or NAME= that says
// so, and any word the net in RedactShown takes for a token. The net reads a
// word before it can be kept as the package, so a key shaped like a package
// name is masked, not shown.
// ponytail: "the first package-like word" is a guess at the package; a flag
// that takes a value and a package after it can swap them, and then the
// package reads <arg>. Nothing private is shown either way.
func shownWords(words []string) string {
	if len(words) == 0 {
		return ""
	}
	out := []string{shownExec(words[0])}
	wrapped := filepath.Base(words[0]) == "env" // env NAME=… command …
	hasPackage, secretNext := false, false
	for _, w := range words[1:] {
		switch {
		case secretNext:
			out, secretNext = append(out, "<redacted>"), false
		case strings.HasPrefix(w, "-"):
			name, _, glued := strings.Cut(w, "=")
			switch {
			case glued && secretFlag.MatchString(name):
				out = append(out, name+"=<redacted>")
			case glued:
				out = append(out, name+"=<arg>")
			default:
				out, secretNext = append(out, w), secretFlag.MatchString(w)
			}
		case assignment.MatchString(w):
			name, _, _ := strings.Cut(w, "=")
			out = append(out, name+"=<redacted>")
		case wrapped:
			out, wrapped = append(out, shownExec(w)), false
		case RedactShown(w) != w:
			out = append(out, "<redacted>")
		case !hasPackage && packageLike.MatchString(w):
			out, hasPackage = append(out, w), true
		default:
			out = append(out, "<arg>")
		}
	}
	return strings.Join(out, " ")
}

// shownExec is the command itself: a path becomes …/ and its last part, which
// names the program without the folders it sits in.
func shownExec(w string) string {
	if RedactShown(w) != w {
		return "<redacted>"
	}
	for _, p := range []string{"/", "~", "./", "../"} {
		if strings.HasPrefix(w, p) {
			return "…/" + filepath.Base(w)
		}
	}
	if strings.Contains(w, "/") && !strings.HasPrefix(w, "@") {
		return "…/" + filepath.Base(w)
	}
	return w
}

// shownURL is a server's URL as scheme and host: its user, password, path,
// query and fragment can each carry a credential, so they read "/…".
func shownURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "<redacted url>"
	}
	shown := u.Scheme + "://" + u.Host
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		shown += "/…"
	}
	return shown
}

// shownCommand is a command or a URL given as one string, as Codex's TOML and
// Hermes's YAML write them.
func shownCommand(s string) string {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "://") && !strings.ContainsAny(s, " \t") {
		return shownURL(s)
	}
	return shownWords(strings.Fields(s))
}
