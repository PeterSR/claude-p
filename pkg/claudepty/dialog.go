package claudepty

import (
	"strings"
	"sync/atomic"
	"time"
	"unicode"
)

// LoginDialogError is that claude, going on with a session, asks on screen
// whether to do so although it belongs to another account. Nothing is typed
// there: what it offers sends the conversation to that account, as a copy with a
// new id, which is for the user to choose.
type LoginDialogError struct{}

func (*LoginDialogError) Error() string {
	return "Claude Code asks whether to continue a session that belongs to another account, which is not answered for you. " + byHand
}

// loginDialogTexts are the headings of the two screens of the dialog, without
// white space and in lower case.
var loginDialogTexts = []string{"thissessionbelongstoanotheraccount", "copythissessionto"}

// HasLoginDialog reports whether the screen is claude asking whether to continue
// a session of another account. The dialog is drawn below the conversation and
// in place of the input box. A conversation can quote it, so a screen with an
// input row below the last such text is not the dialog.
func HasLoginDialog(screen string) bool {
	lines := strings.Split(screen, "\n")
	// the screen without white space, however it is wrapped, and the line that
	// each byte of it is on
	var bare strings.Builder
	var lineOf []int
	for i, line := range lines {
		for _, r := range line {
			if unicode.IsSpace(r) {
				continue
			}
			n, _ := bare.WriteRune(unicode.ToLower(r))
			for range n {
				lineOf = append(lineOf, i)
			}
		}
	}
	text, end := bare.String(), -1
	for _, t := range loginDialogTexts {
		if at := strings.LastIndex(text, t); at >= 0 {
			end = max(end, at+len(t))
		}
	}
	if end < 0 {
		return false
	}
	for i := lineOf[end-1] + 1; i < len(lines); i++ {
		if isInputRow(lines, i) {
			return false
		}
	}
	return true
}

// isInputRow reports whether line i is claude's input box: a "❯" with nothing or
// its suggestion, or with whatever was typed, right below the rule of the box.
func isInputRow(lines []string, i int) bool {
	rest, ok := promptRowRemainder(lines[i])
	if !ok {
		return false
	}
	return rest == "" || strings.HasPrefix(rest, "Try ") || i > 0 && strings.Contains(lines[i-1], "──────────")
}

// promptMark is that a prompt was submitted through this handle. The dialog is
// only there before the first one, so it is not looked for after that.
type promptMark struct{ submitted atomic.Bool }

func (m *promptMark) promptSubmitted()   { m.submitted.Store(true) }
func (m *promptMark) hasSubmitted() bool { return m.submitted.Load() }

type marked interface {
	promptSubmitted()
	hasSubmitted() bool
}

// checkLoginDialog looks at the screen of a claude before it is typed to. The
// dialog has to be there in two looks in a row.
func checkLoginDialog(s PTYSession) error {
	if m, ok := s.(marked); ok && m.hasSubmitted() {
		return nil
	}
	for range 2 {
		screen, ok := SettleSnapshot(s, 100*time.Millisecond, 500*time.Millisecond)
		if !ok || !HasLoginDialog(screen) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return leaveLoginDialog(s)
}

// leaveLoginDialog ends claude, also one that a daemon would keep, so that
// nothing is typed into the dialog later.
func leaveLoginDialog(s PTYSession) error {
	_ = s.Kill()
	return &LoginDialogError{}
}
