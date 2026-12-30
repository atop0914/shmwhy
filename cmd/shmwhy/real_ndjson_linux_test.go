//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// runRealNDJSON runs the real code path with -ndjson against the live /proc
// and decodes every line on its own.
func runRealNDJSON(t *testing.T, args ...string) ([]map[string]any, int, string) {
	t.Helper()
	argv := append([]string{"-ndjson"}, args...)
	var out, errBuf bytes.Buffer
	code := run(argv, &out, &errBuf)
	if errBuf.Len() != 0 {
		t.Errorf("stderr = %q, want empty", errBuf.String())
	}
	if out.Len() == 0 {
		t.Fatalf("stdout is empty with exit %d", code)
	}
	if !bytes.HasSuffix(out.Bytes(), []byte("\n")) {
		t.Fatal("NDJSON output does not end with a newline")
	}
	if bytes.HasSuffix(out.Bytes(), []byte("\n\n")) {
		t.Fatal("NDJSON output has a trailing blank line")
	}
	var ms []map[string]any
	for i, line := range bytes.Split(bytes.TrimSuffix(out.Bytes(), []byte("\n")), []byte("\n")) {
		if len(line) == 0 {
			t.Fatalf("line %d is blank", i+1)
		}
		if bytes.Contains(line, []byte("\n")) || bytes.HasPrefix(line, []byte("  ")) {
			t.Fatalf("line %d is not compact:\n%s", i+1, line)
		}
		var m map[string]any
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.UseNumber()
		if err := dec.Decode(&m); err != nil {
			t.Fatalf("line %d is not a JSON object: %v\n%s", i+1, err, line)
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			t.Fatalf("line %d has trailing content: %v", i+1, err)
		}
		ms = append(ms, m)
	}
	return ms, code, out.String()
}

// realDocumentSeverity derives a document line's exit status from the line
// itself, exactly as the CLI rule states: incomplete or any unknown verdict
// is 3, a certain block is 1, otherwise 0.
func realDocumentSeverity(t *testing.T, m map[string]any) int {
	t.Helper()
	sev := 0
	if inc := ja(t, m, "incomplete"); len(inc) > 0 {
		sev = 3
	}
	if w, ok := m["want"].(map[string]any); ok {
		for _, name := range []string{"sysv", "posix"} {
			v := jm(t, w, name)
			switch v["state"] {
			case "fits":
				if summary, _ := v["summary"].(string); summary == "" {
					t.Errorf("want.%s.summary is empty while state is fits", name)
				}
				if len(ja(t, v, "reasons")) != 0 {
					t.Errorf("want.%s has reasons while state is fits", name)
				}
			case "blocked":
				if len(ja(t, v, "reasons")) == 0 {
					t.Errorf("want.%s is blocked with no reasons", name)
				}
				if sev < 1 {
					sev = 1
				}
			case "unknown":
				if len(ja(t, v, "reasons")) == 0 {
					t.Errorf("want.%s is unknown with no reasons", name)
				}
				sev = 3
			default:
				t.Errorf("want.%s.state = %v, want fits/blocked/unknown", name, v["state"])
			}
		}
	}
	return sev
}

func TestRealNDJSONMultiWantLinesAgreeWithExitCode(t *testing.T) {
	lines, code, raw := runRealNDJSON(t, "-want", "4096", "-want", "18446744073709551615")
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2\n%s", len(lines), raw)
	}
	wantBytes := []string{"4096", "18446744073709551615"}
	worst := 0
	for i, m := range lines {
		jn(t, m, "schema_version", "1")
		w := jm(t, m, "want")
		jn(t, w, "bytes", wantBytes[i])
		jnull(t, w, "probe")
		if sev := realDocumentSeverity(t, m); sev > worst {
			worst = sev
		}
		// Each line is a complete document on its own.
		_ = jm(t, m, "limits")
		_ = jm(t, m, "ledger")
		_ = jm(t, m, "posix")
		_ = jm(t, m, "files")
		_ = ja(t, m, "incomplete")
	}
	if code != worst {
		t.Errorf("exit = %d, want the most severe line status %d derived from the lines\n%s", code, worst, raw)
	}
	if code != 0 && code != 1 && code != 3 {
		t.Errorf("exit = %d, want 0, 1 or 3", code)
	}
	// The two lines really answer two different questions: the byte counts
	// differ, so the want sections cannot be identical.
	a, _ := json.Marshal(lines[0]["want"])
	b, _ := json.Marshal(lines[1]["want"])
	if bytes.Equal(a, b) {
		t.Errorf("both want lines are identical:\n%s", a)
	}
}

