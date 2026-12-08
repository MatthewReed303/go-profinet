# Upgrading

What an application changes when it moves to a release whose notes have a
"Breaking" section. Releases without one need nothing.

## v0.32.0

The Go API is compatible (additions only). Cyclic data starts with the
peer's first qualifying frame (valid or backup) (issue #148).

### device

- An IOCAR has a new state between ApplicationReadyPending and Data:
  `ARStateWaitData`, until the controller's first qualifying output frame arrives. A
  switch over `ARState` that lists every state needs a case for it; code
  that waits for `ARStateData` needs no change. A handler sees
  ApplicationReadyPending → WaitData → Data, or ApplicationReadyPending →
  Data when the outputs came first.
- An AR whose controller sends no output frame ends with
  `pnio.AbortCMITimeout` after its CM activity timeout
  (ActivityTimeoutFactor × 100 ms), not with `pnio.AbortConsumerDHT` one
  data hold time after Data.
- A Read, Write or Control request of the AR holds the CM activity timer
  and its response restarts it, so a controller that keeps reading during
  startup keeps its AR, and a slow record handler does not expire it.
- A read of index 0xFBFF (the trigger read) returns no data and no error
  and no longer reaches `Handler.ReadRecord`.
- A test that plays the controller by hand sends an output frame after
  the ApplicationReady, or waits for `ARStateWaitData` instead of
  `ARStateData`.

### controller

- A device that sends no valid input frame after the ApplicationReady
  fails after `ActivityTimeout` (default 10 s) with `profinet.ErrTimeout`,
  not after one data hold time.

### rt

- `rt.Consumer` drops primary frames without DataValid
  (`ConsumerStats.Invalid`): they do not reload the data hold time, do not
  count in `Received`, and do not reach `OnUpdate` or `Read`. Code that
  watched `OnUpdate` for the DataValid bit to drop sees only valid and
  backup frames; a provider that keeps sending invalid primary frames now
  lets its consumer expire.

## v0.31.0

The Go API is compatible (additions only). `rt.Provider` and
`lldp.Agent` no longer run an application's function on their own
goroutines: the device and the controller send as before, an application
that uses `rt` or `lldp` on its own is affected. A controller call that
the allow-list refuses waits for `Allowlist.Refused` only within its
context.

### rt.Provider: Fill and Send

- `Tick` never calls an application's `Fill` or `Send`: they run on
  goroutines of the provider, one call of each at a time, and `Tick`
  returns at once. Call `Provider.Close` when the provider is no longer
  ticked: it ends those goroutines.
- What `Fill` writes goes out with the next `Tick`, one cycle later than
  before. A `Tick` that comes while the previous `Fill` runs sends the
  C_SDU as it is and counts `ProviderStats.FillOverrun`; a `Fill` that
  panics, ends its goroutine or returns more than
  `ProviderConfig.FillTimeout` (default 100 ms) after it started changes
  nothing (`FillFailed`).
- A frame encoded while the previous `Send` runs is not sent
  (`SendOverrun`); a `Send` that panics or ends its goroutine is counted
  (`SendFailed`). `Stats().Sent` counts the frames once `Send` returned.
- A test that read the frames right after `Tick` waits for them (for
  example until `Stats().Sent` grew).

### lldp.Agent: Local

- `Local` runs on a goroutine of its own, and the agent waits for it at
  most `AgentOptions.LocalTimeout` (default 1 s). A call that does not
  return in time, panics or ends its goroutine is counted (`LocalFailed`)
  and the agent announces what the last call that returned in time gave;
  before one did, `SendNow` returns an error and no frame is sent. While a
  call the agent stopped waiting for still runs, `Local` is not called
  again.
- `Close` no longer waits for `Local`; `SendNow` after `Close` returns an
  error matching `net.ErrClosed`.

### controller: Allowlist.Refused

A refusal of the application's own call (`RecordClient`, `Device`'s
`ReadRecord`, `WriteRecord`, `Reparameterize`) is reported to `Refused`
on a goroutine the call waits for only until its context ends; then the
call returns its `*NotAllowedError` and `Refused` goes on on its own.

## v0.30.0

The Go API is compatible (additions only). What changed is on which
goroutine application code runs, and that a protocol goroutine no longer
waits for it.

### Observations arrive after the event, and can be dropped

`Metrics` (device and controller), `device.Config.Events`,
`device.Handler.StateChanged` and `dcp.Policy.Audit` are called on the
component's observation goroutine, in their order, through a bounded queue
(256). The answer, acknowledgement or transition they report has already
gone out when they run. An observation that does not fit is dropped and
counted in `Callbacks.Observations` of `Stats()` (device, DCP responder)
or `Controller.Callbacks()`.

