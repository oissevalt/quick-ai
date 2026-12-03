package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/jessevdk/go-flags"
)

type CommandlineArguments struct {
	InputFilepath  flags.Filename `short:"i" long:"input" default:"" description:"Input file path"`
	EnvFilepath    flags.Filename `short:"e" long:"env" default:"" description:"Environment file path"`
	ConfigFilepath flags.Filename `long:"config" default:"" description:"Config file path"`
	ModelName      string         `short:"m" long:"model" default:"" description:"The model to use"`
	Quiet          bool           `short:"q" long:"quiet" description:"Print less information, cancels with verbose"`
	Verbose        bool           `short:"v" long:"verbose" description:"Print more information, cancels with quiet"`
}

var CLIArgs CommandlineArguments

func init() {
	p := flags.NewParser(&CLIArgs, flags.Default)
	if _, err := p.Parse(); err != nil {
		switch ferr := err.(type) {
		case *flags.Error:
			if ferr.Type == flags.ErrHelp {
				os.Exit(0)
			}
			os.Exit(1)
		default:
			os.Exit(1)
		}
	}

	if CLIArgs.Verbose && CLIArgs.Quiet {
		CLIArgs.Verbose = false
		CLIArgs.Quiet = false
	}

	h, err := os.UserHomeDir()
	if err != nil {
		if !CLIArgs.Quiet {
			fmt.Println("Error: could not retrive home dir. Make sure HOME is set.")
		}
		return
	}

	config := filepath.Join(".config/quick-ai")

	if CLIArgs.EnvFilepath == "" {
		CLIArgs.EnvFilepath = flags.Filename(filepath.Join(h, config, ".env"))
	}

	if CLIArgs.ConfigFilepath == "" {
		CLIArgs.ConfigFilepath = flags.Filename(filepath.Join(h, config, "config.toml"))
	}

	wd, err := os.Getwd()
	if err != nil {
		if !CLIArgs.Quiet {
			fmt.Println("Warning: could not retrive cwd. I/O operations may fail.")
		}
	}

	if CLIArgs.Verbose {
		if wd != "" {
			fmt.Println("CWD:", wd)
		}
		fmt.Println("Env:", CLIArgs.EnvFilepath)
		fmt.Println("Config:", CLIArgs.ConfigFilepath)
	}
}
