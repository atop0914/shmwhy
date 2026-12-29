package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func jm(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("missing key %q in %v", key, m)
	}
	obj, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%s: got %T, want object", key, v)
	}
	return obj
}

func ja(t *testing.T, m map[string]any, key string) []any {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("missing key %q", key)
	}
	arr, ok := v.([]any)
	if !ok {
		t.Fatalf("%s: got %T (%v), want array (null is not an empty list)", key, v, v)
	}
	return arr
}

func js(t *testing.T, m map[string]any, key, want string) {
	t.Helper()
	v, ok := m[key].(string)
	if !ok {
		t.Fatalf("%s: got %T, want string", key, m[key])
	}
	if v != want {
		t.Errorf("%s = %q, want %q", key, v, want)
	}
}

func jn(t *testing.T, m map[string]any, key, want string) {
	t.Helper()
	n, ok := m[key].(json.Number)
	if !ok {
		t.Fatalf("%s: got %T (%v), want number", key, m[key], m[key])
	}
	if n.String() != want {
		t.Errorf("%s = %s, want %s", key, n.String(), want)
	}
}

func jb(t *testing.T, m map[string]any, key string, want bool) {
	t.Helper()
	b, ok := m[key].(bool)
	if !ok {
		t.Fatalf("%s: got %T, want bool", key, m[key])
	}
	if b != want {
		t.Errorf("%s = %v, want %v", key, b, want)
	}
}

func jnull(t *testing.T, m map[string]any, key string) {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("missing key %q", key)
	}
	if v != nil {
		t.Errorf("%s = %v, want null", key, v)
	}
}

func jwrap(t *testing.T, m map[string]any, key string) (any, string) {
	t.Helper()
	w := jm(t, m, key)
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

func jwrapNum(t *testing.T, m map[string]any, key, want string) {
	t.Helper()
	val, _ := jwrap(t, m, key)
	n, ok := val.(json.Number)
	if !ok {
		t.Fatalf("%s.value: got %T (%v), want number %s", key, val, val, want)
	}
	if n.String() != want {
		t.Errorf("%s.value = %s, want %s", key, n.String(), want)
	}
}

func jwrapNull(t *testing.T, m map[string]any, key, reasonContains string) {
	t.Helper()
	val, reason := jwrap(t, m, key)
	if val != nil {
		t.Errorf("%s.value = %v, want null", key, val)
	}
	if !strings.Contains(reason, reasonContains) {
		t.Errorf("%s.reason = %q, want it to contain %q", key, reason, reasonContains)
	}
}

func decodeJSONReport(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, data)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		t.Errorf("stdout has trailing content after the JSON document: %v", err)
	}
	if !bytes.HasSuffix(data, []byte("}\n")) {
		t.Errorf("JSON output does not end with a newline after the closing brace")
	}
	return m
}

// runJSON runs shmwhy with -json and expects a valid JSON document on stdout
// and nothing on stderr.
func runJSON(t *testing.T, f fixture, extra ...string) (map[string]any, int, string) {
	t.Helper()
	args := append(append([]string{}, f.args()...), "-json")
	args = append(args, extra...)
	var out, errBuf bytes.Buffer
	code := run(args, &out, &errBuf)
	if errBuf.Len() != 0 {
		t.Errorf("stderr = %q, want empty", errBuf.String())
	}
	m := decodeJSONReport(t, out.Bytes())
	return m, code, out.String()
}

