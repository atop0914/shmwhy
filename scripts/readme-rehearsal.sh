#!/bin/bash
# README rehearsal: run the shmwhy commands README.md shows a user, against a
# freshly built binary from this tree, and assert the exit status plus the
# sentences that make the answer the answer. No network access is needed.
#
# Commands that read the live kernel (no arguments, -want, -probe, -each
# batch form) are asserted as "the exit status agrees with the body": a
# non-root CI runner may legitimately report unknown with exit 3 where this
# container reports a known answer, so the rehearsal derives the expected
# exit code from the document it just read instead of hardcoding a container
# value. Fixture cases (-sys /nonexistent, missing -devshm directory) and
# usage errors are exact.
#
# The script also runs a built-in self-test: deliberately wrong expectations
# must be reported as failures. An assertion helper mutated to always pass
# therefore turns the rehearsal red instead of silently passing everything.
#
# Requires: bash, coreutils, grep, python3 (JSON is parsed, not grepped), go.

set -u

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT" || exit 1

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

BIN=$TMP/shmwhy
OUTFILE=$TMP/out
ERRFILE=$TMP/err
PYOUT=$TMP/py.out
RC=0
CMD="shmwhy"
PASS=0
FAILED=0

fail() {
	FAILED=$((FAILED + 1))
	printf 'FAIL: %s\n' "$1" >&2
	printf '  command: %s\n' "$CMD" >&2
	printf '  expected: %s\n' "$2" >&2
	printf '  actual exit: %s\n' "$RC" >&2
	printf '  actual stdout:\n' >&2
	sed 's/^/    | /' "$OUTFILE" >&2
	printf '  actual stderr:\n' >&2
	sed 's/^/    | /' "$ERRFILE" >&2
}

ok() { PASS=$((PASS + 1)); }

run_bin() {
	CMD="shmwhy $*"
	"$BIN" "$@" >"$OUTFILE" 2>"$ERRFILE"
	RC=$?
}

expect_rc() {
	if [ "$RC" -eq "$1" ]; then
		ok
	else
		fail "exit status" "exit $1"
	fi
}

expect_stdout_empty() {
	if [ ! -s "$OUTFILE" ]; then
		ok
	else
		fail "stdout is empty" "0 bytes on stdout"
	fi
}

expect_stdout_nonempty() {
	if [ -s "$OUTFILE" ]; then
		ok
	else
		fail "stdout is not empty" "a report on stdout"
	fi
}

expect_stderr_nonempty() {
	if [ -s "$ERRFILE" ]; then
		ok
	else
		fail "stderr is not empty" "a diagnostic on stderr"
	fi
}

expect_has() {
	if grep -qF -- "$1" "$OUTFILE"; then
		ok
	else
		fail "stdout contains text" "$1"
	fi
}

expect_re() {
	if grep -qE -- "$1" "$OUTFILE"; then
		ok
	else
		fail "stdout matches regex" "$1"
	fi
}

expect_not() {
	if grep -qF -- "$1" "$OUTFILE"; then
		fail "stdout does not contain text" "$1"
	else
		ok
	fi
}

expect_line_count() {
	local n
	n=$(wc -l <"$OUTFILE" | tr -d ' ')
	if [ "$n" -eq "$1" ]; then
		ok
	else
		fail "stdout line count" "$1 lines"
	fi
}

# text_report_exit: a plain report has no verdict section; it is exit 3
# exactly when an incomplete section is printed, otherwise exit 0.
text_report_exit() {
	local want=0
	if grep -qE '^incomplete$' "$OUTFILE"; then
		want=3
	fi
	expect_rc "$want"
}

# want_exit: with -want the exit code follows 3 > 1 > 0: incomplete or any
# unknown verdict is 3; otherwise any blocked verdict is 1; otherwise 0.
want_exit() {
	local want=0
	if grep -qE '^incomplete$' "$OUTFILE" || grep -qE '^  (sysv|posix): unknown' "$OUTFILE"; then
		want=3
	elif grep -qE '^  (sysv|posix): blocked' "$OUTFILE"; then
		want=1
	elif grep -qE '^  (sysv|posix): fits' "$OUTFILE"; then
		want=0
	else
		fail "verdict lines are present" "sysv: and posix: verdict lines"
		return
	fi
	expect_rc "$want"
}

