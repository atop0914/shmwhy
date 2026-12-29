//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/atop0914/shmwhy/internal/limits"
	"github.com/atop0914/shmwhy/internal/posixshm"
	"github.com/atop0914/shmwhy/internal/procfs"
	"github.com/atop0914/shmwhy/internal/sysvipc"
)

// runRealJSON runs the real binary code path with -json against the live
// /proc and /dev/shm and decodes stdout as one JSON document.
func runRealJSON(t *testing.T, args ...string) (map[string]any, int, string) {
	t.Helper()
	argv := append([]string{"-json"}, args...)
	var out, errBuf bytes.Buffer
	code := run(argv, &out, &errBuf)
	if errBuf.Len() != 0 {
		t.Errorf("stderr = %q, want empty", errBuf.String())
	}
	raw := out.String()
	return decodeJSONReport(t, out.Bytes()), code, raw
}

func jint(t *testing.T, m map[string]any, key string) int {
	t.Helper()
	n, ok := m[key].(json.Number)
	if !ok {
		t.Fatalf("%s: got %T (%v), want a JSON number", key, m[key], m[key])
	}
	v, err := strconv.ParseInt(n.String(), 10, 64)
	if err != nil {
		t.Fatalf("%s = %s: %v", key, n.String(), err)
	}
	return int(v)
}

func juint(t *testing.T, m map[string]any, key string) uint64 {
	t.Helper()
	n, ok := m[key].(json.Number)
	if !ok {
		t.Fatalf("%s: got %T (%v), want a JSON number", key, m[key], m[key])
	}
	v, err := strconv.ParseUint(n.String(), 10, 64)
	if err != nil {
		t.Fatalf("%s = %s: %v", key, n.String(), err)
	}
	return v
}

// jwrapMustBeNull demands a wrapper whose value is null; jwrap already
// requires the reason to be non-empty in that case.
func jwrapMustBeNull(t *testing.T, m map[string]any, key string) {
	t.Helper()
	val, _ := jwrap(t, m, key)
	if val != nil {
		t.Errorf("%s.value = %v, want null", key, val)
	}
}

type liveShmTable map[int]uint64

// readLiveShmTable parses the live /proc/sysvipc/shm table, or reports that
// it could not be read. A snapshot is only ever used to compare, never to
// build an expectation.
func readLiveShmTable() (liveShmTable, bool) {
	data, err := os.ReadFile("/proc/sysvipc/shm")
	if err != nil {
		return nil, false
	}
	segs, err := sysvipc.ParseShmTable(data)
	if err != nil {
		return nil, false
	}
	out := make(liveShmTable, len(segs))
	for _, s := range segs {
		out[s.ShmID] = s.Size
	}
	return out, true
}

func sameLiveShm(a, b liveShmTable) bool {
	if len(a) != len(b) {
		return false
	}
	for id, size := range a {
		if other, ok := b[id]; !ok || other != size {
			return false
		}
	}
	return true
}

// looseShmRows extracts shmid -> size_bytes from the document without any
// test assertions, for the retry loop against a moving table.
func looseShmRows(m map[string]any) (liveShmTable, bool) {
	ledger, ok := m["ledger"].(map[string]any)
	if !ok {
		return nil, false
	}
	known, ok := ledger["table_known"].(bool)
	if !ok || !known {
		return nil, false
	}
	items, ok := ledger["rows"].([]any)
	if !ok {
		return nil, false
	}
	out := make(liveShmTable, len(items))
	for _, item := range items {
		row, ok := item.(map[string]any)
		if !ok {
			return nil, false
		}
		idNum, ok := row["shmid"].(json.Number)
		if !ok {
			return nil, false
		}
		id, err := strconv.Atoi(idNum.String())
		if err != nil {
			return nil, false
		}
		sizeNum, ok := row["size_bytes"].(json.Number)
		if !ok {
			return nil, false
		}
		size, err := strconv.ParseUint(sizeNum.String(), 10, 64)
		if err != nil {
			return nil, false
		}
		out[id] = size
	}
	return out, true
}