func TestRunJSONCompleteFixture(t *testing.T) {
	f := newFixture(t)
	m, code, raw := runJSON(t, f)
	if code != 0 {
		t.Fatalf("exit = %d, want 0\n%s", code, raw)
	}
	if !strings.HasPrefix(raw, "{\n  \"schema_version\": 1,\n") {
		t.Errorf("JSON output does not start with the fixed two-space header:\n%.120s", raw)
	}
	if strings.Contains(raw, "\nsysv shared memory") || strings.Contains(raw, "\nincomplete\n") {
		t.Errorf("text report leaked into JSON stdout:\n%s", raw)
	}
	jn(t, m, "schema_version", "1")

	lim := jm(t, m, "limits")
	jwrapNum(t, lim, "shmmax_bytes", "68719476736")
	jwrapNum(t, lim, "shmall_pages", "268435456")
	jwrapNum(t, lim, "shmall_bytes", "1099511627776")
	jwrapNum(t, lim, "shmmni_segments", "4096")

	env := jm(t, m, "environment")
	ipc := jm(t, env, "ipc_namespace")
	// The fixture has no namespace links or uid_map: environment statements
	// are unknown with reasons and do not affect the exit status.
	js(t, ipc, "state", "unknown")
	ds := jm(t, env, "devshm")
	js(t, ds, "path", f.devshm)
	js(t, ds, "state", "found")
	js(t, ds, "fstype", "tmpfs")
	js(t, jm(t, env, "user_namespace"), "state", "unknown")

	led := jm(t, m, "ledger")
	jb(t, led, "table_known", true)
	tot := jm(t, led, "totals")
	jn(t, tot, "segments", "3")
	jn(t, tot, "attached", "2")
	jn(t, tot, "marked_for_deletion", "1")
	jn(t, tot, "unattached", "1")
	jn(t, tot, "impossible", "0")
	jn(t, tot, "bytes", "24576")
	jn(t, tot, "attached_bytes", "8192")
	rows := ja(t, led, "rows")
	if len(rows) != 3 {
		t.Fatalf("rows len = %d, want 3", len(rows))
	}
	r0 := rows[0].(map[string]any)
	jn(t, r0, "shmid", "0")
	jn(t, r0, "key", "305419896")
	jn(t, r0, "size_bytes", "4096")
	jn(t, r0, "nattch", "1")
	js(t, r0, "perms", "0600")
	js(t, r0, "state", "attached")
	jb(t, r0, "dest", false)
	jb(t, r0, "locked", false)
	jb(t, r0, "attributed", true)
	hs := ja(t, r0, "holders")
	if len(hs) != 2 || hs[0].(json.Number).String() != "100" || hs[1].(json.Number).String() != "200" {
		t.Errorf("row 0 holders = %v, want [100 200]", hs)
	}
	js(t, r0, "note", "")

	r1 := rows[1].(map[string]any)
	jn(t, r1, "shmid", "1")
	jn(t, r1, "key", "0")
	js(t, r1, "perms", "1600")
	js(t, r1, "state", "marked-for-deletion")
	jb(t, r1, "dest", true)
	jb(t, r1, "locked", false)
	jb(t, r1, "attributed", false)
	jnull(t, r1, "holders")
	js(t, r1, "note", "not attributable (removed, key 0)")

	r2 := rows[2].(map[string]any)
	jn(t, r2, "shmid", "2")
	jn(t, r2, "key", "0")
	jn(t, r2, "size_bytes", "16384")
	jn(t, r2, "nattch", "0")
	js(t, r2, "state", "unattached")
	jb(t, r2, "attributed", false)
	jnull(t, r2, "holders")
	js(t, r2, "note", "not attributable (private, key 0)")

	uids := ja(t, led, "by_uid")
	if len(uids) != 2 {
		t.Fatalf("by_uid len = %d, want 2", len(uids))
	}
	u0 := uids[0].(map[string]any)
	jn(t, u0, "uid", "1000")
	jn(t, u0, "segments", "1")
	jn(t, u0, "attached", "0")
	jn(t, u0, "bytes", "16384")
	jn(t, u0, "attached_bytes", "0")
	u1 := uids[1].(map[string]any)
	jn(t, u1, "uid", "0")
	jn(t, u1, "segments", "2")
	jn(t, u1, "attached", "2")
	jn(t, u1, "bytes", "8192")
	jn(t, u1, "attached_bytes", "8192")

	maps := jm(t, m, "maps")
	js(t, maps, "list_reason", "")
	procs := jm(t, maps, "processes")
	jn(t, procs, "seen", "2")
	jn(t, procs, "read", "2")
	jn(t, procs, "vanished", "0")
	jn(t, procs, "unreadable", "0")
	jwrapNum(t, maps, "private_mappings", "1")
	ph := ja(t, maps, "private_holders")
	if len(ph) != 1 || ph[0].(json.Number).String() != "200" {
		t.Errorf("private_holders = %v, want [200]", ph)
	}
	if rr := ja(t, maps, "removed_key_mappings"); len(rr) != 0 {
		t.Errorf("removed_key_mappings = %v, want []", rr)
	}
	jwrapNum(t, maps, "malformed_names", "0")

	sem := jm(t, m, "sem")
	jb(t, sem, "table_known", true)
	jwrapNum(t, sem, "sets", "0")
	jwrapNum(t, sem, "semaphores", "0")
	jn(t, jm(t, sem, "limits"), "semmsl", "32000")
	if arr := ja(t, sem, "rows"); len(arr) != 0 {
		t.Errorf("sem.rows = %v, want []", arr)
	}
	if arr := ja(t, sem, "by_uid"); len(arr) != 0 {
		t.Errorf("sem.by_uid = %v, want []", arr)
	}

	msg := jm(t, m, "msg")
	jb(t, msg, "table_known", true)
	jwrapNum(t, msg, "queues", "0")
	jwrapNum(t, msg, "queued_bytes", "0")
	jwrapNum(t, jm(t, msg, "limits"), "msgmni", "32000")
	if arr := ja(t, msg, "rows"); len(arr) != 0 {
		t.Errorf("msg.rows = %v, want []", arr)
	}

	pos := jm(t, m, "posix")
	js(t, pos, "devshm", f.devshm)
	pm := jm(t, pos, "mount")
	jb(t, pm, "mountinfo_known", true)
	jb(t, pm, "found", true)
	js(t, pm, "fstype", "tmpfs")
	js(t, jm(t, pm, "size_compare"), "state", "not-declared")
	capj := jm(t, pos, "capacity")
	jb(t, capj, "known", true)
	// The capacity numbers come from a live statfs; check their wrapper
	// shape rather than the host's current block counts.
	jwrapNum(t, capj, "block_size_bytes", "4096")
	jwrap(t, capj, "total_bytes")
	jwrap(t, capj, "avail_bytes")
	dir := jm(t, pos, "directory")
	jb(t, dir, "known", true)
	jwrapNum(t, dir, "files", "0")
	jwrapNum(t, dir, "bytes", "0")
	js(t, dir, "disclosure", "unlinked-but-open files are not in this directory listing and are not counted here")

	files := jm(t, m, "files")
	js(t, files, "devshm", f.devshm)
	jb(t, files, "pages_known", true)
	jb(t, files, "entries_known", true)
	jb(t, files, "scan_incomplete", false)
	scan := jm(t, files, "scan")
	jn(t, scan, "processes_scanned", "2")
	jn(t, scan, "processes_seen", "2")
	if arr := ja(t, scan, "gaps"); len(arr) != 0 {
		t.Errorf("scan.gaps = %v, want []", arr)
	}
	if arr := ja(t, files, "files"); len(arr) != 0 {
		t.Errorf("files.files = %v, want []", arr)
	}
	ua := jm(t, files, "unaccounted")
	jb(t, ua, "known", true)
	jwrapNum(t, ua, "page_upper_bound_bytes", "0")

	jnull(t, m, "want")
	if arr := ja(t, m, "incomplete"); len(arr) != 0 {
		t.Errorf("incomplete = %v, want []", arr)
	}
}