# self_test: the assertion helpers must report failures for wrong
# expectations and accept right ones. Run before anything else; exits 1 if
# an expectation cannot fail, because then no case below proves anything.
self_test() {
	local save_out=$OUTFILE save_err=$ERRFILE save_rc=$RC save_cmd=$CMD
	local keep_pass=$PASS keep_failed=$FAILED rejected=0
	OUTFILE=$TMP/self.out
	ERRFILE=$TMP/self.err
	printf 'alpha beta\n' >"$OUTFILE"
	: >"$ERRFILE"
	RC=0
	CMD="self-test"
	FAILED=0
	expect_rc 1 >/dev/null 2>&1
	expect_has "gamma" >/dev/null 2>&1
	expect_not "alpha" >/dev/null 2>&1
	expect_line_count 3 >/dev/null 2>&1
	expect_stdout_empty >/dev/null 2>&1
	expect_re '^gamma' >/dev/null 2>&1
	rejected=$FAILED
	FAILED=0
	expect_rc 0 >/dev/null 2>&1
	expect_has "alpha" >/dev/null 2>&1
	expect_not "gamma" >/dev/null 2>&1
	expect_line_count 1 >/dev/null 2>&1
	expect_re '^alpha' >/dev/null 2>&1
	if [ "$rejected" -ne 6 ] || [ "$FAILED" -ne 0 ]; then
		printf 'FAIL: self-test: %d of 6 wrong expectations rejected, %d valid expectations rejected\n' \
			"$rejected" "$FAILED" >&2
		exit 1
	fi
	OUTFILE=$save_out
	ERRFILE=$save_err
	RC=$save_rc
	CMD=$save_cmd
	PASS=$keep_pass
	FAILED=$keep_failed
	printf 'readme-rehearsal self-test: ok (6 wrong expectations rejected, valid ones accepted)\n'
}

run_case_no_args() {
	CMD="shmwhy"
	run_bin
	expect_stdout_nonempty
	expect_has "sysv shared memory ("
	expect_has "limits"
	expect_has "environment ("
	expect_has "ledger"
	expect_has "maps"
	expect_has "sem ("
	expect_has "msg ("
	expect_has "posix shared memory ("
	expect_has "files (inode ledger"
	expect_not "shmwhy:"
	text_report_exit
}

run_case_want_exact() {
	CMD="shmwhy -want 67108864"
	run_bin -want 67108864
	expect_has "want 67108864 bytes ("
	expect_re '^  sysv: '
	expect_re '^  posix: '
	want_exit
}

run_case_want_one_more() {
	CMD="shmwhy -want 67108865"
	run_bin -want 67108865
	expect_has "want 67108865 bytes ("
	expect_re '^  sysv: '
	expect_re '^  posix: '
	want_exit
}

run_case_probe_small() {
	CMD="shmwhy -want 4096 -probe"
	run_bin -want 4096 -probe
	expect_has "want 4096 bytes ("
	expect_re '^  sysv: '
	expect_re '^  posix: '
	expect_re '^  sysv probe: (granted|refused|no-evidence): '
	expect_re '^  posix probe: (granted|refused|no-evidence): '
	want_exit
}

run_case_probe_max() {
	CMD="shmwhy -want 18446744073709551615 -probe"
	run_bin -want 18446744073709551615 -probe
	expect_has "want 18446744073709551615 bytes ("
	expect_re '^  sysv: '
	expect_re '^  posix: '
	expect_re '^  sysv probe: (granted|refused|no-evidence): '
	expect_re '^  posix probe: (granted|refused|no-evidence): '
	want_exit
}

run_case_json() {
	CMD="shmwhy -json"
	run_bin -json
	if python3 - "$OUTFILE" >"$PYOUT" 2>&1 <<'PY'
import json
import sys

raw = open(sys.argv[1], encoding="utf-8").read()
assert raw.endswith("}\n"), "document must end with one newline"
doc = json.loads(raw)
keys = ["schema_version", "limits", "environment", "ledger", "maps",
        "sem", "msg", "posix", "files", "want", "incomplete"]
assert list(doc) == keys, f"top-level key order {list(doc)}"
assert doc["schema_version"] == 1, doc["schema_version"]
assert doc["want"] is None, "want without -want must be null"
assert isinstance(doc["incomplete"], list), "incomplete must always be an array"
print(3 if doc["incomplete"] else 0)
PY
	then
		want=$(tail -1 "$PYOUT")
		if [ "$RC" -eq "$want" ]; then ok; else fail "exit status consistent with JSON body" "exit $want"; fi
	else
		fail "JSON document shape" "$(cat "$PYOUT")"
	fi
}