func loosePath(m map[string]any, keys ...string) (map[string]any, bool) {
	cur := m
	for _, k := range keys {
		next, ok := cur[k].(map[string]any)
		if !ok {
			return nil, false
		}
		cur = next
	}
	return cur, true
}

func wrapperNumber(m map[string]any, key string) (string, bool) {
	w, ok := m[key].(map[string]any)
	if !ok {
		return "", false
	}
	n, ok := w["value"].(json.Number)
	if !ok {
		return "", false
	}
	reason, _ := w["reason"].(string)
	return n.String(), reason == ""
}

func wrapperBool(m map[string]any, key string) (bool, bool) {
	w, ok := m[key].(map[string]any)
	if !ok {
		return false, false
	}
	b, ok := w["value"].(bool)
	reason, _ := w["reason"].(string)
	return b, ok && reason == ""
}

// capacityMatches checks the JSON capacity block against one statfs
// snapshot: block size, saturated byte products and inode counts.
func capacityMatches(m map[string]any, raw procfs.FSStat, statErr error) bool {
	capSec, ok := loosePath(m, "posix", "capacity")
	if !ok {
		return false
	}
	known, _ := capSec["known"].(bool)
	if statErr != nil {
		return !known
	}
	if !known {
		return false
	}
	if raw.Bsize == 0 || raw.Bfree > raw.Blocks || raw.Ffree > raw.Files {
		return false
	}
	bsize, ok := wrapperNumber(capSec, "block_size_bytes")
	if !ok || bsize != strconv.FormatUint(raw.Bsize, 10) {
		return false
	}
	total, totalSat := testMulSat(raw.Blocks, raw.Bsize)
	used, usedSat := testMulSat(raw.Blocks-raw.Bfree, raw.Bsize)
	avail, availSat := testMulSat(raw.Bavail, raw.Bsize)
	checks := []struct {
		field, satField string
		num             uint64
		sat             bool
	}{
		{"total_bytes", "total_saturated", total, totalSat},
		{"used_bytes", "used_saturated", used, usedSat},
		{"avail_bytes", "avail_saturated", avail, availSat},
	}
	for _, c := range checks {
		got, ok := wrapperNumber(capSec, c.field)
		if !ok || got != strconv.FormatUint(c.num, 10) {
			return false
		}
		gotSat, ok := wrapperBool(capSec, c.satField)
		if !ok || gotSat != c.sat {
			return false
		}
	}
	inodes := []struct {
		field string
		want  uint64
	}{
		{"inodes_total", raw.Files},
		{"inodes_free", raw.Ffree},
		{"inodes_used", raw.Files - raw.Ffree},
	}
	for _, c := range inodes {
		got, ok := wrapperNumber(capSec, c.field)
		if !ok || got != strconv.FormatUint(c.want, 10) {
			return false
		}
	}
	return true
}

func containsInt(v any, want int) bool {
	items, ok := v.([]any)
	if !ok {
		return false
	}
	for _, item := range items {
		n, ok := item.(json.Number)
		if !ok {
			continue
		}
		if i, err := strconv.Atoi(n.String()); err == nil && i == want {
			return true
		}
	}
	return false
}

