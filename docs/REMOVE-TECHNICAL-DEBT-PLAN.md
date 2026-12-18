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
| 2 | refactoring-patterns | awaiting-evidence: two behavior commits also contain structural extractions (see Key Decisions); user to choose split or accept | TECH-DEBT.md | 2026-12-18 |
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
| 2026-12-18 | 2 | Scope: topic family only (`topic.go`, `history.go`, `subscription.go`); smells needing `pubsub.go` deferred | Phase 1 gate: `pubsub.go` is not in the Safety Net Map |
| 2026-12-18 | 2 | User asked for both P1 ledger items to be fixed, each as its own behavior commit with the pinning test updated in the same commit | Structure and behavior never share a commit; pinned tests are replaced, not deleted, when the behavior they pinned is fixed |
| 2026-12-18 | 2 | Phase 2 ran from the Brief, without loading the `refactoring-patterns` skill, and scope was chosen without a confirmation question | Process gaps against Operating Rules 4-6; recorded here so they are not lost |
| 2026-12-18 | 2 | `b31f358` (observer fix) also extracted `removeAndClose` and `closeSubscriptions`, and `cd8195c` (PublishReliable fix) also split `publishWithSendFunc` into `deliver`/`notifyPublish`/`notifyDrops` | Violates "structure and behavior never share a commit"; pending the user's choice: split the unpushed commits, or accept and keep this entry |
| 2026-12-18 | 2 | `Publish` keeps the topic read lock; only `PublishReliable` uses a snapshot plus per-subscription lock | Per-subscription locking on the hot path cost 15-33% in benchmarks; the split restored the previous numbers |

## Next Actions
- [ ] Phase 2 exit: user decides whether to split `b31f358` and `cd8195c` into structure-only and behavior-only commits (rewrites unpushed local history) or accept the exception
- [ ] Phase 3 (clean-code) on the topic family after Phase 2 is closed
- [ ] Characterization backlog: `pubsub.go`, `internal/topicstore`, `filter.go`, `otelpubsub` (see TESTING.md)
- [ ] Ledger P1: `go.mod`/`go.sum` build only through the parent `go.work`; needs `go mod tidy` (owner's files, not touched)
- [ ] Ledger P2: history replay atomicity and recording order; two flaky tests
- [ ] Release note for the two behavior fixes: observer callbacks now run outside the topic lock, so `OnSubscribe` fires after the subscription is registered (a concurrent publish can reach the subscriber first) and `OnUnsubscribe` fires after its channel is closed; observers may now re-enter the topic; `PublishReliable` no longer blocks `Subscribe`/`Unsubscribe` and a subscription unsubscribed mid-publish counts as a drop. Check `otelpubsub` if it tracks active subscriptions from these callbacks
