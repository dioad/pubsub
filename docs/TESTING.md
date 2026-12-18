# Testing

## Test Strategy
- Library tests are white-box (same package) with testify. Characterization tests live in `topic_characterization_test.go` and are named `TestCharacterize_*`.
- "Green" means `make verify` (lint, test, build) plus `go test -race ./...`.
- Line coverage alone overstates how well behavior is pinned: the topic family had 98.3% coverage but only 81.8% mutation efficacy. Mutation testing with `gomutants` is the pinning metric.
- Re-check command (topic family only):
  `gomutants -cache=off -output <file> -exclude-files '^(pubsub|filter|otelpubsub|examples|internal|pkg)' ./...`
- Tests marked `QUIRK` pin behavior that may be a bug. Two former QUIRK tests (observer lock scope, `PublishReliable` lock hold) were replaced when those bugs were fixed. Do not change them without a deliberate behavior-change commit and a matching Debt Ledger update.

### Effect sketch and pinch points (`topic.go` family)
```
NewTopic(opts) -+- lockFreeSize>0 -> topicWithHistory{ringBufferHistory}  (wins over WithHistory)
                +- historySize>0  -> topicWithHistory{sliceHistory}
                +- otherwise      -> pubsubTopic
topicWithHistory --delegates--> pubsubTopic --> subscriptions []*subscription, observer
```
1. `deliver`, via `Publish` and `PublishReliable`: delivery counts, drops, observer order. (Was `publishWithSendFunc` before `cd8195c`.)
2. `subscribeWithHistory`: every history-enabled subscription (replay order, buffer size).
3. `Shutdown`: `Close` and `Unsubscribe` effects, including the cancelled-context path.

No seams needed: the `Observer` interface senses every effect and the unexported constructors are directly callable.

## Safety Net Map
| Module | Pinned behaviors | Test files | Gaps |
|---|---|---|---|
| `topic.go`, `subscription.go`, `history.go`, `topic_lockfree.go` | Option selection and precedence; nil observer; subscribe buffer sizes (1, 2x history cap, 0, custom); drop accounting; multi-message order; observer callback counts, callbacks run outside the topic lock and may re-enter it; `Shutdown`/`Close` incl. cancelled context and history delegation; unknown-channel `Unsubscribe`; use after `Close`; `PublishReliable` 100ms timeout, no blocking of `Subscribe`/`Publish`/`Unsubscribe` during a slow send, early wake-up on `Unsubscribe`, concurrent publish/unsubscribe/close without panic; subscription removal order; history recorded after publish; `WithLockFreeHistorySize` | `topic_test.go`, `lifecycle_test.go`, `reliable_test.go`, `sharded_test.go`, `topic_characterization_test.go` | Mutation efficacy 93.3% on the post-fix code including `subscription.go`, measured before the removal-order and `PublishReliable` observer tests were added; those kill two of the eight survivors. Remaining survivors are equivalent or unobservable: 100ms vs 101ms timeout, capacity arithmetic and `break` vs `continue` in `removeAndClose`, and an unlock whose removal only matters in an unreproducible interleaving |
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