// reportShmTable validates the ledger section structurally and returns the
// row map when the table is known.
func reportShmTable(t *testing.T, m map[string]any) (liveShmTable, bool) {
	t.Helper()
	ledger := jm(t, m, "ledger")
	known, ok := ledger["table_known"].(bool)
	if !ok {
		t.Fatalf("ledger.table_known: got %T, want bool", ledger["table_known"])
	}
	if !known {
		jnull(t, ledger, "rows")
		jnull(t, ledger, "totals")
		jnull(t, ledger, "by_uid")
		if reason, _ := ledger["table_reason"].(string); reason == "" {
			t.Errorf("ledger.table_reason = %v, want a non-empty string when the table is unknown", ledger["table_reason"])
		}
		return nil, false
	}
	rows := ja(t, ledger, "rows")
	ja(t, ledger, "by_uid")
	totals := jm(t, ledger, "totals")
	if got := jint(t, totals, "segments"); got != len(rows) {
		t.Errorf("ledger.totals.segments = %d, want %d (the number of rows)", got, len(rows))
	}
	out := make(liveShmTable, len(rows))
	var sum uint64
	for i, item := range rows {
		row, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("ledger.rows[%d]: got %T, want object", i, item)
		}
		id := jint(t, row, "shmid")
		if _, dup := out[id]; dup {
			t.Errorf("ledger.rows lists shmid %d more than once", id)
		}
		size := juint(t, row, "size_bytes")
		out[id] = size
		sum += size
		if _, ok := row["key"].(json.Number); !ok {
			t.Errorf("row %d key: got %T, want number", id, row["key"])
		}
		if _, ok := row["note"].(string); !ok {
			t.Errorf("row %d note: got %T, want string", id, row["note"])
		}
		if holders, ok := row["holders"]; !ok {
			t.Errorf("row %d has no holders key", id)
		} else if attributed, _ := row["attributed"].(bool); !attributed && holders != nil {
			t.Errorf("row %d is not attributed but holders = %v, want null", id, holders)
		}
		nattch := jint(t, row, "nattch")
		dest, ok := row["dest"].(bool)
		if !ok {
			t.Fatalf("row %d dest: got %T, want bool", id, row["dest"])
		}
		wantState := "unattached"
		if dest {
			wantState = "marked-for-deletion"
		} else if nattch > 0 {
			wantState = "attached"
		}
		if state, _ := row["state"].(string); state != wantState {
			t.Errorf("row %d state = %q, want %q (dest=%v nattch=%d)", id, state, wantState, dest, nattch)
		}
	}
	return out, true
}

