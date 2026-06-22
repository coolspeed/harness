# 작업계획서 — coolspeed's Harness

> 코딩 에이전트가 plan을 다 구현하기 전에 멈추는 문제를, **plan마다 N회 강제 재가동**으로 해결하는
> 작은 Go 스크립트. `go run harness.go` 한 줄로 실행 — "반 스크린짜리 쉘스크립트 대용".

## 방향 (피드백 반영)
- **단일 파일 `harness.go`**, 표준 라이브러리만. 외부 의존성·빌드 단계 없이 `go run harness.go` 로 바로 실행.
- **Claude Code(`claude -p`) 전용.** 에이전트 선택 CLI 옵션은 당장 불필요 → 하드코딩으로 단순화.
- **과잉 제거**: dry-run, stop-on-stall, config 파일, glob 자체처리, `--model`/`--allowed-tools`/`--claude-path` 등은 뺀다.
- **디스플레이에 집중**: 색상·스피너·진행 라인·요약 테이블로 상태를 제때 보여준다 (ANSI만, TUI 라이브러리 없음). 단, 과하지 않게.
- **프롬프트**: plan *경로*를 텍스트로 전달(본문 아님) → ARG_MAX·인젝션 회피. 매 호출은 stateless fresh 세션.

## CLI
```
go run harness.go [-n N] [-w DIR] [-t DURATION] [-v] plan.md [plan.md ...]
```
| flag | 기본 | 설명 |
|---|---|---|
| `-n` | `3` | plan당 반복 회수 |
| `-w` | `.` | 작업 디렉토리 (`~` 확장) |
| `-t` | `30m` | 호출 1회 타임아웃 |
| `-v` | off | 에이전트 출력 실시간 출력 (스피너는 꺼짐) |

positional: plan 파일 경로들.

## 동작
1. plan 목록을 순차로 순회.
2. plan마다 `1..N` 회: `claude -p "<지시 + plan 절대경로 + 회차>"` 실행 (workdir 지정, 타임아웃·SIGINT → 취소).
3. 매 호출 stdout/stderr 를 Tee: `.harness/logs/<plan>-<iter>.log` 저장 + `-v`면 실시간 출력.
4. 모두 끝나면 요약 테이블 출력 후 종료.

## 프롬프트 (고정 템플릿)
```
You are an autonomous coding agent resuming a plan.
Plan file: <abs path>   (read it)
Workdir:   <abs workdir>
Step:      <i> of <n>
1. plan 파일을 읽는다.
2. 저장소를 점검해 아직 구현 안 된 부분을 찾는다.
3. 다음 미완료 항목을 구현하고, 체크박스(- [ ] → - [x])를 갱신한다.
4. 일찍 멈추지 말고 끝까지 하거나, 진짜 막히면 그 사유를 밝힌다.
.harness/ 디렉토리는 무시 (로그).
```

## 디스플레이 (핵심)
```
harness v0.1.0   2 plans · 3 iter each
workdir: /Users/.../app

▸ auth.md
  ✓  [1/3]  done 12s
  ⠹ [2/3]  running… 3s      ← 라이브 스피너(\r 갱신)
  ✓  [2/3]  done 9s

▸ api.md
  ...

── summary ──────────────────────
  auth.md   ✓✓✓
  api.md    ✓✓✗
  6 calls · 1/2 plans fully ok · 1m42s
```
- 기호: ✓(exit 0) / ✗(nonzero) / ⏱(timeout). 색: green/red/yellow/cyan/dim.
- `NO_COLOR` 또는 비-TTY → 자동 평문 + 스피너 off.
- 스피너 100ms 갱신, `\033[K` 라인 클리어. `-v` 시 스피너 끄고 에이전트 라인 dim 출력.

## 크로스플랫폼
단일 `harness.go`. `exec.CommandContext` 로 타임아웃·SIGINT 취소 전파. (손자 프로세스 그룹 kill은 v2 후보 — 현재는 직속 `claude` kill, 한계를 README에 명시.)

## 테스트
- 순수함수 단위: `parseArgs`, `buildPrompt`, `expandHome`, `slug`, `durStr`.
- 실행 루프: `execCall`을 패키지 변수로 두어 페이크로 교체 → 루프/로그/요약/exit code/timeout 기호 검증. 디스플레이는 `out` 버퍼 주입으로 캡처.
- `go test ./...` 녹색.

## 산출물
`harness.go` · `harness_test.go` · `go.mod` · `README.md` · `spec.md` · `plan.md`

## 순서 (한 번에 구현)
단일 호출 + Tee → 루프 + 디스플레이 → 타임아웃/시그널 → 로그/요약 → 테스트.
