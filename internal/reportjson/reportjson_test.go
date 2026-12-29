package reportjson

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/atop0914/shmwhy/internal/env"
	"github.com/atop0914/shmwhy/internal/ledger"
	"github.com/atop0914/shmwhy/internal/limits"
	"github.com/atop0914/shmwhy/internal/posixshm"
	"github.com/atop0914/shmwhy/internal/probe"
	"github.com/atop0914/shmwhy/internal/procfs"
	"github.com/atop0914/shmwhy/internal/semmsg"
	"github.com/atop0914/shmwhy/internal/shmfiles"
	"github.com/atop0914/shmwhy/internal/sysvipc"
	"github.com/atop0914/shmwhy/internal/tmpfs"
	"github.com/atop0914/shmwhy/internal/want"
)

func encodeDoc(t *testing.T, doc Document) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := Encode(&buf, doc); err != nil {
		t.Fatalf("Encode: %v", err)
	}
	return buf.Bytes()
}

func encodeDecode(t *testing.T, doc Document) ([]byte, map[string]any) {
	t.Helper()
	data := encodeDoc(t, doc)
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("encoded document is not valid JSON: %v\n%s", err, data)
	}
	return data, m
}

func field(t *testing.T, m map[string]any, key string) any {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("missing key %q in %v", key, m)
	}
	return v
}

func object(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	v := field(t, m, key)
	obj, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%s: got %T, want object", key, v)
	}
	return obj
}

func array(t *testing.T, m map[string]any, key string) []any {
	t.Helper()
	v := field(t, m, key)
	arr, ok := v.([]any)
	if !ok {
		t.Fatalf("%s: got %T (%v), want array (null is not an empty list)", key, v, v)
	}
	return arr
}

func assertNull(t *testing.T, m map[string]any, key string) {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("missing key %q", key)
	}
	if v != nil {
		t.Errorf("%s: got %v, want null", key, v)
	}
}

func wantString(t *testing.T, m map[string]any, key, want string) {
	t.Helper()
	v, ok := m[key].(string)
	if !ok {
		t.Fatalf("%s: got %T, want string", key, m[key])
	}
	if v != want {
		t.Errorf("%s = %q, want %q", key, v, want)
	}
}

func wantNumber(t *testing.T, m map[string]any, key, want string) {
	t.Helper()
	n, ok := m[key].(json.Number)
	if !ok {
		t.Fatalf("%s: got %T (%v), want number", key, m[key], m[key])
	}
	if n.String() != want {
		t.Errorf("%s = %s, want %s", key, n.String(), want)
	}
}

func wantBool(t *testing.T, m map[string]any, key string, want bool) {
	t.Helper()
	b, ok := m[key].(bool)
	if !ok {
		t.Fatalf("%s: got %T, want bool", key, m[key])
	}
	if b != want {
		t.Errorf("%s = %v, want %v", key, b, want)
	}
}

// assertWrapper checks the wrapper object's exact shape and returns its
// value (nil or json.Number for uints, nil or bool for booleans) and reason.
func assertWrapper(t *testing.T, m map[string]any, key string) (any, string) {
	t.Helper()
	w := object(t, m, key)
	if len(w) != 2 {
		t.Errorf("%s: wrapper has %d keys, want value and reason", key, len(w))
	}
	val, hasVal := w["value"]
	reason, ok := w["reason"].(string)
	if !hasVal || !ok {
		t.Fatalf("%s: wrapper is missing value or a string reason: %v", key, w)
	}
	if val == nil && reason == "" {
		t.Errorf("%s: null value with an empty reason", key)
	}
	if val != nil && reason != "" {
		t.Errorf("%s: known value %v carries reason %q", key, val, reason)
	}
	return val, reason
}

func wrapperNumber(t *testing.T, m map[string]any, key, want string) {
	t.Helper()
	val, _ := assertWrapper(t, m, key)
	n, ok := val.(json.Number)
	if !ok {
		t.Fatalf("%s: value got %T (%v), want number %s", key, val, val, want)
	}
	if n.String() != want {
		t.Errorf("%s.value = %s, want %s", key, n.String(), want)
	}
}

func wrapperBool(t *testing.T, m map[string]any, key string, want bool) {
	t.Helper()
	val, _ := assertWrapper(t, m, key)
	b, ok := val.(bool)
	if !ok {
		t.Fatalf("%s: value got %T (%v), want bool", key, val, val)
	}
	if b != want {
		t.Errorf("%s.value = %v, want %v", key, b, want)
	}
}

func wrapperNull(t *testing.T, m map[string]any, key, reasonContains string) {
	t.Helper()
	val, reason := assertWrapper(t, m, key)
	if val != nil {
		t.Errorf("%s.value = %v, want null", key, val)
	}
	if !strings.Contains(reason, reasonContains) {
		t.Errorf("%s.reason = %q, want it to contain %q", key, reason, reasonContains)
	}
}

func walkWrappers(v any, path string, fn func(path string, value any, reason string)) {
	switch x := v.(type) {
	case map[string]any:
		if val, hasVal := x["value"]; hasVal {
			if reason, ok := x["reason"].(string); ok && len(x) == 2 {
				fn(path, val, reason)
				return
			}
		}
		for k, child := range x {
			walkWrappers(child, path+"."+k, fn)
		}
	case []any:
		for i, child := range x {
			walkWrappers(child, fmt.Sprintf("%s[%d]", path, i), fn)
		}
	}
}

func TestNullableWrappers(t *testing.T) {
	uints := []struct {
		name string
		in   NullableUint
		want string
	}{
		{"known zero", KnownUint(0), `{"value":0,"reason":""}`},
		{"known number", KnownUint(42), `{"value":42,"reason":""}`},
		{"unknown", UnknownUint("statfs failed"), `{"value":null,"reason":"statfs failed"}`},
		{"unknown empty reason", UnknownUint(""), `{"value":null,"reason":"reason not recorded"}`},
	}
	for _, tc := range uints {
		t.Run("uint "+tc.name, func(t *testing.T) {
			b, err := json.Marshal(tc.in)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			if string(b) != tc.want {
				t.Errorf("Marshal = %s, want %s", b, tc.want)
			}
			var back NullableUint
			if err := json.Unmarshal(b, &back); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			if back != tc.in {
				t.Errorf("round trip = %+v, want %+v", back, tc.in)
			}
		})
	}
	bools := []struct {
		name string
		in   NullableBool
		want string
	}{
		{"known false", KnownBool(false), `{"value":false,"reason":""}`},
		{"known true", KnownBool(true), `{"value":true,"reason":""}`},
		{"unknown", UnknownBool("no reading"), `{"value":null,"reason":"no reading"}`},
		{"unknown empty reason", UnknownBool(""), `{"value":null,"reason":"reason not recorded"}`},
	}
	for _, tc := range bools {
		t.Run("bool "+tc.name, func(t *testing.T) {
			b, err := json.Marshal(tc.in)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			if string(b) != tc.want {
				t.Errorf("Marshal = %s, want %s", b, tc.want)
			}
			var back NullableBool
			if err := json.Unmarshal(b, &back); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			if back != tc.in {
				t.Errorf("round trip = %+v, want %+v", back, tc.in)
			}
		})
	}

	if !KnownUint(0).Known() || KnownUint(7).Reason() != "" || UnknownUint("x").Known() {
		t.Error("NullableUint accessors disagree with their constructors")
	}
	if v, ok := KnownUint(7).Value(); !ok || v != 7 {
		t.Errorf("KnownUint(7).Value() = %d, %v", v, ok)
	}
	if UnknownUint("x").Reason() != "x" {
		t.Error("UnknownUint reason not kept")
	}
	if !KnownBool(false).Known() || KnownBool(true).Reason() != "" || UnknownBool("x").Known() {
		t.Error("NullableBool accessors disagree with their constructors")
	}
	if v, ok := KnownBool(true).Value(); !ok || !v {
		t.Errorf("KnownBool(true).Value() = %v, %v", v, ok)
	}

	badUints := []string{
		`null`, `[]`, `{}`, `"x"`,
		`{"value":null}`,
		`{"reason":"x"}`,
		`{"value":null,"reason":""}`,
		`{"value":5,"reason":"why"}`,
		`{"value":"5","reason":""}`,
		`{"value":true,"reason":""}`,
		`{"value":1.5,"reason":""}`,
		`{"value":null,"reason":null}`,
		`{"value":null,"reason":"x","extra":1}`,
		`{"value":null,"reason":"x"}{"value":1}`,
	}
	for _, in := range badUints {
		var n NullableUint
		if err := json.Unmarshal([]byte(in), &n); err == nil {
			t.Errorf("NullableUint accepted malformed wrapper %s (got %+v)", in, n)
		}
	}
	badBools := []string{
		`null`, `{}`,
		`{"value":null}`,
		`{"reason":"x"}`,
		`{"value":null,"reason":""}`,
		`{"value":true,"reason":"why"}`,
		`{"value":1,"reason":""}`,
		`{"value":null,"reason":5}`,
		`{"value":null,"reason":"x","extra":1}`,
	}
	for _, in := range badBools {
		var b NullableBool
		if err := json.Unmarshal([]byte(in), &b); err == nil {
			t.Errorf("NullableBool accepted malformed wrapper %s (got %+v)", in, b)
		}
	}
}

func allUnknownInput() Input {
	return Input{
		Ledger: ledger.Report{
			Limits: limits.Shm{
				MaxBytes:    limits.Quantity{Reason: "shmmax: permission denied"},
				TotalPages:  limits.Quantity{Reason: "shmall: permission denied"},
				MaxSegments: limits.Quantity{Reason: "shmmni: permission denied"},
			},
			TableKnown:  false,
			TableReason: "shm table: permission denied",
			Maps:        ledger.MapSummary{ListReason: "process list: permission denied"},
			Problems:    []string{"shm table: permission denied", "process list: permission denied"},
		},
		Posix: posixshm.Report{
			DevShm:   "/dev/shm",
			Stat:     posixshm.FSStat{Reason: "statfs /dev/shm: permission denied"},
			MountErr: "mountinfo: permission denied",
			Compare:  posixshm.SizeCompare{State: posixshm.SizeMountUnknown},
			Entries:  posixshm.Entries{Reason: "readdir /dev/shm: permission denied"},
			Problems: []string{"statfs /dev/shm: permission denied", "mountinfo: permission denied", "entries /dev/shm: permission denied"},
		},
		Files: shmfiles.Report{
			DevShm:         "/dev/shm",
			EntriesReason:  "readdir /dev/shm: permission denied",
			ScanIncomplete: true,
			Scan: procfs.FileScan{
				Gaps:      []procfs.ScanGap{{PID: 0, Stage: "process list", Reason: "permission denied"}},
				BudgetHit: "file scan budget reached",
			},
			Problems: []string{"file scan process list: permission denied"},
		},
		SemMsg: semmsg.Report{
			Sem: semmsg.SemReport{
				Limits: limits.Sem{Reason: "sem limits: permission denied"},
				Reason: "sem table: permission denied",
			},
			Msg: semmsg.MsgReport{
				Limits: limits.Msg{MaxQueues: limits.Quantity{Reason: "msgmni: permission denied"}},
				Reason: "msg table: permission denied",
			},
			Problems: []string{
				"sem limits (kernel.sem): permission denied",
				"sem table: permission denied",
				"msgmni: permission denied",
				"msg table: permission denied",
			},
		},
	}
}

