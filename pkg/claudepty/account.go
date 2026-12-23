package claudepty

// Which account a claude runs on, and so where it writes. Every answer about
// accounts and their directories is that of claude-code-multi-account.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	multiaccount "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// ErrOrganizationChange is in the chain of the error for a session whose
// conversation may reach another organization by going on. Only the user decides
// that, in Claude Code.
var ErrOrganizationChange = errors.New("the conversation may reach another organization")

// inputsFor is what the library knows about a claude started with env in cwd.
func inputsFor(env []string, cwd string) (multiaccount.Inputs, error) {
	in, err := multiaccount.FromProcess()
	if err != nil {
		return in, err
	}
	in.Env = map[string]string{}
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			continue
		}
		if up := strings.ToUpper(k); in.Platform == multiaccount.PlatformWin32 && (strings.HasPrefix(up, "CLAUDE") ||
			strings.HasPrefix(up, "ANTHROPIC") || strings.HasSuffix(up, "APPDATA") || up == "USERPROFILE") {
			k = up
		}
		in.Env[k] = v
	}
	if home := in.Env[homeVar()]; home != "" {
		in.Home = home
	}
	if cwd != "" {
		if abs, err := filepath.Abs(cwd); err == nil {
			in.Cwd = abs
		}
	}
	return in, nil
}

func homeVar() string {
	if runtime.GOOS == "windows" {
		return "USERPROFILE"
	}
	return "HOME"
}

// configDirOf is the CLAUDE_CONFIG_DIR that claude is started with, absolute, or
// "" when it has none. A relative one is relative to claude's working directory.
func configDirOf(in multiaccount.Inputs) string {
	v := in.Env[multiaccount.EnvConfigDir]
	if v != "" && !filepath.IsAbs(v) {
		v = filepath.Join(in.Cwd, v)
	}
	return v
}

// ownDirs are the projects directories that a claude started with env writes to.
func ownDirs(env []string, cwd string) []string {
	in, err := inputsFor(env, cwd)
	if err != nil {
		in = multiaccount.Inputs{Env: map[string]string{}}
		for _, kv := range env {
			if k, v, ok := strings.Cut(kv, "="); ok {
				in.Env[k] = v
			}
		}
		in.Home, _ = os.UserHomeDir()
		in.Cwd = cwd
	}
	v := configDirOf(in)
	if v == "" {
		// Plain claude follows ~/.claude, also when that link is switched
		// while it runs, so the path through the link is kept.
		if in.Home == "" {
			return nil
		}
		return []string{filepath.Join(in.Home, ".claude", "projects")}
	}
	if err == nil {
		if a, err := multiaccount.AccountAt(in, v, multiaccount.DetectOptions{NoLogins: true}); err == nil {
			return []string{a.ProjectsDir}
		}
	}
	return []string{filepath.Join(v, "projects")}
}

// transcriptsOfEnv looks where a claude started with env writes.
func transcriptsOfEnv(env []string, cwd string) *Transcripts {
	return &Transcripts{resolve: func() ([]string, func() []string) { return ownDirs(env, cwd), nil }}
}

// AnyTranscripts looks for a session that is known by its id alone: first in the
// account that claude started with SubscriptionEnv() runs on, then in the other
// accounts of this machine.
func AnyTranscripts() *Transcripts {
	env := SubscriptionEnv()
	return &Transcripts{resolve: func() ([]string, func() []string) {
		return ownDirs(env, ""), func() []string { return allDirs(env) }
	}}
}

func allDirs(env []string) []string {
	in, err := inputsFor(env, "")
	if err != nil {
		return nil
	}
	found, err := multiaccount.Detect(in, multiaccount.DetectOptions{NoLogins: true})
	if err != nil {
		return nil
	}
	var dirs []string
	for _, a := range found.Accounts {
		dirs = append(dirs, a.ProjectsDir)
	}
	return dirs
}

// selectAccount is the one account that ref means. There is no other choice
// when it is unknown or cannot be used.
func selectAccount(in multiaccount.Inputs, ref string) (multiaccount.DetectedAccount, error) {
	var none multiaccount.DetectedAccount
	found, err := multiaccount.SelectAccounts(in, []string{ref}, multiaccount.DetectOptions{NoLogins: true})
	if err != nil {
		return none, fmt.Errorf("account %q: %w", ref, err)
	}
	if len(found) != 1 {
		var names []string
		for _, a := range found {
			names = append(names, a.Label)
		}
		return none, fmt.Errorf("account %q means %d accounts (%s): name one", ref, len(found), strings.Join(names, ", "))
	}
	return found[0], nil
}

// currentAccount is the account that claude started with in.Env runs on.
func currentAccount(in multiaccount.Inputs) (multiaccount.DetectedAccount, error) {
	found, err := multiaccount.Detect(in, multiaccount.DetectOptions{NoLogins: true})
	if err == nil && found.Current != nil {
		return *found.Current, nil
	}
	if v := configDirOf(in); v != "" {
		a, err := multiaccount.AccountAt(in, v, multiaccount.DetectOptions{NoLogins: true})
		if err != nil {
			return multiaccount.DetectedAccount{}, err
		}
		return *a, nil
	}
	if err == nil {
		err = errors.New("no account")
	}
	return multiaccount.DetectedAccount{}, err
}

var sessionIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// IsSessionID reports whether s is a session id, and not, say, a search term
// that --resume also takes.
func IsSessionID(s string) bool { return sessionIDPattern.MatchString(s) }

// resumeTarget is the session id that l goes on with, or "".
func resumeTarget(l ClaudeLaunch) string {
	id := l.Resume
	args := claudeArgs(l.ExtraArgs)
	for i, a := range args {
		if id != "" {
			break
		}
		if (a == "--resume" || a == "-r") && i+1 < len(args) {
			id = args[i+1]
		} else if v, ok := strings.CutPrefix(a, "--resume="); ok {
			id = v
		}
	}
	if !IsSessionID(id) {
		return ""
	}
	return id
}

// loginOverrides are the variables that replace the login of an account: what
// the library takes out on top when it is asked to clear them.
func loginOverrides(in multiaccount.Inputs) ([]string, error) {
	plain, err := multiaccount.Env(in, "default", multiaccount.EnvOptions{})
	if err != nil {
		return nil, err
	}
	cleared, err := multiaccount.Env(in, "default", multiaccount.EnvOptions{ClearAuthOverrides: true})
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(cleared.Unset, func(name string) bool { return slices.Contains(plain.Unset, name) }), nil
}

// redirected is an error for an account whose settings send its sessions to
// another directory, where nobody would look for them. The library says so when
// it is asked for a session that the account does not have, as a new id is.
func redirected(in multiaccount.Inputs, a multiaccount.DetectedAccount) error {
	_, err := multiaccount.FindSession(in, NewSessionID(), multiaccount.FindSessionOptions{OnAccount: &a, NoLogins: true})
	var e *multiaccount.Error
	if errors.As(err, &e) && e.Code == multiaccount.CodeConfigDirRedirected {
		return e
	}
	return nil
}

// claudeArgs are the arguments that claude reads as flags.
func claudeArgs(args []string) []string {
	if i := slices.Index(args, "--"); i >= 0 {
		return args[:i]
	}
	return args
}

// prepare decides what is started for l: the whole environment, and for a
// session that goes on, how. It returns where that claude writes. Nothing has
// been started when it fails.
func prepare(l ClaudeLaunch) (ClaudeLaunch, *Transcripts, error) {
	env := l.Env
	if env == nil {
		env = SubscriptionEnv()
	}
	ref := l.Account
	if ref == "" {
		ref = l.DefaultAccount
	}
	var chosen *multiaccount.DetectedAccount
	if ref != "" {
		in, err := inputsFor(env, l.Cwd)
		if err != nil {
			return l, nil, fmt.Errorf("account %q: %w", ref, err)
		}
		a, err := selectAccount(in, ref)
		if err != nil {
			return l, nil, err
		}
		if err := redirected(in, a); err != nil {
			return l, nil, fmt.Errorf("account %q: %w", ref, err)
		}
		// last, over what was stripped or set
		change := a.LaunchEnv
		if l.Env == nil {
			overrides, err := loginOverrides(in)
			if err != nil {
				return l, nil, fmt.Errorf("account %q: %w", ref, err)
			}
			change.Unset = append(slices.Clone(change.Unset), overrides...)
		}
		env = multiaccount.ApplyEnv(in.Platform, env, change)
		chosen = &a
	}
	l.Env = env
	t := transcriptsOfEnv(env, l.Cwd)

	id := resumeTarget(l)
	if id == "" && l.ResumeIfExists && l.Resume == "" && IsSessionID(l.SessionID) {
		if t.Path(l.SessionID) != "" {
			l.Resume = l.SessionID
		}
		// also without a transcript here: it may be in another account
		id = l.SessionID
	}
	if safeID(id) {
		if err := continuation(env, l.Cwd, chosen, id); err != nil {
			return l, nil, err
		}
	}
	return l, t, nil
}

// continuation checks that the account may go on with session id. Without a
// chosen account, what the library cannot tell is left to claude, as before.
func continuation(env []string, cwd string, chosen *multiaccount.DetectedAccount, id string) error {
	unsure := func(err error) error {
		if chosen == nil {
			return nil
		}
		return fmt.Errorf("session %s: %w", id, err)
	}
	in, err := inputsFor(env, cwd)
	if err != nil {
		return unsure(err)
	}
	account := chosen
	if account == nil {
		a, err := currentAccount(in)
		if err != nil {
			return unsure(err)
		}
		account = &a
	}
	here, err := multiaccount.LocateSessionWith(in, id, multiaccount.LocateOptions{
		Accounts: []multiaccount.AccountPlace{account}, NoScan: true,
	})
	if err != nil {
		return unsure(err)
	}
	if len(here) == 0 {
		all, err := multiaccount.LocateSessionWith(in, id, multiaccount.LocateOptions{NoScan: true})
		if err != nil || len(all) == 0 {
			return nil // not found anywhere: claude says so
		}
		return fmt.Errorf("session %s is not in account %s but in %s: choose that account, a session is not moved",
			id, account.Label, strings.Join(accountNames(all), ", "))
	}
	// Claude can take any copy that the account has, so each has to allow it.
	for _, location := range here {
		orgs, err := multiaccount.OrganizationsFor(in, location, account)
		if err != nil {
			return unsure(err)
		}
		if orgs.Ask {
			var from []string
			for _, o := range orgs.From {
				from = append(from, o.String())
			}
			to := "not known"
			if orgs.To != nil {
				to = orgs.To.String()
			}
			return fmt.Errorf("session %s: %w, whose admins can then read it (it has been with: %s; account %s now: %s). %s",
				id, ErrOrganizationChange, orNotKnown(from), account.Label, to, byHand)
		}
	}
	return nil
}

