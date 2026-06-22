// harness.go — 작은 CLI. plan 파일마다 `claude -p` 를 N회 반복 호출해
// 코딩 에이전트가 plan을 끝까지 구현하도록 강제한다.
//
//	실행: go run harness.go [-n N] [-w DIR] [-t DURATION] [-v] plan.md [...]
//	빌드: go build -o harness harness.go
//
// 단일 파일 + 표준 라이브러리만. "반 스크린짜리 쉘스크립트 대용".
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const version = "0.1.0"

// out 은 모든 디스플레이 출력 대상. 테스트에서 버퍼로 교체 가능.
var out io.Writer = os.Stdout

// ── 옵션 ──────────────────────────────────────────────────────────────────

type options struct {
	n       int
	workdir string
	timeout time.Duration
	verbose bool
	plans   []string
}

func parseArgs(args []string) (options, error) {
	o := options{timeout: 30 * time.Minute}
	fs := flag.NewFlagSet("harness", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = usage
	fs.IntVar(&o.n, "n", 3, "plan당 반복 회수")
	fs.StringVar(&o.workdir, "w", "", "작업 디렉토리")
	fs.DurationVar(&o.timeout, "t", 30*time.Minute, "호출 1회 타임아웃")
	fs.BoolVar(&o.verbose, "v", false, "에이전트 출력 실시간 출력")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	o.plans = fs.Args()
	if len(o.plans) == 0 {
		usage()
		return o, errors.New("plan 파일이 주어지지 않았습니다")
	}
	if o.n < 1 {
		usage()
		return o, fmt.Errorf("-n 은 1 이상이어야 합니다 (입력: %d)", o.n)
	}
	if o.workdir == "" {
		o.workdir = "."
	}
	o.workdir = expandHome(o.workdir)
	for i := range o.plans {
		o.plans[i] = expandHome(o.plans[i])
	}
	return o, nil
}

func usage() {
	fmt.Fprintf(os.Stderr, "harness v%s — plan마다 claude -p 를 N회 반복 호출한다.\n\n", version)
	fmt.Fprintln(os.Stderr, "사용: go run harness.go [-n N] [-w DIR] [-t DURATION] [-v] plan.md [...]")
	fmt.Fprintln(os.Stderr, "  -n int        plan당 반복 회수 (기본 3)")
	fmt.Fprintln(os.Stderr, "  -w dir        작업 디렉토리 (기본 현재 디렉토리, ~ 확장)")
	fmt.Fprintln(os.Stderr, "  -t duration   호출 1회 타임아웃 (기본 30m)")
	fmt.Fprintln(os.Stderr, "  -v            에이전트 출력 실시간 출력")
}

func expandHome(p string) string {
	h, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	if p == "~" {
		return h
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(h, p[2:])
	}
	return p
}

// ── 프롬프트 ───────────────────────────────────────────────────────────────

const promptTpl = `당신은 계획(plan)을 이어서 구현하는 자율 코딩 에이전트입니다.

plan 파일: %s   (이 파일을 읽으세요)
작업 디렉토리: %s
현재 회차: %d / %d

1. 위 plan 파일을 읽는다.
2. 저장소를 점검해 아직 구현되지 않은 부분을 찾는다.
3. 다음 미구현 항목들을 구현한다. 완료한 항목은 plan의 체크박스(- [ ] → - [x])를 갱신한다.
4. 일찍 멈추지 마라. plan이 모두 끝나거나 정말 막히는 부분이 있을 때까지 진행하고, 막혔다면 그 사유를 밝혀라.

.harness/ 디렉토리는 무시해라 (harness 로그이므로 작업 대상이 아님).`

func buildPrompt(absPath, workdir string, iter, n int) string {
	return fmt.Sprintf(promptTpl, absPath, workdir, iter, n)
}

// ── 디스플레이 ─────────────────────────────────────────────────────────────

const (
	cReset  = "\x1b[0m"
	cBold   = "\x1b[1m"
	cDim    = "\x1b[2m"
	cRed    = "\x1b[31m"
	cGreen  = "\x1b[32m"
	cYellow = "\x1b[33m"
	cCyan   = "\x1b[36m"
)

var spinFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// isTTY 는 w가 문자 디바이스(터미널)인지 판별. 테스트의 버퍼는 false.
func isTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

func paint(color bool, c, s string) string {
	if !color {
		return s
	}
	return c + s + cReset
}

type ui struct {
	w       io.Writer
	mu      *sync.Mutex
	color   bool // 색 사용 여부
	spin    bool // 스피너 사용 여부 (true && !verbose 일 때만 회전)
	verbose bool
}

func newUI(verbose bool) *ui {
	tty := isTTY(out)
	return &ui{
		w:       out,
		mu:      &sync.Mutex{},
		color:   tty && os.Getenv("NO_COLOR") == "",
		spin:    tty,
		verbose: verbose,
	}
}

func (u *ui) write(s string) {
	u.mu.Lock()
	fmt.Fprint(u.w, s)
	u.mu.Unlock()
}

func (u *ui) header(o options) {
	wd, _ := filepath.Abs(o.workdir)
	plural := "plans"
	if len(o.plans) == 1 {
		plural = "plan"
	}
	u.write("\n" + paint(u.color, cBold+cCyan, "harness") + paint(u.color, cDim, " v"+version) + "  " +
		fmt.Sprintf("%d %s · %d iter each\n", len(o.plans), plural, o.n))
	u.write(paint(u.color, cDim, "workdir: "+wd) + "\n\n")
}

func (u *ui) planStart(name string) { u.write(paint(u.color, cBold+cCyan, "▸ "+name) + "\n") }

func (u *ui) iterStart(i, n int) *spinner {
	sp := &spinner{w: u.w, mu: u.mu, enabled: u.spin && !u.verbose, color: u.color, i: i, n: n}
	sp.start()
	return sp
}

func (u *ui) iterDone(sp *spinner, i, n int, res runResult) {
	sp.stop()
	sym, note := paint(u.color, cGreen, "✓"), "done "+durStr(res.dur)
	switch {
	case res.timeout:
		sym = paint(u.color, cYellow, "⏱")
		note = paint(u.color, cYellow, "timed out after "+durStr(res.dur))
	case res.code != 0:
		sym = paint(u.color, cRed, "✗")
		note = paint(u.color, cRed, fmt.Sprintf("exit %d (%s)", res.code, durStr(res.dur)))
	}
	u.write(fmt.Sprintf("  %s  %s  %s\n", sym, paint(u.color, cDim, fmt.Sprintf("[%d/%d]", i, n)), note))
}

func (u *ui) agentLine(line string) { u.write("  " + paint(u.color, cDim, line) + "\n") }

func (u *ui) planDone(name string, ok bool) {
	mark, msg := paint(u.color, cGreen, "✓"), "finished"
	if !ok {
		mark, msg = paint(u.color, cYellow, "~"), "finished with issues"
	}
	u.write(fmt.Sprintf("  %s %s\n\n", mark, paint(u.color, cDim, name+" "+msg)))
}

func (u *ui) summary(plans []planResult, total time.Duration) {
	u.write(paint(u.color, cBold, "── summary ") + strings.Repeat("─", 28) + cReset + "\n")
	calls, okPlans := 0, 0
	for _, p := range plans {
		var row strings.Builder
		allOK := true
		for _, r := range p.iters {
			c := paint(u.color, cGreen, "✓")
			switch {
			case r.timeout:
				c = paint(u.color, cYellow, "⏱")
				allOK = false
			case r.code != 0:
				c = paint(u.color, cRed, "✗")
				allOK = false
			}
			row.WriteString(c)
		}
		calls += len(p.iters)
		if allOK {
			okPlans++
		}
		u.write(fmt.Sprintf("  %-22s %s\n", p.name, row.String()))
	}
	u.write("\n" + paint(u.color, cDim,
		fmt.Sprintf("  %d calls · %d/%d plans fully ok · %s\n", calls, okPlans, len(plans), durStr(total))) + "\n")
}

type spinner struct {
	w       io.Writer
	mu      *sync.Mutex
	enabled bool
	color   bool
	i, n    int
	startAt time.Time
	stopCh  chan struct{}
	doneCh  chan struct{}
}

func (s *spinner) start() {
	if !s.enabled {
		return
	}
	s.startAt = time.Now()
	s.stopCh = make(chan struct{})
	s.doneCh = make(chan struct{})
	go func() {
		defer close(s.doneCh)
		tk := time.NewTicker(100 * time.Millisecond)
		defer tk.Stop()
		for f := 0; ; f++ {
			s.mu.Lock()
			fmt.Fprintf(s.w, "\r%s [%d/%d] running… %s",
				paint(s.color, cCyan, spinFrames[f%len(spinFrames)]), s.i, s.n, durStr(time.Since(s.startAt)))
			s.mu.Unlock()
			select {
			case <-s.stopCh:
				return
			case <-tk.C:
			}
		}
	}()
}

func (s *spinner) stop() {
	if !s.enabled {
		return
	}
	close(s.stopCh)
	<-s.doneCh
	s.mu.Lock()
	fmt.Fprint(s.w, "\r\x1b[K")
	s.mu.Unlock()
}

// ── 실행 ────────────────────────────────────────────────────────────────────

type runResult struct {
	code    int
	timeout bool
	dur     time.Duration
}

type planResult struct {
	name  string
	iters []runResult
}

// execCall 은 claude -p 호출 1회분. 테스트에서 페이크로 교체 가능.
var execCall = realExecCall

func realExecCall(ctx context.Context, o options, plan string, iter int, emit func(string)) runResult {
	start := time.Now()
	abs := absPlan(o.workdir, plan)
	prompt := buildPrompt(abs, o.workdir, iter, o.n)

	cmd := exec.CommandContext(ctx, "claude", "-p", prompt)
	cmd.Dir = o.workdir
	// 취소/타임아웃 시 SIGINT → 5초 후 강제 kill (Go 1.20+ Cancel/WaitDelay).
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			_ = cmd.Process.Signal(os.Interrupt)
		}
		return nil
	}
	cmd.WaitDelay = 5 * time.Second

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		emit("stdout pipe 오류: " + err.Error())
		return runResult{code: -1, dur: time.Since(start)}
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		emit("stderr pipe 오류: " + err.Error())
		return runResult{code: -1, dur: time.Since(start)}
	}
	logf := openLog(o.workdir, plan, iter)
	defer logf.Close()

	if err := cmd.Start(); err != nil {
		emit("'claude' 실행 실패: " + err.Error())
		return runResult{code: -1, dur: time.Since(start)}
	}

	// 파이프 분리: 로그 파일엔 항상 평문, 터미널엔 verbose 일 때만.
	var wg sync.WaitGroup
	scan := func(r io.Reader) {
		defer wg.Done()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			line := sc.Text()
			fmt.Fprintln(logf, line)
			emit(line)
		}
	}
	wg.Add(2)
	go scan(stdout)
	go scan(stderr)
	wg.Wait()

	err = cmd.Wait()
	dur := time.Since(start)
	res := runResult{dur: dur}
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		res.timeout = true
	case err != nil:
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			res.code = ee.ExitCode()
		} else {
			res.code = -1
		}
	}
	return res
}