func measuredEmptyInput() Input {
	return Input{
		Ledger: ledger.Report{
			Limits: limits.Shm{
				MaxBytes:    limits.Quantity{Known: true, Value: 4096},
				TotalPages:  limits.Quantity{Known: true, Value: 1},
				MaxSegments: limits.Quantity{Known: true, Value: 4},
				PageSize:    4096,
			},
			TableKnown: true,
			Maps: ledger.MapSummary{
				ProcsSeen: 1,
				ProcsRead: 1,
			},
		},
		Posix: posixshm.Report{
			DevShm: "/dev/shm",
			Stat: posixshm.FSStat{
				Known: true, Bsize: 4096,
				Total: 8192, TotalSat: false,
				Used: 4096, UsedSat: false,
				Avail: 4096, AvailSat: false,
				InodesTotal: 100, InodesFree: 90, InodesUsed: 10,
			},
			Mount:   tmpfs.Mount{Found: true, MountPoint: "/dev/shm", Fstype: "tmpfs", Source: "tmpfs"},
			Compare: posixshm.SizeCompare{State: posixshm.SizeNotDeclared},
			Entries: posixshm.Entries{Known: true},
		},
		Files: shmfiles.Report{
			DevShm:           "/dev/shm",
			PageSize:         4096,
			PagesKnown:       true,
			EntriesKnown:     true,
			Scan:             procfs.FileScan{},
			StatUsed:         4096,
			StatUsedKnown:    true,
			Accounted:        0,
			UnaccountedKnown: true,
			Unaccounted:      4096,
		},
		Env: env.Report{
			IPCNS:  env.IPCNS{State: env.SameAsPID1, Self: "ipc:[4026531839]", PID1: "ipc:[4026531839]"},
			DevShm: env.DevShm{Path: "/dev/shm", State: env.MountFound, Fstype: "tmpfs"},
			UserNS: env.UserNS{State: env.Trivial},
		},
		SemMsg: semmsg.Report{
			Sem: semmsg.SemReport{
				Limits: limits.Sem{Known: true, MaxSemsPerSet: 32000, MaxSems: 1024000000, MaxOpsPerCall: 500, MaxSets: 32000},
				Known:  true,
			},
			Msg: semmsg.MsgReport{
				Limits: limits.Msg{
					MaxQueues:     limits.Quantity{Known: true, Value: 32000},
					MaxMsgBytes:   limits.Quantity{Known: true, Value: 8192},
					MaxQueueBytes: limits.Quantity{Known: true, Value: 16384},
				},
				Known: true,
			},
		},
	}
}

func TestBuildAllUnknownNeverZero(t *testing.T) {
	in := allUnknownInput()
	doc := Build(in)
	data, m := encodeDecode(t, doc)

	wantNumber(t, m, "schema_version", "1")

	// Limits: unknown ceilings are null with a reason.
	lim := object(t, m, "limits")
	wrapperNull(t, lim, "shmmax_bytes", "permission denied")
	wrapperNull(t, lim, "shmall_pages", "permission denied")
	wrapperNull(t, lim, "shmall_bytes", "permission denied")
	wrapperNull(t, lim, "shmall_bytes_saturated", "permission denied")
	wrapperNull(t, lim, "shmmni_segments", "permission denied")
	wrapperNull(t, lim, "page_size_bytes", "page size is not known")

	// Environment: every unknown state carries a non-empty reason or detail.
	envj := object(t, m, "environment")
	ipc := object(t, envj, "ipc_namespace")
	wantString(t, ipc, "state", "unknown")
	wantString(t, ipc, "self", "")
	wantString(t, ipc, "pid1", "")
	wantString(t, ipc, "reason", "no IPC namespace link was read")
	ds := object(t, envj, "devshm")
	wantString(t, ds, "state", "unknown")
	wantString(t, ds, "fstype", "")
	wantString(t, ds, "reason", "no /dev/shm mount reading was taken")
	un := object(t, envj, "user_namespace")
	wantString(t, un, "state", "unknown")
	wantString(t, un, "detail", "no uid_map reading was taken")

	// Ledger: an unknown table is null everywhere, never an empty ledger.
	led := object(t, m, "ledger")
	wantBool(t, led, "table_known", false)
	wantString(t, led, "table_reason", "shm table: permission denied")
	assertNull(t, led, "totals")
	assertNull(t, led, "rows")
	assertNull(t, led, "by_uid")

	// Maps: an unreadable process list makes every count null, not zero.
	maps := object(t, m, "maps")
	wantString(t, maps, "list_reason", "process list: permission denied")
	assertNull(t, maps, "processes")
	wrapperNull(t, maps, "private_mappings", "process list: permission denied")
	assertNull(t, maps, "private_holders")
	assertNull(t, maps, "removed_key_mappings")
	wrapperNull(t, maps, "malformed_names", "process list: permission denied")

	// sem: unknown limits and table.
	sem := object(t, m, "sem")
	assertNull(t, sem, "limits")
	wantString(t, sem, "limits_reason", "sem limits: permission denied")
	wantBool(t, sem, "table_known", false)
	wantString(t, sem, "table_reason", "sem table: permission denied")
	wrapperNull(t, sem, "sets", "sem table: permission denied")
	wrapperNull(t, sem, "semaphores", "sem table: permission denied")
	wrapperNull(t, sem, "semaphores_saturated", "sem table: permission denied")
	assertNull(t, sem, "rows")
	assertNull(t, sem, "by_uid")

	// msg: per-limit unknowns and an unknown table.
	msg := object(t, m, "msg")
	msgLim := object(t, msg, "limits")
	wrapperNull(t, msgLim, "msgmni", "permission denied")
	wrapperNull(t, msgLim, "msgmax", "reason not recorded")
	wrapperNull(t, msgLim, "msgmnb", "reason not recorded")
	wantBool(t, msg, "table_known", false)
	wantString(t, msg, "table_reason", "msg table: permission denied")
	wrapperNull(t, msg, "queues", "msg table: permission denied")
	wrapperNull(t, msg, "queued_bytes", "msg table: permission denied")
	wrapperNull(t, msg, "queued_bytes_saturated", "msg table: permission denied")
	assertNull(t, msg, "rows")
	assertNull(t, msg, "by_uid")

	// posix: unknown mountinfo, statfs and directory.
	pos := object(t, m, "posix")
	wantString(t, pos, "devshm", "/dev/shm")
	pm := object(t, pos, "mount")
	wantBool(t, pm, "mountinfo_known", false)
	wantString(t, pm, "reason", "mountinfo: permission denied")
	wantBool(t, pm, "found", false)
	wantString(t, pm, "mount_point", "")
	wantString(t, pm, "fstype", "")
	wantString(t, pm, "source", "")
	sc := object(t, pm, "size_compare")
	wantString(t, sc, "state", "mount-unknown")
	wrapperNull(t, sc, "declared_bytes", "mount is unknown")
	wrapperNull(t, sc, "measured_total_bytes", "mount is unknown")
	wrapperNull(t, sc, "measured_total_saturated", "mount is unknown")
	capj := object(t, pos, "capacity")
	wantBool(t, capj, "known", false)
	wantString(t, capj, "reason", "statfs /dev/shm: permission denied")
	for _, k := range []string{"block_size_bytes", "total_bytes", "total_saturated", "used_bytes", "used_saturated", "avail_bytes", "avail_saturated", "inodes_used", "inodes_free", "inodes_total"} {
		wrapperNull(t, capj, k, "statfs /dev/shm: permission denied")
	}
	dir := object(t, pos, "directory")
	wantBool(t, dir, "known", false)
	wantString(t, dir, "reason", "readdir /dev/shm: permission denied")
	for _, k := range []string{"files", "symlinks", "directories", "other", "bytes", "bytes_saturated"} {
		wrapperNull(t, dir, k, "readdir /dev/shm: permission denied")
	}
	wantString(t, dir, "disclosure", posixshm.EntriesDisclosure)

	// files: unknown listing and page size, measured empty scan.
	files := object(t, m, "files")
	wantString(t, files, "devshm", "/dev/shm")
	wrapperNull(t, files, "page_size_bytes", "page size is not known")
	wantBool(t, files, "pages_known", false)
	wantBool(t, files, "entries_known", false)
	wantString(t, files, "entries_reason", "readdir /dev/shm: permission denied")
	wantBool(t, files, "scan_incomplete", true)
	scan := object(t, files, "scan")
	wantNumber(t, scan, "processes_scanned", "0")
	wantNumber(t, scan, "processes_seen", "0")
	wantNumber(t, scan, "fds_examined", "0")
	wantNumber(t, scan, "devshm_fd_links", "0")
	wantNumber(t, scan, "devshm_mappings", "0")
	gaps := array(t, scan, "gaps")
	if len(gaps) != 1 {
		t.Fatalf("scan.gaps len = %d, want 1", len(gaps))
	}
	gap := gaps[0].(map[string]any)
	wantNumber(t, gap, "pid", "0")
	wantString(t, gap, "stage", "process list")
	wantString(t, gap, "reason", "permission denied")
	wantNumber(t, scan, "vanished_churn", "0")
	wantString(t, scan, "budget_hit", "file scan budget reached")
	assertNull(t, files, "named")
	assertNull(t, files, "total")
	unlinked := object(t, files, "unlinked")
	wantNumber(t, unlinked, "files", "0")
	wantNumber(t, unlinked, "bytes", "0")
	wrapperNull(t, unlinked, "page_upper_bound_bytes", "page size is not known")
	wrapperNull(t, unlinked, "page_upper_bound_saturated", "page size is not known")
	wantBool(t, files, "unlinked_lower_bound", true)
	if arr := array(t, files, "files"); len(arr) != 0 {
		t.Errorf("files.files = %v, want []", arr)
	}
	wantNumber(t, files, "unknown_uid_count", "0")
	wantNumber(t, files, "unknown_size_count", "0")
	if arr := array(t, files, "by_uid"); len(arr) != 0 {
		t.Errorf("files.by_uid = %v, want [] when the scan observed nothing", arr)
	}
	ua := object(t, files, "unaccounted")
	wantBool(t, ua, "known", false)
	wantString(t, ua, "reason", "reason not recorded")
	wrapperNull(t, ua, "statfs_used_bytes", "statfs used is unknown")
	wrapperNull(t, ua, "statfs_used_saturated", "statfs used is unknown")
	wrapperNull(t, ua, "page_upper_bound_bytes", "directory listing is unknown")
	wrapperNull(t, ua, "unaccounted_bytes", "reason not recorded")
	wrapperNull(t, ua, "exceeds", "reason not recorded")
	wrapperNull(t, ua, "exceeds_by_bytes", "reason not recorded")

	// Nothing was requested: want is null and the absent probe leaves no key.
	assertNull(t, m, "want")
	inc := array(t, m, "incomplete")
	wantInc := append(append(append(append([]string{}, in.Ledger.Problems...), in.SemMsg.Problems...), in.Posix.Problems...), in.Files.Problems...)
	if len(inc) != len(wantInc) {
		t.Fatalf("incomplete = %v, want %v", inc, wantInc)
	}
	for i, s := range wantInc {
		if inc[i] != s {
			t.Errorf("incomplete[%d] = %v, want %q", i, inc[i], s)
		}
	}

	// Reverse assertion: every wrapper in an all-unknown document has a null
	// value with a non-empty reason, and none encodes the unknown as 0/false.
	wrappers := 0
	walkWrappers(m, "$", func(path string, value any, reason string) {
		wrappers++
		if value != nil {
			t.Errorf("%s: unknown wrapper encodes a value %v, want null", path, value)
		}
		if reason == "" {
			t.Errorf("%s: unknown wrapper has an empty reason", path)
		}
	})
	if wrappers < 40 {
		t.Errorf("found only %d wrappers in the all-unknown document, want at least 40", wrappers)
	}
	if bytes.Contains(data, []byte(`"fits"`)) || bytes.Contains(data, []byte(`"granted"`)) {
		t.Error("an unrequested verdict or probe leaked into the document")
	}
}

