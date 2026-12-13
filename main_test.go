package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// With QUICK_AI_RUN_MAIN set, the test binary runs as quick-ai itself, so the
// tests below can check exit statuses and output exactly as a user sees them.
func TestMain(m *testing.M) {
	if os.Getenv("QUICK_AI_RUN_MAIN") == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type result struct {
	stdout, stderr string
	code           int
}

// cli runs quick-ai in-process with args and env, isolated from the user's
// own config and key. stdin is nil for an empty, terminal-like stdin.
func cli(t *testing.T, stdin io.Reader, env []string, args ...string) result {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv(apiKeyVar, "")
	os.Unsetenv(apiKeyVar)
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	in, err := os.Open(os.DevNull)
	if stdin != nil {
		b, _ := io.ReadAll(stdin)
		in, err = os.Open(writeFile(t, "stdin", string(b)))
	}
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	var r result
	r.stdout, r.stderr = captureOutput(t, func() {
		if err := run(args, in, os.Stdout); err != nil {
			r.code = report(err)
		}
	})
	return r
}

// TestMainExitStatus runs the real binary, as cli can't check os.Exit.
func TestMainExitStatus(t *testing.T) {
	flags, _ := fixture(t, "rm x")
	for _, tc := range []struct {
		args []string
		code int
	}{
		{append(flags, "ask", "x"), 0},
		{append(flags, "nope", "x"), 1},
		{[]string{"--bogus"}, 2},
		{append(flags, "cmd", "x"), exitFailed},
	} {
		cmd := exec.Command(os.Args[0], tc.args...)
		cmd.Env = []string{"QUICK_AI_RUN_MAIN=1", "HOME=" + t.TempDir()}
		var stdout bytes.Buffer
		cmd.Stdout = &stdout
		err := cmd.Run()
		code := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		}
		if code != tc.code {
			t.Errorf("%v: exit status %d, want %d (%v)", tc.args, code, tc.code, err)
		}
		if tc.code == 0 && stdout.String() != "rm x\n" {
			t.Errorf("stdout %q", stdout.String())
		}
	}
}

const testConfig = `
[program]
backend = "%BACKEND%"
model = "base-model"

[[templates]]
name = "ask"
aliases = ["a"]
prompt = "Answer."

[[templates]]
name = "cmd"
prompt = "Command only."
model = "cmd-model"
fail_if = ["^rm "]
expect = ["^\\w"]
fail_empty_or_eof = true

[[templates]]
name = "quiet"
prompt = "p"
fail_empty_or_eof = false

[[templates]]
name = "failonly"
prompt = "p"
fail_if = ["^rm "]

[[templates]]
name = "expectonly"
prompt = "p"
expect = ["^ok"]
`

// fixture writes a config pointing at a fake backend that replies with
// reply, and returns the flags to use it plus the bodies it received.
func fixture(t *testing.T, reply string) ([]string, *[]string) {
	t.Helper()
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":`+quote(reply)+`}}]}`)
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	os.WriteFile(cfg, []byte(strings.ReplaceAll(testConfig, "%BACKEND%", srv.URL+"/v1/chat/completions")), 0o600)
	env := filepath.Join(dir, ".env")
	os.WriteFile(env, []byte("QUICK_AI_API_KEY=test-key\n"), 0o600)
	return []string{"--config", cfg, "--env", env}, &bodies
}

