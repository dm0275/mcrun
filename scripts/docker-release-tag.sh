#!/bin/sh
set -eu

# CI compares Git revisions. Docker builds have only the checked-out file.
if [ "$#" -eq 0 ]; then
  gradle=$(cat build.gradle.kts)
else
  gradle=$(git show "${1}:build.gradle.kts")
fi

printf '%s\n' "$gradle" |
  sed -nE 's/^version[[:space:]]*=[[:space:]]*"([0-9]+\.[0-9]+\.[0-9]+)"[[:space:]]*$/v\1/p'
