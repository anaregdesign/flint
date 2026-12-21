# Delivery over SubscribeMany

[Issue #76](https://github.com/anaregdesign/flint/issues/76) extends the
[Worker contract](worker.md) after [event-driven reconciliation](wake.md).

## Glossary

| ID | Term | Meaning | Requirement |
| --- | --- | --- | --- |
| M01 | SubscribeMany | One logical Hitch stream carrying message bodies for several assignments. Whistle owns the receiver. | FL-MANY-01 |
| M02 | partition head | The first normal delivery awaiting completion on one partition of the test subscription. | FL-MANY-02 |
| M03 | baseline | Exclusive end offset with no unsettled work before the sample starts. | FL-MANY-02 |
| M04 | settlement | The settled cursor and durable acknowledgement cursor both reach the expected exclusive end offset. | FL-MANY-02 |
| M05 | reservation | Start of a recorded Worker attempt, in Unix milliseconds from Whistle history. | FL-MANY-02 |

## FL-MANY-01 · Transport boundary

The Server sends a private wake after commit. The Worker publishes via
the Whistle Remote SDK and receives authenticated Push. Whistle and Hitch
own SubscribeMany, assignment fencing, credit, retry and lease deadlines.
Keep Hitch and Tarp out of all Flint modules. Do not add per-partition
workers, timers, streams or discovery polling in Flint. Camp fixes
the shared Whistle service at one receiver per pool.

## FL-MANY-02 · Independent progress

After idle, pause the disposable events subscription and publish distinct
synthetic messages until both normal partitions have new work. Resume
once. The messages lack a valid job reference. The smoke gives this route a three-second
retry delay. Each must produce two
HTTP 400 responses from the Worker and one confirmed discard after
dead-lettering. No business effect is authorized.

For each partition check a positive number of unique publications,
the same number of terminal outcomes and settlement exactly at the
baseline plus that count. Check the partition head on each side. The
later first reservation must precede the earlier second reservation.
For example, first attempts at 10 and 15 followed by retries at 20
and 25 pass. A first attempt at 20 fails at equality. Missing work
on either side fails even if the aggregate count matches.

This finite observation assumes a healthy fixture and comparable Whistle
timestamps. It checks that both heads progress before either retry in
this sample. It does not establish general fairness, resource usage,
absence of polling in the underlying services or a latency guarantee.
The fixture reads public progress and history solely for observation.

## FL-MANY-03 · Measurement

Keep the [five-confirmation measurement](wake.md#fl-wake-03--measurement)
and recovery tick unchanged. Run the partition checks afterwards so
their traffic does not affect the measured interval.
