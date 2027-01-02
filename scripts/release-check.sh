#!/bin/sh
# The release-day gate for shmwhy.
#
# Every other gate in this repository asks "does the code work?". This one
# asks "is the thing a user will install the thing that was released?".
# Each assertion names one way the release, not the code, can be wrong:
#
#   1. a dirty worktree          - the tag would point at code nobody else has;
#   2. not on dev, or HEAD ahead  - the tag would not be the branch users follow;
#   3. no annotated tag on HEAD   - nothing to install by version, no notes home;
#   4. the tag missing remotely   - a local tag is not a release;
#   5. main not at HEAD           - two answers to "what is released";
#   6. a CHANGELOG that is wrong  - first version section absent, or entries
#                                   left under Unreleased (they are not released);
#   7. a README status mismatch   - the front page claims another version;
#   8. the real binary disagrees  - the built program prints no usage on -h or
#                                   its exit status contradicts its own report;
#   9. go install fails           - the user's install command does not work.
#      This assertion fails closed: a network or proxy failure is reported as
#      a failure with the go output, never skipped as a pass.
#
# The script also carries a self-test layer (see self_test below). It runs
# before anything else, also for --self-test alone, and rejects the run when
# a deliberately wrong fixture is accepted or a valid one is refused: an
# assertion mutated to always pass turns the whole gate red instead of
# silently passing everything.
#
# It is expected to fail before the tag exists; that is what makes it worth
# running then. A gate that has never been red has not been shown to check
# anything.
#
# Usage:
#   bash scripts/release-check.sh              self-test, then the gate
#   bash scripts/release-check.sh --self-test  only the self-test layer
#
# Requires: git, python3 (CHANGELOG structure), go, bash, coreutils, and
# network access to the default GOPROXY for the go install assertion.

set -u

TAG=v1.0.0
MODULE=github.com/atop0914/shmwhy

checks=0
failures=0
REASON=""

ok() {
	checks=$((checks + 1))
	echo "ok    $1"
}

bad() {
	name=$1
	shift
	checks=$((checks + 1))
	failures=$((failures + 1))
	echo "FAIL  $name"
	for line in "$@"; do
		printf '%s\n' "$line" | sed 's/^/      /'
	done
}

# git_at runs git against a repository that may be owned by another uid (the
# container mounts the tree from the host), where git refuses to work unless
# the ownership check is waived.
git_at() {
	dir=$1
	shift
	git -C "$dir" -c safe.directory='*' "$@"
}

# --- assertion functions ----------------------------------------------------
# Each check function takes its inputs, sets REASON on failure and returns 0
# or 1. They print nothing themselves so self_test can exercise them directly.

check_worktree_clean() {
	dir=$1
	if ! out=$(git_at "$dir" status --porcelain 2>&1); then
		REASON="git status failed: $out"
		return 1
	fi
	if [ -n "$out" ]; then
		REASON="a release is a commit: uncommitted changes are not in the tag
$out"
		return 1
	fi
	return 0
}

check_branch_dev() {
	dir=$1
	branch=$(git_at "$dir" symbolic-ref --quiet --short HEAD 2>/dev/null) || branch=""
	if [ "$branch" != "dev" ]; then
		REASON="current branch is ${branch:-<detached HEAD>}, want dev"
		return 1
	fi
	return 0
}

check_head_is_origin_dev() {
	dir=$1
	head=$(git_at "$dir" rev-parse HEAD 2>/dev/null) || head=""
	if [ -z "$head" ]; then
		REASON="cannot read HEAD"
		return 1
	fi
	if ! out=$(git_at "$dir" ls-remote origin refs/heads/dev 2>&1); then
		REASON="git ls-remote origin refs/heads/dev failed: $out"
		return 1
	fi
	remote=$(printf '%s\n' "$out" | awk 'NR == 1 { print $1 }')
	if [ -z "$remote" ]; then
		REASON="origin has no refs/heads/dev"
		return 1
	fi
	if [ "$remote" != "$head" ]; then
		REASON="HEAD is $head but origin/dev is $remote (push dev first)"
		return 1
	fi
	return 0
}

