# Technical Debt

## Debt Ledger
| Item | Location | Type | Risk | Effort | Priority | Status |
|---|---|---|---|---|---|---|
| Observer re-entrancy deadlock: `OnPublish`, `OnSubscribe` and `OnUnsubscribe` ran under the topic lock, `OnDrop` after release. An observer that called back into the topic could deadlock | `topic.go` | bug | high | M | P1 | **fixed** in `deaed9e`; covered by `TestTopic_ObserverCallbacks_*` |
| `PublishReliable` held the read lock for up to 100ms per subscriber per message, so `Subscribe`/`Unsubscribe` blocked meanwhile | `topic.go`, `subscription.go` | design | high | M | P1 | **fixed** in `cad0fa4`; covered by `TestTopic_PublishReliable_*` and `TestTopic_Publish_ConcurrentWithUnsubscribeAndClose` |
| History was recorded after publish, not atomically with it; a subscriber joining between the two missed the message in both replay and live delivery | `topic.go` | bug | medium | M | P2 | **fixed** in `e04afbe`; covered by `TestTopic_Publish_SubscriberJoiningDuringOnDropReplaysTheMessage` and `TestTopic_History_ConcurrentSubscribersSeeEveryMessageExactlyOnce` (Publish and PublishReliable, both stores) |
| `Close` does not mark the topic closed; later `Subscribe` succeeds and its channel is never closed | `topic.go` `Shutdown` | bug (pinned) | medium | S | P2 | open, pinned by `TestTopic_Close_QuirkAllowsLaterUse` |
| `Shutdown` with an already-cancelled context is a no-op and fires no `OnUnsubscribe` | `topic.go` `Shutdown` | behavior (pinned) | low | S | P3 | open, pinned by `TestTopic_Shutdown_QuirkCancelledContextKeepsSubscriptions` |
| `WithLockFreeHistory` silently wins over `WithHistory` | `topic.go` `NewTopic` | API quirk | low | S | P3 | resolved by documentation in `3abac27`; still asserted by `TestNewTopic_VariantSelection` |
| `Unsubscribe` of an unknown channel is a silent no-op and does not close it | `topic.go` `Unsubscribe` | API quirk (pinned) | low | S | P3 | open, pinned by `TestTopic_Unsubscribe_QuirkUnknownChannelIsNoop` |
| `SubscribeWithBuffer(-1)` panics with a runtime `makechan` message, not a `pubsub:`-prefixed one, so it does not follow the adopted fail-fast convention. Changing the message is a behavior change | `topic.go`, `history.go` | convention gap | low | S | P3 | open; not changed |
| History replay filled the new subscriber's buffer oldest-first and silently discarded what did not fit: with a buffer smaller than the history the newest messages were lost, and `SubscribeUnbuffered` got no replay | `topic.go` | behavior | medium | M | P2 | **fixed** in `3931c3b`: replay keeps the most recent messages that fit, oldest first. An unbuffered subscriber still gets no replay (nothing can be delivered without a receiver). Covered by `TestTopic_SubscribeWithBuffer_ReplaysTheMostRecentMessagesThatFit` |
| Every `Subscribe` on a topic with history held the topic write lock while the history was copied and the channel filled, so publishers waited for a time proportional to the history size (about 27ns per entry: 0.3us at 10 entries, 27us at 1,000, 0.28ms at 10,000) | `topic.go` `subscribe` | performance | medium | M | P3 | **fixed** in `74f49bb`: the snapshot is taken and the private channel filled with no lock held, then the write lock is held only to check the history version and register (constant time). After two interrupted attempts it falls back to the locked replay. Median publish latency during joins at 10,000 messages: about 105us to 84ns; at 1,000: about 10us to 0.3us. Tail latency (GC, buffer allocation) unchanged |
| README example used `pubsub.WithLockFreeHistoryOpt(100)`, which does not exist | `README.md` | doc error | low | S | P3 | **fixed** in `b48e435` |
| Under a constant stream of publishes `Subscribe` falls back to replaying under the write lock, with the old proportional stall, after two interrupted lock-free attempts. The attempt count (`optimisticReplayAttempts`) is a guess, not tuned | `topic.go` | tuning | low | S | P3 | open; measure with a publisher that never pauses before changing |
| Each history subscriber gets a buffer of twice the history capacity (`historyBurstFactor`), so a join at 10,000 messages allocates about 320KB, which now dominates `Subscribe` cost and tail latency | `topic.go`, `history.go` | performance | low | S | P3 | open; the sizing is a policy choice, so changing it is a behavior decision |
| `SubscribeFunc(nil)` registered a subscription whose goroutine crashed the process on the first message | `topic.go` `subscribeWithFunc` | bug | medium | S | P2 | **fixed** in `c7ef20e` (behavior change: now panics at the call site). Through `NewPubSub`/`NewShardedPubSub` this covers `SubscribeFunc` and `SubscribeAllFunc`, pinned by `TestPubSub_SubscribeFunc_NilFunctionPanicsAndLeavesPubSubUsable` (including that the PubSub stays usable) and `TestPubSub_SubscribeFunc_NilFunctionStillCreatesTopic`. `AddFeedingFunc` already tolerates nil |
| `sliceHistory.Push` evicts with `history[1:]`, so evicted messages stay referenced by the backing array until it is reallocated | `history.go` | memory retention | low | S | P3 | open; behavior-visible only as memory use |
| Blocked-publish tests wait `settleTime` (20ms) for the publisher to block instead of observing it; deterministic only with a hook between the snapshot and the send | `reliable_test.go` | test determinism | low | M | P3 | open; passed 400 iterations at `-cpu 1,2` under `-race` |
| Commit `3592beb` fails `make lint` (the new timing constants are unused until the next commit); `75bf393` fixes it | git history | process | low | S | P3 | accepted by the user (2026-12-18): leave the history as is; keep it in mind when bisecting |
| `Observer` no-op methods and `FeedingFunc.Feed` showed 0% coverage | `pubsub.go` | coverage gap | low | S | P3 | **fixed**: covered by `pubsub_contract_test.go` |
| The replay snapshot was taken before the topic lock, so a message published in between was missed or duplicated | `topic.go` | bug | medium | M | P2 | **fixed** in `e04afbe` together with the row above: replay now happens under the write lock |
| `TestPubSub_AddFeedingFunc_Multiple` was timing-dependent: two feeders published into a buffer-1 subscriber with non-blocking sends, so the second message was dropped if the reader was slow | `pubsub_test.go` | test determinism | medium | S | P2 | **fixed** in `9300455`: the subscriber has room for both and the test waits for exactly two messages; 600 runs at `-cpu 1,4` under load |
| `TestApplyChan_UnbufferedChannel` was timing-dependent: an unbuffered `ApplyChan` output drops unless a receiver is already waiting | `filter_test.go`, `filter.go` | test determinism | medium | S | P2 | **fixed** in `9300455`: split into a test that pins the drop and one that offers messages until a waiting receiver gets one |
| `RingBuffer.Push` panics on `nil` and on overwriting a slot with a different concrete type (`atomic.Value`). A lock-free topic exposes both through `Publish`: publishing mixed message types, or `nil`, panics once the buffer wraps | `pkg/ringbuffer/ringbuffer.go` | bug | high | S | P1 | **fixed** in `da4909f`: messages are stored in a fixed entry type. Costs one 16-byte allocation per push (lock-free topic publish about 46ns to 59ns). Covered by `TestRingBuffer_Push_AcceptsNilAndMixedTypesAcrossLaps` and `TestTopic_History_AcceptsAnyMessageIncludingNilAndMixedTypes` |
| Publishing to the wildcard topic `"*"` publishes twice (as the named topic and as the wildcard): each subscriber receives every message twice and the result counts double | `pubsub.go` `Publish`, `PublishReliable` | bug | medium | S | P2 | **fixed** in `04695a6`; covered by `TestPubSub_Publish_ToTheWildcardTopicDeliversOnce` and `TestPubSub_PublishReliable_ToTheWildcardTopicDeliversOnce` |
| Regression from the history atomicity fix: `Publish` and `PublishReliable` recorded history under the read lock without `defer`, so a recovered panic from the history store left the topic locked and every later `Subscribe` hung | `topic.go` | bug | high | S | P2 | **fixed** in `ba0665d`; covered by `TestTopic_Publish_PanicWhileRecordingHistoryDoesNotLeaveTheTopicLocked` (uses a history store that panics on purpose since `da4909f`) |
| `go.mod`/`go.sum` were not self-sufficient: with `GOWORK=off` the module does not build, either as committed (missing `go.sum` entry for `go.yaml.in/yaml/v3`) or with the uncommitted working-tree changes (missing entries for `prometheus/client_golang@v1.25.0`, `golang.org/x/sys@v0.50.0`). It builds only through the parent `go.work`, so a standalone clone or CI without the workspace fails | `go.mod`, `go.sum` | build | high | S | P1 | **fixed in the working tree**: `go mod tidy` was run on the user's request and `GOWORK=off` build, vet and `go test -race` pass. `go.mod`/`go.sum` are still uncommitted and include the owner's earlier dependency bumps, so committing them is the user's call |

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
| `topic.go` mixes the `Topic` interface, implementation, options and constructor | `topic.go` | Move Function to separate files | deferred: low value after the consolidation (one implementation type, one options block); revisit if the file grows |
| One concept with three names: `subscribeWithHistory`, `subscribeWithBuffer` alias, `SubscribeWithBuffer` | `topic.go`, `history.go` | Rename Function, Inline Function | done, `42b13b7` |
| `subscriptions: make([]*subscription, 0)` instead of the zero value | `topic.go` | Remove redundant initialisation | done, `2679ecd` |
| `removeAndClose` mixed finding, copy-on-write removal and closing | `topic.go` | Extract Function (`removeSubscription`, `withoutIndex`) | done, `a604cd3` |
| Exported docs named unexported constructors; panic, goroutine-lifetime and observer-callback contracts undocumented; stale `Push` comment | `topic.go`, `history.go` | Comment corrections | done, `3abac27` |
| Two observer fakes (`mockObserver`, `recordingObserver`) | `observer_test.go`, test helpers | Consolidate | done, `3592beb` |
| Bare millisecond literals in blocked-publish tests | tests | Replace Magic Number with Constant | done, `75bf393` |
| Characterization tests in one file with inconsistent names (`TestCharacterize_*` and others) | tests | Move and rename by source file | done, `9f60366` |
| `newTopicWithHistory`/`newTopicWithLockFreeHistory` differed only in the store | `history.go` | removed by the fold | done, `2e84c0d` |
| `Publish`/`PublishReliable` share a notify, lock, deliver, notify skeleton but differ in lock policy and where history is recorded | `topic.go` | Extract (not done) | deferred: merging them would need a lock-policy parameter, which hides the difference the design comment explains |
| `topicWithHistory` was a shallow wrapper: it forwarded `Unsubscribe`, `Close`, `Shutdown` and the subscribe methods, and its boundary with `pubsubTopic` caused the two history atomicity bugs | `history.go`, `topic.go` | Fold into `pubsubTopic` (history is an optional field) | done, `2e84c0d` (bugs fixed in `e04afbe`) |
| `ringBufferHistory` only forwarded `Push`, `GetAll` and `Cap` to `*ringbuffer.RingBuffer` | `history.go` | Remove wrapper; the ring buffer satisfies `historyStore` | done, `437bdda` |
| `reliableSendTimeout` and `deliver` lived in `topic.go` but are knowledge about sending to subscriptions | `topic.go`, `subscription.go` | Move beside `subscription` | done, `ed57b40` |
| The locking model was spread over four comments | `topic.go` | One design comment on `pubsubTopic` | done, `a09871f`, updated in `e04afbe` |
| Tests asserted concrete internal types (`topicWithHistory`, `ringBufferHistory`, `sliceHistory`) | tests | Assert behavior instead | done, `6a066c2` |

## Sprout / Wrap Register
None. No code has been sprouted or wrapped.

## Debt Budget & Broken-Windows Policy
Not yet set (Phase 6, deferred).

## Adopted Conventions
- Bugs found while characterizing are pinned and ledgered, never silently fixed.
- Structural and behavioral changes never share a commit.
- Public methods fail fast at the call site with a `pubsub:`-prefixed panic message, and the library never recovers from panics in user callbacks (`SubscribeFunc` functions, observers).
- Exported docs never mention unexported names.
- Tests are named `Test<Type>_<Method>_<scenario>`, live in the test file matching their source file, and tests that pin suspected bugs live together in `topic_quirks_test.go` with `Quirk` in the name.
- One verb per concept: subscribe, unsubscribe, deliver, notify.
- Anything that must be atomic with delivery (history recording and replay) lives inside `pubsubTopic` and uses its lock; a wrapper object cannot hold another object's lock.
