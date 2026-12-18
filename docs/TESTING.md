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
2. `subscribe`: every subscription (replay of the newest messages that fit, buffer size). It snapshots the history and fills its private channel with no topic lock, then holds the write lock only to check the history version and register; after two interrupted attempts it replays under the write lock.
3. `Shutdown`: `Close` and `Unsubscribe` effects, including the cancelled-context path.

No seams needed: the `Observer` interface senses every effect and the unexported constructors are directly callable.

## Safety Net Map
| Module | Pinned behaviors | Test files | Gaps |
|---|---|---|---|
| `topic.go`, `subscription.go`, `history.go`, `topic_lockfree.go` | Option selection and precedence; nil observer; subscribe buffer sizes (1, 2x history cap, 0, custom); drop accounting; multi-message order; observer callback counts, callbacks run outside the topic lock and may re-enter it; `Shutdown`/`Close` incl. cancelled context and on topics with history; replay of the most recent messages that fit the subscriber buffer; the lock-free snapshot with retry and the locked fallback, each driven by a scripted history store; unknown-channel `Unsubscribe`; use after `Close`; `PublishReliable` 100ms timeout, no blocking of `Subscribe`/`Publish`/`Unsubscribe` during a slow send, early wake-up on `Unsubscribe`, concurrent publish/unsubscribe/close without panic; subscription removal order; history recorded and replayed atomically with delivery; `WithLockFreeHistorySize` | `topic_test.go`, `lifecycle_test.go`, `reliable_test.go`, `topic_quirks_test.go`, `topic_lockfree_test.go`, `sharded_test.go`, `observer_test.go` | Three survivors, all equivalent: the 99ms and 101ms variants of `reliableSendTimeout`, and the `!ok` early return in `joinAfterSnapshot` (an unreadable snapshot reports version 0, which fails the version check anyway) |
| `pubsub.go` | `Publish` and `PublishReliable` sum the topic and wildcard results (default and sharded); `Close` closes every subscriber channel; `AddFeeder`/`AddFeederReliable`/`FeedingFunc.Feed` deliver what a feeder emits and ignore nil tuples; the feeding loop exits when its feed closes, is nil, or its context is cancelled (live loop goroutines counted, serial tests); `NoopObserver`; publishing to `"*"` delivers once | `pubsub_contract_test.go`, `pubsub_quirks_test.go`, `pubsub_test.go`, `sharded_test.go` | Mutation efficacy 98.7% with `filter.go`; nothing open |
| `filter.go` | `Merge` capacity (sum, unbuffered counts one), no inputs, closed inputs removed while others flow, full output drops, mismatched types skipped; `FilterChan` rejects and type-skips; `ApplyChan`/`ApplyChanWithMetrics` filtered and dropped counts, metrics object returned, unbuffered output drops without a waiting receiver | `filter_test.go` | One equivalent mutant (`Merge` capacity-one input) |
| `internal/topicstore` | One contract run over `SimpleStore` and `ShardedStore`: `GetOrCreate` calls factory and `onCreated` once, `Shutdown` closes and removes all, cancelled context leaves everything open and stored, cancelled part way keeps exactly the unclosed topics, `Clear` removes without closing and leaves every shard usable, `DeleteTopic`, early `Range` exit, defensive skip of foreign entries, concurrent use | `store_contract_test.go`, `store_test.go` | Coverage 100%; efficacy 90.2%, all six survivors equivalent (see Equivalent Mutants) |
| `otelpubsub` | Published, dropped and active-subscription values per topic in OpenTelemetry (read through a `ManualReader` installed in `TestMain`); publish, subscribe and unsubscribe counters in Prometheus; service-name meter scope and its default; observers sharing a registry accumulate on one series; conflicting collector falls back to the new counter; no Prometheus drop counter (fact) | `metrics_test.go`, `observer_test.go` | Coverage 100%; efficacy 96.3%, one equivalent survivor. Tests need a unique service name per run because the SDK accumulates across `-count` |
| `pkg/ringbuffer` | `GetAll` is nil when empty and returns the most recent messages oldest-first at every fill level, across laps and at size one; `Len` grows to capacity and stays; sizes below one become one; any message, nil and mixed types included, is accepted and replayed in order; `Latest` and `Version` give a consistent snapshot (torn reads rejected, contiguous under concurrent pushes) | `ringbuffer_contract_test.go`, `ringbuffer_test.go` | Coverage 96.8%; every survivor equivalent |

## Characterization Backlog
- [x] Backlog emptied on 2026-12-18: every module has a Safety Net Map row and a mutation baseline. Add new items here when a module is changed without one.

## Equivalent Mutants
Mutants no test can distinguish from the original. Whole-module efficacy is 94.9% (354 killed, 19 lived, 1 not covered, 80 timed out); every one that did not die is listed here.

| Location | Mutation | Why no test can tell |
|---|---|---|
| `filter.go` `Merge` capacity | `cap(ch) > 0` to `> 1` | A capacity-one input adds 1 either way |
| `topicstore` `numShards` | 16 to 15 or 17 | Only changes how topics spread over shards |
| `topicstore` `ShardedStore.Shutdown` | early `return`, `len(unclosed) > 0` boundary, `return true` to `false`, dropped `append` | Once the context is cancelled every later topic is kept, so visiting them or stopping gives the same final state |
| `otelpubsub` `registerOrReuseCounter` | skip the early `return counter` | The function returns `counter` at the end anyway |
| `ringbuffer` `New` | `size <= 0` to `<= 1` | Size one maps to one |
| `ringbuffer` `GetAll` | drop `startPos = 0` (two mutants) | It is the zero value already |
| `ringbuffer` `GetAll` | `writePos - size` to `+` (two mutants) | Equal modulo the size |
| `ringbuffer` `Len` | `count > size` boundary, branch removed, return zero (not covered) | `count` is capped at `size`, so the branch never runs |
| `ringbuffer` `Latest` | the version in the failure return, `0` to `1` | No caller reads the version when `ok` is false |
| `topic.go` `joinAfterSnapshot` | drop the `!ok` early return | An unreadable snapshot reports version 0, which fails the version check anyway; the guard only avoids a pointless refill |
| `subscription.go` | `reliableSendTimeout` 99ms and 101ms | Unobservable at test timescales |

## CI Gates
- `make verify` (lint, test, build)
- `go test -race ./...`