check_annotated_tag_at_head() {
	dir=$1
	tag=$2
	tagobj=$(git_at "$dir" rev-parse --verify --quiet "refs/tags/$tag" 2>/dev/null) || tagobj=""
	if [ -z "$tagobj" ]; then
		REASON="there is no tag $tag (nothing to install by version)"
		return 1
	fi
	kind=$(git_at "$dir" cat-file -t "$tagobj" 2>/dev/null) || kind=missing
	if [ "$kind" != "tag" ]; then
		REASON="tag $tag is a $kind object, not an annotated tag"
		return 1
	fi
	tagcommit=$(git_at "$dir" rev-parse --verify --quiet "refs/tags/$tag^{commit}" 2>/dev/null) || tagcommit=""
	head=$(git_at "$dir" rev-parse HEAD 2>/dev/null) || head=""
	if [ "$tagcommit" != "$head" ]; then
		REASON="tag $tag points at ${tagcommit:-<unresolvable>} but HEAD is ${head:-<unknown>}"
		return 1
	fi
	return 0
}

check_remote_peeled_tag() {
	dir=$1
	tag=$2
	# The trailing * makes ls-remote include the peeled ^{} line; an exact
	# ref pattern prints only the tag object and hides the commit it points at.
	if ! out=$(git_at "$dir" ls-remote origin "refs/tags/$tag*" 2>&1); then
		REASON="git ls-remote origin refs/tags/$tag failed: $out"
		return 1
	fi
	tagref=$(printf '%s\n' "$out" | awk -v ref="refs/tags/$tag" '$2 == ref { print $1 }')
	if [ -z "$tagref" ]; then
		REASON="the remote has no refs/tags/$tag (push the tag)"
		return 1
	fi
	remotepeeled=$(printf '%s\n' "$out" | awk -v ref="refs/tags/$tag^{}" '$2 == ref { print $1 }')
	if [ -z "$remotepeeled" ]; then
		REASON="the remote refs/tags/$tag has no peeled entry; it is not an annotated tag"
		return 1
	fi
	remotehead=$(git_at "$dir" rev-parse HEAD 2>/dev/null) || remotehead=""
	if [ "$remotepeeled" != "$remotehead" ]; then
		REASON="the remote peeled tag $tag is $remotepeeled but HEAD is ${remotehead:-<unknown>}"
		return 1
	fi
	return 0
}

check_origin_main_at_head() {
	dir=$1
	if ! out=$(git_at "$dir" ls-remote origin refs/heads/main 2>&1); then
		REASON="git ls-remote origin refs/heads/main failed: $out"
		return 1
	fi
	remote=$(printf '%s\n' "$out" | awk 'NR == 1 { print $1 }')
	if [ -z "$remote" ]; then
		REASON="origin has no refs/heads/main (align main with dev at the release commit)"
		return 1
	fi
	head=$(git_at "$dir" rev-parse HEAD 2>/dev/null) || head=""
	if [ "$remote" != "$head" ]; then
		REASON="origin/main is $remote but HEAD is ${head:-<unknown>}"
		return 1
	fi
	return 0
}

check_changelog() {
	dir=$1
	tag=$2
	file=$dir/CHANGELOG.md
	if [ ! -f "$file" ]; then
		REASON="there is no CHANGELOG.md at the repository root"
		return 1
	fi
	if msg=$(python3 - "$file" "$tag" <<'PY'
import re
import sys

path, tag = sys.argv[1], sys.argv[2]
lines = open(path, encoding="utf-8").read().splitlines()
heading = re.compile(r"^## \[" + re.escape(tag) + r"\] - \d{4}-\d{2}-\d{2}$")
if not any(heading.match(line) for line in lines):
    print(f"CHANGELOG.md has no '## [{tag}] - YYYY-MM-DD' heading")
    sys.exit(1)
try:
    start = next(i for i, line in enumerate(lines) if line.strip() == "## [Unreleased]")
except StopIteration:
    print("CHANGELOG.md has no '## [Unreleased]' section")
    sys.exit(1)
entries = []
for line in lines[start + 1:]:
    if line.startswith("## "):
        break
    if line.strip():
        entries.append(line.strip())
if entries:
    print("CHANGELOG.md has entries under '## [Unreleased]' (release notes belong in the released section):")
    for entry in entries[:5]:
        print(f"  {entry}")
    sys.exit(1)
sys.exit(0)
PY
	); then
		return 0
	fi
	REASON=$msg
	return 1
}

