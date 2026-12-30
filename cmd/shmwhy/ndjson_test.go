package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// decodeLine decodes one NDJSON line: exactly one JSON object, no trailing
// content, one newline at the end and no newline inside the object.
func decodeLine(t *testing.T, data []byte) map[string]any {
	t.Helper()
	if !bytes.HasSuffix(data, []byte("\n")) {
		t.Fatalf("line does not end with a newline: %q", data)
	}
	body := data[:len(data)-1]
	if bytes.Contains(body, []byte("\n")) {
		t.Fatalf("one NDJSON line contains a raw newline inside the object:\n%s", body)
	}
	if bytes.Contains(body, []byte("\n  ")) || bytes.HasPrefix(body, []byte("  ")) {
		t.Fatalf("line is indented, want compact JSON:\n%s", body)
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("line is not a JSON object: %v\n%s", err, body)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		t.Fatalf("line has trailing content after the object: %v\n%s", err, body)
	}
	return m
}

// decodeLines checks the NDJSON framing of the whole output (no blank lines,
// no header, every line one object, single trailing newline) and returns
// the decoded objects in order.
func decodeLines(t *testing.T, out []byte) []map[string]any {
	t.Helper()
	if len(out) == 0 {
		t.Fatal("stdout is empty, want at least one NDJSON line")
	}
	if !bytes.HasSuffix(out, []byte("\n")) {
		t.Fatal("NDJSON output does not end with a newline")
	}
	if bytes.HasSuffix(out, []byte("\n\n")) {
		t.Fatal("NDJSON output has a blank line at the end")
	}
	parts := bytes.Split(out[:len(out)-1], []byte("\n"))
	ms := make([]map[string]any, 0, len(parts))
	for i, part := range parts {
		if len(bytes.TrimSpace(part)) == 0 {
			t.Fatalf("NDJSON line %d is blank", i+1)
		}
		if bytes.HasPrefix(part, []byte("{")) == false {
			t.Fatalf("NDJSON line %d is not a JSON object (header or log leaked into stdout?):\n%s", i+1, part)
		}
		ms = append(ms, decodeLine(t, append(append([]byte{}, part...), '\n')))
	}
	return ms
}

func runNDJSONCmd(t *testing.T, f fixture, extra ...string) ([]byte, int, string) {
	t.Helper()
	args := append(append([]string{}, f.args()...), "-ndjson")
	args = append(args, extra...)
	var out, errBuf bytes.Buffer
	code := run(args, &out, &errBuf)
	return out.Bytes(), code, errBuf.String()
}

// lineSeverity derives a Document line's exit status from the line itself:
// incomplete or any unknown verdict is 3, a certain block is 1, otherwise 0.
func lineSeverity(t *testing.T, m map[string]any) int {
	t.Helper()
	code := 0
	if inc := ja(t, m, "incomplete"); len(inc) > 0 {
		code = 3
	}
	if w, ok := m["want"].(map[string]any); ok {
		for _, ledger := range []string{"sysv", "posix"} {
			v := jm(t, w, ledger)
			switch v["state"] {
			case "unknown":
				code = 3
			case "blocked":
				if code < 1 {
					code = 1
				}
			}
		}
		if pr, ok := w["probe"].(map[string]any); ok {
			for _, ledger := range []string{"sysv", "posix"} {
				o := jm(t, pr, ledger)
				if p, _ := o["problem"].(string); p != "" {
					code = 3
				}
			}
		}
	}
	return code
}

