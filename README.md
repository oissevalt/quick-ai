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

On first run, quick-ai writes default configuration files to `~/.config/quick-ai` (or `$XDG_CONFIG_HOME/quick-ai`). By default it pulls `QUICK_AI_API_KEY` from `~/.config/quick-ai/.env`, but you can export it elsewhere too. Set the backend and model in `config.toml` (see comments in [default config](default/config.toml)).

`quick-ai --default-config` prints the bundled config, in case you need to reset the config.

## Usage

```
quick-ai [OPTIONS] TEMPLATE [INPUT...]
```

Run `quick-ai --help` for all options. Input can be from the arguments, from `--input FILE`, or from anything piped to stdin.

Add your own templates under `[[templates]]` in `config.toml`. See comments for template structure.

Model parameters can be changed for a single run with `-p`, written the same way as in `config.toml`. They take precedence over both `[program]` and the template:

```sh
quick-ai cmd -p 'temperature = 0.2, reasoning_effort = "high"' find files over 100MB
```

## Shell completion

`completions` contains completion files for shell environments. See each one's comments for how to use them.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).
