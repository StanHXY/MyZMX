// Package skills holds what agents are told about sessions: the skill file, which is also what
// `zmx guide` prints, so there is one text to keep right.
package skills

import (
	_ "embed"
	"strings"
)

//go:embed zmx-sessions/SKILL.md
var skill string

// Guide is the skill without its front matter.
func Guide() string {
	if _, rest, ok := strings.Cut(strings.TrimPrefix(skill, "---\n"), "\n---\n"); ok {
		return strings.TrimLeft(rest, "\n")
	}
	return skill
}