func TestRunNDJSONSingleTargetIsOneCompactDocumentLine(t *testing.T) {
	f := newFixture(t)
	out, code, errStr := runNDJSONCmd(t, f)
	if errStr != "" {
		t.Errorf("stderr = %q, want empty", errStr)
	}
	if code != 0 {
		t.Fatalf("exit = %d, want 0\n%s", code, out)
	}
	if strings.HasPrefix(string(out), "{\n") || strings.Contains(string(out), "\n  ") {
		t.Errorf("NDJSON line is indented:\n%s", out)
	}
	lines := decodeLines(t, out)
	if len(lines) != 1 {
		t.Fatalf("lines = %d, want 1", len(lines))
	}
	m := lines[0]
	raw := string(out)
	if !strings.HasPrefix(raw, `{"schema_version":1,"limits":{`) {
		t.Errorf("line does not start with the fixed key order:\n%.120s", raw)
	}
	jn(t, m, "schema_version", "1")
	jnull(t, m, "want")
	if inc := ja(t, m, "incomplete"); len(inc) != 0 {
		t.Errorf("incomplete = %v, want []", inc)
	}
	// The same schema as -json: the non-live sections must be identical to
	// the indented document of the same fixture.
	jmDoc, jsonCode, _ := runJSON(t, f)
	if jsonCode != 0 {
		t.Fatalf("-json exit = %d", jsonCode)
	}
	for _, section := range []string{"schema_version", "limits", "environment", "ledger", "maps", "sem", "msg"} {
		a, _ := json.Marshal(m[section])
		b, _ := json.Marshal(jmDoc[section])
		if !bytes.Equal(a, b) {
			t.Errorf("section %s differs between -ndjson and -json:\n%s\n%s", section, a, b)
		}
	}
	if len(lines[0]) == 0 {
		t.Fatal("decoded line is empty")
	}
}

func TestRunNDJSONMultiWantOrderDuplicatesAndExit(t *testing.T) {
	f := newFixture(t)
	out, code, errStr := runNDJSONCmd(t, f, "-want", "1", "-want", "1", "-want", "18446744073709551615")
	if errStr != "" {
		t.Errorf("stderr = %q, want empty", errStr)
	}
	lines := decodeLines(t, out)
	if len(lines) != 3 {
		t.Fatalf("lines = %d, want 3 (one per -want, duplicates kept)", len(lines))
	}
	wantBytes := []string{"1", "1", "18446744073709551615"}
	worst := 0
	for i, m := range lines {
		w := jm(t, m, "want")
		jn(t, w, "bytes", wantBytes[i])
		if got := lineSeverity(t, m); got > worst {
			worst = got
		}
		// Every line is a complete document on its own.
		jn(t, m, "schema_version", "1")
		_ = jm(t, m, "ledger")
		_ = jm(t, m, "posix")
		_ = jm(t, m, "files")
		_ = ja(t, m, "incomplete")
	}
	if worst == 0 {
		t.Fatalf("derived worst line status = 0, want at least one blocked/fits mix:\n%s", out)
	}
	if code != worst {
		t.Errorf("exit = %d, want the most severe line status %d", code, worst)
	}
}

func TestRunNDJSONMultiWantVerdictShapes(t *testing.T) {
	f := newFixture(t)
	out, code, errStr := runNDJSONCmd(t, f, "-want", "1", "-want", "18446744073709551615")
	if errStr != "" {
		t.Errorf("stderr = %q, want empty", errStr)
	}
	lines := decodeLines(t, out)
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2", len(lines))
	}
	small := jm(t, lines[0], "want")
	large := jm(t, lines[1], "want")
	js(t, jm(t, small, "sysv"), "state", "fits")
	js(t, jm(t, small, "posix"), "state", "fits")
	js(t, jm(t, large, "sysv"), "state", "blocked")
	js(t, jm(t, large, "posix"), "state", "blocked")
	if code != 1 {
		t.Errorf("exit = %d, want 1 (the huge request is blocked in both ledgers)", code)
	}

	// Reverse: the small-request line's want section says fits in both
	// ledgers and carries no blocked/unknown verdict or reason.
	wantSmall, _ := json.Marshal(small)
	if bytes.Contains(wantSmall, []byte("blocked")) || bytes.Contains(wantSmall, []byte(`"unknown"`)) {
		t.Errorf("small-request want section mentions blocked or unknown:\n%s", wantSmall)
	}
	wantLarge, _ := json.Marshal(large)
	if bytes.Contains(wantLarge, []byte(`"fits"`)) {
		t.Errorf("huge-request want section says fits:\n%s", wantLarge)
	}
}