func quote(s string) string {
	var b bytes.Buffer
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func TestCLIAnswers(t *testing.T) {
	flags, bodies := fixture(t, "Paris")
	r := cli(t, nil, nil, append(flags, "a", "capital", "of", "France?")...)
	if r.code != 0 || r.stdout != "Paris\n" || r.stderr != "" {
		t.Fatalf("got %+v", r)
	}
	body := (*bodies)[0]
	for _, want := range []string{`"model":"base-model"`, `"content":"Answer."`, `"content":"capital of France?"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %s: %s", want, body)
		}
	}
}

func TestCLIPassesOptionsAndStdin(t *testing.T) {
	flags, bodies := fixture(t, "ok\n")
	r := cli(t, strings.NewReader("piped text"), nil, append(flags, "-m", "cli-model", "-p", "temperature = 0.1", "cmd", "list files")...)
	if r.code != 0 || r.stdout != "ok\n" {
		t.Fatalf("got %+v", r)
	}
	for _, want := range []string{`"model":"cli-model"`, `"temperature":0.1`, `"content":"list files\n\npiped text"`} {
		if !strings.Contains((*bodies)[0], want) {
			t.Errorf("body lacks %s: %s", want, (*bodies)[0])
		}
	}
}

func TestCLIUsesTheTemplateModel(t *testing.T) {
	flags, bodies := fixture(t, "ls")
	if r := cli(t, nil, nil, append(flags, "cmd", "x")...); r.code != 0 || r.stdout != "ls\n" {
		t.Fatalf("got %+v", r)
	}
	if !strings.Contains((*bodies)[0], `"model":"cmd-model"`) {
		t.Errorf("body: %s", (*bodies)[0])
	}
}

func TestCLIFailsChecksWithStatus3(t *testing.T) {
	for _, tc := range []struct {
		reply, template, want string
	}{
		{"rm -rf /", "cmd", "Failed: response matched fail_if \"^rm \"\nrm -rf /\n"},
		{"  -x", "cmd", "Failed: response didn't match anything in expect\n-x\n"},
		{"", "cmd", "Failed: the model returned an empty response\n"},
	} {
		flags, _ := fixture(t, tc.reply)
		r := cli(t, nil, nil, append(flags, tc.template, "x")...)
		if r.code != exitFailed || r.stdout != "" || r.stderr != tc.want {
			t.Errorf("%q: got %+v", tc.reply, r)
		}
	}
}

func TestCLIQuietHidesTheFailedReply(t *testing.T) {
	flags, _ := fixture(t, "rm x")
	r := cli(t, nil, nil, append(flags, "-q", "cmd", "x")...)
	if r.code != exitFailed || r.stderr != "Failed: response matched fail_if \"^rm \"\n" {
		t.Errorf("got %+v", r)
	}
}

func TestCLIEmptyReplies(t *testing.T) {
	flags, _ := fixture(t, " ")
	if r := cli(t, nil, nil, append(flags, "ask", "x")...); r.code != 0 || r.stderr != "Warning: the model returned an empty response\n" {
		t.Errorf("default: got %+v", r)
	}
	if r := cli(t, nil, nil, append(flags, "quiet", "x")...); r.code != 0 || r.stderr != "" {
		t.Errorf("fail_empty_or_eof = false: got %+v", r)
	}
}

func TestCLIListsTemplates(t *testing.T) {
	flags, _ := fixture(t, "")
	if r := cli(t, nil, nil, append(flags, "--list-templates")...); r.code != 0 || r.stdout != "ask,a,cmd,quiet,failonly,expectonly\n" {
		t.Errorf("got %+v", r)
	}
}

func TestCLIErrors(t *testing.T) {
	flags, _ := fixture(t, "x")
	dir := t.TempDir()
	noKey := filepath.Join(dir, "empty.env")
	os.WriteFile(noKey, nil, 0o600)
	cfgArgs := flags[:2]
	for _, tc := range []struct {
		args []string
		env  []string
		want string
	}{
		{append(flags, "nope", "x"), nil, `Error: template "nope" not found (available: ask, cmd, quiet, failonly, expectonly)`},
		{append(flags, "ask"), nil, "Error: input is empty; see --help"},
		{append(flags, "-p", "bogus = 1", "ask", "x"), nil, `Error: --parameters "bogus = 1": unknown parameter bogus`},
		{append(cfgArgs, "--env", noKey, "ask", "x"), nil, "Error: QUICK_AI_API_KEY is not set; put it in " + noKey + " or export it"},
		{append(cfgArgs, "--env", filepath.Join(dir, "missing.env"), "ask", "x"), nil, "Error: loading env file: open " + filepath.Join(dir, "missing.env") + ": no such file or directory"},
		{[]string{"--config", filepath.Join(dir, "missing.toml"), "--env", noKey, "ask", "x"}, nil, "Error: loading config: open " + filepath.Join(dir, "missing.toml") + ": no such file or directory"},
	} {
		r := cli(t, nil, tc.env, tc.args...)
		if r.code != 1 || r.stdout != "" || !strings.HasPrefix(r.stderr, tc.want+"\n") {
			t.Errorf("%v: got %+v, want %q", tc.args, r, tc.want)
		}
	}
}

func TestCLIConfigErrors(t *testing.T) {
	dir := t.TempDir()
	env := filepath.Join(dir, ".env")
	os.WriteFile(env, []byte("QUICK_AI_API_KEY=k\n"), 0o600)
	for cfg, want := range map[string]string{
		"[program]\nbackend = \"https://h/v1/chat/completions\"\n[[templates]]\nname = \"t\"\n":                        "Error: no model: set program.model in config or pass --model",
		"[program]\nmodel = \"m\"\n[[templates]]\nname = \"t\"\n":                                                      "Error: program.backend is not set in config",
		"[program]\nmodel = \"m\"\nbackend = \"http://example.com/\"\n[[templates]]\nname = \"t\"\n":                   "Error: program.backend: plain http is only allowed for localhost",
		"[program]\nmodel = \"m\"\nbackend = \"https://h/\"\n[[templates]]\nname = \"t\"\nappend = [\"bad:x\"]\n":      `Error: template "t", append "bad:x": unknown kind "bad"`,
		"[program]\nmodel = \"m\"\nbackend = \"https://h/\"\n[[templates]]\nname = \"t\"\nfail_if = [\"(\"]\n":         `Error: template "t", fail_if "(": `,
		"[program]\nmodel = \"m\"\nbackend = \"https://h/\"\n[[templates]]\nname = \"t\"\nexpect = [\"(\"]\n":          `Error: template "t", expect "(": `,
		"[program]\nmodel = \"m\"\nbackend = \"https://h/\"\nresponse_format = \"xml\"\n[[templates]]\nname = \"t\"\n": `Error: template "t": response_format must be "text" or "json_object", got "xml"`,
	} {
		path := filepath.Join(dir, "config.toml")
		os.WriteFile(path, []byte(cfg), 0o600)
		r := cli(t, nil, nil, "--config", path, "--env", env, "t", "x")
		if r.code != 1 || !strings.HasPrefix(r.stderr, want) {
			t.Errorf("%q: got %+v, want %q", cfg, r, want)
		}
	}
}

func TestCLIBackendErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		io.WriteString(w, `{"error":{"message":"bad key"}}`)
	}))
	defer srv.Close()
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	os.WriteFile(cfg, []byte(strings.ReplaceAll(testConfig, "%BACKEND%", srv.URL+"/v1/chat/completions")), 0o600)
	env := filepath.Join(dir, ".env")
	os.WriteFile(env, []byte("QUICK_AI_API_KEY=k\n"), 0o600)
	r := cli(t, nil, nil, "--config", cfg, "--env", env, "ask", "x")
	if r.code != 1 || r.stdout != "" || r.stderr != "Error: backend returned 401 Unauthorized: bad key\n" {
		t.Errorf("got %+v", r)
	}
}

func TestCLIStreamsWhenNothingIsChecked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"b\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	flags, _ := fixture(t, "")
	cfg := flags[1]
	os.WriteFile(cfg, []byte(strings.ReplaceAll(testConfig, "%BACKEND%", srv.URL+"/v1/chat/completions")), 0o600)
	if r := cli(t, nil, nil, append(flags, "ask", "x")...); r.code != 0 || r.stdout != "ab\n" {
		t.Errorf("got %+v", r)
	}
	srv.Close()
	if r := cli(t, nil, nil, append(flags, "ask", "x")...); r.code != 1 || !strings.HasPrefix(r.stderr, "Error: ") {
		t.Errorf("backend down: got %+v", r)
	}
}

func TestCLIInfoFlags(t *testing.T) {
	if r := cli(t, nil, nil, "--version"); r.code != 0 || r.stdout != "quick-ai "+appVersion()+"\n" {
		t.Errorf("--version: %+v", r)
	}
	if r := cli(t, nil, nil, "--default-config"); r.code != 0 || r.stdout != string(defaultConfig) {
		t.Errorf("--default-config: code %d", r.code)
	}
	if r := cli(t, nil, nil, "--help"); r.code != 0 || !strings.Contains(r.stdout, "[OPTIONS] TEMPLATE [INPUT...]") {
		t.Errorf("--help: %+v", r)
	}
	if r := cli(t, nil, nil, "--bogus"); r.code != 2 || !strings.Contains(r.stderr, "unknown flag `bogus'") {
		t.Errorf("--bogus: %+v", r)
	}
	if r := cli(t, nil, nil, "-vvvv", "t"); r.code != 2 || r.stderr != "Error: -v can be given at most 3 times, got 4\n" {
		t.Errorf("-vvvv: %+v", r)
	}
	if r := cli(t, nil, nil, "--config", "/x.toml", "--env", "/x.env"); r.code != 2 || !strings.Contains(r.stderr, "[OPTIONS] TEMPLATE [INPUT...]") {
		t.Errorf("no template: %+v", r)
	}
}

func TestCLIInstallsDefaultFiles(t *testing.T) {
	home := t.TempDir()
	r := cli(t, nil, []string{"XDG_CONFIG_HOME=" + home}, "--list-templates")
	dir := filepath.Join(home, "quick-ai")
	want := "Created " + filepath.Join(dir, "config.toml") + "\nCreated " + filepath.Join(dir, ".env") + "\n"
	if r.code != 0 || r.stderr != want {
		t.Errorf("got %+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, configSchemaName)); !bytes.Equal(b, configSchema) {
		t.Error("schema not written")
	}
	if fi, _ := os.Stat(filepath.Join(dir, ".env")); fi.Mode().Perm() != 0o600 {
		t.Errorf(".env mode %v", fi.Mode())
	}
	if r := cli(t, nil, []string{"XDG_CONFIG_HOME=" + home}, "-q", "--list-templates"); r.code != 0 || r.stderr != "" {
		t.Errorf("second run, quiet: %+v", r)
	}
	if r := cli(t, nil, []string{"XDG_CONFIG_HOME=" + home}, "-v", "--list-templates"); r.code != 0 || strings.Contains(r.stderr, "Created") || strings.Contains(r.stderr, "could not update") {
		t.Errorf("third run: %+v", r)
	}
}

func TestCLIInstallsOnlyTheDefaultsNotGiven(t *testing.T) {
	flags, _ := fixture(t, "")
	home := t.TempDir()
	dir := filepath.Join(home, "quick-ai")
	r := cli(t, nil, []string{"XDG_CONFIG_HOME=" + home}, flags[0], flags[1], "--list-templates")
	if r.code != 0 || r.stderr != "Created "+filepath.Join(dir, ".env")+"\n" {
		t.Errorf("--config only: %+v", r)
	}
	home = t.TempDir()
	dir = filepath.Join(home, "quick-ai")
	r = cli(t, nil, []string{"XDG_CONFIG_HOME=" + home}, flags[2], flags[3], "--list-templates")
	if r.code != 0 || r.stderr != "Created "+filepath.Join(dir, "config.toml")+"\n" {
		t.Errorf("--env only: %+v", r)
	}
	if r := cli(t, nil, []string{"HOME="}, append(flags, "--list-templates")...); r.code != 0 {
		t.Errorf("both given, no HOME: %+v", r)
	}
	if r := cli(t, nil, []string{"HOME="}, "--list-templates"); r.code != 1 || !strings.HasPrefix(r.stderr, "Error: could not determine config dir (is HOME set?): ") {
		t.Errorf("none given, no HOME: %+v", r)
	}
}

func TestCLISaysWhenTheSchemaCannotBeUpdated(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, "quick-ai", configSchemaName), 0o755)
	r := cli(t, nil, []string{"XDG_CONFIG_HOME=" + home}, "-v", "--list-templates")
	if r.code != 0 || !strings.Contains(r.stderr, "could not update "+filepath.Join(home, "quick-ai", configSchemaName)+": ") {
		t.Errorf("got %+v", r)
	}
}

