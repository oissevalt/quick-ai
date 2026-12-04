package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jessevdk/go-flags"
)

type CommandlineArguments struct {
	InputFilepath  flags.Filename `short:"i" long:"input" description:"Read input from this file instead of the positional arguments"`
	EnvFilepath    flags.Filename `short:"e" long:"env" description:"Environment file path (default: ~/.config/quick-ai/.env)"`
	ConfigFilepath flags.Filename `long:"config" description:"Config file path (default: ~/.config/quick-ai/config.toml)"`
	ModelName      string         `short:"m" long:"model" description:"The model to use, overriding the config"`
	Quiet          bool           `short:"q" long:"quiet" description:"Print only errors; cancels all -v"`
	Verbose        []bool         `short:"v" long:"verbose" description:"Print more information; -vv adds the final prompt, -vvv HTTP details"`
	DefaultConfig  bool           `long:"default-config" description:"Print the bundled default config.toml and exit"`
	ListTemplates  bool           `long:"list-templates" description:"Print the template names in the config, separated by commas with no space, and exit"`
	Version        bool           `long:"version" description:"Print the version and exit"`

	// Number of -v given (0 to maxVerbosity), zeroed by -q.
	verbosity int

	// Set when the paths above were not given on the command line, so the
	// default files may be installed.
	defaultConfig, defaultEnv bool
}

const maxVerbosity = 3

const version = "1.0.0"

var CLIArgs CommandlineArguments

// parseCLI parses the command line into CLIArgs and returns the positional
// arguments: the template name followed by the input words. Options may
// appear anywhere; words after `--` are never taken as options.
func parseCLI() ([]string, error) {
	p := flags.NewParser(&CLIArgs, flags.Default)
	p.Usage = "[OPTIONS] TEMPLATE [INPUT...]\n\n" +
		"Input is taken from INPUT, or from --input, plus anything piped to stdin.\n" +
		"Quote INPUT, or put it after --, if it contains words starting with a dash."
	rest, err := p.Parse()
	if err != nil {
		var ferr *flags.Error
		if errors.As(err, &ferr) && ferr.Type == flags.ErrHelp {
			os.Exit(0)
		}
		os.Exit(2) // go-flags has already printed the error
	}

	if n := len(CLIArgs.Verbose); n > maxVerbosity {
		fmt.Fprintf(os.Stderr, "Error: -v can be given at most %d times, got %d\n", maxVerbosity, n)
		os.Exit(2)
	} else if !CLIArgs.Quiet {
		CLIArgs.verbosity = n
	}

	if CLIArgs.Version {
		fmt.Println("quick-ai " + version)
		os.Exit(0)
	}

	if CLIArgs.DefaultConfig {
		if _, err := os.Stdout.Write(defaultConfig); err != nil {
			fatalf("%v", err)
		}
		os.Exit(0)
	}

	if CLIArgs.EnvFilepath == "" || CLIArgs.ConfigFilepath == "" {
		dir, err := configDir()
		if err != nil {
			return nil, fmt.Errorf("could not determine config dir (is HOME set?): %w", err)
		}
		if CLIArgs.EnvFilepath == "" {
			CLIArgs.EnvFilepath = flags.Filename(filepath.Join(dir, ".env"))
			CLIArgs.defaultEnv = true
		}
		if CLIArgs.ConfigFilepath == "" {
			CLIArgs.ConfigFilepath = flags.Filename(filepath.Join(dir, "config.toml"))
			CLIArgs.defaultConfig = true
		}
	}

	if len(rest) == 0 && !CLIArgs.ListTemplates {
		p.WriteHelp(os.Stderr)
		os.Exit(2)
	}

	if wd, err := os.Getwd(); err == nil {
		infof("CWD: %s", wd)
	}
	infof("Env: %s", CLIArgs.EnvFilepath)
	infof("Config: %s", CLIArgs.ConfigFilepath)
	return rest, nil
}

// readInput gathers the user message: the positional words or the --input
// file, followed by whatever is piped or redirected into stdin.
func readInput(words []string) (string, error) {
	var parts []string
	if CLIArgs.InputFilepath != "" {
		if len(words) > 0 {
			return "", errors.New("positional input cannot be combined with --input")
		}
		b, err := os.ReadFile(string(CLIArgs.InputFilepath))
		if err != nil {
			return "", err
		}
		parts = append(parts, string(b))
	} else if len(words) > 0 {
		parts = append(parts, strings.Join(words, " "))
	}

	if stdinHasData() {
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			return "", fmt.Errorf("reading stdin: %w", err)
		}
		parts = append(parts, string(b))
	}

	input := strings.TrimSpace(strings.Join(parts, "\n\n"))
	if input == "" {
		return "", errors.New("no input: pass it as arguments, with --input, or through a pipe")
	}
	return input, nil
}

// stdinHasData reports whether stdin is a pipe or a redirected file, as
// opposed to a terminal or /dev/null.
func stdinHasData() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	m := fi.Mode()
	return m&os.ModeNamedPipe != 0 || m.IsRegular()
}

// logf prints to stderr when at least level -v flags are in effect.
func logf(level int, format string, a ...any) {
	if CLIArgs.verbosity >= level {
		fmt.Fprintf(os.Stderr, format+"\n", a...)
	}
}

func infof(format string, a ...any) { logf(1, format, a...) }

func warnf(format string, a ...any) {
	if !CLIArgs.Quiet {
		fmt.Fprintf(os.Stderr, "Warning: "+format+"\n", a...)
	}
}

func fatalf(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "Error: "+format+"\n", a...)
	os.Exit(1)
}