func TestBuildMeasuredZerosAndEmptyLists(t *testing.T) {
	in := measuredEmptyInput()
	doc := Build(in)
	data, m := encodeDecode(t, doc)

	wantNumber(t, m, "schema_version", "1")
	lim := object(t, m, "limits")
	wrapperNumber(t, lim, "shmmax_bytes", "4096")
	wrapperNumber(t, lim, "shmall_pages", "1")
	wrapperNumber(t, lim, "shmall_bytes", "4096")
	wrapperBool(t, lim, "shmall_bytes_saturated", false)
	wrapperNumber(t, lim, "shmmni_segments", "4")
	wrapperNumber(t, lim, "page_size_bytes", "4096")

	led := object(t, m, "ledger")
	wantBool(t, led, "table_known", true)
	wantString(t, led, "table_reason", "")
	tot := object(t, led, "totals")
	for _, k := range []string{"segments", "attached", "marked_for_deletion", "unattached", "impossible", "bytes", "attached_bytes"} {
		wantNumber(t, tot, k, "0")
	}
	for _, k := range []string{"rows", "by_uid"} {
		if arr := array(t, led, k); len(arr) != 0 {
			t.Errorf("ledger.%s = %v, want [] (an empty known table is not null)", k, arr)
		}
	}

	maps := object(t, m, "maps")
	wantString(t, maps, "list_reason", "")
	procs := object(t, maps, "processes")
	wantNumber(t, procs, "seen", "1")
	wantNumber(t, procs, "read", "1")
	wantNumber(t, procs, "vanished", "0")
	wantNumber(t, procs, "unreadable", "0")
	wrapperNumber(t, maps, "private_mappings", "0")
	if arr := array(t, maps, "private_holders"); len(arr) != 0 {
		t.Errorf("maps.private_holders = %v, want []", arr)
	}
	if arr := array(t, maps, "removed_key_mappings"); len(arr) != 0 {
		t.Errorf("maps.removed_key_mappings = %v, want []", arr)
	}
	wrapperNumber(t, maps, "malformed_names", "0")

	sem := object(t, m, "sem")
	semLim := object(t, sem, "limits")
	wantNumber(t, semLim, "semmsl", "32000")
	wantNumber(t, semLim, "semmns", "1024000000")
	wantNumber(t, semLim, "semopm", "500")
	wantNumber(t, semLim, "semmni", "32000")
	wantString(t, sem, "limits_reason", "")
	wantBool(t, sem, "table_known", true)
	wantString(t, sem, "table_reason", "")
	wrapperNumber(t, sem, "sets", "0")
	wrapperNumber(t, sem, "semaphores", "0")
	wrapperBool(t, sem, "semaphores_saturated", false)
	for _, k := range []string{"rows", "by_uid"} {
		if arr := array(t, sem, k); len(arr) != 0 {
			t.Errorf("sem.%s = %v, want []", k, arr)
		}
	}

	msg := object(t, m, "msg")
	msgLim := object(t, msg, "limits")
	wrapperNumber(t, msgLim, "msgmni", "32000")
	wrapperNumber(t, msgLim, "msgmax", "8192")
	wrapperNumber(t, msgLim, "msgmnb", "16384")
	wantBool(t, msg, "table_known", true)
	wrapperNumber(t, msg, "queues", "0")
	wrapperNumber(t, msg, "queued_bytes", "0")
	wrapperBool(t, msg, "queued_bytes_saturated", false)
	for _, k := range []string{"rows", "by_uid"} {
		if arr := array(t, msg, k); len(arr) != 0 {
			t.Errorf("msg.%s = %v, want []", k, arr)
		}
	}

	pos := object(t, m, "posix")
	pm := object(t, pos, "mount")
	wantBool(t, pm, "mountinfo_known", true)
	wantString(t, pm, "reason", "")
	wantBool(t, pm, "found", true)
	wantString(t, pm, "mount_point", "/dev/shm")
	wantString(t, pm, "fstype", "tmpfs")
	wantString(t, pm, "source", "tmpfs")
	sc := object(t, pm, "size_compare")
	wantString(t, sc, "state", "not-declared")
	wantString(t, sc, "fstype", "")
	wantString(t, sc, "declared_text", "")
	wrapperNull(t, sc, "declared_bytes", "no size= is declared")
	wrapperNull(t, sc, "measured_total_bytes", "no size= is declared")
	wrapperNull(t, sc, "measured_total_saturated", "no size= is declared")

	capj := object(t, pos, "capacity")
	wantBool(t, capj, "known", true)
	wantString(t, capj, "reason", "")
	wrapperNumber(t, capj, "block_size_bytes", "4096")
	wrapperNumber(t, capj, "total_bytes", "8192")
	wrapperBool(t, capj, "total_saturated", false)
	wrapperNumber(t, capj, "used_bytes", "4096")
	wrapperBool(t, capj, "used_saturated", false)
	wrapperNumber(t, capj, "avail_bytes", "4096")
	wrapperBool(t, capj, "avail_saturated", false)
	wrapperNumber(t, capj, "inodes_used", "10")
	wrapperNumber(t, capj, "inodes_free", "90")
	wrapperNumber(t, capj, "inodes_total", "100")

	dir := object(t, pos, "directory")
	wantBool(t, dir, "known", true)
	wantString(t, dir, "reason", "")
	for _, k := range []string{"files", "symlinks", "directories", "other", "bytes"} {
		wrapperNumber(t, dir, k, "0")
	}
	wrapperBool(t, dir, "bytes_saturated", false)
	wantString(t, dir, "disclosure", posixshm.EntriesDisclosure)

	files := object(t, m, "files")
	wrapperNumber(t, files, "page_size_bytes", "4096")
	wantBool(t, files, "pages_known", true)
	wantBool(t, files, "entries_known", true)
	wantString(t, files, "entries_reason", "")
	wantBool(t, files, "scan_incomplete", false)
	for _, name := range []string{"named", "unlinked", "total"} {
		tal := object(t, files, name)
		wantNumber(t, tal, "files", "0")
		wantNumber(t, tal, "bytes", "0")
		wantBool(t, tal, "bytes_saturated", false)
		wrapperNumber(t, tal, "page_upper_bound_bytes", "0")
		wrapperBool(t, tal, "page_upper_bound_saturated", false)
	}
	wantBool(t, files, "unlinked_lower_bound", false)
	for _, k := range []string{"files", "by_uid"} {
		if arr := array(t, files, k); len(arr) != 0 {
			t.Errorf("files.%s = %v, want []", k, arr)
		}
	}
	ua := object(t, files, "unaccounted")
	wantBool(t, ua, "known", true)
	wantString(t, ua, "reason", "")
	wrapperNumber(t, ua, "statfs_used_bytes", "4096")
	wrapperBool(t, ua, "statfs_used_saturated", false)
	wrapperNumber(t, ua, "page_upper_bound_bytes", "0")
	wrapperBool(t, ua, "page_upper_bound_saturated", false)
	wrapperNumber(t, ua, "unaccounted_bytes", "4096")
	wrapperBool(t, ua, "exceeds", false)
	wrapperNull(t, ua, "exceeds_by_bytes", "does not exceed")

	assertNull(t, m, "want")
	if arr := array(t, m, "incomplete"); len(arr) != 0 {
		t.Errorf("incomplete = %v, want []", arr)
	}
	if doc.Incomplete == nil {
		t.Error("Document.Incomplete is nil for a complete report; it must encode as []")
	}
	if !bytes.Contains(data, []byte(`"rows": []`)) || !bytes.Contains(data, []byte(`"incomplete": []`)) {
		t.Error("an empty measured list did not encode as []")
	}

	// Reverse assertion: every wrapper outside the two documented
	// "not measured by design" fields (a size= option that was never
	// declared, and exceeds_by_bytes when nothing exceeds) has a value.
	walkWrappers(m, "$", func(path string, value any, reason string) {
		if value == nil {
			for _, allowed := range []string{
				".posix.mount.size_compare.declared_bytes",
				".posix.mount.size_compare.measured_total_bytes",
				".posix.mount.size_compare.measured_total_saturated",
				".files.unaccounted.exceeds_by_bytes",
			} {
				if strings.HasSuffix(path, allowed) {
					if reason == "" {
						t.Errorf("%s: null wrapper has an empty reason", path)
					}
					return
				}
			}
			t.Errorf("%s: null wrapper in a known document (reason %q)", path, reason)
		}
	})
}

