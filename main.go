package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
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
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		os.Exit(report(err))
	}
}

// exitError ends the program with code, after printing msg to stderr unless
// it is empty. Other errors print as "Error: ..." and end it with status 1.
type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string { return e.msg }

// report prints err for the user and returns the exit status it calls for.
func report(err error) int {
	var ee *exitError
	if errors.As(err, &ee) {
		if ee.msg != "" {
			fmt.Fprintln(os.Stderr, ee.msg)
		}
		return ee.code
	}
	fmt.Fprintf(os.Stderr, "Error: %v\n", err)
	return 1
}

func run(argv []string, stdin *os.File, stdout io.Writer) error {
	args, err := parseCLI(argv, stdout)
	if err != nil {
		return err
	}
	installDefaults()

	cfg, err := loadConfig(string(Args.ConfigFilepath))
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}
	if Args.ListTemplates {
		fmt.Fprintln(stdout, strings.Join(cfg.templateCalls(), ","))
		return nil
	}
	if err := loadEnv(); err != nil {
		return err
	}
	q, err := prepare(cfg, args[0], args[1:], stdin)
	if err != nil {
		return err
	}
	return q.ask(stdout)
}

// loadEnv loads the env file. Only the default one may be missing.
func loadEnv() error {
	err := godotenv.Load(string(Args.EnvFilepath))
	if err == nil || Args.defaultEnv && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("loading env file: %w", err)
}

// query is a request ready to send, with the checks its reply must pass.
type query struct {
	client *chatClient
	body   []byte
	checks replyChecks
}

// prepare builds the request for template name. The steps run in this order
// so that the first problem the user meets is the one they'd expect.
func prepare(cfg *Config, name string, words []string, stdin *os.File) (*query, error) {
	tmpl, err := cfg.findTemplate(name)
	if err != nil {
		return nil, err
	}
	system, err := cfg.systemPrompt(tmpl)
	if err != nil {
		return nil, err
	}
	checks, err := tmpl.replyChecks()
	if err != nil {
		return nil, err
	}
	cliParams, err := parseParameters(Args.Parameters)
	if err != nil {
		return nil, err
	}
	input, err := readInput(words, stdin)
	if err != nil {
		return nil, err
	}
	client, model, err := connect(cfg, tmpl)
	if err != nil {
		return nil, err
	}
	params := cfg.Program.Parameters.merge(tmpl.Parameters).merge(cliParams)
	body, err := requestBody(model, system, input, params)
	if err != nil {
		return nil, fmt.Errorf("template %q: %w", tmpl.Name, err)
	}

	infof("Backend: %s", client.endpoint)
	infof("Model: %s", model)
	logf(2, "--- system ---\n%s\n--- user ---\n%s\n---", system, input)
	return &query{client: client, body: body, checks: checks}, nil
}

// connect picks the model and makes a client for the configured backend.
func connect(cfg *Config, tmpl *Template) (*chatClient, string, error) {
	key := Secret(os.Getenv(apiKeyVar))
	if key == "" {
		return nil, "", fmt.Errorf("%s is not set; put it in %s or export it", apiKeyVar, Args.EnvFilepath)
	}
	model := cmp.Or(Args.ModelName, tmpl.Model, cfg.Program.Model)
	if model == "" {
		return nil, "", errors.New("no model: set program.model in config or pass --model")
	}
	if cfg.Program.Backend == "" {
		return nil, "", errors.New("program.backend is not set in config")
	}
	client, err := newChatClient(cfg.Program.Backend, key)
	return client, model, err
}

// ask sends the query and writes the reply to stdout once it passes the checks.
func (q *query) ask(stdout io.Writer) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	live := q.checks.live()
	reply, err := complete(ctx, q.client, q.body, live, stdout)
	stop()
	if err != nil {
		return err
	}
	if err := q.checks.verify(reply); err != nil {
		return err
	}
	if !live {
		writeReply(stdout, reply)
	}
	return nil
}

func writeReply(w io.Writer, s string) {
	io.WriteString(w, s)
	if s != "" && !strings.HasSuffix(s, "\n") {
		io.WriteString(w, "\n")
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
func complete(ctx context.Context, client *chatClient, body []byte, live bool, stdout io.Writer) (string, error) {
	var sb strings.Builder
	err := client.complete(ctx, body, func(s string) {
		sb.WriteString(s)
		if live {
			io.WriteString(stdout, s)
		}
	})
	if live && sb.Len() > 0 && !strings.HasSuffix(sb.String(), "\n") {
		io.WriteString(stdout, "\n")
	}
	return sb.String(), err
}

type Secret string

func (Secret) String() string   { return "[REDACTED]" }
func (Secret) GoString() string { return `"[REDACTED]"` }
