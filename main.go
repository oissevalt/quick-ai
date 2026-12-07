package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/joho/godotenv"
)

// AppVersion is set by release builds with -ldflags "-X main.AppVersion=...".
// When it is empty, appVersion falls back to the version the Go toolchain
// stamped into the binary (the module version for go install, VCS info for
// local builds).
var AppVersion string

func appVersion() string {
	if AppVersion != "" {
		return AppVersion
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	return "dev"
}

const apiKeyVar = "QUICK_AI_API_KEY"

func main() {
	args, err := parseCLI()
	if err != nil {
		fatalf("%v", err)
	}
	installDefaults()

	cfg, err := loadConfig(string(Args.ConfigFilepath))
	if err != nil {
		fatalf("loading config: %v", err)
	}
	if Args.ListTemplates {
		fmt.Println(strings.Join(cfg.templateNames(), ","))
		return
	}
	name, words := args[0], args[1:]
	if err := godotenv.Load(string(Args.EnvFilepath)); err != nil {
		if !Args.defaultEnv || !errors.Is(err, fs.ErrNotExist) {
			fatalf("loading env file: %v", err)
		}
	}

	tmpl, err := cfg.findTemplate(name)
	if err != nil {
		fatalf("%v", err)
	}
	system, err := cfg.systemPrompt(tmpl)
	if err != nil {
		fatalf("%v", err)
	}
	failRes, err := tmpl.failPatterns()
	if err != nil {
		fatalf("%v", err)
	}
	expectRes, err := tmpl.expectPatterns()
	if err != nil {
		fatalf("%v", err)
	}
	cliParams, err := parseParameters(Args.Parameters)
	if err != nil {
		fatalf("%v", err)
	}
	input, err := readInput(words)
	if err != nil {
		fatalf("%v", err)
	}

	key := Secret(os.Getenv(apiKeyVar))
	if key == "" {
		fatalf("%s is not set; put it in %s or export it", apiKeyVar, Args.EnvFilepath)
	}
	model := cmp.Or(Args.ModelName, tmpl.Model, cfg.Program.Model)
	if model == "" {
		fatalf("no model: set program.model in config or pass --model")
	}
	if cfg.Program.Backend == "" {
		fatalf("program.backend is not set in config")
	}
	client, err := newChatClient(cfg.Program.Backend, key)
	if err != nil {
		fatalf("%v", err)
	}
	params := cfg.Program.Parameters.merge(tmpl.Parameters).merge(cliParams)
	body, err := requestBody(model, system, input, params)
	if err != nil {
		fatalf("template %q: %v", tmpl.Name, err)
	}

	infof("Backend: %s", client.endpoint)
	infof("Model: %s", model)
	logf(2, "--- system ---\n%s\n--- user ---\n%s\n---", system, input)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	// With fail_if or expect set, hold the reply back until it has been
	// checked, so a failed reply never reaches stdout (e.g. `quick-ai cmd ... | sh`).
	live := len(failRes) == 0 && len(expectRes) == 0
	reply, err := complete(ctx, client, body, live)
	stop()
	if err != nil {
		fatalf("%v", err)
	}

	if strings.TrimSpace(reply) == "" {
		switch {
		case tmpl.FailEmptyOrEOF == nil:
			warnf("the model returned an empty response")
		case *tmpl.FailEmptyOrEOF:
			failResponse(reply, "the model returned an empty response")
		}
	}
	for i, re := range failRes {
		if re.MatchString(reply) {
			failResponse(reply, "response matched fail_if %q", tmpl.FailIf[i])
		}
	}
	if len(expectRes) > 0 && !slices.ContainsFunc(expectRes, func(re *regexp.Regexp) bool {
		return re.MatchString(reply)
	}) {
		failResponse(reply, "response didn't match anything in expect")
	}
	if !live {
		writeReply(reply)
	}
}

// exitFailed is the exit status when the response trips a fail condition, so
// scripts can tell it apart from other errors (status 1).
const exitFailed = 3

func failResponse(reply, format string, a ...any) {
	fmt.Fprintf(os.Stderr, "Failed: "+format+"\n", a...)
	if s := strings.TrimSpace(reply); s != "" && !Args.Quiet {
		fmt.Fprintln(os.Stderr, s)
	}
	os.Exit(exitFailed)
}

func writeReply(s string) {
	os.Stdout.WriteString(s)
	if s != "" && !strings.HasSuffix(s, "\n") {
		os.Stdout.WriteString("\n")
	}
}

// installDefaults releases the bundled config and env files to the default
// locations when they are missing, and keeps the config schema beside them up
// to date. Explicitly given paths are left alone.
func installDefaults() {
	for _, f := range []struct {
		use  bool
		path string
		data []byte
		perm fs.FileMode
	}{
		{Args.defaultConfig, string(Args.ConfigFilepath), defaultConfig, 0o644},
		{Args.defaultEnv, string(Args.EnvFilepath), defaultEnv, 0o600},
	} {
		if !f.use {
			continue
		}
		created, err := installDefault(f.path, f.data, f.perm)
		if err != nil {
			warnf("could not create %s: %v", f.path, err)
		} else if created && !Args.Quiet {
			os.Stderr.WriteString("Created " + f.path + "\n")
		}
	}

	// The schema follows the installed version, so it is refreshed on every
	// upgrade rather than only created once.
	if Args.defaultConfig {
		path := filepath.Join(filepath.Dir(string(Args.ConfigFilepath)), configSchemaName)
		if err := syncFile(path, configSchema, 0o644); err != nil {
			infof("could not update %s: %v", path, err)
		}
	}
}

// complete streams the model's reply and returns it in full. With live set,
// the reply is also written to stdout as it arrives.
func complete(ctx context.Context, client *chatClient, body []byte, live bool) (string, error) {
	var sb strings.Builder
	err := client.complete(ctx, body, func(s string) {
		sb.WriteString(s)
		if live {
			os.Stdout.WriteString(s)
		}
	})
	if live && sb.Len() > 0 && !strings.HasSuffix(sb.String(), "\n") {
		os.Stdout.WriteString("\n")
	}
	return sb.String(), err
}

type Secret string

func (Secret) String() string   { return "[REDACTED]" }
func (Secret) GoString() string { return `"[REDACTED]"` }