func TestCLIHoldsBackEveryCheckedReply(t *testing.T) {
	for template, reply := range map[string]string{"failonly": "rm x", "expectonly": "no"} {
		flags, _ := fixture(t, reply)
		if r := cli(t, nil, nil, append(flags, template, "x")...); r.code != exitFailed || r.stdout != "" {
			t.Errorf("%s: got %+v", template, r)
		}
	}
	flags, _ := fixture(t, "ok")
	if r := cli(t, nil, nil, append(flags, "expectonly", "x")...); r.code != 0 || r.stdout != "ok\n" {
		t.Errorf("passing: got %+v", r)
	}
}

// signalWriter records what it is given and closes seen once it holds want.
type signalWriter struct {
	mu   sync.Mutex
	buf  strings.Builder
	want string
	seen chan struct{}
}

func (w *signalWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	if w.want != "" && strings.Contains(w.buf.String(), w.want) {
		close(w.seen)
		w.want = ""
	}
	return len(p), nil
}

func TestAskStreamsUncheckedRepliesAsTheyArrive(t *testing.T) {
	out := &signalWriter{want: "a", seen: make(chan struct{})}
	streamed := false
	c, _ := backend(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-out.seen:
			streamed = true
		case <-time.After(2 * time.Second):
		}
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"b\"}}]}\n\n")
	})
	q := &query{client: c, body: []byte("{}")}
	if err := q.ask(out); err != nil || out.buf.String() != "ab\n" || !streamed {
		t.Errorf("got %q, %v, streamed %v", out.buf.String(), err, streamed)
	}
}