func TestRealNDJSONUIDSliceFollowsKernelAndZero(t *testing.T) {
	uid := uint32(os.Getuid())
	other := uint32(4294967294)
	key := int(0x54000000 | (os.Getpid() & 0xffff))
	shmid, _, errno := syscall.Syscall(syscall.SYS_SHMGET, uintptr(key), realSegSize, 0o600|ipcCreat)
	if errno != 0 {
		t.Fatalf("shmget: %v", errno)
	}
	var addr uintptr
	attached := false
	cleaned := false
	t.Cleanup(func() {
		if attached {
			_, _, _ = syscall.Syscall(syscall.SYS_SHMDT, addr, 0, 0)
		}
		if !cleaned {
			_, _, _ = syscall.Syscall(syscall.SYS_SHMCTL, shmid, ipcRmid, 0)
		}
	})
	addr, _, errno = syscall.Syscall(syscall.SYS_SHMAT, shmid, 0, 0)
	if errno != 0 {
		t.Fatalf("shmat: %v", errno)
	}
	attached = true

	// A private measured directory with one file owned by this uid: the
	// slice is about the real uid of the files, not about /dev/shm.
	dir := t.TempDir()
	ownedPath := filepath.Join(dir, "owned.bin")
	if err := os.WriteFile(ownedPath, bytes.Repeat([]byte("s"), 4096), 0o644); err != nil {
		t.Fatal(err)
	}

	lines, code, raw := runRealNDJSON(t, "-devshm", dir, "-uid", strconv.FormatUint(uint64(uid), 10), "-uid", strconv.FormatUint(uint64(other), 10))
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2 (one per uid)\n%s", len(lines), raw)
	}
	worst := 0
	for i, wantUID := range []uint32{uid, other} {
		m := lines[i]
		jn(t, m, "schema_version", "1")
		scope := jm(t, m, "scope")
		js(t, scope, "kind", "uid")
		jn(t, scope, "uid", strconv.FormatUint(uint64(wantUID), 10))
		js(t, scope, "devshm", dir)
		status, _ := m["status"].(json.Number)
		st, err := status.Int64()
		if err != nil || (st != 0 && st != 3) {
			t.Errorf("line %d status = %v, want 0 or 3", i, m["status"])
		}
		inc := ja(t, m, "incomplete")
		if (st == 0) != (len(inc) == 0) {
			t.Errorf("line %d status = %d but incomplete has %d items (status 0 must mean nothing incomplete)", i, st, len(inc))
		}
		if int(st) > worst {
			worst = int(st)
		}
		// A uid view never carries a verdict.
		for _, bad := range []string{`"want"`, `"probe"`, `"verdict"`} {
			if strings.Contains(raw, bad) {
				t.Errorf("uid lines contain %s:\n%s", bad, raw)
			}
		}
	}
	if code != worst {
		t.Errorf("exit = %d, want the worst status %d", code, worst)
	}

	self := lines[0]
	// System V slice: when the real shm table is readable the real segment
	// owned by this uid must be in it, with its kernel facts.
	seg := jm(t, self, "segments")
	if known, _ := seg["table_known"].(bool); known {
		rows := ja(t, seg, "rows")
		found := false
		for _, item := range rows {
			row, ok := item.(map[string]any)
			if !ok {
				t.Fatalf("segments.rows entry: got %T", item)
			}
			if jint(t, row, "shmid") == int(shmid) {
				found = true
				jn(t, row, "size_bytes", strconv.Itoa(realSegSize))
				jn(t, row, "uid", strconv.FormatUint(uint64(uid), 10))
				js(t, row, "state", "attached")
				jn(t, row, "nattch", "1")
			}
		}
		if !found {
			t.Errorf("segments.rows has no row for the real shmid %d:\n%s", shmid, raw)
		}
	} else {
		if rs, ok := seg["rows"]; !ok || rs != nil {
			t.Errorf("segments.rows = %v, want null when the real table is unknown", seg["rows"])
		}
		if st := jint(t, self, "status"); st != 3 {
			t.Errorf("status = %d, want 3 when the real shm table is unknown", st)
		}
	}

	// File slice: when the real scan is complete the owned file must be in
	// it, counted in bytes and page upper bound. When it is not (a non-root
	// runner cannot read every process), the list must be null with a reason
	// and must not claim an empty list.
	fs := jm(t, self, "files")
	if known, _ := fs["known"].(bool); known {
		files := ja(t, fs, "files")
		found := false
		for _, item := range files {
			f, ok := item.(map[string]any)
			if !ok {
				t.Fatalf("files.files entry: got %T", item)
			}
			if p, _ := f["path"].(string); p == ownedPath {
				found = true
				jwrapNum(t, f, "size_bytes", "4096")
				jwrapNum(t, f, "uid", strconv.FormatUint(uint64(uid), 10))
				jwrapNum(t, f, "page_upper_bound_bytes", "4096")
			}
		}
		if !found {
			t.Errorf("files.files has no entry for %s:\n%s", ownedPath, raw)
		}
		if n, ok := wrapperNumber(fs, "bytes"); !ok || n != "4096" {
			t.Errorf("files.bytes = %q (known=%v), want 4096", n, ok)
		}
	} else {
		if rawFiles, ok := fs["files"]; !ok || rawFiles != nil {
			t.Errorf("files.files = %v, want null when the list is unknown", fs["files"])
		}
		if reason, _ := fs["reason"].(string); reason == "" {
			t.Error("unknown file list carries no reason")
		}
		jwrapMustBeNull(t, fs, "files_count")
		if st := jint(t, self, "status"); st != 3 {
			t.Errorf("status = %d, want 3 when the file list is unknown", st)
		}
	}

	// The other uid owns nothing here: it must not see our segment or file.
	otherLine := lines[1]
	oseg := jm(t, otherLine, "segments")
	if known, _ := oseg["table_known"].(bool); known {
		for _, item := range ja(t, oseg, "rows") {
			row, ok := item.(map[string]any)
			if !ok {
				t.Fatalf("other segments.rows entry: got %T", item)
			}
			if jint(t, row, "shmid") == int(shmid) {
				t.Errorf("the other uid's slice contains our shmid %d", shmid)
			}
			if jint(t, row, "uid") != int(other) {
				t.Errorf("the other uid's slice contains a row owned by uid %d", jint(t, row, "uid"))
			}
		}
	}
	ofs := jm(t, otherLine, "files")
	if known, _ := ofs["known"].(bool); known {
		for _, item := range ja(t, ofs, "files") {
			f := item.(map[string]any)
			if p, _ := f["path"].(string); p == ownedPath {
				t.Errorf("the other uid's slice contains our file %s", ownedPath)
			}
		}
		if n, ok := wrapperNumber(ofs, "bytes"); !ok || n != "0" {
			t.Errorf("the other uid's bytes = %q (known=%v), want measured zero", n, ok)
		}
	}
}

