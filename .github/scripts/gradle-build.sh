#!/usr/bin/env bash
set -euo pipefail

log=$(mktemp)
trap 'rm -f "$log"' EXIT

# Only retry dependency downloads during configuration. Once any task starts,
# even an HTTP 429 in test output must never trigger a second build.
rate_limited() {
  awk '
    /^> Task / { started = 1 }
    /^\* What went wrong:/ { failures++; failure = 1; resolving = 0 }
    /^\* Try:/ { failure = 0 }
    failure && /Could not resolve all (artifacts|files|dependencies) for configuration/ { resolving = 1 }
    failure && resolving && download && /> Received status code 429 from server:/ { limited = 1 }
    /> Received status code / && !/> Received status code 429 from server:/ { other_status = 1 }
    { download = /> Could not (GET|HEAD) / }
    END { exit !(limited && failures == 1 && !started && !other_status) }
  ' "$log"
}

delay=30
for attempt in 1 2 3 4; do
  # tee replaces the previous log so an earlier 429 cannot mask a new failure.
  if ./gradlew build --console=plain 2>&1 | tee "$log"; then
    exit 0
  else
    status=$?
  fi
  if (( status != 1 || attempt == 4 )) || ! rate_limited; then
    exit "$status"
  fi
  echo "::warning::Gradle dependency download rate limited (HTTP 429). Retrying in ${delay}s."
  sleep "$delay"
  delay=$((delay * 2))
done
