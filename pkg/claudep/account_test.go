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
)

func TestAccountIsStartedAndRead(t *testing.T) {
	home, bin := machine(t)
	work := twoAccounts(t, home)
	answers(t, Options{Binary: bin, Account: "work"}, work)
}

func TestAccountDefaultUnsetsConfigDir(t *testing.T) {
	home, bin := machine(t)
	work := twoAccounts(t, home)
	t.Setenv("CLAUDE_CONFIG_DIR", work)
	answers(t, Options{Binary: bin, Account: "default"}, "plain")
	if env, _ := os.ReadFile(filepath.Join(home, "env")); strings.Contains(string(env), "CLAUDE_CONFIG_DIR=") {
		t.Error("CLAUDE_CONFIG_DIR was set for default")
	}
}

func TestAccountOneAccountDefault(t *testing.T) {
	_, bin := machine(t) // nothing there yet
	answers(t, Options{Binary: bin, Account: "default"}, "plain")
}

func TestAccountThatCannotBeUsedStartsNothing(t *testing.T) {
	home, bin := machine(t)
	twoAccounts(t, home)
	if err := os.Symlink(filepath.Join(home, "gone"), filepath.Join(home, ".claude-gone")); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"nope", "gone", "../x"} {
		_, err := ask(t, Options{Binary: bin, Account: ref})
		if err == nil || !strings.Contains(err.Error(), ref) {
			t.Errorf("account %q: error = %v", ref, err)
		}
		if started(home) != "" {
			t.Fatalf("account %q: claude was started", ref)
		}
	}
}

func TestResumeOwnSession(t *testing.T) {
	home, bin := machine(t)
	transcriptOf(t, filepath.Join(home, ".claude"), sessionA, orgHome)
	write(t, filepath.Join(home, ".claude.json"), globalConfig(orgHome))
	res, err := ask(t, Options{Binary: bin, Resume: sessionA, ResumeSet: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.SessionID != sessionA || res.FinalText != "plain" {
		t.Errorf("result = %+v", res)
	}
	if args := started(home); !strings.Contains(args, "--resume\n"+sessionA) || strings.Contains(args, "--session-id") ||
		strings.Contains(args, "--allow-account-switch") {
		t.Errorf("args = %q", args)
	}
}

func TestResumeAfterTheLoginChangedOrganization(t *testing.T) {
	for _, account := range []string{"", "default"} {
		home, bin := machine(t)
		transcriptOf(t, filepath.Join(home, ".claude"), sessionA, orgWork)
		write(t, filepath.Join(home, ".claude.json"), globalConfig(orgHome))
		opts := Options{Binary: bin, Account: account, Resume: sessionA, ResumeSet: true}

		_, err := ask(t, opts)
		if !errors.Is(err, claudepty.ErrOrganizationChange) || !strings.Contains(err.Error(), orgWork) ||
			!strings.Contains(err.Error(), "org a") || !strings.Contains(err.Error(), "--allow-org-change") {
			t.Fatalf("account %q: error = %v", account, err)
		}
		if started(home) != "" {
			t.Fatal("claude was started")
		}

		opts.AllowOrgChange = true
		if _, err := ask(t, opts); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(started(home), "--allow-account-switch") {
			t.Errorf("args = %q", started(home))
		}
	}
}

func TestResumeSessionOfAnotherAccount(t *testing.T) {
	home, bin := machine(t)
	work := twoAccounts(t, home)
	transcriptOf(t, work, sessionA, orgWork)
	for _, account := range []string{"", "default"} {
		_, err := ask(t, Options{Binary: bin, Account: account, Resume: sessionA, ResumeSet: true})
		if err == nil || !strings.Contains(err.Error(), "but in work") {
			t.Errorf("account %q: error = %v", account, err)
		}
		if started(home) != "" {
			t.Fatal("claude was started")
		}
	}
	answers(t, Options{Binary: bin, Account: "work", Resume: sessionA, ResumeSet: true}, work)
}

func TestResumeSameIDInTwoAccounts(t *testing.T) {
	home, bin := machine(t)
	work := twoAccounts(t, home)
	transcriptOf(t, filepath.Join(home, ".claude"), sessionA, orgHome)
	transcriptOf(t, work, sessionA, orgWork)
	answers(t, Options{Binary: bin, Account: "work", Resume: sessionA, ResumeSet: true}, work)
	answers(t, Options{Binary: bin, Account: "default", Resume: sessionA, ResumeSet: true}, "plain")
}

func TestReadingByIDLooksInEveryAccount(t *testing.T) {
	home, _ := machine(t)
	work := twoAccounts(t, home)
	write(t, filepath.Join(work, "projects", "p", sessionA+".jsonl"),
		`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"hi"}]}}`+"\n"+`{"type":"system","subtype":"turn_duration"}`+"\n")

	entries, err := ReadTranscript(sessionA, 0, false)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %v, %v", entries, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, done, err := AwaitTurn(ctx, sessionA, 0); err != nil || !done {
		t.Errorf("done = %v, %v", done, err)
	}
	if got := claudepty.JSONLPath(sessionA); !strings.HasPrefix(got, work) {
		t.Errorf("JSONLPath = %q", got)
	}
}

// A switch of the link ~/.claude while claude runs moves where it writes.
func TestTranscriptsFollowASwitchedLink(t *testing.T) {
	home, _ := machine(t)
	a, b := filepath.Join(home, "a"), filepath.Join(home, "b")
	transcriptOf(t, b, sessionA, orgHome)
	if err := os.MkdirAll(a, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, ".claude")
	if err := os.Symlink(a, link); err != nil {
		t.Fatal(err)
	}
	tx := claudepty.AnyTranscripts()
	if dirs := tx.Dirs(); len(dirs) != 1 || dirs[0] != filepath.Join(link, "projects") {
		t.Fatalf("dirs = %v", dirs)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(b, link); err != nil {
		t.Fatal(err)
	}
	if tx.Path(sessionA) == "" {
		t.Error("not found after the switch")
	}
}
