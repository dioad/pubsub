# Testing

## Test Strategy
- Library tests are white-box (same package) with testify. Tests follow `Test<Type>_<Method>_<scenario>` and live next to their source file; tests that pin suspected bugs live in `topic_quirks_test.go` (names contain `Quirk`). Shared fakes and helpers are in `helpers_test.go` (`recordingObserver`, `isClosed`, timing constants).
- "Green" means `make verify` (lint, test, build) plus `go test -race ./...`.
- Line coverage alone overstates how well behavior is pinned: the topic family had 98.3% coverage but only 81.8% mutation efficacy. Mutation testing with `gomutants` is the pinning metric.
- Re-check command (topic family only):
  `gomutants -cache=off -output <file> -exclude-files '^(pubsub|filter|otelpubsub|examples|internal|pkg)' ./...`
- Tests marked `QUIRK` pin behavior that may be a bug. Two former QUIRK tests (observer lock scope, `PublishReliable` lock hold) were replaced when those bugs were fixed. `SubscribeFunc(nil)` is covered by `TestTopic_SubscribeFunc_NilFunctionPanicsAtCallSite`. Do not change them without a deliberate behavior-change commit and a matching Debt Ledger update.

### Effect sketch and pinch points (`topic.go` family)
```
NewTopic(opts) --> pubsubTopic{subscriptions []*subscription, observer, history}
                   history = *ringbuffer.RingBuffer if lockFreeSize>0 (wins over WithHistory)
                           | sliceHistory           if historySize>0
                           | nil                    otherwise
```
1. `deliver`, via `Publish` and `PublishReliable`: delivery counts, drops, observer order. (Was `publishWithSendFunc` before `7ee022f`.)
2. `subscribe`: every subscription (replay order, buffer size), with replay and registration under one write lock.
3. `Shutdown`: `Close` and `Unsubscribe` effects, including the cancelled-context path.

No seams needed: the `Observer` interface senses every effect and the unexported constructors are directly callable.

## Safety Net Map
| Module | Pinned behaviors | Test files | Gaps |
|---|---|---|---|
| `topic.go`, `subscription.go`, `history.go`, `topic_lockfree.go` | Option selection and precedence; nil observer; subscribe buffer sizes (1, 2x history cap, 0, custom); drop accounting; multi-message order; observer callback counts, callbacks run outside the topic lock and may re-enter it; `Shutdown`/`Close` incl. cancelled context and on topics with history; replay truncation to the subscriber buffer; unknown-channel `Unsubscribe`; use after `Close`; `PublishReliable` 100ms timeout, no blocking of `Subscribe`/`Publish`/`Unsubscribe` during a slow send, early wake-up on `Unsubscribe`, concurrent publish/unsubscribe/close without panic; subscription removal order; history recorded and replayed atomically with delivery; `WithLockFreeHistorySize` | `topic_test.go`, `lifecycle_test.go`, `reliable_test.go`, `topic_quirks_test.go`, `topic_lockfree_test.go`, `sharded_test.go`, `observer_test.go` | Mutation efficacy 98.2% (107 killed, 2 survived) after the Phase 4 consolidation. The two survivors are unobservable: the 99ms and 101ms variants of `reliableSendTimeout` |
| `pubsub.go` | Not yet reviewed for pinning | `pubsub_test.go`, `sharded_test.go` | Observer no-op methods 0%; `Feed` 0% in coverage |
| `filter.go` | Not yet reviewed | `filter_test.go` | Not yet reviewed |
| `internal/topicstore` | Not yet reviewed | `store_test.go` | Coverage 82.6% |
| `otelpubsub` | Not yet reviewed | `observer_test.go` | Coverage 97.1% |
| `pkg/ringbuffer` | Not yet reviewed | `ringbuffer` tests | Coverage 93.5% |

## Characterization Backlog
- [ ] `pubsub.go` (churn 17): run mutation baseline and pin survivors (high)
- [ ] `internal/topicstore` (82.6% coverage): pin uncovered branches (medium)
- [ ] `filter.go` (churn 10): mutation baseline (medium)
- [ ] `otelpubsub/observer.go` (churn 10): mutation baseline (low)

## CI Gates
- `make verify` (lint, test, build)
- `go test -race ./...`
- Known intermittent failures on a loaded machine: `TestPubSub_AddFeedingFunc_Multiple`, `TestApplyChan_UnbufferedChannel` (both also fail on the pristine baseline; see Debt Ledger). Re-run before concluding a change broke them.
