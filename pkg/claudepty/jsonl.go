package claudepty

import (
	"os"
	"path/filepath"
	"strings"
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

func newestIn(projectsDirs []string, sessionID string) string {
	suffix := sessionID + ".jsonl"
	var best string
	var bestT time.Time
	for _, dir := range projectsDirs {
		// Walk does not follow a root that is a link, as a shared projects
		// folder is.
		root, err := filepath.EvalSymlinks(dir)
		if err != nil {
			continue
		}
		_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return nil
			}
			if info.IsDir() {
				return nil
			}
			if !strings.HasSuffix(info.Name(), suffix) {
				return nil
			}
			if info.ModTime().After(bestT) {
				best = path
				bestT = info.ModTime()
			}
			return nil
		})
	}
	return best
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
// continued conversation) and only see the new turn.
func JSONLOffset(sessionID string) int64 {
	return AnyTranscripts().Offset(sessionID)
}

// WaitForJSONL polls JSONLPath until the file appears or the deadline
// passes. Useful right after a `claude --session-id <id>` invocation
// when you want to start streaming events as soon as the file exists.
func WaitForJSONL(sessionID string, budget time.Duration) string {
	return AnyTranscripts().Wait(sessionID, budget)
}
