#!/usr/bin/env bash
set -euo pipefail

git show "${1}:build.gradle.kts" |
  sed -nE 's/^version[[:space:]]*=[[:space:]]*"([0-9]+\.[0-9]+\.[0-9]+)"[[:space:]]*$/v\1/p'