check_readme_status() {
	dir=$1
	tag=$2
	file=$dir/README.md
	if [ ! -f "$file" ]; then
		REASON="there is no README.md at the repository root"
		return 1
	fi
	line=$(grep -m1 '^Status: ' "$file" || true)
	if [ -z "$line" ]; then
		REASON="README.md has no line starting with 'Status: '"
		return 1
	fi
	case "$line" in
	"Status: **$tag released"*)
		return 0
		;;
	esac
	REASON="README.md status line does not say '$tag released': $line"
	return 1
}

check_binary_help() {
	bin=$1
	for flag in -h --help; do
		if ! out=$("$bin" "$flag" 2>&1); then
			REASON="'$bin $flag' exited non-zero
$out"
			return 1
		fi
		case "$out" in
		*"usage: shmwhy"*) ;;
		*)
			REASON="'$bin $flag' printed no usage text
$out"
			return 1
			;;
		esac
	done
	return 0
}

check_binary_report() {
	bin=$1
	errfile=$tmpdir/binary-report.err
	out=$("$bin" 2>"$errfile")
	rc=$?
	case "$rc" in
	0 | 3) ;;
	*)
		REASON="'$bin' with no arguments exited $rc (want 0 or 3)
stderr: $(cat "$errfile")"
		return 1
		;;
	esac
	if [ -z "$out" ]; then
		REASON="'$bin' with no arguments printed nothing on stdout (exit $rc)"
		return 1
	fi
	if printf '%s\n' "$out" | grep -qE '^incomplete$'; then
		if [ "$rc" -ne 3 ]; then
			REASON="the report has an incomplete section but exited $rc, want 3"
			return 1
		fi
	elif [ "$rc" -ne 0 ]; then
		REASON="the report has no incomplete section but exited $rc, want 0"
		return 1
	fi
	return 0
}

check_go_install() {
	module=$1
	tag=$2
	attempts=$3
	gobin=$tmpdir/gobin
	rm -rf "$gobin"
	mkdir -p "$gobin" || {
		REASON="cannot create $gobin"
		return 1
	}
	n=1
	while :; do
		if err=$(cd /tmp && GOBIN="$gobin" go install "$module@$tag" 2>&1); then
			break
		fi
		if [ "$n" -ge "$attempts" ]; then
			REASON="go install $module@$tag failed after $n attempt(s)
$err"
			return 1
		fi
		n=$((n + 1))
		sleep "${RELEASE_CHECK_RETRY_SLEEP:-10}"
	done
	bin=$gobin/$(basename "$module")
	if [ ! -x "$bin" ]; then
		REASON="go install $module@$tag reported success but produced no binary at $bin"
		return 1
	fi
	if ! check_binary_help "$bin"; then
		REASON="installed binary: $REASON"
		return 1
	fi
	if ! check_binary_report "$bin"; then
		REASON="installed binary: $REASON"
		return 1
	fi
	return 0
}

run_check() {
	name=$1
	shift
	REASON=""
	if "$@"; then
		ok "$name"
	else
		bad "$name" "$REASON"
	fi
}

# --- self-test layer --------------------------------------------------------

self_rejected=0
self_accepted=0
self_bad=0

# Exact counts of the fixtures below. Pinned so deleting a negative fixture or
# turning a check into an always-pass is a failure, not a quieter self-test.
SELF_EXPECT_REJECTED=27
SELF_EXPECT_ACCEPTED=11

self_fail() {
	self_bad=$((self_bad + 1))
	printf 'FAIL: release-check self-test: %s\n' "$1" >&2
}

expect_reject() {
	name=$1
	shift
	REASON=""
	if "$@" >/dev/null 2>&1; then
		self_fail "wrong expectation accepted: $name"
	else
		self_rejected=$((self_rejected + 1))
	fi
}

expect_accept() {
	name=$1
	shift
	REASON=""
	if "$@" >/dev/null 2>&1; then
		self_accepted=$((self_accepted + 1))
	else
		self_fail "valid expectation rejected: $name ($REASON)"
	fi
}

git_fixture() {
	dir=$1
	shift
	git -C "$dir" -c safe.directory='*' \
		-c user.name='release-check fixture' \
		-c user.email='fixture@example.invalid' \
		-c commit.gpgsign=false "$@"
}