func normalizeLiveText(s string) string {
	dyn := regexp.MustCompile(`(?m)^  (total \d+ bytes.*|inodes: .*)$`)
	statfsUsed := regexp.MustCompile(`^(  unaccounted: statfs used )\d+( bytes - page upper bound \d+ bytes = )\d+( bytes.*)$`)
	s = dyn.ReplaceAllString(s, "")
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if m := statfsUsed.FindStringSubmatch(line); m != nil {
			lines[i] = m[1] + "N" + m[2] + "N" + m[3]
		}
	}
	return strings.Join(lines, "\n")
}

func TestRunJSONFalseLeavesTextUnchanged(t *testing.T) {
	f := newFixture(t)
	var outText, errText, outFalse, errFalse bytes.Buffer
	if code := run(f.args(), &outText, &errText); code != 0 {
		t.Fatalf("text exit = %d: %s", code, errText.String())
	}
	if code := run(append(append([]string{}, f.args()...), "-json=false"), &outFalse, &errFalse); code != 0 {
		t.Fatalf("-json=false exit = %d: %s", code, errFalse.String())
	}
	if errFalse.Len() != 0 {
		t.Errorf("-json=false stderr = %q, want empty", errFalse.String())
	}
	if strings.HasPrefix(strings.TrimSpace(outFalse.String()), "{") {
		t.Error("-json=false produced JSON")
	}
	if normalizeLiveText(outText.String()) != normalizeLiveText(outFalse.String()) {
		t.Errorf("-json=false changed the text report:\n--- without flag ---\n%s\n--- with -json=false ---\n%s", outText.String(), outFalse.String())
	}
}

