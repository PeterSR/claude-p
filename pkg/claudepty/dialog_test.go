package claudepty

import (
	"strings"
	"testing"
)

const rule = "────────────────────────────────"

func TestHasLoginDialog(t *testing.T) {
	first := []string{"● hello", "", rule, "  This session belongs to another account", "",
		"  Started as    another account", "  Logged in as  x@example.com", "",
		"  ❯ Exit Claude Code", "    Change login", "    Copy to x@example.com and continue", "",
		"  enter to confirm · esc to exit"}
	second := []string{"● hello", "", rule, "  Copy this session to x@example.com?", "",
		"  Continuing this conversation in a new account shares its history,", "  including the files that Claude read, with that account.", "",
		"    Continue", "  ❯ Go Back", "", "  enter to confirm · esc to cancel"}
	narrow := []string{"● hello", "  This session belongs to", "  another account", "  ❯ Exit Claude Code", "    Change login", "  enter to", "  confirm · esc to exit"}
	split := []string{"  This session belongs to ano", "ther account", "  ❯ Exit Claude Code", "  enter to confirm · esc to exit"}
	permission := []string{"● hello", rule, "  Bash command", "  echo 'This session belongs to another account'", "",
		"  Do you want to proceed?", "  ❯ 1. Yes", "    2. No", "", "  Esc to cancel · Tab to amend"}
	quoted := []string{"❯ what does This session belongs to another account mean?", "● It says: Copy this session to x?"}
	box := func(input string) []string {
		return []string{rule, input, rule, "  ⏵⏵ auto mode on (shift+tab to cycle)"}
	}
	for name, c := range map[string]struct {
		lines []string
		want  bool
	}{
		"first screen":                {first, true},
		"permission prompt":           {permission, false},
		"footer above the heading":    {[]string{"  enter to confirm", "  Copy this session to x?", "  ❯ Go Back"}, false},
		"second screen":               {second, true},
		"narrow":                      {narrow, true},
		"wrapped in a word":           {split, true},
		"quoted, empty box":           {append(quoted, box("❯ ")...), false},
		"quoted, suggestion":          {append(quoted, box(`❯ Try "fix the bug"`)...), false},
		"quoted, typed":               {append(quoted, box("❯ go on")...), false},
		"quoted, bare row":            {append(quoted, "❯ "), false},
		"dialog below a quoted box":   {append(box("❯ "), first...), true},
		"no such text":                {box("❯ "), false},
		"a user message is not a box": {append(quoted, "❯ and then?", "  enter to confirm"), true},
	} {
		if got := HasLoginDialog(strings.Join(c.lines, "\n")); got != c.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}
