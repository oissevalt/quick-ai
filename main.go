package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"strings"

	"github.com/joho/godotenv"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
)

const apiKeyVar = "QUICK_AI_API_KEY"

func main() {
	args, err := parseCLI()
	if err != nil {
		fatalf("%v", err)
	}
	installDefaults()

	cfg, err := loadConfig(string(CLIArgs.ConfigFilepath))
	if err != nil {
		fatalf("loading config: %v", err)
	}
	if CLIArgs.ListTemplates {
		fmt.Println(strings.Join(cfg.templateNames(), ","))
		return
	}
	name, words := args[0], args[1:]
	if err := godotenv.Load(string(CLIArgs.EnvFilepath)); err != nil {
		if !CLIArgs.defaultEnv || !errors.Is(err, fs.ErrNotExist) {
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
	input, err := readInput(words)
	if err != nil {
		fatalf("%v", err)
	}

	key := Secret(os.Getenv(apiKeyVar))
	if key == "" {
		fatalf("%s is not set; put it in %s or export it", apiKeyVar, CLIArgs.EnvFilepath)
	}
	model := CLIArgs.ModelName
	if model == "" {
		model = cfg.Program.Model
	}
	if model == "" {
		fatalf("no model: set program.model in the config or pass --model")
	}
	if cfg.Program.Backend == "" {
		fatalf("program.backend is not set in the config")
	}
	baseURL := strings.TrimSuffix(strings.TrimRight(cfg.Program.Backend, "/"), "/chat/completions")

	req := openai.ChatCompletionNewParams{
		Model: model,
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.SystemMessage(system),
			openai.UserMessage(input),
		},
	}
	params := cfg.Program.Parameters.merge(tmpl.Parameters)
	reqOpts, err := params.apply(&req)
	if err != nil {
		fatalf("template %q: %v", tmpl.Name, err)
	}

	infof("Backend: %s", baseURL)
	infof("Model: %s", model)
	logf(2, "--- system ---\n%s\n--- user ---\n%s\n---", system, input)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	opts := []option.RequestOption{option.WithBaseURL(baseURL), option.WithAPIKey(string(key))}
	if strings.HasPrefix(baseURL, "http://") {
		// For local backends (Ollama, llama.cpp, ...). The SDK still only
		// allows plain HTTP to loopback addresses.
		opts = append(opts, option.WithUnsafeAllowHTTP())
	}
	if CLIArgs.verbosity >= 3 {
		opts = append(opts, option.WithMiddleware(logHTTP))
	}
	client := openai.NewClient(opts...)

	// With fail_if set, hold the reply back until it has been checked, so a
	// failed reply never reaches stdout (e.g. `quick-ai cmd ... | sh`).
	live := len(failRes) == 0
	reply, err := complete(ctx, &client, req, reqOpts, live)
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
	if !live {
		writeReply(reply)
	}
}

// exitFailed is the exit status when the response trips a fail condition, so
// scripts can tell it apart from other errors (status 1).
const exitFailed = 3

func failResponse(reply, format string, a ...any) {
	fmt.Fprintf(os.Stderr, "Failed: "+format+"\n", a...)
	if s := strings.TrimSpace(reply); s != "" && !CLIArgs.Quiet {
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
// locations when they are missing. Explicitly given paths are left alone.
func installDefaults() {
	for _, f := range []struct {
		use  bool
		path string
		data []byte
		perm fs.FileMode
	}{
		{CLIArgs.defaultConfig, string(CLIArgs.ConfigFilepath), defaultConfig, 0o644},
		{CLIArgs.defaultEnv, string(CLIArgs.EnvFilepath), defaultEnv, 0o600},
	} {
		if !f.use {
			continue
		}
		created, err := installDefault(f.path, f.data, f.perm)
		if err != nil {
			warnf("could not create %s: %v", f.path, err)
		} else if created && !CLIArgs.Quiet {
			os.Stderr.WriteString("Created " + f.path + "\n")
		}
	}
}

// complete streams the model's reply and returns it in full. With live set,
// the reply is also written to stdout as it arrives.
func complete(ctx context.Context, client *openai.Client, req openai.ChatCompletionNewParams, opts []option.RequestOption, live bool) (string, error) {
	stream := client.Chat.Completions.NewStreaming(ctx, req, opts...)
	defer stream.Close()

	var sb strings.Builder
	for stream.Next() {
		chunk := stream.Current()
		if len(chunk.Choices) == 0 {
			continue
		}
		if s := chunk.Choices[0].Delta.Content; s != "" {
			sb.WriteString(s)
			if live {
				os.Stdout.WriteString(s)
			}
		}
	}
	if live && sb.Len() > 0 && !strings.HasSuffix(sb.String(), "\n") {
		os.Stdout.WriteString("\n")
	}
	return sb.String(), stream.Err()
}

type Secret string

func (Secret) String() string   { return "[REDACTED]" }
func (Secret) GoString() string { return `"[REDACTED]"` }
