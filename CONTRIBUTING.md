# Contributing to quick-ai

## Guidelines

Using AI tools is fine but make sure you read all the code yourself before opening a PR. To save the English language from AI-speak, it is recommended that any user-facing messages be written by a human.

For the sanity of everyone reviewing the PR, keep changes at around 500 lines or fewer.

quick-ai is designed for one-off questions, so functionalities such as web search, tool use and chat context are currently not on agenda.

## Pull Requests

Contributors cannot directly push to `main`. To contribute, open a Pull Request.

## Project structure

`default` contains template files to be released to `~/.config/quick-ai` at startup. These are embedded in the binary. If you make changes to them, make sure they are typical so most users don't need heavy modifications to make things work.

`default/config.schema.json` is the schema file for `config.toml`. TOML doesn't have an official schema language but many TOML editors and language servers (like Even Better TOML and taplo) follow JSON schemas. Unlike the other files, it is rewritten on every run whenever the installed copy differs, so users always get the schema of the version they're running. When you add, remove or change a config option, update the schema in the same PR: it rejects unknown keys, so a missing option shows up as an error in users' editors.

`completions` contains completion files for shell environments.

`os_unix.go`, `os_darwin.go` and `os_windows.go` implement the `os` append entry for each platform. When making changes to these files, make sure to test them on that exact platform.

## Building

The project uses [Task](https://taskfile.dev):

- `task build` builds a stripped, static `quick-ai` binary in the project root.
- `task snapshot` uses [GoReleaser](https://goreleaser.com) to build the release archives for every platform into `dist/` without publishing anything. Make sure GoReleaser is present in PATH.