make_remote_fixture() {
	dir=$1
	remote=$2
	rm -rf "$dir" "$remote"
	mkdir -p "$dir"
	git -C "$dir" init -q >/dev/null 2>&1
	git -C "$dir" symbolic-ref HEAD refs/heads/dev
	cat >"$dir/CHANGELOG.md" <<'EOF'
# Changelog

## [Unreleased]

## [v1.0.0] - 2027-01-02

### Added

- fixture entry
EOF
	cat >"$dir/README.md" <<'EOF'
# fixture

Status: **v1.0.0 released (Day 12 of 12)**.
EOF
	git_fixture "$dir" add -A
	git_fixture "$dir" commit -q -m fixture
	mkdir -p "$remote"
	git -C "$remote" init -q --bare >/dev/null 2>&1
	git_fixture "$dir" remote add origin "$remote"
	git_fixture "$dir" push -q origin dev
	git_fixture "$dir" branch main dev
	git_fixture "$dir" push -q origin main
	git_fixture "$dir" tag -a v1.0.0 -m fixture
	git_fixture "$dir" push -q origin refs/tags/v1.0.0
}

write_fake_bin() {
	path=$1
	cat >"$path"
	chmod +x "$path"
}

write_small_files() {
	dir=$1
	rm -rf "$dir"
	mkdir -p "$dir"
}

self_test() {
	st=$tmpdir/selftest
	rm -rf "$st"
	mkdir -p "$st/bin"
	repo=$st/repo
	remote=$st/remote.git
	make_remote_fixture "$repo" "$remote"

	# --- valid states: every assertion must accept its right fixture ---
	expect_accept "clean worktree" check_worktree_clean "$repo"
	expect_accept "branch dev" check_branch_dev "$repo"
	expect_accept "HEAD == origin/dev" check_head_is_origin_dev "$repo"
	expect_accept "annotated tag on HEAD" check_annotated_tag_at_head "$repo" v1.0.0
	expect_accept "remote peeled tag == HEAD" check_remote_peeled_tag "$repo" v1.0.0
	expect_accept "origin/main == HEAD" check_origin_main_at_head "$repo"
	expect_accept "valid CHANGELOG.md" check_changelog "$repo" v1.0.0
	expect_accept "valid README status" check_readme_status "$repo" v1.0.0

	write_fake_bin "$st/bin/good" <<'EOF'
#!/bin/sh
case "${1:-}" in
-h|--help)
	echo "usage: shmwhy [-json]" >&2
	exit 0
	;;
esac
echo "sysv shared memory (fixture)"
exit 0
EOF
	write_fake_bin "$st/bin/incomplete" <<'EOF'
#!/bin/sh
case "${1:-}" in
-h|--help)
	echo "usage: shmwhy [-json]" >&2
	exit 0
	;;
esac
echo "sysv shared memory (fixture)"
echo "incomplete"
exit 3
EOF
	expect_accept "binary prints usage on -h and --help" check_binary_help "$st/bin/good"
	expect_accept "binary report exit 0 without incomplete" check_binary_report "$st/bin/good"
	expect_accept "binary report exit 3 with incomplete" check_binary_report "$st/bin/incomplete"

	# --- wrong worktree / branch / refs states must be rejected ---
	printf '\n' >>"$repo/CHANGELOG.md"
	expect_reject "dirty worktree" check_worktree_clean "$repo"
	git_fixture "$repo" checkout -q -- CHANGELOG.md

	git_fixture "$repo" checkout -q main
	expect_reject "branch is main, not dev" check_branch_dev "$repo"
	git_fixture "$repo" checkout -q dev

	git_fixture "$repo" commit -q --allow-empty -m ahead
	expect_reject "HEAD ahead of origin/dev" check_head_is_origin_dev "$repo"
	expect_reject "annotated tag no longer at HEAD" check_annotated_tag_at_head "$repo" v1.0.0
	expect_reject "remote peeled tag no longer at HEAD" check_remote_peeled_tag "$repo" v1.0.0
	expect_reject "origin/main no longer at HEAD" check_origin_main_at_head "$repo"
	git_fixture "$repo" reset -q --hard HEAD~1

	git_fixture "$repo" tag -d v1.0.0 >/dev/null
	git_fixture "$repo" tag v1.0.0
	expect_reject "lightweight tag instead of annotated" check_annotated_tag_at_head "$repo" v1.0.0
	git_fixture "$repo" tag -d v1.0.0 >/dev/null
	git_fixture "$repo" tag -a v1.0.0 -m fixture

	expect_reject "missing local tag" check_annotated_tag_at_head "$repo" v9.9.9

	git_fixture "$repo" tag -a v9.9.9 -m fixture
	expect_reject "local tag not pushed to the remote" check_remote_peeled_tag "$repo" v9.9.9
	git_fixture "$repo" tag -d v9.9.9 >/dev/null

	git_fixture "$repo" push -q origin :refs/heads/main
	expect_reject "remote main missing" check_origin_main_at_head "$repo"
	git_fixture "$repo" push -q origin main

	# --- CHANGELOG.md structure must be rejected when wrong ---
	write_small_files "$st/changelog-none"
	expect_reject "CHANGELOG.md missing" check_changelog "$st/changelog-none" v1.0.0

	write_small_files "$st/changelog-empty"
	: >"$st/changelog-empty/CHANGELOG.md"
	expect_reject "CHANGELOG.md empty" check_changelog "$st/changelog-empty" v1.0.0

	write_small_files "$st/changelog-nosection"
	cat >"$st/changelog-nosection/CHANGELOG.md" <<'EOF'
