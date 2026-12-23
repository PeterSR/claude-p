package claudepty

import (
	"context"
	"errors"
	"strings"
	"time"
)

// ErrProcessExited is returned when claude exited before the awaited event.
var ErrProcessExited = errors.New("claude process exited")

// ErrTrustNotAccepted is returned when the folder trust modal would not move
// to its accepting answer. Confirming it anyway would pick "No, exit".
var ErrTrustNotAccepted = errors.New("could not select Yes on the folder trust prompt")

// ErrHomeFolderTrust is returned when the trust question is also about the home
// folder. It is not answered: trusting that is for the user to decide.
var ErrHomeFolderTrust = errors.New("Claude Code asks to trust your home folder too, which is not answered for you: " +
	"start claude there by hand and answer it, or run in another folder")

// ErrTimeout is returned when an interactive wait exhausts its budget.
var ErrTimeout = errors.New("interactive orchestrator timeout")

// readySettle is how long the screen must be quiet before we trust a snapshot
// for readiness/trust decisions.
const readySettle = 400 * time.Millisecond

// trustRedrawWait is how long a Down on the trust menu is given to show
// before it is taken as lost and pressed again. A variable so tests can
// shorten it.
var trustRedrawWait = 2 * time.Second

// WaitForReady drives the "trust this folder" (or repository) modal and waits for claude's
// input prompt to appear, using rendered-screen settle (server/lib-side) rather
// than raw-byte polling. Returns nil once the main input row is visible.
//
// When claude asks whether to continue a session of another account, nothing is
// typed and the error is a *LoginDialogError. The session is left as it is: a
// caller that started it ends it.
func WaitForReady(ctx context.Context, s PTYSession, budget time.Duration) error {
	deadline := time.Now().Add(budget)
	styleHandled := false
	trustHandled := false
	trustMoves := 0
	dialogLooks := 0
	// movedAt is when the last Down was pressed. A capture can come back
	// before claude has handled it (the settle window counts from the last
	// output, so a quiet modal is captured at once), and the two-row menu
	// wraps, so a second Down sent while the first is still queued would land
	// back on "No", with an Enter pressed on the stale "Yes" queued behind it.
	var movedAt time.Time

	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if exited, _ := s.Exited(); exited {
			return ErrProcessExited
		}

		// Capturing with a settle window blocks until the grid is quiet (or the
		// short per-capture timeout elapses), which paces this loop without a
		// manual sleep.
		scr, err := s.CaptureScreen(readySettle, 1500*time.Millisecond)
		if err != nil || scr == nil || len(scr.Lines) == 0 {
			continue
		}
		screen := scr.Text()
		lower := strings.ToLower(screen)

		// Before anything is typed, and before its choice can be taken for
		// the input row. Two looks in a row, as a screen can be half drawn.
		if HasLoginDialog(screen) {
			if dialogLooks++; dialogLooks == 2 {
				return &LoginDialogError{}
			}
			continue
		}
		dialogLooks = 0

		// The first-run text-style picker shows before the trust modal. Its
		// highlighted theme row is a "❯" selection that ReadyForInput can't
		// distinguish from real input, so accept the auto-detected default.
		if !styleHandled && HasStylePicker(screen) {
			if err := s.WriteInput([]byte("\r")); err != nil {
				return err
			}
			styleHandled = true
			continue
		}

		if _, menu := TrustSelection(screen); menu && !trustHandled && namesHomeFolder(screen) {
			return ErrHomeFolderTrust
		}

		// The trust modal can appear a beat after boot, so keep watching for
		// it until the prompt shows — don't mark it "handled" just because an
		// early screen didn't have it yet (that would skip a late modal).
		if !trustHandled && (strings.Contains(lower, "trust this folder") || strings.Contains(lower, "do you trust") ||
			strings.Contains(lower, "trust this repository")) {
			// Which answer is preselected has changed between versions, so
			// move to "Yes" first (Enter on "No, exit" quits claude) and only
			// confirm once it is highlighted. Without the menu's shape on
			// screen the phrase is only text (a transcript about trust, or a
			// modal still drawing), so nothing is pressed and the ready check
			// below gets its turn.
			if yes, found := TrustSelection(screen); found {
				// Down from "No" always lands on "Yes", so "No" shortly
				// after a Down means claude has not handled it yet.
				if !yes && !movedAt.IsZero() && time.Since(movedAt) < trustRedrawWait {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(50 * time.Millisecond):
					}
					continue
				}
				movedAt = time.Time{}
				if !yes {
					if trustMoves >= 3 {
						return ErrTrustNotAccepted
					}
					if err := s.WriteInput([]byte("\x1b[B")); err != nil {
						return err
					}
					trustMoves++
					movedAt = time.Now()
					continue
				}
				if err := s.WriteInput([]byte("\r")); err != nil {
					return err
				}
				trustHandled = true
				continue
			}
		}

		// Primary signal: claude has parked its visible cursor in the "❯"
		// input row. Fall back to the text match if the cursor can't be
		// trusted (e.g. a backend that doesn't report cursor position).
		if ReadyForInput(scr) || HasInputPrompt(screen) {
			return nil
		}
	}
	return ErrTimeout
}

