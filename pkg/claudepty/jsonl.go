package claudepty

import (
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Transcripts says where to look for the persisted JSONL of claude's sessions.
// Which directories that is, is decided once, on first use, and not again on
// each poll. Links are followed on every look, as claude follows them when it
// writes.
type Transcripts struct {
	once    sync.Once
	resolve func() (own []string, others func() []string)

	own        []string // projects directories of the account in question
	othersOnce sync.Once
	others     func() []string // where else to look when own has no match; nil: nowhere
	otherDirs  []string
}

// TranscriptsIn looks in the given projects directories and nowhere else.
func TranscriptsIn(projectsDirs ...string) *Transcripts {
	return &Transcripts{resolve: func() ([]string, func() []string) { return projectsDirs, nil }}
}

func (t *Transcripts) decide() {
	t.once.Do(func() { t.own, t.others = t.resolve() })
}

// Dirs returns the projects directories of the account in question.
func (t *Transcripts) Dirs() []string {
	t.decide()
	return t.own
}

// Path returns the most-recently-modified transcript of the session, or "" if
// there is none.
func (t *Transcripts) Path(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	t.decide()
	if p := newestIn(t.own, sessionID); p != "" {
		return p
	}
	if t.others == nil {
		return ""
	}
	t.othersOnce.Do(func() { t.otherDirs = t.others() })
	return newestIn(t.otherDirs, sessionID)
}

// Offset returns the current size in bytes of the session's transcript, or 0 if
// it does not exist yet.
func (t *Transcripts) Offset(sessionID string) int64 {
	p := t.Path(sessionID)
	if p == "" {
		return 0
	}
	fi, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return fi.Size()
}

// Wait polls Path until the file appears or the deadline passes.
func (t *Transcripts) Wait(sessionID string, budget time.Duration) string {
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		if p := t.Path(sessionID); p != "" {
			return p
		}
		time.Sleep(100 * time.Millisecond)
	}
	return ""
}

// filesIn are the transcripts of the session in the project folders of the
// given projects directories, each once.
func filesIn(projectsDirs []string, sessionID string) map[string]os.FileInfo {
	found := map[string]os.FileInfo{}
	for _, dir := range projectsDirs {
		// the real path, so that two ways to one file give one
		root, err := filepath.EvalSymlinks(dir)
		if err != nil {
			continue
		}
		folders, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, folder := range folders {
			path := filepath.Join(root, folder.Name(), sessionID+".jsonl")
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				found[path] = info
			}
		}
	}
	return found
}

func newestIn(projectsDirs []string, sessionID string) string {
	var best string
	var bestT time.Time
	for path, info := range filesIn(projectsDirs, sessionID) {
		if info.ModTime().After(bestT) {
			best = path
			bestT = info.ModTime()
		}
	}
	return best
}

// Ends are the sizes of the session's transcripts now. Take them before a prompt
// is sent, for Turn.
func (t *Transcripts) Ends(sessionID string) map[string]int64 {
	t.decide()
	ends := map[string]int64{}
	for path, info := range filesIn(t.own, sessionID) {
		ends[path] = info.Size()
	}
	if p := t.Path(sessionID); p != "" {
		if info, err := os.Stat(p); err == nil {
			ends[p] = info.Size()
		}
	}
	return ends
}

// Turn returns the transcript that a prompt sent after Ends is written to, and
// where in it the turn begins. Where the session can be in more than one
// directory, as after a switch of ~/.claude, it is the one that grows. The path
// is "" when there is none within budget.
func (t *Transcripts) Turn(sessionID string, ends map[string]int64, budget time.Duration) (path string, since int64) {
	t.decide()
	if len(t.own) < 2 {
		p := t.Wait(sessionID, budget)
		return p, ends[p]
	}
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		for p, info := range filesIn(t.own, sessionID) {
			if info.Size() > ends[p] {
				return p, ends[p]
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return "", 0
}

// JSONLPath returns the most-recently-modified persisted JSONL file claude
// saves for the given session ID. It looks in the account that claude started
// with SubscriptionEnv() runs on, and when that has none, in the other accounts
// of this machine. Returns "" if no such file exists.
func JSONLPath(sessionID string) string {
	return AnyTranscripts().Path(sessionID)
}

// JSONLOffset returns the current size in bytes of the session's persisted
// transcript, or 0 if it does not exist yet. Capture it BEFORE sending a new
// prompt so a tail can skip everything already written (prior turns of a
// continued conversation) and only see the new turn. Like JSONLPath it looks in
// the other accounts when this one has no transcript of the session.
func JSONLOffset(sessionID string) int64 {
	return AnyTranscripts().Offset(sessionID)
}

// WaitForJSONL polls JSONLPath until the file appears or the deadline
// passes. Useful right after a `claude --session-id <id>` invocation
// when you want to start streaming events as soon as the file exists.
func WaitForJSONL(sessionID string, budget time.Duration) string {
	return AnyTranscripts().Wait(sessionID, budget)
}
