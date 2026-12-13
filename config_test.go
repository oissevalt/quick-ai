package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, name, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadConfig(t *testing.T) {
	path := writeFile(t, "config.toml", `
[program]
backend = "https://example.com/v1/chat/completions"
model = "m"
temperature = 0.5

[[templates]]
name = "cmd"
aliases = ["c", "cmd"]
prompt = "be brief"
`)
	c, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Program.Model != "m" || *c.Program.Temperature != 0.5 || c.Templates[0].Prompt != "be brief" {
		t.Errorf("got %+v", c)
	}
	if got := c.templateCalls(); !reflect.DeepEqual(got, []string{"cmd", "c"}) {
		t.Errorf("templateCalls = %v", got)
	}
}

func TestLoadConfigWarnsAboutUnknownKeys(t *testing.T) {
	path := writeFile(t, "config.toml", "[program]\nmodle = \"m\"\n")
	stderr := captureStderr(t, func() {
		if _, err := loadConfig(path); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(stderr, "Warning: unknown keys in "+path+": [program.modle]") {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestLoadConfigErrors(t *testing.T) {
	if _, err := loadConfig(filepath.Join(t.TempDir(), "missing.toml")); err == nil {
		t.Error("missing file: no error")
	}
	path := writeFile(t, "config.toml", "[[templates]]\nname = \"a\"\n[[templates]]\nname = \"a\"\n")
	if _, err := loadConfig(path); err == nil || err.Error() != `there are more than one template named "a"` {
		t.Errorf("duplicate names: %v", err)
	}
}

func TestCheckTemplateNames(t *testing.T) {
	for _, tc := range []struct {
		templates []Template
		want      string
	}{
		{[]Template{{Name: "a", Aliases: []string{"a", "x"}}, {Name: "b"}}, ""},
		{[]Template{{Name: "a", Aliases: []string{"x"}}, {Name: "b", Aliases: []string{"x"}}}, `templates "a" and "b" both answer to "x"`},
		{[]Template{{Name: "a"}, {Name: "b", Aliases: []string{"a"}}}, `templates "a" and "b" both answer to "a"`},
		{[]Template{{Name: "a"}, {Name: "a"}}, `there are more than one template named "a"`},
	} {
		c := Config{Templates: tc.templates}
		err := c.checkTemplateNames()
		if got := errText(err); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.templates, got, tc.want)
		}
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestFindTemplate(t *testing.T) {
	c := Config{Templates: []Template{{Name: "a"}, {Name: "b", Aliases: []string{"bee"}}}}
	if tmpl, err := c.findTemplate("bee"); err != nil || tmpl != &c.Templates[1] {
		t.Errorf("by alias: %v, %v", tmpl, err)
	}
	_, err := c.findTemplate("z")
	if errText(err) != `template "z" not found (available: a, b)` {
		t.Errorf("missing: %v", err)
	}
}

func TestPatterns(t *testing.T) {
	tmpl := Template{Name: "t", FailIf: []string{"^no"}, Expect: []string{"(", "x"}}
	res, err := tmpl.failPatterns()
	if err != nil || len(res) != 1 || !res[0].MatchString("nope") {
		t.Errorf("fail_if: %v, %v", res, err)
	}
	_, err = tmpl.expectPatterns()
	if !strings.HasPrefix(errText(err), `template "t", expect "(": `) {
		t.Errorf("expect: %v", err)
	}
}

func TestSystemPrompt(t *testing.T) {
	t.Setenv("QAI_TEST_VAR", "hello")
	c := Config{Context: map[string]map[string]any{
		"proj": {"template": "Project {{.name}} uses {{join .langs \", \"}}.", "name": "qa", "langs": []any{"Go", "TOML"}},
	}}
	tmpl := &Template{Name: "t", Prompt: "  Be brief.  ", Append: []string{"env:QAI_TEST_VAR", "context:proj", "env:QAI_UNSET_VAR", "uname:s"}}
	got, err := c.systemPrompt(tmpl)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(got, "\n\n")
	if len(parts) != 4 || parts[0] != "Be brief." || parts[1] != "Environment variable QAI_TEST_VAR: hello" ||
		parts[2] != "Project qa uses Go, TOML." || !strings.HasPrefix(parts[3], "Output of `uname -s`: ") {
		t.Errorf("got %q", got)
	}
}

func TestSystemPromptSkipsFailedAppends(t *testing.T) {
	c := Config{}
	tmpl := &Template{Name: "t", Prompt: "p", Append: []string{"context:nope", "time:"}}
	var got string
	stderr := captureStderr(t, func() {
		var err error
		if got, err = c.systemPrompt(tmpl); err != nil {
			t.Fatal(err)
		}
	})
	if got != "p" {
		t.Errorf("got %q", got)
	}
	if !strings.Contains(stderr, `Warning: append "context:nope" failed, skipped: [context.nope] is not defined`) ||
		!strings.Contains(stderr, `Warning: append "time:" failed, skipped: missing time layout`) {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestSystemPromptSaysWhenAnAppendIsEmpty(t *testing.T) {
	Args.verbosity = 1
	t.Cleanup(func() { Args.verbosity = 0 })
	c := Config{Context: map[string]map[string]any{"blank": {"template": "  "}}}
	stderr := captureStderr(t, func() {
		if got, _ := c.systemPrompt(&Template{Prompt: "p", Append: []string{"context:blank"}}); got != "p" {
			t.Errorf("got %q", got)
		}
	})
	if !strings.Contains(stderr, `append "context:blank" resolved to nothing, skipped`) {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestSystemPromptRejectsUnknownKinds(t *testing.T) {
	_, err := (&Config{}).systemPrompt(&Template{Name: "t", Append: []string{"weather:today"}})
	if errText(err) != `template "t", append "weather:today": unknown kind "weather"` {
		t.Errorf("got %v", err)
	}
}

func TestAppendUname(t *testing.T) {
	got, err := appendUname("")
	if err != nil || !strings.HasPrefix(got, "Output of `uname`: ") || len(got) == len("Output of `uname`: ") {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := appendUname("s;rm"); errText(err) != `invalid uname option ';'` {
		t.Errorf("injection: %v", err)
	}
	if got, err := appendUname("a"); err != nil || !strings.HasPrefix(got, "Output of `uname -a`: ") {
		t.Errorf("-a: %q, %v", got, err)
	}
	// Letters at either end of each range reach uname, which rejects them;
	// the characters just outside are refused before running anything.
	for _, opt := range []string{"z", "A", "Z"} {
		if _, err := appendUname(opt); !strings.HasPrefix(errText(err), "uname -"+opt+": ") {
			t.Errorf("-%s: %v", opt, err)
		}
	}
	for _, opt := range []string{"`", "{", "@", "["} {
		if _, err := appendUname(opt); errText(err) != fmt.Sprintf("invalid uname option %q", []rune(opt)[0]) {
			t.Errorf("%s: %v", opt, err)
		}
	}
}

func TestAppendTime(t *testing.T) {
	got, err := appendTime("DateOnly")
	if want := "Current time is: " + time.Now().Format(time.DateOnly); err != nil || got != want {
		t.Errorf("named: got %q, %v; want %q", got, err, want)
	}
	if got, err := appendTime("2006"); err != nil || got != "Current time is: "+time.Now().Format("2006") {
		t.Errorf("custom: got %q, %v", got, err)
	}
	if _, err := appendTime("Kitchn"); errText(err) != `invalid time layout "Kitchn"` {
		t.Errorf("typo: %v", err)
	}
	if _, err := appendTime(""); errText(err) != "missing time layout" {
		t.Errorf("empty: %v", err)
	}
}

func TestAppendEnv(t *testing.T) {
	t.Setenv("QAI_EXACT", "e")
	t.Setenv("QAI_UPPER", "u")
	t.Setenv("Qai_Mixed", "m")
	t.Setenv("QAI_EMPTY", "")
	for name, want := range map[string]string{
		"QAI_EXACT": "Environment variable QAI_EXACT: e",
		"qai_upper": "Environment variable QAI_UPPER: u",
		"qai_mixed": "Environment variable Qai_Mixed: m",
		"QAI_EMPTY": "",
		"QAI_NONE":  "",
	} {
		if got := appendEnv(name); got != want {
			t.Errorf("appendEnv(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestJoin(t *testing.T) {
	if got, err := join([]string{"a", "b"}, "+"); got != "a+b" || err != nil {
		t.Errorf("strings: %q, %v", got, err)
	}
	if got, err := join([]any{1, "x"}, ","); got != "1,x" || err != nil {
		t.Errorf("any: %q, %v", got, err)
	}
	if _, err := join(3, ","); errText(err) != "join: expected an array, got int" {
		t.Errorf("int: %v", err)
	}
}

func TestRenderContextErrors(t *testing.T) {
	c := Config{Context: map[string]map[string]any{
		"notemplate": {"name": "x"},
		"badsyntax":  {"template": "{{"},
		"missingkey": {"template": "{{.nope}}"},
	}}
	if _, err := c.renderContext("notemplate"); errText(err) != "[context.notemplate] needs a `template` string" {
		t.Errorf("notemplate: %v", err)
	}
	if _, err := c.renderContext("badsyntax"); err == nil {
		t.Error("badsyntax: no error")
	}
	if _, err := c.renderContext("missingkey"); err == nil {
		t.Error("missingkey: no error")
	}
}