- Code that expected `StateChanged` to have run when the call that caused
  the transition returned waits for it (a channel the method closes, or a
  poll of `ARs`).
- A test that reads counters right after a call waits until
  `Callbacks.Observations.Delivered` reaches what it expects.
- `Config.Events`, `Metrics` and `Audit` no longer make the device take a
  reservation of its RPC workers; `Handler`, `Authorize` and `Store` do.

### Controller notifications: OnState and OnAlarm

`controller.DeviceConfig.OnState` and `OnAlarm` run on the device's
notification goroutine. `OnAlarm` runs after the controller acknowledged
the alarm (it used to run before). `WaitState` still returns only after
`OnState` ran for the state it waited for, unless that notification was
dropped (`Stats().Notifications`). Neither the lifecycle nor the alarm
goroutine waits for them, so a blocking `OnState` no longer stops the
reconnect.

### DCP Set

The responder runs a Set request, the station's Set methods, `Signal` and
`Policy.Authorize` included, on its Set goroutine and answers Identify
and Get meanwhile. A Set of another requester that arrives while one runs
is refused at once with block error 4 ("resource error"); a requester
retries it as it retries a refusal inside another requester's
transaction. A retransmission of the Set in progress is ignored: the
Set's answer answers it.

### DCP identity

The responder answers Identify, Get and Hello from a snapshot of
`Station.Identity`, not by calling it for each request. `NewResponder`
takes the snapshot on the caller's goroutine, and the Set goroutine takes
it again after each Set request, as it runs the Set methods (one that
panics keeps the snapshot and is counted in `ResponderStats.IdentityFailed`).
An application that implements `dcp.Station` itself and changes the
identity other than through a DCP Set (its DHCP options, its role, its
alias) calls `Responder.SetIdentity` with the new one. The IO-Device does
this itself.

### Config.Store

The device saves one change at a time, outside its locks; each call of the
store is bounded by `Config.StoreTimeout` (5 s). A change that comes while
another is saved is refused at once: a DCP Set with "resource error", an
I&M or SNMP-adjust write with PNIORW "resource busy" (0xC2). A failed save
(error, timeout, panic) leaves the store uncertain (`Stats().Store`); the
device reads it back before the next change, once no call of the store
runs, and restores the state it runs with. A `Store` whose calls take
longer than `StoreTimeout` raises it.

### Modeled record writes after the AR ended

A `WriteRecord` of a modeled record whose Handler returns after its AR's
abort was admitted, after its request ended, after the AR lost the
submodule or after `Close` is answered "state conflict" (PNIORW 0xB5) and
not stored.

### Packages used on their own

- `l2`: a `Matcher` runs in its subscription's `Recv`, on the caller's
  goroutine: the demultiplexer queues every frame for such a subscription,
  so its queue fills with frames the Matcher later skips, and `Unclaimed`
  no longer counts them. `Mux.SubscribeSelector` selects by EtherType
  and FrameID range on the demultiplexer, as the library's own
  subscribers do; prefer it. A Matcher that panics skips the frame
  (`Subscription.MatcherFailed`).
- `rt`: `Consumer.OnUpdate` runs on a goroutine of the consumer with the
  newest update; one replaced before it was taken is counted in
  `ConsumerStats.Overrun`. A panic is counted (`Failed`). In
  `Provider.Tick`, `Fill` and `Send` run without the provider's lock; an
  `Update` made while `Fill` runs is replaced by what `Fill` writes
  (v0.31.0 moves them off `Tick`).
- `alarm`: `OnErr` runs on the endpoint's goroutine, as `OnData` does; ERR
  PDUs that arrive while it runs are reported by one more call. Panics are
  counted (`EndpointStats.Failed`); `Close` waits at most one second for a
  call in progress.
- `lldp`, `mrp`: `OnChange` runs on a notification goroutine of the agent
  or entity; changes made while it runs are coalesced into one more call
  (`Notifications`).
- `rpc`, `dcp`, `lldp`, `mrp`, `snmp`, `l2/bridge`: the Logger is called on
  a goroutine of the component through a bounded queue; `Close` waits at
  most one second for it.

## v0.29.0

The Go API is compatible: no exported identifier was removed or changed.
What changed is when calls return and what `Close` waits for.

### `device.Device.AbortAR` requests the abort

Before, `AbortAR` returned once the AR was released. Now it returns once the
abort is admitted: the AR refuses records, alarms and cyclic use at once,
and its `Config.Authorize` grant has ended, but its FrameID, alarm
endpoints, submodules and entry in `ARs` are released afterwards, on a
goroutine of the device, and `Handler.StateChanged` reports Closed after
that.

