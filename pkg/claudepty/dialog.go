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

// loginDialogOptions are the answers of the two screens, without white space and
// in lower case. An option that is wrapped or goes on is known by its start;
// "Continue" only as a whole line.
var loginDialogOptions = []string{"exitclaudecode", "changelogin", "copyto", "goback", "continue,and"}

// HasLoginDialog reports whether the screen is claude asking which account a
// session of another account is to go on with: one of the headings, below it one
// of the dialog's own options highlighted and "enter to confirm", and no input
// box. A conversation, a prompt or a permission prompt can quote all of the text,
// but has none of those options highlighted.
func HasLoginDialog(screen string) bool {
	lines := strings.Split(screen, "\n")
	// the screen without white space, however it is wrapped, and the line that
	// each byte of it is on
	var bare strings.Builder
	var lineOf []int
	starts := make([]int, len(lines))
	for i, line := range lines {
		starts[i] = bare.Len()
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
	if end < 0 || !strings.Contains(text[end:], "entertoconfirm") || inputRowBelow(lines, lineOf[end-1]) {
		return false
	}
	for i := lineOf[end-1] + 1; i < len(lines); i++ {
		rest, ok := promptRowRemainder(lines[i])
		if !ok {
			continue
		}
		if strings.EqualFold(rest, "Continue") {
			return true
		}
		option := strings.TrimPrefix(text[starts[i]:], promptChar)
		for _, o := range loginDialogOptions {
			if strings.HasPrefix(option, o) {
				return true
			}
		}
	}
	return false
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

// promptMark is that a prompt was submitted through this handle. Until then the
// dialog is looked for before keys too. After it, keys are free, so that they can
// answer whatever claude asks; a prompt is always looked before, as claude can
// ask for the account later as well.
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
	for range 2 {
		screen, ok := SettleSnapshot(s, 100*time.Millisecond, 500*time.Millisecond)
		if !ok || !HasLoginDialog(screen) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return &LoginDialogError{}
}
