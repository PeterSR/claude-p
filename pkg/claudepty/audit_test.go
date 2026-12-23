package claudepty

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	client "github.com/PeterSR/pupptyeer/clients/go"
)

func TestTrustMenuInAConversationIsNotAnswered(t *testing.T) {
	for name, conv := range map[string][]string{
		"no first":  {"● The dialog looks like this:", "  Trust this repository?", "  ❯ No, exit", "    Yes, I trust this repository"},
		"yes first": {"● The dialog looks like this:", "  Do you trust this folder?", "  ❯ Yes, I trust this folder", "    No, exit"},
	} {
		lines := append(conv, "────────────────────────", "❯ ", "────────────────────────")
		writes, err := waitAndWrites(t, screenWithCursor(Cursor{Row: len(conv) + 1, Col: 2, Visible: true}, lines...))
		if err != nil || len(writes) != 0 {
			t.Errorf("%s: writes = %q, %v", name, writes, err)
		}
	}
}

func TestHomeFolderTrustIsNotAnswered(t *testing.T) {
	menu := func(no, yes string) *Screen {
		return screenOf("Trust this repository and your home folder?", "/home/x", no+" No, exit", yes+" Yes, I trust this repository and my home folder")
	}
	for _, screen := range []*Screen{menu(" ❯", "  "), menu("  ", " ❯")} {
		writes, err := waitAndWrites(t, screen, screenOf("", "❯ "))
		if !errors.Is(err, ErrHomeFolderTrust) || len(writes) != 0 {
			t.Errorf("writes = %q, %v", writes, err)
		}
	}
}

// echoSession shows what was typed in its input box.
type echoSession struct{ fakeSession }

func (e *echoSession) CaptureScreen(time.Duration, time.Duration) (*Screen, error) {
	return screenOf("● hi", "──────────────", "❯ "+strings.Join(e.writeStrings(), ""), "──────────────"), nil
}

func TestPromptThatQuotesTheDialog(t *testing.T) {
	e := &echoSession{}
	err := SendPrompt(e, `Why does claude show "This session belongs to another account" with "enter to confirm" below?`)
	if err != nil || len(e.writeStrings()) != 2 {
		t.Errorf("writes = %q, %v", e.writeStrings(), err)
	}
}

type markedSession struct {
	fakeSession
	promptMark
}

func TestDialogBeforeALaterPrompt(t *testing.T) {
	dialog := screenOf("● hi", "  This session belongs to another account, so nothing was sent.", "  ❯ Exit Claude Code", "    Change login", "  enter to confirm · esc to exit")
	s := &markedSession{fakeSession: fakeSession{screens: []*Screen{screenOf("❯ ")}}}
	if err := SendPrompt(s, "one"); err != nil {
		t.Fatal(err)
	}
	s.screens = []*Screen{dialog}
	var d *LoginDialogError
	if err := SendPrompt(s, "two"); !errors.As(err, &d) || len(s.writeStrings()) != 2 {
		t.Errorf("writes = %q, %v", s.writeStrings(), err)
	}
	// keys stay free
	if _, err := SendKeys(s, "1"); err != nil {
		t.Error(err)
	}
}

func transcript(t *testing.T, elem ...string) string {
	t.Helper()
	path := filepath.Join(elem...)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAnIDIsNotAPath(t *testing.T) {
	root := t.TempDir()
	projects := filepath.Join(root, "a", "projects")
	transcript(t, projects, "p", "x.jsonl")
	transcript(t, root, "elsewhere", "secret.jsonl")
	for _, id := range []string{"../../../elsewhere/secret", "../p/x", `..\x`, ".."} {
		if p := TranscriptsIn(projects).Path(id); p != "" {
			t.Errorf("%q: %s", id, p)
		}
	}
	// a subagent's transcript is deeper down, and is still found
	transcript(t, projects, "p", "s", "subagents", "agent-abc.jsonl")
	if TranscriptsIn(projects).Path("agent-abc") == "" {
		t.Error("subagent transcript not found")
	}
}

func TestSlowTurn(t *testing.T) {
	root := t.TempDir()
	one := filepath.Join(root, "one")
	path := transcript(t, one, "p", "x.jsonl")
	link := filepath.Join(root, "link")
	if err := os.Symlink(one, link); err != nil {
		t.Skip(err)
	}
	other := filepath.Join(root, "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	// nothing grows in time: with one transcript it is that one
	for _, dirs := range [][]string{{one, link}, {one, other}} {
		tx := TranscriptsIn(dirs...)
		got, since := tx.Turn("x", tx.Ends("x"), 200*time.Millisecond)
		if filepath.Base(got) != "x.jsonl" || since != 3 {
			t.Errorf("%v: %q %d", dirs, got, since)
		}
	}
	// with several it cannot be told
	transcript(t, other, "p", "x.jsonl")
	tx := TranscriptsIn(filepath.Dir(filepath.Dir(path)), other)
	if got, _ := tx.Turn("x", tx.Ends("x"), 200*time.Millisecond); got != "" {
		t.Errorf("several: %q", got)
	}
}

func TestOnlyTheCreatorOfASessionMayEndIt(t *testing.T) {
	bin := os.Getenv("PUPPTYEER_BIN")
	if bin == "" {
		t.Skip("set PUPPTYEER_BIN to run")
	}
	dir, err := os.MkdirTemp("", "pt") // a socket path has to be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	cmd := exec.CommandContext(context.Background(), bin, "daemon")
	cmd.Env = append(os.Environ(), "PUPPTYEER_SOCK="+socket, "XDG_RUNTIME_DIR="+dir, "TMPDIR="+dir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	var c *client.Client
	for i := 0; i < 50; i++ {
		if c, err = client.Connect(client.WithSocket(socket)); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	l := ClaudeLaunch{Binary: filepath.Join(dir, "claude"), Cwd: dir, Env: os.Environ()}
	if err := os.WriteFile(l.Binary, []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	id := NewSessionID()
	defer c.Kill(id)
	for _, want := range []bool{true, false} {
		got, created, err := newSession(c, l.Binary, l, id)
		if err != nil || got != id || created != want {
			t.Errorf("newSession = %q, %v, %v; want created %v", got, created, err, want)
		}
	}
}

// claude started in the home folder asks the plain question, with a remark.
func TestPlainTrustQuestionInTheHomeFolderIsAnswered(t *testing.T) {
	menu := func(no, yes string) *Screen {
		return screenOf("Trust this folder?", "/home/claude", "This is your home folder, so Yes lasts for this session only.",
			no+" No, exit", yes+" Yes, I trust this folder")
	}
	writes, err := waitAndWrites(t, menu(" ❯", "  "), menu("  ", " ❯"), screenOf("", "❯ "))
	if err != nil || len(writes) != 2 {
		t.Errorf("err = %v, writes = %q; want Down and Enter", err, writes)
	}
}

func TestEveryOptionOfTheLoginDialogCounts(t *testing.T) {
	for _, option := range []string{"Exit Claude Code", "Change login", "Copy to a@b.c and continue", "Continue", "Continue, and don't ask again for a@b.c", "Go Back"} {
		if !HasLoginDialog("This session belongs to another account\n❯ " + option + "\nenter to confirm · esc to exit") {
			t.Errorf("not recognised with %q highlighted", option)
		}
	}
}
