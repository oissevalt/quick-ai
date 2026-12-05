# quick-ai
A terminal AI interface.

I built this tool for quickly getting the commands I need and understanding complex commands. However, the template system might be fit for other functionalities too.

## Installation

Download an archive for your platform from [Releases](https://github.com/oissevalt/quick-ai/releases) and put `quick-ai` somewhere on your PATH (I personally alias it to `qai`).

Each release has a `checksums.txt` and a build provenance attestation, which you can check with:

```sh
gh attestation verify quick-ai_<version>_<os>_<arch>.tar.gz --repo oissevalt/quick-ai
```

Or build it with Go:

```sh
go install github.com/oissevalt/quick-ai@latest
```

## Setup

On first run, quick-ai writes a default `config.toml` and `.env` to `~/.config/quick-ai` (or `$XDG_CONFIG_HOME/quick-ai`). Put your API key in `.env` as `QUICK_AI_API_KEY`, or export it in your shell, and set the backend and model in `config.toml`. Any OpenAI-compatible Chat Completions endpoint works; the default is OpenRouter.

`quick-ai --default-config` prints the bundled config, in case you need to reset the config.

## Usage

```
quick-ai [OPTIONS] TEMPLATE [INPUT...]
```

Input is taken from the arguments, from `--input FILE`, and from anything piped to stdin. The default config comes with three templates:

```sh
quick-ai cmd find files over 100MB modified this week
quick-ai explain 'tar -xzvf archive.tar.gz -C /opt'
git diff --staged | quick-ai commit
```

Add your own under `[[templates]]` in `config.toml`. A template can set its own `model`, such as a cheap one for `cmd` and a stronger one for `explain`. Run `quick-ai --help` for all options.

Model parameters can be changed for a single run with `-p`, written the same way as in `config.toml`. They take precedence over both `[program]` and the template:

```sh
quick-ai cmd -p 'temperature = 0.2, reasoning_effort = "high"' find files over 100MB
```

## Shell completion

`completions` contains completion files for shell environments. For zsh, copy `completions/_quick-ai-zsh` as `_quick-ai` into a folder in your `$fpath`. It completes template names from your config.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).
