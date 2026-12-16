#!/usr/bin/env bash
set -euo pipefail

# Use the live image revision as the comparison point. Never render untrusted
# commit subjects, paths or arbitrary registry labels in the approval summary.
repo="$GITHUB_SERVER_URL/$GITHUB_REPOSITORY"
{
  echo "### Docker release for review"
  echo "- Tags: \`$IMAGE:$RELEASE_TAG\` and \`$IMAGE:latest\`"
  echo "- Platforms: linux/amd64 and linux/arm64"
  echo "- Image digest: \`$DIGEST\`"
  echo "- Source: [$GITHUB_SHA]($repo/commit/$GITHUB_SHA)"
  subject=$(git log -1 --format=%s "$GITHUB_SHA")
  if [[ "$subject" =~ \(\#([0-9]+)\)$ ]]; then
    echo "- Pull request: [#${BASH_REMATCH[1]}]($repo/pull/${BASH_REMATCH[1]})"
  fi

  if [[ "$PREVIOUS_LATEST" == missing ]]; then
    echo "- No previous latest image. Review the full source before approval."
  elif base=$(skopeo inspect --config "docker://docker.io/$IMAGE@$PREVIOUS_LATEST" |
    jq -er '.config.Labels["org.opencontainers.image.revision"]') &&
    [[ "$base" =~ ^[0-9a-f]{40}$ ]] && git merge-base --is-ancestor "$base" "$GITHUB_SHA"; then
    echo "- [Changes since the current latest image]($repo/compare/$base...$GITHUB_SHA)"
    if ! git diff --quiet "$base" "$GITHUB_SHA" -- .github/ scripts/ Dockerfile .dockerignore build.gradle.kts gradle/; then
      echo "- **Review changes to build or publishing files before approving.**"
    fi
  else
    echo "- **Previous release revision unavailable. Verify changes manually before approving.**"
  fi
} >> "$GITHUB_STEP_SUMMARY"
