package claudep

import (
	"os"
	"path/filepath"
	"testing"
)

// The transcript is where the started claude writes, which the environment says.

func answers(t *testing.T, opts Options, want string) {
	t.Helper()
	res, err := ask(t, opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.FinalText != want {
		t.Errorf("answer = %q, want %q", res.FinalText, want)
	}
}

func TestQueryFirstRun(t *testing.T) {
	_, bin := machine(t) // no ~/.claude yet
	answers(t, Options{Binary: bin}, "plain")
}

func TestQueryOneAccount(t *testing.T) {
	home, bin := machine(t)
	write(t, filepath.Join(home, ".claude.json"), globalConfig(orgHome))
	write(t, filepath.Join(home, ".claude", "projects", "p", "x"), "")
	answers(t, Options{Binary: bin}, "plain")
}

func TestQueryConfigDirSet(t *testing.T) {
	for name, dir := range map[string]func(home string) string{
		"other":          func(h string) string { return filepath.Join(h, ".claude-work") },
		"space":          func(h string) string { return filepath.Join(h, "my accounts", "work") },
		"trailing slash": func(h string) string { return filepath.Join(h, ".claude-work") + "/" },
		"names .claude":  func(h string) string { return filepath.Join(h, ".claude") },
		"does not exist": func(h string) string { return filepath.Join(h, "new", "dir") },
		"relative":       func(string) string { return "rel" },
	} {
		t.Run(name, func(t *testing.T) {
			home, bin := machine(t)
			v := dir(home)
			t.Setenv("CLAUDE_CONFIG_DIR", v)
			opts := Options{Binary: bin}
			if v == "rel" {
				opts.Cwd = home
			}
			answers(t, opts, v)
		})
	}
}

func TestQuerySharedProjectsLink(t *testing.T) {
	home, bin := machine(t)
	shared := filepath.Join(home, "shared")
	if err := os.MkdirAll(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared, filepath.Join(home, ".claude", "projects")); err != nil {
		t.Fatal(err)
	}
	answers(t, Options{Binary: bin}, "plain")
}
