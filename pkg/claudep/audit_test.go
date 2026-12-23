package claudep

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PeterSR/claude-p/pkg/claudepty"
)

func childEnv(t *testing.T, home string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(home, "env"))
	if err != nil {
		t.Fatal(err)
	}
	return "\n" + string(b)
}

func TestSwitchedLinkDaemon(t *testing.T) {
	home, bin := machine(t)
	a, b := filepath.Join(home, ".claude-a"), filepath.Join(home, ".claude-b")
	write(t, filepath.Join(a, ".claude.json"), globalConfig(orgHome))
	write(t, filepath.Join(b, ".claude.json"), globalConfig(orgWork))
	write(t, filepath.Join(home, ".claude.json"), globalConfig(orgHome))
	link := filepath.Join(home, ".claude")
	if err := os.Symlink(a, link); err != nil {
		t.Fatal(err)
	}
	c, socket := daemon(t)
	opts := Options{Binary: bin, SessionID: sessionA, PupptyeerDaemon: true, PupptyeerSocket: socket, Timeout: 8 * time.Second}
	answers(t, opts, "plain")
	defer DaemonSession(c, sessionA, "", socket).Kill()

	os.Remove(link)
	if err := os.Symlink(b, link); err != nil {
		t.Fatal(err)
	}
	// the record stays in a, and claude writes on in b
	answers(t, opts, "plain")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	s := DaemonSession(c, sessionA, "", socket)
	if answer, err := s.Prompt(ctx, "hi"); err != nil || answer != "plain" {
		t.Errorf("Prompt = %q, %v", answer, err)
	}
	since, path, err := DaemonSession(c, sessionA, "", socket).StartTurn("hi")
	if err != nil || !strings.Contains(path, ".claude-b") {
		t.Errorf("StartTurn = %d %q %v", since, path, err)
	}
	if _, done, err := AwaitTurnIn(ctx, s.ProjectsDirs(), sessionA, since); err != nil || !done {
		t.Errorf("AwaitTurnIn = %v, %v", done, err)
	}

	// it cannot be told which account it is on, so asking for one is an error
	for _, account := range []string{"a", "b"} {
		o := opts
		o.Account = account
		if _, err := ask(t, o); err == nil || !strings.Contains(err.Error(), "cannot be told") {
			t.Errorf("account %s: %v", account, err)
		}
	}
}

