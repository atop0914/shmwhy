package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestRunSuccess(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run(func() error { return nil }, &out, &errBuf)
	if code != 0 {
		t.Errorf("exit = %d, want 0", code)
	}
	if errBuf.Len() != 0 {
		t.Errorf("stderr = %q, want empty", errBuf.String())
	}
	if !strings.Contains(out.String(), "agree") {
		t.Errorf("stdout = %q, want the agreement message", out.String())
	}
}

func TestRunFailureIsNonZero(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run(func() error { return errors.New("contract drift: field x is missing") }, &out, &errBuf)
	if code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}
	if out.Len() != 0 {
		t.Errorf("stdout = %q, want empty on failure", out.String())
	}
	if !strings.Contains(errBuf.String(), "docs-check: contract drift: field x is missing") {
		t.Errorf("stderr = %q, want the drift error", errBuf.String())
	}
}

func TestRunWithEmbeddedContract(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run(checkEmbedded, &out, &errBuf); code != 0 {
		t.Fatalf("docs-check failed on the committed contract: exit=%d stderr=%s", code, errBuf.String())
	}
	for _, want := range []string{
		"contract and reportjson document agree",
		"uidview contract and reportjson.UIDView agree",
		"readme, usage flags, links and CI agree",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("success line %q does not contain %q", out.String(), want)
		}
	}
}

func TestCheckEmbeddedCallsReadmeGate(t *testing.T) {
	old := readmeCheck
	defer func() { readmeCheck = old }()
	readmeCheck = func() error { return errors.New("readme drift") }
	err := checkEmbedded()
	if err == nil {
		t.Fatal("checkEmbedded ignored a failing README gate")
	}
	if !strings.Contains(err.Error(), "readme: readme drift") {
		t.Fatalf("error = %q, want the README gate failure wrapped as readme: ...", err)
	}
}

func TestRunNilCheckFailsClosed(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run(nil, &out, &errBuf); code != 1 {
		t.Fatalf("run(nil) = %d, want 1", code)
	}
	if out.Len() != 0 {
		t.Errorf("stdout = %q, want empty on failure", out.String())
	}
	if !strings.Contains(errBuf.String(), "docs-check:") {
		t.Errorf("stderr = %q, want a docs-check diagnostic", errBuf.String())
	}
}