func TestRunNDJSONGlobalExitIsMostSevereNotLast(t *testing.T) {
	f := newFixture(t)
	missing := filepath.Join(t.TempDir(), "absent")
	args := []string{"-proc", f.proc, "-sys", f.sys, "-devshm", missing, "-devshm", f.devshm, "-ndjson",
		"-want", "1", "-want", "18446744073709551615"}
	var out, errBuf bytes.Buffer
	code := run(args, &out, &errBuf)
	if errBuf.Len() != 0 {
		t.Errorf("stderr = %q, want empty", errBuf.String())
	}
	lines := decodeLines(t, out.Bytes())
	if len(lines) != 4 {
		t.Fatalf("lines = %d, want 4 (2 devshm x 2 want)", len(lines))
	}
	// Order: devshm outer (as given), want inner (as given). The missing
	// directory comes first, so the most severe line is the first (3); the
	// last line is the fitting small request on the good directory (0... or
	// 1 if live statfs refuses a single byte, which it does not).
	js(t, jm(t, lines[0], "posix"), "devshm", missing)
	js(t, jm(t, lines[3], "posix"), "devshm", f.devshm)
	jn(t, jm(t, lines[0], "want"), "bytes", "1")
	jn(t, jm(t, lines[1], "want"), "bytes", "18446744073709551615")
	jn(t, jm(t, lines[2], "want"), "bytes", "1")
	jn(t, jm(t, lines[3], "want"), "bytes", "18446744073709551615")
	worst := 0
	for _, m := range lines {
		if got := lineSeverity(t, m); got > worst {
			worst = got
		}
	}
	if worst != 3 {
		t.Fatalf("derived worst = %d, want 3 (the missing directory cannot be read)\n%s", worst, out.String())
	}
	if code != 3 {
		t.Errorf("exit = %d, want 3 even though the last line is not the most severe", code)
	}
	if !strings.Contains(out.String(), `"state":"unknown"`) && !strings.Contains(out.String(), `"incomplete":["`) {
		t.Errorf("missing directory line carries neither unknown nor incomplete:\n%s", out.String())
	}
}

func TestRunNDJSONMultiDevshmIdentityAndSharedSysV(t *testing.T) {
	f := newFixture(t)
	second := t.TempDir()
	if err := os.WriteFile(filepath.Join(second, "other.bin"), bytes.Repeat([]byte("x"), 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"-proc", f.proc, "-sys", f.sys, "-devshm", f.devshm, "-devshm", second, "-ndjson"}
	var out, errBuf bytes.Buffer
	code := run(args, &out, &errBuf)
	if errBuf.Len() != 0 {
		t.Errorf("stderr = %q, want empty", errBuf.String())
	}
	lines := decodeLines(t, out.Bytes())
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2 (one per devshm, want null)", len(lines))
	}
	worst := 0
	for i, wantDir := range []string{f.devshm, second} {
		m := lines[i]
		jnull(t, m, "want")
		js(t, jm(t, m, "posix"), "devshm", wantDir)
		fs := jm(t, m, "files")
		js(t, fs, "devshm", wantDir)
		if got := lineSeverity(t, m); got > worst {
			worst = got
		}
	}
	if code != worst {
		t.Errorf("exit = %d, want the worst line status %d", code, worst)
	}
	// The two targets really differ on the POSIX side: the second one lists
	// exactly one named file.
	f1 := ja(t, jm(t, lines[0], "files"), "files")
	if len(f1) != 0 {
		t.Errorf("first devshm files = %d, want 0", len(f1))
	}
	f2 := ja(t, jm(t, lines[1], "files"), "files")
	if len(f2) != 1 {
		t.Fatalf("second devshm files = %d, want 1", len(f2))
	}
	js(t, f2[0].(map[string]any), "path", filepath.Join(second, "other.bin"))

	// The System V side was measured once and is repeated verbatim on every
	// line; only the POSIX/files/environment.devshm parts are per target.
	for _, section := range []string{"limits", "ledger", "maps", "sem", "msg"} {
		a, _ := json.Marshal(lines[0][section])
		b, _ := json.Marshal(lines[1][section])
		if !bytes.Equal(a, b) {
			t.Errorf("SysV section %s differs between devshm lines:\n%s\n%s", section, a, b)
		}
	}
	env0 := jm(t, lines[0], "environment")
	env1 := jm(t, lines[1], "environment")
	a, _ := json.Marshal(env0["ipc_namespace"])
	b, _ := json.Marshal(env1["ipc_namespace"])
	if !bytes.Equal(a, b) {
		t.Errorf("ipc namespace line differs between targets:\n%s\n%s", a, b)
	}
	js(t, jm(t, env0, "devshm"), "path", f.devshm)
	js(t, jm(t, env1, "devshm"), "path", second)
}