run_case_json_missing_sys() {
	CMD="shmwhy -json -sys /nonexistent"
	run_bin -json -sys /nonexistent
	if python3 - "$OUTFILE" >"$PYOUT" 2>&1 <<'PY'
import json
import sys

doc = json.loads(open(sys.argv[1], encoding="utf-8").read())
lim = doc["limits"]
for name in ("shmmax_bytes", "shmall_pages", "shmall_bytes", "shmmni_segments"):
    w = lim[name]
    assert isinstance(w, dict) and set(w) == {"value", "reason"}, f"{name}: {w}"
    assert w["value"] is None, f"{name} value = {w['value']!r}, want null"
    assert "open /nonexistent/kernel/" in w["reason"], f"{name} reason = {w['reason']!r}"
assert lim["page_size_bytes"]["value"] > 0 and lim["page_size_bytes"]["reason"] == "", lim["page_size_bytes"]
assert doc["want"] is None, "want must be null"
assert doc["incomplete"], "unreadable limits must be listed in incomplete"
PY
	then
		expect_rc 3
	else
		fail "unreadable sysctl JSON document" "$(cat "$PYOUT")"
	fi
}

run_case_ndjson_alone() {
	CMD="shmwhy -ndjson"
	run_bin -ndjson
	if python3 - "$OUTFILE" >"$PYOUT" 2>&1 <<'PY'
import json
import sys

raw = open(sys.argv[1], encoding="utf-8").read()
assert raw.endswith("\n"), "NDJSON must end with one newline"
lines = raw.splitlines()
assert len(lines) == 1, f"lines = {len(lines)}, want 1"
line = lines[0]
assert line.startswith("{") and line.endswith("}"), "line is not one compact JSON object"
doc = json.loads(line)
keys = ["schema_version", "limits", "environment", "ledger", "maps",
        "sem", "msg", "posix", "files", "want", "incomplete"]
assert list(doc) == keys, f"top-level key order {list(doc)}"
assert doc["schema_version"] == 1, doc["schema_version"]
assert doc["want"] is None, "want must be null without -want"
print(3 if doc["incomplete"] else 0)
PY
	then
		want=$(tail -1 "$PYOUT")
		if [ "$RC" -eq "$want" ]; then ok; else fail "exit status consistent with NDJSON body" "exit $want"; fi
	else
		fail "NDJSON single-line Document" "$(cat "$PYOUT")"
	fi
}

run_case_ndjson_wants() {
	CMD="shmwhy -ndjson -want 4096 -want 18446744073709551615"
	run_bin -ndjson -want 4096 -want 18446744073709551615
	if python3 - "$OUTFILE" >"$PYOUT" 2>&1 <<'PY'
import json
import sys

DOC_KEYS = ["schema_version", "limits", "environment", "ledger", "maps",
            "sem", "msg", "posix", "files", "want", "incomplete"]
raw = open(sys.argv[1], encoding="utf-8").read()
assert raw.endswith("\n"), "NDJSON must end with one newline"
lines = raw.splitlines()
assert len(lines) == 2, f"lines = {len(lines)}, want 2"
docs = []
for i, line in enumerate(lines):
    assert line.startswith("{") and line.endswith("}"), f"line {i} is not one compact JSON object"
    assert '"schema_version":1,' in line, f"line {i} is not compact"
    doc = json.loads(line)
    assert list(doc) == DOC_KEYS, f"line {i} key order {list(doc)}"
    assert doc["schema_version"] == 1, f"line {i} schema_version {doc['schema_version']!r}"
    assert doc["want"] is not None, f"line {i} want is null"
    docs.append(doc)
wants = [d["want"]["bytes"] for d in docs]
assert wants == [4096, 18446744073709551615], f"want bytes {wants}"


def severity(doc):
    if doc["incomplete"]:
        return 3
    states = [doc["want"]["sysv"]["state"], doc["want"]["posix"]["state"]]
    for state in states:
        assert state in ("fits", "blocked", "unknown"), f"state {state!r}"
    if "unknown" in states:
        return 3
    if "blocked" in states:
        return 1
    return 0


print(max(severity(d) for d in docs))
PY
	then
		want=$(tail -1 "$PYOUT")
		if [ "$RC" -eq "$want" ]; then ok; else fail "exit status is the most severe line" "exit $want"; fi
	else
		fail "NDJSON two-target Document lines" "$(cat "$PYOUT")"
	fi
}

