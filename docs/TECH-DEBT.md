# Technical Debt

## Debt Ledger
| Item | Location | Type | Risk | Effort | Priority | Status |
|---|---|---|---|---|---|---|
| Observer re-entrancy deadlock: `OnPublish`, `OnSubscribe` and `OnUnsubscribe` run under the topic lock, `OnDrop` runs after release. An observer that calls back into the topic can deadlock | `topic.go` `publishWithSendFunc`, `subscribeWithBuffer`, `Unsubscribe`, `Shutdown` | bug (pinned) | high | M | P1 | open, pinned by `TestCharacterize_ObserverLockScope` |
| `PublishReliable` holds the read lock for up to 100ms per subscriber per message, so `Subscribe`/`Unsubscribe` block meanwhile | `topic.go` `PublishReliable` | design | high | M | P1 | open, pinned by `TestCharacterize_PublishReliable_TimeoutAndLockHold` |
| History is recorded after publish, not atomically with it; a subscriber joining between the two misses the message in both replay and live delivery | `history.go` `publishAndRecord` | bug (pinned) | medium | M | P2 | open, pinned by `TestCharacterize_HistoryRecordedAfterPublish` |
| `Close` does not mark the topic closed; later `Subscribe` succeeds and its channel is never closed | `topic.go` `Shutdown` | bug (pinned) | medium | S | P2 | open, pinned by `TestCharacterize_TopicUsableAfterClose` |
| `Shutdown` with an already-cancelled context is a no-op and fires no `OnUnsubscribe` | `topic.go` `Shutdown` | behavior (pinned) | low | S | P3 | open, pinned |
| `WithLockFreeHistory` silently wins over `WithHistory` | `topic.go` `NewTopic` | API quirk (pinned) | low | S | P3 | open, pinned |
| `Unsubscribe` of an unknown channel is a silent no-op and does not close it | `topic.go` `Unsubscribe` | API quirk (pinned) | low | S | P3 | open, pinned |
| `Observer` no-op methods and `FeedingFunc.Feed` show 0% coverage | `pubsub.go` | coverage gap | low | S | P3 | open |

Pinned means a test asserts today's behavior, not that the behavior is correct. Changing any of these is a behavior change and needs its own commit, and for a public library it needs a compatibility decision.

## Smell Inventory
| Smell | Location | Refactoring | Status |
|---|---|---|---|
| Phase 2 not started | | | pending |

## Sprout / Wrap Register
None. No code has been sprouted or wrapped.

## Debt Budget & Broken-Windows Policy
Not yet set (Phase 6, deferred).

## Adopted Conventions
- Bugs found while characterizing are pinned and ledgered, never silently fixed.
- Structural and behavioral changes never share a commit.