// SendPrompt types the prompt + Enter into the pty. The text and the Enter are
// split so claude has a moment to ingest before submit (its paste-detection
// heuristics have historically been twitchy about huge single writes).
//
// Nothing is typed, and Enter is not pressed, where claude asks whether to
// continue a session of another account: the error is a *LoginDialogError, and
// the session is left as it is.
func SendPrompt(s PTYSession, prompt string) error {
	if err := checkLoginDialog(s); err != nil {
		return err
	}
	if err := s.WriteInput([]byte(prompt)); err != nil {
		return err
	}
	time.Sleep(150 * time.Millisecond)
	if err := checkLoginDialog(s); err != nil {
		return err
	}
	if err := s.WriteInput([]byte("\r")); err != nil {
		return err
	}
	if m, ok := s.(marked); ok {
		m.promptSubmitted()
	}
	return nil
}

// Shutdown asks claude to tear down cleanly via two Ctrl-C's, answering the
// "background work is running" exit-confirmation modal if it appears, and Kills
// it as a last resort. Used for one-shot runs that own the session and for
// stopping a live Session; daemon continuation detaches via Close instead.
//
// Two Ctrl-C's are how a human quits the TUI, but claude intercepts that quit
// with an "Exit anyway / Stay" confirmation when the session has running
// background tasks. Left unanswered, claude sits on that modal indefinitely, so
// the graceful path would always decay into a hard Kill, bypassing claude's own
// teardown, which is what actually stops the background work (a hard kill can
// orphan it). So while waiting for the exit we watch for the modal, confirm
// "Exit anyway" (Enter, its preselected option) as soon as it shows, and give
// claude room to exit on its own before falling back to Kill.
func Shutdown(s PTYSession) {
	_ = s.WriteInput([]byte{0x03})
	time.Sleep(150 * time.Millisecond)
	_ = s.WriteInput([]byte{0x03})

	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		if exited, _ := s.Exited(); exited {
			return
		}
		if screen, ok := SettleSnapshot(s, 100*time.Millisecond, 500*time.Millisecond); ok && HasExitConfirm(screen) {
			_ = s.WriteInput([]byte("\r")) // HasExitConfirm matched "❯ 1. Exit anyway"; Enter confirms it.
			if waitExit(s, 3*time.Second) {
				return
			}
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if exited, _ := s.Exited(); exited {
		return
	}
	_ = s.Kill()
}

// waitExit blocks up to budget for claude to exit, reporting whether it did.
// A nil Wait error means claude exited (with any code); the Exited re-check
// covers a process that finished right as the budget elapsed.
func waitExit(s PTYSession, budget time.Duration) bool {
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	if _, err := s.Wait(ctx); err == nil {
		return true
	}
	exited, _ := s.Exited()
	return exited
}

// SendKeys writes text into the pty, interpreting Go-style escape sequences
// (\r, \n, \t, \xNN, \uNNNN). Returns the number of bytes written.
// The dialog of SendPrompt takes no keys from here either, until a first prompt
// has been submitted through s.
func SendKeys(s PTYSession, text string) (int, error) {
	if m, ok := s.(marked); !ok || !m.hasSubmitted() {
		if err := checkLoginDialog(s); err != nil {
			return 0, err
		}
	}
	b := []byte(UnescapeKeys(text))
	if err := s.WriteInput(b); err != nil {
		return 0, err
	}
	return len(b), nil
}

// SettleSnapshot waits up to budget for the screen to be quiet for at least
// settle, then returns the rendered screen text. quiet reports whether a
// capture succeeded (false means the budget elapsed without a readable grid).
func SettleSnapshot(s PTYSession, settle, budget time.Duration) (screen string, quiet bool) {
	scr, err := s.CaptureScreen(settle, budget)
	if err != nil || scr == nil {
		return "", false
	}
	return scr.Text(), true
}
