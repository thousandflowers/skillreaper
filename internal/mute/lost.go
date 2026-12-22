package mute

import (
	"path/filepath"
	"strings"
)

// Vanished reports an entry whose file is gone for good: not in quarantine,
// and inside the root it was muted in. A plugin update leaves its mutes so.
func Vanished(claudeDir string, e Entry) bool { return vanished(claudeDir, e) }

// VersionlessKey is a plugin file's path with its version folder written as
// "*": .../plugins/cache/<marketplace>/<plugin>/<version>/<rest>. An update
// moves a skill to a new version folder and nothing else, so the same key
// before and after is the same skill. ok is false for a path outside a
// plugin cache, which no update moves.
func VersionlessKey(path string) (key string, ok bool) {
	sep := string(filepath.Separator)
	marker := sep + filepath.Join("plugins", "cache") + sep
	i := strings.Index(path, marker)
	if i < 0 {
		return "", false
	}
	parts := strings.SplitN(path[i+len(marker):], sep, 4)
	if len(parts) < 4 || parts[3] == "" {
		return "", false
	}
	return path[:i+len(marker)] + filepath.Join(parts[0], parts[1], "*", parts[3]), true
}
