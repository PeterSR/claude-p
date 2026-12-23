package claudepty

import "strings"

// promptChar is the cursor glyph claude renders at the start of any
// interactive row — both the main input box and modal menu options.
// Distinguishing the two from a raw byte stream is unreliable; the
// VT-grid path in HasInputPrompt does it row-shape-aware.
const promptChar = "❯"

// ReadyForInput reports whether the rendered screen shows claude's main
// input box focused and accepting keystrokes. It is grounded in claude's
// own cursor placement rather than the variable placeholder text: when the
// box is live, claude parks the visible editing cursor on the row that
// starts with the "❯" prompt glyph (sitting on top of the dimmed "Try …"
// placeholder, if any). Menu rows like "❯ 1. Yes, I trust this folder" are
// excluded so the trust modal's preselected option never reads as ready.
//
// This deliberately ignores what the placeholder says or whether it lingers
// (it fades after ~1s on some setups but persists on others), so detection
// no longer depends on claude's example-prompt wording.
func ReadyForInput(scr *Screen) bool {
	if scr == nil || !scr.Cursor.Visible {
		return false
	}
	if scr.Cursor.Row < 0 || scr.Cursor.Row >= len(scr.Lines) {
		return false
	}
	rest, ok := promptRowRemainder(scr.Lines[scr.Cursor.Row])
	return ok && !looksLikeMenuOption(rest)
}

// HasInputPrompt is the text-only fallback for ReadyForInput, used when the
// captured cursor can't be trusted. It reports whether any row looks like the
// main input prompt: a "❯" followed by nothing or just a placeholder. Menu
// rows ("❯ 1. Yes …") are excluded — they have option text after the glyph.
func HasInputPrompt(screen string) bool {
	for _, line := range strings.Split(screen, "\n") {
		rest, ok := promptRowRemainder(line)
		if !ok || looksLikeMenuOption(rest) {
			continue
		}
		if rest == "" || strings.HasPrefix(rest, "Try ") {
			return true
		}
	}
	return false
}

// promptRowRemainder reports whether line begins with the "❯" prompt glyph
// and returns whatever follows it, trimmed. ok is false for non-prompt rows.
func promptRowRemainder(line string) (rest string, ok bool) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, promptChar) {
		return "", false
	}
	return strings.TrimSpace(strings.TrimPrefix(trimmed, promptChar)), true
}

// TrustSelection reads the trust modal's highlighted row: found is whether the
// modal's answer menu is on screen, yes whether the highlighted answer is the
// accepting one. Claude Code has changed both which answer is preselected
// (2.1.303 puts "❯ No, exit" first) and whether the rows are numbered
// ("❯ 1. Yes, ..."), so a driver looks before it presses Enter.
//
// A bare "❯ No..." row is not enough: claude draws every user message in the
// transcript, and the input box, with the same glyph, so a resumed or live
// session can show "❯ now fix the trust this folder bug". The menu is only
// recognised by its shape: a highlighted "Yes, ..." / "No, ..." row with the
// other answer on the row directly above or below it.
func TrustSelection(screen string) (yes, found bool) {
	lines := strings.Split(screen, "\n")
	for i, line := range lines {
		rest, ok := promptRowRemainder(line)
		if !ok {
			continue
		}
		answer, ok := trustAnswer(rest)
		if !ok {
			continue
		}
		for _, j := range []int{i - 1, i + 1} {
			if j < 0 || j >= len(lines) {
				continue
			}
			if _, glyph := promptRowRemainder(lines[j]); glyph {
				continue
			}
			if other, ok := trustAnswer(strings.TrimSpace(lines[j])); ok && other != answer {
				// a menu that a conversation quotes has the input box below it
				if inputRowBelow(lines, max(i, j)) {
					continue
				}
				return answer, true
			}
		}
	}
	return false, false
}

// inputRowBelow reports whether claude's input box is below line i.
func inputRowBelow(lines []string, i int) bool {
	for i++; i < len(lines); i++ {
		if isInputRow(lines, i) {
			return true
		}
	}
	return false
}

// namesHomeFolder reports whether the trust question on screen asks for the home
// folder on top of a repository. The plain question says "This is your home
// folder" when claude runs there, and is answered as anywhere else.
func namesHomeFolder(screen string) bool {
	bare := strings.ToLower(strings.Join(strings.Fields(screen), ""))
	return strings.Contains(bare, "andyourhomefolder") || strings.Contains(bare, "andmyhomefolder")
}

// trustAnswer reads one trust-menu option ("Yes, I trust this folder",
// "Yes, I trust this repository", "2. No, exit"): ok is whether it is a yes/no answer at all, yes which one.
// The answer word must stand alone or be followed by a comma, so free text
// such as "now ..." or "yesterday ..." is not an answer.
func trustAnswer(option string) (yes, ok bool) {
	if looksLikeMenuOption(option) {
		option = strings.TrimLeft(option, "0123456789")
		option = strings.TrimSpace(strings.TrimPrefix(option, "."))
	}
	answer := strings.ToLower(option)
	for _, word := range []string{"yes", "no"} {
		if answer == word || strings.HasPrefix(answer, word+",") {
			return word == "yes", true
		}
	}
	return false, false
}

// looksLikeMenuOption reports whether s is a numbered menu choice ("1. Yes",
// "2. No, exit") rather than free input — i.e. leading digits then a dot.
func looksLikeMenuOption(s string) bool {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i > 0 && i < len(s) && s[i] == '.'
}

// HasExitConfirm reports whether the screen is claude's "background work is
// running" exit-confirmation modal, the dialog claude shows instead of quitting
// when the two-Ctrl-C quit would abandon running background tasks. Its first
// option, "Exit anyway", is preselected, so a driver that wants to shut down
// confirms with Enter. Matching the phrase alone would fire on transcript text
// that merely mentions it, so we require the modal's shape: the highlighted
// "❯ 1. Exit anyway" row plus its "2. Stay" sibling.
func HasExitConfirm(screen string) bool {
	var exitRow, stayRow bool
	for _, line := range strings.Split(screen, "\n") {
		trimmed := strings.ToLower(strings.TrimSpace(line))
		if rest, ok := promptRowRemainder(trimmed); ok && strings.HasPrefix(rest, "1. exit anyway") {
			exitRow = true
		} else if strings.HasPrefix(trimmed, "2. stay") {
			stayRow = true
		}
	}
	return exitRow && stayRow
}

// HasStylePicker reports whether the screen is claude's first-run text-style
// picker. Its highlighted theme row is pointed at by "❯", which ReadyForInput
// can't tell apart from the real input prompt (the option text is unnumbered),
// so the driver must dismiss it explicitly. Detected by the dark/light mode
// option pair, which only co-occur on this screen.
func HasStylePicker(screen string) bool {
	lower := strings.ToLower(screen)
	return strings.Contains(lower, "dark mode") && strings.Contains(lower, "light mode")
}
