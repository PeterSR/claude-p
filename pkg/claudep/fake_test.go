package claudep

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeClaude draws a prompt and, for each line typed, appends a turn to the
// transcript where claude would write it. The answer is the config directory it
// runs with, "plain" without one.
const fakeClaude = `#!/bin/sh
printf '%s\n' "$@" > "$HOME/args"
env > "$HOME/env"
dir="${CLAUDE_CONFIG_DIR:-$HOME/.claude}"
id=
while [ $# -gt 0 ]; do
	case "$1" in --session-id) id="$2" own=1;; --resume) [ "$own" ] || id="$2";; esac
	shift
done
mkdir -p "$dir/sessions"
printf '{"pid":%d,"sessionId":"%s","procStart":"%s"}' $$ "$id" "$(awk '{print $22}' /proc/$$/stat)" > "$dir/sessions/$$.json"
printf '\342\235\257 '
while read line; do
	mkdir -p "$dir/projects/p"
	{
		echo '{"type":"user","message":{"role":"user","content":"hi"}}'
		echo '{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"'"${CLAUDE_CONFIG_DIR:-plain}"'"}],"stop_reason":"end_turn"}}'
		echo '{"type":"system","subtype":"turn_duration"}'
	} >> "$dir/projects/p/$id.jsonl"
	printf '\342\235\257 '
done
`

const (
	sessionA = "11111111-1111-4111-8111-111111111111"
	orgHome  = "aaaaaaaa-0000-4000-8000-000000000001"
	orgWork  = "bbbbbbbb-0000-4000-8000-000000000002"
)

// machine is a temporary home with a fake claude, and no account yet.
func machine(t *testing.T) (home, binary string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the fake claude needs /bin/sh and /proc")
	}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "CLAUDE") || strings.HasPrefix(k, "ANTHROPIC") || k == "XDG_DATA_HOME" ||
			k == "XDG_CONFIG_HOME" || k == "XDG_STATE_HOME" {
			t.Setenv(k, "") // restored after the test
			os.Unsetenv(k)
		}
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	binary = filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(binary, []byte(fakeClaude), 0o755); err != nil {
		t.Fatal(err)
	}
	return home, binary
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func globalConfig(org string) string {
	b, _ := json.Marshal(map[string]any{"oauthAccount": map[string]any{
		"accountUuid": org, "organizationUuid": org, "emailAddress": org[:8] + "@example.com", "organizationName": "org " + org[:1],
	}})
	return string(b)
}

// twoAccounts gives home the accounts default and work.
func twoAccounts(t *testing.T, home string) (work string) {
	t.Helper()
	work = filepath.Join(home, ".claude-work")
	write(t, filepath.Join(home, ".claude.json"), globalConfig(orgHome))
	write(t, filepath.Join(home, ".claude", "projects", "p", "x"), "")
	write(t, filepath.Join(work, ".claude.json"), globalConfig(orgWork))
	return work
}

// transcriptOf writes a session that has been with org.
func transcriptOf(t *testing.T, configDir, id, org string) {
	t.Helper()
	write(t, filepath.Join(configDir, "projects", "p", id+".jsonl"),
		`{"type":"session-owner","accountUuid":"`+org+`","organizationUuid":"`+org+`"}`+"\n")
}

func ask(t *testing.T, opts Options) (*Result, error) {
	t.Helper()
	opts.Prompt = "hi"
	opts.Stdout, opts.Stderr = io.Discard, io.Discard
	if opts.Timeout == 0 {
		opts.Timeout = 20 * time.Second
	}
	return Query(context.Background(), opts)
}

func started(home string) string {
	b, _ := os.ReadFile(filepath.Join(home, "args"))
	return string(b)
}