- Code that only ends an AR needs no change.
- Code that reads `ARs`, `Stats` or the submodule owners right after
  `AbortAR` and expects the AR gone waits for the release:

  ```go
  done, err := dev.AbortARDone(uuid)
  if err != nil {
      return err // profinet.ErrNotFound: no such AR
  }
  select {
  case <-done: // released
  case <-ctx.Done():
      return ctx.Err()
  }
  ```

- Until the release, the AR is still found: a second `AbortAR` joins the
  abort and returns nil, where it used to return `profinet.ErrNotFound`
  once the first had returned. Code that relies on `ErrNotFound` to learn
  that an AR is gone waits for `AbortARDone` first.
- `AbortAR` may now be called from every `Handler` method; from
  `AlarmAck` it used to deadlock.
- An alarm that waits for the previous alarm of its priority when the
  AR's abort is admitted is not sent: `SendAlarm` returns an error
  matching `profinet.ErrAborted`.

### `Close` is bounded and may be called from a callback

`device.Device.Close`, `controller.Device.Close`, `controller.Controller.Close`
and `dcp.Responder.Close` wait for application code (Handler methods,
`Authorize`, `Events`, `Metrics`, `Store.Save`, `ApplyIP`, `SetDHCP`, `OnState`, `OnAlarm`,
`dcp.Policy.Authorize` and `Audit`) at most `CloseTimeout` (`device.Config`
and `controller.Config`, 5 s by default; the DCP responder does not wait).
A callback still running then is abandoned: `Close` returns, the callback
goes on running on its own goroutine until it returns, what it returns is
discarded, and the device makes no further call. `Stats().Callbacks`
(device, DCP responder) and `Controller.Callbacks()` count them.

- A callback that must finish before the process exits finishes within
  `CloseTimeout`, or the application waits for it itself.
- Calling `Close` from a callback was forbidden and is now allowed: it
  returns after at most `CloseTimeout` (and, for a device or a controller
  with a Logger, at most one second more for the log entries still
  queued, as in v0.28.2).
- A test that checks for leaked goroutines right after `Close` sees an
  abandoned callback until it returns; release what it waits for first.

### Callbacks of an aborted AR

Once an AR's abort is admitted, the device no longer waits for an
`AlarmAck` or `PrmEnd` of that AR (they are abandoned and counted), and
delivers no further `AlarmAck` for it. `PrmEnd` was already bounded by its
context; it now also ends with the AR.

### The device's RPC workers keep two for requests without application code

A device whose application configured a `Handler`, `Authorize`, `Events`,
`Store` or `Metrics` lets at most 6 of its 8 RPC workers serve Connect,
Control, Read, ReadImplicit and Write requests, which may run that code,
and one source (an IPv4 address or an IPv6 /64) at most one of them at a
time: PROFINET RPC authenticates nobody, so no single peer may take the
others' share. A request beyond them is refused at once, where it used to
wait for a worker: a Read or Write with PNIORW "resource busy" (0xC2), a Connect,
PrmBegin or PrmEnd with CMRPC "out of memory" (0x08). `Stats.Busy` counts
them. A Release is always served by the other two.

- A controller retries a refused Read or Write as it retries any busy
  answer; a refused Connect is retried as a Connect the device could not
  take. An application that sees `Stats.Busy` grow has callbacks that
  take long: make them return promptly, or move their work to its own
  goroutine.
- A controller whose requests to the device overlap (several RPC
  activities from one address, a controller and an engineering tool on one
  host) sees the second refused while the first runs application code;
  it retries as for any busy answer.
- A device without any of these callbacks takes no reservation and
  behaves as before.

### `Authorize`, `ReadRecord` and `WriteRecord` end with their request

The RPC worker waits for them until the request's context ends (30 s, a
Connect's CM activity timeout, or the controller's CL-RPC cancel), not
until they return. Then a decision is refused with `ErrLateDecision`, a
`ReadRecord` answered "read error" and a `WriteRecord` "write error"; the
callback is abandoned and counted in `Stats().Callbacks`, and keeps its
request's reservation until it returns.

- A callback that honours its context needs no change.
- A `WriteRecord` that ignores its context and returns late may store data
  the controller was told was not written: honour the context, or make
  the write idempotent.

### `rpc.Server`: a bounded wait for a worker, and cancel

For applications that run their own `rpc.Server`:
`ServerOptions.HandlerTimeout` now bounds a call from when its request is
complete, its wait for a worker included. A request still waiting at the
deadline is rejected with `StatusServerTooBusy` (counted in
`ServerStats.Busy`); the handler of one that got a worker has what is left
of the timeout. A client's CL-RPC cancel ends the call's context; a call
cancelled before it got a worker is answered with a FAULT
(`StatusFaultCancel`) and its handler never runs.
