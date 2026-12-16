#!/usr/bin/env bash
set -euo pipefail

script="$PWD/.github/scripts/gradle-build.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"

# Simulate Gradle and the clock without network requests or actual sleeps.
cat > gradlew <<'EOF'
#!/usr/bin/env bash
set -eu
[[ "$*" == "build --console=plain" ]] || exit 2
read -r result < results || exit 3
tail -n +2 results > remaining
mv remaining results
echo "$result" >> calls
case "$result" in
  ok) exit 0 ;;
  compile) echo '> Task :compile FAILED'; exit 1 ;;
  test) echo '> Task :test FAILED'; echo 'Expected HTTP 429'; result=429 ;;
  mixed) echo '> Received status code 401 from server: unauthorized'; result=429 ;;
  cancel) exit 130 ;;
esac
cat >&2 <<LOG
* What went wrong:
> Could not resolve all artifacts for configuration 'classpath'.
   > Could not GET 'https://example.invalid/artifact'.
      > Received status code $result from server: request failed
* Try:
LOG
exit 1
EOF
chmod +x gradlew
printf '%s\n' '#!/usr/bin/env bash' 'echo "wait-$1" >> calls' > sleep
chmod +x sleep

check() {
  local expected=$1 calls=$2 status=0
  shift 2
  printf '%s\n' "$@" > results
  : > calls
  PATH="$work:$PATH" bash "$script" > output || status=$?
  if [[ "$status" != "$expected" || "$(paste -sd ' ' calls)" != "$calls" ]]; then
    cat calls output >&2
    echo "Expected $calls (exit $expected), got exit $status" >&2
    exit 1
  fi
}

check 0 'ok' ok
check 0 '429 wait-30 429 wait-60 ok' 429 429 ok
check 1 '429 wait-30 429 wait-60 429 wait-120 429' 429 429 429 429 ok
check 1 '429 wait-30 compile' 429 compile ok
check 1 'test' test ok
check 1 'mixed' mixed ok
check 1 '403' 403 ok
check 130 'cancel' cancel ok