func TestLedgerRowsAndSegments(t *testing.T) {
	lim := limits.Shm{
		MaxBytes:    limits.Quantity{Known: true, Value: 1 << 30},
		TotalPages:  limits.Quantity{Known: true, Value: 1024},
		MaxSegments: limits.Quantity{Known: true, Value: 16},
		PageSize:    4096,
	}
	in := Input{Ledger: ledger.Report{
		Limits:     lim,
		TableKnown: true,
		Rows: []ledger.SegmentRow{
			{
				Segment: sysvipc.Segment{
					Key: 0x0000abcd, ShmID: 7, Mode: 0o600 | sysvipc.LockedFlag, Size: 4096,
					CPID: 10, LPID: 11, NAttch: 2,
					UID: 1000, GID: 100, CUID: 1001, CGID: 101,
					ATime: 987654321, DTime: 111111111, CTime: 222222222,
				},
				Attributed: true,
				Holders:    []int{10, 20},
			},
			{
				Segment: sysvipc.Segment{
					Key: 0, ShmID: 8, Mode: 0o600 | sysvipc.DestFlag, Size: 8192,
					CPID: 1, LPID: 2, NAttch: 1,
					ATime: 333333333, DTime: 444444444, CTime: 555555555,
				},
				Attributed: false,
				Note:       "not attributable (removed, key 0)",
			},
			{
				Segment: sysvipc.Segment{
					Key: 42, ShmID: 9, Mode: 0o644, Size: 0, NAttch: 0,
				},
				Attributed: true,
				Holders:    nil,
			},
		},
		Totals: ledger.Totals{Segments: 3, Attached: 2, MarkedForDeletion: 1, Unattached: 1, Bytes: 12288, AttachedBytes: 12288},
		ByUID: []ledger.UIDRow{
			{UID: 1000, Segments: 1, Attached: 1, Bytes: 4096, AttachedBytes: 4096},
			{UID: 0, Segments: 1, Attached: 1, Bytes: 8192, AttachedBytes: 8192},
		},
	}}
	doc := Build(in)
	data, m := encodeDecode(t, doc)

	led := object(t, m, "ledger")
	tot := object(t, led, "totals")
	wantNumber(t, tot, "segments", "3")
	wantNumber(t, tot, "attached", "2")
	wantNumber(t, tot, "marked_for_deletion", "1")
	wantNumber(t, tot, "unattached", "1")
	wantNumber(t, tot, "impossible", "0")
	wantNumber(t, tot, "bytes", "12288")
	wantNumber(t, tot, "attached_bytes", "12288")

	rows := array(t, led, "rows")
	if len(rows) != 3 {
		t.Fatalf("rows len = %d, want 3", len(rows))
	}
	r0 := rows[0].(map[string]any)
	wantNumber(t, r0, "shmid", "7")
	wantNumber(t, r0, "key", "43981")
	wantNumber(t, r0, "size_bytes", "4096")
	wantNumber(t, r0, "nattch", "2")
	wantString(t, r0, "perms", "2600")
	wantString(t, r0, "state", "attached")
	wantBool(t, r0, "dest", false)
	wantBool(t, r0, "locked", true)
	wantNumber(t, r0, "uid", "1000")
	wantNumber(t, r0, "gid", "100")
	wantNumber(t, r0, "cuid", "1001")
	wantNumber(t, r0, "cgid", "101")
	wantNumber(t, r0, "cpid", "10")
	wantNumber(t, r0, "lpid", "11")
	wantBool(t, r0, "attributed", true)
	holders := array(t, r0, "holders")
	if len(holders) != 2 || holders[0].(json.Number).String() != "10" || holders[1].(json.Number).String() != "20" {
		t.Errorf("row 0 holders = %v, want [10 20]", holders)
	}
	wantString(t, r0, "note", "")

	r1 := rows[1].(map[string]any)
	wantNumber(t, r1, "shmid", "8")
	wantNumber(t, r1, "key", "0")
	wantString(t, r1, "perms", "1600")
	wantString(t, r1, "state", "marked-for-deletion")
	wantBool(t, r1, "dest", true)
	wantBool(t, r1, "locked", false)
	wantBool(t, r1, "attributed", false)
	assertNull(t, r1, "holders")
	wantString(t, r1, "note", "not attributable (removed, key 0)")

	r2 := rows[2].(map[string]any)
	wantNumber(t, r2, "shmid", "9")
	wantString(t, r2, "perms", "0644")
	wantString(t, r2, "state", "unattached")
	wantNumber(t, r2, "size_bytes", "0")
	wantBool(t, r2, "attributed", true)
	if h := array(t, r2, "holders"); len(h) != 0 {
		t.Errorf("row 2 holders = %v, want [] for an attributed row with no holder observed", h)
	}

	uids := array(t, led, "by_uid")
	if len(uids) != 2 {
		t.Fatalf("by_uid len = %d, want 2", len(uids))
	}
	u0 := uids[0].(map[string]any)
	wantNumber(t, u0, "uid", "1000")
	wantNumber(t, u0, "segments", "1")
	wantNumber(t, u0, "attached", "1")
	wantNumber(t, u0, "bytes", "4096")
	wantNumber(t, u0, "attached_bytes", "4096")

	// Volatile kernel timestamps are carried on the Go row but never emitted.
	for _, needle := range []string{"987654321", "111111111", "222222222", "333333333", "444444444", "555555555", "atime", "dtime", "ctime"} {
		if bytes.Contains(data, []byte(needle)) {
			t.Errorf("encoded JSON contains volatile timestamp %q", needle)
		}
	}
}

func TestEnvironmentStates(t *testing.T) {
	envOf := func(r env.Report) map[string]any {
		t.Helper()
		doc := Build(Input{Env: r})
		_, m := encodeDecode(t, doc)
		return object(t, m, "environment")
	}

	t.Run("all known", func(t *testing.T) {
		e := envOf(env.Report{
			IPCNS:  env.IPCNS{State: env.SameAsPID1, Self: "ipc:[4026531839]", PID1: "ipc:[4026531839]"},
			DevShm: env.DevShm{Path: "/dev/shm", State: env.MountFound, Fstype: "tmpfs"},
			UserNS: env.UserNS{State: env.Trivial},
		})
		ipc := object(t, e, "ipc_namespace")
		wantString(t, ipc, "state", "same-as-pid-one")
		wantString(t, ipc, "self", "ipc:[4026531839]")
		wantString(t, ipc, "pid1", "ipc:[4026531839]")
		wantString(t, ipc, "reason", "")
		ds := object(t, e, "devshm")
		wantString(t, ds, "path", "/dev/shm")
		wantString(t, ds, "state", "found")
		wantString(t, ds, "fstype", "tmpfs")
		wantString(t, ds, "reason", "")
		un := object(t, e, "user_namespace")
		wantString(t, un, "state", "trivial")
		wantString(t, un, "detail", "")
	})

	t.Run("different and not found", func(t *testing.T) {
		e := envOf(env.Report{
			IPCNS:  env.IPCNS{State: env.Different, Self: "ipc:[1]", PID1: "ipc:[2]"},
			DevShm: env.DevShm{Path: "/dev/shm", State: env.MountNotFound},
			UserNS: env.UserNS{State: env.NonTrivial, Detail: "uid_map has 2 mapping lines"},
		})
		ipc := object(t, e, "ipc_namespace")
		wantString(t, ipc, "state", "different")
		wantString(t, ipc, "self", "ipc:[1]")
		wantString(t, ipc, "pid1", "ipc:[2]")
		ds := object(t, e, "devshm")
		wantString(t, ds, "state", "not-found")
		wantString(t, ds, "fstype", "")
		wantString(t, ds, "reason", "")
		un := object(t, e, "user_namespace")
		wantString(t, un, "state", "non-trivial")
		wantString(t, un, "detail", "uid_map has 2 mapping lines")
	})

	t.Run("unknown states keep their fallbacks", func(t *testing.T) {
		e := envOf(env.Report{
			IPCNS:  env.IPCNS{State: "bogus", Reason: "custom reason"},
			DevShm: env.DevShm{Path: "/dev/shm", State: env.MountFound},
			UserNS: env.UserNS{State: "bogus"},
		})
		ipc := object(t, e, "ipc_namespace")
		wantString(t, ipc, "state", "unknown")
		wantString(t, ipc, "reason", "custom reason")
		ds := object(t, e, "devshm")
		wantString(t, ds, "state", "unknown")
		wantString(t, ds, "fstype", "")
		wantString(t, ds, "reason", "the mount was found but no fstype was recorded")
		un := object(t, e, "user_namespace")
		wantString(t, un, "state", "unknown")
		wantString(t, un, "detail", "no uid_map reading was taken")
	})

	t.Run("not found without a path is unknown", func(t *testing.T) {
		e := envOf(env.Report{DevShm: env.DevShm{State: env.MountNotFound}})
		ds := object(t, e, "devshm")
		wantString(t, ds, "state", "unknown")
		wantString(t, ds, "reason", "no mount point was looked up")
	})

	t.Run("non-trivial without detail gets the fallback", func(t *testing.T) {
		e := envOf(env.Report{UserNS: env.UserNS{State: env.NonTrivial}})
		un := object(t, e, "user_namespace")
		wantString(t, un, "state", "non-trivial")
		wantString(t, un, "detail", "uid_map is not the single full-range mapping")
	})
}