func TestRealNDJSONUnreadableSysctlsMakeEveryWorstLineThree(t *testing.T) {
	lines, code, raw := runRealNDJSON(t, "-sys", "/nonexistent-shmwhy", "-want", "4096", "-want", "8192")
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2\n%s", len(lines), raw)
	}
	if code != 3 {
		t.Errorf("exit = %d, want 3: every line carries unreadable limits", code)
	}
	for i, m := range lines {
		lim := jm(t, m, "limits")
		jwrapMustBeNull(t, lim, "shmmax_bytes")
		jwrapMustBeNull(t, lim, "shmall_pages")
		if inc := ja(t, m, "incomplete"); len(inc) == 0 {
			t.Errorf("line %d incomplete = [], want the unreadable sysctl explained", i)
		}
		w := jm(t, m, "want")
		jn(t, w, "bytes", []string{"4096", "8192"}[i])
		js(t, jm(t, w, "sysv"), "state", "unknown")
	}
}

func TestRealNDJSONUIDDefaultDevShmReadsLiveDirectory(t *testing.T) {
	lines, code, raw := runRealNDJSON(t, "-uid", "65534")
	if len(lines) != 1 {
		t.Fatalf("lines = %d, want 1\n%s", len(lines), raw)
	}
	m := lines[0]
	js(t, jm(t, m, "scope"), "devshm", "/dev/shm")
	if code != 0 && code != 3 {
		t.Errorf("exit = %d, want 0 or 3", code)
	}
	if st := jint(t, m, "status"); st != code {
		t.Errorf("status = %d but exit = %d", st, code)
	}
	if inc := ja(t, m, "incomplete"); len(inc) > 0 && code != 3 {
		t.Errorf("incomplete has %d items but exit = %d, want 3", len(inc), code)
	}
}