// checkSections walks the always-present sections so a structurally broken
// live document fails here instead of only in fixture tests.
func checkSections(t *testing.T, m map[string]any) {
	t.Helper()
	envSec := jm(t, m, "environment")
	ipc := jm(t, envSec, "ipc_namespace")
	checkEnum(t, "environment.ipc_namespace.state", ipc, "state", "same-as-pid-one", "different", "unknown")
	if ipc["state"] == "unknown" {
		if reason, _ := ipc["reason"].(string); reason == "" {
			t.Errorf("environment.ipc_namespace.reason is empty while state is unknown")
		}
	} else if reason, _ := ipc["reason"].(string); reason != "" {
		t.Errorf("environment.ipc_namespace.reason = %q while state is known", reason)
	}
	dev := jm(t, envSec, "devshm")
	checkEnum(t, "environment.devshm.state", dev, "state", "found", "not-found", "unknown")
	if dev["state"] == "found" {
		if fstype, _ := dev["fstype"].(string); fstype == "" {
			t.Errorf("environment.devshm.fstype is empty while state is found")
		}
	} else if fstype, _ := dev["fstype"].(string); fstype != "" {
		t.Errorf("environment.devshm.fstype = %q while state is %v", fstype, dev["state"])
	}
	user := jm(t, envSec, "user_namespace")
	checkEnum(t, "environment.user_namespace.state", user, "state", "trivial", "non-trivial", "unknown")

	mapsSec := jm(t, m, "maps")
	ja(t, mapsSec, "private_holders")
	jwrap(t, mapsSec, "private_mappings")
	jwrap(t, mapsSec, "malformed_names")
	if listReason, _ := mapsSec["list_reason"].(string); listReason != "" {
		jnull(t, mapsSec, "private_holders")
		if got, _ := mapsSec["removed_key_mappings"]; got != nil {
			t.Errorf("maps.removed_key_mappings = %v while list_reason = %q, want null", got, listReason)
		}
	} else {
		ja(t, mapsSec, "removed_key_mappings")
	}

	for _, name := range []string{"sem", "msg"} {
		sec := jm(t, m, name)
		known, ok := sec["table_known"].(bool)
		if !ok {
			t.Fatalf("%s.table_known: got %T, want bool", name, sec["table_known"])
		}
		if known {
			ja(t, sec, "rows")
			ja(t, sec, "by_uid")
		} else {
			jnull(t, sec, "rows")
			jnull(t, sec, "by_uid")
			if reason, _ := sec["table_reason"].(string); reason == "" {
				t.Errorf("%s.table_reason is empty while table_known is false", name)
			}
		}
	}

	posix := jm(t, m, "posix")
	capSec := jm(t, posix, "capacity")
	if known, _ := capSec["known"].(bool); !known {
		jwrapMustBeNull(t, capSec, "total_bytes")
	}
	dir := jm(t, posix, "directory")
	if disclosure, _ := dir["disclosure"].(string); disclosure != posixshm.EntriesDisclosure {
		t.Errorf("posix.directory.disclosure = %q, want %q", disclosure, posixshm.EntriesDisclosure)
	}
	if known, _ := dir["known"].(bool); !known {
		jwrapMustBeNull(t, dir, "files")
	}

	files := jm(t, m, "files")
	ja(t, files, "files")
	ja(t, files, "by_uid")
	js(t, files, "devshm", "/dev/shm")
	jwrapNum(t, files, "page_size_bytes", strconv.Itoa(os.Getpagesize()))
	scan := jm(t, files, "scan")
	ja(t, scan, "gaps")
	for _, key := range []string{"processes_scanned", "processes_seen", "fds_examined", "devshm_fd_links", "devshm_mappings", "vanished_churn"} {
		if _, ok := scan[key].(json.Number); !ok {
			t.Errorf("files.scan.%s: got %T, want number", key, scan[key])
		}
	}
	if entries, _ := files["entries_known"].(bool); entries {
		jm(t, files, "named")
		jm(t, files, "total")
	} else {
		jnull(t, files, "named")
		jnull(t, files, "total")
		if reason, _ := files["entries_reason"].(string); reason == "" {
			t.Errorf("files.entries_reason is empty while entries_known is false")
		}
	}
	unacc := jm(t, files, "unaccounted")
	jwrap(t, unacc, "statfs_used_bytes")
	jwrap(t, unacc, "page_upper_bound_bytes")
	jwrap(t, unacc, "unaccounted_bytes")
	jwrap(t, unacc, "exceeds")
	jwrap(t, unacc, "exceeds_by_bytes")
}

func checkEnum(t *testing.T, path string, m map[string]any, key string, allowed ...string) {
	t.Helper()
	got, ok := m[key].(string)
	if !ok {
		t.Fatalf("%s.%s: got %T, want string", path, key, m[key])
	}
	for _, a := range allowed {
		if got == a {
			return
		}
	}
	t.Errorf("%s.%s = %q, want one of %v", path, key, got, allowed)
}