func TestSizeCompareStates(t *testing.T) {
	cases := []struct {
		name           string
		cmp            posixshm.SizeCompare
		state          string
		declaredKind   string // "known", "null"
		declared       string
		declaredReason string
		measuredKind   string
		measured       string
		measuredSat    string // "known-false", "known-true", "null"
	}{
		{
			name: "equal", cmp: posixshm.SizeCompare{State: posixshm.SizeEqual, DeclaredText: "8k", DeclaredBytes: 8192, MeasuredTotal: 8192, Fstype: "tmpfs"},
			state: "equal", declaredKind: "known", declared: "8192", measuredKind: "known", measured: "8192", measuredSat: "known-false",
		},
		{
			name: "differs saturated", cmp: posixshm.SizeCompare{State: posixshm.SizeDiffers, DeclaredText: "8k", DeclaredBytes: 8192, MeasuredTotal: 16384, MeasuredSat: true, Fstype: "tmpfs"},
			state: "differs", declaredKind: "known", declared: "8192", measuredKind: "known", measured: "16384", measuredSat: "known-true",
		},
		{
			name: "stat unknown", cmp: posixshm.SizeCompare{State: posixshm.SizeStatUnknown, DeclaredText: "8k", DeclaredBytes: 8192},
			state: "stat-unknown", declaredKind: "known", declared: "8192", measuredKind: "null", measuredSat: "null",
		},
		{
			name: "unconvertible", cmp: posixshm.SizeCompare{State: posixshm.SizeUnconvertible, DeclaredText: "lots"},
			state: "unconvertible", declaredKind: "null", declaredReason: "not a byte count", measuredKind: "null", measuredSat: "null",
		},
		{
			name: "not declared", cmp: posixshm.SizeCompare{State: posixshm.SizeNotDeclared},
			state: "not-declared", declaredKind: "null", declaredReason: "no size= is declared", measuredKind: "null", measuredSat: "null",
		},
		{
			name: "not tmpfs", cmp: posixshm.SizeCompare{State: posixshm.SizeNotTmpfs, Fstype: "ext4"},
			state: "not-tmpfs", declaredKind: "null", declaredReason: "not tmpfs", measuredKind: "null", measuredSat: "null",
		},
		{
			name: "mount unknown", cmp: posixshm.SizeCompare{State: posixshm.SizeMountUnknown},
			state: "mount-unknown", declaredKind: "null", declaredReason: "mount is unknown", measuredKind: "null", measuredSat: "null",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := Build(Input{Posix: posixshm.Report{Compare: tc.cmp}})
			_, m := encodeDecode(t, doc)
			sc := object(t, object(t, object(t, m, "posix"), "mount"), "size_compare")
			wantString(t, sc, "state", tc.state)
			wantString(t, sc, "fstype", tc.cmp.Fstype)
			wantString(t, sc, "declared_text", tc.cmp.DeclaredText)
			switch tc.declaredKind {
			case "known":
				wrapperNumber(t, sc, "declared_bytes", tc.declared)
			case "null":
				wrapperNull(t, sc, "declared_bytes", tc.declaredReason)
			}
			switch tc.measuredKind {
			case "known":
				wrapperNumber(t, sc, "measured_total_bytes", tc.measured)
			case "null":
				val, reason := assertWrapper(t, sc, "measured_total_bytes")
				if val != nil || reason == "" {
					t.Errorf("measured_total_bytes = %v, reason %q; want null with reason", val, reason)
				}
			}
			switch tc.measuredSat {
			case "known-false":
				wrapperBool(t, sc, "measured_total_saturated", false)
			case "known-true":
				wrapperBool(t, sc, "measured_total_saturated", true)
			default:
				val, reason := assertWrapper(t, sc, "measured_total_saturated")
				if val != nil || reason == "" {
					t.Errorf("measured_total_saturated = %v, reason %q; want null with reason", val, reason)
				}
			}
		})
	}

	// The unconvertible reason names the declared text.
	doc := Build(Input{Posix: posixshm.Report{Compare: posixshm.SizeCompare{State: posixshm.SizeUnconvertible, DeclaredText: "lots"}}})
	_, m := encodeDecode(t, doc)
	sc := object(t, object(t, object(t, m, "posix"), "mount"), "size_compare")
	wrapperNull(t, sc, "declared_bytes", "lots")
}

func TestPosixMountUnknownShapes(t *testing.T) {
	t.Run("parse failure", func(t *testing.T) {
		doc := Build(Input{Posix: posixshm.Report{
			DevShm:  "/dev/shm",
			Mount:   tmpfs.Mount{Found: true, Reason: "line has no separator"},
			Compare: posixshm.SizeCompare{State: posixshm.SizeMountUnknown},
		}})
		_, m := encodeDecode(t, doc)
		pm := object(t, object(t, m, "posix"), "mount")
		wantBool(t, pm, "mountinfo_known", true)
		wantString(t, pm, "reason", "line has no separator")
		wantBool(t, pm, "found", false)
		wantString(t, pm, "mount_point", "")
	})

	t.Run("unreadable mountinfo", func(t *testing.T) {
		doc := Build(Input{Posix: posixshm.Report{
			DevShm:   "/dev/shm",
			MountErr: "open mountinfo: permission denied",
			Compare:  posixshm.SizeCompare{State: posixshm.SizeMountUnknown},
		}})
		_, m := encodeDecode(t, doc)
		pm := object(t, object(t, m, "posix"), "mount")
		wantBool(t, pm, "mountinfo_known", false)
		wantString(t, pm, "reason", "open mountinfo: permission denied")
		wantBool(t, pm, "found", false)
	})
}

func TestPosixCapacityAndDirectory(t *testing.T) {
	t.Run("known capacity and empty directory", func(t *testing.T) {
		in := measuredEmptyInput()
		in.Posix.Stat.InodesUsed = 10
		doc := Build(in)
		_, m := encodeDecode(t, doc)
		pos := object(t, m, "posix")
		capj := object(t, pos, "capacity")
		wantBool(t, capj, "known", true)
		wrapperNumber(t, capj, "inodes_used", "10")
		dir := object(t, pos, "directory")
		wantBool(t, dir, "known", true)
		wrapperNumber(t, dir, "files", "0")
		wrapperBool(t, dir, "bytes_saturated", false)
		wantString(t, dir, "disclosure", posixshm.EntriesDisclosure)
	})

	t.Run("unknown directory keeps disclosure", func(t *testing.T) {
		doc := Build(Input{Posix: posixshm.Report{Entries: posixshm.Entries{Reason: ""}}})
		_, m := encodeDecode(t, doc)
		dir := object(t, object(t, m, "posix"), "directory")
		wantBool(t, dir, "known", false)
		wantString(t, dir, "reason", "reason not recorded")
		wantString(t, dir, "disclosure", posixshm.EntriesDisclosure)
		for _, k := range []string{"files", "symlinks", "directories", "other", "bytes"} {
			wrapperNull(t, dir, k, "reason not recorded")
		}
		wrapperNull(t, dir, "bytes_saturated", "reason not recorded")
	})

	t.Run("saturated capacity", func(t *testing.T) {
		doc := Build(Input{Posix: posixshm.Report{Stat: posixshm.FSStat{
			Known: true, Bsize: 4096, Total: 1<<64 - 1, TotalSat: true, Used: 1<<64 - 1, UsedSat: true, Avail: 1<<64 - 1, AvailSat: true,
		}}})
		_, m := encodeDecode(t, doc)
		capj := object(t, object(t, m, "posix"), "capacity")
		wrapperNumber(t, capj, "total_bytes", "18446744073709551615")
		wrapperBool(t, capj, "total_saturated", true)
		wrapperBool(t, capj, "used_saturated", true)
		wrapperBool(t, capj, "avail_saturated", true)
	})
}

