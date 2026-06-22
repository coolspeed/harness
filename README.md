# coolspeed's Harness — 사용설명서

> 코딩 에이전트가 plan을 끝까지 구현하기 전에 멈춰버리는 문제를,
> **plan 파일마다 N회 강제 재가동** 하는 것으로 해결하는 작은 Go 스크립트.
> `go run harness.go` 한 줄로 실행. 외부 의존성·빌드 단계 없음.

## 이게 뭔가요?
`claude -p`(Claude Code)로 코딩 작업을 시키면, plan에 "끝까지 해"라고 써도 중간에 스스로 멈추는 일이 잦습니다. harness는 이걸 에이전트가 아닌 **스크립트**로 풉니다 — plan을 건네주면, 설정한 회수만큼 에이전트를 **기계적으로 다시 가동**합니다. 종료 판단은 harness가 합니다.

- plan마다 기본 **3회** 반복 호출
- 매 호출은 "아직 구현 안 된 부분을 마저 구현하라"고 지시
- 단일 파일 `harness.go`, 표준 라이브러리만, 크로스플랫폼
- 색상·스피너·요약으로 상태를 한눈에

> 설계 의도: [`spec.md`](./spec.md) · 구현 계획: [`plan.md`](./plan.md)

## 실행 (가장 쉬운 방법)
```bash
go run harness.go plan.md
```
Go만 설치되어 있고 `claude` CLI가 PATH에 있으면 됩니다 (`claude --version` 으로 확인).

원하면 빌드도 가능:
```bash
go build -o harness harness.go
./harness plan.md
```

## 빠른 시작
```bash
go run harness.go plan.md                        # 현재 디렉토리, 3회
go run harness.go -w ~/repos/app plan.md         # 작업 디렉토리 지정
go run harness.go -n 5 -v plan.md                # 5회, 에이전트 출력 실시간
go run harness.go a.md b.md                      # 여러 plan 순차 실행
```

## 사용법
```
go run harness.go [-n N] [-w DIR] [-t DURATION] [-v] plan.md [...]
```
| flag | 기본 | 설명 |
|---|---|---|
| `-n` | 3 | plan당 반복 회수 |
| `-w` | . | 작업 디렉토리 (`~` 확장) |
| `-t` | 30m | 호출 1회 타임아웃 |
| `-v` | off | 에이전트 출력 실시간 출력 |

## 화면
```
harness v0.1.0   1 plan · 3 iter each
workdir: /Users/you/app

▸ auth.md
  ✓  [1/3]  done 12s
  ⠹ [2/3]  running… 3s
  ✓  [2/3]  done 9s
  ✓  [3/3]  done 15s
  ✓ auth.md finished

── summary ──────────────────
  auth.md   ✓✓✓
  3 calls · 1/1 plans fully ok · 36s
```
- ✓ 성공 / ✗ nonzero exit / ⏱ 타임아웃
- `NO_COLOR` 또는 비터미널이면 자동으로 색·스피너 off

## plan 파일은?
평범한 Markdown. 체크박스 권장:
```markdown
# 인증 구현
- [ ] 로그인 엔드포인트
- [ ] 세션 쿠키
## 종료 조건
- 위 항목 모두 체크, go test 통과
```
에이전트가 완료 항목을 `- [x]` 로 갱신합니다 (강제 아님).

## 로그
`<workdir>/.harness/logs/<plan>-<iter>.log` 에 매 호출의 stdout/stderr 저장.

## FAQ
**에이전트가 exit≠0 으로 끊기면?** 회차를 그대로 채웁니다 (다음 회차 진행). 이게 "끝까지 밀어붙이는" 핵심입니다.
**회수 조절?** `-n 5`.
**터미널이 아니면?** 색·스피너 자동 off, 결과 라인만 출력.

## 한계
- **회차 간 진척을 검증하지 않습니다.** N회는 고정 — 이미 완료된 plan을 돌리면 에이전트가 완성 코드를 다시 건드릴 수 있습니다. 완료가 확실하면 `-n 1`, 또는 중간에 Ctrl-C 하세요.
- 같은 workdir 병렬 실행은 미지원 (순차). 별도 workdir로 따로 돌리세요.
- 타임아웃/취소 시 `claude`가 띄운 손자 프로세스까지 완전히 정리되지 않을 수 있음.