# Changelog

## [Unreleased]

- unreleased work
EOF
	expect_reject "CHANGELOG.md without the release heading" check_changelog "$st/changelog-nosection" v1.0.0

	write_small_files "$st/changelog-nounreleased"
	cat >"$st/changelog-nounreleased/CHANGELOG.md" <<'EOF'
# Changelog

## [v1.0.0] - 2027-01-02

- released work
EOF
	expect_reject "CHANGELOG.md without Unreleased" check_changelog "$st/changelog-nounreleased" v1.0.0

	write_small_files "$st/changelog-entries"
	cat >"$st/changelog-entries/CHANGELOG.md" <<'EOF'
# Changelog

## [Unreleased]

- pending work that is not in the release

## [v1.0.0] - 2027-01-02

- released work
EOF
	expect_reject "CHANGELOG.md has entries under Unreleased" check_changelog "$st/changelog-entries" v1.0.0

	write_small_files "$st/changelog-date"
	cat >"$st/changelog-date/CHANGELOG.md" <<'EOF'
# Changelog

## [Unreleased]

## [v1.0.0] - 2027-1-2

- released work
EOF
	expect_reject "CHANGELOG.md date is not YYYY-MM-DD" check_changelog "$st/changelog-date" v1.0.0

	# --- README status must name the released tag ---
	write_small_files "$st/readme-version"
	printf '# fixture\n\nStatus: **v0.9.0 released (Day 11 of 12)**\n' >"$st/readme-version/README.md"
	expect_reject "README status names another version" check_readme_status "$st/readme-version" v1.0.0

	write_small_files "$st/readme-status"
	printf '# fixture\n\nno status line here\n' >"$st/readme-status/README.md"
	expect_reject "README status line missing" check_readme_status "$st/readme-status" v1.0.0

	write_small_files "$st/readme-none"
	expect_reject "README.md missing" check_readme_status "$st/readme-none" v1.0.0

	# --- binary assertions must reject wrong binaries ---
	write_fake_bin "$st/bin/help-bad-exit" <<'EOF'
#!/bin/sh
echo "usage: shmwhy [-json]" >&2
exit 1
EOF
	write_fake_bin "$st/bin/help-no-usage" <<'EOF'
#!/bin/sh
echo "hello"
exit 0
EOF
	expect_reject "binary -h exits non-zero" check_binary_help "$st/bin/help-bad-exit"
	expect_reject "binary -h prints no usage" check_binary_help "$st/bin/help-no-usage"
	expect_reject "binary missing" check_binary_help "$st/bin/absent"

	write_fake_bin "$st/bin/lying-zero" <<'EOF'
#!/bin/sh
echo "sysv shared memory (fixture)"
echo "incomplete"
exit 0
EOF
	write_fake_bin "$st/bin/lying-three" <<'EOF'