// TestRealJSONCompleteReportMatchesLiveKernel runs the real binary with -json
// against the live /proc and /dev/shm and derives every expected number from
// a kernel reading instead of a fixture. Volatile snapshots (the shm table
// and statfs) are taken before and after the run; the document must agree
// with one of them.
func TestRealJSONCompleteReportMatchesLiveKernel(t *testing.T) {
	var m map[string]any
	var code int
	var raw string
	for attempt := 0; attempt < 3; attempt++ {
		shmBefore, shmBeforeOK := readLiveShmTable()
		capBefore, capErrBefore := procfs.StatFS("/dev/shm")
		m, code, raw = runRealJSON(t)
		shmAfter, shmAfterOK := readLiveShmTable()
		capAfter, capErrAfter := procfs.StatFS("/dev/shm")

		rows, rowsOK := looseShmRows(m)
		shmAgrees := !rowsOK ||
			(shmBeforeOK && sameLiveShm(rows, shmBefore)) ||
			(shmAfterOK && sameLiveShm(rows, shmAfter))
		capAgrees := capacityMatches(m, capBefore, capErrBefore) || capacityMatches(m, capAfter, capErrAfter)
		if shmAgrees && capAgrees {
			break
		}
		if attempt == 2 {
			t.Fatalf("report disagrees with the live kernel: shm before=%v(%v) after=%v(%v) rows=%v(%v); capacity before=%+v(%v) after=%+v(%v)\n--- output ---\n%s",
				shmBefore, shmBeforeOK, shmAfter, shmAfterOK, rows, rowsOK,
				capBefore, capErrBefore, capAfter, capErrAfter, raw)
		}
	}

	if code != 0 && code != 3 {
		t.Fatalf("exit = %d, want 0 or 3\n%s", code, raw)
	}
	if !strings.HasPrefix(raw, "{\n  \"schema_version\": 1,\n  \"limits\": {\n") {
		t.Errorf("JSON output does not start with the fixed two-space header and limits section:\n%.160s", raw)
	}
	if !strings.HasSuffix(raw, "}\n") {
		t.Errorf("JSON output does not end with a closing brace and a newline")
	}
	if strings.Contains(raw, "\nsysv shared memory") || strings.Contains(raw, "\nincomplete\n") {
		t.Errorf("text report leaked into JSON stdout:\n%s", raw)
	}
	jn(t, m, "schema_version", "1")
	inc := ja(t, m, "incomplete")
	if (code == 3) != (len(inc) > 0) {
		t.Errorf("exit = %d, but incomplete has %d item(s) %v (exit must be 3 exactly when incomplete is non-empty)", code, len(inc), inc)
	}

	// Limits come straight from the live sysctls; anything unreadable must be
	// null with a reason, never zero.
	lim := jm(t, m, "limits")
	ps := uint64(os.Getpagesize())
	jwrapNum(t, lim, "page_size_bytes", strconv.FormatUint(ps, 10))
	readSYS := func(name string) (uint64, bool) {
		data, err := os.ReadFile("/proc/sys/kernel/" + name)
		if err != nil {
			return 0, false
		}
		v, err := limits.ParseUint(string(data))
		if err != nil {
			return 0, false
		}
		return v, true
	}
	shmmax, maxOK := readSYS("shmmax")
	shmall, allOK := readSYS("shmall")
	shmmni, mniOK := readSYS("shmmni")
	knownOrNull := func(key string, v uint64, known bool) {
		if known {
			jwrapNum(t, lim, key, strconv.FormatUint(v, 10))
			return
		}
		jwrapMustBeNull(t, lim, key)
	}
	knownOrNull("shmmax_bytes", shmmax, maxOK)
	knownOrNull("shmall_pages", shmall, allOK)
	knownOrNull("shmmni_segments", shmmni, mniOK)
	if allOK {
		total, sat := testMulSat(shmall, ps)
		jwrapNum(t, lim, "shmall_bytes", strconv.FormatUint(total, 10))
		val, _ := jwrap(t, lim, "shmall_bytes_saturated")
		got, ok := val.(bool)
		if !ok || got != sat {
			t.Errorf("limits.shmall_bytes_saturated = %v, want %v (shmall=%d pages of %d bytes)", val, sat, shmall, ps)
		}
	} else {
		jwrapMustBeNull(t, lim, "shmall_bytes")
		jwrapMustBeNull(t, lim, "shmall_bytes_saturated")
	}

	// The ledger sector must match the live table structurally and in size.
	rows, tableKnown := reportShmTable(t, m)
	if tableKnown {
		live, liveOK := readLiveShmTable()
		if liveOK && !sameLiveShm(rows, live) && !strings.Contains(raw, "unreadable") {
			// The retry loop already accepted the before/after snapshots; this
			// final read is only a diagnostic fallback when it could not agree.
			t.Logf("live table moved after the accepted snapshot: live=%v report=%v", live, rows)
		}
	}

	checkSections(t, m)
	jnull(t, m, "want")
}

