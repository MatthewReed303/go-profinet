# Releases

go-profinet follows semantic versioning from v1.0.0; before that, minor
versions may change the API. Releases are tagged by the Release workflow
(`.github/workflows/release.yml`).

The notes of a version are the body of its GitHub release: the Release
workflow (the shared `go-package-release.yml`) takes everything after the
heading `## vX.Y.Z` up to the next line that is exactly `---`. So: one
section per version, newest first, the heading exactly `## vX.Y.Z`, each
section ending with a `---` line and no `---` line inside a section.

## Release checklist

1. `make check` and `make test-e2e` pass; the Interop workflow is green; a
   Soak run of the release commit (25 runs) is entirely green.
2. `INTEROP_REF` (Makefile, `.github/workflows/interop.yml` and
   `.github/workflows/kernel-mrp.yml`) names the profinet-interop release
   the matrix in INTEROPERABILITY.md and docs/FEATURE-STATUS.md came from;
   the Kernel MRP workflow is green.
3. This file lists the changes under the new version, in a `## vX.Y.Z`
   section ending with `---` (`make release-notes-check`); API changes are
   called out.
4. Run the Release workflow with the version bump.
5. Update profinetctl: `go get github.com/otfabric/go-profinet@<tag>`.

---

## Unreleased

**Previous release:** v0.34.2

## Summary

For applications such as PLC runtimes: `SetRun` tells a device that the
controller's application stopped, `ARInfo.OutputStatus` tells a device's
application so, and `OnInput` and `OnOutput` report cyclic data as it
arrives. New API only; a goroutine leak in `AddDevice` is fixed.

## Changes

### Added