func TestRunJSONExitCodesMatchText(t *testing.T) {
	t.Run("complete 0", func(t *testing.T) {
		f := newFixture(t)
		var textOut, textErr bytes.Buffer
		if code := run(f.args(), &textOut, &textErr); code != 0 {
			t.Fatalf("text exit = %d, want 0: %s", code, textErr.String())
		}
		m, code, _ := runJSON(t, f)
		if code != 0 {
			t.Fatalf("json exit = %d, want 0", code)
		}
		jnull(t, m, "want")
		if inc := ja(t, m, "incomplete"); len(inc) != 0 {
			t.Errorf("incomplete = %v, want []", inc)
		}
	})

	t.Run("fits 0 with -want", func(t *testing.T) {
		f := newFixture(t)
		hugeSysV(t, f)
		textOut, textCode := runWant(t, f, 1000)
		if textCode != 0 {
			t.Fatalf("text exit = %d, want 0:\n%s", textCode, textOut)
		}
		if !strings.Contains(textOut, "  sysv: fits: ") || !strings.Contains(textOut, "  posix: fits: ") {
			t.Fatalf("text report is not fits/fits:\n%s", textOut)
		}
		m, code, _ := runJSON(t, f, "-want", "1000")
		if code != textCode {
			t.Errorf("json exit = %d, text exit = %d", code, textCode)
		}
		w := jm(t, m, "want")
		jn(t, w, "bytes", "1000")
		sv := jm(t, w, "sysv")
		js(t, sv, "state", "fits")
		if s, _ := sv["summary"].(string); s == "" {
			t.Error("sysv fits verdict has an empty summary")
		}
		if r := ja(t, sv, "reasons"); len(r) != 0 {
			t.Errorf("sysv fits reasons = %v, want []", r)
		}
		pv := jm(t, w, "posix")
		js(t, pv, "state", "fits")
		if r := ja(t, pv, "reasons"); len(r) != 0 {
			t.Errorf("posix fits reasons = %v, want []", r)
		}
		jnull(t, w, "probe")
	})

	t.Run("blocked 1 with -want", func(t *testing.T) {
		f := newFixture(t)
		// 100 GB is above the fixture's shmmax (68719476736 bytes).
		const wantBytes = "100000000000"
		textOut, textCode := runWant(t, f, 100000000000)
		if textCode != 1 {
			t.Fatalf("text exit = %d, want 1:\n%s", textCode, textOut)
		}
		if !strings.Contains(textOut, "  sysv: blocked: ") {
			t.Fatalf("text report is not blocked:\n%s", textOut)
		}
		m, code, _ := runJSON(t, f, "-want", wantBytes)
		if code != textCode {
			t.Errorf("json exit = %d, text exit = %d", code, textCode)
		}
		w := jm(t, m, "want")
		jn(t, w, "bytes", wantBytes)
		sv := jm(t, w, "sysv")
		js(t, sv, "state", "blocked")
		js(t, sv, "summary", "")
		reasons := ja(t, sv, "reasons")
		if len(reasons) == 0 {
			t.Fatal("blocked verdict has no reasons")
		}
		r0 := reasons[0].(map[string]any)
		js(t, r0, "code", "shmmax")
		// 100000000000 - 68719476736
		jwrapNum(t, r0, "shortfall", "31280523264")
		if s, _ := r0["text"].(string); !strings.Contains(s, "shmmax is 68719476736 bytes") {
			t.Errorf("reason text = %q, want the shmmax explanation", s)
		}
		pv := jm(t, w, "posix")
		if st := pv["state"]; st != "fits" && st != "blocked" {
			t.Errorf("posix state = %v, want fits or blocked on the live temp filesystem", st)
		}
		jnull(t, w, "probe")
	})

	t.Run("unknown verdict 3", func(t *testing.T) {
		f := newFixture(t)
		if err := os.Remove(filepath.Join(f.sys, "kernel", "shmmax")); err != nil {
			t.Fatal(err)
		}
		textOut, textCode := runWant(t, f, 1000)
		if textCode != 3 {
			t.Fatalf("text exit = %d, want 3:\n%s", textCode, textOut)
		}
		if !strings.Contains(textOut, "  sysv: unknown: shmmax is unknown") {
			t.Fatalf("text report is not an unknown verdict:\n%s", textOut)
		}
		m, code, _ := runJSON(t, f, "-want", "1000")
		if code != textCode {
			t.Errorf("json exit = %d, text exit = %d", code, textCode)
		}
		w := jm(t, m, "want")
		sv := jm(t, w, "sysv")
		js(t, sv, "state", "unknown")
		js(t, sv, "summary", "")
		reasons := ja(t, sv, "reasons")
		if len(reasons) == 0 {
			t.Fatal("unknown verdict has no reasons")
		}
		found := false
		for _, raw := range reasons {
			r := raw.(map[string]any)
			if r["code"] == "shmmax" {
				found = true
				jwrapNull(t, r, "shortfall", "no shortfall")
				if !strings.Contains(r["text"].(string), "shmmax is unknown") {
					t.Errorf("shmmax reason text = %q", r["text"])
				}
			}
		}
		if !found {
			t.Errorf("unknown verdict reasons %v do not include shmmax", reasons)
		}
		inc := ja(t, m, "incomplete")
		if len(inc) == 0 {
			t.Error("incomplete = [], want the unreadable shmmax problem")
		}
		joined := ""
		for _, v := range inc {
			joined += v.(string) + "\n"
		}
		if !strings.Contains(joined, "shm shmmax:") {
			t.Errorf("incomplete = %q, want a shm shmmax problem", joined)
		}
	})

	t.Run("incomplete report 3", func(t *testing.T) {
		f := newFixture(t)
		if err := os.Remove(filepath.Join(f.proc, "sysvipc", "sem")); err != nil {
			t.Fatal(err)
		}
		textOut, textErr := bytes.Buffer{}, bytes.Buffer{}
		textCode := run(f.args(), &textOut, &textErr)
		if textCode != 3 {
			t.Fatalf("text exit = %d, want 3:\n%s", textCode, textOut.String())
		}
		if !strings.Contains(textOut.String(), "incomplete") || !strings.Contains(textOut.String(), "sem table:") {
			t.Fatalf("text report does not show the incomplete sem table:\n%s", textOut.String())
		}
		m, code, _ := runJSON(t, f)
		if code != textCode {
			t.Errorf("json exit = %d, text exit = %d", code, textCode)
		}
		sem := jm(t, m, "sem")
		jb(t, sem, "table_known", false)
		if r, _ := sem["table_reason"].(string); !strings.Contains(r, "sysvipc/sem") {
			t.Errorf("sem.table_reason = %q, want the read error naming sysvipc/sem", r)
		}
		jwrapNull(t, sem, "sets", "sysvipc/sem")
		jnull(t, sem, "rows")
		jnull(t, sem, "by_uid")
		inc := ja(t, m, "incomplete")
		if len(inc) == 0 {
			t.Fatal("incomplete = [], want the sem problem")
		}
		joined := ""
		for _, v := range inc {
			joined += v.(string) + "\n"
		}
		if !strings.Contains(joined, "sem table:") {
			t.Errorf("incomplete = %q, want a sem table problem", joined)
		}
	})
}