func TestCompleteEndsAStreamedReplyWithANewline(t *testing.T) {
	c, _ := backend(t, stream("data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n"))
	var out strings.Builder
	if reply, err := complete(context.Background(), c, nil, true, &out); reply != "a" || err != nil || out.String() != "a\n" {
		t.Errorf("got %q, %v, stdout %q", reply, err, out.String())
	}
}

func TestAppVersion(t *testing.T) {
	if got := appVersion(); got != "dev" {
		t.Errorf("test build: %q", got)
	}
	AppVersion = "1.2.3"
	t.Cleanup(func() { AppVersion = "" })
	if got := appVersion(); got != "1.2.3" {
		t.Errorf("release build: %q", got)
	}
}

func TestStdinHasData(t *testing.T) {
	devNull, _ := os.Open(os.DevNull)
	defer devNull.Close()
	r, w, _ := os.Pipe()
	defer r.Close()
	defer w.Close()
	regular, _ := os.Open(writeFile(t, "in", "x"))
	closed, _ := os.Open(writeFile(t, "closed", "x"))
	closed.Close()
	for name, tc := range map[string]struct {
		f    *os.File
		want bool
	}{"/dev/null": {devNull, false}, "pipe": {r, true}, "file": {regular, true}, "closed": {closed, false}} {
		if got := stdinHasData(tc.f); got != tc.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
	regular.Close()
}

func TestCLIVerboseLogs(t *testing.T) {
	flags, _ := fixture(t, "hi")
	r := cli(t, nil, nil, append(flags, "-vv", "ask", "x")...)
	for _, want := range []string{"Cwd: ", "Env: " + flags[3], "Config: " + flags[1], "Backend: ", "Model: base-model", "--- system ---\nAnswer.\n--- user ---\nx\n---"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.stderr)
		}
	}
	if r := cli(t, nil, nil, append(flags, "-vvv", "-q", "ask", "x")...); r.stderr != "" {
		t.Errorf("-q should cancel -v: %q", r.stderr)
	}
}

func TestCLIReadsInputFiles(t *testing.T) {
	flags, bodies := fixture(t, "ok")
	in := writeFile(t, "in.txt", "from file")
	r := cli(t, strings.NewReader("and stdin"), nil, append(flags, "-i", in, "ask")...)
	if r.code != 0 || !strings.Contains((*bodies)[0], `"content":"from file\n\nand stdin"`) {
		t.Errorf("got %+v, body %s", r, (*bodies)[0])
	}
	if r := cli(t, nil, nil, append(flags, "-i", in, "ask", "words")...); r.code != 1 || r.stderr != "Error: positional input cannot be combined with --input\n" {
		t.Errorf("both: %+v", r)
	}
	missing := filepath.Join(t.TempDir(), "missing.txt")
	if r := cli(t, nil, nil, append(flags, "-i", missing, "ask")...); r.code != 1 || r.stderr != "Error: open "+missing+": no such file or directory\n" {
		t.Errorf("missing: %+v", r)
	}
}
