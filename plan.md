# 작업계효서 — coolspeed's Harness

> 코딩 에이전트가 plan을 다 구현하기 전에 멈추는 문제를, **plan마다 N회 강제 재가동**으로 해결하는
> 작은 Go 스크립트. `go run harness.go` 한 줄로 실행 — "반 스크린짜리 쉘스크립트 대용".

## 방향 (피드백·리뷰 반영)
- **단일 파일 `harness.go`**, 표준 라이브러리만. `go run harness.go` 로 바로 실행.
- **Claude Code(`claude -p`) 전용.** 에이전트 선택 옵션·dry-run·stop-on-stall·config·glob 자체처리·`--model` 등은 의도적 제외.
- **디스플레이에 집중** (색상·스피너·진행·요약), 과하지 않게. ANSI만, TUI 라이브러리 없음.
- **프롬프트는 한국어**. plan *경로*를 지시문 템플릿 안에 전달(본문 아님) → ARG_MAX·인젝션·이스케이프 회피. 매 회차는 stateless fresh 세션(`claude -p` 기본).

## CLI
```
go run harness.go [-n N] [-w DIR] [-t DURATION] [-v] plan.md [plan.md ...]
```
| flag | 기본 | 설명 |
|---|---|---|
| `-n` | `3` | plan당 반복 회수 |
| `-w` | `.` | 작업 디렉토리 (`~` → `os.UserHomeDir()` 확장) |
| `-t` | `30m` | 호출 1회 타임아웃 |
| `-v` | off | 에이전트 출력 실시간 출력 (스피너는 꺼짐) |

## 동작
0. **사전검사**: `exec.LookPath("claude")` 실패 → 즉시 안내 + `exit 2`.
1. plan 목록 순차 순회. `.harness/` 첫 생성 시 git 저장소면 `<workdir>/.gitignore` 에 `.harness/` 추가(idempotent).
2. plan마다 `1..N` 회: `claude -p "<한국어 지시문 + plan 절대경로 + 회차>"` 실행 (workdir 지정).
3. 매 호출 stdout/stderr **파이프 분리**: 로그 파일(평문)에는 항상 기록, 터미널(`-v`일 때만)에는 dim 라인 출력. 스피너는 터미널 전용이라 로그에 섞이지 않음.
4. 요약 테이블 출력 후 종료.

## 프롬프트 (한국어 고정 템플릿)
```
당신은 계획(plan)을 이어서 구현하는 자율 코딩 에이전트입니다.

plan 파일: <abs path>   (이 파일을 읽으세요)
작업 디렉토리: <abs workdir>
현재 회차: <i> / <n>

1. 위 plan 파일을 읽는다.
2. 저장소를 점검해 아직 구현되지 않은 부분을 찾는다.
3. 다음 미구현 항목들을 구현한다. 완료한 항목은 plan의 체크박스(- [ ] → - [x])를 갱신한다.
4. 일찍 멈추지 마라. plan이 모두 끝나거나 정말 막히는 부분이 있을 때까지 진행하고, 막혔다면 그 사유를 밝혀라.

.harness/ 디렉토리는 무시해라 (harness 로그이므로 작업 대상이 아님).
```
검증(환경): Go 1.23.5, claude v2.1.185. `-p, --print  Print response and exit` — prompt는 단일 positional argv. `exec.Command`가 argv 슬라이스로 넘기므로 셸/쿼팅 문제 없음.

## 디스플레이 (핵심)
```
harness v0.1.0   2 plans · 3 iter each
workdir: /Users/.../app

▸ auth.md
  ✓  [1/3]  done 12s
  ⠹ [2/3]  running… 3s      ← 라이브 스피너(\r 갱신)
  ✓  [2/3]  done 9s

── summary ──────────────────────
  auth.md   ✓✓✓
  api.md    ✓✓✗
  6 calls · 1/2 plans fully ok · 1m42s
```
- 기호: ✓(exit 0) / ✗(nonzero) / ⏱(timeout). 색: green/red/yellow/cyan/dim.
- **스피너는 `-v`가 아니고 TTY일 때만** — 에이전트 라인과 같은 출력에 섞이지 않기 위함(`-v`면 스피너 off).
- `NO_COLOR` 또는 비-TTY → 자동 평문. 스피너 100ms 갱신, `\033[K` 라인 클리어. `out` 은 `sync.Mutex` 보호.
- "fully ok" = 해당 plan의 모든 회차가 exit 0.

## 시그널 / 타임아웃 (리뷰 반영)
- `signal.NotifyContext(rootCtx, os.Interrupt, syscall.SIGTERM)` 로 Ctrl-C/SIGTERM → 루트 ctx 취소.
- `cmd.Cancel = func() error { _ = cmd.Process.Signal(os.Interrupt); return nil }` + `cmd.WaitDelay = 5s` → 정상 SIGINT 후 5초 경과 시 강제 kill (Go 1.20+ `Cmd.Cancel`/`WaitDelay`).
- **한계**: 단일 파일 + 크로스플랫폼 제약상 프로세스 그룹 kill(`syscall.Kill(-pid)`)은 Windows 빌드를 깨뜨리므로 직속 `claude`에만 시그널. 손자 프로세스 잔존 가능 → 한계에 명시.

## 크로스플랫폼
단일 `harness.go`. `syscall`은 `SIGTERM` 상수 용도로만(import 자체는 Windows에서도 컴파일). 경로는 `filepath`·`os.UserHomeDir()`. 빌드 검증: `GOOS=windows/linux/darwin go vet harness.go`.

## 한계 (명시)
- **회차 간 진척을 검증하지 않는다.** N회는 고정 — 이미 완료된 plan을 돌리면 에이전트가 완성 코드를 다시 건드릴 수 있음. 완료 확신 시 `-n 1` 또는 Ctrl-C.
- 같은 workdir 병렬 미지원(순차).
- 시그널/타임아웃 시 손자 프로세스 잔존 가능.

## 테스트
- 순수함수 단위: `parseArgs`(기본값·`-n<1`·플랜 없음 에러), `buildPrompt`(한국어·경로·회차 포함), `expandHome`, `slug`, `durStr`, `ensureGitignore`(idempotent).
- 실행 루프: `execCall` 패키지 변수 페이크 교체 → 루프/요약/exit code/timeout 기호 검증. 디스플레이는 `out` 버퍼 주입(결정적 평문).
- `go test ./...` 녹색.

## 산출물
`harness.go` · `harness_test.go` · `go.mod` · `README.md` · `spec.md` · `plan.md`

## 순서 (한 번에 구현)
LookPath + 단일 호출 + 파이프 분리 → 루프 + 디스플레이 → 시그널/타임아웃(cmd.Cancel) → .gitignore + 로그/요약 → 테스트.