func TestRunJSONWithProbe(t *testing.T) {
	f := newFixture(t)
	hugeSysV(t, f)
	// The probe's cleanup verification re-reads this proc's shm table. Keep
	// the captured table empty so a real shmid that happens to equal a
	// fixture row's shmid can never look like a leftover probe segment.
	writeFile(t, filepath.Join(f.proc, "sysvipc", "shm"), testHeader+"\n")
	m, code, raw := runJSON(t, f, "-want", "1000", "-probe")
	w := jm(t, m, "want")
	pr := jm(t, w, "probe")
	for _, name := range []string{"sysv", "posix"} {
		o := jm(t, pr, name)
		ev, _ := o["evidence"].(string)
		if ev != "granted" && ev != "refused" && ev != "no-evidence" {
			t.Errorf("%s probe evidence = %q, want granted/refused/no-evidence", name, ev)
		}
		vb, _ := o["verdict_before"].(string)
		if vb != "fits" && vb != "blocked" && vb != "unknown" {
			t.Errorf("%s probe verdict_before = %q", name, vb)
		}
		js(t, o, "problem", "")
		if act, _ := o["action"].(string); act == "" {
			t.Errorf("%s probe action is empty", name)
		}
		if eff, _ := o["effect"].(string); eff == "" {
			t.Errorf("%s probe effect is empty", name)
		}
	}
	// The exit status must agree with the JSON document's own content.
	sv := jm(t, w, "sysv")
	pv := jm(t, w, "posix")
	wantCode := 0
	if len(ja(t, m, "incomplete")) > 0 {
		wantCode = 3
	}
	switch {
	case sv["state"] == "unknown" || pv["state"] == "unknown":
		wantCode = 3
	case sv["state"] == "blocked" || pv["state"] == "blocked":
		wantCode = 1
	}
	if code != wantCode {
		t.Errorf("json exit = %d, want %d derived from the document:\n%s", code, wantCode, raw)
	}
	if inc := ja(t, m, "incomplete"); len(inc) != 0 {
		t.Errorf("incomplete = %v, want [] on a clean probe run", inc)
	}
}