func TestRunNDJSONUIDAttributedMeasuredZeroAndOrder(t *testing.T) {
	f := newFixture(t)
	out, code, errStr := runNDJSONCmd(t, f, "-uid", "0", "-uid", "4242", "-uid", "0")
	if errStr != "" {
		t.Errorf("stderr = %q, want empty", errStr)
	}
	if code != 0 {
		t.Fatalf("exit = %d, want 0\n%s", code, out)
	}
	lines := decodeLines(t, out)
	if len(lines) != 3 {
		t.Fatalf("lines = %d, want 3 (duplicates kept)", len(lines))
	}
	uids := []string{"0", "4242", "0"}
	for i, m := range lines {
		jn(t, m, "schema_version", "1")
		jn(t, m, "status", "0")
		scope := jm(t, m, "scope")
		js(t, scope, "kind", "uid")
		jn(t, scope, "uid", uids[i])
		js(t, scope, "devshm", f.devshm)
		if inc := ja(t, m, "incomplete"); len(inc) != 0 {
			t.Errorf("line %d incomplete = %v, want []", i, inc)
		}
	}
	// uid 0 owns the two fixture segments (shmid 0 attached, shmid 1 removed).
	seg := jm(t, lines[0], "segments")
	jb(t, seg, "table_known", true)
	jwrapNum(t, seg, "segments", "2")
	jwrapNum(t, seg, "attached", "2")
	jwrapNum(t, seg, "bytes", "8192")
	jwrapNum(t, seg, "attached_bytes", "8192")
	rows := ja(t, seg, "rows")
	if len(rows) != 2 {
		t.Fatalf("uid 0 rows = %d, want 2", len(rows))
	}
	jn(t, rows[0].(map[string]any), "shmid", "0")
	jn(t, rows[1].(map[string]any), "shmid", "1")
	hs := ja(t, rows[0].(map[string]any), "holders")
	if len(hs) != 2 {
		t.Errorf("uid 0 row 0 holders = %v, want two pids", hs)
	}
	jnull(t, rows[1].(map[string]any), "holders")

	// uid 4242 owns nothing: measured zero, not unknown.
	zero := jm(t, lines[1], "segments")
	jwrapNum(t, zero, "segments", "0")
	jwrapNum(t, zero, "bytes", "0")
	if zr := ja(t, zero, "rows"); len(zr) != 0 {
		t.Errorf("uid 4242 rows = %v, want []", zr)
	}
	zf := jm(t, lines[1], "files")
	jb(t, zf, "known", true)
	jwrapNum(t, zf, "files_count", "0")
	jwrapNum(t, zf, "bytes", "0")
	jwrapNum(t, zf, "page_upper_bound_bytes", "0")
	if zff := ja(t, zf, "files"); len(zff) != 0 {
		t.Errorf("uid 4242 files = %v, want []", zff)
	}
	jn(t, zf, "unknown_owner_files", "0")

	// The duplicate selector produced the same bytes.
	parts := bytes.Split(bytes.TrimSuffix(out, []byte("\n")), []byte("\n"))
	if !bytes.Equal(parts[0], parts[2]) {
		t.Errorf("duplicate -uid 0 produced different lines:\n%s\n%s", parts[0], parts[2])
	}
	// A uid view is a slice, not a verdict.
	if bytes.Contains(out, []byte(`"want"`)) || bytes.Contains(out, []byte(`"probe"`)) || bytes.Contains(out, []byte(`"verdict"`)) {
		t.Errorf("a uid line carries a verdict field:\n%s", out)
	}
}