func openLog(workdir, plan string, iter int) io.WriteCloser {
	dir := filepath.Join(workdir, ".harness", "logs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nopWC{io.Discard}
	}
	f, err := os.Create(filepath.Join(dir, slug(plan)+fmt.Sprintf("-%d.log", iter)))
	if err != nil {
		return nopWC{io.Discard}
	}
	return f
}

type nopWC struct{ io.Writer }

func (nopWC) Close() error { return nil }

// ensureGitignore 은 git 저장소일 때 <workdir>/.gitignore 에 ".harness/" 를
// idempotent 하게 추가해 로그가 커밋되지 않게 한다.
func ensureGitignore(workdir string) {
	if _, err := os.Stat(filepath.Join(workdir, ".git")); err != nil {
		return
	}
	const token = ".harness/"
	gi := filepath.Join(workdir, ".gitignore")
	data, _ := os.ReadFile(gi)
	if strings.Contains(string(data), token) {
		return
	}
	body := string(data)
	if len(body) > 0 && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	body += token + "\n"
	_ = os.WriteFile(gi, []byte(body), 0o644)
}

func absPlan(workdir, plan string) string {
	if filepath.IsAbs(plan) {
		return plan
	}
	abs, err := filepath.Abs(filepath.Join(workdir, plan))
	if err != nil {
		return plan
	}
	return abs
}