func TestFilesSectionMapping(t *testing.T) {
	r := shmfiles.Report{
		DevShm:         "/dev/shm",
		PageSize:       4096,
		PagesKnown:     true,
		EntriesKnown:   true,
		ScanIncomplete: true,
		Scan: procfs.FileScan{
			FDs:           []procfs.FDLink{{PID: 7, FD: 4, Target: "/dev/shm/a"}},
			Maps:          []procfs.MapRef{{PID: 7, Path: "/dev/shm/a"}, {PID: 9, Path: "/dev/shm/gone (deleted)"}},
			ProcsSeen:     10,
			ProcsScanned:  9,
			ProcsVanished: 1,
			FDDirsGone:    1,
			FDsSeen:       5,
			FDsVanished:   1,
			Gaps:          []procfs.ScanGap{{PID: 42, Stage: "maps", Reason: "permission denied"}},
			BudgetHit:     "max fds reached",
		},
		Files: []shmfiles.File{
			{
				Dev: 55, Ino: 100, Named: true, Path: "/dev/shm/a",
				UID: 1000, UIDKnown: true, Size: 100, SizeKnown: true,
				Nlink: 1, NlinkKnown: true, PageUpper: 4096, PageSat: false, PageKnown: true,
				Instances: []shmfiles.Instance{
					{PID: 7, Kind: shmfiles.SourceFD, FD: 4},
					{PID: 7, Kind: shmfiles.SourceMap},
				},
				Holders: []int{7},
			},
			{
				Dev: 55, Ino: 200, Named: true, Path: "/dev/shm/b",
				UID: 1001, UIDKnown: true, Size: 0, SizeKnown: true,
				Nlink: 1, NlinkKnown: true, PageUpper: 0, PageSat: false, PageKnown: true,
			},
			{
				Dev: 55, Ino: 300, Named: false, Path: "/dev/shm/gone (deleted)",
				Instances: []shmfiles.Instance{{PID: 9, Kind: shmfiles.SourceMap}},
				Holders:   []int{9},
			},
		},
		Named:    shmfiles.Tally{Count: 2, Bytes: 100, Pages: 4096, PagesSat: true},
		Unlinked: shmfiles.Tally{Count: 1, Bytes: 0, BytesSat: true},
		Total:    shmfiles.Tally{Count: 3, Bytes: 100, BytesSat: true, Pages: 4096, PagesSat: true},
		UIDRows: []shmfiles.UIDRow{
			{UID: 1000, Files: 1, Named: 1, Bytes: 100, Pages: 4096, PagesSat: true},
			{UID: 1001, Files: 1, Named: 1, Bytes: 0, Pages: 0},
		},
		UnknownUIDCount:  1,
		UnknownSizeCount: 1,
		StatUsed:         8192,
		StatUsedKnown:    true,
		Accounted:        4096,
		AccountedSat:     true,
		UnaccountedKnown: false,
		UnaccountedNote:  "statfs used or the page upper bound is saturated at 2^64-1, so the difference cannot be computed",
		Problems:         []string{"file scan maps pid 42: permission denied"},
	}
	doc := Build(Input{Files: r})
	data, m := encodeDecode(t, doc)

	files := object(t, m, "files")
	wantString(t, files, "devshm", "/dev/shm")
	wrapperNumber(t, files, "page_size_bytes", "4096")
	wantBool(t, files, "pages_known", true)
	wantBool(t, files, "entries_known", true)
	wantString(t, files, "entries_reason", "")
	wantBool(t, files, "scan_incomplete", true)

	scan := object(t, files, "scan")
	wantNumber(t, scan, "processes_scanned", "9")
	wantNumber(t, scan, "processes_seen", "10")
	wantNumber(t, scan, "fds_examined", "5")
	wantNumber(t, scan, "devshm_fd_links", "1")
	wantNumber(t, scan, "devshm_mappings", "2")
	wantNumber(t, scan, "vanished_churn", "3")
	wantString(t, scan, "budget_hit", "max fds reached")
	gaps := array(t, scan, "gaps")
	if len(gaps) != 1 {
		t.Fatalf("gaps len = %d, want 1", len(gaps))
	}
	gap := gaps[0].(map[string]any)
	wantNumber(t, gap, "pid", "42")
	wantString(t, gap, "stage", "maps")
	wantString(t, gap, "reason", "permission denied")

	named := object(t, files, "named")
	wantNumber(t, named, "files", "2")
	wantNumber(t, named, "bytes", "100")
	wantBool(t, named, "bytes_saturated", false)
	wrapperNumber(t, named, "page_upper_bound_bytes", "4096")
	wrapperBool(t, named, "page_upper_bound_saturated", true)

	unlinked := object(t, files, "unlinked")
	wantNumber(t, unlinked, "files", "1")
	wantNumber(t, unlinked, "bytes", "0")
	wantBool(t, unlinked, "bytes_saturated", true)
	wrapperNumber(t, unlinked, "page_upper_bound_bytes", "0")
	wrapperBool(t, unlinked, "page_upper_bound_saturated", false)
	wantBool(t, files, "unlinked_lower_bound", true)

	total := object(t, files, "total")
	wantNumber(t, total, "files", "3")
	wantNumber(t, total, "bytes", "100")
	wantBool(t, total, "bytes_saturated", true)
	wrapperNumber(t, total, "page_upper_bound_bytes", "4096")
	wrapperBool(t, total, "page_upper_bound_saturated", true)

	fj := array(t, files, "files")
	if len(fj) != 3 {
		t.Fatalf("files len = %d, want 3", len(fj))
	}
	f0 := fj[0].(map[string]any)
	wantNumber(t, f0, "dev", "55")
	wantNumber(t, f0, "inode", "100")
	wantBool(t, f0, "named", true)
	wantString(t, f0, "path", "/dev/shm/a")
	wrapperNumber(t, f0, "uid", "1000")
	wrapperNumber(t, f0, "size_bytes", "100")
	wrapperNumber(t, f0, "nlink", "1")
	wantBool(t, f0, "hardlink", false)
	wrapperNumber(t, f0, "page_upper_bound_bytes", "4096")
	wrapperBool(t, f0, "page_upper_bound_saturated", false)
	inst := array(t, f0, "instances")
	if len(inst) != 2 {
		t.Fatalf("instances len = %d, want 2", len(inst))
	}
	i0 := inst[0].(map[string]any)
	wantNumber(t, i0, "pid", "7")
	wantString(t, i0, "kind", "fd")
	wrapperNumber(t, i0, "fd", "4")
	i1 := inst[1].(map[string]any)
	wantNumber(t, i1, "pid", "7")
	wantString(t, i1, "kind", "map")
	wrapperNull(t, i1, "fd", "mapping is not a descriptor")
	h0 := array(t, f0, "holders")
	if len(h0) != 1 || h0[0].(json.Number).String() != "7" {
		t.Errorf("f0 holders = %v, want [7]", h0)
	}

	f1 := fj[1].(map[string]any)
	wrapperNumber(t, f1, "uid", "1001")
	wrapperNumber(t, f1, "size_bytes", "0")
	wrapperNumber(t, f1, "page_upper_bound_bytes", "0")
	if inst := array(t, f1, "instances"); len(inst) != 0 {
		t.Errorf("f1 instances = %v, want []", inst)
	}
	if h := array(t, f1, "holders"); len(h) != 0 {
		t.Errorf("f1 holders = %v, want []", h)
	}

	f2 := fj[2].(map[string]any)
	wantBool(t, f2, "named", false)
	wrapperNull(t, f2, "uid", "seen only in maps")
	wrapperNull(t, f2, "size_bytes", "seen only in maps")
	wrapperNull(t, f2, "nlink", "seen only in maps")
	wrapperNull(t, f2, "page_upper_bound_bytes", "seen only in maps")
	wrapperNull(t, f2, "page_upper_bound_saturated", "seen only in maps")
	inst2 := array(t, f2, "instances")
	if len(inst2) != 1 {
		t.Fatalf("f2 instances len = %d, want 1", len(inst2))
	}
	wrapperNull(t, inst2[0].(map[string]any), "fd", "mapping is not a descriptor")

	uidRows := array(t, files, "by_uid")
	if len(uidRows) != 2 {
		t.Fatalf("by_uid len = %d, want 2", len(uidRows))
	}
	u0 := uidRows[0].(map[string]any)
	wantNumber(t, u0, "uid", "1000")
	wantNumber(t, u0, "files", "1")
	wantNumber(t, u0, "named", "1")
	wantNumber(t, u0, "unlinked", "0")
	wantNumber(t, u0, "bytes", "100")
	wantBool(t, u0, "bytes_saturated", false)
	wrapperNumber(t, u0, "page_upper_bound_bytes", "4096")
	wrapperBool(t, u0, "page_upper_bound_saturated", true)
	u1 := uidRows[1].(map[string]any)
	wrapperNumber(t, u1, "page_upper_bound_bytes", "0")
	wrapperBool(t, u1, "page_upper_bound_saturated", false)

	wantNumber(t, files, "unknown_uid_count", "1")
	wantNumber(t, files, "unknown_size_count", "1")

	ua := object(t, files, "unaccounted")
	wantBool(t, ua, "known", false)
	wantString(t, ua, "reason", "statfs used or the page upper bound is saturated at 2^64-1, so the difference cannot be computed")
	wrapperNumber(t, ua, "statfs_used_bytes", "8192")
	wrapperBool(t, ua, "statfs_used_saturated", false)
	wrapperNumber(t, ua, "page_upper_bound_bytes", "4096")
	wrapperBool(t, ua, "page_upper_bound_saturated", true)
	wrapperNull(t, ua, "unaccounted_bytes", "saturated at 2^64-1")
	wrapperNull(t, ua, "exceeds", "saturated at 2^64-1")
	wrapperNull(t, ua, "exceeds_by_bytes", "saturated at 2^64-1")

	inc := array(t, m, "incomplete")
	if len(inc) != 1 || inc[0] != "file scan maps pid 42: permission denied" {
		t.Errorf("incomplete = %v", inc)
	}
	if !bytes.Contains(data, []byte(`"incomplete": [`)) {
		t.Error("incomplete array missing from encoded JSON")
	}
}

func TestFilesUnaccountedBranches(t *testing.T) {
	uaOf := func(t *testing.T, r shmfiles.Report) map[string]any {
		t.Helper()
		_, m := encodeDecode(t, Build(Input{Files: r}))
		return object(t, object(t, m, "files"), "unaccounted")
	}

	t.Run("ordinary difference", func(t *testing.T) {
		ua := uaOf(t, shmfiles.Report{
			EntriesKnown: true, PagesKnown: true, PageSize: 4096,
			StatUsed: 5000, StatUsedKnown: true,
			Accounted: 4096, UnaccountedKnown: true, Unaccounted: 904,
		})
		wantBool(t, ua, "known", true)
		wantString(t, ua, "reason", "")
		wrapperNumber(t, ua, "statfs_used_bytes", "5000")
		wrapperNumber(t, ua, "page_upper_bound_bytes", "4096")
		wrapperNumber(t, ua, "unaccounted_bytes", "904")
		wrapperBool(t, ua, "exceeds", false)
		wrapperNull(t, ua, "exceeds_by_bytes", "does not exceed")
	})

	t.Run("page upper bound exceeds statfs used", func(t *testing.T) {
		ua := uaOf(t, shmfiles.Report{
			EntriesKnown: true, PagesKnown: true, PageSize: 4096,
			StatUsed: 3000, StatUsedKnown: true,
			Accounted: 4096, UnaccountedKnown: true, Exceeds: true, ExceedsBy: 1096,
		})
		wantBool(t, ua, "known", true)
		wrapperNull(t, ua, "unaccounted_bytes", "exceeds statfs used")
		wrapperBool(t, ua, "exceeds", true)
		wrapperNumber(t, ua, "exceeds_by_bytes", "1096")
	})

	t.Run("statfs used unknown", func(t *testing.T) {
		ua := uaOf(t, shmfiles.Report{
			EntriesKnown: true, PagesKnown: true, PageSize: 4096,
			Accounted: 4096, StatUsedKnown: false, UnaccountedKnown: false,
			UnaccountedNote: "statfs used is unknown",
		})
		wantBool(t, ua, "known", false)
		wantString(t, ua, "reason", "statfs used is unknown")
		wrapperNull(t, ua, "statfs_used_bytes", "statfs used is unknown")
		wrapperNull(t, ua, "statfs_used_saturated", "statfs used is unknown")
		wrapperNumber(t, ua, "page_upper_bound_bytes", "4096")
		wrapperNull(t, ua, "unaccounted_bytes", "statfs used is unknown")
		wrapperNull(t, ua, "exceeds", "statfs used is unknown")
		wrapperNull(t, ua, "exceeds_by_bytes", "statfs used is unknown")
	})
}

