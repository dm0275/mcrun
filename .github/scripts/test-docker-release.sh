#!/usr/bin/env bash
# Run the actual workflow commands against a disposable registry simulation.
set -euo pipefail
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export RUNNER_TEMP="$tmp" GITHUB_OUTPUT="$tmp/outputs" GITHUB_STEP_SUMMARY="$tmp/summary"
export IMAGE=example/dashboard RELEASE_TAG=v1.2.3 GITHUB_REPOSITORY=example/dashboard
export GITHUB_SERVER_URL=https://github.com GITHUB_SHA
GITHUB_SHA=$(git rev-parse HEAD)

ruby -ryaml - "$tmp" <<'RUBY'
jobs = YAML.safe_load(File.read('.github/workflows/main.yml'), aliases: true)['jobs']
build, publish = jobs.values_at('image', 'publish')
abort unless jobs.select { |_, j| j['environment'] }.keys == ['publish']
abort unless publish['environment'] == 'docker-production'
abort unless publish['needs'].sort == %w[build image required]
abort unless build['needs'].sort == %w[build required]
abort unless jobs.select { |_, j| j.to_s.include?('secrets.DOCKER_') }.keys == ['publish']
[build, publish].each do |job|
  abort unless job['if'].include?("github.event_name == 'push'") && job['if'].include?("github.ref == 'refs/heads/main'")
end
abort unless build['if'].include?("needs.build.outputs.release_tag != ''")
abort unless publish['if'].include?("needs.image.outputs.publish == 'true'")
steps = publish['steps']
abort if steps.any? { |s| s['uses'].to_s.start_with?('actions/checkout') }
plan = steps.index { |s| s['id'] == 'plan' }
login = steps.index { |s| s['uses'].to_s.start_with?('docker/login-action@') }
abort unless plan < login && steps[login..].all? { |s| s['if'] == "steps.plan.outputs.publish == 'true'" }
abort unless steps[login]['with'] == {'username' => '${{ secrets.DOCKER_USERNAME }}', 'password' => '${{ secrets.DOCKER_TOKEN }}'}
abort unless steps.select { |s| s.to_s.include?('secrets.DOCKER_') } == [steps[login]]
abort unless steps[plan]['run'] == build['steps'].find { |s| s['id'] == 'plan' }['run']
File.write(File.join(ARGV[0], 'detect'), jobs['build']['steps'].find { |s| s['id'] == 'release' }['run'])
File.write(File.join(ARGV[0], 'version'), jobs['build']['steps'].find { |s| s['id'] == 'version' }['run'])
abort unless jobs['build']['outputs']['version'] == '${{ steps.version.outputs.version }}'
args = build['steps'].find { |s| s['id'] == 'build_image' }['with']['build-args']
abort unless args.lines.map(&:strip).include?('VERSION=${{ needs.build.outputs.version }}')
File.write(File.join(ARGV[0], 'artifact'), steps.first['run'])
File.write(File.join(ARGV[0], 'verify'), steps[plan]['run'])
File.write(File.join(ARGV[0], 'publish'), steps.last['run'])
RUBY

# Only a valid Gradle output matching the release tag can reach Docker.
(
  cd "$tmp"
  mkdir build
  if bash -eo pipefail version 2>/dev/null; then exit 1; fi
  for invalid in '' 'dev' 'v1.2.3' '1.2.2' $'1.2.3\nBUILD SUCCESSFUL'; do
    printf '%s\n' "$invalid" > build/version.txt
    if bash -eo pipefail version >/dev/null; then exit 1; fi
  done
  [[ ! -s "$GITHUB_OUTPUT" ]]
  printf '1.2.3\n' > build/version.txt
  bash -eo pipefail version
  [[ $(cat "$GITHUB_OUTPUT") == version=1.2.3 ]]
  : > "$GITHUB_OUTPUT"
)

export PATH="$tmp:$PATH"
export BEFORE_SHA=previous
cat > "$tmp/git" <<'MOCK'
#!/usr/bin/env bash
set -eu
if [[ "$1" == show && "$2" == previous:build.gradle.kts ]]; then
  echo "version = \"$PRIOR\""
elif [[ "$1" == show && "$2" == HEAD:build.gradle.kts ]]; then
  echo 'version = "1.2.3"'
else
  exit 1