- **`controller.Device.SetRun(run)`**: the application's RUN (the default)
  or STOP. In STOP the output frames go on with ProviderState STOP and every
  output's IOPS bad, so the device no longer uses them as valid (it applies
  its substitute values, where it has them) and the AR stays. The data and
  IOPS of `SetOutput`, set before or during STOP, are sent on RUN. It holds
  for the ARs made while it is set, and together with `SetPrimary` of an
  IOCARSR. Sources and what was not read are in LIMITATIONS.md. Contributed
  by @MatthewReed303 (#167).
- **`device.ARInfo.OutputStatus`**: the DataStatus (`rt.DataStatus`) of the
  newest qualifying output frame of the controller, zero before the first
  and for an IOSAR. Its ProviderState (`Running`) is the controller's RUN or
  STOP, its StationProblemIndicator (`StationProblem`) a problem the
  controller reports: an application learns of a controller in STOP even
  without output submodules. Contributed by @MatthewReed303 (#166).
- **`controller.DeviceConfig.OnInput` and `device.Config.OnOutput`**: called
  when a cyclic frame brought other data, another IOPS, another IOCS
  (`OnInput` only) or another DataStatus, for the first frame of each AR, and when an AR ended (its IOPS
  are then bad), with `Input`, `ConsumerStatus` or `Output` returning the new
  values. They run on a goroutine of their own, one call at a time over all
  ARs and reconnects, which no protocol goroutine waits for; changes during
  a call are merged into one more call. `controller.DeviceStats.OnInput` and
  `device.Stats.OnOutput` count them. An application takes cyclic data as it
  arrives instead of polling. Contributed by @MatthewReed303 (#165).

### Fixed

- `controller.Controller.AddDevice` left a delivery goroutine behind when it
  refused a device with `OnState` or `OnAlarm` (a station name added twice, a
  closed controller).
- An input frame that was being handled while the controller's AR ended could
  make the inputs' IOPS good again after it: `Device.Input` then reported old
  data as good until the next AR.

---

## v0.34.2

**Date:** 2026-12-14
**Previous release:** v0.34.1

## Summary

No library change: the API and the behaviour are those of v0.34.1. This
release records interop evidence against profinet-interop v0.20.4, with
pnio-rs v0.2.1.

## Changes

### Tests

- **profinet-interop v0.20.4** (`INTEROP_REF`, the Interop and Kernel MRP
  workflows; was v0.20.2): pnio-rs v0.2.0 → v0.2.1 and the matrix
  regenerated from go-profinet v0.34.1: 402 checks, 383 pass, 0 fail,
  5 n/a, 14 peer deviations (umrp's timing-dependent MRA deviation was
  seen again; v0.20.2's run did not see it).
- **`TestPnioRsController`** checks pnio-rs's rejection of an RT_CLASS_1
  Connect as exactly `DB 81 02 09` (IOCRBlockReq, FrameID counted from
  the block header, as pnio-rs v0.2.1's changelog states), where any
  Connect error passed.

- **`TestLoggerBlockedAtExpiryOtherARRuns` and `TestSRWithABlockedLogger`
  failed about once in a hundred runs** (macOS CI on this release's pull
  request; locally on a loaded host): the AR that has to keep running had
  a 24 ms data hold time, and a 31–61 ms scheduling pause of the test's
  own sender expired it. That AR now has a 1 s data hold time; the AR
  that has to expire keeps 24 ms, and the check of the running AR (10
  frames received and one sent within 300 ms) is unchanged. 400 runs of
  both pass.

### Documentation

- INTEROPERABILITY.md and docs/FEATURE-STATUS.md: the new pin, counts and
  pnio-rs's rejection status; profinetctl v0.24.8 on go-profinet v0.34.1.

### Breaking

None.

---

## v0.34.1

**Date:** 2026-12-13
**Previous release:** v0.34.0

## Summary

No library change: the API and the behaviour are those of v0.34.0. This
release fixes CI: under the race detector the `device` package's tests
took 115–120 s of the shared workflow's fixed 120 s (91–100 s before
v0.34.0's new tests), so the Race jobs failed at random.

## Changes

### Tests

- **`device` tests that mostly wait on timers run in parallel**
  (`t.Parallel()`, 39 tests and the independent subtests of seven): the
  package takes about 51 s under `-race` locally, where it took 129 s.
  Tests that count goroutines or allocations, and those with tight timing
  bounds (under three times their measured time, or depending on a single
  frame within 24–200 ms), stay sequential; Go runs them before the
  parallel ones, alone. No assertion and no timer setting changed.
- **`TestHandlerMayUseTheDevice`** waited once for the third StateChanged
  call, which is delivered after the AR reaches Data; it waits for it, up
  to 5 s.
- **`TestBlockedCallbackLeavesOtherARs`** (StateChanged case): its setup
  goroutine could fail the test after it had ended; the test waits for it
  before the device closes.

A guarded callback costs about 2 µs more than in v0.33.3 (the goroutine
ID read from `runtime.Stack` on each call, v0.34.0); a CPU profile of the
slowest test puts it near 1% of the time, so it is left as it is.

### Breaking

None.

---

## v0.34.0

**Date:** 2026-12-13
**Previous release:** v0.33.3

## Summary

go-profinet moves to otfabric/engineering policy 1.11 (checker v1.11.2,
otfabric/.github v3.10.0) and closes every open finding of its policy 1.8
review (PN-1 to PN-13) and the new rule OBS-R03 (security-event capacity).
The Go API is compatible (gorelease against v0.33.3: additions only); the
behaviour changes are listed under Breaking below and in
[docs/upgrading.md](docs/upgrading.md).

- **Close has one bound.** `device.Device.Close`, `controller.Device.Close`
  and `controller.Controller.Close` return within `CloseTimeout` plus one
  second, every wait taken from one end time; called from a callback they
  do not wait for that callback (PN-6).
- **DCP Sets have a deadline.** A Set's decision and effects end at
  `dcp.Policy.SetTimeout` (default 2 s) and are answered "SET not
  possible" (PN-4).
- **No application function under a cyclic lock.** `rt.Provider.Update`,
  `rt.Consumer.Read` and `OnUpdate` run outside the locks the cyclic path
  takes, and `OnUpdate` delivery allocates nothing per frame (PN-2, PN-10).
- **Security events have capacity of their own** (OBS-R03):
  `device.Config.Events`, the queued `controller.Allowlist.Refused` and
  `dcp.Policy.Audit` are delivered through a queue and goroutine of their
  own and counted in `CallbackStats.SecurityEvents`.
- **Every callback has its C1–C12 regression rows** (PN-13): the matrix in
  [docs/TESTING.md](docs/TESTING.md#callback-regression-evidence-policy-18)
  names a test or a reason for each cell; writing it found three paths
  without a bound, fixed here (Fixed, below).

Policy 1.8 review of go-profinet: this release **closes PN-1, PN-3, PN-4,
PN-6, PN-8, PN-9, PN-10 and PN-13** where earlier releases left tests or
parts open (PN-2, PN-5, PN-7, PN-11 and PN-12 were closed before). The
policy checker reports go-profinet compliant with policy 1.11 (no MUST,
SHOULD or MAY failure).

## Changes

### Added

- **`profinet.CallbackStats.SecurityEvents`**: the security-relevant
  observations a component delivers through a queue of its own
  (`device.Config.Events`, `controller.Allowlist.Refused` on the
  controller's goroutines, `dcp.Policy.Audit`), counted apart from
  `Observations`.
- **`dcp.Policy.SetTimeout`** and **`dcp.DefaultSetTimeout`** (2 s): how
  long a Set's decision and effects may take. The value is go-profinet's
  choice, derived from its own client's timing (1 s per send, 3
  retransmissions); IEC 61158-6-10 was not consulted for it.
- **`dcp.AuditTimedOut`**, **`dcp.ResponderStats.TimedOut`**: Set blocks
  answered at the deadline.
- **`dcp.ResponderStats.AuditsSuppressed`**: audits of unsupported-service
  requests beyond their limit (1/s, burst 5, per source; the library's
  choice).
- **`dcp.SetContextStation`**: a Station whose `ForSet` takes the Set's
  context, with its deadline.
- **`dcp.Client.Callbacks()`**: the `SetAllowlist.Refused` calls running
  and abandoned.
- **`rpc.ServerStats.Callbacks`**: the handlers `Close` abandoned.
- **`rt.Provider.SetData`**, **`rt.Consumer.CopyData`**: copy the C_SDU in
  or out without a function call; **`rt.Consumer.Close`**: ends the
  `OnUpdate` delivery goroutine.
- A Logger with a method `Enabled(context.Context, slog.Level) bool` has
  the entries of every level it does not take skipped before they are
  built; `profinet.NewSlogLogger`'s Logger has it (PN-9).

### Changed

- **Close (PN-6).** Up to `CloseTimeout` it waits for application code,
  in the second after for the library's own work (AR teardowns, the RPC
  server, the DCP responder, the device's and controller's goroutines);
  the controller's Release RPC is capped at that end time. Close called
  from an observation, `OnState` or `OnAlarm` closes that queue on the
  calling goroutine: the calls queued behind it are dropped and counted.
  `awaitAlarm`, `prmEnd` and `watchIdle` are tracked, so Close joins them.
- **DCP Set deadline (PN-4).** At `SetTimeout` the running block and every
  later one are answered `BlockErrorSetNotPossible`, audited as
  `AuditTimedOut` and counted; the callback is abandoned and a decision or
  effect that ends later is not reported as carried out. The Set slot
  stays taken until the abandoned callback returns: other Sets are
  answered `BlockErrorResource` meanwhile, so two effects never overlap.
  A device's DCP callbacks (`Signal`, `NameChanged`, `IPChanged`,
  `ResetToFactory`, `ApplyIP`, `SetDHCP`) and `Policy.Authorize` are
  under it; `SetGuard.RejectSets` and `ForSet` are guarded.
- **Logging (PN-9).** The level filter works for every level, asked on the
  lane's goroutine at most once a second, never on a protocol goroutine.
  Unsupported-service DCP requests count against `SetLimit` and their
  audits are rate-limited.
- **`SetAllowlist.Refused`** runs on the client's executor and is waited
  for until it returns, the call's context ends or the Client closes; at
  most 16 such calls (abandoned ones included) run at once, a refusal
  beyond them is logged and not reported. The same bound applies to
  `controller.Allowlist.Refused` on the application's goroutines.
- **Store calls of a record write (PN-3).** `Store.Save` for an I&M or
  CIMSNMPAdjust write runs under the request's context plus
  `StoreTimeout` and ends with `Close`; it keeps the request's reservation
  until it returns.
- **Record ownership (PN-8).** A modeled record's owner check and store
  are one step, under the device lock.
- **rt (PN-2, PN-10).** `Provider.Update` runs its function on a private
  copy outside the provider's lock and publishes it under the lock;
  `Consumer.Read` gives its function a copy, outside the consumer's lock;
  `OnUpdate` is delivered by one goroutine per Consumer, woken without an
  allocation.
- **Security-event queues (OBS-R03).** Each queue holds 256 entries;
  ordering is kept within a queue; a full queue drops and counts in
  `SecurityEvents.Dropped`; a blocked ordinary consumer (Metrics,
  StateChanged) cannot delay them, nor they it. `Close` closes all queues
  at once within its one end time ([OBSERVABILITY.md](OBSERVABILITY.md#security-event-capacity)).
- Workflows on otfabric/.github v3.10.0, the policy checker v1.11.2;
  `.otfabric/policy.yaml` pins policy 1.11.

### Fixed

- **`rpc.Server.Close`** waited without a bound for a handler that ignored
  its context, and deadlocked when called from a handler. It now skips the
  handler it is called from, waits at most one second for the others and
  counts the abandoned ones.
- **`PrmEnd` and `AlarmAck`** calls abandoned with their AR were unbounded
  as ARs came and went. At most `MaxARs` PrmEnd and 2 × `MaxARs` AlarmAck
  calls run at once, abandoned ones included; with no slot free the AR is
  aborted as when PrmEnd fails, or the acknowledgement is logged instead
  of reported.
- **Abandoned `Refused` calls** of `controller.Allowlist` and
  `dcp.SetAllowlist` each left a goroutine with no limit (now 16, above).
- **`guard.Queue.Close`** counts the entries still queued as dropped when
  it stops waiting, not when the abandoned callback returns.
- `TestSharedOwnershipTimeout` (e2e) waited only for the new AR's outputs,
  which arrive before the timed-out AR leaves the device's list; it now
  waits for that too. `TestFillFailuresChangeNothing` (rt) uses a
  `FillTimeout` that holds under load.

### Breaking

None in the API (gorelease: compatible, minor). Behaviour:

- `Close` may return while a library teardown that overran its end time
  is still finishing; called from a callback it returns at once instead of
  after `CloseTimeout`, and the calling callback is not counted as
  abandoned. A controller's Close is bounded by `CloseTimeout` plus one
  second, no longer about `CloseTimeout` plus `RPCTimeout`.
- A DCP Set callback running past 2 s (`Signal`, `Authorize`, `ApplyIP`,
  a device Handler's DCP methods) now gets "SET not possible"; while an
  abandoned one runs, further Sets get "resource error".
- Unsupported-service DCP requests count against `SetLimit`.
- An I&M write whose request is cancelled fails at once with a write
  error, while its save keeps the reservation.
- `rt.Consumer` with `OnUpdate` keeps a goroutine until `Consumer.Close`;
  `Provider.Update`'s function runs outside the provider lock (the last
  writer of `Update`, `SetData` and `Fill` wins, and a panic leaves the
  C_SDU unchanged); `Consumer.Read`'s function gets a copy.
- `device.Config.Events` losses are counted in
  `Stats().Callbacks.SecurityEvents`, the controller's queued
  `Allowlist.Refused` losses in `Callbacks().SecurityEvents`, a DCP
  responder's `Policy.Audit` in `Callbacks.SecurityEvents` (its
  `Observations` is now zero). Events and Refused are no longer ordered
  with Metrics or `StateChanged`; join them by ARID, ARUUID or station.
- A device with `Events`, and a controller with `Refused`, run one more
  goroutine.
- At most 16 `Refused` calls of an allow-list run at once; at most
  `MaxARs` `PrmEnd` and 2 × `MaxARs` `AlarmAck` calls; beyond them the
  library acts without calling the application (above).

docs/upgrading.md says what an application changes.

### Tests

- The C1–C12 matrix of every callback and Logger in docs/TESTING.md
  (34 callbacks, 408 cells: 281 name a test, 127 are n/a with a reason;
  11 Loggers). About 60 cells are newly tested; each new test was shown to
  fail with the property it guards removed.
- device: `TestConcurrentAbortPathsOneTeardown` (PN-1),
  `TestCloseWithAHeldTeardown` (C11), `TestStoreSaveEndsWithItsRequest`,
  `TestStoreSaveBoundByTheRequestDeadline` (PN-3),
  `TestStoreRecordHandoverBetweenCheckAndStore` (PN-8, C7),
  `TestLoggerBlockedAtExpiryOtherARRuns`, `TestSRWithABlockedLogger`
  (PN-2), the DCP callback tests (`TestDCPCallbackDeadline`,
  `TestDCPCallbackCloseWhileBlocked`, `TestDCPEffectLateResult`, …),
  `TestSecurityEventsAdmittedWhileMetricsBlocks`,
  `TestBlockedEventsDoNotStopMetrics`, `TestSecurityEventFlood`
  (OBS-R03), `TestPrmEndAbandonedAcrossARs`,
  `TestAlarmAckAbandonedAcrossARs`.
- controller: `TestCloseBoundedWhenReleaseUnanswered`,
  `TestOnStateBlockedAcrossReconnects`, `TestRefusedAbandonedBounded`,
  `TestRefusedAdmittedWhileMetricsBlocks`,
  `TestBlockedRefusedDoesNotStopMetrics`.
- dcp: `TestSetDeadlineAnswersAndKeepsSlot`, `TestSetDeadlineLateAllow`,
  `TestUnsupportedAuditLimited`, `TestSetAllowlistRefusedBounded`,
  `TestSetAllowlistRefusedAbandonedBounded`.
- rt: `TestBlockingUpdateDoesNotStopTheScheduler`,
  `TestBlockingReadDoesNotStopTheCyclicPath`, `TestCyclicPathAllocs`, …
- rpc, alarm, lldp, mrp, l2, store, snmp: reentrancy, Close-from-callback
  and blocking-Logger tests (`TestServerCloseFromHandler`,
  `TestOnErrMayUseTheEndpoint`, `TestCloseFromOnChange`,
  `TestMatcherMayUseTheMux`, `TestBlockedOnRecoverHoldsItsLoadOnly`, …).
- internal/logx: `TestLevelEnablerFilters`,
  `TestLevelsRefreshWithoutDelivery`, `TestSlogLoggerLevelsFiltered`.

---

## v0.33.3

**Date:** 2026-12-13
**Previous release:** v0.33.2

## Summary

No library change: the API and the behaviour are those of v0.33.2. This
release fixes the nightly Extended workflow, which failed on 2026-12-09,
12-10 and 12-11.

## Changes

### Tests

- **`lldp` `TestAgentSendErrors`** failed under the repeated race stress
  run (4 in 500 locally): the agent's own first send overlapped the
  test's `SendNow` during the first `Local` call, which is refused by
  design ("a previous call still runs"). The test waits for the first
  send; no failure in 2000 runs.
- **Fuzz (extended)** runs in four shards (`make fuzz FUZZSHARD=i/n`, new):
  49 targets of five minutes exceeded the job's four hours, and two nights
  were cancelled.
- **Fuzz (extended)** runs on Go 1.27: on Go 1.26 (to 1.26.11) the end of
  `-fuzztime` can fail a target with "context deadline exceeded" and no
  failing input (`FuzzMRP` on 2026-12-10; go.dev/issue/75804, fixed in Go
  1.27.0). Go 1.26 stays covered by CI and the other Extended jobs.

### Breaking

None.

---

## v0.33.2

**Date:** 2026-12-13
**Previous release:** v0.33.1

## Summary

`l2/afpacket` completes the transport checksum of an IPv4 UDP or TCP
segment that the kernel hands over with it not yet computed
(`TP_STATUS_CSUMNOTREADY`: a frame sent with checksum offload by the same
host, or through a virtual link such as a veth pair, a container's
interface). The frame reads as a network interface would have sent it:
`netstack` on a Linux interface took none of those datagrams before (each
counted in `Stats.BadChecksum`), so RPC over the user-space stack failed
against a peer in another container on the same host.

## Changes

### Fixes

- **`l2/afpacket`**: `ReadFrame` fills the UDP or TCP checksum of an
  unfragmented IPv4 packet (behind up to two VLAN tags) whose auxiliary
  data has `TP_STATUS_CSUMNOTREADY`; a computed zero is sent as all ones in
  UDP (RFC 768). Other frames are returned as before. Found and fixed by
  MatthewReed303 (PR 157), on a netstack RPC endpoint in one container
  against controllers (go-profinet's and p-net) in another.

### Tests

- **`TestChecksumOffloadOnVeth`** (`make l2-test`, a second veth pair
  pnC/pnD): the kernel's UDP stack sends through a veth with the checksum
  left to offload; the test asserts that the kernel flags the frame
  `TP_STATUS_CSUMNOTREADY` with a checksum that does not check, and that
  `ReadFrame` returns it completed. It fails without the fix.
- **`FuzzCompleteChecksum`**: any frame keeps its length, at most one
  checksum field changes, and a second completion changes nothing.
- LIMITATIONS.md lists what is not completed (IPv6, fragments, three or
  more VLAN tags).

### Breaking

None.

---

## v0.33.1

**Date:** 2026-12-09
**Previous release:** v0.33.0

## Summary

No change to the library: the API and behaviour are v0.33.0's. The
interop evidence moves to profinet-interop v0.20.1, whose matrix is
generated from go-profinet v0.33.0 with pnio-rs v0.2.0, and one e2e test
no longer races the controller's activity timeout.

## Changes

### Tests

- **`INTEROP_REF`** v0.20.0 → v0.20.1 (Makefile, Interop and Kernel MRP
  workflows). docs/FEATURE-STATUS.md and INTEROPERABILITY.md quote its
  matrix: 402 checks, 383 pass, 0 fail, 5 n/a, 14 peer deviations (49
  test runs of v0.33.0, Interop run 48169238210 and Kernel MRP run
  48169245332). pnio-rs v0.2.0 now has DCP Get, Set NameOfStation,
  Signal, ResetToFactory, LLDP and PDEV records in the matrix.
- **`TestHelloLinkFlap`** (e2e) waits for the controller's first
  qualifying input frame before it drops the link. Since v0.32.0 the
  controller's data hold time runs only from that frame, so a link lost
  before it was seen at the 10 s activity timeout, the whole of the
  test's wait.

### Breaking

None.

---

## v0.33.0

**Date:** 2026-12-08
**Previous release:** v0.32.0

## Summary

The device serves RecordOutputDataObjectElement (index 0x8029): a
submodule's output data as the device holds it, with the controller's
IOPS, the device's IOCS, SubstituteActiveFlag and a SubstituteValue
block. `pnio.RecordOutputData` encodes and decodes the block. profinet-rs,
which reads 0x8029 before it takes over outputs and to verify its safe
shutdown, now verifies it against go-profinet's device; p-net's own
answer decodes with the new decoder. The interop suite gains profinet-rs
as IO-Controller and DCP tool, and its captures no longer lose their
last frames.

## Changes

### Added

- **Device: RecordOutputDataObjectElement (0x8029)**. The data and IOPS
  are the last ones received from the AR that owns the submodule (zero
  and BAD before its first frame, BAD once it is gone); the IOCS is GOOD
  while an AR owns the submodule. SubstituteActiveFlag is 1 unless both
  are GOOD, as TI's PROFINET device API defines it (p-net always reports
  0). go-profinet applies no substitute value itself, so the
  SubstituteValue block states mode zero with zero data (LIMITATIONS.md).
  A read of a submodule without output data is answered with "invalid
  slot/subslot"; a write, with "invalid index". The layout is p-net's
  `pf_put_output_data`, which Wireshark decodes field by field.
- **`pnio.RecordOutputData`, `pnio.SubstituteValue`,
  `pnio.SubstitutionMode`** (`SubstituteZero`, `SubstituteLastValue`,
  `SubstituteReplacement`) and `pnio.DecodeRecordOutputData`, with golden
  vectors (one of them p-net's answer) and the fuzz target
  `FuzzRecordOutputData`.

### Tests

- **profinet-rs** (profinet-interop v0.18.0): `TestProfinetRsController`,
  `TestProfinetRsRejectDCPSet` and `TestProfinetRsDCP`. The safe shutdown
  is checked in order at the device (A5, then the safe image, then the
  AR's release), verified by profinet-rs through 0x8029 (exit 0) and
  decoded by tshark. The parameterisation write is checked from the
  capture (Connect < Write < PrmEnd, same ARUUID). Its DCP Signal
  (SignalValue 0x001E) is a recorded deviation, likely a profinet-rs
  encoding defect; go-profinet is not widened for it.
- **`TestPnetController`** reads 0x8029 from p-net and decodes it.
- **Captures** run tcpdump with `--immediate-mode`: libpcap read the
  kernel's TPACKET_V3 ring a block at a time, and the frames of the last
  block, the end of each exchange, were lost when a capture stopped.
- **`INTEROP_PIN=1`** (CI): `scripts/interop-checkout.sh` checks
  profinet-interop out at `INTEROP_REF` and verifies HEAD on every
  attempt, so a directory left by a failed attempt is not built from
  another commit; the Kernel MRP workflow uses it too.
- **First-output campaign** (issue #148 follow-up,
  docs/research/FIRST-OUTPUT-DELAY.md). `TestFirstOutputPnet` and
  `TestFirstOutputPnioRs` hold the controller's output frames back 1 s,
  3 s (with record reads meanwhile) and 12 s after the ApplicationReady.
  The data hold time is 256 ms and the CM activity timeout 10 s. p-net
  and pnio-rs keep the AR up to 3 s. At 12 s, p-net aborts at the
  activity timeout (ERR-RTA "AR cmi timeout", 10.0 s), as go-profinet's
  device does; pnio-rs keeps the AR. Only otfnode can delay the outputs,
  through the internal hook `hook.ControllerFirstOutputDelay`; the API is
  unchanged.
- **profinet-interop v0.20.0** (`INTEROP_REF`): the images build pnio-rs
  v0.2.0. `TestPnioRsDCP` checks its DCP Get, Set NameOfStation and back,
  Signal and ResetToFactory (v0.1.0 answered Identify only);
  `TestPnioRsLLDP` finds it as an LLDP neighbour by its MAC with the PNIO
  PortStatus and ChassisMAC TLVs; `TestPnioRsController` reads and decodes
  its PDPortDataReal (0x802A) and PDRealData (0xF841). All pass in Interop
  run 48153619985, as do the first-output checks against v0.2.0.

### Breaking

None. The API gains types; a read of 0x8029 that was refused with
"invalid index" is answered.

---

## v0.32.0

**Date:** 2026-12-08
**Previous release:** v0.31.0

## Summary

Cyclic data now starts as the PROFINET state machines describe it (issue
#148). A consumer's data hold time starts with its first qualifying frame,
not when the AR is established. A frame qualifies when its DataStatus is
valid or backup; a primary frame without DataValid neither starts nor
reloads the data hold time. The device waits in a new AR state, WaitData,
after the ApplicationReady until the controller's first qualifying output
frame arrives. Its CM activity timer bounds that wait; a Read, Write or
Control request holds the timer, and the response restarts it. The device
answers the trigger read (index 0xFBFF). The controller waits for the
device's first qualifying input frame at most `ActivityTimeout` after the
ApplicationReady.

Issue #148 reports first ARs aborted by CODESYS Control Win V3 x64 3.5.22,
whose outputs start after one data hold time. That cause is addressed, but
CODESYS was not tested: the behaviour was checked against hand-made late
peers on the in-memory network and against the interop matrix. The Go API
is compatible (additions only); behaviour changes (Breaking, below;
[docs/upgrading.md](docs/upgrading.md)).

## Changes

### Added

- **`device.ARStateWaitData`**: an IOCAR goes ApplicationReadyPending →
  WaitData → Data, or straight to Data when the controller's first
  qualifying output frame came before the ApplicationReady confirmation
  (always after a re-parameterization). Its value follows `ARStateClosed`,
  so the values of the other states are unchanged.
- **`rt.Consumer.WaitFirstFrame`**: restarts the startup grace in place of
  `Consumer.Arm`, so the data hold time starts with the first qualifying
  frame.
- **`rt.ConsumerStats.Invalid`**: counts primary frames without DataValid.
- **`pnio.IndexCMTrigger`** (0xFBFF), the trigger read.

### Breaking

- **rt**: a primary frame without DataValid fails the consumer's frame
  guard. It is counted in `ConsumerStats.Invalid`, not in `Received`, and
  it neither starts nor reloads the data hold time. Its C_SDU, DataStatus
  and cycle counter are not taken, and `OnUpdate` does not see it. A
  backup frame qualifies with or without DataValid. Before, every frame
  with an advancing cycle counter reloaded the data hold time.
- **device**: the AR reaches Data at the controller's first qualifying
  output frame after the ApplicationReady. Until then it is in WaitData.
  `SendAlarm` and the diagnosis alarms work in WaitData (p-net enables its
  alarm transmitter at the ApplicationReady confirmation); PrmBegin, the
  plug handover and the system-redundancy acknowledges wait for Data.
- **device**: the output data hold time starts with the first qualifying
  output frame. An AR without one now ends with `pnio.AbortCMITimeout` when
  its CM activity timeout expires, instead of `pnio.AbortConsumerDHT` one
  data hold time after Data.
- **device**: the CM activity timer runs through WaitData and stops at
  Data. A Read (also a ReadImplicit that targets the AR), Write or Control
  request of the AR stops it, and its response restarts it with the full
  timeout, so a slow record handler does not expire it. Before, it was a
  fixed deadline from the Connect.
- **device**: a read of index 0xFBFF returns no data and no error, as the
  trigger read. Before, it went to `Handler.ReadRecord`.
- **controller**: the input data hold time starts with the device's first
  qualifying input frame. Without one, the AR fails `ActivityTimeout` after
  the ApplicationReady with `profinet.ErrTimeout` ("no valid input frame
  within the activity timeout"), instead of one data hold time after it. A
  device that sends only primary frames without DataValid now fails the
  same way, or with "input data hold time expired" once in Running.

### Tests

- rt: `TestConsumerFrameGuard` covers an invalid first frame followed by
  silence, valid frames followed by a stream of invalid primary frames, and
  backup frames with and without DataValid. `TestConsumerWaitFirstFrame`
  covers `Consumer.WaitFirstFrame`.
- device:
  - WaitData until the first output frame and the data hold time from it
    (`TestWaitData`), and the CM activity timeout in WaitData.
  - Invalid primary frames followed by silence keep WaitData
    (`TestWaitDataInvalidFirstFrame`); in Data, a stream of them ends the
    AR (`TestInvalidFramesAfterData`).
  - Backup frames without DataValid reach Data and hold it
    (`TestWaitDataBackup`).
  - Record reads and writes restart the timer. A read and a write that
    take longer than the timeout do not expire it (`TestCMISlowRecord`),
    and neither do trigger reads (`TestCMITriggerRead`).
  - Alarms in WaitData, and a declared profile record at 0xB100 in
    `TestRecords`.
- controller: the input data hold time from the first frame, the bound
  without one, and invalid input frames before and after Running
  (`TestInvalidInputFrames`).
- device: `TestConnectResources` no longer opens all 65534 alarm
  endpoints, one goroutine each, to exhaust the alarm references. Under
  `-race` it took about 2.4 GB, and the Extended workflow's stress job
  (`go test -race -count=10 ./...`) lost its runner from 2026-12-05 on. A
  test-only hook in the device now gives the AR a 0 reference;
  `alarm.TestAllocRefExhausted` covers the exhaustion itself.
- mrp: `TestNotificationFailuresCounted` could miss its only change,
  which happened before the test installed its callback (since v0.30.0).
  The second port's link-up is now the change it counts.
- e2e: `TestRecovery` and `TestSharedOwnershipTimeout` wait for cyclic
  data before they cut a link. Before the first frame, only the activity
  timeouts end an AR.

### Notes

- Sources: the draft PN-AL-Protocol V2.4MU5 (March 2024, marked IEC CD
  61158-6-10), read in a publicly readable copy. The tables used are CPM
  Table 240 (FRUN: no data hold time before the first frame), Table 247
  (the frame guard), CMDEV Table 1160 (WDATA) and CMSM Table 1188
  (requests stop the CM activity timer, responses start it). The current
  published edition of IEC 61158-6-10 was not checked. LIMITATIONS.md
  (Timing) gives the details.
- rt-labs p-net differs on two points, at the revision profinet-interop
  builds (ea5e554) and on its `public` branch (67301c5).
  - `src/common/pf_cpm_driver_sw.c` computes the draft's reload condition
    (valid or backup) but drops every frame without DataValid first, so a
    backup frame without DataValid does not reload the data hold time
    there. go-profinet follows the draft.
  - `src/device/pf_cmsm.c` restarts the CM activity timer when a read or
    write arrives, not at its response.
- Records in a profile's range 0xB000–0xBFFF (IO-Link port parameters at
  0xB100, the other half of issue #148) have been accepted since v0.22.0
  (#109); the reporter's fork predates it.
- The issue proposed an opt-in `HoldFromFirstFrame` (reporter's fork,
  Fab21-Hochschule-Dusseldorf/go-profinet 69975c3). It is not adopted: the
  state machines start the data hold time with the first frame as normal
  behaviour, so it is the default here. That default comes with the
  WaitData state and the CM activity timer handover, which an option alone
  would have missed.

---

## v0.31.0

**Date:** 2026-12-05
**Previous release:** v0.30.0

## Summary

`rt.Provider` and `lldp.Agent` no longer run an application's function
on their own goroutines (CONC-R01, CONC-R02). `Provider.Tick` hands
`Fill` and `Send` to goroutines of the provider and never waits for
them: a `Fill` that does not return leaves the C_SDU as it was, the
frames go on, and overruns and failures are counted. `lldp.Agent` waits
for `Local` at most `LocalTimeout` and announces the last information it
got. Panics and `runtime.Goexit` are contained and counted. The device
and the controller, whose `Fill`, `Send` and `Local` are the library's
own, behave as before. A controller call that the allow-list refuses
waits for `Allowlist.Refused` only as long as its context lets it. The Go API is compatible (additions only);
behaviours change (Breaking, below; [docs/upgrading.md](docs/upgrading.md)).

## Changes

### Added

- **`rt.Provider.Close`**, **`rt.ProviderConfig.FillTimeout`**,
  **`rt.DefaultFillTimeout`** (100 ms), and in **`rt.ProviderStats`**
  `SendOverrun`, `SendFailed`, `FillOverrun`, `FillFailed` and `Running`.
- **`lldp.AgentOptions.LocalTimeout`**, **`lldp.DefaultLocalTimeout`**
  (1 s), **`lldp.Agent.LocalFailed`** and **`lldp.Agent.LocalCalls`**.

### Fixed

- **rt**: `Provider.Tick` called `Fill` and `Send` on the caller's
  goroutine (the cyclic scheduler): one that blocked stopped the frames,
  one that panicked or called `runtime.Goexit` reached the scheduler. They
  now run on goroutines of the provider, one call of each at a time; a
  `Tick` meanwhile sends the C_SDU as it is (`FillOverrun`) or skips the
  frame (`SendOverrun`); failures are counted (`FillFailed`,
  `SendFailed`), and a `Fill` that returns after `FillTimeout` or after
  `Close` changes nothing.
- **lldp**: `Local` ran on the agent's transmit goroutine and on the
  caller of `SendNow` without a bound: one that blocked stopped the
  announcements and `Close`, one that panicked ended the process. The
  agent now waits for it at most `LocalTimeout`, announces the last
  information it got, does not call it again while an abandoned call
  runs, and counts each case (`LocalFailed`, `LocalCalls`).
- **controller**: a refusal of the application's own call (a
  `RecordClient`'s, a `Device`'s `ReadRecord`, `WriteRecord` or
  `Reparameterize`) waited for `Allowlist.Refused` without bound, past the
  call's context: a `Refused` that waited for something the call held (a
  nested call's refusal under a lock of the application, for one) never
  let the call return. The call now waits only as long as its context
  lets it, then returns its refusal; `Refused` goes on on its own.

### Breaking

None in the API (gorelease: compatible, minor; suggested v0.31.0).
Behaviour ([docs/upgrading.md](docs/upgrading.md)):

- `rt.Provider` with an application's `Fill` or `Send`: they run on
  goroutines of the provider, which `Close` ends; what `Fill` writes goes
  out with the next `Tick`; `Tick` returns before `Send` and counts what it
  could not hand over; `Stats().Sent` grows once `Send` returned.
- `lldp.Agent`: `Local` is bounded by `LocalTimeout`; before a call
  returned in time `SendNow` fails and nothing is sent; `Close` does not
  wait for `Local`, and `SendNow` after `Close` fails.
- `controller`: the application's own call returns its refusal once its
  context ends, also while `Allowlist.Refused` still runs.

Consumers (go.mod of every otfabric repository): profinetctl
(`cmd/lldp.go`) and profinet-interop (`own/go-profinet/main.go`) create
receive-only `lldp.Agent`s (`Interval: -1`, no `Local`), which are
unchanged; neither imports `rt`. Both require v0.29.1 and move to v0.31.0
in their own PRs.

### Tests

- `rt`: `TestTickDoesNotWaitForTheApplication` (`Fill`, `Send`),
  `TestApplicationFailureDoesNotReachTick` (panic, `Goexit`; `Fill`,
  `Send`), `TestFillOverrunKeepsTheLastGood`,
  `TestFillFailuresChangeNothing`, `TestSendOverrunAndFailures`,
  `TestProviderCloseAbandons`, `TestProviderReentrancy`,
  `TestProviderInline`; `TestProviderTickAllocs` covers both the
  application's and the library's functions.
- `lldp`: `TestBlockedLocalDoesNotStopTheAgent`,
  `TestLocalFailureDoesNotReachSendNow` (panic, `Goexit`),
  `TestLocalTimeoutAnnouncesTheLastGood`, `TestLocalWithoutLastGood`,
  `TestCloseAbandonsLocal`, `TestCloseDuringLocalStart`.
- `e2e`: `TestHelloLinkFlap` waits for the device's AR in Data before
  each link flap; before, a link that went down between the controller's
  answer to ApplicationReady and the device's receipt of it left the
  device's AR waiting, and a device with an AR sends no Hello.
- `controller`: `TestRefusedBoundedByTheCallersContext`,
  `TestRefusedReentrantThroughTheApplicationsLock`; `internal/guard`:
  `TestCallUntil`.
- docs/TESTING.md lists rows C1 to C12 for both types.

`TestTickDoesNotWaitForTheApplication`,
`TestApplicationFailureDoesNotReachTick`,
`TestBlockedLocalDoesNotStopTheAgent`,
`TestLocalFailureDoesNotReachSendNow`,
`TestRefusedBoundedByTheCallersContext` and
`TestRefusedReentrantThroughTheApplicationsLock` do not pass on v0.30.0.

---

## v0.30.0

**Date:** 2026-12-05
**Previous release:** v0.29.1

## Summary

Application callbacks off the protocol goroutines, for policy 1.10
(CONC-R01, CONC-R02). Observations (`Metrics`, `Events`,
`Handler.StateChanged`, `dcp.Policy.Audit`, the Loggers) and notifications
(controller `OnState` and `OnAlarm`, `lldp` and `mrp` `OnChange`,
`rt.Consumer.OnUpdate`, `alarm` `OnData` and `OnErr`) are delivered on
goroutines of their own through bounded queues, dropped and counted when
full, recovered and counted when they panic. A DCP Set runs on the
responder's Set goroutine, the responder answers Identify, Get and Hello
from a snapshot of the station's identity, the device saves its state outside its locks
with a bound, a modeled record write that returns after its AR ended is
not stored, and an `l2.Matcher` runs in its subscription's `Recv`. The Go
API is compatible (additions only); behaviours change (Breaking, below;
[docs/upgrading.md](docs/upgrading.md)).

Policy 1.8 review of go-profinet: this release **closes PN-4, PN-5, PN-7,
PN-8, PN-11 and PN-12**, and what stayed open of **PN-9** (components used
on their own). For **PN-10** it moves `l2.Matcher`, `lldp` and `mrp`
`OnChange`, the `alarm` callbacks and `rt.Consumer.OnUpdate` off the
shared goroutines, and runs `rt.Provider` `Fill` and `Send` without the
provider's lock.

## Changes

### Added

- **`profinet.ObservationStats`** (`Delivered`, `Dropped`, `Failed`,
  `Abandoned`) and **`CallbackStats.Observations`** and **`.Log`**: the
  observations and log entries a device, a controller and a DCP responder
  deliver.
- **`device.Config.StoreTimeout`** (default 5 s), **`device.StoreStats`**
  and **`device.Stats.Store`**: the bound of each call of `Config.Store`,
  and its saves (saved, failed, refused as busy, reconciled, uncertain).
- **`controller.DeviceStats.Notifications`**: the `OnState` and `OnAlarm`
  calls of a device.
- **`l2.Selector`**, **`l2.FrameIDRange`**, **`l2.Mux.SubscribeSelector`**:
  a subscription selected by EtherType and FrameID range on the
  demultiplexer; **`l2.Subscription.MatcherFailed`**.
- **`dcp.Responder.SetIdentity`** and **`dcp.ResponderStats.IdentityFailed`**:
  the identity the responder answers with, and the calls of
  `Station.Identity` after a Set that failed.
- **`lldp.Agent.Notifications`**, **`mrp.Entity.Notifications`**,
  **`alarm.EndpointStats.Failed`** and **`.Abandoned`**,
  **`rt.ConsumerStats.Overrun`** and **`.Failed`**.

### Fixed

- **device, dcp**: the application code of a DCP Set (`Policy.Authorize`
  and `Audit`, the station's `Signal`, `NameChanged`, `IPChanged`,
  `ResetToFactory`, `ApplyIP`, `SetDHCP` and the store) ran on the
  responder's only goroutine, so Identify and Get went unanswered for
  everyone while it ran. A Set now runs on the responder's Set goroutine;
  another requester's Set that arrives meanwhile is refused at once with
  "resource error", and `Audit` is delivered on the responder's
  observation goroutine.
- **dcp**: the station's `Identity` was called on the responder's only
  goroutine for each Identify and Get it answered: one that did not
  return left every requester unanswered. The responder now answers
  Identify, Get and Hello from a snapshot of the identity, taken by
  `NewResponder`, again on the Set goroutine after each Set, and by
  `SetIdentity`; the device answers with its own identity function.
- **device**: `Config.Store` was called under the device's store lock with
  no deadline, from the DCP goroutine and the RPC workers. The device now
  saves one change at a time outside its locks, bounded by `StoreTimeout`;
  a change that comes meanwhile is refused ("resource error", "resource
  busy"). A failed save leaves the store uncertain: the device reads it
  back once no call of the store runs, restores the state it runs with,
  and only then accepts a change; it applies only what was saved.
- **device**: `Metrics` (`OnAlarm`, `OnRecord`, `OnConnect`,
  `OnStateChange`, `OnAbort`), `Config.Events` and `Handler.StateChanged`
  ran on the goroutine that observed the event, an RPC worker holding its
  request's reservation and the alarm sender (with its priority's lock
  held, before the alarm was sent) among them: an observer that blocked
  withheld the answer or the alarm. They now run on the device's
  observation goroutine.
- **device**: a modeled `WriteRecord` whose Handler returned after its
  AR's abort was admitted was stored, and read by the next AR. The device
  now checks, in one step with the store, that the request and the AR
  still hold and own the submodule; otherwise the write is answered
  "state conflict" and changes nothing.
- **controller**: `OnAlarm` and `Metrics.OnAlarm` ran before the
  controller acknowledged the alarm, and `OnState`, `Metrics` and the
  lifecycle's `Allowlist.Refused` reports ran on the device's lifecycle
  goroutine: a callback that blocked withheld the AlarmAck or stopped the
  reconnect. The alarm is now acknowledged first; the callbacks run on the
  device's notification goroutine and the controller's observation
  goroutine.
- **rpc, dcp, lldp, mrp, snmp, l2/bridge**: used on their own, they called
  their Logger on their read loop. They now deliver it on a goroutine of
  their own through a bounded queue, as a device and a controller do.
- **internal log queue**: a Logger that panicked ended the process, and
  one that called `runtime.Goexit` stopped the delivery; `Close` did not
  count a Logger call it stopped waiting for. Both are now counted and the
  next entry is delivered.
- **l2**: a `Matcher` ran on the demultiplexer, so one that blocked held
  every subscription of the port, and one that panicked ended the process.
  It now runs in its subscription's `Recv`; the library's own subscribers
  use selectors.
- **alarm**: `OnErr` ran on the manager's receiving goroutine, which
  routes the PDUs of every endpoint; `OnData` and `OnErr` panics were not
  recovered. `OnErr` now runs on the endpoint's goroutine; panics are
  counted and the endpoint goes on.
- **rt**: `Consumer.OnUpdate` ran on the dispatcher, which serves every
  consumer, and a panic ended the process. It now runs on a goroutine of
  the consumer with the newest update. `Provider.Tick` ran `Fill` and
  `Send` under the provider's lock, so `Update` and `Stats` waited for
  them; they now run without it.
- **lldp, mrp**: `OnChange` ran on the agent's receiver and in the ring
  state machine; one that blocked stopped them, one that panicked ended
  the process. It now runs on a notification goroutine; changes made while
  it runs are coalesced.

### Breaking

None in the API (gorelease: compatible, minor; suggested v0.30.0).
Behaviour ([docs/upgrading.md](docs/upgrading.md)):

- Observations and the controller's `OnState` and `OnAlarm` run after the
  event they report, on goroutines of their own, and are dropped (and
  counted) when their queue is full. `OnAlarm` runs after the AlarmAck.
- `dcp`: an application's `Station.Identity` is called by `NewResponder`
  and after each Set only; a station whose identity changes otherwise
  calls `Responder.SetIdentity`.
- A DCP Set that arrives while another requester's Set runs is refused
  with "resource error"; a change of the stored state that comes while
  another is saved is refused as busy.
- A modeled record write that ends after its AR is answered "state
  conflict".
- `l2`: a `Matcher` runs in `Recv`, and `Mux.Stats().Unclaimed` no longer
  counts the frames a Matcher subscription skips.
- `rt.Consumer.OnUpdate` gets the newest update (older ones are counted as
  overrun); an `rt.Provider.Update` made while `Fill` runs is replaced by
  what `Fill` writes.
- `lldp` and `mrp` coalesce `OnChange` calls; `alarm` delivers `OnErr` on
  the endpoint's goroutine.

Consumers (go.mod of every otfabric repository): profinetctl and
profinet-interop (`own/go-profinet`) require v0.28.1; they move in their
own PRs.

### Tests

- `device`: `TestSetCallbackDoesNotStallIdentify` (`Signal`, `Audit`,
  `Authorize`), `TestSaveDoesNotStallIdentify`,
  `TestRecordMetricsDoNotWithholdTheResponse`,
  `TestAlarmMetricsDoNotWithholdTheAlarm`, `TestLateModeledWriteNotStored`
  (and neither another controller's AR nor a later AR reads it);
  the staged store: `TestStoreBusyRefusesAnotherChange`,
  `TestStoreTimeoutFencesUntilReconciled`, `TestStoreErrorNotCommitted`,
  `TestStoreNoReconcileWhileASaveRuns`,
  `TestStoreReconcileFailureKeepsTheFence`, `TestStorePanicIsAFailure`,
  `TestStoreUnchangedStateApplies`, `TestStoreCallAfterClose`.
- `controller`: `TestOnAlarmDoesNotWithholdTheAck`,
  `TestMetricsDoNotWithholdTheAck`, `TestOnStateDoesNotHoldTheLifecycle`,
  `TestMetricsDoNotHoldTheLifecycle` (each for the device concerned and
  another device of the controller), `TestRefusedOnTheControllersGoroutine`,
  `TestNotifyKeepsTheNewest`.
- `rpc`: `TestServerLoggerDoesNotStopTheReadLoop`; `dcp`:
  `TestResponderLoggerDoesNotStopIdentify`, `TestSetRetransmissionIgnored`,
  `TestSetsInSequence`, `TestBlockedIdentityDoesNotStallIdentify`,
  `TestIdentitySnapshotFollowsSet`, `TestSetIdentity`,
  `TestIdentityFailureKeepsSnapshot`, `TestIdentityAbandonedOnClose`,
  `TestLiveIdentity`;
  `internal/logx`:
  `TestLoggerPanicKeepsTheProcess`, `TestLaneLoggerFailures`;
  `internal/guard`: the bounded queue.
- `l2`: `TestMatcherBlocksItsSubscriptionOnly`,
  `TestMatcherPanicSkipsTheFrame`, `TestMatcherFailedCounted`,
  `TestSubscribeSelector`; `alarm`: `TestErrDoesNotHoldTheManager`,
  `TestCallbackFailuresAreContained`, `TestCallbackStats`; `rt`:
  `TestOnUpdateDoesNotHoldTheDispatcher`,
  `TestOnUpdateFailuresAreContained`, `TestOnUpdateFailedCounted`,
  `TestOnUpdateOverrun`, `TestProviderFillAndSendOutsideTheLock`; `lldp`:
  `TestOnChangeDoesNotHoldTheAgent`, `TestOnChangePanicIsContained`,
  `TestNotificationStats`; `mrp`: `TestOnChangeDoesNotHoldTheRing`,
  `TestOnChangePanicIsContained`, `TestNotificationsCoalesceAndAbandon`,
  `TestNotificationFailuresCounted`, `TestNewReleasesOnSubscribeError`.
- `e2e`: `TestChaosAlarmAckLoss` counts the frames of RTA ACK and DATA
  with a counter per class when it loses both (every third of each) and
  checks that each impaired class lost frames: one counter shared by both
  classes locks onto the alarm exchange (DATA, ACK, DATA, ACK), losing
  every ACK of an exchange with every other frame, which no RTA
  implementation completes, and only DATA with every third; the frame
  order of v0.29.1 avoided it by chance.
- `device`: the capture replays (`TestCaptureReplay*`) run in
  `testing/synctest` bubbles with an in-memory UDP stack: their data hold
  (96 ms) and answer windows ran on the wall clock, so a host that
  stalled the recorded controller's 8 ms cycle for longer than the hold
  aborted the AR.

The tests of `device`, `controller`, `rpc`, `dcp`, `internal/logx` and
the isolation tests of `l2`, `alarm`, `rt`, `lldp` and `mrp` do not pass
on v0.29.1.

---

## v0.29.1

**Date:** 2026-12-04
**Previous release:** v0.29.0

## Summary

`controller.Device.Reparameterize` reports a refusal of the controller's
allow-list to `Allowlist.Refused` before it waits for another
re-parameterization of the device, with no lock of the device held. A
`Refused` that called `Reparameterize` used to wait for itself, and one
that blocked held every other re-parameterization of the device. No API
change.

## Changes

### Fixed

- **controller**: `Device.Reparameterize` called `Allowlist.Refused`
  while it held the device's re-parameterization lock. A `Refused` that
  called `Reparameterize` (of the same device) never returned, nor did the
  call it was reporting; a `Refused` that blocked kept every other
  `Reparameterize` of the device waiting. The allow-list is now asked
  about every step, and a refusal reported, before `Reparameterize` takes
  the lock; once it has the lock it checks again that the device is
  running (profinet.ErrInvalidState otherwise). What is checked, and the
  error a refusal returns, are unchanged.

### Breaking

None (gorelease: compatible, patch). Behaviour: a refusal of
`Reparameterize` is reported to `Refused` before the call waits for a
re-parameterization in progress, rather than after it.

Consumers (go.mod of every otfabric repository): profinetctl and
profinet-interop (`own/go-profinet`) require v0.28.1. profinetctl calls
`Reparameterize` and sets `Allowlist.Refused` to record refusals; neither
calls `Reparameterize` from `Refused`, and nothing they observe changes.

### Tests

- `controller`: `TestReparameterizeRefusedReentrant` (C2: a `Refused`
  that calls `Reparameterize` returns, and so does the refused call),
  `TestReparameterizeRefusedBlocking` (C1: while one call's `Refused`
  blocks, another `Reparameterize` of the device completes),
  `TestReparameterizeStoppedWhileWaiting` (a call that waited for the lock
  and finds the device stopped fails with profinet.ErrInvalidState). The
  first two do not complete on v0.29.0.

---

## v0.29.0

**Date:** 2026-12-04
**Previous release:** v0.28.2

## Summary

The end of an AR, the shutdown of a device, a controller and a DCP
responder, and the device's RPC workers, for policy 1.8 (CONC-R01,
CONC-R02). Each AR has one teardown, which every abort request joins;
`Device.AbortAR` requests the abort and returns, and may be called from
every callback. `Close` waits for application callbacks only within
`CloseTimeout`, then abandons and counts them, and may be called from a
callback. At most 6 of the device's 8 RPC workers serve requests that run
application code, one per source address; a further one is refused at
once, and a Release is always served. The Go API is compatible (additions only); four
behaviours change (Breaking, below; [docs/upgrading.md](docs/upgrading.md)).

Policy 1.8 review of go-profinet: this release **closes PN-1, PN-3 and
PN-6** (PN-2 and PN-9 were closed in v0.28.2, PN-10 mitigated). It
mitigates none of the other findings. **Open:** PN-4, PN-5, PN-7, PN-8,
PN-10 (beyond v0.28.2's mitigation), PN-11, PN-12 and PN-13. go-profinet
is not yet compliant with policy 1.8.

## Changes

### Added

- **`device.Device.AbortARDone(uuid)`**: a channel closed when the AR's
  teardown has released what it holds (FrameID, scheduler tasks, alarm
  endpoints, submodules, its entry in `ARs`).
- **`device.Config.CloseTimeout`** and **`controller.Config.CloseTimeout`**
  (default 5 s): how long `Close` waits for application callbacks.
- **`profinet.CallbackStats`** (`Running`, `Abandoned`, `AbandonedTotal`):
  `device.Stats.Callbacks`, `dcp.ResponderStats.Callbacks` and
  `controller.Controller.Callbacks()` count the callbacks running and
  those abandoned.
- **`device.Stats.Busy`**: the RPC requests refused at once because every
  reservation for application code was taken.
- **`rpc.ServerStats.Cancelled`** and **`rpc.StatusFaultCancel`**
  (`nca_s_fault_cancel`): the calls a client cancelled, and the FAULT
  that answers one cancelled before it ran.

### Changed

- **One teardown per AR.** Every abort of an AR (`AbortAR`, a Release,
  the data hold watchdog, the CM activity timer, the controller's ERR PDU,
  a rerun of the same ARUUID, a DCP Set, ResetToFactory, `Close`) is a
  request; the first is admitted under the AR's lock and starts the AR's
  one teardown goroutine, and the others join it. From the admission on
  the AR refuses records, alarms, transitions and cyclic use, and its
  `Authorize` grant has ended; `ARs` lists it until it is released. The teardown
  releases only what this AR holds: a new AR with the same ARUUID keeps
  its FrameID, endpoints, submodules and entry. Its submodules are free
  before it leaves `ARs`.
- **`AlarmAck` and `PrmEnd` of an aborted AR are abandoned** at the
  admission of its abort, and no further `AlarmAck` of it is delivered.
- **Application callbacks run accounted.** The device's `Handler`,
  `Authorize`, `Events`, `Metrics`, `Store.Save`, `ApplyIP` and `SetDHCP`,
  the controller's `OnState`, `OnAlarm` and `Metrics`, and the DCP
  responder's `Policy.Authorize` and `Audit` run on goroutines of their
  own that the component counts; `Close` waits for them at most
  `CloseTimeout` (the DCP responder does not wait) and then abandons them.
- `Store.Save` receives the device's context, which `Close` cancels.
- **A budget for application code on the RPC workers (PN-3).** A device
  whose application configured a `Handler`, `Authorize`, `Events`,
  `Store` or `Metrics` lets at most 6 of its 8 RPC workers serve requests
  that may run that code (Connect, Control, Read, ReadImplicit, Write),
  and one source (an IPv4 address or an IPv6 /64; PROFINET RPC
  authenticates nobody) holds at most max(1, 6/8) = 1 of them at a time.
  A request that finds no reservation is refused at once, without running
  application code: a Read or Write with PNIORW "resource busy" (0xC2), a
  Connect or Control with CMRPC "out of memory" (0x08, the resources other
  than ARs); it is counted in `Stats.Busy`. A Release runs no application
  code and keeps the other two workers. A reservation is held until the
  request's callbacks have returned, abandoned ones included, so callbacks
  that never return cannot take more than the 6.
- **`Authorize`, `ReadRecord` and `WriteRecord` end with their request.**
  The RPC worker stops waiting for them when the request's context ends
  (30 s, a Connect's CM activity timeout, or the controller's cancel): a
  decision is refused with `ErrLateDecision`, a record call answered
  "read error" or "write error"; the callback is abandoned and counted.
- **`rpc.Server`**: a complete request waits for a worker at most
  `HandlerTimeout`, from when it is complete, and is then rejected with
  `StatusServerTooBusy`; the handler gets what is left of it. A client's
  CL-RPC cancel ends the call's context; a call still waiting for a worker
  is answered with a FAULT (`StatusFaultCancel`) and never runs.

### Fixed

- **PN-1**: `Device.AbortAR` called from `Handler.AlarmAck`, as the
  documentation allowed, waited for the alarm goroutine it ran on: the AR,
  then `Close`, then the RPC workers stopped for good. Concurrent aborts
  of one AR could each run the teardown.
- **PN-6**: `Device.Close`, `controller.Device.Close`,
  `controller.Controller.Close` and `dcp.Responder.Close` waited without a
  bound for application code, and `Close` from a callback waited for
  itself.
- **PN-3**: application code on the device's RPC workers (`Authorize`,
  record methods, `StateChanged`, `Events`, `Store.Save`) could hold all
  8 workers that also serve every controller's Connect, Release and
  Control; a request that found none waited until `Close`, and a CL-RPC
  cancel changed nothing.

### Breaking

None in the API (gorelease: compatible, minor). Behaviour:

- `Device.AbortAR` returns when the abort is admitted, before the AR is
  released; `AbortARDone` waits for the release. Until then the AR is
  still found, and a second `AbortAR` joins the abort and returns nil
  rather than `profinet.ErrNotFound`.
- `Close` returns after at most `CloseTimeout` while application callbacks
  still run; they are abandoned and counted, and run on until they return.
- A device with application code refuses a request at once when 6
  requests already hold reservations for it, where it waited for a
  worker; `Authorize`, `ReadRecord` and `WriteRecord` are abandoned at
  their request's deadline (a `WriteRecord` abandoned that way may still
  store its data).
- `rpc.ServerOptions.HandlerTimeout` bounds a call from when its request
  is complete, its wait for a worker included, and a request that waits
  longer is rejected with `StatusServerTooBusy`.

docs/upgrading.md says what an application changes.

### Tests

- `internal/guard`: `TestExecCall`, `TestExecAbandon` (C1, C11: a blocked
  callback is abandoned by its cancel channel and by `Stop`, counted until
  it returns), `TestExecEndsWhileAbandoned`.
- `internal/leakcheck`: `Abandoned` tells abandoned callbacks from leaked
  workers; `TestAbandoned`.
- `device`: `TestAbortARFromCallbacks` (C2, C4: `AbortAR` from
  `AlarmAck`, `ReadRecord`, `WriteRecord`, `PrmEnd`, `StateChanged`,
  `Authorize` and `Events`), `TestAbortARIsARequest`,
  `TestConcurrentAbortsOneTeardown` (C10: concurrent requests, one
  teardown, one Closed report), `TestNewIncarnationKeepsItsResources`,
  `TestRerunWaitsForTheRelease`, `TestCloseAbandonsABlockedCallback`
  (C4, C11: `ReadRecord`, `AlarmAck`, `StateChanged`, `Authorize`,
  `Store.Save`), `TestCloseFromCallbacks` (C4: the same seven sites),
  `TestRequestAbortLifecycle`, `TestAlarmDataAfterAdmission`,
  `TestAlarmWaitingAtAdmission` (an alarm queued behind the previous one
  of its priority when the abort is admitted returns `ErrAborted` and is
  not sent);
  `TestConnectResources` also refuses a Connect when no alarm reference
  is free and checks that its FrameID is given back.
- `device`: `TestApplicationBudget` (C5: a source holding its share is
  refused a second request at once while other sources are served; with
  every reservation held by blocked decisions a Read, Write, PrmBegin and
  Connect are refused at once with their statuses, and a Release is
  served),
  `TestBlockedReadFailsWithinItsDeadline` (C1, C6: an abandoned
  `ReadRecord` answers "read error" at its deadline and keeps its
  reservation until it returns; two rounds end with nothing held),
  `TestNoApplicationCodeNoReservation` (C12: no callbacks, no
  reservation), `TestSourcePrefix` (an IPv4 address, an IPv6 /64).
- `internal/guard`: `TestBudget`, `TestCallForHoldsTheReservation` (C6,
  C11).
- `rpc`: `TestServerCancel` (C1: a cancel ends a running call's context
  and answers a queued one with `StatusFaultCancel` without running it),
  `TestServerWorkerWaitBounded` (C5: no worker within `HandlerTimeout`
  rejects with `StatusServerTooBusy`).
- `controller`: `TestCloseFromOnState` (`Device.Close` and
  `Controller.Close`), `TestCloseAbandonsOnAlarm`.
- `dcp`: `TestCloseAbandonsAPolicyCallback` (`Policy.Authorize`, `Audit`).
- `device` capture replays: the recorded CPU keeps sending its cyclic
  output frame once the AR is parameterized, as a CPU does (the recorded
  AR's data hold time is 96 ms); a replay that paused longer had its AR
  aborted by the device, correctly, and now an abort is admitted at once.
- C12: the cyclic tasks gain one atomic load per tick (the AR's abort
  admitted) and no lock, call or allocation;
  `TestCyclicPathAllocatesNothingUnset` and `TestProviderTickAllocs` pass
  unchanged.

---

## v0.28.2

**Date:** 2026-12-04
**Previous release:** v0.28.1

## Summary

Logging no longer holds a device's or a controller's protocol work, for
policy 1.8 (CONC-R01, CONC-R02). A device and a controller deliver their
log entries to `Config.Logger` (and a controller's `DCP.Logger`),
`NewStdLogger` included, on a goroutine of their own through a bounded
queue, so their cyclic, RPC and DCP goroutines never wait for it; debug
entries a Logger does not take are skipped unformatted; the scheduler and
the dispatcher log nothing; `rt.Consumer` calls `OnUpdate` without its
lock. No API change.

Policy 1.8 review of go-profinet: this release **closes PN-2 and PN-9**
(GHSA-7w7j-j8rx-54xp) for a device and a controller. What stays of PN-9:
`rpc`, `dcp`, `mrp`, `snmp` and `lldp` components used on their own still
call their Logger on the calling goroutine, and a device's entries under
its MRP lock, the MRP entity's lock and a controller's `setMu` are queued
under them, not moved out. It **mitigates PN-10** (`rt.Consumer.OnUpdate`
runs without the consumer's lock; `l2.Matcher` and lldp and mrp
`OnChange` are unchanged). **Open:** PN-1, PN-3, PN-4, PN-5, PN-6, PN-7,
PN-8, PN-11, PN-12 and PN-13. go-profinet is not yet compliant with policy
1.8.

## Changes

### Fixed

- **device, controller**: the entries for `Config.Logger` (and the
  controller's `Config.DCP.Logger`) go through a queue of 256 entries that
  one goroutine of the component delivers, in their order, to the RPC
  server and client, the DCP responder or client, the scheduler, the
  dispatcher, the alarm and MRP code and every other goroutine of the
  component alike. None of them waits for the Logger. An entry that does
  not fit is dropped; the Logger receives "log: N entries dropped" before
  the next entry it gets. `Close` waits at most one second for the entries
  still queued. A nil Logger and `NopLogger` start no goroutine.
- **device, controller**: when the Logger has a `DebugEnabled` method
  (`NewSlogLogger`'s), its answer is kept and debug entries are skipped,
  without being formatted, while it is false; it is asked again after each
  entry delivered. A packet the RPC server or the DCP responder drops thus
  costs no formatting at a level the Logger does not take.
- **device**: the scheduler and the dispatcher log nothing. An expired
  data hold timer and an abort by the controller's ERR PDU are logged by
  the abort, after the AR's lock is released; a transition is logged
  outside the AR's lock; a change of the primary AR of an AR set is no
  longer logged (`Device.SystemRedundancy` reports it).
- **rt**: `Consumer.Handle` copies an accepted C_SDU into a buffer of the
  consumer and calls `OnUpdate` with it after releasing the consumer's
  lock, so `Check`, `Read` and `Stats` never wait for `OnUpdate`, which
  may now call them. Calls stay one at a time and in frame order; no
  allocation.

### Breaking

None in the API (gorelease: compatible, patch). Behaviour: log entries of
a device and a controller reach the Logger after the call that logged
them returns, and can be dropped (counted, as above);
`rt.Consumer.OnUpdate` no longer runs under the consumer's lock.

### Tests

- `internal/logx`: `TestLaneDelivers` (printf, request and field entries
  reach the Logger as before, in order), `TestLaneNeverWaits` (C1, C11:
  with a Logger that blocks, logging returns, overflow is counted, `Close`
  returns at its bound), `TestLaneReportsDrops`, `TestLaneLevel`.
- `device`: `TestLoggingLane` (C1, C8: with `NewStdLogger` on a writer
  that takes nothing, ARs are established, cyclic data flows both ways,
  the data hold time, the controller's ERR PDU and `AbortAR` end them, and
  `Close` returns), `TestLoggingLaneAcyclic` (C1, C8: with such a Logger,
  after malformed RPC packets and DCP requests, a DCP Identify, Get and
  Signal are answered and an AR is established, read and released). Both
  do not complete on v0.28.1. `TestCyclicPathAllocatesNothingWithALogger`
  (C12), `TestNopLoggerHasNoLane`.
- `controller`: `TestLoggingLane` (C1, C8: a controller and a device with
  such a Logger, also as `DCP.Logger`, connect and exchange cyclic data,
  and both close).
- `rt`: `TestConsumerUpdateOutsideTheLock` (C1),
  `TestConsumerHandleAllocs` (C12: zero allocations per frame);
  `TestProviderTickAllocs` and `TestCyclicPathAllocatesNothingUnset`
  unchanged.

---

## v0.28.1

**Date:** 2026-12-01
**Previous release:** v0.28.0

## Summary

A patch release for the Security Class 1 capabilities of v0.28.0: a DCP
Start Transaction that the device refuses while RejectDCPsetRequests is in
force no longer holds the device against other tools, and the
documentation says what v0.28.0 is and is not. No API change.

## Changes

### Fixed

- **dcp**: a Control/Start or Control/Stop block that the responder
  refuses (while a `dcp.SetGuard` reports `RejectSets`, as a device does
  under an AR that set RejectDCPsetRequests) has no effect. In v0.28.0 a
  refused Start still opened a Set transaction of its requester for 3 s:
  another tool's Signal, which RejectDCPsetRequests leaves allowed, was
  answered "resource error", and so was every Set of another tool for up
  to 3 s after the AR ended; a refused Stop closed the requester's
  transaction. Now only a bracket answered without error opens or closes
  a transaction.

### Documentation

- SECURITY.md, LIMITATIONS.md, README.md, INTEROPERABILITY.md,
  docs/FEATURE-STATUS.md, docs/DCP.md, docs/DEVICE.md, docs/CONTROLLER.md,
  docs/PI-MEMBERSHIP.md and the package comments: v0.28.0 implements two
  **Security Class 1 capabilities** (RejectDCPsetRequests and the CIM
  SNMP records), **not Security Class 1**; GSD signing, its third part, is
  not implemented.
- Two behaviours are marked as **interoperability interpretations taken
  from p-net, pending PI's normative text** (the Security Class 1
  guideline, PI order 7.312): an empty community name in CIMSNMPAdjust
  keeps the name in force (for those two names only: a DCP Set of an empty
  NameOfStation and ResetToFactory are unchanged), and the DCP Start/Stop
  brackets are refused under RejectDCPsetRequests (DCP Set transaction
  control only, not the controller's lifecycle, the AR or a safety stop).
- Confirmed: the SNMP agent stays read-only; with read-write access it
  accepts both communities, for reads only.

### Tests

- `dcp`: `TestSetGuardRefusedStartHoldsNothing` (after a refused Start,
  another tool's Signal is answered and its Set applied as soon as the
  guard lifts), `TestSetGuardRefusedStopEndsNothing` (a transaction opened
  before the guard is not ended by a refused Stop). Both fail on v0.28.0.

---

## v0.28.0

**Date:** 2026-11-30
**Previous release:** v0.27.0

## Summary

PROFINET security, which policy 1.7's review deferred, as far as public
evidence allows: two of the three parts of Security Class 1, the
RejectDCPsetRequests flag of a Connect and the CIM SNMP records. This is
not Security Class 1: GSD signing, its third part, needs the GSDX
specification and PI's signing service, and Security Classes 2 and 3 need
the PROFINET Security specifications, all members-only
(SECURITY.md, "PROFINET security classes"; docs/PI-MEMBERSHIP.md). The
wire formats come from Wireshark's PNIO dissector and the behaviour from
p-net 67301c5fc7's source; PI's Security Class 1 guideline was not read.
Neither part authenticates anything. All API changes are additions; one
default behaviour changed (below).

## Changes

### Added

- **RejectDCPsetRequests** (`pnio.ARPropRejectDCPSet`, bit 27 of
  ARProperties): `controller.DeviceConfig.RejectDCPSet` sets it in the
  AR's Connect; `device.ARInfo.RejectDCPSet` reports it.
- **`dcp.SetGuard`**: an optional interface of a `dcp.Station`. While
  `RejectSets` reports true, the responder refuses every Set block but
  Control/Signal (Start and Stop included) with "SET not possible by
  local reasons", before `Policy.Authorize` and the station see it, and
  audits it as the new **`dcp.AuditRejectedByAR`**. `Policy.ReadOnly` is
  checked first.
- **CIM SNMP records** (`pnio.CIMSNMPAdjust`, `pnio.CIMSNMPReal`,
  `DecodeCIMSNMPAdjust`, `DecodeCIMSNMPReal`, `SNMPControl` with
  `SNMPDisabled`, `SNMPReadOnly`, `SNMPReadWrite`, `MaxCommunityLen`,
  `BlockCIMSNMPAdjust` 0x0300, `BlockCIMSNMPReal` 0x0302,
  `IndexCIMSNMPAdjust` 0x8200, `IndexCIMSNMPReal` 0x8201). Validate
  applies p-net's rules for a write.
- **`device.SNMPConfig.Adjustable`** (opt-in): the device serves both
  records on the interface submodule. A controller disables the SNMP
  agent or replaces its communities with CIMSNMPAdjust; the access is
  kept in `Config.Store` and restored at start; CIMSNMPReal reports it; a
  read of CIMSNMPAdjust returns the control without the names; a
  ResetToFactory of the communication parameters returns to `Community`.
  An empty name keeps the current one. The agent stays read-only:
  read-write access accepts both communities for reads. Refusals:
  ERRORS.md, "PNIO status".
- **`snmp.Agent.SetCommunities`** and **`snmp.Stats.Disabled`**: the
  communities an agent accepts can be replaced while it runs; with none,
  it drops every request.

### Changed

- **A device honours RejectDCPsetRequests.** go-profinet's device used to
  ignore the bit; now, while an AR whose Connect set it is not closed, it
  refuses DCP Set requests of every tool (name, IP, DHCP,
  ResetToFactory), as p-net does. A controller that sets the bit gets what
  it asked for; tools that rename or re-address a device under such an AR
  get BlockError 5.

### Breaking

None in the API. Behaviour: the DCP Set refusal above, only with a
controller that sets RejectDCPsetRequests.

### Tests

- `pnio`: golden vectors of both blocks (go-profinet's padding and p-net's
  four padding octets), each decode error, `Validate`'s table,
  `FuzzCIMSNMP`.
- `dcp`: `TestSetGuardRejects` (every Set block and the transaction
  brackets refused, Signal and Get answered, the audit and counters,
  `Authorize` and the station never reached), `TestSetGuardReadOnlyFirst`.
- `snmp`: `TestSetCommunities`.
- `device`: `TestSNMPAdjust` (write, read, persistence across a restart,
  the reset, each refusal), `TestSNMPAdjustReadWriteFirst`,
  `TestSNMPNotAdjustable`, `TestSNMPAdjustStoreFailure`,
  `TestSNMPAdjustStoredInvalid`, `TestRejectDCPSet`.
- e2e on the virtual network: `TestSecurityClass1Parts` (go-profinet's
  controller sets the flag: a tool's DCP SetName refused and its Signal
  answered while the AR runs, accepted after it; the controller replaces
  the SNMP community and reads CIMSNMPReal). Its capture decodes with
  tshark 4.6.10 as "RejectDCPsetRequests: Rejected" and as a CIMSNMPAdjust
  and CIMSNMPReal without an expert note. Not run against an independent
  stack: profinet-interop's tshark (4.0.17) predates both, and its pinned
  p-net build implements neither.

---

## v0.27.0

**Date:** 2026-11-30
**Previous release:** v0.26.0

## Summary

The three items policy 1.7's review of v0.26.0 deferred: an allow-list
of what a controller sends, a guard around the handler of a standalone
`rpc.Server`, and `profinet.ContextLogger` support. All API changes are
additions; the default behaviour is unchanged except that an `rpc.Handler`
that panics no longer ends the process.

## Changes

### Added

- **`controller.Allowlist`** (`controller.Config.Allowed`,
  `controller.RecordClientOptions.Allowed` with `NewRecordClientWith`): a
  local, opt-in restriction of what a controller or a `RecordClient`
  sends, by operation class (`Operation`: `OpConnect`, `OpRead`,
  `OpReadImplicit`, `OpWrite`, `OpPrmBegin`, `OpPrmEnd`,
  `OpOtherControl`, `OpDCPSet`), by record index range for reads and
  writes (`ReadIndexes`, `WriteIndexes` as `IndexRange`; each item of a
  WriteMultiple), and by DCP Set block (`DCPBlocks`). A request outside it
  returns a `*controller.NotAllowedError` before anything is sent, is
  reported to `Allowlist.Refused` as a typed `controller.Refusal` (op,
  station, address, AR UUID, record or block) and logged, and is not a
  `Metrics.OnRecord`. `AddDevice` refuses a device whose startup (Connect,
  parameter writes, PrmEnd, the DCP Set of its IP with `AssignIP`) it
  does not allow, with an error matching `ErrInvalidConfig` and
  `ErrNotAllowed`, so the lifecycle never retries what it may not send;
  `Reparameterize` checks every step before PrmBegin. Release, DCP
  Identify and Get, alarm acknowledgements, the answer to ApplicationReady
  and the cyclic outputs are not restricted. nil restricts nothing, as
  before. Modelled on go-ethernetip's `WithAllowedServices` and
  go-s7comm's `WithAllowedJobs`.
- **`dcp.SetAllowlist`** (`dcp.ClientOptions.Allowed`, `dcp.SetRefusal`,
  `dcp.NotAllowedError`, `(*dcp.Client).Allows`): the same for the Set
  blocks of a DCP requester; one block outside `Blocks` refuses the whole
  Set. The controller derives it from `Config.Allowed`.
- **`profinet.ErrNotAllowed`**: the sentinel both refusals match.
- **`rpc.ServerStats.HandlerFailures`**: the calls whose handler panicked
  or called `runtime.Goexit`.

### Changed

- **`rpc.Server` guards its handlers.** Each `Handler.ServeRPC` runs on a
  goroutine of its own while the worker waits. One that panics or calls
  `runtime.Goexit` is answered with a FAULT (`StatusFaultUnspec`), which
  grants nothing, is logged and counted, and the activity is free for its
  next call. Before, a panic ended the process and a `runtime.Goexit` left
  the activity executing, so that its next call was rejected as busy. The
  device's handler, which guards the application's callbacks itself, is
  unaffected.
- **`profinet.ContextLogger` is used.** The entries that belong to a
  request (an RPC call a device or `rpc.Server` serves, a decision of
  `Config.Authorize` or `Policy.Authorize`, a refusal of an allow-list, a
  DCP Identify, a re-parameterization; OBSERVABILITY.md lists them) are a
  constant message with fields, logged through `ContextLogger` with the
  request's context when the logger implements it, else through
  `FieldLogger`, else as `message key=value ...` through the printf
  method. Their text changed accordingly (for example
  `device: connect rejected source=… error=…` for
  `device: connect from … rejected: …`).
- The release workflow uses the shared `go-package-release.yml` v3.9.0.

### Breaking

None in the API. Behaviour: an `rpc.Handler` that panicked ended the
process and now gets a FAULT answered; the text of the log entries listed
above changed.

### Tests

- `controller`: `TestAllowlistRunning` (a running device: a write outside
  the write indexes, a WriteMultiple with one such item, a read outside the
  read indexes, a re-parameterization, another Control, CheckTopology's
  implicit read and a DCP Set, each refused with its typed error and
  Refusal, the device's RPC server receiving no request and `Metrics` no
  record access; Close still releases the AR), `TestAllowlistStartup`
  (every startup refusal of `AddDevice`, without a Refusal),
  `TestRecordClientWith` (a device access AR, a Release never refused, a
  `Refused` that panics or calls `runtime.Goexit`), `TestAllowlistConfig`,
  `TestAllowlistDCPDerivation`, `TestAllowlistDCPSetThroughController`.
- `dcp`: `TestSetAllowlist` (each Set method refused, nothing reaching the
  responder's audit, the copy taken by `NewClient`, the transaction
  brackets, Identify and Get), `TestSetAllowlistEmpty`,
  `TestSetAllowlistRefusedFails`.
- `rpc`: `TestServerGuardsHandler` (panic, `runtime.Goexit`, and a panic
  after an effect, each answered with a FAULT on one activity and one
  worker that then serve the next call), `TestServerHandlerErrorLogged`.
- `internal/logx`: the ContextLogger, FieldLogger and printf paths, the
  trace of the request's context reaching the handler, no formatting for a
  discarded entry.
- e2e on the virtual network: `TestControllerAllowlist` (a monitoring
  controller whose refused write, re-parameterization and DCP Set never
  reach the device, with the refusals logged under the caller's trace
  identifier) and `TestRPCServerGuard`.

---

## v0.26.0

**Date:** 2026-11-29
**Previous release:** v0.25.0

## Summary

Policy 1.7 of otfabric/engineering: decision points for the application
(SEC-R02) and typed security-relevant facts (OBS-R02). An IO-Device asks
`Config.Authorize` before it carries out a Connect, a record Read or Write
(the I&M, PDev, MRP and diagnosis records it serves itself included) or a
Control PrmBegin and PrmEnd, and the DCP responder asks
`Policy.Authorize` before each Set block. Decisions and refused Connects
are reported as typed events, the device's cyclic counters are readable,
and every application callback of the device, the DCP responder and the
controller is now guarded: one that panics or calls `runtime.Goexit` no
longer ends the library goroutine that called it. All API changes are
additions (gorelease against v0.25.0: 26 compatible changes, none
incompatible).

## Changes

### Added

- **`device.Config.Authorize`** (`device.Authorizer`, `device.Request`,
  `device.Operation` with `OpConnect`, `OpRead`, `OpWrite`, `OpPrmBegin`,
  `OpPrmEnd`, `device.SubmoduleRef`): a supplemental decision point. It
  runs after the device's own checks and before any effect, on the RPC
  worker of the request. A Connect is decided before the device reserves
  anything and before an AR it would replace (rerun) is touched;
  `Request.Replaces` names that AR, and a refused rerun leaves it as it
  was. A `*pnio.StatusError` selects the answer; any other error answers
  a Read or Write "access denied" and a Connect or Control CMRPC "state
  conflict". A decision that panics, calls `runtime.Goexit`, or allows
  after its context ended or its AR closed refuses
  (`device.ErrDecisionFailed`, `device.ErrLateDecision`). A Connect's
  decision has the Connect's CM activity timeout as its deadline. Release
  is not asked. nil allows everything, as before.
- **`dcp.Policy.Authorize`** (`dcp.SetRequest`, `dcp.RefusalError`,
  `dcp.AuditDenied`): a decision per Set block (name, IP suite, DHCP
  options, Signal, ResetToFactory, FactoryReset, unknown blocks) after the
  read-only mode and before the station; the transaction brackets are
  not asked. A `*dcp.RefusalError` selects the BlockError, any other error
  answers "SET not possible by local reasons"; a panic, a
  `runtime.Goexit` or an allow after `Close` refuses. Each refusal is
  audited as `AuditDenied`. `device.Config.DCPPolicy` passes it on.
- **`device.Config.Events`** (`device.Event`, `device.EventKind` with
  `EventDecided` and `EventConnectRefused`): each decision of `Authorize`
  and each Connect the device answered with an error status, typed, with
  the source address, the AR UUID, the AR's ID and the record's address,
  called synchronously; an observation that panics or ends its goroutine
  changes nothing.
- **`device.ARInfo.ID`**: a number per AR that the device never reuses
  while it runs (an AR UUID is reused by a rerun); the key of `Event` and
  `Stats`.
- **`(*device.Device).Stats`** (`device.Stats`, `device.ARStats`): the DCP
  responder's and RPC server's counters, the cyclic frames for no AR, and
  per IOCAR its consumer counters (frames from another source, stale,
  malformed, watchdog expiries) and provider counters.
- **`(*device.Device).AbortAR`**: abort one AR (reason `AbortUser`), the
  way the application ends a grant it gave.

### Changed

- Every method of a configured `device.Handler` and `profinet.Metrics`,
  `device.Config.ApplyIP` and `SetDHCP`, the Set methods of a `dcp.Station`
  and `dcp.Policy.Audit`, and the controller's `OnState`, `OnAlarm` and
  `Metrics` run on a goroutine of their own while the library's goroutine
  waits. One that panics or calls `runtime.Goexit` is logged, and the
  library goes on: a deciding method refuses (`ReadRecord` "read error",
  `WriteRecord` "write error", `PrmEnd` aborts the AR as an error does,
  `ResetToFactory` and the DCP station "SET not possible by local
  reasons"), a reporting one counts as returned. Before, a panic ended the
  process, and a `runtime.Goexit` ended the goroutine: a `StateChanged`
  that did so during a Connect left an AR open that nothing ended, a
  `WriteRecord` left the controller's RPC activity busy, and a DCP
  callback stopped the responder.
- The documentation of `device.RecordRequest.Modeled` and
  `Handler.WriteRecord` says what the device does: it stores a model
  record after `WriteRecord` returns nil, not before.
- The documentation of `profinet.FieldLogger` and `ContextLogger` says
  what the library uses: `FieldLogger` for the DCP audit event only,
  `ContextLogger` not yet. OBSERVABILITY.md no longer says that
  `OnAlarm` runs after the acknowledgement (it runs before), and names the
  stage of the device's `OnConnect` and `OnRecord` (the answer decided,
  before it is sent).
- Policy pin 1.7 (`.otfabric/policy.yaml`, the docs workflow at
  otfabric-policy v1.7.0, AGENTS.md).

### Breaking

None in the API. Behaviour: an application that relied on a panic in a
`Handler`, `Metrics`, DCP station or controller callback ending the
process now gets a log line at Warn and a refusal instead. A consumer
that wants the process to end on such a failure ends it itself.

### Tests

- Refuse-all sweeps: every record index 0x0000–0xFFFF on the DAP, the
  interface, a port and an IO submodule, read and written in process, and
  a Read, ReadImplicit, Write and WriteMultiple on the wire: each
  "access denied", none reaches the handler, the records, I&M and port
  state unchanged (`TestAuthorizeRecordSweep`); every DCP option with
  suboption 1 and every suboption of IP, Device, DHCP and Control: no
  station call, each audited as denied (`TestAuthorizeRefusesEverySetBlock`).
- A refused Connect, a status selected by the decision, the events of both
  (`TestAuthorizeConnectRefused`); a refused rerun keeps the old AR
  (`TestAuthorizeConnectBeforeRerun`); a refused PrmEnd and PrmBegin
  (`TestAuthorizeControl`); an allowed write, the copy of its data and the
  shared key of decision and AR, with an Events callback that panics
  (`TestAuthorizeRecordAllowed`); a status selected for a refused read
  (`TestAuthorizeRecordStatus`); a Connect refused because the AR it would
  replace changed while it was decided
  (`TestAuthorizeConnectReplacedMeanwhile`); a device `Metrics` that
  panics (`TestMetricsFailureChangesNothing`).
- Panics and `runtime.Goexit` in the decisions (`TestAuthorizeFailures`
  in device and dcp), in every `Handler` method, `ApplyIP` and `SetDHCP`
  (`TestGuardedHandler`), in a `StateChanged` during a Connect and a
  `WriteRecord` (`TestHandlerGoexitKeepsDevice`), in the DCP station and
  Audit (`TestStationAndAuditFailures`), in every `Metrics` method
  (`internal/guard.TestMetrics`) and in the controller's `OnState` and
  `OnAlarm` (`TestCallbackFailures`).
- Late allows: a Read decided after `AbortAR` ended its AR, a Connect
  decided after its deadline (device `TestAuthorizeLateAllow`), a Set
  decided after the responder closed (dcp `TestAuthorizeLateAllow`); none
  starts, and nothing happens while the decision blocks.
- `TestCyclicPathAllocatesNothingUnset`: with nothing configured, building
  the input C_SDU and storing the output C_SDU allocate nothing
  (`testing.AllocsPerRun`, go1.27.4 darwin/arm64). `TestStatsAndKeys`
  checks the counters under the AR's key.

---

## v0.25.0

**Date:** 2026-11-24
**Previous release:** v0.24.0

## Summary

Device fixes found by comparing go-profinet with rt-labs p-net v2.0.0: the
IO-Device's LLDP TTL is 21 s, an unchanged diagnosis no longer adds an
entry and an alarm, and a diagnosis alarm's AlarmSpecifier advertises a
fault only when a fault diagnosis is active. The audit of p-net's fixed
issues found three defects (alarm sequence numbers after a failed send,
port checks kept across ARs, RPC fragments in mixed byte order). The
device now honours the MRP domain check and the MRP timers a controller
writes, within the 200 ms and 500 ms profiles.

## Changes

### Added

- **`alarm.Endpoint.Start` and `alarm.Transfer`**: a DATA PDU the
  endpoint owns from its first transmission to its ACK, its timeout or
  `Close`; the context of `Start` bounds only what comes before the PDU
  is on the wire. `Send` is unchanged, except that waiting for an
  earlier PDU now also ends with its context.
- **`mrp.Config.Validate`**: the checks of `mrp.New`, without starting
  an entity.
- **`mrp.Profile.TestShortInterval`**: MRP_TSTshortT, the interval of the
  manager's additional test after a client's LinkChange (see Changed).
- **`lldp.AgentOptions.TTL`**: the TTL announced, in place of
  `TTLFactor` × `Interval`, in whole seconds within 1..65535. Without it
  the default stays 20 s (4 × 5 s).
- **`lldp.MRPPortStatus`**, `Frame.MRPPortStatus`, `LocalInfo.MRP` and
  `MRRTOff`/`MRRTConfigured`/`MRRTUp`: the PROFINET MRP port status TLV
  (subtype 4: MRP domain UUID and MRRT state, Wireshark's layout), decoded
  and sent. Before it was kept as a raw TLV in `Frame.Other`.
- **Device: PDInterfaceMrpDataCheck (0x8051), MRP_DomainUUID check**: the
  ring ports announce the device's MRP domain in LLDP, and a ring port
  whose neighbor announces another domain reports a remote mismatch
  diagnosis with extended error type 0x8004 ("Peer MRP domain mismatch",
  Wireshark; p-net's check). The record is stored and read back. The
  MediaRedundancyManager check, reserved bits, another domain and block
  version 1.1 are refused.

### Changed

- **MRP manager: the additional test after a LinkChange**: a client's
  MRP_LinkDown or MRP_LinkUp makes the manager send its test frames at
  once and again after MRP_TSTshortT, then at MRP_TSTdefaultT, as
  IEC 62439-2:2016 Table 45 (ADD_TEST, TestRingReq(MRP_TSTshortT))
  states; a further LinkChange before the test timer expires, MRP_LinkUp
  or MRP_LinkDown, asks for none. New field `mrp.Profile.TestShortInterval`
  (10 ms in `Profile200`, 30 ms in `Profile500`; zero: no additional test,
  and an MRP_LinkUp makes the manager test at once, as before). Before,
  the manager waited for the next default interval after an MRP_LinkDown.
- **MRP test intervals are kept**: the manager's tests (and an automatic
  manager's monitoring) are timed by a timer set to the next test, not
  by the link polling tick. Before, every interval was rounded up to a
  tick: `Profile200` tested every 30 ms instead of 20 ms and `Profile500`
  every 60 ms instead of 50 ms, which lengthened the detection of an open
  ring (MRP_TSTNRmax intervals) by half and a fifth. The medians measured
  on a development machine are now within about 1 ms; a general-purpose
  OS gives no bound on a single interval.
- **Device: written MRP timers are applied**: the timers of a written
  MrpManagerParams/MrpClientParams select `mrp.Profile200` or
  `mrp.Profile500` (units from Wireshark: MRP_TOPchgT in 10 ms, the
  others in ms; MRP_TSTshortT 10/30 ms from microchip-ung/mrp), and the
  entity restarts with it, MRP_TSTshortT included; any other set of timers is refused with
  "feature not supported" and changes nothing. All-zero timers keep the
  profile (the go-profinet controller writes MrpManagerParams with the
  priority alone). A changed manager priority alone now restarts the
  entity; before, it was stored but not applied.

- **Device LLDP TTL**: the device's agents announce 21 s with the default
  5 s interval (was 20 s); another `LLDPInterval` keeps four intervals. 21 s is p-net v2.0.0's `PF_LLDP_TTL`, whose release notes cite
  the PROFINET test specification (not read here).
- **`device.AddDiagnosis` keeps a set** (p-net issue 2729): a diagnosis is
  identified by channel, channel group, direction, error type and extended
  error type, as p-net's `pf_diag_find_entry`. An identical active
  diagnosis changes nothing, sends no alarm and returns nil, also without
  an AR (before: a second entry and alarm, or `ErrInvalidState`). One with
  other values (severity, channel type, `ExtAddValue`, `Qualifier`)
  replaces the active one and is reported with two alarms: the new one
  appears, the old one disappears with others remaining. Check and update
  are one step under the device lock; concurrent identical calls record
  one entry.
- **Diagnosis AlarmSpecifier** (p-net issue 2727): ChannelDiagnosis,
  SubmoduleDiagnosisState and ARDiagnosisState are set when one of the
  submodule's active diagnoses is a fault (Maintenance 0, or qualified with
  a fault qualifier bit), and none of them otherwise. Before, every
  diagnosis alarm set ChannelDiagnosis, and every appearing one all three,
  so a maintenance-required or -demanded diagnosis advertised a fault.
- **`device.RemoveDiagnosis` reports every diagnosis it removes**: one
  alarm each ("disappears, others remain"), the last "disappears" in a
  DiagnosisDisappears alarm when none remains. Before, it removed every
  diagnosis of the channel and error type but reported only one.
- **Diagnosis reports are ordered and retried**: `AddDiagnosis` and
  `RemoveDiagnosis` report in the order they change the state (each waits,
  within its context, for the previous one's alarms); an alarm that is not
  delivered while the AR lives is owed and sent first by the next
  diagnosis call of the submodule, an identical `AddDiagnosis` included.
  Before, a removal's alarm could overtake the addition it undid, and an
  undelivered "disappears" of a replacement was never sent.
- **Alarms of one priority wait for the previous AlarmAck** (`SendAlarm`,
  diagnosis alarms), as p-net's alarm machine (`pf_alarm.c`) sends them,
  also when the caller of the previous one stopped waiting (its context
  ended): it stays outstanding until its AlarmAck, the end of the AR or
  the device's AlarmAck timer. Before, a second alarm could go out
  while the first awaited its AlarmAck.
- **Diagnosis alarms stay with their AR**: the alarms of a diagnosis
  operation go to, and are owed to, the AR that owned the submodule when
  the operation changed the state; a repeated `RemoveDiagnosis` retries
  owed alarms instead of returning `ErrNotFound`. Alarms owed to an AR
  that is out of the Data state for a while (after a PrmBegin) stay owed
  to it, so the repeated call sends them once it is back; before, they
  were dropped and the repeat returned `ErrNotFound`. A diagnosis alarm
  the controller received whose AlarmAck the caller did not wait for is
  no longer owed; before, the next operation sent it a second time.
- **Qualified diagnoses** are sent and served as QualifiedChannelDiagnosis
  (USI 0x8003); the `Qualifier` was dropped before.
- README: the p-net column describes v2.0.0 (MRP client, S2, Device
  Access, dynamic reconfiguration, PrmBegin/PrmEnd, Combined Object
  Container, PA profile, multicast pruning), from its release notes and
  source; the interop evidence stays against p-net `ea5e554`, which
  profinet-interop v0.15.0 builds.

### Fixed

- **A transmitted alarm belongs to its AR** (device): an alarm whose
  caller's context ended after its transmission and before the
  transport ACK was owed as well as pending in the endpoint, so the
  controller could receive it twice and the AlarmSpecifier sequence
  numbers showed a gap. The device now sends with `alarm.Endpoint.Start`:
  an alarm that never left gives its sequence number back and is owed;
  one that left stays the outstanding alarm of its priority, not owed,
  until its AlarmAck, a transport timeout (the AR is aborted) or the end
  of the AR.
- **No alarm before the AlarmAck of the one before** (device): the
  AlarmAck timer (`AlarmAckTimeout`, 5 s at least) freed the priority, so
  the next alarm could go before a late AlarmAck, and a diagnosis alarm
  whose AlarmAck was late was owed and sent again. The timer now only
  bounds the caller's wait (`ErrTimeout`); the alarm stays outstanding,
  as p-net keeps ALPMI in W_ACK. A late AlarmAck, positive or negative,
  ends it; a refused one is logged and not resent.
- **Port evaluations record only what is current** (device): a port
  check evaluation that ran across a Connect reset, a check rewrite or
  an MRP domain change could add the old result's mismatch diagnosis,
  with its alarms, after the change. It now records its result in one
  step, and only if nothing it read changed; the Connect does not wait
  for it.
- **The MRP entity recovers by itself** (device): after a write whose
  entity did not start and whose restore failed too, no entity ran
  until a controller wrote the configuration again. A start failure of
  the moment is now retried with a backoff (200 ms to 30 s) until the
  entity runs, a newer configuration is written, the configuration is
  found unable to run (`ErrInvalidConfig`) or the device closes. A
  configuration `mrp.New` refuses is refused before the running entity
  stops. The ring ports keep their state until an entity runs.
- **Alarm sequence numbers after a failed or cancelled send**
  (`alarm.Endpoint.Send`): a DATA PDU whose first transmission failed
  (link down) or whose `Send` was cancelled while it awaited its ACK used
  up its sequence number; the peer then refused every later alarm as out
  of sequence, and the next alarm aborted the AR. A PDU that never left
  gives its number back; a sent, cancelled one stays pending and the next
  `Send` retransmits it first. Found auditing p-net issue 2701.
- **A pending alarm PDU owns its payload** (`alarm.Endpoint.Send`): the
  endpoint keeps a copy of the VarPart; before, a caller that reused its
  buffer after a cancelled `Send` changed what the retransmission sent.
- **An alarm endpoint whose DATA PDU timed out sends no further DATA PDU**:
  `Send` returns `ErrInvalidState` (the AR is to be aborted; `SendErr`
  still works). Before, the next `Send` used the next sequence number
  after a PDU the peer may never have received.
- **A refused Connect leaves the port checks as they were**: the PDev
  reset of an IOCAR's Connect is undone when the Connect is refused after
  it (an abort while the AR is built, no FrameID, no alarm endpoint).
  Before, the refused Connect erased the checks, adjustments and mismatch
  diagnoses another controller had written.
- **DCP Set of IP/Parameter must be 12 octets**: a longer block is
  refused with "set not possible" and changes nothing; before, the first
  12 octets were applied and the rest ignored.
- **Port checks no longer outlive their AR**: an IOCAR's Connect resets
  the PDPortDataCheck, PDPortDataAdjust and remote mismatch diagnoses of
  the DAP ports it takes (p-net's `pf_pdport_reset_ar`). Before, a stale
  check was reported in the next controller's ModuleDiffBlock and a stale
  NoLLDP boundary kept LLDP off. Found auditing p-net issue 2728 (the
  inverse defect: p-net reset every port at every Connect).
- **MRP port adjustments wait for an interface adjustment in progress**:
  a PDPortMrpDataAdjust is checked against the domain an adjustment
  leaves, after its rollback. Before, one written by another AR during a
  refused adjustment was checked against the refused domain and stored.
- **A refused PDInterfaceMrpDataAdjust changes nothing**: when the MRP
  entity of the new configuration does not start, the previous records,
  configuration and entity are restored. Before, the write was refused
  but its role, domain, priority and timers stayed recorded with no
  entity running. When the previous entity does not start either, the
  configuration is still restored with no entity running, and writing it
  again starts its entity; before, a write of the same configuration was
  accepted as changing nothing and no entity ran.
- **No MRP is advertised without an entity**: when neither a new MRP
  entity nor the previous one starts, the ring ports send no MRP port
  status, PDInterfaceMrpDataReal reports the role off and the domain
  check reports nothing. A PDInterfaceMrpDataCheck written while an
  adjustment replaces the entity waits for it, so a rollback no longer
  discards it.
- **The MRP domain check follows the domain**: a PDInterfaceMrpDataAdjust
  that changes the MRP domain drops the PDInterfaceMrpDataCheck of the
  old one, and the check compares the neighbor with the domain it names.
  Before, the check stayed and compared with a domain it did not name.
- **Fragments in mixed byte order are refused** (`rpc`): a fragment whose
  DRep byte order differs from the first is `ErrMalformed` (the server
  answers a REJECT); before, the body was read in the last fragment's
  order. Audit of p-net issue 2275.

### Breaking

- Behaviour only: a repeated identical `AddDiagnosis` returns nil and
  sends nothing; a changed one sends two alarms; the AlarmSpecifier of
  maintenance diagnosis alarms has no fault bits; a controller's LLDP
  neighbor table keeps the device one second longer; a `SendAlarm` may
  wait, within its context, for the AlarmAck of an earlier alarm of its
  priority whose caller gave up; a repeated `RemoveDiagnosis` returns nil
  instead of `ErrNotFound` when it delivers owed alarms; a controller that
  reconnects with a new IOCAR writes its port checks again (they are no
  longer kept from the previous AR); fragmented RPC calls in mixed byte
  order are refused; `alarm.Endpoint.Send` after a timed-out DATA PDU
  returns `ErrInvalidState`; a DCP Set of an IP/Parameter longer than 12
  octets is refused; a PDInterfaceMrpDataCheck with the domain bit is
  accepted (it was refused), and a PDInterfaceMrpDataAdjust whose timers
  are not those of the 200 or 500 ms profile is refused (they were
  ignored); a decoded MRP port status TLV is in `Frame.MRPPortStatus`, no
  longer in `Frame.Other`. An alarm without AlarmAck keeps its priority
  until its AR ends: a `SendAlarm` after it waits, within its context,
  instead of going out after the AlarmAck timer; an alarm whose caller
  gave up after `AlarmAckTimeout` returns an error matching
  `ErrTimeout` and is no longer re-sent as owed.

### Evidence

Regression tests that fail before the change: `TestDeviceLLDPTTL` (TTL 20,
want 21), `TestDiagnosisIdempotent` (a second alarm for an identical
diagnosis), `TestDiagnosisAlarmSpecifier` (specifier 0xA800 for a
maintenance-required diagnosis), `TestDiagnosisWithoutAR` (32 concurrent
identical adds recorded 32 entries), `TestDiagnosisRecordQualified` (the
qualifier dropped); `TestDiagnosisIdempotent` also checks one alarm per
removed diagnosis. `TestDiagnosisOrder` (a removal's alarm before the
addition's), `TestDiagnosisOwed` (the undelivered alarm never sent) and
`TestAlarmsSerializedToAck` (a second alarm before the first AlarmAck),
`TestAlarmOutstandingAfterCancel` (the same after a cancelled wait),
`TestRemoveDiagnosisRetry` (`ErrNotFound`, the alarm never retried) and
`TestOwedDiagnosisStaysWithItsAR` (the new AR received the old one's
alarm) fail before the change; `TestARDiagnosisStateScope` pins the
per-submodule ARDiagnosisState. `TestSendAfterTransmitFailure` and
`TestSendAfterCancelledSend` (the next alarm timed out),
`TestPDevResetOnConnect` (a stale mismatch after the Connect) and
`TestReassemblyMixedDRep` (mixed byte order reassembled) fail before
their fixes, and so do `TestSendPendingOwnsPayload` (the retransmission
sent the caller's later bytes), `TestSendAfterTimeoutIsTerminal` (a DATA
PDU sent after the timeout), `TestPDevResetUndoneOnRefusedConnect` (the
checks erased by a refused Connect) and `TestResponderSetIPLength` (a
13-octet IP parameter applied); `TestSendPendingTimeout` checks the
pending PDU is dropped after its retries. `TestMRPDomainCheck` and
`TestMRPCheckRefused` (the check refused with 0xA9) and
`TestMRPAdjustTimers` (no profile applied) fail before the MRP change,
`TestMRPAdjustRollback` (a refused write left its configuration and no
entity), `TestMRPCheckLifecycle` (the old domain's check kept),
`TestMRPCheckDuringAdjustRollback` (a concurrent check write discarded)
and `TestMRPRestoreFails` (the domain advertised with no entity) before
their fixes, `TestAdditionalTest` (mrp; the first test came 519 ms after
a LinkChange, at the default interval) before the additional test,
`TestAdditionalTestEvents` (a LinkUp while ADD_TEST was set tested at
once) and `TestProfileTestTiming` (the intervals rounded up to the
polling tick) before their fixes, and `TestMRPRestoreFails` (the same
configuration rewritten started no entity) before its fix;
`TestMRPRestoreFailsBlocked` shows the forwarding state kept, with the
controller outside the ring; `TestOwedWhileNotInData`,
`TestOutstandingDiagnosisNotOwed` and
`TestMRPPortAdjustDuringAdjustRollback` fail before their fixes;
`TestWrittenProfile` covers each field and the extreme values,
`TestMRPPortStatusTLV` the TLV against its layout, and e2e
`TestMRPRecords` the records through the controller.
After the follow-up review: `TestAlarmCancelledBeforeTransportAck` (the
transmitted alarm owed), `TestAlarmNotTransmittedGivesBackSequence` (a
gap in the sequence numbers), `TestAlarmAckLaterThanTimer` (the late
alarm owed and the next one sent first) and
`TestAlarmOutstandingTransportTimeout` fail before the change, checked
against v0.25.0 #134; `TestAlarmLateNegativeAck` pins the late refusal.
`TestPDevStaleEvalAfterConnectReset` (the old mismatch owed to the new
AR) and `TestPDevStaleEvalAfterCheckRewrite` (a stale mismatch added and
removed) fail without the generation check;
`TestMRPRecoversAfterDoubleFailure`, `TestMRPRecoveryYieldsToNewerConfig`
and `TestMRPRecoveryStopsOnPermanentFailure` fail without the recovery,
`TestMRPRecoveryStopsAtClose` and `TestMRPRoleValidatedBeforeStop` cover
Close and the prevalidation, and the `alarm` `TestStart*` tests the
Transfer. `TestAlarms` now expects the next alarm to wait for an
outstanding one. The CHK_RC LinkChange rows of IEC 62439-2 are in no
public preview; docs/research/PNET-V2-MRP.md records the evidence per
transition, and nothing changed there. The
behaviour follows p-net v2.0.0's source; it is not
tested against p-net v2.0.0, PI's test bundle or a PLC.

---

## v0.24.0

**Date:** 2026-11-24
**Previous release:** v0.23.0

## Summary

Configurable GSDML submodules can be configured and resolved:
`gsdml.NewConfiguration` makes the default configuration of a device
access point, `Plug`, `Select` and `ClearSubslot` choose modules and the
configurable submodule of each subslot, and `Resolve` returns a validated
`model.Device` with the right APIs, subslots, IO lengths and parameter
defaults. `ToModel` is unchanged: it stays the configuration without
choices and still refuses one that needs configurable submodules.

## Changes

### Added

- **`gsdml.Configuration`** (`gsdml/config.go`):
  - `NewConfiguration(doc, dapID) (*Configuration, error)`: the default
    configuration, the modules `ToModel` plugs and each configurable
    submodule in the subslots it is fixed in, else used in.
  - Inspection: `DAP() []SubmoduleOption`, `Modules() []ModuleOption`,
    `Module(slot) (string, bool)`, `Slots() []uint16`;
    `SubmoduleOption.Allows(subslot) bool`.
  - Choices: `Plug(slot, moduleID)`, `PlugIdent(slot, ident)`,
    `Unplug(slot)`, `Select(slot, subslot, submoduleID)` (slot 0 is the
    DAP), `ClearSubslot(slot, subslot)`.
  - `Resolve() (*model.Device, error)`: the model, checked by
    `model.Device.Validate`. Without configurable submodules it is
    `ToModel`'s model.
  - `SubmoduleOption`: a configurable submodule (`SubmoduleItem` or
    `PortSubmoduleItem` of the `SubmoduleList`) with its converted
    `model.Submodule`, its reference's subslot attributes, its default
    subslots and why it cannot be placed (`Err`). `ModuleOption`: a module
    reference with its module, slot attributes, `PhysicalSubslots`,
    configurable submodules and `Err`.
  - The rules: fixed submodules cannot be cleared, replaced or moved; used
    ones are the default, replaceable within `AllowedInSubslots` (without
    it, where fixed or used) and removable; `PhysicalSubslots` bound the
    configurable subslots; a subslot several references use by default
    needs a choice; a module fixed in a slot cannot be unplugged or
    replaced; each plugged module has its own choices; a module or
    submodule referenced more than once is placed by the reference that
    applies to the slot or subslot (fixes, else uses, else first allows
    it), without combining the references' attributes. The reading mirrors
    `ToModel`'s for slots and is not checked against PI's specification or
    an engineering tool (LIMITATIONS.md). Errors: ERRORS.md, GSDML
    configurations.
- **Catalog** (`gsdml/schema/catalog.json`, generated types):
  `SubmoduleList.PortSubmoduleItems`, `DeviceAccessPointItem.PhysicalSubslots`.
- **`gsdmlcorpus`**: per DAP a `config` object (the default
  configuration's outcome, with `invalid_config` for a needed choice; the
  configurable submodules and ports it plugs and has in its catalog;
  whether it is `ToModel`'s plugged configuration; the outcome of
  `PlanParameters` with Defaults on it), their totals in the summary's
  fidelity and a section in the matrix.

### Changed

- **`gsdml.SubmoduleParameters`** describes the records of a configurable
  submodule (a `SubmoduleItem` a reference of the DAP or module names)
  after the virtual ones, where it returned `ErrNotFound`.
- **`gsdml.PlanParameters`** plans the records of a resolved model's
  configurable submodules, refusing one in a subslot its reference does not
  allow or outside the `PhysicalSubslots` (`ErrInvalidConfig`), and skips a
  configurable port of the DAP as it skips a built-in one.
- **Validation of the `SubmoduleList`**: a `PortSubmoduleItem` there is
  validated (it was kept as unknown content); `PortSubmoduleItem`
  `SubslotNumber` is optional in the catalog, and `Check` reports, as
  structure errors, one missing on a built-in port (as before), one given
  on a port of the `SubmoduleList` and a `SubmoduleList` without items,
  as the reference schemas state.

### Breaking

- `gsdml.CatalogSHA256` has a new value, because the catalog changed
  (`SubmoduleList.PortSubmoduleItems`, `DeviceAccessPointItem`
  `PhysicalSubslots`, `PortSubmoduleItem` `SubslotNumber` optional). It is
  the only API change gorelease reports as incompatible (`-base=v0.23.0
  -version=v0.24.0`: valid).
- Behaviour: `SubmoduleParameters` returns the records of a configurable
  submodule where it returned `ErrNotFound`; `Check` reports a port with
  `SubslotNumber` in the `SubmoduleList` and an empty `SubmoduleList` as
  structure errors.

Consumer assessment: no direct consumer (profinetctl, profinet-interop's
`own/go-profinet`) reads `CatalogSHA256`. profinetctl calls `Check` and
`PlanParameters`; its test suite passes against this change. A document
with the new structure errors gets them in `profinetctl gsdml check`.

### Evidence

On the local corpus of 249 public GSDML files (779 device access points)
the default configuration resolves for 778: all 68 that `ToModel` refuses
for a configurable submodule (plugging 347 configurable submodules, 45 of
them ports), and 710 of the 711 it converts, each to `ToModel`'s plugged
configuration; the other one's `ToModel` model fails
`model.Device.Validate`, which `Resolve` applies. 238 of the converted DAPs
gain the catalog modules `ToModel` left out. That result stays local, like
the corpus. An e2e test connects a go-profinet controller and device built
from resolved models: two slots of one module with different submodules,
records of a configurable submodule planned, written and read back, and a
two-port device whose second port is configurable.

---

## v0.23.0

**Date:** 2026-11-24
**Previous release:** v0.22.1

## Summary

`gsdml.ToModel` no longer converts a device access point whose
configuration needs configurable submodules (`UseableSubmodules`), which
the model cannot hold: it returned a model without them. `AnalyzeModels`
reports every configurable submodule and the catalog modules `ToModel`
leaves out, with why. Parsing, validation and inspection are unchanged.

## Changes

### Changed

- **`gsdml.ToModel` and configurable submodules:**
  - **Refused:** a DAP whose own `UseableSubmodules` or those of a module
    it plugs have a reference with `FixedInSubslots` or `UsedInSubslots`
    fails with `ErrUnsupported`, naming the DAP or module and the
    submodule.
  - **Left out of the catalog:** a module only in the catalog that needs
    one; plugging it from the catalog is then not possible.
  - **Unchanged:** optional references (only `AllowedInSubslots`, even a
    single subslot) are left out of the model, as before; a
    `SubmoduleList` no reference names is not read; malformed subslot
    attributes of a reference fail with `ErrMalformed`.
- **`gsdmlcorpus`**: per DAP `configurable_submodules`,
  `required_submodules` (in the selected configuration: the DAP and its
  plugged modules), `catalog_required_submodules` (in modules only in the
  catalog) and `omitted_modules`, their totals in the summary's fidelity,
  and a row and a sentence in the matrix; an omitted module is not among
  a DAP's failures.

### Added

- **`gsdml.AnalyzeModels`**:
  - `ModelReport.ConfigurableSubmodules` and
    `ModuleReport.ConfigurableSubmodules`: the references, each a
    `SubmoduleRef` with `Required`, `ConfiguredSubslots`, `Outcome` and
    `Error`. Its outcome is `unsupported` (required), `malformed` or the
    new `OutcomeOmitted` (optional, left out), never `converted`: no
    configurable submodule is in a model.
  - `ModuleReport.Omitted`: the module is left out of `Catalog`; it does
    not block the DAP.
  - `ModelReport.OmitsSubmodules` and `OmitsModules`.

### Breaking

`ToModel` returns `ErrUnsupported` for files it converted before. On the
local corpus of 249 public GSDML files, 68 of the 779 device access
points are refused (22 for the DAP's own submodules, 46 for a plugged
module's, every one with `FixedInSubslots` or `UsedInSubslots`), and 238
of the 711 that convert have a smaller catalog. That result stays local,
like the corpus. A caller that plugs modules from `Catalog` by ident
(profinetctl's `--plug`) no longer finds an omitted module;
`AnalyzeModels` says why.

---

## v0.22.1

**Date:** 2026-11-23
**Previous release:** v0.22.0

## Summary

The GSDML corpus run (`internal/cmd/gsdmlcorpus`, `make gsdml-corpus`)
checks, for every device access point `ToModel` converts, that the model
keeps the addresses of its plugged configuration: each submodule's API,
slot, subslot and SubmoduleIdentNumber, and the record indexes of its
parameter records. No library API or behaviour changes.

## Changes

### Added

- **`gsdmlcorpus` address check**: per converted DAP an `addresses`
  object (`gsdml-corpus-result-v1`):
  - **What it compares:** the file's submodule addresses and record
    indexes, read from its attributes, against those a device built from
    the model serves (`model.Device.Each`).
  - **What it counts:** lost, extra and changed addresses; lost and extra
    record indexes; collisions (two submodules at one address, or a record
    index twice in a submodule), with up to ten samples of each kind.
  - **Summary and matrix:** the summary's fidelity totals them, and the
    matrix has an Addresses table.
  - **Not independent:** the expected side takes the slots from
    `AnalyzeModels` and, without FixedInSubslots, ToModel's subslot rule
    (docs/TESTING.md).

### Changed

- **`gsdmlcorpus` exit status**: 1 when a converted DAP's model loses,
  adds or changes an address or a record index, or when the file's
  addresses of a converted DAP cannot be read, or its report has no model. The results are still
  written. It was 0 for every finished run.

### Breaking

None. `gsdmlcorpus` is an internal command, not part of the module's API.
A script that runs `make gsdml-corpus` sees exit status 1 where the check
fails. On the local corpus of 249 public GSDML files, all 779 converted
device access points keep their 4134 submodule addresses and 801 record
indexes, with no collision. That result stays local, like the corpus.

---

## v0.22.0

**Date:** 2026-11-23
**Previous release:** v0.21.0

## Summary

Parameter records in the profile range 0xB000–0xBFFF, the record indexes
of a subslot that Wireshark's PNIO dissector classifies as "Reserved for
Profiles (subslot specific)": a model and a GSDML file may have them,
the controller writes them at Connect, the device serves and writes them,
and the Handler gets the ones the model does not have, as it gets user
records. Three IO-Link Wireless master GSDML files of the corpus (six
device access points) declare records at 0xB600, 0xB701–0xB703 and 0xB900;
`ToModel` refused them, it converts them now. The interop suite checks the
values tshark decodes from a Write of 0xB600 in API 0x4E01, against
profinet-interop v0.11.0; no independent device accepts such a record.

This is generic, API-aware transport of profile records and GSDML
parameterization with them, not an implementation of a profile: what
PROFIdrive's parameter access (0xB02E, 0xB02F, a request/response
protocol) or IO-Link defines for its records is the application's
(`Handler`). The tshark check shows the header values and that the
record's octets end the frame, not that tshark interprets them.

## Changes

### Added

- **`pnio.Index.IsSubslotProfileIndex`** (0xB000–0xBFFF) and
  **`pnio.Index.IsSubmoduleRecordIndex`** (the user range or the profile
  range: the indexes of a submodule's own records). `IsUserIndex` is
  unchanged: the two categories stay apart.

### Changed

- **`model.Device.Validate`** accepts a record in 0xB000–0xBFFF; an index
  in 0x8000–0xAFFF or 0xC000–0xFFFF is still refused, with the message
  "outside 0..0x7FFF and 0xB000..0xBFFF".
- **`gsdml.ToModel`** converts a `ParameterRecordDataItem` of the profile
  range (Length, Consts, Refs, defaults, as a user record); one of the
  other ranges above 0x7FFF is still `ErrMalformed`. `FromModel` writes
  it.
- **`gsdml.Check`**: the `record-index` warning is for a record outside
  both ranges; the record rules (`parameter-record`, ValueItems,
  TransferSequence, ...) now also check the records of the profile range,
  which they skipped.
- **Device**: a model record of the profile range is served by a read
  and written like a user record (ReadOnly refuses, Length is checked, the
  Handler is told with `Modeled`); a read or write of an index of the
  range the model lacks goes to the Handler. Records in other ranges and
  the device's own records (I&M, identification, diagnosis, ...) behave as
  before.
- The GSDML corpus run counts a converted DAP with a record of the
  profile range under "converted" in its fidelity table.

### Breaking

Consumer assessment: a model or a GSDML file without records in
0xB000–0xBFFF, and a Handler that ignores those indexes, see no change.

- **`device.Handler.WriteRecord`** is called for a write of an index in
  0xB000–0xBFFF that is not a model record; the device answered it
  "invalid index" without calling the Handler. `NopHandler` still answers
  "invalid index". A Handler that accepts every write it gets now also
  accepts those.
- **Accepted input**: a model with a record in 0xB000–0xBFFF, which
  `Validate` refused, is valid, and a GSDML file with one, which `ToModel`
  refused as malformed, converts: its records are written at Connect.
- **`gsdml.Check`** of such a file has no `record-index` warning, and
  may have record errors it did not report (the rules ran only on user
  records).

---

## v0.21.0

**Date:** 2026-11-23
**Previous release:** v0.20.0

## Summary

APIData (index 0xF821), the record that lists the APIs of a device: a
codec, the device's answer and `RecordClient.ReadAPIData`. A tool can now
find a device's APIs before it reads RealIdentificationData (0xF000) for
each. The interop suite checks p-net's answer and the APIs tshark decodes
from the block, against profinet-interop v0.10.0.

## Changes

### Added

- **`pnio.APIData`**, `Append` and **`pnio.DecodeAPIData`**: block
  0x001A, version 1.0 (NumberOfAPIs, then one Unsigned32 API each), as
  Wireshark's PNIO dissector reads it and p-net answers it. Another block
  type or a truncated or longer body is `ErrMalformed`, another version
  `ErrUnsupported`. A fuzz seed in `FuzzBlocks` and golden vectors (p-net's
  answer and a two-API block).
- **`controller.RecordClient.ReadAPIData`**: reads 0xF821 within an AR or,
  with a nil AR UUID, implicitly.
- `BlockAPIData.String()` is `APIData`.

### Changed

- The device answers a read of 0xF821, within an AR or implicitly, with
  its APIs in ascending order, API 0 first; before, the index was the
  application's (`Handler`), which answered "invalid index" by default.
- Interop: `TestPnetController` reads APIData from p-net outside and
  inside the AR; `TestCodecDecoders` adds an APIData read response with
  APIs 0 and 0x4E01 to `codecs.pcap` and checks the values tshark decodes
  (profinet-interop v0.10.0, contract 1.4, `fields`). `INTEROP_REF` is
  v0.10.0.

### Breaking

Consumer assessment: the API changes are additions. One behaviour
changes: a `device.Handler` that served index 0xF821 itself is no longer
called for it; the device answers with the model's APIs. No otfabric
consumer serves 0xF821 (profinetctl does not run a device).

---

## v0.20.0

**Date:** 2026-11-23
**Previous release:** v0.19.0

## Summary

A submodule carries its API (application process identifier), and the
controller and the device address it by (API, slot, subslot) on the wire.
API 0 stays the default: a model without APIs behaves as before. A model
converted from GSDML keeps the `VirtualSubmoduleItem` `API`, which
`ToModel` dropped before.

## Changes

### Added

- **`model.Submodule.API`** (JSON `api`, left out for API 0) and
  **`model.Device.APIs`**.
- **`controller.RecordClient.ReadSubmoduleDiagnosis`**: the diagnosis of a
  submodule of any API (`ReadDiagnosis` reads a subslot at API 0).

### Changed

- `model.Device.Expected` puts one API entry per API of a slot in the
  slot's ExpectedSubmoduleBlockReq; `RealIdentification` groups the slots
  by API, in API order.
- The controller lists each IO data object in the IOCRs under its
  submodule's API and writes `DeviceConfig.Parameters` (and
  `Reparameterize`) at the API of the model's submodule in their slot and
  subslot. A ModuleDiffBlock that reports a module missing in one API no
  longer drops the module's submodules of other APIs.
- The device routes records by (API, slot, subslot): a request for a
  submodule in another API than its own, or in an API it has no submodule
  of, is answered with "invalid area/API". Slot- and subslot-level
  identification and diagnosis reads return the header's API only,
  API-level reads (0xF000, 0xF00A–0xF00C) the header's API; AR- and
  device-level reads are unchanged. The ModuleDiffBlock compares the API;
  DiagnosisData and alarms carry the submodule's API.
- `gsdml.ToModel` reads `VirtualSubmoduleItem` `API`; an API that is no
  Unsigned32 is now `ErrMalformed`, a DAP submodule of an API other than
  0 `ErrUnsupported`. `FromModel` writes the API of a submodule other than
  API 0. On the local corpus of public GSDML files the same 773 device
  access points convert as with v0.19.0; the 115 of them with a submodule
  of another API in their plugged configuration now keep it.
- `model.Device.Validate` refuses a DAP submodule of an API other than 0.
- `gsdmlcorpus`: a converted DAP's `model_apis` and the summary's
  `api_mismatch` (converted DAPs whose model's APIs are not those of their
  plugged configuration).

### Breaking

Consumer assessment: gorelease (base v0.19.0) reports only additions
(`Submodule.API`, `Device.APIs`, `ReadSubmoduleDiagnosis`); the changes
are in behaviour and affect only models
and files with an API other than 0. profinetctl builds its models with
`ToModel` and so sends the file's APIs once it moves to this version; its
device view reads index 0xF000 at API 0 and so lists the API 0 submodules
only (LIMITATIONS.md).

- A controller configured from a GSDML file with a submodule of an API
  other than 0 now sends that API in the Connect request and the record
  headers; with v0.19.0 it sent API 0.
- A go-profinet device answers 0xF000 (RealIdentificationData for one API)
  and the API-level diagnosis indices with the header's API only. For a
  model of API 0 alone the answers are those of v0.19.0.
- No independent peer with an API other than 0 is in the interop matrix;
  tshark and scapy decode such frames (LIMITATIONS.md, APIs).

---

## v0.19.0

**Date:** 2026-11-23
**Previous release:** v0.18.0

## Summary

`gsdml.AnalyzeModels` reports, for every device access point of a
document, whether `ToModel` converts it and, when not, why: the outcome of
the DAP's own content and of each module it can use. `ToModel` is
unchanged.

## Changes

### Added

- **`gsdml.AnalyzeModels`**, **`ModelReport`**, **`ModuleReport`** and
  **`Outcome`** (`converted`, `malformed`, `unsupported`,
  `resource_exhausted`). A report's `Outcome`, `Err` and `Model` are
  always `ToModel`'s, the model only for a DAP that converts; no partial
  model is returned. `Blocked` flags a DAP with a module reference or
  module that does not convert, without replacing its outcome. Each
  reference has its own status (`ReferenceOutcome`: no such module, slot
  attributes that do not parse) apart from that of the module it names
  (`ModuleOutcome`, converted on its own), its `ConfiguredSlots`
  (requested positions, the model's slots only for a converted DAP) and
  `RecordOctets`, so a DAP refused for the aggregate
  `MaxModelRecordOctets` limit shows every module as converted next to
  the DAP's `resource_exhausted`. A nil document, or one without device
  access points, is `ErrMalformed`. Reports have JSON tags; the errors
  and the model are not marshalled.

### Changed

- `gsdml.ToModel` is split into the conversion of the DAP's own content
  and that of its modules, which `AnalyzeModels` reuses. Its results and
  errors are unchanged.
- docs/FEATURE-STATUS.md: the status header and versions table name
  v0.18.0; the interop evidence keeps the versions it was measured on.

---

## v0.18.0

**Date:** 2026-11-22
**Previous release:** v0.17.0

## Summary

`gsdml.Check` of a document runs the parameter record rules on every
record of every device access point and module, so `Check`, `Validate`
and `CheckBytes` report what `ParameterRecord.Check` and `PlanParameters`
already found per record.

## Changes

### Added

- **`gsdml.RuleParameterRecord`** (`parameter-record`): a record of the
  document that `SubmoduleParameters`, and so `ToModel`, refuses: a
  DefaultValue that does not encode, a field or Const outside the record,
  a malformed attribute. An error; a field without a verified encoding is
  the unvalidated `parameter-encoding` issue instead.

### Changed

- `gsdml.Check` (and `Validate`, `CheckBytes`) reports, for every record,
  the issues of `ParameterRecord.Check` (`parameter-layout`,
  `parameter-overlap`, `parameter-default`, `parameter-allowed-values`,
  `parameter-encoding`) and the `transfer-sequence` rule of
  `PlanParameters`, at the record's path in the document. **`Validate` now
  fails** on their errors: Consts that share octets, a ValueItemTarget that
  names no ValueItem, a DefaultValue that does not encode, TransferSequence
  values that are not 1 to N. Before, such a file was valid and failed only
  in `ToModel`, `SubmoduleParameters` or a plan. Loading a file
  (`Parse`, `ToModel`) is unchanged. A record outside the user index range
  stays a `record-index` warning only.

---

## v0.17.0

**Date:** 2026-11-22
**Previous release:** v0.16.0

## Summary

A parameterization plan: given a GSDML file, a model of the plugged
modules and chosen values, `gsdml.PlanParameters` builds the parameter
records to write, checked against the file's slot rules and ordered by
TransferSequence, without writing anything.

The rules from ISO 15745-4:2003/Amd 1:2006, Annex D are as the
maintainer's review states them; the amendment is not in this repository.
Siemens, "Creating a Device Description (GSD) file for PROFINET devices —
Getting Started", 02/2024, A5E51228963-AC, states two of them as well:
Consts must not overlap (§15.1), and a Ref's values are given by its
ValueItemTarget and AllowedValues, or else only by its DataType (§15.2).

## Changes

### Added

- **`gsdml.PlanParameters(doc, m, opts)`** returns a `ParameterPlan`:
  `Writes` in write order and `Issues`.
  - Checks the model against the file: the DAP, `UseableModules`,
    `PhysicalSlots`, `AllowedInSlots`, and every plugged submodule.
  - Writes the records `PlanOptions.Values` sets (fields by ID or name),
    or with `Defaults` every record; a defaults-only record with a field
    without a verified encoding is left out and reported.
  - Refuses a written record with a `Check` error; reports warnings and
    unvalidated issues for the caller to decide on.
  - Orders a submodule's records by ascending TransferSequence, which
    must be 1 to N (ISO 15745-4:2003/Amd 1:2006, Annex D, Table D.28), then those of 0 in file order; submodules in
    slot and subslot order. `AllowSequenceErrors` writes a sequence with
    gaps or repeats instead of refusing it.
- **`gsdml.RecordWrite`** has the fields of `controller.Parameter`:
  `controller.Parameter(w.Write)` converts a planned write.
- Rules `transfer-sequence` and `parameter-plan`
  (`RuleTransferSequence`, `RuleParameterPlan`).

- **The plan writes only what the file authorizes:** the model must be of
  the file's device (VendorID, DeviceID), values may set only fields that
  are `Changeable` (Table D.31), and a field set twice, by its ID and its
  name, is refused instead of one value winning by map order.

### Changed

- Without `AllowedValues`, a field's ValueItem gives its permitted
  values: `Set` refuses another one with `ErrInvalidConfig` (Table D.31).
  `Check` reports an `AllowedValues` that is not a subset of the
  ValueItem's values, and a ValueItem value that is no value of the
  field's DataType, as errors; a default outside the ValueItem's values as
  a warning.
- Each ValueItem value is checked with the field's own encoder, so its
  DataType and width: 300 is no value of an Unsigned8, -1 none of an
  unsigned field, 2 none of a one-bit field (a `Check` error).
- **`ParameterField.ValueItem`** keeps the ValueItemTarget, and
  **`ValueItemMissing`** says it names no ValueItem of the file. Such a
  field's permitted values are not known: `Set` refuses every value with
  `ErrMalformed`, `Check` reports an error and `PlanParameters` refuses
  the record, where before the field took any value of its DataType.
- Two Consts that share octets are an error of `Check` (D.4.7.3), no
  longer a warning.
- `ParameterRecord.Check` no longer warns about a field over a Const:
  ISO 15745-4:2003/Amd 1:2006, Annex D, D.4.7.4 allows it and gives the
  Ref precedence, as `ToModel` and `Encode` already write it. Two fields,
  or two Consts, that share bits are still a warning.

---

## v0.16.0

**Date:** 2026-11-22
**Previous release:** v0.15.0

## Summary

The parameter records of v0.15.0 hardened before a parameterization plan
and profinetctl build on them: a described field is plain data that
encodes as it reads, also after a JSON round trip; records are checked as
a whole (layout, overlaps, defaults against AllowedValues); `Encode`
builds from the fields as they are; fields are found by ID or name and set
from Go values.

## Changes

### Added

- **`ParameterRecord.Check()`** reports what makes a record unfit to
  build records from, as `[]gsdml.Issue` with the new rules
  `parameter-layout`, `parameter-overlap`, `parameter-default`,
  `parameter-allowed-values` and `parameter-encoding`
  (`RuleParameter*`). Fields that share bits, with each other or with a
  Const, are a warning: whether the GSDML specification allows them is
  not known (LIMITATIONS.md).
- **`ParameterRecord.Field(key)`** finds a field by ID, or by a name only
  one field has; an ID or a name two fields have is `ErrInvalidConfig`.
- **Typed setters** `SetUint`, `SetInt`, `SetFloat`, `SetBool`,
  `SetString` and `SetBytes` write a Go value as `Set` writes its lexical
  form, and refuse a field of another DataType with `ErrInvalidConfig`.

### Fixed

- `Set` and `Encode` of a `ParameterRecord` read back from JSON
  dereferenced a nil pointer: a field kept the GSDML Ref it was described
  from in an unexported field, which JSON drops. A field is now encoded
  from its exported fields only.
- `Set` accepted a value that matched an early value of an AllowedValues
  whose later values were malformed. The whole list is parsed first.

### Breaking

Consumer assessment: v0.15.0, which added these types, was released the
same day; no otfabric consumer uses them yet (profinetctl and
profinet-interop do not call `SubmoduleParameters`). gorelease reports no
incompatible API change; the changes are in behaviour:

- `Set` writes a field where its exported `ByteOffset`, `BitOffset`,
  `BitLength`, `Length` and `DataType` say, rather than where the file's
  Ref said; a field whose Length or bits do not agree with its DataType
  is refused with `ErrInvalidConfig`. `Encodable` is reported only.
- An AllowedValues is read in the form of the schemas' pattern only: a
  hexadecimal, fractional or `+`-signed value, or a separator other than
  one space, is `ErrMalformed`; an exponent beyond ±400 or more than 4096
  values is `ErrUnsupported`.
- A float is compared with AllowedValues at the precision of its
  DataType: a Float32 value that rounds onto a bound (1.50000001 onto 1.5)
  is accepted; a mantissa of more than 128 digits is `ErrUnsupported`.
- `Encode` builds the record from `Consts` and `Fields` as they are, not
  from `Default`, which is now a snapshot that `Check` compares; a field
  without a verified encoding is `ErrUnsupported` whether or not the
  snapshot is nil. It refuses values for two fields that share bits, a
  Const outside the record and a field Default that does not encode
  (`ErrInvalidConfig`).

---

## v0.15.0

**Date:** 2026-11-22
**Previous release:** v0.14.1

## Summary

GSDML parameter records described field by field, and built from chosen
values: the first part of the GSDML-aware parameterization. Nothing writes
records on its own; a controller still writes the records of
`DeviceConfig.Parameters`.

## Changes

### Added

- **`gsdml.SubmoduleParameters(doc, dapID, moduleIdent, submoduleIdent)`**
  describes the parameter records of a submodule, the ones `ToModel`
  converts, as `[]gsdml.ParameterRecord`.
  - Per record: index, name, length, TransferSequence, Consts, and the
    default octets `ToModel` builds (nil when a field has no verified
    encoding).
  - Per field (`ParameterField`): name, DataType, byte offset, bit offset
    and bit length, size, DefaultValue and AllowedValues as written,
    Changeable and Visible, the texts of its ValueItem, and whether it can
    be encoded. Absent BitOffset, BitLength, Changeable and Visible take
    the defaults of PI's schemas V1.0 to V2.46: 0, 1, true, true.
- **`ParameterRecord.Set(rec, field, value)`** writes one field into a
  record, and **`Encode(values)`** builds a record from its default.
  - The encoder is the one `ToModel` uses for defaults; the other octets
    and bits are kept.
  - A value that does not fit, or is outside AllowedValues, fails with
    `ErrInvalidConfig` and leaves the record unchanged.
  - A record with a field that has no verified encoding is refused with
    `ErrUnsupported` rather than built without it.

### Changed

- The errors of a Ref default that does not parse name the value rather
  than the default where the value is not one, and are clipped to 256
  characters like the package's other messages. The error identities are
  unchanged.

---

## v0.14.1

**Date:** 2026-11-22
**Previous release:** v0.14.0

## Summary

`gsdml.FromModel` writes files the schemas accept for parameter records
without a default value.

## Changes

### Fixed

- **`gsdml.FromModel`**: a parameter record without a default value is
  now written with a `Const` of zeros. Before, its
  `ParameterRecordDataItem` had no `Const`.
  - From V2.31 the schemas require a `Const` or a `Ref` there. The file
    `FromModel` writes by default names V2.35, so it was not valid
    against its own schema: `gsdml.CheckBytes`, profinetctl's
    `gsdml validate` and xmllint reported it.
  - The value is unchanged. `model.Record` defines a missing default as
    zeros, and `ToModel` reads a record without a `Const` as zeros too.
- **`gsdml.FromModel`**: a parameter record of no octets is refused with
  `ErrUnsupported` when generating for V2.31 or later. Those versions
  have no valid form for it, because a `Const` holds at least one octet
  of the record. Earlier versions still write it without a `Const`.

---

## v0.14.0

**Date:** 2026-11-22
**Previous release:** v0.13.0

## Summary

A complete Go model of every GSDML schema version from V1.0 to V2.46,
generated from the maintainers' licensed copy of the GSDML schemas:
typed structs, reflection-free decoders and encoders, and a validator
that checks a file against the schema of its own version with no schema
at run time (`gsdml/typed`, `gsdml/versions/v100` to `v246`).
`gsdml.CheckBytes` and `ValidateBytes` use it. The validator agrees with
libxml2's xmllint on every file and mutant of the differential test, with
no allowlist; it is not PI's checker. Also: DataType legality for all 18
versions, and a registry of the schema files. API: additive. `Check` and
`Validate` on a `*Document` fail on nothing new.

### Added

- **The GSDML schema model** (docs/research/GSDML-CODEGEN.md,
  docs/CODEGEN.md#the-generated-schema-model).
  - `gsdml/typed`: 828 structs for the complex types of the 18 schema
    versions, deduplicated across versions (a type that changes gets a
    new struct named after the first version of the variant,
    `ModuleItemT_V231`), with typed fields and `…OrDefault` accessors for
    schema defaults; `DetectVersion`, `Versions`, `Validate`,
    `ValidateVersion`, `Parse`, `ParseVersion`, `Decode`, `DecodeVersion`,
    `Document[T]` (`Marshal`, `Encode`, `Validate`), `ParseNode` and
    `Node`; `*SchemaError` (issues with line and path; matches
    `ErrMalformed`) and `ErrUnknownVersion`.
  - `gsdml/versions/v100` … `v246`: each version's names as aliases of
    the shared structs, its enumeration constants, `Parse`, `Decode`,
    `Validate`.
  - Validation: content models as deterministic automata, every facet of
    every simple type in its value space, defaults and fixed values,
    substitution groups, wildcards (strict, lax, skip), and the schemas'
    key, keyref and unique constraints in their scopes.
  - Generated by `internal/cmd/gsdmlc` (`make gsdml-generate`) from the
    private schema repository; the generated files are committed, so
    building and testing need no schemas. `docs/GSDML-TYPED.md`, also
    generated, lists inventory, deduplication and evolution per version.
  - A program links only what it calls: importing `gsdml` without
    `CheckBytes` adds 34 KB; validation of all versions about 1 MB; one
    version's decoders (a `versions/vNNN` package) about 1 MB more.
- **`gsdml.CheckBytes` and `gsdml.ValidateBytes`** validate a file's
  octets against the schema of the version it names, instead of the
  catalog's version-independent structure and reference rules, and apply
  the semantic rules of `Check`. Their schema issues have the new rule
  `RuleSchema` and a line (`Issue.Line`, new). They accept the older
  documents `Validate` rejects for requirements their version does not
  have, IDs unique only in their scope, a `ChannelDiagList` choice, and
  empty required attributes (the known findings of the differential
  test); they reject what the schema rejects that the catalog does not
  check. A file that names no version, or V2.5x, is checked against the
  catalog, with an unvalidated `schema` issue.
- **`examples/gsdmltyped`**: validation against the file's version, the
  typed structs, a change the schema forbids.
- **Tests:** the differential test of `gsdml/typed` against xmllint
  (fixtures against all versions, 29 hand-written mutants, 24 seeded
  mutants per input, re-encodings); `ValidateBytes` must agree with
  xmllint on every file of the `gsdml` differential; samples of every
  struct; golden encodings; three fuzz targets (`FuzzParseNode`,
  `FuzzValidate`, `FuzzDecode`); `make gsdml-schemas-check` also checks
  that the committed generated files equal what the schemas generate.

- **Legality for every version up to V2.46.** `gsdml.DataTypeLegality`
  now has exact sets for V1.0, V2.0, V2.1, V2.2, V2.25, V2.3, V2.31 to
  V2.35, V2.4 and V2.41 to V2.46 (it had V1.0 to V2.2 and V2.35). The
  sets come from the schemas as TIA Portal V21 installs them; the five
  earlier versions' enumerations are unchanged.
  - A V2.25 to V2.46 document no longer gets the unvalidated
    `datatype-context` issue "schema version … was not audited"; a value
    its version forbids in an IO DataItem or parameter Ref is now a
    warning. Versions after V2.46 stay unverified.
- **Four V2.46 DataTypes:** `DataTypeUnsigned16PlusUnsigned8`,
  `DataTypeInteger16PlusUnsigned8`, `DataTypeUnsigned32PlusUnsigned8` and
  `DataTypeInteger32PlusUnsigned8`, legal in IO data only. They have no
  size (`DataItemSize` returns `ErrUnsupported`): no source the package has
  defines their layout.
- **Schema registry.** `gengsdml -registry DIR` lists every GSDML version
  of a schema directory with its files, sizes, SHA-256, namespaces,
  revision dates and imports, ordered by GSDML number (2.35 before 2.4).
  The result for the reference schemas is
  `gsdml/schema/xsd-registry.json`. `gengsdml -audit` takes a directory.
- **Reference schemas.** `make gsdml-schemas` fetches the private
  otfabric/profinet-gsdml-schema at a pinned commit, `make
  gsdml-schemas-verify` checks it (checksums, well-formedness, every
  DeviceProfile compiles under `xmllint --nonet`). Both need access to the
  private repository and are not part of `make check`.
- **Differential test.** `make gsdml-differential` validates every
  fixture, and a local corpus (`GSDML_CORPUS`), with xmllint and with
  `Validate`, and fails on a difference that
  `gsdml/testdata/xsd-differential.json` does not explain by a known
  finding. `make gsdml-schemas-check` runs it with the schema
  verification and the check of the committed registry and audit; the
  GSDML schemas workflow runs that on pull requests and weekly, with
  `OTFABRIC_READ_TOKEN` (it skips with a notice where there are no
  secrets).

### Fixed

- **IDs and ID references are `xsd:token`,** as in every GSDML schema
  version: `Validate` accepts `"DAP 1"`, `"DIM IO"` and other IDs with
  spaces, and compares IDs, references and text IDs after collapsing
  white space (`"A  B"` and `"A B"` are the same ID, a duplicate if both
  are declared). `SoftwareRelease` takes the same rule (`"V 11.7.0"`).
  `ToModel` and `Document.Text` resolve references the same way. Of 125
  public vendor files the schema accepts, `Validate` used to reject 118
  and rejects 114: the rest are known findings, listed in
  docs/research/GSDML-SCHEMA-PROPOSAL.md.
- **`ToModel` takes an absent `InterfaceSubmoduleItem/@SubslotNumber` as
  32768,** the default of every schema version from V2.1 (V2.0 fixes it
  at 32768). It refused such a document with `ErrMalformed`. An empty
  attribute is still refused.

### Breaking

- `gsdml.CatalogSHA256` changes with the catalog (as in v0.13.0, a
  consumer that compares it with a stored value sees a new one). The
  only API change gorelease reports as incompatible; consumers that do
  not store the hash are not affected. No otfabric consumer compares it
  (profinetctl and profinet-interop build against the gsdml package
  without it).

### Corrected documentation

- LIMITATIONS.md states that `gsdml.Check`'s reference rule misses IDs in
  elements the catalog does not model (one schema-valid V2.45 vendor file
  has 255 references it reports as unresolved); `CheckBytes` uses the
  schema's keyrefs instead. `Check` itself is unchanged.
- LIMITATIONS.md and docs/PI-MEMBERSHIP.md no longer say the catalog has
  "0 differences against v2.35": `gengsdml -xsd` reports 56 schema
  defaults it does not record. They now also state which schema-valid
  files `Validate` still rejects, and why
  (docs/research/GSDML-SCHEMA-PROPOSAL.md).

---

## v0.13.0

**Date:** 2026-11-22
**Previous release:** v0.12.0

## Summary

Binary codecs of the data types with an embedded status, and GSDML DataType
legality by schema version and context, taken from an audit of five schema
versions. API: additive. `Check` reports more, but `Validate` fails on
nothing new.

### Added

- pnio: `ValueStatus` (B, S, U, G) and the binary codecs of Unsigned8_S,
  Unsigned16_S, Integer16_S and OctetString_S (`EncodeUnsigned8S`,
  `DecodeUnsigned8S`, `EncodeUnsigned16S`, `DecodeUnsigned16S`,
  `EncodeInteger16S`, `DecodeInteger16S`, `EncodeOctetStringS`,
  `DecodeOctetStringS`), from IEC 61158-5-10:2023 5.3.1.6.8–5.3.1.6.10 and
  5.3.2.2. A value out of range or a status above 3 is refused with
  `ErrInvalidConfig`, not masked; an OctetString_S that is no multiple of
  three octets is `ErrMalformed`, one of more than 65535 octets
  `ErrResourceExhausted`. `gsdml.ToModel` still refuses these types as Ref
  defaults: how GSDML writes their value and status is not established.
- **Legality.** `gsdml.DataTypeLegality(version, context, DataType)` answers
  allowed, forbidden or unverified, together with `DataTypeContext` (`io`,
  `parameter`, `unitDiag`, `extChannel`, `processAlarm`), `Legality` and
  `DataTypeLegalityVersions`.
  - Only V1.0, V2.0, V2.1, V2.2 and V2.35 are decided, each by its exact
    set. Every other version is unverified, and nothing is inferred
    between versions.
  - The sets come from third-party copies of the schemas
    (docs/research/GSDML-XSD-AUDIT.md).
- **New Check rule `datatype-context`.**
  - An IO DataItem or parameter Ref whose DataType the audited schema of
    the document's version forbids there is a warning.
  - A document of an unaudited version, or with no version, gets one
    unvalidated issue, so most current documents (V2.4x) now report one
    more unvalidated issue.
- **New DataType constants.** `DataTypeUnicodeString8`, `DataType61131STRING`
  and `DataType61131WSTRING` (V2.35).
  - `Validate` now accepts them; it used to refuse them as unknown values.
  - They have no size, so `ToModel` refuses a submodule or record that uses
    one with `ErrUnsupported`.
- **Schema audit tooling.** `gengsdml -audit` and
  `scripts/gsdml-xsd-audit.sh` audit locally supplied schemas, following
  includes, and write a reproducible JSON report (docs/CODEGEN.md).

### Breaking

Consumer assessment: no direct consumer (profinetctl, profinet-interop's
`own/go-profinet`) reads `CatalogSHA256` or `DataTypes`. profinetctl's
`gsdml check` counts unvalidated issues, so its counts grow by one for a
document of an unaudited version. Its test suite passes against this
release.

- `gsdml.CatalogSHA256` has a new value, and `gsdml.DataTypes` has three
  more entries, because the catalog changed (gorelease reports the value
  change as incompatible).
- `gsdml.Check` reports a new `datatype-context` issue: a warning for a
  forbidden DataType and one unvalidated issue for a document of an
  unaudited version. `Validate` fails on nothing new.

---

## v0.12.0

**Date:** 2026-11-21
**Previous release:** v0.11.0

GSDML input hardening (work packages A1 to A7 of the interoperability
and compliance plan) and a system-redundancy ordering fix. `gsdml.ToModel` no longer turns a malformed, empty or
unsupported value into a default without an error. API: additive only
(`UnmarshalXML` on generated GSDML types); several conversions that used
to succeed now fail, listed under Breaking.

### Breaking

Every item is a behaviour change of `gsdml`. Consumer assessment for all
of them: profinet-interop ships no GSDML file and sets no DefaultValue;
`gsdml.Generate` (profinetctl's `gsdml generate`) writes no Ref, no DOCTYPE
and no empty attribute; profinetctl's `--gsdml` loading and `gsdml
inspect` report the new errors (its invalid-GSDML error) where they used
to go on with a model missing the value; `Validate` already reported
every lexically malformed value except where noted.

- Integer and bit Ref DefaultValues are decimal, with an optional sign,
  or 0x hexadecimal (A1). Go's literal syntax was used, so `"010"` was
  octal 8 and `"0b101"`, `"0o7"` and `"1_0"` were accepted. Now `"010"`
  is ten, as in xsd:integer, and the other forms fail with
  `ErrMalformed`. Decimal values without leading zeros and 0x values give
  the same records as before. `Validate` does not check DefaultValue
  (type string).
- `LLDP_NoD_Supported` and `DCP_HelloSupported` that are present but not
  true, false, 1 or 0 fail with `ErrMalformed` (A3); they became false.
- An optional attribute of a type other than string that a document
  gives as `""` is no longer taken for an absent one (A4). `Validate`
  reports it when its type does not admit the empty string (`attribute
  BitLength: empty, not a Unsigned8`; newly reported), and `ToModel`
  gives a `BitLength=""` or `BitOffset=""` no default and refuses an
  empty Boolean capability. Documents built in Go are unaffected: an
  empty field there is absent.
- `ObjectUUID_LocalIndex`, `MinDeviceInterval`, `NumberOfAR`,
  `ReductionRatio`, `FixedInSlots`, `UsedInSlots`, `AllowedInSlots` and
  `FixedInSubslots` that are present but no number or ValueList, or
  empty, fail with `ErrMalformed`; a list of more than 64 reduction ratios
  or fixed subslots fails with `ErrResourceExhausted`, which `Validate`
  does not report (A5). Absent attributes keep their defaults;
  `NumberOfAR="0"` keeps one AR; more than one allowed slot still leaves a
  module unplugged.
- `Parse` refuses a document type declaration with an internal subset
  (`<!DOCTYPE x [ … ]>`) with `ErrUnsupported` (A7): XML 1.0 section 5.1
  has even a non-validating processor apply the attribute defaults and
  entities it declares, and encoding/xml ignores them, so such a document
  read differently here. A declaration without one is still ignored, and
  no DTD is fetched. `Validate` cannot report this (the document does not
  parse).
- A VisibleString, UTF8String or OctetString Ref DefaultValue longer than
  its Length fails with `ErrMalformed` (A2); it was cut to Length. A
  shorter one now zeroes the rest of its field, also over octets a Const
  wrote there, which it used to leave; and a string default keeps its
  leading and trailing white space, which was trimmed. A UTF-8 value
  counts its encoded octets. `Validate` does not check DefaultValue.
- A Boolean Ref DefaultValue is true, false, 1 or 0 and writes 0x00 or
  0x01 (A6). It was read as an Unsigned8: `"true"` failed, and now
  converts; `"2"` wrote 0x02, and now fails with `ErrMalformed`. A Ref of a DataType whose
  DefaultValue encoding is not verified fails with `ErrUnsupported`: the
  `_S` types, the composite, date and time types, the PROFIdrive types
  (`N2`, `V2`, …) and F_MessageTrailer4Byte/5Byte. They were written as an
  unsigned number. No GSDML file of profinet-interop or profinetctl has
  such a Ref.

### Added

- gsdml: the generated types of the 29 elements with optional typed
  attributes implement `xml.Unmarshaler`, recording which of those
  attributes a document gave as `""` (docs/CODEGEN.md).

### Fixed

- gsdml: a leading-zero integer DefaultValue (`"010"`) wrote the octal
  value into the parameter record the controller writes to the device at
  start-up, without an error.
- gsdml: an over-long string or octet Ref default was cut short without
  an error, so the device started with a value other than the one the
  document gives; a short one left a Const's octets after it.
- gsdml: an `Integer16_S` Ref default could not be negative and ignored
  the type's status bits, and a `TimeStamp` or `Float64+Status8` default
  was written as a 64-bit number with the remaining octets zero; such a
  record now fails rather than reaching the device wrong.
- gsdml: `ToModel` discarded the parse errors of the optional numbers and
  value lists above, so a `MinDeviceInterval="32ms"` gave a model with a
  MinDeviceInterval of 0, and a `device` run from it applied no lower
  bound to the IOCR cycle.
- gsdml: an attribute given as `""` took the default of an absent one
  (Ref `BitLength=""` became 1, an empty Boolean capability false) and
  passed `Validate`, which skipped every empty attribute.
- gsdml: `ToModel` turned an invalid `LLDP_NoD_Supported` or
  `DCP_HelloSupported` (`"yes"`, `"TRUE"`) into false, so a caller that
  skipped `Validate` got a model without LLDP or DCP Hello.
- device: a closing IOCARSR left the AR table (`ARs`) before its AR set
  (`SystemRedundancy`), in two separate steps, so a caller could see the
  AR gone from `ARs` and still in its set. Both now change in one step
  under the device lock (`TestSRSetLeavesWithAR`).
- Tests: the GSDML allocation budgets take the fewest octets of five runs
  (under `-race`, `sync.Pool` drops items at random); `TestSRPrimaryLeaves`
  waits for the no-primary time to grow (a coarse monotonic clock on
  Windows read 0); `TestCaptureReplayAlarms` reads the AR table once per
  round (an index panic when the AR left between two reads).

---

## v0.11.0

**Date:** 2026-11-21
**Previous release:** v0.10.0

Fixes for three reports by @mprotogerakis. API: four fields added to
`device.ARInfo`; the device's ModuleDiffBlock changes behaviour.

### Breaking

- `gsdml.CatalogSHA256` has a new value, because the catalog now records
  the Ref BitOffset and BitLength defaults. gorelease reports a changed
  constant as incompatible. Consumer assessment: no dependant
  (profinetctl, profinet-interop's own/go-profinet adapter) refers to the
  constant; code that compares it with a stored value must store the new
  one.
- Behaviour: an IO controller connecting to `device` gets no
  ModuleDiffBlock for a matching configuration, where it got every
  submodule as ApplicationReadyPending (see Changed). Consumer assessment:
  go-profinet's own controller treats both alike (`ModuleDiff()` is now
  nil for a matching device, as against p-net); profinetctl's mismatch
  warning ignores ARInfo and is unchanged, and the `module_diff` of its
  `ar` output no longer lists those submodules of a go-profinet device;
  pnio-rs and profinet-py as controllers against the device pass in the
  interop suite.

### Changed

- device: the ModuleDiffBlock of the Connect response and of the ModuleDiff
  record (0xE002) no longer lists every matching submodule as
  ApplicationReadyPending. A matching submodule the AR owns is Own and is
  listed only when it has a diagnosis, with the Fault, MaintenanceRequired
  or MaintenanceDemanded bit of its SubmoduleState, as p-net reports it
  (`pf_cmdev_generate_module_diff`); a matching configuration has no
  ModuleDiffBlock. A soft-PLC IO controller skipped every parameter write
  between Connect and PrmEnd on the ApplicationReadyPending submodules, so
  the parameters of its project never reached `Handler.WriteRecord`
  ([#72](https://github.com/otfabric/go-profinet/issues/72)). Wrong,
  missing and locked submodules are reported as before.

### Added

- device: `ARInfo.SendClockFactor`, `ReductionRatio`, `WatchdogFactor` and
  `DataHoldFactor`, from the output IOCR of the Connect (zero for an
  IOSAR), so an application can say how long a gap the controller asked
  the device to accept when an AR ends with "consumer data hold timer
  expired" ([#73](https://github.com/otfabric/go-profinet/issues/73)).
  `CycleNanos` is documented as the input IOCR's cycle.
- gsdml: optional attributes can carry a default in the catalog
  (`name:type=value`); the generated reference (SCHEMA.md) shows it and
  `gengsdml -xsd DIR` compares it with the XSDs' `default`.

### Fixed

- gsdml: a `DataType="BitArea"` Ref without `BitLength` made `ToModel`
  fail for every submodule with such a record ("malformed: bit Ref at
  5.0"), so no module of the file could be used. An absent BitLength is
  now 1 and an absent BitOffset 0, the defaults of ISO 15745-4:2003/Amd
  1:2006, Annex D, Table D.31 (not yet compared with the V2.3x/V2.4x PI
  XSDs). A BitLength that is present but no Unsigned8, or 0, is refused
  with `ErrMalformed` and named in the error; before, its parse error was
  discarded ([#74](https://github.com/otfabric/go-profinet/issues/74)).

---

## v0.10.0

**Date:** 2026-11-15
**Previous release:** v0.9.1

The DCP responder answers every requester again. No change to the API.

### Changed

- dcp: the responder no longer ignores the Get and Set requests of other
  requesters for 3 s after a Get or Set (v0.9.0). A tool that sends its
  Get and Set from different source addresses, or a Set right after
  another tool's Get, timed out; pnio-dcp, which uses a new source address
  per request in profinet-interop, failed `dcp.set-name`. Get is now
  always answered. Sets are serialized only within an explicit Set
  transaction: after a Set with Control/Start Transaction, the Sets of
  other requesters are answered with BlockError 4 (resource error) for
  every block and change nothing, until the holder's End Transaction or
  3 s after its last Set. `Stats().Ignored` no longer counts such
  requests; refused blocks count in `Refused` and are reported as
  `AuditRefused` with `BlockErrorResource`. The per-source rate limits
  (`Policy.SetLimit`, `Policy.IdentifyLimit`) apply as before, also to
  refused Sets.

---

## v0.9.1

**Date:** 2026-11-15
**Previous release:** v0.9.0

Fixed bounds on the work and memory a file or the network can ask for,
lifecycle fixes in the controller, device, MRP, netstack and store, and
contract tests for every long-lived type. No change to the API. The first
three items change what a caller can observe.

- dcp: an Identify without `IdentifyOptions.Max` collects at most 4096
  stations; when one more answers it returns the 4096 at once with an
  error matching `profinet.ErrResourceExhausted`. A `Max` replaces the
  bound.
- netstack: the ARP table holds at most 1024 addresses; when it is full, a
  new address is learned only from traffic for the stack itself, in place
  of the entry used longest ago. A stack that stops with its Mux closes its
  sockets: `ReadFrom` returns `net.ErrClosed`, and `WriteTo` on a closed
  socket returns an error matching `net.ErrClosed` and
  `profinet.ErrClosed`. A resolution removes its waiter however it ends.
- gsdml: `Parse` refuses a document of more than 1 048 576 elements
  (`ErrResourceExhausted`). `Check` lists at most 16 384 issues per
  severity and one that counts the rest (rule `limit`); slot lists are
  compared as sets of slot numbers, with one warning per list for values
  above 65535 and the warnings in the order allowed, used, fixed; a
  ReductionRatio list gets at most eight warnings and a count. `ToModel`
  counts `MaxModelRecordOctets` also per plugged slot, refuses a module or
  device access point with more than 1440 submodules and a Const
  ByteOffset or Ref BitOffset that is no number, compares offsets in 64
  bits and looks its texts up in a table.
- model: `Validate` refuses more than 1440 plugged submodules and more
  than 16 MiB of parameter records in them before its work per submodule
  (`ErrInvalidConfig`), which bounds `device.New` and
  `Controller.AddDevice` for any model; `Each` sorts positions instead of
  copies.
- gsdml/gsdx: `Open` decodes at most 65 536 XML elements into the package
  model and lists at most 16 384 issues plus a count; a certificate part
  is parsed once and listed once per signature.
- pnio: `DecodePDRealData` and `DecodePDRealDataRecord` take
  MultipleBlockHeaders nested up to four deep and refuse deeper ones with
  `ErrMalformed`; `DecodePDRealData` allocates in proportion to the record.
- snmp: a request reads the LLDP neighbors once, whatever its kind and
  number of variable bindings; all bindings of a response come from that
  reading.
- controller: an AR becomes the device's current one when its alarm
  endpoints, provider, consumer and tasks exist; until then `Stats`, `AR`
  and `ARUUID` report no AR.
- device: an abort that reaches an AR while its Connect runs ends the AR
  with the Connect, which is refused (CMRPC state conflict); the AR keeps
  no entry, FrameID, endpoint or submodule.
- store: `OpenDir` removes only the temporary files of its own directory
  (a valid key, `.tmp`, digits), whatever the keys and the path contain;
  `Delete` removes the previous version first; `OnRecover` runs with no
  lock held and may use the `Dir`.
- mrp: the manager counts a missed test per test interval; the rounds it
  sends at once for MRP_LinkUp frames do not count. After `Close` no timer
  changes a port state, flushes or calls `OnChange`, and `Close` waits for
  a timer callback in progress. The fields a manager swaps with its ports
  are read under the lock. A negative `TestInterval` is refused
  (`ErrInvalidConfig`).
- l2/bpf: the walk of a read buffer uses the header layout and
  `BPF_ALIGNMENT` of the OS it is built for and compares the lengths
  unsigned (FreeBSD, NetBSD, DragonFly: compiled, not run); macOS
  unchanged.
- Documentation: every callback states its goroutine, what it may call,
  that it must not call `Close` and that a run-time failure in it is not
  recovered; every `Close` states that it is safe to call more than once
  and from multiple goroutines; corrected statements on `lldp.TLV.Value`,
  the SNMP length encoder, the BSD and Npcap backends; SECURITY.md lists
  the fixed bounds.
- Tests: the lifecycle contract matrix (L1 to L16) per type in
  docs/TESTING.md with tests for concurrent `Close`, callbacks that use
  their type and construction failures; five more fuzz targets (39); the
  packages that start goroutines fail when their tests leave one behind
  (`internal/leakcheck`).

---

## v0.9.0

**Date:** 2026-11-14
**Previous release:** v0.8.1

Tighter limits and lifecycle handling for peers and files. One addition to
the API: `rpc.Client.Foreign`, `gsdml.MaxModelRecordOctets`.

- rpc: the server refuses a newer call on an activity whose call still
  runs (`Busy`), so waiting handlers stay bounded by the activities. The
  client takes the packets of a call only from the host it called and
  counts the others (`Foreign`).
- device: a Connect for an ARUUID whose Connect still runs is refused; a
  Connect that ends after `Close` began fails instead of adding its AR; the
  CM activity timer and submodule handovers no longer start work after
  `Close`. Each AR uses its own RPC activity for ApplicationReady.
- device: a DCP ResetToFactory refuses Connects while it runs, so no AR
  outlives it, and reports a refused IP reset instead of success.
- device: MRP role changes are serialized; one MRP entity runs, and none
  after `Close`.
- device: a permanent DCP Set of the IP suite or a DHCP option that the
  application refuses leaves the stored value as it was.
- dcp: the responder ignores the Get and Set requests of other requesters
  for 3 s after a Get or Set (counted in `Ignored`), as documented.
- mrp: TopologyChanges with an interval share one pending FDB flush,
  stopped by `Close`.
- controller: the handover of a submodule after a Released alarm runs once
  at a time per submodule and ends with the AR.
- snmp: long-form lengths of four octets are checked unsigned (32-bit
  platforms).
- l2/afpacket: a received frame leaves room for the VLAN tag the kernel
  stripped.
- gsdml: slot warnings are bounded per module reference and quote at most
  64 octets; `ToModel` converts a module once and bounds the octets of all
  parameter records (`MaxModelRecordOctets`, 16 MiB).
- gsdml/gsdx: a signature part is read once, a part's digest is computed
  once per method, and core property text is built in linear time.

---

## v0.8.1

**Date:** 2026-11-12
**Previous release:** v0.8.0

The interop suite moves to profinet-interop v0.8.0 (contract 1.3, a
compatible addition). No code change.

- `INTEROP_REF` is v0.8.0 in the Makefile and the Interop and Kernel MRP
  workflows.
- The matrix in INTEROPERABILITY.md and docs/FEATURE-STATUS.md is that of
  the v0.8.0 run (2026-11-12, Interop and Kernel MRP workflows): 39 test
  runs, 248 pass, 0 fail, 6 n/a, 14 attributed peer deviations, the same
  per-peer counts as the v0.6.0 run it replaces. profinet-interop's
  MATRIX.md is regenerated from it.

---

## v0.8.0

**Date:** 2026-11-08
**Previous release:** v0.7.0

go-profinet is now tested against recorded traffic of real equipment
([testdata/captures](testdata/captures/README.md)): above all the frames a
SIMATIC S7-1500 CPU 1515-2 PN (firmware V2.9.4) sent as IO-Controller,
recorded by pnio-rs, which the device tests send to go-profinet's device
unchanged; and DCP, LLDP and Connect frames of older Siemens and GE
equipment. Every recorded frame decodes as Wireshark decodes it and
re-encodes to its bytes; the device answers the CPU's start-up (Connect,
MultipleWrite, PrmEnd, ApplicationReady), cyclic, alarm and DCP requests
as the recorded IO-Device (p-net, software) did, apart from classified
differences. The recordings showed four defects, fixed here. This is
recorded evidence, not a test against a live PLC and not a conformance
claim.

### Fixed

- `device`: the AlarmSpecifier sequence number is counted per priority, not
  per AR. The recorded device numbered its high and low priority alarms
  separately (the first diagnosis alarm after a process alarm has
  sequence 0) and the CPU acknowledged them so; go-profinet gave it 1.
- `device`, `controller`: an ERR-RTA of the peer is answered with an
  ERR-RTA "AR alarm.ind(err)" (`CF 81 FD 0B`), as the CPU answers a
  device's ERR-RTA. Both ended the AR silently before.
- `dcp.ParseIdentity`: trailing NUL padding of NameOfStation and
  TypeOfStation is dropped. A recorded S7-300 answers its name in a
  108-octet field padded with NULs, which made the name unusable for
  matching and display.
- `lldp`: the IPv4 Management Address TLV's interface number and OID were
  dropped on decode and always sent as 1 and none; they are now
  `Frame.ManagementIfIndex` and `Frame.ManagementOID` (an interface number
  0 is sent as 0). A management address that is not IPv4 (an Extreme
  switch's MAC) is kept in `Other` instead of dropped. A second Chassis ID,
  Port ID or TTL TLV makes `Decode` fail with `ErrMalformed` (IEEE 802.1AB:
  exactly one each; a recorded LLDPDU repeats its TTL TLV). The device's
  LLDP is unchanged (ifIndex 1, no OID).

### Added

- `lldp.Frame.ManagementIfIndex`, `lldp.Frame.ManagementOID`.
- testdata/captures: 37 frames from pnio-rs (MIT OR Apache-2.0), the
  Wireshark wiki's PN-DCP sample and ten EmreEkin/ICS-Pcaps PROFINET and
  LLDP recordings (974 frames), byte-identical under clean names, with
  `manifest.json` (source, original name, device, direction, evidence class
  A–D, SHA256), `SHA256SUMS` and `coverage.json`; `internal/capture` reads them.
- Tests: decoding, byte-exact re-encoding and encoders against every
  recorded frame (`dcp`, `lldp`, `pnio`, `rt`, `alarm`); the device against
  the CPU's start-up, cyclic, alarm, ERR-RTA and DCP frames
  (`device/capture_test.go`), every recorded DCP Identify request and the
  Connect of a 2009 Siemens controller; the record client against a GE
  device's and p-net's recorded answers; every LLDP, DCP, PNIO-CM, RT and
  RTA frame of every file decoded and re-encoded; every truncation and
  forced length field of every frame; 180 fuzz seeds from the recordings.

### Changed

- The first low priority alarm of an AR has sequence number 0 even after
  high priority alarms (see Fixed). An application that matched
  acknowledgements by its own count across priorities must count per
  priority.
- `lldp.Decode` refuses an LLDPDU with a second Chassis ID, Port ID or TTL
  TLV; the agent's neighbor table ignores such a frame.

### Known differences (recorded, classified, not changed)

The device sends a ModuleDiffBlock marking every submodule
ApplicationReadyPending where p-net sends none; it grants
MaxAlarmDataLength 256 where p-net answers 200; it reports a channel
diagnosis as USI 0x8000 where p-net uses 0x8002; it refuses an invalid
NameOfStation an S7-300 accepted; it answers I&M0FilterData without the
optional module block a GE device sends. The encoder puts the AlarmCRBlockReq
before the expected submodules, where both Siemens controllers put it last,
and `rt.ComputeLayout` puts the IOCS after all data, where the CPU puts
them after each submodule. None of these is known to matter to a CPU: the
recordings show what the CPU accepted from p-net, not what it would do
with go-profinet's answers.

---

## v0.7.0

**Date:** 2026-11-05
**Previous release:** v0.6.2

Security hardening from a gosec/opengrep review (153 findings at low/low:
146 fixed in code, 7 accepted with a recorded justification), new hostile-
peer, fuzz and chaos tests, and Go 1.26. Values that used to wrap silently
are now errors; see ERRORS.md, "Values that do not fit their field".

### Breaking

- **Go 1.26 or later** (was 1.23); CI runs 1.26 and 1.27. `go fix` applied.
- Out-of-range configuration is refused with `ErrInvalidConfig` where it
  was truncated before: `RPCPort`/`ControllerRPCPort`, MRP ring ports, MRP
  profile intervals, controller station and MRP domain names above 240
  octets, `rpc` `MaxFragmentBody` above 65 427 (capped), `store.OpenDir`
  `MaxValueSize` above 2^32-1 (capped).
- `controller.RecordClient.Read` refuses a RecordDataLength above `maxLen`
  (its documented bound; it returned the data before).
- `gsdml`: `ParseValueList` with a negative limit allows no values (was:
  unbounded); `ToModel` refuses `FixedInSubslots` above 0xFFFF and a bit
  DefaultValue wider than its BitLength or a wrapping BitOffset.

### Fixed

- **32-bit platforms:** a record length of 0xFFFFFFFF in a Write, a
  WriteMultiple or a Read answer passed the length check (int -1) and
  panicked the device or controller. Lengths are compared as uint64. CI now
  runs the tests on linux/386 (`make test-32bit`).
- Device: a Connect with ~4 100 expected modules got a ModuleDiffBlock with
  a wrapped length; it is refused (CMRPC out of memory). A diagnosis record
  grown past 64 KiB panicked the RPC server; it is answered with a read
  error. The diagnosis reader no longer encodes under its lock. Abort
  goroutines are tied to `Close`.
- RPC: fragment numbers wrapped above 65 536 fragments; such a call or
  response is refused (a FAULT for a response). Alarm: a VarPart above
  65 535 octets is refused before it takes a sequence number.
- Controller: a WriteMultiple answer with more results than items is
  refused; reconnect jitter comes from crypto/rand.
- LLDP TTL saturates to 1..65535 (a receive-only agent announced 65532);
  netstack refuses ports outside 0..65535 and IPv4 datagrams above 65 535
  octets; pcap refuses times outside 1970..2106 and reads a record whose
  sub-second field is a second or more as malformed; the store opens values
  through `os.OpenInRoot`, so a symlink cannot lead outside its directory.
- `l2/afpacket` decodes the kernel structures with `binary.NativeEndian`
  instead of pointer casts (two `unsafe` calls remain, for recvmsg and the
  flags ioctl); otfnode, l2bench and examples/controller refuse flag values
  out of range.

### Tests

- Hostile peers: `device/hostile_test.go`, `controller/hostile_test.go`
  (malicious Connects, AR floods, lying record lengths, 4 GiB claims),
  DCP responder floods, rpc client and alarm endpoint fuzzing.
- 8 new fuzz targets (34 in all), including the device and controller RPC
  servers end to end.
- e2e: chaos on startup frames only, RTA ACK loss, Close in each phase.
- profinet-interop v0.7.1 (base images pinned by digest; adapters
  unchanged), shared workflows v3.3.1.

---

## v0.6.2

**Date:** 2026-10-31
**Previous release:** v0.6.1

### Changed

- Policy 1.2: build output in `bin/` and `release/`, a per-package coverage floor, and more tests and CI. No change in behaviour.

---

## v0.6.1

**Date:** 2026-10-30
**Previous release:** v0.6.0

Device behaviour change; no API change.

- **`MinDeviceInterval` bounds the cycle, not the send clock.** The device
  compares it with SendClockFactor × ReductionRatio, so a device can declare
  up to 4096 (128 ms); before, one that declared more than 128 refused every
  Connect. Contributed by Giebisch (#52).
  - A device that declares 32 now accepts a send clock below 1 ms when the
    cycle reaches 1 ms.
  - A cycle below `MinDeviceInterval` is refused with IOCRBlockReq
    ErrorCode2 11 (ReductionRatio), as p-net does; it was 10
    (SendClockFactor) when the send clock alone was below it.
- **`model.Device.Validate`** refuses a `MinDeviceInterval` above 4096, so
  `device.New` and `gsdml.FromModel` do too. Such a device refused every
  Connect in v0.6.0. Zero stays valid and sets no lower bound.

---

## v0.6.0

**Date:** 2026-10-29
**Previous release:** v0.5.1

Released together with profinet-interop v0.6.0 and profinetctl v0.6.0:
from this version the three share one version number. No incompatible API
change (apidiff against v0.5.1: additions only).

- **Metrics:** `profinet.Metrics` with `NopMetrics`, on
  `controller.Config.Metrics` and `device.Config.Metrics`: state changes,
  connects, aborts, record accesses with their durations, alarms and the
  controller's reconnection attempts.
- **Backoff:** `profinet.Backoff` (exponential, with jitter); the
  controller reconnects with it, and `DeviceConfig.ReconnectJitter` (0 to
  1) spreads the waits of devices that failed together. Without it the
  waits are as before.
- The retry warning names the device once; `pnio.Status` names the CMRPC
  error codes ("AR UUID unknown", "state conflict", …).
- **Examples:** `observability` (log/slog, Prometheus-style counters, a
  pulled cable and the jittered backoff) and `mrp` (a ring of three
  bridged stations, a cut cable); both run in `make examples`, their output
  is in examples/README.md.
- **Docs:** the support, feature and interop matrix
  (docs/FEATURE-STATUS.md) gains the release compatibility of the three
  repositories and an API and engineering section; OBSERVABILITY.md
  (Metrics), ERRORS.md (retries and backoff), API.md, docs/CONTROLLER.md.
- **Tests:** the MRA interop tests run the 500 ms profile (a stalled
  micro-VM made a kernel MRA client take over in the 200 ms profile).
  The MRP ring test resends its loop check when the manager opened the
  ring during it (Windows' timers delayed its tests); the release passed
  the 25-run soak (351 jobs).
- Interop: profinet-interop v0.6.0 (contract 1.2), pinned in the Makefile
  and both interop workflows.

---

## v0.5.1

**Date:** 2026-10-28
**Previous release:** v0.5.0

Documentation and pins; no library change (apidiff against v0.5.0: none).

- docs/FEATURE-STATUS.md is the support, feature and interop matrix:
  versions, platforms, features by role (device, controller,
  profinetctl), and each independent implementation against each feature
  area with profinet-interop's totals.
- README: the automatic manager and the kernel MRP peer; the comparison
  with other stacks gains re-parameterization, MRP and SNMP rows.
- Corrected or completed: SECURITY.md (0.5.x supported), PROGRESS.md,
  API.md (the MRA symbols), OBSERVABILITY.md (bridge, MRP and SNMP
  counters, the DCP audit), TESTING.md and COVERAGE.md (26 fuzz targets,
  coverage 97.1 % per package as of v0.5.0, the Kernel MRP tier),
  LIMITATIONS.md, DEVICE.md and CONTROLLER.md (multiport, MRP, SNMP, DCP
  policy, re-parameterization, S2), dated notes on the research reports.
- Interop: profinet-interop v0.4.1 (contract 1.2; 248 pass, 0 fail, 6 n/a,
  14 attributed deviations), pinned in the Makefile and both interop
  workflows.
- Tests: three timing assumptions that a loaded runner broke (the
  automatic manager tests run the 500 ms profile; the DCP Hello spacing and
  an RPC counter are checked without a receiver's scheduling delay).

---

## v0.5.0

**Date:** 2026-10-28
**Previous release:** v0.4.0

The MRP automatic manager (MRA), and MRP verified against the Linux
kernel's bridge MRP: microchip-ung/mrp runs as a peer in micro-VMs booted
with a kernel built without switchdev. Feature coverage is not
conformance: go-profinet is not certified, and no measured time is a
real-time claim.

No incompatible API change (apidiff against v0.4.0: additions only).

- `mrp.RoleAuto` (MRA): starts as a manager; the better of two managers
  (lower priority, then lower address: `mrp.Better`) answers the other's
  tests with MRP_TestMgrNAck, the other gives way (MRP_TestPropagate) and
  monitors the better managers' tests, managing again after TSTNRmax
  intervals without one. `Status.Acting`, `Manager`, `ManagerPrio`;
  `ManagerOption`, `NewManagerOption` (Siemens OUI, which Wireshark
  decodes; any OUI read). `device.MRPConfig.Role` may be `mrp.RoleAuto`
  (configuration only: PROFINET's MRP_Role has no value for it);
  PDInterfaceMrpDataReal reports the acting role.
- `mrp.Decode` accepts the Linux bridge's MRA test frames, whose last
  MRP_Option claims five octets more than the frame has.
- Verified against umrp and microchip-ung/mrp (kernel): manager, client,
  seeded cable faults, MRA with go-profinet and with the peer the best
  (failure and return of the manager): no loop or hole after any change;
  measured outages 10–20 ms on the kernel ring, 200 ms profile. umrp's MRA
  as a client keeps reclaiming the manager role (its monitor ignores the
  manager it gave way to): recorded as its deviation.
- Kernel MRP workflow: `scripts/mrp-kernel.sh` builds Linux 6.12 with
  `BRIDGE_MRP` and without `NET_SWITCHDEV`; `scripts/microvm-interop.sh`
  runs each interop test in its own virtme-ng micro-VM with a Docker daemon
  inside (amd64, KVM). Interop harness: results written before teardown,
  ring nodes stopped before removal, bounded removal.
- `device`: a state that did not change is not saved again (a DCP Set
  retransmitted by a tool), so a store keeps the previous version it
  recovers from after a torn write.
- Interop: profinet-interop v0.4.0, contract 1.2 (248 pass, 0 fail, 6 n/a,
  14 attributed deviations).

---

## v0.4.0

**Date:** 2026-10-28
**Previous release:** v0.3.0

Independent interoperability and production readiness: MRP and the SNMP
agent tested against independent implementations, persistence,
re-parameterization of a running AR, an allocation-free Linux transport, and
synthetic GSDML fixtures. What each feature covers, how it is tested and
what limits it is in [docs/FEATURE-STATUS.md](docs/FEATURE-STATUS.md); the
program's outcome, blockers and roadmap in
[docs/research/NEXT-PROGRAM-REPORT.md](docs/research/NEXT-PROGRAM-REPORT.md).
Feature coverage is not conformance: go-profinet is not certified, and no
measured time is a real-time claim.

No incompatible API change (apidiff against v0.3.0). One behaviour change:
`snmp.LLDPRemote.TimeMark` is the time of a row's last change; walks list
every row at TimeFilter 0 and a Get answers any filter value up to it
(before, a row appeared at its TimeMark only).

- Persistence: package `store` (`Store`; `Memory`; `Dir`: CRC-32C-checked
  files replaced atomically, the previous version kept and used after a
  crash or corruption) and `device.Config.Store`/`StoreKey`: the permanent
  station name and IP suite, DHCP options, I&M1–4 and resets survive a
  restart; a temporary DCP Set clears the stored value; a failing store
  refuses the change; `Device.StoreError`.
- `controller.Device.Reparameterize`: PrmBegin, writes, PrmEnd and the
  device's ApplicationReady on a running AR; the parameters are kept for
  reconnects. Verified with profinet-py re-parameterizing go-profinet's
  device; p-net and pnio-rs refuse PrmBegin in Data.
- SNMP: lldpRemIndex is kept per neighbor (`lldp.Neighbor.Index`,
  `Changed`); lldpRemTimeMark is a TimeFilter. Verified with Net-SNMP:
  walks, errors, limits, malformed datagrams, a flood, changing neighbors.
- MRP verified against umrp as manager and as client (profinet-interop
  v0.3.0); microchip-ung/mrp could not run (the kernels available refuse
  MRP on a software bridge); the interop suite builds MRP rings of veth
  cables (`otfnode mrp`).
- `l2/afpacket`: reads, writes and `LinkUp` allocate nothing; flood
  throughput ×11, losses gone, 35 → 1 garbage collection per 30 s of a 1 ms
  exchange (docs/BENCHMARKS.md, `scripts/l2-bench.sh`); the cyclic intervals
  in a VM are unchanged.
- GSDML: synthetic MIT fixtures (`gsdml/testdata/fixtures`: two device
  access points with one and two ports, shared device, a compact device),
  run as devices and controllers and parsed by profinet-py; an evidence file
  for engineering-tool imports (none run yet).
- Fixes: `device`: a Connect counted twice against MaxARs while its AR was
  being established, so a second IO controller connecting at that moment was
  refused "out of AR resources"; `l2/bridge`: statistics counted a frame
  after it could be read.
- Docs: `docs/research/INDEPENDENT-CONTROLLER.md` (CODESYS manual recipe),
  `docs/research/GSDML-TOOLS.md`; a correction of v0.3.0's report: scapy has
  no MRP dissector.
- Interop: profinet-interop v0.3.0 (193 pass, 0 fail, 8 n/a, 8 attributed
  deviations).

---

## v0.3.0

**Date:** 2026-10-27
**Previous release:** v0.2.0

The rest of the software-only roadmap
([docs/research/SOFTWARE-ONLY-ROADMAP.md](docs/research/SOFTWARE-ONLY-ROADMAP.md)):
multiport devices, MRP, system redundancy as an experiment, SNMP, DCP
hardening, DHCP blocks, RT_CLASS_UDP codecs and a GSDX inspector. What each
feature covers, how it was verified and what it does not do is in
[docs/research/FEATURE-COMPLETION-REPORT.md](docs/research/FEATURE-COMPLETION-REPORT.md).
Feature coverage is not conformance: go-profinet is not certified, and no
time measured on the virtual network is a real-time claim.

One incompatible API change (apidiff against v0.2.0): `dcp.ResponderOptions`
is no longer comparable with `==`, since its `Policy` holds an audit
callback. Behaviour changes: a
Connect that has both a bad LT and a bad RT class is refused naming the RT
class (IOCRProperties) instead of the LT; an AlarmCR over UDP is refused
naming its properties.

- Multiport devices (roadmap 4A): `l2/bridge`, the learning switch of a
  multiport device (CPU port, per-port local ports for LLDP and MRP,
  forwarding/blocked states, DCP boundaries, a bounded FDB), and
  `device.Config.Bridge`: each port has its own MAC address, LLDP agent,
  link state, port data and peer check.
- MRP (roadmap 4B): `mrp.New` runs a ring client or manager on a bridge
  (200 ms and 500 ms profiles); the PROFINET MRP records 0x8050–0x8054
  (`pnio`), `device.Config.MRP`, `Device.MRPStatus`,
  `controller.DeviceConfig.MRP`.
- System redundancy S2 (roadmap 3): an experiment, off by default and not
  interoperable: `device.Config.SystemRedundancy`,
  `controller.DeviceConfig.SystemRedundancy`, `Device.SetPrimary`,
  `Device.RedundancyAck`; abort reasons 38–43 and the SRInfoBlock error
  code in `pnio`.
- SNMP (roadmap 5, for CC-B features): `snmp`, a read-only SNMPv1/v2c agent
  with MIB-II and the LLDP-MIB; `device.Config.SNMP` (opt-in).
- DCP: DHCP blocks of option 3 (`dcp.DHCPParameter`, `Identity.DHCP`,
  `device.Config.DHCP`, `SetDHCP`); an opt-in policy (`dcp.Policy`,
  `device.Config.DCPPolicy`): read-only DCP, per-source rate limits, audit
  events. Never called a security class.
- RT_CLASS_UDP: codecs (`rt.AppendUDPPayload`, `rt.DecodeUDP`, the UDP
  fields of `pnio`); the device and the controller refuse it.
- GSDX: `gsdml/gsdx`, a safe inspector of the OPC container (no PI rules,
  signatures not verified); `gsdml.Severity` decodes from its JSON.
- Fixes, found by soaking: `controller`: no deadlock between an AR's
  teardown and a frame being handled (since v0.1.0); `device`: an AR being
  replaced (a rerun) counts once against MaxARs; a shared-device handover to
  an AR completing its startup is announced once it runs (v0.2.0);
  `gsdml.Severity` decodes from its JSON (v0.2.0).
- Interop: pinned to profinet-interop v0.2.1; new decoder checks for SNMP,
  UDP-RT, the DCP DHCP blocks and the MRP records.
- 25 fuzz targets (was 17); coverage 97.1 %.

---

## v0.2.0

**Date:** 2026-10-27
**Previous release:** v0.1.2

The first features of the software-only roadmap
([docs/research/SOFTWARE-ONLY-ROADMAP.md](docs/research/SOFTWARE-ONLY-ROADMAP.md)):
DCP Hello, port checks and adjustments, GSDML validation, shared device,
and codecs of MRP, PTCP and system redundancy. No incompatible API change
(apidiff against v0.1.2); two behaviour changes: the IO-Device now
accepts the IOCARs of several IO controllers (shared device) instead of
refusing a second one, and generated GSDML no longer declares SNMP.
Feature coverage is not conformance: go-profinet is not certified.

- DCP Hello (roadmap 1A): `dcp.HelloFrame`, `Responder.StartHello` and
  `StopHello` (bounded sequences, rate-limited across restarts, ended by a
  DCP Set); the IO-Device sends Hello at start and on link up while no IO
  controller is connected (`device.Config.Hello`, `HelloOptions`) and
  reports DeviceInitiative; the IO-Controller connects through a Hello
  without Identify (`controller.Config.IgnoreHello`, `DeviceStats.Hellos`).
  `model.Capabilities.DCPHello` and GSDML `DCP_HelloSupported`.
- Port checks and adjustments (roadmap 1B): `pnio` codecs of
  PDPortDataCheck, PDPortDataAdjust, PDInterfaceAdjust, PDInterfaceDataReal
  and the PDRealData record with the interface (`DecodePDRealDataRecord`);
  the IO-Device evaluates CheckPeers against its LLDP neighbor (remote
  mismatch diagnoses with alarms), applies PeerToPeerBoundary,
  DCPBoundary and PDInterfaceAdjust, serves PDExpectedData and
  PDInterfaceDataReal, reports the real link state, and refuses the
  checks and adjustments it cannot honour; the IO-Controller writes
  `DeviceConfig.PeerChecks` and verifies a topology (`CheckTopology`).
  The LLDP agent reports changes (`AgentOptions.OnChange`), can stop
  sending (`SetTransmit`) and forget its neighbors (`Clear`).
- Shared device (roadmap 2): the IO-Device accepts IOCARs of several IO
  controllers; each submodule belongs to the first AR that expects it,
  the others see it locked (ModuleDiff ARInfo 3), get no data of it,
  cannot write it; alarms go to the owner; when the owner leaves, the
  submodule is handed over with a Released alarm, PrmEnd (plug) and
  ApplicationReady (plug). The IO-Controller leaves out locked submodules,
  takes over released ones, and `model.Device.WithSlots` builds the
  model of a controller that owns only some modules. A closed AR now
  invalidates only its own outputs.
- Codecs of features without an open implementation to test behaviour
  against (roadmap 3, 4B, 5): `mrp` (MRP frames), `ptcp` (PTCP delay
  frames), `pnio.SRInfoBlock`, `pnio.ARSetID`, `pnio.MCRBlockReq`, the
  IOCARSR DataStatus codes in `rt`; golden vectors, fuzz targets, tshark
  and scapy decode them without a warning.
- Generated GSDML no longer declares SNMP in `SupportedProtocols`: the
  device has no SNMP agent.
- `docs/research/SOFTWARE-ONLY-ROADMAP.md` and its evidence files.
- GSDML validation (roadmap 1C): `gsdml.Check` grades every issue as
  error, warning or unvalidated and names its rule; semantic rules for IO
  data that does not fit an RT frame (error), slots against PhysicalSlots
  and AllowedInSlots, record indexes, module ident numbers, interface and
  port subslots and reduction ratios (warnings, each with its basis);
  elements and attributes outside the catalog and newer schema versions
  are reported as unvalidated. `Validate` still fails on errors only.
- `controller`: `Device.WaitState` returns only after the `OnState`
  callback of the state it waited for has run, as documented; before, it
  could return in between.
- `device`: a controller that connects anew before the device saw its old
  AR end replaces that AR, which hands its submodules to the new one
  (before, they were locked until the old AR timed out, or went to
  another controller); `SendAlarm` no longer reads the alarm endpoint of
  an AR that is still being set up (data race).
- Tests: a failed e2e test prints the logs of its devices and
  controllers; tests that are not about the watchdog ride out CI runner
  stalls of seconds. Soaked: every CI job 25 times in parallel, green.
- Interop: pinned to profinet-interop v0.1.3, whose matrix covers the new
  features (p-net 55 checks pass, 0 fail).

---

## v0.1.2

**Date:** 2026-10-26
**Previous release:** v0.1.1

Fixes found by soaking every CI job and the interop suite 25 times in
parallel. No API change.

- `device`: `Handler.StateChanged` reports the transitions of an AR in
  order. A transition caused while the previous one was being reported
  (PrmBegin right after Data) could be reported first.
- `rpc`: the client no longer drops response fragments when they arrive
  faster than the call takes them; a large fragmented response could time
  out on a loaded host because every retransmission lost the same
  fragments.
- `l2/bpf`: a closed port returns `ErrClosed` instead of frames left over
  from its last read.
- Tests: mux tests wait until a frame is fully handled; the real Layer 2
  test tolerates scheduler stalls of a CI runner; the AF_PACKET close test
  reads past frames the kernel sends.
- Interop: pinned to profinet-interop v0.1.1 (tshark decodes PNIO RPC on
  any ephemeral port); otfnode asks for a 32-cycle data hold; a failing
  test logs otfnode's report and keeps its captures.
- CI: the Soak workflow (every job N times in parallel, own chaos seeds);
  Intel macOS on `macos-15-intel` (GitHub retired `macos-13`).

---

## v0.1.1

**Date:** 2026-10-26
**Previous release:** v0.1.0

No code change.

- The interop suite (`make interop-images`, the Interop workflow) builds the
  reference images from profinet-interop v0.1.0 instead of its `main`
  branch; the Interop workflow's `interop_ref` input still overrides it.
- Documentation names the released versions (SECURITY.md, this file) and
  links profinet-interop's matrix at v0.1.0.

---

## v0.1.0

**Date:** 2026-10-26

First version.

- IO-Controller (`controller`): DCP resolution and IP assignment, legacy
  (RT_CLASS_1) and advanced (RT_CLASS_2) startup, parameterization, cyclic
  data, alarms, records, reconnect with backoff; `RecordClient` with
  ReadImplicit; device access ARs (`OpenSupervisor`); `Device.AR`.
- IO-Device (`device`): DCP responder, LLDP, Connect/Read/Write/Control/
  Release, IOCAR and IOSAR, several ARs, ModuleDiff, cyclic data with
  watchdogs, alarms and diagnosis, I&M0–4, RealIdentificationData,
  PDPortDataReal and PDRealData.
- DCP, LLDP, CL DCE/RPC, PNIO blocks, RT and RTA codecs and machines.
- GSDML: generated types from an independent catalog, parse, validate,
  encode, model conversion.
- Raw Ethernet backends for Linux, macOS/BSD and Windows; virtual Ethernet
  with fault injection; ARP/IPv4/UDP stack for it.
- Verified against p-net, pnio-rs, profinet-py and pnio-dcp
  ([INTEROPERABILITY.md](INTEROPERABILITY.md)).

---