// TestRealJSONWithWantAgreesWithExitCode runs -json with -want and with
// -want -probe against the live kernel and derives the exit status from the
// document alone: incomplete or unknown wins, then blocked, else fits.
func TestRealJSONWithWantAgreesWithExitCode(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		probe bool
	}{
		{"want only", []string{"-want", "4096"}, false},
		{"want with probe", []string{"-want", "4096", "-probe"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, code, raw := runRealJSON(t, tc.args...)
			if code != 0 && code != 1 && code != 3 {
				t.Fatalf("exit = %d, want 0, 1 or 3\n%s", code, raw)
			}
			wantSec := jm(t, m, "want")
			jn(t, wantSec, "bytes", "4096")
			inc := ja(t, m, "incomplete")

			severity := 0
			if len(inc) > 0 {
				severity = 3
			}
			for _, name := range []string{"sysv", "posix"} {
				verdict := jm(t, wantSec, name)
				state, ok := verdict["state"].(string)
				if !ok {
					t.Fatalf("want.%s.state: got %T, want string", name, verdict["state"])
				}
				summary, _ := verdict["summary"].(string)
				reasons := ja(t, verdict, "reasons")
				switch state {
				case "fits":
					if summary == "" {
						t.Errorf("want.%s.summary is empty while state is fits", name)
					}
					if len(reasons) != 0 {
						t.Errorf("want.%s has %d reasons while state is fits, want []", name, len(reasons))
					}
				case "blocked":
					if summary != "" {
						t.Errorf("want.%s.summary = %q while state is blocked, want empty", name, summary)
					}
					if len(reasons) == 0 {
						t.Errorf("want.%s is blocked with no reasons", name)
					}
					if severity < 1 {
						severity = 1
					}
				case "unknown":
					if summary != "" {
						t.Errorf("want.%s.summary = %q while state is unknown, want empty", name, summary)
					}
					if len(reasons) == 0 {
						t.Errorf("want.%s is unknown with no reasons", name)
					}
					severity = 3
				default:
					t.Fatalf("want.%s.state = %q, want fits, blocked or unknown", name, state)
				}
				for _, item := range reasons {
					reason, ok := item.(map[string]any)
					if !ok {
						t.Fatalf("want.%s.reasons entry: got %T, want object", name, item)
					}
					if text, _ := reason["text"].(string); text == "" {
						t.Errorf("want.%s reason has an empty text: %v", name, reason)
					}
					if codeName, _ := reason["code"].(string); codeName == "" {
						t.Errorf("want.%s reason has an empty code: %v", name, reason)
					}
					jwrap(t, reason, "shortfall")
				}
			}

			if tc.probe {
				probeSec := jm(t, wantSec, "probe")
				for _, name := range []string{"sysv", "posix"} {
					outcome := jm(t, probeSec, name)
					ev, _ := outcome["evidence"].(string)
					switch ev {
					case "granted", "refused", "no-evidence":
					default:
						t.Errorf("want.probe.%s.evidence = %q, want granted, refused or no-evidence", name, ev)
					}
					vb, _ := outcome["verdict_before"].(string)
					switch vb {
					case "fits", "blocked", "unknown":
					default:
						t.Errorf("want.probe.%s.verdict_before = %q, want fits, blocked or unknown", name, vb)
					}
					for _, key := range []string{"action", "effect"} {
						if s, _ := outcome[key].(string); s == "" {
							t.Errorf("want.probe.%s.%s is empty, want a description", name, key)
						}
					}
					if problem, _ := outcome["problem"].(string); problem != "" {
						if code != 3 {
							t.Errorf("want.probe.%s.problem = %q but exit = %d, want 3", name, problem, code)
						}
						found := false
						for _, item := range inc {
							if s, _ := item.(string); strings.Contains(s, problem) {
								found = true
							}
						}
						if !found {
							t.Errorf("want.probe.%s.problem %q is not in incomplete %v", name, problem, inc)
						}
					}
				}
			} else {
				jnull(t, wantSec, "probe")
			}

			if code != severity {
				t.Errorf("exit = %d, but the document implies %d (incomplete=%d items, verdicts sysv/posix as above)\n%s", code, severity, len(inc), raw)
			}
		})
	}
}