func TestRunJSONFlagOrderDoesNotMatter(t *testing.T) {
	f := newFixture(t)
	// Put -json first and last; both must produce the same ledger and
	// environment sections (live statfs numbers may differ between runs).
	argsA := append([]string{"-json"}, f.args()...)
	argsB := append(append([]string{}, f.args()...), "-json")
	var outA, outB, errA, errB bytes.Buffer
	if code := run(argsA, &outA, &errA); code != 0 {
		t.Fatalf("-json first exit = %d: %s", code, errA.String())
	}
	if code := run(argsB, &outB, &errB); code != 0 {
		t.Fatalf("-json last exit = %d: %s", code, errB.String())
	}
	a := decodeJSONReport(t, outA.Bytes())
	b := decodeJSONReport(t, outB.Bytes())
	for _, key := range []string{"schema_version", "limits", "environment", "ledger", "maps", "sem", "want", "incomplete"} {
		ja, _ := json.Marshal(a[key])
		jb, _ := json.Marshal(b[key])
		if !bytes.Equal(ja, jb) {
			t.Errorf("flag order changed %s:\n%s\n%s", key, ja, jb)
		}
	}
}

func TestRunJSONUsageErrorsAndHelp(t *testing.T) {
	f := newFixture(t)
	cases := []struct {
		name string
		args []string
		code int
		want string
	}{
		{"probe without want", append(append([]string{}, f.args()...), "-json", "-probe"), 2, "-probe requires -want N"},
		{"unknown flag", []string{"-json", "-bogus"}, 2, "flag provided but not defined"},
		{"positional argument", append(append([]string{}, f.args()...), "-json", "extra"), 2, `unexpected argument "extra"`},
		{"invalid want", append(append([]string{}, f.args()...), "-json", "-want", "0"), 2, "byte count must be greater than zero"},
		{"help", []string{"-json", "-h"}, 0, "usage: shmwhy"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			if code := run(tc.args, &out, &errBuf); code != tc.code {
				t.Errorf("exit = %d, want %d; stderr=%s", code, tc.code, errBuf.String())
			}
			if out.Len() != 0 {
				t.Errorf("stdout = %q, want empty", out.String())
			}
			if !strings.Contains(errBuf.String(), tc.want) {
				t.Errorf("stderr = %q, want substring %q", errBuf.String(), tc.want)
			}
		})
	}
}

func TestRunJSONHelpMentionsJSON(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"-h"}, &out, &errBuf); code != 0 {
		t.Fatalf("exit = %d, want 0", code)
	}
	if out.Len() != 0 {
		t.Errorf("stdout = %q, want empty", out.String())
	}
	for _, want := range []string{"[-json]", "-json", "JSON document on stdout", "null means", "0 and [] mean measured and empty"} {
		if !strings.Contains(errBuf.String(), want) {
			t.Errorf("usage text does not contain %q:\n%s", want, errBuf.String())
		}
	}
}

func TestRunJSONWriteFailureIsNotExitZero(t *testing.T) {
	f := newFixture(t)
	var errBuf bytes.Buffer
	args := append(append([]string{}, f.args()...), "-json")
	code := run(args, failWriter{}, &errBuf)
	if code != 3 {
		t.Fatalf("exit = %d, want 3 on write failure", code)
	}
	if !strings.Contains(errBuf.String(), "shmwhy: write report: ") {
		t.Errorf("stderr = %q, want write report message", errBuf.String())
	}
}