func TestFilesUnknownPageSizeAndListing(t *testing.T) {
	t.Run("page size unknown", func(t *testing.T) {
		r := shmfiles.Report{
			DevShm: "/dev/shm", PagesKnown: false, EntriesKnown: true,
			Named:    shmfiles.Tally{Count: 1, Bytes: 10},
			Unlinked: shmfiles.Tally{Count: 0},
			Total:    shmfiles.Tally{Count: 1, Bytes: 10},
			Files: []shmfiles.File{{
				Dev: 1, Ino: 2, Named: true, Path: "/dev/shm/x",
				UID: 5, UIDKnown: true, Size: 10, SizeKnown: true,
				Nlink: 1, NlinkKnown: true, PageKnown: false,
			}},
			UIDRows:  []shmfiles.UIDRow{{UID: 5, Files: 1, Named: 1, Bytes: 10}},
			StatUsed: 100, StatUsedKnown: true,
			UnaccountedKnown: false,
			UnaccountedNote:  "page size is unknown, so page upper bounds cannot be computed",
		}
		_, m := encodeDecode(t, Build(Input{Files: r}))
		files := object(t, m, "files")
		wrapperNull(t, files, "page_size_bytes", "page size is not known")
		wantBool(t, files, "pages_known", false)
		for _, name := range []string{"named", "unlinked", "total"} {
			tal := object(t, files, name)
			wrapperNull(t, tal, "page_upper_bound_bytes", "page size is not known")
			wrapperNull(t, tal, "page_upper_bound_saturated", "page size is not known")
		}
		f0 := array(t, files, "files")[0].(map[string]any)
		wrapperNull(t, f0, "page_upper_bound_bytes", "page size is not known")
		wrapperNull(t, f0, "page_upper_bound_saturated", "page size is not known")
		u0 := array(t, files, "by_uid")[0].(map[string]any)
		wrapperNull(t, u0, "page_upper_bound_bytes", "page size is not known")
		wrapperNull(t, u0, "page_upper_bound_saturated", "page size is not known")
		ua := object(t, files, "unaccounted")
		wrapperNull(t, ua, "page_upper_bound_bytes", "page size is not known")
		wrapperNull(t, ua, "unaccounted_bytes", "page size is unknown")
		wantString(t, ua, "reason", "page size is unknown, so page upper bounds cannot be computed")
	})

	t.Run("directory listing unknown", func(t *testing.T) {
		r := shmfiles.Report{
			DevShm: "/dev/shm", PageSize: 4096, PagesKnown: true,
			EntriesKnown: false, EntriesReason: "readdir /dev/shm: permission denied",
			Named:    shmfiles.Tally{Count: 9},
			Unlinked: shmfiles.Tally{Count: 0},
			Total:    shmfiles.Tally{Count: 9},
			StatUsed: 100, StatUsedKnown: true,
			UnaccountedKnown: false,
			UnaccountedNote:  "the directory listing is unknown, so the file ledger is incomplete",
		}
		_, m := encodeDecode(t, Build(Input{Files: r}))
		files := object(t, m, "files")
		wantBool(t, files, "entries_known", false)
		wantString(t, files, "entries_reason", "readdir /dev/shm: permission denied")
		assertNull(t, files, "named")
		assertNull(t, files, "total")
		if arr := array(t, files, "files"); len(arr) != 0 {
			t.Errorf("files = %v, want []", arr)
		}
		ua := object(t, files, "unaccounted")
		wrapperNull(t, ua, "page_upper_bound_bytes", "directory listing is unknown")
		wrapperNull(t, ua, "unaccounted_bytes", "directory listing is unknown")
		wantString(t, ua, "reason", "the directory listing is unknown, so the file ledger is incomplete")
	})
}

func TestWantAndProbe(t *testing.T) {
	t.Run("want absent is null", func(t *testing.T) {
		doc := Build(measuredEmptyInput())
		data, m := encodeDecode(t, doc)
		assertNull(t, m, "want")
		if doc.Want != nil {
			t.Error("Build fabricated a want section without -want")
		}
		for _, needle := range []string{`"fits"`, `"blocked"`, `"granted"`, `"probe"`} {
			if bytes.Contains(data, []byte(needle)) {
				t.Errorf("unrequested document contains %s", needle)
			}
		}
	})

	t.Run("verdicts with reasons", func(t *testing.T) {
		in := measuredEmptyInput()
		in.Want = &want.Result{
			Bytes: 4096,
			SysV:  want.Verdict{State: want.Fits, Summary: "shmmax 4096 bytes, shmall room 4096 bytes, segments 0 of 4 used"},
			Posix: want.Verdict{
				State: want.Blocked,
				Reasons: []want.Reason{{
					Code: want.CodeAvail, Shortfall: 1024,
					Text: "statfs avail is 3072 bytes, less than the requested 4096 bytes (short by 1024 bytes)",
				}},
				Note: "the mount declares size=8k = 8192 bytes; size= is a declared value, not a hard ceiling, and does not change this verdict",
			},
		}
		_, m := encodeDecode(t, Build(in))
		w := object(t, m, "want")
		wantNumber(t, w, "bytes", "4096")
		sv := object(t, w, "sysv")
		wantString(t, sv, "state", "fits")
		wantString(t, sv, "summary", "shmmax 4096 bytes, shmall room 4096 bytes, segments 0 of 4 used")
		wantString(t, sv, "note", "")
		if r := array(t, sv, "reasons"); len(r) != 0 {
			t.Errorf("fits reasons = %v, want []", r)
		}
		pv := object(t, w, "posix")
		wantString(t, pv, "state", "blocked")
		wantString(t, pv, "summary", "")
		wantString(t, pv, "note", "the mount declares size=8k = 8192 bytes; size= is a declared value, not a hard ceiling, and does not change this verdict")
		reasons := array(t, pv, "reasons")
		if len(reasons) != 1 {
			t.Fatalf("posix reasons len = %d, want 1", len(reasons))
		}
		rs := reasons[0].(map[string]any)
		wantString(t, rs, "code", "avail")
		wrapperNumber(t, rs, "shortfall", "1024")
		wantString(t, rs, "text", "statfs avail is 3072 bytes, less than the requested 4096 bytes (short by 1024 bytes)")
		assertNull(t, w, "probe")
	})

	t.Run("unknown reason has no shortfall", func(t *testing.T) {
		in := measuredEmptyInput()
		in.Want = &want.Result{
			Bytes: 1,
			SysV:  want.Verdict{State: want.Fits, Summary: "ok"},
			Posix: want.Verdict{
				State:   want.Unknown,
				Reasons: []want.Reason{{Code: want.CodeStatfs, Text: "statfs is unknown: permission denied"}},
			},
		}
		_, m := encodeDecode(t, Build(in))
		w := object(t, m, "want")
		pv := object(t, w, "posix")
		wantString(t, pv, "state", "unknown")
		reasons := array(t, pv, "reasons")
		if len(reasons) != 1 {
			t.Fatalf("reasons len = %d, want 1", len(reasons))
		}
		rs := reasons[0].(map[string]any)
		wantString(t, rs, "code", "statfs")
		wrapperNull(t, rs, "shortfall", "no shortfall")
		wantString(t, rs, "text", "statfs is unknown: permission denied")
	})
}

func probeBaseResult() want.Result {
	return want.Result{
		Bytes: 4096,
		SysV:  want.Verdict{State: want.Fits, Summary: "shmmax 4096 bytes, shmall room 4096 bytes, segments 0 of 4 used"},
		Posix: want.Verdict{
			State:   want.Unknown,
			Reasons: []want.Reason{{Code: want.CodeStatfs, Text: "statfs is unknown: permission denied"}},
		},
	}
}

func TestProbeEvidenceMapping(t *testing.T) {
	res := probeBaseResult()
	applied := probe.Apply(res,
		procfs.ProbeAttempt{
			Supported: true, Allocated: true,
			Action: "created and removed a System V segment of 4096 bytes (shmid 5)",
			Detail: "the probe segment is not listed after cleanup",
		},
		procfs.ProbeAttempt{
			Supported: true,
			Action:    "create one 4096-byte file and write one page",
			Err:       syscall.ENOSPC,
		},
	)
	if applied.HasProblem() {
		t.Fatalf("probe unexpectedly reported a problem: %v", applied.Problems())
	}

	in := measuredEmptyInput()
	in.Want = &applied.After
	in.Probe = &applied
	doc := Build(in)
	_, m := encodeDecode(t, doc)

	w := object(t, m, "want")
	wantNumber(t, w, "bytes", "4096")

	// The granted System V probe left fits untouched; the refusal turned the
	// unknown POSIX verdict blocked.
	sv := object(t, w, "sysv")
	wantString(t, sv, "state", "fits")
	pv := object(t, w, "posix")
	wantString(t, pv, "state", "blocked")
	reasons := array(t, pv, "reasons")
	if len(reasons) != 2 {
		t.Fatalf("posix reasons len = %d, want 2 (probe refusal, then static reason)", len(reasons))
	}
	r0 := reasons[0].(map[string]any)
	wantString(t, r0, "code", "probe-refused")
	wrapperNull(t, r0, "shortfall", "no shortfall")
	r1 := reasons[1].(map[string]any)
	wantString(t, r1, "code", "statfs")

	pr := object(t, w, "probe")
	ps := object(t, pr, "sysv")
	wantString(t, ps, "evidence", "granted")
	wantString(t, ps, "verdict_before", "fits")
	wantString(t, ps, "action", "created and removed a System V segment of 4096 bytes (shmid 5)")
	wantString(t, ps, "detail", "the probe segment is not listed after cleanup")
	wantString(t, ps, "effect", "the verdict is unchanged (fits); a granted probe never makes a verdict more optimistic")
	wantString(t, ps, "problem", "")
	pp := object(t, pr, "posix")
	wantString(t, pp, "evidence", "refused")
	wantString(t, pp, "verdict_before", "unknown")
	wantString(t, pp, "action", "create one 4096-byte file and write one page")
	wantString(t, pp, "effect", "the verdict becomes blocked (was unknown)")
	wantString(t, pp, "problem", "")
	if !strings.Contains(pp["detail"].(string), "ENOSPC") {
		t.Errorf("posix probe detail = %q, want the ENOSPC refusal", pp["detail"])
	}
	if inc := array(t, m, "incomplete"); len(inc) != 0 {
		t.Errorf("incomplete = %v, want [] for a clean probe", inc)
	}
}

func TestProbeNoEvidenceAndCleanupProblem(t *testing.T) {
	res := probeBaseResult()
	applied := probe.Apply(res,
		procfs.ProbeAttempt{
			Supported: false,
			Why:       "probing is not supported on this platform",
			Action:    "create a System V segment",
		},
		procfs.ProbeAttempt{
			Supported: true,
			Action:    "create one 4096-byte file in /dev/shm and write one page",
			Problem:   "cleanup failed: the probe file is still listed",
		},
	)
	if !applied.HasProblem() {
		t.Fatal("a cleanup failure must mark the probe result as a problem")
	}
	if got, want := applied.Problems(), []string{"probe (posix): cleanup failed: the probe file is still listed"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Problems() = %v, want %v", got, want)
	}

	in := measuredEmptyInput()
	in.Want = &applied.After
	in.Probe = &applied
	doc := Build(in)
	_, m := encodeDecode(t, doc)

	w := object(t, m, "want")
	pr := object(t, w, "probe")
	ps := object(t, pr, "sysv")
	wantString(t, ps, "evidence", "no-evidence")
	wantString(t, ps, "verdict_before", "fits")
	wantString(t, ps, "problem", "")
	if !strings.Contains(ps["detail"].(string), "probing is not supported on this platform") {
		t.Errorf("sysv probe detail = %q, want the unsupported explanation", ps["detail"])
	}
	wantString(t, ps, "effect", "the verdict is unchanged (fits)")
	pp := object(t, pr, "posix")
	wantString(t, pp, "evidence", "no-evidence")
	wantString(t, pp, "verdict_before", "unknown")
	wantString(t, pp, "problem", "cleanup failed: the probe file is still listed")
	if !strings.Contains(pp["detail"].(string), "cleanup or verification failed: cleanup failed: the probe file is still listed") {
		t.Errorf("posix probe detail = %q, want the cleanup failure", pp["detail"])
	}
	inc := array(t, m, "incomplete")
	if len(inc) != 1 || inc[0] != "probe (posix): cleanup failed: the probe file is still listed" {
		t.Errorf("incomplete = %v, want only the probe cleanup problem", inc)
	}

	// The three evidence values are distinct strings and are never collapsed.
	granted := probeBaseResult()
	g := probe.Apply(granted, procfs.ProbeAttempt{Supported: true, Allocated: true, Action: "a"}, procfs.ProbeAttempt{Supported: true, Allocated: true, Action: "p"})
	r := probe.Apply(granted, procfs.ProbeAttempt{Supported: true, Err: syscall.ENOSPC, Action: "a"}, procfs.ProbeAttempt{Supported: true, Err: syscall.ENOSPC, Action: "p"})
	ev := []string{g.SysV.Evidence, r.SysV.Evidence, applied.SysV.Evidence}
	if ev[0] == ev[1] || ev[1] == ev[2] || ev[0] == ev[2] {
		t.Errorf("evidence values collapsed: %v", ev)
	}
	if ev[0] != "granted" || ev[1] != "refused" || ev[2] != "no-evidence" {
		t.Errorf("evidence values = %v, want granted / refused / no-evidence", ev)
	}
}

