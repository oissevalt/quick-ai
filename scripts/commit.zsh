#!/usr/bin/env zsh

git commit -e -F <(git diff --staged | quick-ai commit)