// TestRealJSONSegmentRowsFollowKernelLifecycle drives a real System V segment
// through attach, IPC_RMID and detach and reads the JSON document after each
// step: the row, its state words, its holders and the removed-key mapping
// must follow what the kernel actually reports, with no fixture involved.
func TestRealJSONSegmentRowsFollowKernelLifecycle(t *testing.T) {
	key := int(0x53000000 | (os.Getpid() & 0xffff))
	pid := os.Getpid()
	shmid, _, errno := syscall.Syscall(syscall.SYS_SHMGET, uintptr(key), realSegSize, 0o600|ipcCreat)
	if errno != 0 {
		t.Fatalf("shmget: %v", errno)
	}
	var addr uintptr
	attached := false
	marked := false
	t.Cleanup(func() {
		if attached {
			_, _, _ = syscall.Syscall(syscall.SYS_SHMDT, addr, 0, 0)
		}
		if !marked {
			_, _, _ = syscall.Syscall(syscall.SYS_SHMCTL, shmid, ipcRmid, 0)
		}
	})
	addr, _, errno = syscall.Syscall(syscall.SYS_SHMAT, shmid, 0, 0)
	if errno != 0 {
		t.Fatalf("shmat: %v", errno)
	}
	attached = true

	findRow := func(step string, m map[string]any) map[string]any {
		t.Helper()
		ledger := jm(t, m, "ledger")
		rows := ja(t, ledger, "rows")
		for _, item := range rows {
			row, ok := item.(map[string]any)
			if !ok {
				t.Fatalf("%s: ledger.rows entry: got %T, want object", step, item)
			}
			if jint(t, row, "shmid") == int(shmid) {
				return row
			}
		}
		t.Fatalf("%s: no ledger.rows entry for the real shmid %d\n--- output ---\n%v", step, shmid, rows)
		return nil
	}

	// 1. Attached under its named key: attributed, attached, holders lists us.
	m, code, raw := runRealJSON(t)
	if code != 0 && code != 3 {
		t.Fatalf("attached: exit = %d, want 0 or 3\n%s", code, raw)
	}
	row := findRow("attached", m)
	jn(t, row, "size_bytes", strconv.Itoa(realSegSize))
	jn(t, row, "key", strconv.Itoa(key))
	jn(t, row, "nattch", "1")
	js(t, row, "perms", "0600")
	js(t, row, "state", "attached")
	jb(t, row, "dest", false)
	jb(t, row, "locked", false)
	if attributed, _ := row["attributed"].(bool); !attributed {
		t.Fatalf("attached: the segment mapped under key 0x%08x is not attributed: note=%v holders=%v", key, row["note"], row["holders"])
	}
	if !containsInt(row["holders"], pid) {
		t.Errorf("attached: holders = %v, want it to contain this pid %d", row["holders"], pid)
	}

	// 2. IPC_RMID while attached: key becomes 0, perms gains 01000, state is
	// marked-for-deletion and key 0 must not be attributed to anyone.
	if _, _, errno := syscall.Syscall(syscall.SYS_SHMCTL, shmid, ipcRmid, 0); errno != 0 {
		t.Fatalf("shmctl(IPC_RMID): %v", errno)
	}
	marked = true
	m, code, raw = runRealJSON(t)
	if code != 0 && code != 3 {
		t.Fatalf("marked: exit = %d, want 0 or 3\n%s", code, raw)
	}
	row = findRow("marked", m)
	jn(t, row, "size_bytes", strconv.Itoa(realSegSize))
	jn(t, row, "key", "0")
	jn(t, row, "nattch", "1")
	js(t, row, "perms", "1600")
	js(t, row, "state", "marked-for-deletion")
	jb(t, row, "dest", true)
	jb(t, row, "attributed", false)
	if holders, ok := row["holders"]; !ok || holders != nil {
		t.Errorf("marked: holders = %v, want null (key 0 cannot be attributed)", holders)
	}
	if note, _ := row["note"].(string); note == "" {
		t.Errorf("marked: note is empty, want why the row is not attributed")
	}
	mapsSec := jm(t, m, "maps")
	if listReason, _ := mapsSec["list_reason"].(string); listReason == "" {
		refs := ja(t, mapsSec, "removed_key_mappings")
		found := false
		for _, item := range refs {
			ref, ok := item.(map[string]any)
			if !ok {
				t.Fatalf("marked: maps.removed_key_mappings entry: got %T, want object", item)
			}
			if jint(t, ref, "key") == key {
				found = true
				if !containsInt(ref["pids"], pid) {
					t.Errorf("marked: removed_key_mappings key 0x%08x pids = %v, want pid %d", key, ref["pids"], pid)
				}
			}
		}
		if !found {
			t.Errorf("marked: maps.removed_key_mappings has no entry for the removed key 0x%08x: %v", key, refs)
		}
	}

	// 3. Detach: the kernel frees a marked segment at the last detach, so the
	// row and the removed-key mapping must both be gone.
	if _, _, errno := syscall.Syscall(syscall.SYS_SHMDT, addr, 0, 0); errno != 0 {
		t.Fatalf("shmdt: %v", errno)
	}
	attached = false
	m, code, raw = runRealJSON(t)
	if code != 0 && code != 3 {
		t.Fatalf("detached: exit = %d, want 0 or 3\n%s", code, raw)
	}
	rows := ja(t, jm(t, m, "ledger"), "rows")
	for _, item := range rows {
		row, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("detached: ledger.rows entry: got %T, want object", item)
		}
		if jint(t, row, "shmid") == int(shmid) {
			t.Errorf("detached: shmid %d is still in ledger.rows after the last detach: %v", shmid, row)
		}
	}
	mapsSec = jm(t, m, "maps")
	if listReason, _ := mapsSec["list_reason"].(string); listReason == "" {
		if removed, ok := mapsSec["removed_key_mappings"].([]any); ok {
			for _, item := range removed {
				ref, ok := item.(map[string]any)
				if !ok {
					t.Fatalf("detached: maps.removed_key_mappings entry: got %T, want object", item)
				}
				if jint(t, ref, "key") == key {
					t.Errorf("detached: old key 0x%08x is still listed in maps.removed_key_mappings: %v", key, ref)
				}
			}
		}
	}
}

