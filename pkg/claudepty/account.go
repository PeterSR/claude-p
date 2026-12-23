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
	"strings"

	multiaccount "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// ErrOrganizationChange is in the chain of the error for a session that may only
// go on when the user has agreed (ClaudeLaunch.AllowOrgChange).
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
	for i, a := range l.ExtraArgs {
		if id != "" {
			break
		}
		if (a == "--resume" || a == "-r") && i+1 < len(l.ExtraArgs) {
			id = l.ExtraArgs[i+1]
		} else if v, ok := strings.CutPrefix(a, "--resume="); ok {
			id = v
		}
	}
	if !IsSessionID(id) {
		return ""
	}
	return id
}

// prepare decides what is started for l: the whole environment, and for a
// session that goes on, how. It returns where that claude writes. Nothing has
// been started when it fails.
func prepare(l ClaudeLaunch) (ClaudeLaunch, *Transcripts, error) {
	env := l.Env
	if env == nil {
		env = SubscriptionEnv()
	}
	var chosen *multiaccount.DetectedAccount
	if l.Account != "" {
		in, err := inputsFor(env, l.Cwd)
		if err != nil {
			return l, nil, fmt.Errorf("account %q: %w", l.Account, err)
		}
		a, err := selectAccount(in, l.Account)
		if err != nil {
			return l, nil, err
		}
		// last, over what was stripped or set
		env = multiaccount.ApplyEnv(in.Platform, env, a.LaunchEnv)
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
	if id != "" {
		extra, err := continuation(env, l.Cwd, chosen, id, l.AllowOrgChange)
		if err != nil {
			return l, nil, err
		}
		l.ExtraArgs = append(append([]string(nil), l.ExtraArgs...), extra...)
	}
	return l, t, nil
}

// continuation checks that the account may go on with session id, and returns
// the arguments that this takes beyond --resume <id>. Without a chosen account,
// what the library cannot tell is left to claude, as before.
func continuation(env []string, cwd string, chosen *multiaccount.DetectedAccount, id string, allow bool) ([]string, error) {
	unsure := func(err error) ([]string, error) {
		if chosen == nil {
			return nil, nil
		}
		return nil, fmt.Errorf("session %s: %w", id, err)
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
			return nil, nil // not found anywhere: claude says so
		}
		return nil, fmt.Errorf("session %s is not in account %s but in %s: choose that account, a session is not moved",
			id, account.Label, strings.Join(accountNames(all), ", "))
	}
	orgs, err := multiaccount.OrganizationsFor(in, here[0], account)
	if err != nil {
		return unsure(err)
	}
	if orgs.Ask && !allow {
		var from []string
		for _, o := range orgs.From {
			from = append(from, o.String())
		}
		to := "not known"
		if orgs.To != nil {
			to = orgs.To.String()
		}
		return nil, fmt.Errorf("session %s: %w, whose admins can then read it (it has been with: %s; account %s now: %s); allow it with AllowOrgChange (--allow-org-change)",
			id, ErrOrganizationChange, orNotKnown(from), account.Label, to)
	}
	if orgs.Resume != nil && len(orgs.Resume.Args) > 2 {
		return orgs.Resume.Args[2:], nil // after --resume <id>
	}
	return nil, nil
}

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
// stays on the account it was started on. The daemon does not say which that is,
// so the record that claude keeps of a running session does, and before there is
// one, the transcript.
func runsOn(id, ref, cwd string) error {
	in, err := inputsFor(SubscriptionEnv(), cwd)
	if err != nil {
		return fmt.Errorf("account %q: %w", ref, err)
	}
	chosen, err := selectAccount(in, ref)
	if err != nil {
		return err
	}
	switch on := accountsOf(in, id); {
	case len(on) == 1 && on[0].Key == chosen.Key:
		return nil
	case len(on) == 1:
		return fmt.Errorf("session %s is running on account %s, not %s", id, on[0].Label, chosen.Label)
	}
	return fmt.Errorf("session %s is running, and it cannot be told that it runs on account %s", id, chosen.Label)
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
		on := accountsOf(in, id)
		switch len(on) {
		case 0:
			return ownDirs(env, cwd), others
		case 1:
			// The environment it was started with, as far as it matters here.
			return ownDirs(multiaccount.ApplyEnv(in.Platform, env, on[0].LaunchEnv), cwd), nil
		}
		var dirs []string
		for _, a := range on {
			dirs = append(dirs, a.ProjectsDir)
		}
		return dirs, nil
	}}
}

// accountsOf are the accounts that have a live record of session id, and when
// none has, those that have its transcript.
func accountsOf(in multiaccount.Inputs, id string) []multiaccount.DetectedAccount {
	found, err := multiaccount.Detect(in, multiaccount.DetectOptions{NoLogins: true})
	if err != nil {
		return nil
	}
	var live, has []multiaccount.DetectedAccount
	for _, a := range found.Accounts {
		records, err := multiaccount.LiveSessionsFor(in, &a)
		if err == nil {
			for _, r := range records.Sessions {
				if r.SessionID != nil && *r.SessionID == id && r.Status == multiaccount.SessionLive {
					live = append(live, a)
					break
				}
			}
		}
	}
	if len(live) > 0 {
		return live
	}
	for _, a := range found.Accounts {
		if TranscriptsIn(a.ProjectsDir).Path(id) != "" {
			has = append(has, a)
		}
	}
	return has
}

// TranscriptsOf is where the claude of sess writes.
func TranscriptsOf(sess PTYSession) *Transcripts {
	if s, ok := sess.(interface{ transcripts() *Transcripts }); ok {
		return s.transcripts()
	}
	return AnyTranscripts()
}
