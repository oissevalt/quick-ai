# quick-ai
A terminal AI interface.

I built this tool for quickly getting the commands I need and understanding complex commands. However, the template system might be fit for other functionalities too.

## Project structure

`default` contains template config and env file to be released to `~/.config/quick-ai` at startup.

`completions` contains completion files for shell environments.

`scripts` contains helper scripts for this repo.

## Contribution guidelines

Using AI tools is fine but make sure you read all the code yourself before creating a PR.

For the sanity of everyone reviewing the PR, keep changes under 500 lines.

quick-ai is a lightweight CLI tool for one-off questions, so functionalities such as web search, tool use and chat context are currently not on agenda.