func TestRunNDJSONUIDLedgerUnknownIsNullNotEmpty(t *testing.T) {
	f := newFixture(t)
	if err := os.Remove(filepath.Join(f.proc, "sysvipc", "shm")); err != nil {
		t.Fatal(err)
	}
	out, code, _ := runNDJSONCmd(t, f, "-uid", "0")
	if code != 3 {
		t.Fatalf("exit = %d, want 3 when the shm table is unknown\n%s", code, out)
	}
	lines := decodeLines(t, out)
	if len(lines) != 1 {
		t.Fatalf("lines = %d, want 1", len(lines))
	}
	m := lines[0]
	jn(t, m, "status", "3")
	seg := jm(t, m, "segments")
	jb(t, seg, "table_known", false)
	if rs, ok := seg["rows"]; !ok || rs != nil {
		t.Errorf("segments.rows = %v, want null when the table is unknown", seg["rows"])
	}
	jwrapNull(t, seg, "segments", "no such file or directory")
	if bytes.Contains(out, []byte(`"rows":[]`)) {
		t.Errorf("unknown shm table encoded rows as []:\n%s", out)
	}
	if !bytes.Contains(out, []byte(`"rows":null`)) {
		t.Errorf("unknown shm table does not encode rows as null:\n%s", out)
	}
	inc := ja(t, m, "incomplete")
	if len(inc) == 0 {
		t.Error("incomplete = [], want the unknown table explained on the line")
	}
	js(t, jm(t, m, "scope"), "devshm", f.devshm)
}