// byHand is what the user does about a session that is not gone on with here.
const byHand = "Resume it once by hand with Claude Code, choose to copy it, and use the id of the copy from then on"

func orNotKnown(s []string) string {
	if len(s) == 0 {
		return "not known"
	}
	return strings.Join(s, ", ")
}

func accountNames(locations []multiaccount.SessionLocation) []string {
	var names []string
	for _, l := range locations {
		name := l.Account
		if name == "" {
			name = l.ConfigDir
		}
		names = append(names, name)
	}
	return names
}

// runsOn checks that the live claude of session id runs on the account ref. It
// stays on the account it was started on.
func runsOn(id, ref, cwd string) error {
	in, err := inputsFor(SubscriptionEnv(), cwd)
	if err != nil {
		return fmt.Errorf("account %q: %w", ref, err)
	}
	chosen, err := selectAccount(in, ref)
	if err != nil {
		return err
	}
	switch on, _ := liveOn(in, id); {
	case on == nil:
		return fmt.Errorf("session %s is running, and it cannot be told that it runs on account %s", id, chosen.Label)
	case on.Key != chosen.Key:
		return fmt.Errorf("session %s is running on account %s, not %s", id, on.Label, chosen.Label)
	}
	return nil
}

// runningTranscripts is where the live claude of session id writes.
func runningTranscripts(id, cwd string) *Transcripts {
	return &Transcripts{resolve: func() ([]string, func() []string) {
		env := SubscriptionEnv()
		others := func() []string { return allDirs(env) }
		in, err := inputsFor(env, cwd)
		if err != nil {
			return ownDirs(env, cwd), others
		}
		on, could := liveOn(in, id)
		if on == nil && len(could) == 0 {
			return ownDirs(env, cwd), others
		}
		if on != nil {
			could = []multiaccount.DetectedAccount{*on}
		}
		var dirs []string
		for _, a := range could {
			dirs = append(dirs, a.ProjectsDir)
		}
		// Plain claude follows ~/.claude, so where that leads now is looked at
		// too, unless the process is known to be elsewhere.
		plain := filepath.Join(in.Home, ".claude", "projects")
		if on == nil || slices.Contains(on.LaunchEnv.Unset, multiaccount.EnvConfigDir) || sameDir(plain, on.ProjectsDir) {
			dirs = append(dirs, plain)
		}
		return dirs, nil
	}}
}

func sameDir(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// liveOn says which account the live claude of session id runs on, nil when that
// cannot be told, and the accounts that it was recorded in. The daemon does not
// say, so the record that claude keeps of a running session does, with what the
// library tells of that process. Before there is a record, the transcript does.
func liveOn(in multiaccount.Inputs, id string) (on *multiaccount.DetectedAccount, recorded []multiaccount.DetectedAccount) {
	found, err := multiaccount.Detect(in, multiaccount.DetectOptions{NoLogins: true})
	if err != nil {
		return nil, nil
	}
	var pids []int
	for _, a := range found.Accounts {
		records, err := multiaccount.LiveSessionsFor(in, &a)
		if err != nil {
			continue
		}
		for _, r := range records.Sessions {
			if r.SessionID != nil && *r.SessionID == id && r.Status == multiaccount.SessionLive {
				recorded, pids = append(recorded, a), append(pids, r.PID)
			}
		}
	}
	if len(pids) == 1 {
		p, err := multiaccount.AccountOfProcess(in, pids[0], multiaccount.DetectOptions{NoLogins: true})
		if err == nil {
			on = p.Account
		}
		return on, recorded
	}
	if len(pids) == 0 {
		for _, a := range found.Accounts {
			if TranscriptsIn(a.ProjectsDir).Path(id) != "" {
				recorded = append(recorded, a)
			}
		}
		if len(recorded) == 1 {
			on = &recorded[0]
		}
	}
	return on, recorded
}

// TranscriptsOf is where the claude of sess writes.
func TranscriptsOf(sess PTYSession) *Transcripts {
	if s, ok := sess.(interface{ transcripts() *Transcripts }); ok {
		return s.transcripts()
	}
	return AnyTranscripts()
}
