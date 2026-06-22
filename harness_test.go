package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseArgsBasic(t *testing.T) {
	o, err := parseArgs([]string{"-n", "2", "-w", "/tmp", "-t", "5m", "-v", "a.md", "b.md"})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if o.n != 2 || o.workdir != "/tmp" || o.timeout != 5*time.Minute || !o.verbose {
		t.Fatalf("opts mismatch: %+v", o)
	}
	if len(o.plans) != 2 || o.plans[0] != "a.md" || o.plans[1] != "b.md" {
		t.Fatalf("plans mismatch: %+v", o.plans)
	}
}

func TestParseArgsDefaults(t *testing.T) {
	o, err := parseArgs([]string{"x.md"})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if o.n != 3 || o.workdir != "." || o.timeout != 30*time.Minute || o.verbose {
		t.Fatalf("defaults mismatch: %+v", o)
	}
}

func TestParseArgsErrors(t *testing.T) {
	if _, err := parseArgs(nil); err == nil {
		t.Fatal("expected error for no plans")
	}
	if _, err := parseArgs([]string{"-n", "0", "x.md"}); err == nil {
		t.Fatal("expected error for n<1")
	}
}

func TestBuildPrompt(t *testing.T) {
	p := buildPrompt("/abs/plan.md", "/wd", 1, 3)
	for _, want := range []string{"/abs/plan.md", "/wd", "현재 회차: 1 / 3", "체크박스", "일찍 멈추지 마라", ".harness/"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt missing %q:\n%s", want, p)
		}
	}
}

func TestExpandHome(t *testing.T) {
	if h := expandHome("~/x"); !strings.HasSuffix(h, string(os.PathSeparator)+"x") {
		t.Errorf("expandHome ~/x = %q", h)
	}
	if expandHome("rel/path") != "rel/path" {
		t.Error("rel path changed")
	}
	if expandHome("/abs") != "/abs" {
		t.Error("abs path changed")
	}
}

func TestSlug(t *testing.T) {
	cases := map[string]string{
		"plans/auth.md": "auth",
		"a b.md":        "a-b",
		"weird:name.md": "weird-name",
	}
	for in, want := range cases {
		if got := slug(in); got != want {
			t.Errorf("slug(%q)=%q want %q", in, got, want)
		}
	}
}

func TestDurStr(t *testing.T) {
	if got := durStr(45 * time.Second); got != "45s" {
		t.Errorf("got %q", got)
	}
	if got := durStr(125 * time.Second); got != "2m05s" {
		t.Errorf("got %q", got)
	}
}

func TestEnsureGitignore(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	ensureGitignore(dir)
	b, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if !strings.Contains(string(b), ".harness/") {
		t.Fatalf(".gitignore missing .harness/: %s", b)
	}
	ensureGitignore(dir) // idempotent
	b2, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if strings.Count(string(b2), ".harness/") != 1 {
		t.Fatalf("not idempotent: %s", b2)
	}

	dir2 := t.TempDir() // .git 없음
	ensureGitignore(dir2)
	if _, err := os.Stat(filepath.Join(dir2, ".gitignore")); !os.IsNotExist(err) {
		t.Fatal("should not create .gitignore without .git")
	}
}

func withOutCapture(t *testing.T) (*bytes.Buffer, func()) {
	t.Helper()
	buf := &bytes.Buffer{}
	prev := out
	out = buf
	return buf, func() { out = prev }
}

func fakeExec(t *testing.T, fn func(ctx context.Context, o options, plan string, iter int, emit func(string)) runResult) func() {
	t.Helper()
	orig := execCall
	execCall = fn
	return func() { execCall = orig }
}

func TestRunLoopAllOK(t *testing.T) {
	buf, restore := withOutCapture(t)
	defer restore()
	defer fakeExec(t, func(ctx context.Context, o options, plan string, iter int, emit func(string)) runResult {
		emit("hello from " + plan)
		return runResult{code: 0, dur: 12 * time.Millisecond}
	})()

	o := options{n: 2, workdir: t.TempDir(), plans: []string{"auth.md"}}
	if code := run(context.Background(), o); code != 0 {
		t.Fatalf("exit=%d", code)
	}
	s := buf.String()
	for _, want := range []string{"harness v" + version, "▸ auth.md", "[1/2]", "[2/2]", "✓", "summary", "2 calls", "1/1 plans fully ok"} {
		if !strings.Contains(s, want) {
			t.Errorf("output missing %q:\n%s", want, s)
		}
	}
}

func TestRunLoopNonzeroExit(t *testing.T) {
	buf, restore := withOutCapture(t)
	defer restore()
	defer fakeExec(t, func(ctx context.Context, o options, plan string, iter int, emit func(string)) runResult {
		if iter == 1 {
			return runResult{code: 2, dur: time.Millisecond}
		}
		return runResult{code: 0, dur: time.Millisecond}
	})()

	o := options{n: 2, workdir: t.TempDir(), plans: []string{"a.md"}}
	if code := run(context.Background(), o); code != 1 {
		t.Fatalf("exit=%d want 1", code)
	}
	if !strings.Contains(buf.String(), "✗") {
		t.Errorf("expected ✗:\n%s", buf.String())
	}
}

func TestRunLoopTimeout(t *testing.T) {
	buf, restore := withOutCapture(t)
	defer restore()
	defer fakeExec(t, func(ctx context.Context, o options, plan string, iter int, emit func(string)) runResult {
		return runResult{timeout: true, dur: 30 * time.Minute}
	})()

	o := options{n: 1, workdir: t.TempDir(), plans: []string{"a.md"}}
	run(context.Background(), o)
	if !strings.Contains(buf.String(), "timed out") {
		t.Errorf("expected timeout marker:\n%s", buf.String())
	}
}

func TestRunLoopVerboseEmits(t *testing.T) {
	buf, restore := withOutCapture(t)
	defer restore()
	defer fakeExec(t, func(ctx context.Context, o options, plan string, iter int, emit func(string)) runResult {
		emit("agent says hi")
		return runResult{code: 0, dur: time.Millisecond}
	})()

	o := options{n: 1, workdir: t.TempDir(), verbose: true, plans: []string{"a.md"}}
	run(context.Background(), o)
	if !strings.Contains(buf.String(), "agent says hi") {
		t.Errorf("expected agent line:\n%s", buf.String())
	}
}