func TestRunNDJSONUIDUnknownOwnerFileIsDisclosed(t *testing.T) {
	f := newFixture(t)
	// A process maps a /dev/shm file that is in no directory listing and
	// open in no fd: the file ledger sees it but can attribute no owner.
	writeFile(t, filepath.Join(f.proc, "300", "maps"),
		"7f00-7f01 rw-s 00000000 00:ac 9999 "+f.devshm+"/orphan.bin (deleted)\n")
	if err := os.MkdirAll(filepath.Join(f.proc, "300", "fd"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, code, errStr := runNDJSONCmd(t, f, "-uid", "0", "-uid", "1000")
	if errStr != "" {
		t.Errorf("stderr = %q, want empty", errStr)
	}
	if code != 3 {
		t.Fatalf("exit = %d, want 3 because an unknown-owner file exists\n%s", code, out)
	}
	lines := decodeLines(t, out)
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2", len(lines))
	}
	for i, m := range lines {
		jn(t, m, "status", "3")
		fs := jm(t, m, "files")
		jn(t, fs, "unknown_owner_files", "1")
		jb(t, fs, "known", true)
		if got := ja(t, fs, "files"); len(got) != 0 {
			t.Errorf("line %d attributed %v to the uid, want none", i, got)
		}
		found := false
		for _, p := range ja(t, m, "incomplete") {
			if strings.Contains(p.(string), "1 file(s) have an unknown owner") {
				found = true
			}
		}
		if !found {
			t.Errorf("line %d does not disclose the unknown-owner file:\n%v", i, m["incomplete"])
		}
	}
	if bytes.Contains(out, []byte(`"inode":9999`)) {
		t.Errorf("the unknown-owner file was attributed to a uid:\n%s", out)
	}
}

func TestRunNDJSONUIDMissingDirectoryMakesFilesUnknown(t *testing.T) {
	f := newFixture(t)
	missing := filepath.Join(t.TempDir(), "absent")
	args := []string{"-proc", f.proc, "-sys", f.sys, "-devshm", missing, "-ndjson", "-uid", "0"}
	var out, errBuf bytes.Buffer
	code := run(args, &out, &errBuf)
	if code != 3 {
		t.Fatalf("exit = %d, want 3 when the directory cannot be read\n%s", code, out.String())
	}
	lines := decodeLines(t, out.Bytes())
	if len(lines) != 1 {
		t.Fatalf("lines = %d, want 1", len(lines))
	}
	m := lines[0]
	jn(t, m, "status", "3")
	fs := jm(t, m, "files")
	jb(t, fs, "known", false)
	if raw, ok := fs["files"]; !ok || raw != nil {
		t.Errorf("files.files = %v, want null when the listing is unknown", fs["files"])
	}
	jwrapNull(t, fs, "files_count", "directory listing")
	js(t, jm(t, m, "scope"), "devshm", missing)
	if bytes.Contains(out.Bytes(), []byte(`"files":[]`)) {
		t.Errorf("unknown listing claimed an empty file list:\n%s", out.String())
	}
}

func TestRunNDJSONMultiDevshmMultiUIDOrder(t *testing.T) {
	f := newFixture(t)
	second := t.TempDir()
	args := []string{"-proc", f.proc, "-sys", f.sys, "-devshm", f.devshm, "-devshm", second, "-ndjson",
		"-uid", "0", "-uid", "7", "-uid", "0"}
	var out, errBuf bytes.Buffer
	code := run(args, &out, &errBuf)
	if errBuf.Len() != 0 {
		t.Errorf("stderr = %q, want empty", errBuf.String())
	}
	if code != 0 {
		t.Fatalf("exit = %d, want 0\n%s", code, out.String())
	}
	lines := decodeLines(t, out.Bytes())
	if len(lines) != 6 {
		t.Fatalf("lines = %d, want 6 (2 devshm x 3 uid)", len(lines))
	}
	wantDirs := []string{f.devshm, f.devshm, f.devshm, second, second, second}
	wantUIDs := []string{"0", "7", "0", "0", "7", "0"}
	for i, m := range lines {
		scope := jm(t, m, "scope")
		js(t, scope, "devshm", wantDirs[i])
		jn(t, scope, "uid", wantUIDs[i])
	}
}

func TestRunNDJSONUsageErrorsLeaveStdoutEmpty(t *testing.T) {
	f := newFixture(t)
	base := func(extra ...string) []string {
		return append(append([]string{}, f.args()...), extra...)
	}
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"json and ndjson", base("-json", "-ndjson"), "-json and -ndjson cannot be combined"},
		{"ndjson and json reversed", base("-ndjson", "-json"), "-json and -ndjson cannot be combined"},
		{"repeated want without ndjson", base("-want", "1", "-want", "2"), "-want may be repeated only with -ndjson"},
		{"repeated devshm without ndjson", []string{"-proc", f.proc, "-sys", f.sys, "-devshm", f.devshm, "-devshm", secondDir(t)}, "-devshm may be repeated only with -ndjson"},
		{"uid without ndjson", base("-uid", "0"), "-uid requires -ndjson"},
		{"uid with want", base("-ndjson", "-uid", "0", "-want", "1"), "-uid cannot be combined with -want"},
		{"uid with probe and want", base("-ndjson", "-uid", "0", "-probe", "-want", "1"), "-uid cannot be combined"},
		{"uid with probe no want", base("-ndjson", "-uid", "0", "-probe"), "-probe requires -want N"},
		{"empty uid", base("-ndjson", "-uid", ""), "plain decimal uint32"},
		{"negative uid", base("-ndjson", "-uid", "-1"), "not a plain decimal uid"},
		{"hex uid", base("-ndjson", "-uid", "0x10"), "not a plain decimal uid"},
		{"plus uid", base("-ndjson", "-uid", "+0"), "not a plain decimal uid"},
		{"whitespace uid", base("-ndjson", "-uid", " 0"), "not a plain decimal uid"},
		{"uid above uint32", base("-ndjson", "-uid", "4294967296"), "does not fit in 32 bits"},
		{"probe with two wants", base("-ndjson", "-probe", "-want", "1", "-want", "2"), "-probe accepts exactly one -want target"},
		{"probe without want", base("-ndjson", "-probe"), "-probe requires -want N"},
		{"zero want in ndjson", base("-ndjson", "-want", "1", "-want", "0"), "byte count must be greater than zero"},
		{"bad want in ndjson", base("-ndjson", "-want", "1", "-want", "2X"), "is not a plain decimal byte count"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			code := run(tc.args, &out, &errBuf)
			if code != 2 {
				t.Errorf("exit = %d, want 2; stderr=%s", code, errBuf.String())
			}
			if out.Len() != 0 {
				t.Errorf("stdout = %q, want 0 bytes on a usage error", out.String())
			}
			if !strings.Contains(errBuf.String(), tc.want) {
				t.Errorf("stderr = %q, want substring %q", errBuf.String(), tc.want)
			}
		})
	}
}