func TestProbeIgnoredWithoutWant(t *testing.T) {
	applied := probe.Apply(probeBaseResult(),
		procfs.ProbeAttempt{Supported: true, Allocated: true, Action: "a"},
		procfs.ProbeAttempt{Supported: true, Allocated: true, Action: "p"})
	in := measuredEmptyInput()
	in.Probe = &applied // no Want: probe evidence belongs to a want verdict
	doc := Build(in)
	data, m := encodeDecode(t, doc)
	assertNull(t, m, "want")
	if bytes.Contains(data, []byte(`"probe"`)) {
		t.Error("probe evidence leaked into a document without a want section")
	}
}

func TestIncompleteOrder(t *testing.T) {
	in := measuredEmptyInput()
	in.Ledger.Problems = []string{"ledger a", "ledger b"}
	in.SemMsg.Problems = []string{"sem a"}
	in.Posix.Problems = []string{"posix a"}
	in.Files.Problems = []string{"files a"}
	applied := probe.Apply(probeBaseResult(),
		procfs.ProbeAttempt{Supported: true, Allocated: true, Action: "a"},
		procfs.ProbeAttempt{Supported: true, Action: "p", Problem: "cleanup failed"})
	in.Want = &applied.After
	in.Probe = &applied

	doc := Build(in)
	wantInc := []string{"ledger a", "ledger b", "sem a", "posix a", "files a", "probe (posix): cleanup failed"}
	if !reflect.DeepEqual(doc.Incomplete, wantInc) {
		t.Fatalf("doc.Incomplete = %v, want %v", doc.Incomplete, wantInc)
	}
	_, m := encodeDecode(t, doc)
	inc := array(t, m, "incomplete")
	if len(inc) != len(wantInc) {
		t.Fatalf("encoded incomplete = %v, want %v", inc, wantInc)
	}
	for i, s := range wantInc {
		if inc[i] != s {
			t.Errorf("encoded incomplete[%d] = %v, want %q", i, inc[i], s)
		}
	}
}

func TestEncodeFixedShapeAndStability(t *testing.T) {
	in := measuredEmptyInput()
	in.Posix.DevShm = "/dev/shm<a&b>"
	doc := Build(in)
	data := encodeDoc(t, doc)

	if !json.Valid(data) {
		t.Fatal("encoded bytes are not valid JSON")
	}
	if bytes.Contains(data, []byte("\r")) {
		t.Error("encoded output contains a carriage return")
	}
	if !bytes.HasSuffix(data, []byte("}\n")) || bytes.HasSuffix(data, []byte("}\n\n")) {
		t.Errorf("encoded output must end with exactly one newline, got tail %q", data[len(data)-4:])
	}
	again := encodeDoc(t, Build(in))
	if !bytes.Equal(data, again) {
		t.Error("two encodings of the same report differ")
	}

	// Two-space indentation and exact wrapper layout.
	for _, want := range []string{
		"{\n  \"schema_version\": 1,\n  \"limits\": {\n    \"shmmax_bytes\": {\n      \"value\": 4096,\n      \"reason\": \"\"\n    },",
		"\n          \"value\": null,\n          \"reason\": \"no size= is declared in the mount options\"\n",
	} {
		if !bytes.Contains(data, []byte(want)) {
			t.Errorf("encoded output does not contain expected fixed layout %q", want)
		}
	}

	// Top-level field order is the text section order.
	order := []string{"schema_version", "limits", "environment", "ledger", "maps", "sem", "msg", "posix", "files", "want", "incomplete"}
	last := -1
	for _, key := range order {
		needle := "\n  \"" + key + "\":"
		idx := bytes.Index(data, []byte(needle))
		if idx < 0 {
			t.Fatalf("top-level key %q missing or not at two-space depth", key)
		}
		if idx <= last {
			t.Errorf("top-level key %q is out of order", key)
		}
		last = idx
	}

	// HTML escaping is off: the path is emitted verbatim.
	if !bytes.Contains(data, []byte(`"devshm": "/dev/shm<a&b>"`)) {
		t.Error("devshm path was HTML-escaped or rewritten")
	}
	if bytes.Contains(data, []byte(`\u003c`)) || bytes.Contains(data, []byte(`\u0026`)) || bytes.Contains(data, []byte(`\u003e`)) {
		t.Error("encoded output contains HTML escapes")
	}

	if len(doc.Incomplete) != 0 || doc.Incomplete == nil {
		t.Errorf("Incomplete = %#v, want a non-nil empty slice", doc.Incomplete)
	}
}

func TestEncodeRoundTripStable(t *testing.T) {
	in := measuredEmptyInput()
	applied := probe.Apply(probeBaseResult(),
		procfs.ProbeAttempt{Supported: true, Allocated: true, Action: "a", Detail: "d"},
		procfs.ProbeAttempt{Supported: true, Err: syscall.ENOSPC, Action: "p"})
	in.Want = &applied.After
	in.Probe = &applied
	// Add an unknown field so nulls round-trip through the strict wrapper
	// unmarshaler as well.
	in.Files.StatUsedKnown = false
	in.Files.UnaccountedKnown = false
	in.Files.UnaccountedNote = "statfs used is unknown"
	doc := Build(in)

	first := encodeDoc(t, doc)
	var back Document
	if err := json.Unmarshal(first, &back); err != nil {
		t.Fatalf("encoded document does not unmarshal into Document: %v", err)
	}
	second := encodeDoc(t, back)
	if !bytes.Equal(first, second) {
		t.Errorf("document changed across an encode/unmarshal/encode round trip\nfirst:\n%s\nsecond:\n%s", first, second)
	}
}

func TestBuildCopiesInputSlices(t *testing.T) {
	lim := limits.Shm{
		MaxBytes:    limits.Quantity{Known: true, Value: 4096},
		TotalPages:  limits.Quantity{Known: true, Value: 1},
		MaxSegments: limits.Quantity{Known: true, Value: 4},
		PageSize:    4096,
	}
	holders := []int{10, 20}
	refPIDs := []int{30}
	in := measuredEmptyInput()
	in.Ledger.Limits = lim
	in.Ledger.Rows = []ledger.SegmentRow{{
		Segment:    sysvipc.Segment{Key: 1, ShmID: 1, Mode: 0o600, Size: 4096, NAttch: 2},
		Attributed: true, Holders: holders,
	}}
	in.Ledger.Totals = ledger.Totals{Segments: 1, Attached: 1, Bytes: 4096, AttachedBytes: 4096}
	in.Ledger.Maps = ledger.MapSummary{
		ProcsSeen: 1, ProcsRead: 1,
		PrivateHolders: []int{40},
		RemovedRefs:    []ledger.RemovedRef{{Key: 77, PIDs: refPIDs, Mappings: 1}},
	}
	doc := Build(in)
	data := encodeDoc(t, doc)

	holders[0] = 999
	refPIDs[0] = 888
	in.Ledger.Maps.PrivateHolders[0] = 777
	if bytes.Contains(data, []byte("999")) || bytes.Contains(data, []byte("888")) || bytes.Contains(data, []byte("777")) {
		t.Error("Build kept a reference to an input slice instead of copying it")
	}

	// The encoded document still carries the original values.
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("decode: %v", err)
	}
	row := array(t, object(t, m, "ledger"), "rows")[0].(map[string]any)
	hs := array(t, row, "holders")
	if len(hs) != 2 || hs[0].(json.Number).String() != "10" {
		t.Errorf("holders = %v, want [10 20]", hs)
	}
}

func TestAllowedSets(t *testing.T) {
	sets := []struct {
		name string
		got  []string
		want []string
	}{
		{"IPCNSState", IPCNSState("").Allowed(), []string{"same-as-pid-one", "different", "unknown"}},
		{"DevShmState", DevShmState("").Allowed(), []string{"found", "not-found", "unknown"}},
		{"UserNSState", UserNSState("").Allowed(), []string{"trivial", "non-trivial", "unknown"}},
		{"SizeState", SizeState("").Allowed(), []string{"mount-unknown", "not-tmpfs", "not-declared", "unconvertible", "stat-unknown", "equal", "differs"}},
		{"SegmentState", SegmentState("").Allowed(), []string{"attached", "unattached", "marked-for-deletion"}},
		{"InstanceKind", InstanceKind("").Allowed(), []string{"fd", "map"}},
		{"VerdictState", VerdictState("").Allowed(), []string{"fits", "blocked", "unknown"}},
		{"ReasonCode", ReasonCode("").Allowed(), []string{"shmmax", "shmall", "shmall-saturated", "shmmni", "shm-table", "page-size", "avail", "statfs", "probe-refused"}},
		{"ProbeEvidence", ProbeEvidence("").Allowed(), []string{"granted", "refused", "no-evidence"}},
	}
	for _, s := range sets {
		if !reflect.DeepEqual(s.got, s.want) {
			t.Errorf("%s.Allowed() = %v, want %v", s.name, s.got, s.want)
		}
		if len(s.got) == 0 {
			t.Errorf("%s.Allowed() is empty", s.name)
		}
		seen := map[string]bool{}
		for _, v := range s.got {
			if v == "" {
				t.Errorf("%s.Allowed() contains an empty value", s.name)
			}
			if seen[v] {
				t.Errorf("%s.Allowed() repeats %q", s.name, v)
			}
			seen[v] = true
		}
	}
}
