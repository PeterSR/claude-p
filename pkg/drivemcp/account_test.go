package drivemcp

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/PeterSR/claude-p/pkg/claudep"
)

const (
	orgHome  = "aaaaaaaa-0000-4000-8000-000000000001"
	orgWork  = "bbbbbbbb-0000-4000-8000-000000000002"
	sessionA = "11111111-1111-4111-8111-111111111111"
)

// twoAccounts is a temporary home with default and work, and a claude that says
// with which CLAUDE_CONFIG_DIR it was started and draws a prompt.
func twoAccounts(t *testing.T) (home, work, bin string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the fake claude needs /bin/sh")
	}
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "CLAUDE") || strings.HasPrefix(k, "ANTHROPIC") || strings.HasPrefix(k, "XDG_") {
			t.Setenv(k, "")
			os.Unsetenv(k)
		}
	}
	home = t.TempDir()
	t.Setenv("HOME", home)
	work = filepath.Join(home, ".claude-work")
	config := func(org string) string {
		return `{"oauthAccount":{"accountUuid":"` + org + `","organizationUuid":"` + org + `"}}`
	}
	for path, content := range map[string]string{
		filepath.Join(home, ".claude.json"):                     config(orgHome),
		filepath.Join(home, ".claude", "projects", "p", "x"):    "",
		filepath.Join(work, ".claude.json"):                     config(orgWork),
		filepath.Join(work, "projects", "p", sessionA+".jsonl"): `{"type":"session-owner","organizationUuid":"` + orgHome + `","accountUuid":"` + orgHome + `"}` + "\n",
		filepath.Join(home, "claude"):                           "#!/bin/sh\necho \"dir=$CLAUDE_CONFIG_DIR\" > \"$HOME/env\"\nprintf '\\342\\235\\257 '\nsleep 30\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return home, work, filepath.Join(home, "claude")
}

func TestAccountsOfTheTool(t *testing.T) {
	home, work, bin := twoAccounts(t)
	launch := func(cfg Config, args map[string]any) (string, bool) {
		cfg.Binary = bin
		s := New(cfg)
		defer s.closeInproc()
		args["backend"] = "inproc"
		res := call(t, s, "launch_claude", args)
		return resultText(res), res.IsError
	}
	env := func() string {
		b, _ := os.ReadFile(filepath.Join(home, "env"))
		return strings.TrimSpace(string(b))
	}
	two := Config{Account: "default", Accounts: []string{"work"}}

	if text, failed := launch(two, map[string]any{"account": "work"}); failed || env() != "dir="+work {
		t.Errorf("work: %s %s", text, env())
	}
	// empty is as not given
	t.Setenv("CLAUDE_CONFIG_DIR", work)
	if text, failed := launch(two, map[string]any{"account": ""}); failed || env() != "dir=" {
		t.Errorf("empty: %s %s", text, env())
	}
	os.Unsetenv("CLAUDE_CONFIG_DIR")
	for _, cfg := range []Config{{}, {Account: "default"}} {
		if text, failed := launch(cfg, map[string]any{"account": "work"}); !failed || !strings.Contains(text, "started") {
			t.Errorf("%+v: %s", cfg, text)
		}
	}

	// the model cannot allow that the conversation reaches another organization
	for _, tool := range New(two).tools() {
		if _, has := tool.tool.InputSchema.Properties["allow_org_change"]; has {
			t.Error("allow_org_change is an argument")
		}
	}
}

func TestOrganizationChangeIsForTheUser(t *testing.T) {
	_, work, bin := twoAccounts(t)
	daemonBin := os.Getenv("PUPPTYEER_BIN")
	if daemonBin == "" {
		t.Skip("set PUPPTYEER_BIN to run")
	}
	dir, err := os.MkdirTemp("", "pt") // a socket path has to be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	cmd := exec.Command(daemonBin, "daemon")
	cmd.Env = append(os.Environ(), "PUPPTYEER_SOCK="+socket, "XDG_RUNTIME_DIR="+dir, "TMPDIR="+dir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	for i := 0; i < 50; i++ {
		if c, err := claudep.ConnectDaemon(socket); err == nil {
			_ = c.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	// the session in work has been with the organization of default, and no
	// argument of the model gets past that
	s := New(Config{Binary: bin, Account: "work", DefaultDaemon: true, PupptyeerSocket: socket})
	res := call(t, s, "launch_claude", map[string]any{"session_id": sessionA, "account": "work", "allow_org_change": true})
	if text := resultText(res); !res.IsError || !strings.Contains(text, "by hand") {
		t.Errorf("result = %s (%s)", text, work)
	}
}