// TestRealJSONUnreadableSysctlsStayNullWithReasons points -sys at a missing
// directory against the real /proc: the limits must become null with reasons
// (never 0), page size stays known, the ledger table is still read, and the
// exit status is 3.
func TestRealJSONUnreadableSysctlsStayNullWithReasons(t *testing.T) {
	m, code, raw := runRealJSON(t, "-sys", filepath.Join(t.TempDir(), "missing-sys"))
	if code != 3 {
		t.Fatalf("exit = %d, want 3 when every sysctl is unreadable\n%s", code, raw)
	}
	lim := jm(t, m, "limits")
	for _, key := range []string{"shmmax_bytes", "shmall_pages", "shmall_bytes", "shmall_bytes_saturated", "shmmni_segments"} {
		jwrapMustBeNull(t, lim, key)
	}
	jwrapNum(t, lim, "page_size_bytes", strconv.Itoa(os.Getpagesize()))
	inc := ja(t, m, "incomplete")
	if len(inc) == 0 {
		t.Errorf("incomplete = [], want the unreadable-sysctl problems listed")
	}
	ledger := jm(t, m, "ledger")
	if known, _ := ledger["table_known"].(bool); known {
		ja(t, ledger, "rows")
		ja(t, ledger, "by_uid")
	}
	jnull(t, m, "want")
}