run_case_ndjson_uids() {
	CMD="shmwhy -ndjson -uid 0 -uid 4294967294"
	run_bin -ndjson -uid 0 -uid 4294967294
	if python3 - "$OUTFILE" >"$PYOUT" 2>&1 <<'PY'
import json
import sys

UIDVIEW_KEYS = ["schema_version", "scope", "status", "segments", "files", "incomplete"]
FORBIDDEN = {"want", "probe", "fits", "blocked", "reasons", "evidence"}


def walk_keys(node):
    if isinstance(node, dict):
        for k, v in node.items():
            yield k
            yield from walk_keys(v)
    elif isinstance(node, list):
        for v in node:
            yield from walk_keys(v)


raw = open(sys.argv[1], encoding="utf-8").read()
assert raw.endswith("\n"), "NDJSON must end with one newline"
lines = raw.splitlines()
assert len(lines) == 2, f"lines = {len(lines)}, want 2"
views = []
for i, line in enumerate(lines):
    assert line.startswith("{") and line.endswith("}"), f"line {i} is not one compact JSON object"
    doc = json.loads(line)
    assert list(doc) == UIDVIEW_KEYS, f"line {i} key order {list(doc)}"
    assert doc["schema_version"] == 1, f"line {i} schema_version {doc['schema_version']!r}"
    assert doc["scope"]["kind"] == "uid", f"line {i} scope kind {doc['scope']['kind']!r}"
    assert doc["scope"]["devshm"] == "/dev/shm", f"line {i} devshm {doc['scope']['devshm']!r}"
    assert doc["status"] in (0, 3), f"line {i} status {doc['status']!r}, want 0 or 3"
    bad = set(walk_keys(doc)) & FORBIDDEN
    assert not bad, f"line {i} contains verdict keys {sorted(bad)}"
    views.append(doc)
uids = [v["scope"]["uid"] for v in views]
assert uids == [0, 4294967294], f"uids {uids}"
print(max(v["status"] for v in views))
PY
	then
		want=$(tail -1 "$PYOUT")
		if [ "$RC" -eq "$want" ]; then ok; else fail "exit status is the most severe UIDView status" "exit $want"; fi
	else
		fail "NDJSON UIDView lines" "$(cat "$PYOUT")"
	fi
}

run_case_ndjson_devshm_fixture() {
	mkdir -p "$TMP/empty-devshm"
	CMD="shmwhy -ndjson -devshm $TMP/absent -devshm $TMP/empty-devshm"
	run_bin -ndjson -devshm "$TMP/absent" -devshm "$TMP/empty-devshm"
	if python3 - "$OUTFILE" "$TMP/absent" "$TMP/empty-devshm" >"$PYOUT" 2>&1 <<'PY'
import json
import sys

DOC_KEYS = ["schema_version", "limits", "environment", "ledger", "maps",
            "sem", "msg", "posix", "files", "want", "incomplete"]
absent, empty = sys.argv[2], sys.argv[3]
raw = open(sys.argv[1], encoding="utf-8").read()
assert raw.endswith("\n"), "NDJSON must end with one newline"
lines = raw.splitlines()
assert len(lines) == 2, f"lines = {len(lines)}, want 2"
docs = [json.loads(line) for line in lines]
for doc in docs:
    assert list(doc) == DOC_KEYS, f"key order {list(doc)}"
    assert doc["schema_version"] == 1
    assert doc["want"] is None, "want must be null"
targets = [doc["posix"]["devshm"] for doc in docs]
assert targets == [absent, empty], f"devshm targets {targets}"
assert [doc["files"]["devshm"] for doc in docs] == [absent, empty], "files.devshm target mismatch"
assert docs[0]["incomplete"], "a missing devshm directory must be reported in incomplete"
print(max(3 if d["incomplete"] else 0 for d in docs))
PY
	then
		want=$(tail -1 "$PYOUT")
		if [ "$RC" -eq "$want" ]; then ok; else fail "exit status is the most severe line" "exit $want"; fi
	else
		fail "NDJSON missing/devshm-fixture Document lines" "$(cat "$PYOUT")"
	fi
}

run_case_usage_error() {
	run_bin "$@"
	expect_rc 2
	expect_stdout_empty
	expect_stderr_nonempty
}

self_test

if ! go build -buildvcs=false -o "$BIN" ./cmd/shmwhy; then
	printf 'readme-rehearsal: cannot build ./cmd/shmwhy\n' >&2
	exit 1
fi

run_case_no_args
run_case_want_exact
run_case_want_one_more
run_case_probe_small
run_case_probe_max
run_case_json
run_case_json_missing_sys
run_case_ndjson_alone
run_case_ndjson_wants
run_case_ndjson_uids
run_case_ndjson_devshm_fixture

# Every usage error README documents: exit 2, stdout empty, a diagnostic on
# stderr, decided before a single line is written.
run_case_usage_error -probe
run_case_usage_error -json -ndjson
run_case_usage_error -uid 0
run_case_usage_error -want 0
run_case_usage_error -want 12x
run_case_usage_error -ndjson -uid 0 -want 1
run_case_usage_error -ndjson -probe -want 4096 -want 8192
run_case_usage_error extra

TOTAL=$((PASS + FAILED))
printf 'readme-rehearsal: %d/%d passed\n' "$PASS" "$TOTAL"
if [ "$FAILED" -ne 0 ]; then
	exit 1
fi