func secondDir(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}

func TestRunNDJSONHelpAndDefaults(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"-ndjson", "-h"}, &out, &errBuf); code != 0 {
		t.Fatalf("exit = %d, want 0", code)
	}
	if out.Len() != 0 {
		t.Errorf("stdout = %q, want empty", out.String())
	}
	for _, want := range []string{"[-ndjson", "-ndjson", "-uid U", "UIDView", "[-json]", "null means", "0 and [] mean measured and empty"} {
		if !strings.Contains(errBuf.String(), want) {
			t.Errorf("usage text does not contain %q:\n%s", want, errBuf.String())
		}
	}
}

func TestRunNDJSONWriteFailureIsExitThree(t *testing.T) {
	f := newFixture(t)
	var errBuf bytes.Buffer
	args := append(append([]string{}, f.args()...), "-ndjson", "-uid", "0", "-uid", "7")
	code := run(args, failWriter{}, &errBuf)
	if code != 3 {
		t.Fatalf("exit = %d, want 3 on write failure", code)
	}
	if !strings.Contains(errBuf.String(), "shmwhy: write report: ") {
		t.Errorf("stderr = %q, want the write report message", errBuf.String())
	}
}

func TestRunNDJSONSingleProbeMatchesJSONProbe(t *testing.T) {
	f := newFixture(t)
	hugeSysV(t, f)
	// Keep the captured table empty so the probe's cleanup re-read never
	// confuses a real shmid with a fixture row.
	writeFile(t, filepath.Join(f.proc, "sysvipc", "shm"), testHeader+"\n")

	ndOut, ndCode, ndErr := runNDJSONCmd(t, f, "-want", "1000", "-probe")
	if ndErr != "" {
		t.Errorf("ndjson stderr = %q, want empty", ndErr)
	}
	jDoc, jCode, jRaw := runJSON(t, f, "-want", "1000", "-probe")

	lines := decodeLines(t, ndOut)
	if len(lines) != 1 {
		t.Fatalf("lines = %d, want 1", len(lines))
	}
	nd := lines[0]
	if code := lineSeverity(t, nd); ndCode != code {
		t.Errorf("ndjson exit = %d, want %d derived from the line", ndCode, code)
	}
	if ndCode != jCode {
		t.Errorf("ndjson exit = %d, -json exit = %d, want the same verdict semantics\n%s", ndCode, jCode, jRaw)
	}
	ndWant := jm(t, nd, "want")
	jWant := jm(t, jDoc, "want")
	jn(t, ndWant, "bytes", "1000")
	for _, ledger := range []string{"sysv", "posix"} {
		ndV := jm(t, ndWant, ledger)
		jV := jm(t, jWant, ledger)
		if ndV["state"] != jV["state"] {
			t.Errorf("%s state: ndjson %v, json %v", ledger, ndV["state"], jV["state"])
		}
	}
	ndProbe := jm(t, ndWant, "probe")
	jProbe := jm(t, jWant, "probe")
	for _, ledger := range []string{"sysv", "posix"} {
		ndO := jm(t, ndProbe, ledger)
		jO := jm(t, jProbe, ledger)
		js(t, ndO, "problem", "")
		if ndO["evidence"] != jO["evidence"] {
			t.Errorf("%s probe evidence: ndjson %v, json %v", ledger, ndO["evidence"], jO["evidence"])
		}
		if ndO["verdict_before"] != jO["verdict_before"] {
			t.Errorf("%s verdict_before: ndjson %v, json %v", ledger, ndO["verdict_before"], jO["verdict_before"])
		}
		ev, _ := ndO["evidence"].(string)
		if ev != "granted" && ev != "refused" && ev != "no-evidence" {
			t.Errorf("%s evidence = %q, want one of the three kept-apart values", ledger, ev)
		}
	}
	if inc := ja(t, nd, "incomplete"); len(inc) != 0 {
		t.Errorf("incomplete = %v, want [] on a clean probe run", inc)
	}
	// The probe fields only exist when -probe was given.
	plain, _, _ := runNDJSONCmd(t, f, "-want", "1000")
	plainLines := decodeLines(t, plain)
	if w := jm(t, plainLines[0], "want"); w["probe"] != nil {
		t.Errorf("want.probe = %v without -probe, want null", w["probe"])
	}
}

