# Technical Debt

## Debt Ledger
| Item | Location | Type | Risk | Effort | Priority | Status |
|---|---|---|---|---|---|---|
| Observer re-entrancy deadlock: `OnPublish`, `OnSubscribe` and `OnUnsubscribe` ran under the topic lock, `OnDrop` after release. An observer that called back into the topic could deadlock | `topic.go` | bug | high | M | P1 | **fixed** in `deaed9e`; covered by `TestObserverCallbacks_*` |
| `PublishReliable` held the read lock for up to 100ms per subscriber per message, so `Subscribe`/`Unsubscribe` blocked meanwhile | `topic.go`, `subscription.go` | design | high | M | P1 | **fixed** in `cad0fa4`; covered by `TestPublishReliable_*` and `TestPublish_ConcurrentWithUnsubscribeAndClose` |
| History is recorded after publish, not atomically with it; a subscriber joining between the two misses the message in both replay and live delivery | `history.go` `publishAndRecord` | bug (pinned) | medium | M | P2 | open, pinned by `TestCharacterize_HistoryRecordedAfterPublish` |
| `Close` does not mark the topic closed; later `Subscribe` succeeds and its channel is never closed | `topic.go` `Shutdown` | bug (pinned) | medium | S | P2 | open, pinned by `TestCharacterize_TopicUsableAfterClose` |
| `Shutdown` with an already-cancelled context is a no-op and fires no `OnUnsubscribe` | `topic.go` `Shutdown` | behavior (pinned) | low | S | P3 | open, pinned |
| `WithLockFreeHistory` silently wins over `WithHistory` | `topic.go` `NewTopic` | API quirk (pinned) | low | S | P3 | open, pinned |
| `Unsubscribe` of an unknown channel is a silent no-op and does not close it | `topic.go` `Unsubscribe` | API quirk (pinned) | low | S | P3 | open, pinned |
| `Observer` no-op methods and `FeedingFunc.Feed` show 0% coverage | `pubsub.go` | coverage gap | low | S | P3 | open |
| `topicWithHistory.subscribeWithBuffer` evaluates `history.GetAll()` before `subscribeWithHistory` takes the topic lock, so the "atomic replay" its comment describes does not hold; a message published in between is missed or duplicated | `history.go` | bug (unpinned) | medium | M | P2 | open; fix together with the history-recording-order item |
| `TestPubSub_AddFeedingFunc_Multiple` is timing-dependent: two feeders publish into a buffer-1 subscriber with non-blocking sends, so the second message is dropped if the reader is slow. Fails on the pristine baseline under CPU pressure (`-cpu 1,2 -count=400`) | `pubsub_test.go` | flaky test | medium | S | P2 | open; `make verify` can fail intermittently |
| `TestApplyChan_UnbufferedChannel` is timing-dependent: `ApplyChan` uses a non-blocking send onto an unbuffered output, so the message is dropped unless the reader is already waiting. Fails on the pristine baseline under load | `filter_test.go`, `filter.go` | flaky test | medium | S | P2 | open |
| `go.mod`/`go.sum` are not self-sufficient: with `GOWORK=off` the module does not build, either as committed (missing `go.sum` entry for `go.yaml.in/yaml/v3`) or with the uncommitted working-tree changes (missing entries for `prometheus/client_golang@v1.25.0`, `golang.org/x/sys@v0.50.0`). It builds only through the parent `go.work`, so a standalone clone or CI without the workspace fails | `go.mod`, `go.sum` | build | high | S | P1 | open; `go mod tidy` is needed and `go.mod`/`go.sum` are the owner's uncommitted changes, so not touched here |

Pinned means a test asserts today's behavior, not that the behavior is correct. Changing any of these is a behavior change and needs its own commit, and for a public library it needs a compatibility decision.

## Smell Inventory
| Smell | Location | Refactoring | Status |
|---|---|---|---|
| Anonymous send closures inline in `Publish`/`PublishReliable` | `topic.go` | Extract Function (`sendNonBlocking`, `sendWithTimeout`) | done, `c932090` |
| Magic numbers: 100ms timeout, buffer 1, history factor 2 | `topic.go`, `history.go` | Replace Magic Number with Constant | done, `c932090` |
| `subscribeWithBuffer` duplicated the body of `subscribeWithHistory` | `topic.go` | Remove Duplication (delegate) | done, `823b628` |
| `publishWithSendFunc` shared by two paths with different locking needs | `topic.go` | Split into `Publish`/`PublishReliable` over a shared `deliver` | done, `7ee022f` |
| `Unsubscribe` and `Shutdown` bodies inlined the remove-and-close and close-all logic | `topic.go` | Extract Method (`removeAndClose`, `closeSubscriptions`) | done, `a57615c` |
| Subscriber channels passed around as bare `chan any`, leaving nowhere to attach per-subscription state | `topic.go`, `subscription.go` | Introduce wrapper type (`subscription`), move send functions beside it | done, `245eb28` |
| `WithLockFreeHistorySize` sits alone in `topic_lockfree.go`, away from `WithHistorySize` in `pubsub.go`, and duplicates its closure | `topic_lockfree.go`, `pubsub.go` | Move Function, then Extract Function | deferred: `pubsub.go` is not in the Safety Net Map yet (Phase 1 gate) |
| `topic.go` mixes the `Topic` interface, implementation, options and constructor | `topic.go` | Move Function to separate files | deferred to Phase 4 |
| `topicWithHistory` and `sliceHistory`/`ringBufferHistory` split a single concern across three types | `history.go` | Consolidate | deferred to Phase 4 (deep-module review) |

## Sprout / Wrap Register
None. No code has been sprouted or wrapped.

## Debt Budget & Broken-Windows Policy
Not yet set (Phase 6, deferred).

## Adopted Conventions
- Bugs found while characterizing are pinned and ledgered, never silently fixed.
- Structural and behavioral changes never share a commit.
