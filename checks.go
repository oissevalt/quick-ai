package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// exitFailed is the exit status when the response trips a fail condition, so
// scripts can tell it apart from other errors (status 1).
const exitFailed = 3

// replyChecks are a template's conditions on the model's reply.
type replyChecks struct {
	failEmpty *bool // as Template.FailEmptyOrEOF
	failIf    []string
	failRes   []*regexp.Regexp // compiled failIf, in the same order
	expectRes []*regexp.Regexp
}

func (t *Template) replyChecks() (replyChecks, error) {
	failRes, err := t.failPatterns()
	if err != nil {
		return replyChecks{}, err
	}
	expectRes, err := t.expectPatterns()
	if err != nil {
		return replyChecks{}, err
	}
	return replyChecks{failEmpty: t.FailEmptyOrEOF, failIf: t.FailIf, failRes: failRes, expectRes: expectRes}, nil
}

// live reports whether the reply may stream straight to stdout. With fail_if
// or expect set, the reply is held back until it has been checked, so a
// failed reply never reaches stdout (e.g. `quick-ai cmd ... | sh`).
func (c replyChecks) live() bool {
	return len(c.failRes) == 0 && len(c.expectRes) == 0
}

func (c replyChecks) verify(reply string) error {
	if err := c.checkEmpty(reply); err != nil {
		return err
	}
	for i, re := range c.failRes {
		if re.MatchString(reply) {
			return failResponse(reply, "response matched fail_if %q", c.failIf[i])
		}
	}
	if len(c.expectRes) > 0 && !slices.ContainsFunc(c.expectRes, func(re *regexp.Regexp) bool {
		return re.MatchString(reply)
	}) {
		return failResponse(reply, "response didn't match anything in expect")
	}
	return nil
}

func (c replyChecks) checkEmpty(reply string) error {
	if strings.TrimSpace(reply) != "" {
		return nil
	}
	switch {
	case c.failEmpty == nil:
		warnf("the model returned an empty response")
	case *c.failEmpty:
		return failResponse(reply, "the model returned an empty response")
	}
	return nil
}

// failResponse is the error for a reply that tripped a check. The reply is
// shown on stderr, unless --quiet, since it never reaches stdout.
func failResponse(reply, format string, a ...any) error {
	msg := "Failed: " + fmt.Sprintf(format, a...)
	if s := strings.TrimSpace(reply); s != "" && !Args.Quiet {
		msg += "\n" + s
	}
	return &exitError{code: exitFailed, msg: msg}
}