func TestRunNDJSONDoesNotChangeDefaultTextOrJSON(t *testing.T) {
	f := newFixture(t)
	// Default text mode is untouched by the new flags: it still starts with
	// the text report header and is not JSON.
	var out, errBuf bytes.Buffer
	if code := run(f.args(), &out, &errBuf); code != 0 {
		t.Fatalf("default exit = %d: %s", code, errBuf.String())
	}
	if !strings.HasPrefix(out.String(), "sysv shared memory (System V IPC, this IPC namespace)\n") {
		t.Errorf("default output changed:\n%.80s", out.String())
	}
	// -json still indents with two spaces.
	var jout, jerr bytes.Buffer
	if code := run(append(append([]string{}, f.args()...), "-json"), &jout, &jerr); code != 0 {
		t.Fatalf("-json exit = %d: %s", code, jerr.String())
	}
	if !strings.HasPrefix(jout.String(), "{\n  \"schema_version\": 1,\n") {
		t.Errorf("-json output is no longer the indented document:\n%.80s", jout.String())
	}
	if !strings.Contains(jout.String(), "\n  \"incomplete\": []\n}") {
		t.Errorf("-json output lost its indented tail:\n%s", jout.String())
	}
}

func TestNDJSONNoHeaderOrLogLines(t *testing.T) {
	f := newFixture(t)
	out, _, _ := runNDJSONCmd(t, f, "-want", "1", "-probe")
	for i, line := range bytes.Split(bytes.TrimSuffix(out, []byte("\n")), []byte("\n")) {
		var v map[string]any
		if err := json.Unmarshal(line, &v); err != nil {
			t.Errorf("line %d is not JSON: %v\n%s", i+1, err, line)
		}
		if _, ok := v["schema_version"]; !ok {
			t.Errorf("line %d has no schema_version: %s", i+1, line)
		}
	}
	// No keys other than the Document's ordered set and no probe problem.
	lines := decodeLines(t, out)
	if len(lines) != 1 {
		t.Fatalf("lines = %d, want 1", len(lines))
	}
	wantKeys := []string{"schema_version", "limits", "environment", "ledger", "maps", "sem", "msg", "posix", "files", "want", "incomplete"}
	dec := json.NewDecoder(bytes.NewReader(out))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		t.Fatalf("line does not start with an object: %v %v", tok, err)
	}
	var got []string
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, k.(string))
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(got, wantKeys) {
		t.Errorf("key order = %v, want %v", got, wantKeys)
	}
}
