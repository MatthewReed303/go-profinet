# Observability

go-profinet reports what it does through a logger, a metrics callback
interface and counters on every component. It has no metrics dependency:
export the callbacks and counters with the library of your choice
(Prometheus, OpenTelemetry, expvar).

## Logging

Every component takes an optional `profinet.Logger`:

```go
type Logger interface {
	Debugf(format string, args ...any)
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}
```

`profinet.NewSlogLogger(handler)` adapts a `log/slog` handler,
`profinet.NewStdLogger(*log.Logger)` the standard logger and
`profinet.NopLogger()` discards. The library finds
`profinet.ContextLogger` (`InfoContext`, …) and `profinet.FieldLogger`
(`With`, `DebugKV`, …) by a type assertion on the configured logger;
`NewSlogLogger` and `NewSlogFieldLogger` implement both. A wrapper around
such a logger must implement them itself to keep the fields and the
context.

- The entries that belong to a request (below) are a constant message with
  fields. They go to `ContextLogger` with the request's context, so that a
  handler can take trace and span identifiers from it; without one to
  `FieldLogger`; without that to the printf method of their level, as one
  line `message key=value ...`.
- The DCP audit event goes to `FieldLogger` (message `dcp audit`, fields
  `source`, `service`, `outcome`, `block`, `qualifier`, `error`), else to
  `Infof`.
- Every other entry (lifecycles, background goroutines, the transports)
  goes through the printf methods.

| Message | Level | Fields | Context |
|---|---|---|---|
| `rpc: handler failed` | Warn | `opnum`, `source`, `error` | the handler's: an `rpc.Handler` panicked or called `runtime.Goexit` |
| `rpc: handler error`, `rpc: response not sent` | Warn | `opnum`, `source`, `error` | the handler's |
| `device: connect rejected` | Warn | `source`, `error` | the Connect's (the RPC handler's) |
| `device: connect: input IOCR does not fit`, `… output IOCR …` | Warn | `source`, `error` | the Connect's |
| `device: AR established` | Info | `ar`, `type`, `controller`, `source` | the Connect's |
| `device: decision failed` | Warn | `op`, `source`, `error` | the decision's (`Config.Authorize`) |
| `device: undelivered diagnosis alarms dropped` | Info | `slot`, `subslot`, `dropped` | the caller's of `AddDiagnosis` or `RemoveDiagnosis`; the device's own for a port mismatch it found |
| `dcp: Set decision failed` | Warn | `source`, `block`, `error` | the decision's (`Policy.Authorize`) |
| `dcp: identify response dropped` | Debug | `source`, `error` | the caller's of `Identify` |
| `dcp: set not allowed`, `dcp: SetAllowlist.Refused failed` | Warn | `dst`, `block`; `error` | the caller's of the Set |
| `controller: not allowed`, `controller: Allowlist.Refused failed` | Warn | `op`, `station`, `addr`, `record`; `error` | the caller's of the refused call |
| `controller: re-parameterized` | Info | `station`, `parameters` | the caller's of `Reparameterize` |

| Level | What is logged |
|-------|----------------|
| Debug | state transitions of controller lifecycles and device ARs, dropped or undecodable DCP frames, alarm transport details, release and abort details |
| Info | an AR running (controller) or established, released, aborted or idle-released (device), an IP address assigned with DCP |
| Warn | failures the component recovers from: a lifecycle failure and its retry with the backoff, a rejected Connect, a CM activity timeout, an expired data hold timer, a failed ApplicationReady, a DCP response queue overflow, a failing socket read |

Errors are returned to the caller, not logged at an Error level.

Logging is never on a cyclic hot path: the provider and consumer count,
they do not log per frame. The scheduler and the dispatcher do not log at
all (since v0.28.2): an expired data hold timer is logged with the abort
it causes, and a change of the primary AR of an AR set is reported by
`Device.SystemRedundancy`, not logged.