func slug(s string) string {
	base := filepath.Base(s)
	base = strings.TrimSuffix(base, filepath.Ext(base))
	return strings.NewReplacer(" ", "-", "/", "-", ":", "-").Replace(base)
}

// ── 루프 ────────────────────────────────────────────────────────────────────

func run(rootCtx context.Context, o options) int {
	ensureGitignore(o.workdir)
	u := newUI(o.verbose)
	u.header(o)
	results := make([]planResult, 0, len(o.plans))
	overall := time.Now()

	for _, plan := range o.plans {
		if rootCtx.Err() != nil {
			u.write(paint(u.color, cYellow, "\n  interrupted\n\n"))
			return 130
		}
		u.planStart(plan)
		pr := planResult{name: plan}
		for i := 1; i <= o.n; i++ {
			if rootCtx.Err() != nil {
				break
			}
			sp := u.iterStart(i, o.n)
			ctx, cancel := context.WithTimeout(rootCtx, o.timeout)
			emit := func(string) {}
			if o.verbose {
				emit = u.agentLine
			}
			res := execCall(ctx, o, plan, i, emit)
			cancel()
			u.iterDone(sp, i, o.n, res)
			pr.iters = append(pr.iters, res)
		}
		u.planDone(plan, allOK(pr.iters))
		results = append(results, pr)
	}
	u.summary(results, time.Since(overall))
	return exitCodeOf(results)
}

func allOK(rs []runResult) bool {
	for _, r := range rs {
		if r.code != 0 || r.timeout {
			return false
		}
	}
	return true
}

func exitCodeOf(results []planResult) int {
	for _, p := range results {
		for _, r := range p.iters {
			if r.code != 0 {
				return 1
			}
		}
	}
	return 0
}

func durStr(d time.Duration) string {
	s := int(d.Seconds())
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	return fmt.Sprintf("%dm%02ds", s/60, s%60)
}

// ── main ───────────────────────────────────────────────────────────────────

func main() {
	if err := runMain(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, paint(isTTY(os.Stderr), cRed, "harness: ")+err.Error())
		os.Exit(2)
	}
}

func runMain(args []string) error {
	o, err := parseArgs(args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		return err
	}
	if _, err := exec.LookPath("claude"); err != nil {
		return errors.New("'claude' 를 PATH에서 찾을 수 없습니다 — Claude Code CLI 를 설치하거나 PATH 에 추가하세요")
	}
	rootCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(rootCtx, o))
	return nil
}
