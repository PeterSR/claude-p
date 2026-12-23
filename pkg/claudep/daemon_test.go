package claudep

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	client "github.com/PeterSR/pupptyeer/clients/go"
)

// daemon starts a pupptyeer daemon of its own on a temporary socket. Set
// PUPPTYEER_BIN to the pupptyeer executable to run these tests.
func daemon(t *testing.T) (*client.Client, string) {
	t.Helper()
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
	cmd := exec.Command(bin, "daemon")
	cmd.Env = append(os.Environ(), "PUPPTYEER_SOCK="+socket, "XDG_RUNTIME_DIR="+dir, "TMPDIR="+dir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	for i := 0; i < 50; i++ {
		if c, err := ConnectDaemon(socket); err == nil {
			t.Cleanup(func() { _ = c.Close() })
			return c, socket
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("daemon did not come up")
	return nil, ""
}

func TestDaemonSessionStaysOnItsAccount(t *testing.T) {
	home, bin := machine(t)
	work := twoAccounts(t, home)
	c, socket := daemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	opts := Options{Binary: bin, SessionID: sessionA, Account: "work", PupptyeerDaemon: true, PupptyeerSocket: socket}
	if _, _, err := LaunchDaemon(ctx, c, opts); err != nil {
		t.Fatal(err)
	}
	defer DaemonSession(c, sessionA, "", socket).Kill()

	// reattached by id, from an environment that says default
	answer, err := DaemonSession(c, sessionA, "", socket).Prompt(ctx, "hi")
	if err != nil || answer != work {
		t.Fatalf("answer = %q, %v", answer, err)
	}
	if entries, err := DaemonSession(c, sessionA, "", socket).ReadTranscript(0, false); err != nil || len(entries) != 1 {
		t.Errorf("entries = %v, %v", entries, err)
	}

	other := opts
	other.Account = "default"
	if _, _, err := LaunchDaemon(ctx, c, other); err == nil || !strings.Contains(err.Error(), "running on account work") {
		t.Errorf("LaunchDaemon on another account: %v", err)
	}
	if _, err := ask(t, other); err == nil || !strings.Contains(err.Error(), "running on account work") {
		t.Errorf("Query on another account: %v", err)
	}
	other.Account = "nope"
	if _, _, err := LaunchDaemon(ctx, c, other); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Errorf("LaunchDaemon on an unknown account: %v", err)
	}
	for _, account := range []string{"work", ""} {
		opts.Account = account
		answers(t, opts, work)
	}
}

func TestDaemonRestartResumes(t *testing.T) {
	home, bin := machine(t)
	work := twoAccounts(t, home)
	c, socket := daemon(t)
	opts := Options{Binary: bin, SessionID: sessionA, Account: "work", PupptyeerDaemon: true, PupptyeerSocket: socket}
	answers(t, opts, work)
	if err := DaemonSession(c, sessionA, "", socket).Kill(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)

	other := opts
	other.Account = ""
	if _, err := ask(t, other); err == nil || !strings.Contains(err.Error(), "but in work") {
		t.Errorf("restart on another account: %v", err)
	}
	answers(t, opts, work)
	defer DaemonSession(c, sessionA, "", socket).Kill()
	if args := started(home); !strings.Contains(args, "--resume\n"+sessionA) {
		t.Errorf("args = %q", args)
	}
}
