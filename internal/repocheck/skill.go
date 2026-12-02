package repocheck

import (
	"fmt"
	"regexp"
	"strings"
)

// secret is a key, a password or another credential, as a whole word.
const secret = `\b(?:(?:api[ _-]?)?keys?|app_key|\w+_api_key|passwords?|passphrases?|passcodes?|tokens?|credentials?|secrets?)\b`

// The words of a request for a secret in the chat, each a whole word in any
// case. A skill's line asks for one when one of its clauses has all three:
// a request that isn't negated, a secret, and the chat as where it goes.
var (
	// askVerb is a request to the person: to give, type or say something.
	askVerb = regexp.MustCompile(`(?i)\b(?:ask|asks|asking|paste|type|give|send|share|tell|provide|enter|post|reply with|read out|spell out|dictate)\b`)
	// secretWord is a secret, in any case.
	secretWord = regexp.MustCompile(`(?i)` + secret)
	// chatWord is the chat, as where the secret would go.
	chatWord = regexp.MustCompile(`(?i)\b(?:chat|conversation|this session|here|me|claude|the assistant|(?:your|a|the|this) (?:reply|message|answer|prompt))\b`)
	// askingForYours is a question for the person's own secret, which,
	// written in a skill, is asked in the chat: "What's your API key?".
	askingForYours = regexp.MustCompile(`(?i)\bwhat(?:['’]s| is) your\b[^.?!;]*?` + secret)
	// negated is a negation just before a request: "never ask", "don't
	// ever type", "do not paste", with at most one word between; or "no"
	// with at most three words of a subject between, "no skill line asks".
	// A comma breaks it, so "no problem, just paste" is no negation.
	negated = regexp.MustCompile(`(?i)(?:\b(?:never|don['’]t|do not|doesn['’]t|does not|mustn['’]t|must not|shouldn['’]t|should not|won['’]t|will not|nor)\s+(?:\w+\s+)?|\bno\s+(?:\w+\s+){0,3})$`)
	// codeSpan is Markdown's inline code: a name, such as key:claude or
	// a share folder's path, never a request or the chat.
	codeSpan = regexp.MustCompile("`[^`]*`")
	// clauseEnd ends a clause: a stop, a question or exclamation mark, a
	// semicolon or a colon, then a space or the line's end. A dot inside a
	// word, as in secrets.toml, doesn't.
	clauseEnd = regexp.MustCompile(`[.?!;:](?:\s+|$)`)
)

// askingClause is the line's first clause that asks for a secret in the
// chat, or "": one that asks for the person's own, or has a request that
// isn't negated, a secret and the chat. The request and the chat count only
// in its prose, outside code spans; the secret counts anywhere, so "paste
// the `app_key` here" asks.
func askingClause(line string) string {
	for _, clause := range clauseEnd.Split(line, -1) {
		if askingForYours.MatchString(clause) {
			return clause
		}
		prose := codeSpan.ReplaceAllString(clause, " ")
		if !secretWord.MatchString(clause) || !chatWord.MatchString(prose) {
			continue
		}
		for _, m := range askVerb.FindAllStringIndex(prose, -1) {
			if !negated.MatchString(prose[:m[0]]) {
				return clause
			}
		}
	}
	return ""
}

// SkillAsksForSecrets is R14.3's rule (phase 3's task 8.2): the skill,
// every file under plugin/skills/, never asks for a key or a password to be typed
// into the chat. A newcomer's keys go into the setup page's write-only
// fields, or `llm-bar key set` in their own terminal, and Wi-Fi passwords
// only to the bar, through the page or `provision`'s stdin. A line that
// names a key, or says never to ask for one, isn't asking.
func SkillAsksForSecrets(root string) ([]Violation, error) {
	var vs []Violation
	err := walk(root, func(rel string, data []byte) error {
		if !strings.HasPrefix(rel, "plugin/skills/") {
			return nil
		}
		for i, line := range strings.Split(string(data), "\n") {
			if clause := askingClause(line); clause != "" {
				vs = append(vs, Violation{rel, i + 1, fmt.Sprintf("asks for a key or a password in the chat (%q): send the person to llm-bar setup, or llm-bar key set in their own terminal", strings.TrimSpace(clause))})
			}
		}
		return nil
	})
	return vs, err
}
