package mute

import "testing"

func TestVersionlessKeyIsTheSameAcrossAnUpdate(t *testing.T) {
	a, okA := VersionlessKey("/h/.claude/plugins/cache/mkt/plug/1.0.0/skills/alpha/SKILL.md")
	b, okB := VersionlessKey("/h/.claude/plugins/cache/mkt/plug/655b7d9c5431/skills/alpha/SKILL.md")
	if !okA || !okB || a != b || a != "/h/.claude/plugins/cache/mkt/plug/*/skills/alpha/SKILL.md" {
		t.Errorf("keys %q (%v) and %q (%v)", a, okA, b, okB)
	}
	if c, _ := VersionlessKey("/h/.claude/plugins/cache/mkt/other/1.0.0/skills/alpha/SKILL.md"); c == a {
		t.Errorf("another plugin's skill of the same name shares the key %q", c)
	}
	for _, p := range []string{"/h/.claude/skills/alpha/SKILL.md", "/h/.claude/plugins/cache/mkt/plug/1.0.0", "/h/.claude/plugins/cache/mkt/plug/1.0.0/"} {
		if k, ok := VersionlessKey(p); ok {
			t.Errorf("VersionlessKey(%q) = %q, want no key", p, k)
		}
	}
}