fi
MOCK
chmod +x "$tmp/git"
PRIOR=1.2.3 bash -eo pipefail "$tmp/detect"
PRIOR=1.2.4 bash -eo pipefail "$tmp/detect"
[[ ! -s "$GITHUB_OUTPUT" ]]
PRIOR=1.2.2 bash -eo pipefail "$tmp/detect"
grep -qx 'tag=v1.2.3' "$GITHUB_OUTPUT"
ARTIFACT_ID=123 bash "$tmp/artifact"
for id in '' '1,2' 'bad'; do
  if ARTIFACT_ID=$id bash "$tmp/artifact"; then exit 1; fi
done

export ARCHIVE="$tmp/approved/release.tar"
mkdir "$tmp/approved"
echo fixture > "$ARCHIVE"
echo '{"manifests":[{"platform":{"os":"linux","architecture":"amd64"}},{"platform":{"os":"linux","architecture":"arm64"}}]}' > "$tmp/manifest"
export DIGEST EXPECTED_SHA
DIGEST="sha256:$(sha256sum "$tmp/manifest" | cut -d' ' -f1)"
EXPECTED_SHA=$(sha256sum "$ARCHIVE" | cut -d' ' -f1)

cat > "$tmp/gh" <<'MOCK'
#!/usr/bin/env bash
echo "version = \"${CURRENT:-1.2.3}\""
MOCK
cat > "$tmp/skopeo" <<'MOCK'
#!/usr/bin/env bash
set -eu
cd "$RUNNER_TEMP"
case "$1" in
  --override-os)
    jq -n --arg arch "$4" '{os:"linux",architecture:(env.ARCH // $arch),config:{Labels:{
      "org.opencontainers.image.revision":(env.REVISION // env.GITHUB_SHA),
      "org.opencontainers.image.version":env.RELEASE_TAG}}}'
    ;;
  inspect)
    case "$3" in
      oci-archive:*) cat manifest ;;
      docker://*)
        if [[ -f "${3##*:}" ]]; then cat "${3##*:}"
        else echo "${ERROR:-manifest unknown}" >&2; exit 1; fi ;;
      *) exit 1 ;;
    esac
    ;;
  copy)
    [[ "$2 $3" == "--all --preserve-digests" && "$4" == "oci-archive:$ARCHIVE" ]]
    echo "${5##*:}" >> writes
    if [[ -n "${CORRUPT:-}" ]]; then echo corrupt > "${5##*:}"
    else cp manifest "${5##*:}"; fi
    ;;
  *) exit 1 ;;
esac
MOCK
chmod +x "$tmp/gh" "$tmp/skopeo"

check_plan() {
  : > "$GITHUB_OUTPUT"
  local result=skip
  if ! bash "$tmp/verify" > "$tmp/log" 2>&1; then result=fail
  elif grep -qx 'publish=true' "$GITHUB_OUTPUT"; then result=publish; fi
  if [[ "$result" != "$1" ]]; then
    cat "$tmp/log"
    echo "Expected $1, got $result" >&2
    exit 1
  fi
}

check_plan publish
CURRENT=1.2.4 check_plan skip
CURRENT=invalid check_plan fail
RELEASE_TAG=invalid check_plan fail
EXPECTED_SHA=bad check_plan fail
DIGEST="sha256:$EXPECTED_SHA" check_plan fail
REVISION=other check_plan fail
ARCH=amd64 check_plan fail
ERROR="429 Too Many Requests" check_plan fail
ERROR="unauthorized" check_plan fail
echo different > "$tmp/latest"
PREVIOUS_LATEST=missing check_plan fail
echo different > "$tmp/$RELEASE_TAG"
check_plan fail

# A failed version verification must stop promotion. A retry of the same
# artifact should only update latest once the version digest matches.
export VERSION_DIGEST=missing LATEST_DIGEST=missing
if CORRUPT=1 bash "$tmp/publish" > "$tmp/log" 2>&1; then exit 1; fi
[[ $(cat "$tmp/writes") == "$RELEASE_TAG" ]]
cp "$tmp/manifest" "$tmp/$RELEASE_TAG"
check_plan publish
: > "$tmp/writes"
VERSION_DIGEST="$DIGEST" bash "$tmp/publish"
[[ $(cat "$tmp/writes") == latest ]]
check_plan skip
: > "$tmp/writes"
bash "$tmp/publish"
[[ $(cat "$tmp/writes") == "$RELEASE_TAG"$'\n'latest ]]
echo "Docker release checks passed"