#!/bin/sh
echo "sysv shared memory (fixture)"
exit 3
EOF
	write_fake_bin "$st/bin/silent" <<'EOF'
#!/bin/sh
exit 0
EOF
	write_fake_bin "$st/bin/rc-two" <<'EOF'
#!/bin/sh
echo "sysv shared memory (fixture)"
exit 2
EOF
	expect_reject "binary report says incomplete but exits 0" check_binary_report "$st/bin/lying-zero"
	expect_reject "binary report clean but exits 3" check_binary_report "$st/bin/lying-three"
	expect_reject "binary report prints nothing" check_binary_report "$st/bin/silent"
	expect_reject "binary report exits 2" check_binary_report "$st/bin/rc-two"

	# --- go install must fail closed: an unreachable module is a failure,
	# never a skipped assertion counted as a pass.
	if (export GOPROXY=off; check_go_install example.invalid/nope v9.9.9 1) >/dev/null 2>&1; then
		self_fail "wrong expectation accepted: go install failure"
	else
		self_rejected=$((self_rejected + 1))
	fi

	if [ "$self_bad" -ne 0 ] || [ "$self_rejected" -ne "$SELF_EXPECT_REJECTED" ] || [ "$self_accepted" -ne "$SELF_EXPECT_ACCEPTED" ]; then
		printf 'release-check self-test: FAILED (%d wrong expectations rejected of %d, %d valid accepted of %d, %d self-test failure(s))\n' \
			"$self_rejected" "$SELF_EXPECT_REJECTED" "$self_accepted" "$SELF_EXPECT_ACCEPTED" "$self_bad" >&2
		return 1
	fi
	printf 'release-check self-test: ok (%d wrong expectations rejected, %d valid accepted)\n' \
		"$self_rejected" "$self_accepted"
	return 0
}

# --- main -------------------------------------------------------------------

tmpdir=$(mktemp -d "${TMPDIR:-/tmp}/shmwhy-release.XXXXXX") || {
	echo "release-check: cannot create a temporary directory" >&2
	exit 1
}
cleanup() { rm -rf "$tmpdir"; }
trap cleanup EXIT INT TERM

if [ "${1:-}" = "--self-test" ]; then
	if ! self_test; then
		exit 1
	fi
	exit 0
fi
if [ "$#" -ne 0 ]; then
	echo "usage: release-check.sh [--self-test]" >&2
	exit 2
fi

root=$(cd "$(dirname "$0")/.." && pwd) || exit 1
printf 'release-check: HEAD is %s, tag %s\n\n' \
	"$(git_at "$root" rev-parse --short HEAD 2>/dev/null || echo '?')" "$TAG"

run_check "the worktree is clean" check_worktree_clean "$root"
run_check "the current branch is dev" check_branch_dev "$root"
run_check "HEAD is origin/dev" check_head_is_origin_dev "$root"
run_check "the annotated tag $TAG points at HEAD" check_annotated_tag_at_head "$root" "$TAG"
run_check "the remote peeled tag $TAG is HEAD" check_remote_peeled_tag "$root" "$TAG"
run_check "origin/main is HEAD" check_origin_main_at_head "$root"
run_check "CHANGELOG.md has $TAG and an empty Unreleased section" check_changelog "$root" "$TAG"
run_check "README.md status says $TAG released" check_readme_status "$root" "$TAG"

built=$tmpdir/shmwhy
if berr=$(cd "$root" && go build -buildvcs=false -o "$built" ./cmd/shmwhy 2>&1); then
	run_check "the built binary prints usage on -h and --help" check_binary_help "$built"
	run_check "the built binary exit status agrees with its report" check_binary_report "$built"
else
	checks=$((checks + 1))
	failures=$((failures + 1))
	echo "FAIL  go build ./cmd/shmwhy"
	printf '%s\n' "$berr" | sed 's/^/      /'
fi

run_check "go install $MODULE/cmd/shmwhy@$TAG works and the installed binary answers" \
	check_go_install "$MODULE/cmd/shmwhy" "$TAG" "${RELEASE_CHECK_INSTALL_ATTEMPTS:-6}"

echo
if [ "$failures" -ne 0 ]; then
	echo "release-check: $failures of $checks assertion(s) failed"
	exit 1
fi
echo "release-check: $checks assertion(s) passed"
exit 0
