package claudep

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PeterSR/claude-p/pkg/claudepty"
	client "github.com/PeterSR/pupptyeer/clients/go"
)

// script is a fake claude that runs body with the terminal raw, and keeps what is
// typed after it in $HOME/typed.
func script(t *testing.T, home, body string) string {
	t.Helper()
	bin := filepath.Join(home, "script-claude")
	write(t, bin, "#!/bin/sh\nstty raw -echo\nrule='──────────────────────'\n"+body+
		"\ndd bs=1 of=\"$HOME/typed\" 2>/dev/null\n")
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func say(lines ...string) string {
	out := ""
	for _, l := range lines {
		out += "printf '%s\\r\\n' \"" + l + "\"\n"
	}
	return out
}

// the dialog, painted below the conversation with the cursor hidden
var dialog = "printf '\\033[?25l'\n" + say("● hello", "$rule", "  This session belongs to another account",
	"  ❯ Exit Claude Code", "    Change login", "  enter to confirm · esc to exit")

// an input box with the cursor in it
var inputBox = say("● hello", "$rule", "❯ ", "$rule") + "printf '\\033[2A\\033[2C'\n"

func typed(home string) string {
	b, _ := os.ReadFile(filepath.Join(home, "typed"))
	return string(b)
}

func resumable(t *testing.T) (home string, opts Options) {
	t.Helper()
	home, _ = machine(t)
	transcriptOf(t, filepath.Join(home, ".claude"), sessionA, orgHome)
	write(t, filepath.Join(home, ".claude.json"), globalConfig(orgHome))
	return home, Options{Resume: sessionA, ResumeSet: true, Timeout: 15 * time.Second}
}

func isDialog(err error) bool {
	var d *claudepty.LoginDialogError
	return errors.As(err, &d) && strings.Contains(err.Error(), "use the id of the copy")
}

func TestLoginDialogIsNotAnswered(t *testing.T) {
	for name, body := range map[string]string{
		"at start": dialog,
		"narrow":   say("  This session belongs to", "  another acc", "ount", "  ❯ Exit Claude Code", "  enter to con", "firm · esc to exit"),
		// taken for ready first, the dialog after that
		"after ready": inputBox + "sleep 2\n" + "printf '\\033[2J\\033[H'\n" + dialog,
	} {
		home, opts := resumable(t)
		opts.Binary = script(t, home, body)
		if name == "after ready" {
			// the wait for MCP tools is the time in which it shows
			opts.MCPConfig, opts.MCPSettle = []string{"none"}, 4*time.Second
		}
		if _, err := ask(t, opts); !isDialog(err) {
			t.Errorf("%s: error = %v", name, err)
		}
		if typed(home) != "" {
			t.Errorf("%s: typed %q", name, typed(home))
		}
	}
}

func TestLoginDialogTakesNoKeys(t *testing.T) {
	home, opts := resumable(t)
	opts.Binary = script(t, home, inputBox+"sleep 1\n"+"printf '\\033[2J\\033[H'\n"+dialog)
	s, err := Open(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	time.Sleep(2 * time.Second)
	if _, err := s.SendKeys("\\x1b[B\\r"); !isDialog(err) {
		t.Errorf("error = %v", err)
	}
	if typed(home) != "" {
		t.Errorf("typed %q", typed(home))
	}
}

func TestLoginDialogInTheDaemonIsNotLeftAlive(t *testing.T) {
	home, _ := machine(t)
	bin := script(t, home, dialog)
	c, socket := daemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	opts := Options{Binary: bin, SessionID: sessionA, PupptyeerSocket: socket}
	for _, start := range []func() error{
		func() error { _, _, err := LaunchDaemon(ctx, c, opts); return err },
		func() error { _, err := StartIdle(ctx, opts); return err },
	} {
		if err := start(); !isDialog(err) {
			t.Fatalf("error = %v", err)
		}
		time.Sleep(300 * time.Millisecond)
		live, err := ListDaemon(c)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range live {
			if s.Alive {
				t.Errorf("still alive: %+v", s)
			}
		}
	}
}

// liveSession starts a daemon session that shows an input box, and body a
// second later. It returns once body is on screen.
func liveSession(t *testing.T, body string) (home string, opts Options, c *client.Client) {
	t.Helper()
	home, opts = resumable(t)
	opts.Binary = script(t, home, inputBox+"sleep 1\nprintf '\\033[2J\\033[H'\n"+body)
	c, socket := daemon(t)
	opts.PupptyeerDaemon, opts.PupptyeerSocket = true, socket
	opts.SessionID, opts.Resume, opts.ResumeSet = sessionA, "", false
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, reused, err := LaunchDaemon(ctx, c, opts); err != nil || reused {
		t.Fatalf("launch: %v %v", reused, err)
	}
	t.Cleanup(func() { _ = DaemonSession(c, sessionA, "", socket).Kill() })
	time.Sleep(2 * time.Second)
	return home, opts, c
}

func alive(t *testing.T, c *client.Client) bool {
	t.Helper()
	time.Sleep(300 * time.Millisecond)
	live, err := ListDaemon(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range live {
		if s.Alive {
			return true
		}
	}
	return false
}

func TestLoginDialogInALiveSessionIsLeft(t *testing.T) {
	home, opts, c := liveSession(t, dialog)
	s := DaemonSession(c, sessionA, "", opts.PupptyeerSocket)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for name, use := range map[string]func() error{
		"keys":   func() error { _, err := s.SendKeys("1\\r"); return err },
		"prompt": func() error { _, err := s.Prompt(ctx, "hi"); return err },
		"wait":   func() error { return s.WaitReady(ctx, 5*time.Second) },
		"query":  func() error { _, err := ask(t, opts); return err },
	} {
		if err := use(); !isDialog(err) {
			t.Errorf("%s: error = %v", name, err)
		}
		if !alive(t, c) {
			t.Fatalf("%s: the session was ended", name)
		}
	}
	if typed(home) != "" {
		t.Errorf("typed %q", typed(home))
	}
}

func TestPermissionPromptQuotingTheDialog(t *testing.T) {
	home, opts, c := liveSession(t, say("$rule", "  Bash command", "  echo 'This session belongs to another account'",
		"  Do you want to proceed?", "  ❯ 1. Yes", "    2. No", "  Esc to cancel"))
	if _, err := DaemonSession(c, sessionA, "", opts.PupptyeerSocket).SendKeys("1"); err != nil {
		t.Fatal(err)
	}
	if !alive(t, c) || typed(home) != "1" {
		t.Errorf("typed %q", typed(home))
	}
}

// The dialog can come after claude was taken for ready. The call that started
// the session ends it.
func TestLoginDialogAfterReadyEndsAStartedSession(t *testing.T) {
	home, opts := resumable(t)
	opts.Binary = script(t, home, inputBox+"sleep 2\nprintf '\\033[2J\\033[H'\n"+dialog)
	c, socket := daemon(t)
	opts.PupptyeerDaemon, opts.PupptyeerSocket = true, socket
	opts.MCPConfig, opts.MCPSettle = []string{"none"}, 4*time.Second
	if _, err := ask(t, opts); !isDialog(err) {
		t.Fatalf("error = %v", err)
	}
	if alive(t, c) || typed(home) != "" {
		t.Errorf("alive, or typed %q", typed(home))
	}
}

// After the first prompt the dialog cannot come, and a menu below quoted text is
// answered as before.
func TestQuotedDialogAfterTheFirstPrompt(t *testing.T) {
	home, opts := resumable(t)
	opts.Binary = script(t, home, inputBox+"dd bs=1 count=3 of=/dev/null 2>/dev/null\n"+
		`printf '%s\n' '{"type":"user","message":{"role":"user","content":"hi"}}' '{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}}' >> "$HOME/.claude/projects/p/`+sessionA+".jsonl\"\n"+
		"printf '\\033[2J\\033[H'\n"+dialog)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s, err := Open(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Prompt(ctx, "hi"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	if _, err := s.SendKeys("1"); err != nil {
		t.Errorf("SendKeys: %v", err)
	}
}

// A resumed conversation can quote the dialog, above the input box.
func TestLoginDialogWordsInAConversation(t *testing.T) {
	home, opts := resumable(t)
	opts.Binary = filepath.Join(home, "claude")
	write(t, opts.Binary, "#!/bin/sh\nrule='──────────────────────'\n"+
		say("❯ This session belongs to another account", "● Copy this session to x?", "$rule", "❯ ", "$rule")+
		"printf '\\033[2A\\033[2C'\nread line\n"+
		`printf '%s\n' '{"type":"user","message":{"role":"user","content":"hi"}}' '{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"went on"}],"stop_reason":"end_turn"}}' >> "$HOME/.claude/projects/p/`+sessionA+".jsonl\"\nsleep 5\n")
	if err := os.Chmod(opts.Binary, 0o755); err != nil {
		t.Fatal(err)
	}
	answers(t, opts, "went on")
}