func TestChosenAccountUsesItsOwnLogin(t *testing.T) {
	home, bin := machine(t)
	work := twoAccounts(t, home)
	for _, k := range []string{"ANTHROPIC_PROFILE", "CLAUDE_CODE_USE_BEDROCK"} {
		t.Setenv(k, "1")
	}
	answers(t, Options{Binary: bin, Account: "work"}, work)
	if env := childEnv(t, home); strings.Contains(env, "ANTHROPIC_PROFILE=") || strings.Contains(env, "BEDROCK") {
		t.Errorf("env = %s", env)
	}
	// without an account nothing changes
	answers(t, Options{Binary: bin}, "plain")
	if env := childEnv(t, home); !strings.Contains(env, "ANTHROPIC_PROFILE=1") {
		t.Errorf("env = %s", env)
	}
	// a helper in the account's own settings is its login
	write(t, filepath.Join(work, "settings.json"), `{"apiKeyHelper":"/bin/key"}`)
	answers(t, Options{Binary: bin, Account: "work"}, work)

	// an environment of the caller's own keeps what it has
	s, err := claudepty.StartInproc(claudepty.ClaudeLaunch{Binary: bin, Account: "work",
		Env: []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "ANTHROPIC_API_KEY=mine"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Kill()
	if err := claudepty.WaitForReady(context.Background(), s, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(childEnv(t, home), "ANTHROPIC_API_KEY=mine") {
		t.Error("the caller's key was taken out")
	}
}

func TestRedirectedAccountStartsNothing(t *testing.T) {
	home, bin := machine(t)
	work := twoAccounts(t, home)
	write(t, filepath.Join(work, "settings.json"), `{"env":{"CLAUDE_CONFIG_DIR":"`+filepath.Join(home, "else")+`"}}`)
	_, err := ask(t, Options{Binary: bin, Account: "work", Timeout: 5 * time.Second})
	if err == nil || !strings.Contains(err.Error(), "CONFIG_DIR_REDIRECTED") || started(home) != "" {
		t.Errorf("err = %v, started %q", err, started(home))
	}
}

// Only a session id is checked before the start.
func TestContinuationWithoutAnIDGoesThrough(t *testing.T) {
	for _, o := range []Options{
		{ContinueSession: true, ForkSession: true},
		{Resume: "my session", ResumeSet: true, ForkSession: true},
		{FromPR: "12", FromPRSet: true, ForkSession: true},
	} {
		for _, account := range []string{"", "default"} {
			home, bin := machine(t)
			twoAccounts(t, home)
			o.Binary, o.Account, o.Timeout = bin, account, 5*time.Second
			if _, err := ask(t, o); err != nil {
				t.Errorf("%+v: %v", o, err)
			}
		}
	}
}

func TestEveryCopyIsChecked(t *testing.T) {
	home, bin := machine(t)
	old := filepath.Join(home, ".claude", "projects", "q", sessionA+".jsonl")
	write(t, old, `{"type":"session-owner","accountUuid":"`+orgWork+`","organizationUuid":"`+orgWork+`"}`+"\n")
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	transcriptOf(t, filepath.Join(home, ".claude"), sessionA, orgHome)
	write(t, filepath.Join(home, ".claude.json"), globalConfig(orgHome))
	_, err := ask(t, Options{Binary: bin, Resume: sessionA, ResumeSet: true, Timeout: 5 * time.Second})
	if !errors.Is(err, claudepty.ErrOrganizationChange) || started(home) != "" {
		t.Errorf("err = %v", err)
	}
}

// --allow-account-switch does nothing for an interactive claude.
func TestResumeGetsNoFurtherArguments(t *testing.T) {
	home, bin := machine(t)
	transcriptOf(t, filepath.Join(home, ".claude"), sessionA, orgHome)
	write(t, filepath.Join(home, ".claude.json"), globalConfig(orgHome))
	answers(t, Options{Binary: bin, Resume: sessionA, ResumeSet: true}, "plain")
	if args := started(home); strings.Contains(args, "--allow-account-switch") {
		t.Errorf("args = %q", args)
	}
}

func TestTwoStartsOfOneIDOnTwoAccounts(t *testing.T) {
	home, bin := machine(t)
	twoAccounts(t, home)
	c, socket := daemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	for range 10 {
		id := claudepty.NewSessionID()
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for j, account := range []string{"work", "default"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				c2, err := ConnectDaemon(socket)
				if err != nil {
					errs[j] = err
					return
				}
				defer c2.Close()
				_, _, errs[j] = LaunchDaemon(ctx, c2, Options{Binary: bin, SessionID: id, Account: account, PupptyeerSocket: socket})
			}()
		}
		wg.Wait()
		_ = DaemonSession(c, id, "", socket).Kill()
		if !slices.Contains(errs, nil) || errs[0] == nil && errs[1] == nil {
			t.Fatalf("errors = %v", errs)
		}
	}
}

func TestDefaultAccountLeavesALiveSession(t *testing.T) {
	home, bin := machine(t)
	work := twoAccounts(t, home)
	c, socket := daemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	opts := Options{Binary: bin, SessionID: sessionA, Account: "work", PupptyeerSocket: socket}
	if _, _, err := LaunchDaemon(ctx, c, opts); err != nil {
		t.Fatal(err)
	}
	defer DaemonSession(c, sessionA, "", socket).Kill()
	opts.Account, opts.DefaultAccount = "", "default"
	if _, reused, err := LaunchDaemon(ctx, c, opts); err != nil || !reused {
		t.Errorf("reused = %v, %v", reused, err)
	}
	// a new one is started on it
	opts.SessionID, opts.DefaultAccount, opts.PupptyeerDaemon = "", "work", false
	answers(t, opts, work)
}
