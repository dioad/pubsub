# Remove Technical Debt Plan

## Context
- Started: 2026-12-18
- System: `github.com/dioad/pubsub`, a public Go pub/sub library (~25 Go files, ~4.4k lines, 62 commits). Root package plus `otelpubsub`, `internal/topicstore`, `pkg/ringbuffer`, `examples/`.
- Risk: public library, so API breakage and behavior changes hurt external users. Callers may depend on quirks.
- Baseline (2026-12-18): `go test -race -cover ./...` is green. Coverage: root 98.3%, `internal/topicstore` 82.6%, `otelpubsub` 97.1%, `pkg/ringbuffer` 93.5%.
- Churn leaders: `topic.go` (19), `pubsub.go` (17), `filter.go` (10), `otelpubsub/observer.go` (10).
- Phase 1 starting module: `topic.go` + `topic_lockfree.go` (highest churn, core delivery path).
- No rewrite proposed. Scope requested: Phases 1-4.

## Phase Status
| Phase | Skill | Status | Artifact | Date |
|---|---|---|---|---|
| 1 | working-with-legacy-code | done | TESTING.md + TECH-DEBT.md | 2026-12-18 |
| 2 | refactoring-patterns | pending | TECH-DEBT.md | |
| 3 | clean-code | pending | TECH-DEBT.md | |
| 4 | software-design-philosophy | pending | TECH-DEBT.md | |
| 5 | clean-architecture | deferred: small library; revisit if boundaries become a bottleneck | ARCHITECTURE.md | 2026-12-18 |
| 6 | pragmatic-programmer | deferred: outside requested scope (Phases 1-4) | TECH-DEBT.md | 2026-12-18 |
| 7 | release-it | deferred: outside requested scope; revisit for backpressure and unbounded queues (public library) | RELIABILITY.md | 2026-12-18 |
| 8 | domain-driven-design | skipped: a single model fits comfortably | ARCHITECTURE.md | 2026-12-18 |
Statuses: pending · in-progress · awaiting-evidence · done · deferred: <reason> · skipped: <reason>

## Key Decisions
| Date | Phase | Decision | Rationale |
|---|---|---|---|
| 2026-12-18 | Intake | Scope is Phases 1-4; 5 and 6 deferred, 7 deferred (not skipped), 8 skipped | Small library, single model; Phase 7 stays open because real users exist |
| 2026-12-18 | 1 | Start with `topic.go` + `topic_lockfree.go` | Highest churn (19 commits) and core delivery path |
| 2026-12-18 | 1 | Bugs found while characterizing are pinned and ledgered, never silently fixed | Public library; callers may depend on quirks |
| 2026-12-18 | 1 | Use mutation efficacy (gomutants), not line coverage, as the pinning metric | Topic family had 98.3% coverage but 81.8% efficacy; now 97.9% after `topic_characterization_test.go` |
| 2026-12-18 | 1 | Two mutants accepted as unobservable: 100ms vs 101ms `PublishReliable` timeout, and `break` vs `continue` in `Unsubscribe` | No test can distinguish them |

## Next Actions
- [ ] Commit Phase 1 as two single-purpose commits: the test file, then `docs/` (on user request; stage by explicit path, no push)
- [ ] Phase 2: pick smells in `topic.go`/`history.go` (user to confirm scope)
- [ ] Characterization backlog: `pubsub.go`, `internal/topicstore`, `filter.go`, `otelpubsub` (see TESTING.md)
- [ ] Ledger P1 items (observer re-entrancy deadlock, `PublishReliable` lock hold) need a behavior-change decision for a public library; not part of the refactoring phases