A device and a controller deliver their entries to `Config.Logger` (and a
controller's `Config.DCP.Logger`) on a goroutine of their own, in their
order, through a queue of 256 entries (since v0.28.2; `NopLogger` and a
nil Logger take none): no goroutine of theirs, cyclic, RPC or DCP, waits
for the Logger. When the Logger has a `DebugEnabled` method
(`NewSlogLogger`'s), they keep its answer and skip debug entries without
formatting them while it is false, asking again after each entry
delivered. An entry that does not fit is dropped, and
the Logger receives "log: N entries dropped" before the next entry it
gets. `Close` waits at most one second for the Logger to take the entries
still queued; past that they are dropped, and a Logger call in progress
ends on the queue's goroutine. Components used on their own
(`rpc.Server`, `rpc.Client`, `dcp.Responder`, `dcp.Client`, `lldp.Agent`,
`mrp.Entity`, `snmp.Agent`, `l2/bridge.Bridge`) deliver their entries the
same way, through a queue of their own (since v0.30.0); given the Logger
of a device or a controller, they share its queue. A Logger call that
panics or ends its goroutine (`runtime.Goexit`) is counted and the next
entry is delivered: `Callbacks.Log` (`profinet.ObservationStats`) of a
device, a controller and a DCP responder counts the entries delivered,
dropped, failed and abandoned.

## Metrics

`controller.Config.Metrics` and `device.Config.Metrics` take a
`profinet.Metrics`; embed `profinet.NopMetrics` and implement the callbacks
you need. Since v0.30.0 they run on the component's observation goroutine,
one call at a time and in the order of the events, through a bounded queue
(256) that no protocol goroutine waits for: a method that blocks delays only
the observations after it, and changes no answer, acknowledgement or
transition. An observation that does not fit is dropped and counted, so a
gap is visible even while a method blocks; a method that panics or calls
`runtime.Goexit` is counted as failed. `Callbacks.Observations`
(`profinet.ObservationStats`: `Delivered`, `Dropped`, `Failed`,
`Abandoned`) of `device.Device.Stats()` and `controller.Controller.Callbacks()`
counts them; a device shares the queue with `Handler.StateChanged`. The
security events (`device.Config.Events`, `controller.Allowlist.Refused`)
have a queue of their own: see [Security-event capacity](#security-event-capacity).

| Callback | Controller | Device |
|----------|------------|--------|
| `OnStateChange(station, from, to, err)` | every lifecycle transition of a device (`Offline` … `Running`, `Stopped`), with the error of a failure | every AR transition (`Parameterizing` … `Data`, `Closed`) |
| `OnConnect(station, d, err)` | a Connect answered or failed, with its round trip | a Connect from a controller decided, before its answer is sent (err: the refusal) |
| `OnAbort(station, err)` | an AR that ended without a release (watchdog, abort by the device, lost AR) | an AR aborted (data hold, CM activity timeout, alarm transport) |
| `OnRecord(station, op, index, d, err)` | `ReadRecord`, `WriteRecord`, `WriteMultiple` (index 0xE040), `ReadIM0`, `ReadDiagnosis`; not one the allow-list refused, which was not sent (`Allowlist.Refused` reports it) | every Read, ReadImplicit and Write it served, before its answer is sent (err: the refusal) |
| `OnAlarm(station, type, high)` | every alarm received | every alarm sent |
| `OnRetry(station, attempt, wait, err)` | the next connection attempt after a failure and its backoff | — |

`station` is the peer: the device's name on a controller, the controller's
on a device. Classify `err` with the sentinels ([ERRORS.md](ERRORS.md)) to
label a counter by result. [examples/observability](examples/observability/main.go)
keeps Prometheus-style counters this way.

## Counters

| Component | Method | Counters |
|-----------|--------|----------|
| `l2.Mux` | `Stats()` | `Received`, `Malformed`, `Unclaimed` (no subscription selected the frame; a subscription with a `Matcher` takes every frame and decides in its `Recv`), `Overflow` (a subscription's queue was full), `Sent` |
| `l2.Subscription` | `MatcherFailed()` | the frames skipped because the subscription's `Matcher` panicked |
| `dcp.Client` | `Malformed()` | DCP frames that did not decode |
| `dcp.Responder` | `Stats()` | `Identify`, `Get`, `Set`, `Malformed`, `Ignored` (not for this station), `RateLimited`, `Refused` (Set blocks refused, including those answered with "resource error" during another requester's transaction), `Callbacks` (`Policy.Authorize` running, and those `Close` abandoned; `SecurityEvents`: the `Policy.Audit` events delivered, dropped, failed and abandoned; `Observations` stays zero; `Log`) |
| `lldp.Agent` | `Sent()`, `Malformed()`, `Notifications()`, `LocalFailed()`, `LocalCalls()` | LLDP frames sent, frames that did not decode, the `OnChange` calls (delivered, coalesced as dropped, failed, abandoned), the frames for which `Local` gave no information (it did not return within `LocalTimeout`, panicked, ended its goroutine or still ran), the `Local` calls running and those the agent stopped waiting for |
| `rpc.Client` | `Malformed()`, `Foreign()` | packets that did not decode, packets for a call from another host than the called one (dropped) |
| `rpc.Server` | `Stats()` | `Requests`, `Retransmits` (answered from the response cache), `Malformed`, `Rejected`, `Busy` (rejected with `StatusServerTooBusy`: no activity state free, a newer call on an executing activity, or no worker within `HandlerTimeout`), `Cancelled` (calls the client cancelled), `HandlerFailures` (calls whose handler panicked or called `runtime.Goexit`, answered with a FAULT) |
| `alarm.Manager` | `Malformed()`, `Unknown()` | RTA PDUs that did not decode, PDUs for no endpoint |
| `alarm.Endpoint` | `Stats()` | `Sent`, `Received`, `Retransmits`, `Duplicates`, `OutOfSequence`, `Acks`, `Nacks`, `Busy`, `Failed` (`OnData` and `OnErr` calls that panicked or ended their goroutine), `Abandoned` (a call `Close` stopped waiting for) |
| `rt.Provider` | `Stats()` | `Sent`, `SendErrors`, `SendOverrun` (frames not sent because the previous `Send` had not returned), `SendFailed` (`Send` calls that panicked or ended their goroutine), `FillOverrun` (Ticks at which the previous `Fill` had not returned), `FillFailed` (`Fill` calls that panicked, ended their goroutine or returned after `FillTimeout`), `Running` (`Fill` and `Send` calls running) |
| `rt.Consumer` | `Stats()` | `Received`, `Stale` (cycle counter did not advance), `Malformed`, `WrongSource`, `Expired` (watchdog), `LastCounter`, `Overrun` (updates replaced by a newer one before `OnUpdate` took them), `Failed` (`OnUpdate` calls that panicked or ended their goroutine) |
| `rt.Task` | `Stats()` | `Cycles`, `Missed`, `MaxLateness`, `MeanLateness`, `MinInterval`, `MaxInterval`: the scheduling jitter of a provider or watchdog |
| `rt.Dispatcher` | `Unknown()` | cyclic frames for no consumer |
| `device.Device` | `Stats()` | the `dcp.Responder` and `rpc.Server` counters above, `UnknownFrames` (cyclic frames for no AR), per IOCAR (`ARs`, keyed by `ARInfo.ID`) the `rt.Consumer` and `rt.Provider` counters: output frames from another source, stale, malformed, watchdog expiries; `Callbacks` (`profinet.CallbackStats`): the application callbacks running and those abandoned by an AR's abort, by their request's deadline or by `Close`, the ordinary observations (`Metrics`, `StateChanged`: `Observations`), the security events (`Events`: `SecurityEvents`) and the log entries; `Store` (`device.StoreStats`): the saves of `Config.Store` (saved, failed, refused as busy, reconciled, and whether the store is uncertain); and `Busy`: the RPC requests refused at once because every reservation for application code (6 of the 8 RPC workers, one per source address) or its source's was taken; `OnOutput`: the `Config.OnOutput` calls (delivered, merged into the next one as dropped, failed, abandoned) |
| `controller.Device` | `Stats()` | `Connects`, `Aborts`, `Alarms`, `Notifications` (the `OnState` and `OnAlarm` calls: delivered, dropped, failed, abandoned), `OnInput` (its calls, those merged into the next one as dropped), and the `Provider`, `Consumer` and `Cycle` stats of the current AR |
| `controller.Controller` | `Callbacks()` | `Observations`: the `Metrics` calls; `SecurityEvents`: the `Allowlist.Refused` reports from the controller's own goroutines; `Log` |
| `netstack.Stack` | `Stats()` | `ReceivedIP`, `SentIP`, `BadChecksum`, `Fragments`, `NoSocket`, `Overflow`, `ARPRequests`, `ARPReplys` |
| `l2/bridge.Bridge` | `Stats(port)` | `Received`, `Sent`, `Local` (delivered to the device), `Forwarded`, `Dropped` (blocked, boundary, full queue), `SendErrs` |
| `mrp.Entity` | `Status()`, `Notifications()` | role and acting role, state, ring open, blocked ports, `Transitions`, `TestsSent`, `TestsReceived`, `TopologyChanges`, `LinkChanges`, `Forwarded`, `Malformed` (`device.Device.MRPStatus()` on a device); the `OnChange` calls (delivered, coalesced as dropped, failed, abandoned) |
| `snmp.Agent` | `Stats()` | the snmp group counters (`InPkts`, `OutPkts`, `InBadVersions`, `InBadCommunityNames`, `InASNParseErrs`, requests by type, `OutTooBigs`, `OutNoSuchNames`, `OutGetResponses`) and `SilentDrops`, `UnsupportedPDUs`, `RateLimited`, `Disabled` (datagrams dropped while a controller disabled the agent with CIMSNMPAdjust) |
| `vnet.Endpoint` | `Stats()` | `Sent`, `Received`, `Dropped`, `Duplicated`, `Corrupted`, `Reordered` (injected faults), `Overflow`, `LinkDrops` |

## Events

- `dcp.Policy.Audit` receives an event for every DCP Set block a device
  applied, refused or rate-limited (its requester, block and outcome), on
  the responder's audit goroutine.
- `controller.DeviceConfig.OnState(from, to, err)` reports every transition
  of a device's lifecycle with the error of a failure;
  `OnAlarm(AlarmEvent)` every alarm received, after the controller
  acknowledged it. Both run on the device's notification goroutine; the
  lifecycle and the alarm goroutine do not wait for them.
- `device.Handler.StateChanged(ar, from, to)` reports every AR transition on
  the device (on the observation goroutine), `AlarmAck` every
  acknowledgement, `NameChanged`, `IPChanged`, `Signal` and
  `ResetToFactory` the DCP requests (on the responder's Set goroutine,
  which Identify and Get do not wait for).
- `controller.Device.AR()` and `device.Device.ARs()` describe the current
  ARs; `controller.Device.ModuleDiff()` the differences the device reported.

## Security-relevant facts

The facts an application needs for audit records and detection, as typed
values (policy 1.7, OBS-R02). Every one is opt-in. Since v0.30.0 the
observations (`Events`, `StateChanged`, `Metrics`, `Policy.Audit`) are
delivered in their order through bounded queues that the goroutine that
observed them does not wait for (ADR-0021 of the engineering standards:
drop and count). `Events`, `Policy.Audit` and the queued
`Allowlist.Refused` have queues of their own, apart from `Metrics` and
`StateChanged` ([Security-event capacity](#security-event-capacity)). One
that does not fit is dropped and counted (`Callbacks.SecurityEvents.Dropped`
for a security event, `Callbacks.Observations.Dropped` for the others), so
a gap is visible without the callback; one that panics or calls
`runtime.Goexit` is counted as failed and changes nothing.
`Allowlist.Refused` and `SetAllowlist.Refused` run on the application's
goroutine that made the refused call; a refusal on a goroutine of the
controller is queued on the controller's security-event queue.

| Fact | Where | Key | Stage it names |
|---|---|---|---|
| A decision of `device.Config.Authorize` | `device.Config.Events`, `EventDecided` (`Op`, `Err` nil when allowed, `Status` of a refusal) | `ARID` (= `ARInfo.ID`) and `ARUUID`, the record's address; for a Connect, `Source` and the claimed `ARUUID` (the AR does not exist yet) | decided. Whether the operation then took effect is another fact: `Handler.StateChanged` for an AR, `Metrics.OnRecord` for a record |
| A Connect refused, for any reason (malformed, `MaxARs`, a decision, a state conflict) | `device.Config.Events`, `EventConnectRefused` (`Status`, `Err`) | `Source`, the claimed `ARUUID` | answer built; whether the controller received it is not known |
| An AR admitted, re-parameterized and closed with its reason | `device.Handler.StateChanged` (`ARInfo.CloseReason`: the abort reason, 0 after a release) | `ARInfo.ID`, which the device never reuses; `ARInfo.UUID` is reused by a rerun | the transition the device made |
| A DCP Set block applied, refused, denied by `Policy.Authorize`, refused read-only, refused while an AR set RejectDCPsetRequests (`AuditRejectedByAR`); a source rate-limited; an unsupported request | `dcp.Policy.Audit`, `AuditEvent.Outcome` | the claimed source MAC address | applied means the station returned success; refused and denied mean the answer built |
| A request a controller or `RecordClient` may not send (`controller.Allowlist`): a Connect, Read, ReadImplicit, Write, Control, DCP Set | `Allowlist.Refused`, `controller.Refusal` (`Op`, `Record`, `Block`, `Err`) | `Station` (the controller's device), `Addr`, `AR`, `MAC` for a DCP Set | refused before sending: the device saw nothing |
| A DCP Set a requester may not send (`dcp.SetAllowlist`) | `SetAllowlist.Refused`, `dcp.SetRefusal` (`Block`, `Qualifier`, `Err`) | `Dst` | refused before sending |
| An `rpc.Handler` that panicked or called `runtime.Goexit` | `rpc.Server.Stats().HandlerFailures` and the entry `rpc: handler failed` | none: an aggregate counter | answered with a FAULT |
| Input that breaks framing or sequence; limits reached | the counters above (`Malformed`, `WrongSource`, `Stale`, `Unknown`, `Busy`, `RateLimited`, `Overflow`) | none: aggregate counters | counted when dropped |

Keys: `ARInfo.ID` numbers the ARs of a device from 1 and is never reused
while the device runs; it is the key to join a decision, the transitions of
its AR and its counters. None of these identifiers, nor a station name or
an address, belongs in a metric label.

Not reported: the answer written to the network and its receipt by the
peer (the RPC server writes the answer after the device built it); a
Release is visible only as the transition to Closed with reason 0. On the
cyclic path nothing is called: anomalies are counted per AR and read with
`Device.Stats`, which costs the cyclic goroutines nothing more.

## Security-event capacity

Policy 1.11, OBS-R03: ordinary observations cannot take the capacity the
security events need to be admitted, nor hold up their delivery. Each
component delivers its security events through a queue and a goroutine
of their own:

| Component | Security events (`Callbacks.SecurityEvents`) | Ordinary observations (`Callbacks.Observations`) |
|---|---|---|
| `device.Device` (`Stats()`) | `Config.Events` (`EventDecided`, `EventConnectRefused`) | `Config.Metrics`, `Handler.StateChanged` |
| `controller.Controller` (`Callbacks()`) | `Allowlist.Refused` of the controller's own goroutines (a refusal of a call the application made runs on its goroutine and is not queued) | `Config.Metrics` |
| `dcp.Responder` (`Stats()`; on a device `Stats().DCP`) | `Policy.Audit` | none (zero) |

- **Admission.** Each queue holds 256 entries (memory: 256 closures per
  queue) and is delivered by one goroutine, the only one it adds. Posting
  never waits: the protocol goroutine that observed the fact goes on at
  once. Ordinary observations go to the other queue, so however many
  there are, and however long `Metrics` or `StateChanged` blocks, they
  never take a security event's place.
- **Saturation.** While a security-event queue is full (its consumer
  blocks, or events come faster than it returns, for example a peer that
  sends refused requests in a loop), a new event is dropped and counted in
  `SecurityEvents.Dropped`; the losses of ordinary observations are counted
  in `Observations.Dropped` only. The counts are kept by the library and
  read with `Stats`/`Callbacks`, whether or not a consumer runs. A flood
  of security events costs no memory beyond the queue, no goroutine and
  no wait on the protocol path; the DCP responder also limits the audits
  of unsupported requests per source before they are queued
  (`AuditsSuppressed`).
- **Delivery.** One event at a time, in the order of the events of that
  queue. Security events and ordinary observations are not ordered with
  each other; join them by their keys (`ARID`, `ARUUID`, the station). A
  call that panics or calls `runtime.Goexit` is counted in `Failed` and
  delivery goes on. A blocked security consumer delays only the security
  events behind it; a blocked ordinary consumer delays no security event.
  PROFINET mandates no application event or audit delivery, so no
  protocol ordering is affected: the facts are the library's own optional
  observations.
- **Shutdown.** A device's `Close` lets both queues drain while it waits
  for application code (`CloseTimeout`); a device's and a controller's
  `Close` then close the two queues together, each with the rest of the
  library's second, within the one end time (`CloseTimeout` + 1 s), so a
  blocked `Metrics` does not take the time of the security events, nor
  the reverse. A DCP responder's `Close` waits at most 1 s for its audit
  queue. Past the bound, the call in progress is
  abandoned (`Abandoned`; it ends on its own goroutine) and the entries
  still queued are dropped (`Dropped`), counted when `Close` returns.
  Called from a callback, `Close` does not wait for that callback's queue;
  what is queued behind it is dropped and counted.

Tests: `device/security_events_test.go` (a blocked `Metrics` with more
ordinary observations than the queue holds while a refused Write and a
refused Connect are reported; a blocked `Events` while `Metrics` goes on
and `Close` keeps its bound; a flood of security events),
`controller/security_events_test.go` (the same two ways for `Metrics`
and `Allowlist.Refused`), `dcp/authorize_test.go`
(`TestAuthorizeRefusesEverySetBlock`: audits counted as security events
only) and `internal/guard/queue_test.go` (`TestCloseAll`).

## Captures

`pcap.NewWriter` writes frames in pcap format; wrap a `l2.Port` to record
what a component sends and receives (the interop suite and profinetctl's
`--pcap` do), and open the file with Wireshark, whose PROFINET dissectors
decode DCP, RT, alarms and the PNIO blocks.
