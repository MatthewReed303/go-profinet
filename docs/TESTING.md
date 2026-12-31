# Testing

go-profinet is tested in tiers, from codecs to independent implementations
on real Layer 2 networks.

| Tier | What | How to run |
|------|------|------------|
| Unit | every codec with golden vectors written from the standard, every state machine, every option and error path | `make test` (race detector) |
| Fuzz | every decoder of network input and of documents (49 targets, among them the receive path of `netstack`, the walk of a BPF read buffer, the MRP manager option and the readers of `internal/capture`): every input is handled without a run-time failure, and what decodes re-encodes to the same value | `make fuzz` (`FUZZTIME`, 30 s each; 10 s in CI; 5 min each in the Extended workflow, every night, in four shards (`FUZZSHARD=i/4`) on Go 1.27) |
| End to end | controller and devices on the virtual network: startup modes, records, alarms, diagnosis, ModuleDiff, IP assignment and rename, many devices, recovery, activity timeouts, a second controller, reset, topology | `make test-e2e` |
| Chaos | the same with seeded loss, duplication, corruption, reordering, delay and jitter, a reconnect storm, malformed input of every kind | part of `make test-e2e` (seeds are logged; `vnet.New(seed)` reproduces) |
| Chaos monkey | a controller with three devices under a seeded random sequence of disruptions (fault profiles, link flaps, device restarts, renames, devices removed and re-added, diagnosis storms, record and output traffic); afterwards every AR must be Running with fresh data both ways and working records, and no goroutine may be left (`TestChaosMonkey`; 40 steps, 400 in the extended workflow; `PROFINET_CHAOS_SEED` and `PROFINET_MONKEY_STEPS` reproduce a run). Verified with seeds 7, 42, 99 (200 steps), 1000–1002 | part of `make test-e2e` |
| Lifecycle contracts | rows L1 to L16 of the organisation's contract test matrix, per long-lived type: see [Lifecycle contract tests](#lifecycle-contract-tests) | `make test` |
| Goroutines left behind | the packages that start goroutines (`l2`, `dcp`, `rpc`, `alarm`, `rt`, `lldp`, `mrp`, `snmp`, `netstack`, `device`, `controller`) end their tests through `internal/leakcheck`: tests that pass and leave a goroutine fail, and the report names the goroutine by its function and by what started it (a comparison of stacks, not of counts) | `make test` (`TestMain` of each package) |
| Leaks | three full sessions (an AR with cyclic data, records, an alarm, a device access AR, DCP, LLDP), then everything closed: the goroutine count returns to its baseline (`TestNoLeaks`; it fails with 11 goroutines left when the controller is not closed) | part of `make test-e2e` |
| Real Layer 2 | the AF_PACKET (Linux) and BPF (macOS) backends on a veth or feth pair, and an AR over them | `make l2-test` (Docker), CI jobs `l2-linux`, `l2-macos` |
| Interop | p-net, pnio-rs, profinet-py, profinet-rs, pnio-dcp, umrp and Net-SNMP in containers (MRP rings of veth cables), captures decoded by scapy and tshark | `make interop-images && make interop` ([INTEROPERABILITY.md](../INTEROPERABILITY.md)) |
| Kernel MRP | microchip-ung/mrp on the Linux kernel's bridge MRP: a Linux 6.12 built without switchdev (`scripts/mrp-kernel.sh`), one virtme-ng micro-VM with its own Docker daemon per test (`scripts/microvm-interop.sh`), in CI each test on a runner of its own (a matrix, in parallel); amd64 with KVM | the Kernel MRP workflow (`.github/workflows/kernel-mrp.yml`: pull requests, main, weekly) |
| Soak | every CI job (unit with and without the race detector on the oldest and newest Go, coverage, e2e and chaos, every native platform, real Layer 2 on Linux and macOS) and the interop suite, each run N times in parallel (default 25), run N with chaos seed 1000+N; required to be all green before a release | the Soak workflow: Actions tab, or a push to a `soak/…` branch |
| Benchmarks | codecs, cyclic path, mux, vnet | `make bench` ([BENCHMARKS.md](BENCHMARKS.md)) |
| Recorded traffic | frames recorded from a SIMATIC S7-1500 CPU 1515-2 PN (FW V2.9.4, by pnio-rs) and from older Siemens, GE, Cisco, Extreme and HP equipment: every frame decodes as tshark decodes it and re-encodes to its bytes; the device answers the CPU's Connect, MultipleWrite, PrmEnd, ApplicationReady answer, cyclic frames, alarm acknowledgements, ERR-RTA and DCP requests, sent on vnet unchanged, as the recorded IO-Device did, apart from classified differences; every truncation and forced length field of every frame through the decoders; the frames seed the fuzz targets | `make test` (offline, every recording committed; [testdata/captures](../testdata/captures/README.md)) |
| GSDML reference schemas | the licensed copy of the GSDML schemas V1.0 to V2.46: pinned commit, checksums, well-formedness, every DeviceProfile compiles under `xmllint --nonet`; the committed registry and DataType audit match them ([CODEGEN.md](CODEGEN.md#the-reference-schemas)) | `make gsdml-schemas gsdml-schemas-check`; the GSDML schemas workflow (pull requests, weekly; needs `OTFABRIC_READ_TOKEN`) |
| GSDML differential | every fixture, and a local corpus of vendor files (`GSDML_CORPUS`), validated by xmllint against its own schema version, by `gsdml.ValidateBytes`, which must agree on every file, and by `gsdml.Validate` (the catalog's rules), where a difference fails unless `gsdml/testdata/xsd-differential.json` explains it by a known finding (130 vendor files: 114 differ by known findings; `ValidateBytes` agrees on all) | `make gsdml-differential` (build tag `gsdmlxsd`) |
| GSDML corpus run | a local corpus (the cache of profinet-interop's corpus-fetch tool, docs/CORPUS.md there, or a directory): every file in a child process with a timeout and a garbage-collector memory target (`GOMEMLIMIT`, not a hard limit), its octets hashed and compared with the index (a changed file is `integrity`, not analysed); per file ParseBytes, CheckBytes (issues by severity and rule), sizes, and `gsdml.AnalyzeModels` per device access point; the files' stages (ok, parse, model, crash), the DAP outcomes, the files by schema version, and the failures ranked by error signature (files, DAPs); and fidelity: the files and DAPs with a submodule of an API other than 0 or a record above 0x7FFF (a converted model carries those of the profile range 0xB000–0xBFFF; ToModel refuses the others); and addresses: for every converted DAP, the submodules of its plugged configuration as the file states them (API, slot, subslot, SubmoduleIdentNumber, record indexes) against those a device built from the model serves (`model.Device.Each`), lost, extra and changed addresses and record indexes, and collisions (two submodules at one address, a record index twice). The expected side reads the file's attributes itself, but takes the slots from `AnalyzeModels` and, without FixedInSubslots, ToModel's subslot rule (1 in the DAP, the next one in a module): it checks that the model keeps what the file states, not where ToModel chose to plug. The run exits 1 when a converted DAP's model loses, adds or changes an address or a record index. Per DAP it also resolves the default configuration (`gsdml.NewConfiguration`, `Resolve`) and plans its records (`PlanParameters` with Defaults): the outcomes, the configurable submodules and ports the defaults plug, the DAPs `ToModel` refuses that resolve, and for the DAPs `ToModel` converts whether the resolved default is `ToModel`'s plugged configuration and which gain catalog modules or submodules. Its outcomes are ToModel conversion outcomes, not device support. Results stay local: they name files and quote errors. Not run in CI; no corpus result is claimed yet | `make gsdml-corpus GSDML_CORPUS_CACHE=dir` (or `GSDML_CORPUS=dir`): `gsdml-corpus.json` (`gsdml-corpus-result-v1`), `gsdml-corpus.md` |
| GSDML schema model | the generated validator of `gsdml/typed` against xmllint with no allowlist: the fixtures against all 18 versions, the corpus against its own, 29 hand-written one-rule mutants (`TestMutants`, which also runs without the schemas), 24 seeded mutants per input, the encoding of every valid input; the measured deduplication (`internal/xsdc` `TestReferenceSchemas`); without the schemas, a sample of every generated struct, golden encodings and issue lists, and fuzzing of `ParseNode`, `Validate` and `Decode` | `make gsdml-differential`; `make test`, `make fuzz` |
| Hardware | commercial PLCs, devices and engineering tools | not done: no hardware available; the recorded traffic above is the nearest evidence ([docs/research/INDEPENDENT-CONTROLLER.md](research/INDEPENDENT-CONTROLLER.md) is the manual recipe for CODESYS) |

Coverage is gated at 90 % of the statements of the library packages, and at
85 % of each package (`make coverage-pkg-check`, `COVER_PKG_MIN`)
([COVERAGE.md](COVERAGE.md)).

## Lifecycle contract tests

The long-lived types and the rows of the contract test matrix
(otfabric/engineering, standards/lifecycle.md) that apply to them. A row
names the tests that assert it; "open" is a row that applies and has no
test yet; "n/a" is a row that cannot apply, with the reason.

Long-lived types: `l2.Mux` and `Subscription`, `dcp.Client`,
`dcp.Responder`, `rpc.Client`, `rpc.Server`, `alarm.Manager` and
`Endpoint`, `rt.Dispatcher`, `rt.Scheduler`, `lldp.Agent`, `mrp.Entity`,
`snmp.Agent`, `netstack.Stack` and `PacketConn`, `bridge.Bridge`,
`vnet.Network` and `Endpoint`, the raw ports (`l2/afpacket`, `l2/bpf`,
`l2/npcap`), `device.Device`, `controller.Controller` and `Device`.
`store.Dir` has no `Close`; its callback is in rows L9 and L10.

| Row | Tests | Open | n/a |
|-----|-------|------|-----|
| L1 Close twice | l2 `TestMuxClose`; alarm `TestSendTimeoutCancelClose`, `TestManagerRefsAndRouting`; rt `TestSchedulerClose`, `TestCloseConcurrent`; device `TestConnectResources`, `TestCloseConcurrent`; controller `TestAddDeviceValidation`, `TestCloseConcurrent`; snmp `TestServe`, `TestCloseConcurrent`; lldp `TestAgentsExchange`; netstack `TestStackClose`; vnet `TestEndpointClose`, `TestNetworkClose`; rpc `TestCloseConcurrent`; mrp `TestTimersAfterClose` | bridge (`TestQueueOverflowAndClose` closes twice without asserting the result); afpacket and bpf (implicit in their tests) | npcap: the package has no tests (LIMITATIONS.md) |
| L2 Two goroutines call Close | `TestCloseConcurrent` in l2 (Mux and Subscription), dcp (Client and Responder), rpc (Client and Server), alarm (Manager and Endpoint), rt (Dispatcher and Scheduler), lldp, snmp, l2/bridge, vnet (Network and Endpoint), device, controller (Controller and Device); netstack `TestStackCloseConcurrent` (Stack and PacketConn); mrp `TestTimersAfterClose` | afpacket, bpf (need a privileged interface: `make l2-test`) | npcap: no tests |
| L3 Close during a blocked read | l2 `TestMuxClose`; dcp `TestIdentifyContext`, `TestClientAgainstFakeDevice`; rpc `TestTimeoutAndCancel`; netstack `TestReadDeadlineAndClose`, `TestStackClose`, `TestMuxStopClosesSockets` (the stack stops with its Mux); vnet `TestEndpointClose`; afpacket `TestOwnFramesAndClose`; snmp `TestServe` | `rpc.Server` on a socket it does not own (the deadline path); bpf (a read in progress ends by the kernel's read timeout) | bridge ports: `Close` of a local port is a no-op by design |
| L4 Close during a write | alarm `TestSendTimeoutCancelClose`; rpc `TestClientCloseDuringRetransmit`; netstack `TestStackClose`, `TestResolveLeavesNoWaiter`; vnet `TestCloseWithPendingFaults` | lldp and mrp (their sends take a context; no test closes during one) | types that never block in a write: `rt.Scheduler`, `rt.Dispatcher` |
| L5 Close during handshake | device `TestCloseDuringConnect`, `TestConnectDuringResetToFactory`, `TestAbortDuringConnect`, `TestPeerAbortDuringConnect`; controller `TestStatsWhileConnecting`; e2e `TestCloseDuringPhase` | | types without a handshake: every type but `device.Device` and `controller.Device` |
| L6 Cancel a pending request | rpc `TestTimeoutAndCancel`; dcp `TestIdentifyContext`; alarm `TestSendTimeoutCancelClose`; netstack `TestWriteDeadline`, `TestResolveLeavesNoWaiter` (the waiter of a cancelled resolution is gone and the next one works) | "the slot is free and the next request succeeds" for `rpc.Client` and `dcp.Client` | types without requests |
| L7 Response after the request timed out | rpc `TestClientFack` (packets of another sequence number are ignored); dcp `TestClientQueueFull` | a counter of late responses in `rpc.Client` and `dcp.Client` (they are dropped, not counted) | types without requests |
| L8 Response after reconnect | | controller: no test that an ApplicationReady or alarm of the previous AR cannot complete the new one (the code compares ARUUID and session key) | `rpc` and `dcp`: datagrams, no connection |
| L9 Callback calls a public method | controller `TestCallbacksMayUseTheDevice`, `TestCallbacksMayCallOtherAPIs` (OnState, OnAlarm, Metrics); device `TestHandlerMayUseTheDevice`, `TestCallbacksMayCallOtherAPIs`, `TestDCPCallbacksMayCallOtherAPIs`; rpc `TestServerHandlerMayUseTheServer`; alarm `TestOnDataMaySend`, `TestOnErrMayUseTheEndpoint`; lldp `TestOnChangeMayUseTheAgent`; mrp `TestOnChangeMayReadStatus`; store `TestOnRecoverMayUseTheDir`; l2 `TestMatcherMayUseTheMux`; rt `TestProviderReentrancy`, `TestUpdateReentrancy`, `TestReadReentrancy`, `TestConsumerUpdateOutsideTheLock` (`OnUpdate`); snmp (the provider of the test MIB reads the agent's statistics in every agent test, `newTestAgent`) | — | types without callbacks |
| L10 Callback calls Close | device `TestCloseFromCallbacks` (every `Handler` method with an AR, `Authorize`, `Events`, `Metrics`, `Store.Save`), `TestDCPCallbackCallsClose` (the DCP methods, `ApplyIP`, `SetDHCP`, `DCPPolicy.Authorize`); controller `TestCloseFromOnState` (`Device.Close` and `Controller.Close`), `TestCloseFromObservers` (`Metrics`, `Allowlist.Refused`); rpc `TestServerCloseFromHandler`; alarm `TestCloseFromOnData`; lldp `TestCloseAbandonsLocal` (`Local`), `TestCloseFromOnChange`; mrp `TestCloseFromOnChange`; l2 `TestMatcherMayUseTheMux`; rt `TestProviderCloseAbandons` (`Fill`), `TestConsumerCloseAbandons` (`OnUpdate`); store `TestOnRecoverMayUseTheDir` (`Dir` has no Close; the callback saves and deletes). Close called from a callback does not wait for that callback; the components whose Close waits for one at a bound (alarm `Endpoint`) return at it | | types without callbacks |
| L11 Slow callback | alarm `TestSlowApplication`, `TestErrDoesNotHoldTheManager`; rt `TestConsumerUpdateOutsideTheLock`, `TestOnUpdateDoesNotHoldTheDispatcher`, `TestBlockingUpdateDoesNotStopTheScheduler`, `TestBlockingReadDoesNotStopTheCyclicPath` (`Consumer.OnUpdate` runs on the consumer's delivery goroutine, the functions of `Provider.Update` and `Consumer.Read` on their caller's, none under a lock the scheduler or the dispatcher takes); device `TestBlockedReadFailsWithinItsDeadline`, `TestBlockedCallbackLeavesOtherARs` (a `Handler` method that does not return is abandoned at its deadline or its AR's abort and holds no other AR); controller `TestOnStateDoesNotHoldTheLifecycle`, `TestOnAlarmDoesNotWithholdTheAck`; rpc `TestServerHandlerMayUseTheServer`; l2 `TestMatcherBlocksItsSubscriptionOnly`; lldp `TestOnChangeDoesNotHoldTheAgent`, `TestBlockedLocalDoesNotStopTheAgent`; mrp `TestOnChangeDoesNotHoldTheRing`; store `TestBlockedOnRecoverHoldsItsLoadOnly`; every component's Logger (the Loggers table below) | | types without callbacks |
| L12 Queue at capacity | l2 `TestOverflow`; dcp `TestClientQueueFull`, `TestLimiter`, `TestRateLimits`, `TestIdentifyBound`; rpc `TestNewerCallOnExecutingActivityRefused`, `TestServerBusy`, `TestServerWorkerWaitBounded`, `TestServerCancel`; device `TestApplicationBudget` (every reservation for application code taken: Read, Write, PrmBegin and Connect refused at once, Release served); snmp `TestRateLimit`; netstack `TestReceiveFiltering`, `TestARPTableBound`; bridge `TestFDBBoundAndFlush`; vnet `TestQueueOverflow`; lldp `TestAgentTable` | the subscription queue of `mrp.Entity` (counted in the Mux only); a counter for a full LLDP neighbor table and for a full ARP table | |
| L13 Concurrent sessions | device `TestConcurrentConnects`, `TestTwoConnectsBothAccepted`, `TestConcurrentConnectsOneARUUID`, `TestApplicationReadyFaultFromOtherController`; rpc `TestConcurrentCalls`; e2e (shared device) | | single-session types |
| L14 Failure during construction | device `TestNewFailureReleases` and controller `TestNewFailureReleases` (each socket failing in turn: the sockets opened before are closed, no goroutine left); dcp `TestNewClientClosedMux`; alarm `TestNewManagerClosedMux`; rt `TestDispatcherClosedMux`; lldp `TestNewAgentErrors`; store `TestDirOpen`, `TestDirFailures`; mrp `TestTestIntervalValidated` | afpacket and bpf: the descriptor after a failed bind; `mrp.New` when the second Subscribe fails | |
| L15 Shutdown(ctx) | | | no type has a graceful shutdown; `controller.Close` releases every AR first, bounded by `RPCTimeout` |
| L16 Close racing reconnect | e2e `TestCloseDuringPhase` (Close in every phase of the controller's lifecycle); mrp `TestTimersAfterClose`, `TestCloseWaitsForTimerCallback` (no timer acts after Close) | controller: Close during the backoff wait with a pending Hello wake-up | types without reconnect or timers |

## Callback regression evidence (policy 1.8)

The rows of otfabric/engineering `standards/concurrency.md`, C1 to C12,
for every function value of the public API that runs application code.
Each cell names the tests that check the row, read from their bodies, or
says why the row does not apply. A test named without a package is in
the package of the table's component. Here C2 is a call back into the
API that called the callback (the same Device, AR, server or endpoint),
and C3 a call of the component's other methods, or of another
component, while the operation that called it is in progress.

The reasons a row does not apply:

- **obs** (C7): the callback reports; what it returns decides nothing,
  so a late return authorizes nothing.
- **dec** (C8): the callback decides or supplies data and is not an
  observer; its failure is row C10.
- **mem** (C9): the callback keeps nothing across a restart.
- **cyc** (C12): the callback is off the cyclic path; unset, it costs a
  nil check per event. The cyclic path itself: device
  `TestCyclicPathAllocatesNothingUnset`, `TestCyclicPathAllocatesNothingWithALogger`,
  rt `TestCyclicPathAllocs`, `TestProviderTickAllocs`, `TestConsumerHandleAllocs`.
- **life** (C6): one delivery goroutine serves the callback for the
  component's whole life, and the component has no restart: a blocked
  call is never joined by a second one.
- **sync** (C5, C6, C11): the callback runs on its caller's goroutine,
  with no lock of the component held, and is never abandoned: there is
  no capacity to exhaust, no generation and nothing for Close to wait for.

### device.Handler

Every method runs on a goroutine of its own that a device goroutine waits
for (`internal/guard.Exec`); handler.go says which and for how long.

| Callback | C1 | C2 | C3 | C4 | C5 | C6 | C7 | C8 | C9 | C10 | C11 | C12 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| ReadRecord | `TestBlockedReadFailsWithinItsDeadline` | `TestHandlerMayUseTheDevice`, `TestAbortARFromCallbacks` | `TestCallbacksMayCallOtherAPIs` | `TestCloseFromCallbacks` | `TestApplicationBudget` | `TestBlockedReadFailsWithinItsDeadline` | `TestBlockedReadFailsWithinItsDeadline` ("read error"; the late data reach nobody) | dec | mem | `TestGuardedHandler` | `TestCloseAbandonsABlockedCallback` | `TestNoApplicationCodeNoReservation` |
| WriteRecord | `TestBlockedCallbackLeavesOtherARs` | `TestAbortARFromCallbacks` | `TestCallbacksMayCallOtherAPIs` | `TestCloseFromCallbacks` | `TestApplicationBudget` | `TestApplicationBudget`; guard `TestCallForHoldsTheReservation` (the request's place is kept until it returns) | `TestLateModeledWriteNotStored`, `TestStoreRecordHandoverBetweenCheckAndStore` | dec | n/a: what the application stores is its own; the device stores a modeled write only on a timely nil (C7) | `TestGuardedHandler`, `TestHandlerGoexitKeepsDevice` | `TestCloseAbandonsABlockedCallback` | `TestNoApplicationCodeNoReservation` |
| PrmEnd | `TestBlockedCallbackLeavesOtherARs` | `TestHandlerMayUseTheDevice`, `TestAbortARFromCallbacks` | `TestCallbacksMayCallOtherAPIs` | `TestCloseFromCallbacks` | `TestPrmEndAbandonedAcrossARs` | `TestPrmEndAbandonedAcrossARs` | `TestPrmEndAbandonedAcrossARs` (a late nil makes no AR ready) | dec | mem | `TestGuardedHandler` | `TestCloseAbandonsABlockedCallback` | cyc |
| AlarmAck | `TestBlockedCallbackLeavesOtherARs` | `TestAbortARFromCallbacks` | `TestCallbacksMayCallOtherAPIs` | `TestCloseFromCallbacks` | `TestAlarmAckAbandonedAcrossARs` | `TestAlarmAckAbandonedAcrossARs` | obs | `TestGuardedHandler` | mem | `TestGuardedHandler` | `TestCloseAbandonsABlockedCallback` | cyc |
| StateChanged | `TestBlockedCallbackLeavesOtherARs` | `TestHandlerMayUseTheDevice`, `TestAbortARFromCallbacks` | `TestCallbacksMayCallOtherAPIs` | `TestCloseFromCallbacks` | `TestSecurityEventsAdmittedWhileMetricsBlocks` (the queue it shares with Metrics, full: losses counted) | life | obs | `TestGuardedHandler`, `TestHandlerGoexitKeepsDevice` | mem | `TestGuardedHandler`, `TestHandlerGoexitKeepsDevice` | `TestCloseAbandonsABlockedCallback` | cyc |
| Signal, ResetToFactory, NameChanged, IPChanged | `TestDCPCallbackDeadline` (Get answered), `TestSetCallbackDoesNotStallIdentify` | `TestDCPCallbacksMayCallOtherAPIs`, `TestHandlerMayUseTheDevice` (NameChanged) | `TestDCPCallbacksMayCallOtherAPIs` | `TestDCPCallbackCallsClose` | `TestDCPCallbackDeadline` ("resource error" while one runs) | `TestDCPCallbackDeadline` (one call at a time) | `TestDCPCallbackDeadline` (never answered as carried out) | `TestGuardedHandler` (the three that report) | `TestRefusedPermanentSetNotStored`; the persistence is the Store's row | `TestGuardedHandler` | `TestDCPCallbackCloseWhileBlocked` | cyc |

### device.Config

| Callback | C1 | C2 | C3 | C4 | C5 | C6 | C7 | C8 | C9 | C10 | C11 | C12 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| Authorize | `TestApplicationBudget` (other sources keep theirs), `TestSetCallbackDoesNotStallIdentify` | `TestAbortARFromCallbacks` | `TestCallbacksMayCallOtherAPIs` | `TestCloseFromCallbacks`, `TestDCPCallbackCallsClose` | `TestApplicationBudget` | `TestApplicationBudget`; guard `TestCallForHoldsTheReservation` | `TestAuthorizeLateAllow`, `TestAuthorizeConnectReplacedMeanwhile` | dec | mem | `TestAuthorizeFailures`, `TestGuardedHandler` | `TestCloseAbandonsABlockedCallback` | `TestNoApplicationCodeNoReservation` |
| Events | `TestBlockedEventsDoNotStopMetrics` | `TestAbortARFromCallbacks` | `TestCallbacksMayCallOtherAPIs` | `TestCloseFromCallbacks` | `TestSecurityEventFlood`, `TestSecurityEventsAdmittedWhileMetricsBlocks` | `TestSecurityEventFlood` (no goroutine per event) | obs | `TestAuthorizeRecordAllowed` (one that panics changes nothing) | mem | `TestAuthorizeRecordAllowed` | `TestBlockedEventsDoNotStopMetrics` | `TestNoApplicationCodeNoReservation` |
| Metrics | `TestRecordMetricsDoNotWithholdTheResponse`, `TestAlarmMetricsDoNotWithholdTheAlarm` | `TestCallbacksMayCallOtherAPIs` | `TestCallbacksMayCallOtherAPIs` | `TestCloseFromCallbacks` | `TestSecurityEventsAdmittedWhileMetricsBlocks` | life | obs | `TestMetricsFailureChangesNothing` | mem | `TestMetricsFailureChangesNothing` | `TestCloseAbandonsABlockedCallback` | `TestCyclicPathAllocatesNothingUnset` |
| OnOutput | `TestOnOutputBlockedAcrossARs` | `TestCloseFromOnOutput` | `TestCloseFromOnOutput` (`Output`, `SetInput`, `ARs`, `Stats`) | `TestCloseFromOnOutput` | `TestOnOutputBlockedAcrossARs` (merged and counted) | `TestOnOutputBlockedAcrossARs` | obs | `TestOnOutputFailures` | mem | `TestOnOutputFailures` | `TestOnOutputBlockedAcrossARs` | cyc |
| Store Save | `TestSaveDoesNotStallIdentify` | n/a: a Store is given no Device; it may reach it only through the application, which is C3 | `TestCallbacksMayCallOtherAPIs` | `TestCloseFromCallbacks` | `TestStoreBusyRefusesAnotherChange` | `TestStoreNoReconcileWhileASaveRuns`, `TestStoreSaveBoundByTheRequestDeadline` | `TestStoreTimeoutFencesUntilReconciled`, `TestStoreSaveEndsWithItsRequest` | dec | `TestStoreTimeoutFencesUntilReconciled`, `TestStoreErrorNotCommitted`, `TestStoreReconcileFailureKeepsTheFence` | `TestStorePanicIsAFailure` | `TestCloseAbandonsABlockedCallback` | cyc |
| Store Load | n/a: called once, in New, before any goroutine of the device starts | n/a: there is no Device yet | n/a: as C2 | n/a: as C2 | sync | sync | n/a: New waits for it | dec | `TestPersistLoad`, `TestSNMPAdjustStoredInvalid` | `TestPersistLoad` | sync | cyc |
| ApplyIP, SetDHCP | `TestDCPCallbackDeadline` | `TestDCPCallbacksMayCallOtherAPIs` | `TestDCPCallbacksMayCallOtherAPIs` | `TestDCPCallbackCallsClose` | `TestDCPCallbackDeadline` | `TestDCPCallbackDeadline` | `TestDCPCallbackDeadline`, `TestDCPEffectLateResult` | dec | the Store's row | `TestDCPConfigCallbackFails` | `TestDCPCallbackCloseWhileBlocked` | cyc |
| DCPPolicy Authorize, Audit | `TestSetCallbackDoesNotStallIdentify` | `TestDCPCallbacksMayCallOtherAPIs` | `TestDCPCallbacksMayCallOtherAPIs` | `TestDCPCallbackCallsClose` (Authorize) | `TestDCPCallbackDeadline` (Authorize) | `TestDCPCallbackDeadline` (Authorize) | `TestDCPCallbackDeadline` (Authorize); Audit: obs | Audit: dcp `TestStationAndAuditFailures` | mem | dcp `TestAuthorizeFailures`, `TestStationAndAuditFailures` | `TestDCPCallbackCloseWhileBlocked` (Authorize); Audit: dcp `TestCloseAbandonsAPolicyCallback` | cyc |

### dcp

The device is the library's `Station`; the device rows above check the
same Exec through it.

| Callback | C1 | C2 | C3 | C4 | C5 | C6 | C7 | C8 | C9 | C10 | C11 | C12 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| Policy.Authorize | `TestCloseAbandonsAPolicyCallback`, `TestSetRefusedWhileAnotherRuns` | device `TestDCPCallbacksMayCallOtherAPIs` | device `TestDCPCallbacksMayCallOtherAPIs` | device `TestDCPCallbackCallsClose` | `TestSetRefusedWhileAnotherRuns` | `TestSetRefusedWhileAnotherRuns` (one Set at a time) | `TestSetDeadlineLateAllow`, `TestAuthorizeLateAllow` | dec | mem | `TestAuthorizeFailures` | `TestCloseAbandonsAPolicyCallback` | cyc |
| Policy.Audit | `TestCloseAbandonsAPolicyCallback` | device `TestDCPCallbacksMayCallOtherAPIs` | device `TestDCPCallbacksMayCallOtherAPIs` | n/a: the responder's own Audit queue closes as guard `TestQueueCloseFromItsCallback`; no test from a standalone Responder | `TestAuthorizeRefusesEverySetBlock` (delivered + dropped = refused), `TestUnsupportedAuditLimited` | life | obs | `TestStationAndAuditFailures` | mem | `TestStationAndAuditFailures` | `TestCloseAbandonsAPolicyCallback` | cyc |
| Station.Identity | `TestBlockedIdentityDoesNotStallIdentify` | device `TestDCPCallbacksMayCallOtherAPIs` | device `TestDCPCallbacksMayCallOtherAPIs` | device `TestDCPCallbackCallsClose` | `TestBlockedIdentityDoesNotStallIdentify` (not called to answer Identify) | `TestBlockedIdentityDoesNotStallIdentify` | `TestIdentityFailureKeepsSnapshot` | dec | mem | `TestIdentityFailureKeepsSnapshot` | device `TestDCPCallbackCloseWhileBlocked` | cyc |
| Station Set methods | `TestSetDeadlineAnswersAndKeepsSlot` | device `TestDCPCallbacksMayCallOtherAPIs` | device `TestDCPCallbacksMayCallOtherAPIs` | device `TestDCPCallbackCallsClose` | `TestSetDeadlineAnswersAndKeepsSlot` | `TestSetDeadlineAnswersAndKeepsSlot` | `TestSetDeadlineAnswersAndKeepsSlot` | dec | device `TestRefusedPermanentSetNotStored` | `TestStationAndAuditFailures` | device `TestDCPCallbackCloseWhileBlocked` | cyc |
| ForSet (SetContextStation), RejectSets (SetGuard) | `TestBlockedForSetAndRejectSets` | device `TestDCPCallbacksMayCallOtherAPIs` | device `TestDCPCallbacksMayCallOtherAPIs` | device `TestDCPCallbackCallsClose` | `TestBlockedForSetAndRejectSets` | `TestBlockedForSetAndRejectSets` | `TestBlockedForSetAndRejectSets` | dec | mem | `TestSetContextStation`, `TestRejectSetsFails` | `TestCloseAbandonsAPolicyCallback` (the same Exec) | cyc |
| SetAllowlist.Refused | `TestSetAllowlistRefusedBounded` | `TestSetAllowlistRefusedBounded` (calls the Client) | n/a: it runs with no lock of the Client held, on the Client's own Exec | n/a: Close does not wait for it (`TestSetAllowlistRefusedBounded`) | `TestSetAllowlistRefusedAbandonedBounded` | `TestSetAllowlistRefusedAbandonedBounded` | obs | `TestSetAllowlistRefusedFails` | mem | `TestSetAllowlistRefusedFails` | `TestSetAllowlistRefusedBounded` | cyc |

### controller

| Callback | C1 | C2 | C3 | C4 | C5 | C6 | C7 | C8 | C9 | C10 | C11 | C12 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| OnState | `TestOnStateDoesNotHoldTheLifecycle` | `TestCallbacksMayUseTheDevice`, `TestCallbacksMayCallOtherAPIs` | `TestCallbacksMayCallOtherAPIs` | `TestCloseFromOnState` | `TestOnStateBlockedAcrossReconnects`; guard `TestQueueNeverWaits` | `TestOnStateBlockedAcrossReconnects` | obs | `TestCallbackFailures` | mem | `TestCallbackFailures` | `TestOnStateBlockedAcrossReconnects` | cyc |
| OnAlarm | `TestOnAlarmDoesNotWithholdTheAck` | `TestCallbacksMayUseTheDevice`, `TestCallbacksMayCallOtherAPIs` | `TestCallbacksMayCallOtherAPIs` | `TestCloseFromOnState` (the same notification goroutine and Close path) | `TestOnStateBlockedAcrossReconnects` (the queue it shares) | `TestOnStateBlockedAcrossReconnects` (the same goroutine) | obs (the alarm is acknowledged before) | `TestCallbackFailures` | mem | `TestCallbackFailures` | `TestCloseAbandonsOnAlarm` | cyc |
| OnInput | `TestOnInputBlockedAcrossReconnects` | `TestCloseFromOnInput` | `TestCloseFromOnInput` (`Input`, `SetOutput`, `State`, `Stats`) | `TestCloseFromOnInput` (`Device.Close` and `Controller.Close`) | `TestOnInputBlockedAcrossReconnects` (merged and counted) | `TestOnInputBlockedAcrossReconnects` | obs | `TestOnInputFailures` | mem | `TestOnInputFailures` | `TestOnInputBlockedAcrossReconnects` | cyc |
| Metrics | `TestMetricsDoNotWithholdTheAck`, `TestMetricsDoNotHoldTheLifecycle` | `TestCallbacksMayCallOtherAPIs` | `TestCallbacksMayCallOtherAPIs` | `TestCloseFromObservers` | `TestRefusedAdmittedWhileMetricsBlocks` | life | obs | `TestObservationFailureLogged` | mem | `TestObservationFailureLogged` | `TestCloseAbandonsMetrics` | `TestControllerCallbacks` (nothing observed) |
| Allowlist.Refused | `TestReparameterizeRefusedBlocking`, `TestBlockedRefusedDoesNotStopMetrics` | `TestReparameterizeRefusedReentrant`, `TestRefusedReentrantThroughTheApplicationsLock` | `TestRefusedOnTheControllersGoroutine` | `TestCloseFromObservers` | `TestBlockedRefusedDoesNotStopMetrics`, `TestRefusedAbandonedBounded` | `TestRefusedAbandonedBounded` | obs | `TestRecordClientWith` | mem | `TestRecordClientWith` | `TestBlockedRefusedDoesNotStopMetrics`; the application's calls: `TestRefusedBoundedByTheCallersContext` | `TestControllerCallbacks` |

### rpc, alarm, lldp, mrp, l2, store

| Callback | C1 | C2 | C3 | C4 | C5 | C6 | C7 | C8 | C9 | C10 | C11 | C12 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| rpc.Server Handler | `TestServerHandlerMayUseTheServer`, `TestServerCancel` | `TestServerHandlerMayUseTheServer` | `TestServerHandlerMayUseTheServer` (a Client call to the same server) | `TestServerCloseFromHandler` | `TestServerWorkerWaitBounded`, `TestNewerCallOnExecutingActivityRefused`, `TestServerBusy` | n/a: a handler is abandoned only by Close; until then it keeps its worker, so at most Workers run (C5) | `TestServerCloseFromHandler`, `TestServerCloseAbandonsHandler` (nothing is sent for it) | dec | mem | `TestServerGuardsHandler` | `TestServerCloseAbandonsHandler` | cyc |
| alarm OnData, OnErr | `TestSlowApplication`, `TestErrDoesNotHoldTheManager` | `TestOnDataMaySend`, `TestOnErrMayUseTheEndpoint` | n/a: they run with no lock of the endpoint or manager held (`TestOnDataMaySend`, `TestOnErrMayUseTheEndpoint`) | `TestCloseFromOnData`, `TestOnErrMayUseTheEndpoint` | `TestSlowApplication` (queue of 32, then Busy) | n/a: an endpoint has one generation; each counts its abandoned call (EndpointStats.Abandoned) | obs | `TestCallbackFailuresAreContained` | mem | `TestCallbackFailuresAreContained` | `TestCallbackStats` | cyc |
| lldp Local | `TestBlockedLocalDoesNotStopTheAgent`, `TestLocalTimeoutAnnouncesTheLastGood` | `TestCloseAbandonsLocal` | n/a: it runs without the agent's lock | `TestCloseAbandonsLocal` | `TestLocalTimeoutAnnouncesTheLastGood` | `TestLocalTimeoutAnnouncesTheLastGood` | `TestLocalTimeoutAnnouncesTheLastGood` | dec | mem | `TestLocalFailureDoesNotReachSendNow` | `TestCloseAbandonsLocal` | n/a: without Local the agent sends nothing |
| lldp OnChange | `TestOnChangeDoesNotHoldTheAgent` | `TestOnChangeMayUseTheAgent` | n/a: it runs without the agent's lock | `TestCloseFromOnChange` | `TestNotificationStats` (coalesced) | life | obs | `TestOnChangePanicIsContained`, `TestNotificationStats` | mem | `TestOnChangePanicIsContained` | `TestNotificationStats` | cyc |
| mrp OnChange | `TestOnChangeDoesNotHoldTheRing` | `TestOnChangeMayReadStatus` | n/a: it runs without the entity's lock | `TestCloseFromOnChange` | `TestNotificationsCoalesceAndAbandon` | life | obs | `TestOnChangePanicIsContained`, `TestNotificationFailuresCounted` | mem | `TestOnChangePanicIsContained` | `TestNotificationsCoalesceAndAbandon` | cyc |
| l2.Matcher | `TestMatcherBlocksItsSubscriptionOnly` | `TestMatcherMayUseTheMux` | `TestMatcherMayUseTheMux` | `TestMatcherMayUseTheMux` | sync | sync | n/a: Recv waits for it; it is never abandoned | dec | mem | `TestMatcherPanicSkipsTheFrame`, `TestMatcherFailedCounted` | `TestMatcherMayUseTheMux` (Mux.Close while it blocks) | n/a: there is no unset Matcher; a subscription without one (`SubscribeSelector`) runs no callback |
| store.DirOptions.OnRecover | `TestBlockedOnRecoverHoldsItsLoadOnly` | `TestOnRecoverMayUseTheDir` | `TestOnRecoverMayUseTheDir` | n/a: a Dir has no Close | sync | sync | obs | n/a: a run-time failure reaches the caller of Load (documented) | `TestDirRecovery` | n/a: as C8 | sync | cyc |

### rt

| Callback | C1 | C2 | C3 | C4 | C5 | C6 | C7 | C8 | C9 | C10 | C11 | C12 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| ProviderConfig Fill, Send | `TestTickDoesNotWaitForTheApplication`, `TestFillOverrunKeepsTheLastGood`, `TestSendOverrunAndFailures` | `TestProviderReentrancy` | `TestProviderReentrancy` | `TestProviderCloseAbandons` | `TestFillOverrunKeepsTheLastGood` | `TestFillOverrunKeepsTheLastGood` | `TestFillFailuresChangeNothing`, `TestProviderCloseAbandons` | dec | mem | `TestApplicationFailureDoesNotReachTick`, `TestFillFailuresChangeNothing`, `TestSendOverrunAndFailures` | `TestProviderCloseAbandons` | `TestProviderTickAllocs` |
| Provider.Update fn | `TestBlockingUpdateDoesNotStopTheScheduler` | `TestUpdateReentrancy` | `TestUpdateReentrancy` | n/a: Close takes no lock fn could hold; fn runs on the caller's goroutine | sync | sync | n/a: Update waits for fn | dec | mem | `TestUpdateAndReadFailures` | sync | `TestCyclicPathAllocs` |
| Consumer.OnUpdate | `TestOnUpdateDoesNotHoldTheDispatcher`, `TestConsumerUpdateOutsideTheLock` | `TestConsumerUpdateOutsideTheLock` | `TestConsumerUpdateOutsideTheLock` | `TestConsumerCloseAbandons` | `TestOnUpdateOverrun` | life | obs | `TestOnUpdateFailuresAreContained`, `TestOnUpdateFailedCounted` | mem | `TestOnUpdateFailuresAreContained` | `TestConsumerCloseAbandons` | `TestCyclicPathAllocs`, `TestConsumerHandleAllocs` |
| Consumer.Read fn | `TestBlockingReadDoesNotStopTheCyclicPath` | `TestReadReentrancy` | `TestReadReentrancy` | n/a: as Update | sync | sync | n/a: Read waits for fn | dec | mem | `TestUpdateAndReadFailures` | sync | `TestCyclicPathAllocs` |

### Loggers

Every component but `controller.RecordClient` logs through a bounded
queue of its own (`internal/logx.Lane`); the controller and the device
pass theirs to their parts. The lane's rows: logx `TestLaneNeverWaits`
(C1, C5, C11: never waits, drops counted, Close at its bound),
`TestLaneLoggerFailures` and `TestLoggerPanicKeepsTheProcess` (C8, C10),
`TestLaneLevel` and `TestLevelEnablerFilters` (C12: entries of a level the
Logger does not take are not built). The rows below check that each
component logs through it: a Logger that blocks leaves the component
working and its Close bounded (C1, C11).

| Component | C1, C11 with a blocked Logger | Other rows |
|---|---|---|
| device | `TestLoggerBlockedAtExpiryOtherARRuns`, `TestSRWithABlockedLogger`, `TestLoggingLane`, `TestLoggingLaneAcyclic` | C8 `TestLoggingLane`; C12 `TestCyclicPathAllocatesNothingWithALogger`, `TestNopLoggerHasNoLane` |
| controller | `TestLoggingLane` | C8 `TestLoggingLane` |
| dcp Responder | `TestResponderLoggerDoesNotStopIdentify` | |
| dcp Client | `TestClientLoggerDoesNotStopTheClient` | |
| rpc Server | `TestServerLoggerDoesNotStopTheReadLoop` | |
| rpc Client | `TestClientLoggerDoesNotStopTheReadLoop` | |
| lldp | `TestBlockedLoggerDoesNotStopTheAgent` | |
| mrp | `TestBlockedLoggerDoesNotHoldTheRing` | |
| snmp | `TestBlockedLoggerDoesNotStopServe` | |
| l2/bridge | `TestBlockedLoggerDoesNotStopTheBridge` | |
| RecordClientOptions | n/a: the client has no goroutine and no Close; the Logger runs on the goroutine of the refused call, which it holds alone (documented) | |

For every Logger, C2 to C4, C6, C7 and C9 do not apply: a Logger is
given no component to call, it is served by one lane goroutine for the
component's life, it decides nothing and keeps nothing.

The end of an AR (one teardown per AR incarnation): device
`TestAbortARIsARequest` (the abort is admitted at once and refuses the AR;
the release follows), `TestConcurrentAbortsOneTeardown` (`AbortAR`, the
watchdog, the controller's ERR PDU, a release and Close at once: one
teardown, one Closed report), `TestNewIncarnationKeepsItsResources` (a late
abort of a released AR leaves the new AR with its ARUUID alone),
`TestRerunWaitsForTheRelease`, `TestRequestAbortLifecycle`.

## The virtual network

`vnet` is an in-memory Ethernet switch: endpoints are `l2.Port`s, frames are
delivered to the destination (or flooded), and each endpoint can inject
faults with a seeded random source:

```go
n := vnet.New(42)
ep, _ := n.NewEndpoint(vnet.EndpointConfig{MAC: mac})
ep.SetFaults(vnet.Faults{Loss: 0.05, Duplicate: 0.01, Corrupt: 0.01, Reorder: 0.02, Delay: time.Millisecond, Jitter: 2 * time.Millisecond,
	Match: func(f []byte) bool { return true }})
ep.SetLinkUp(false)
n.AddTap(func(from *vnet.Endpoint, frame []byte) { /* observe */ })
```

`netstack` gives an endpoint ARP, IPv4 and UDP, so that DCE/RPC runs in
Ethernet frames on the same switch, and a test exercises the whole stack in
one process without privileges.

## Writing tests

- Prefer a test against a go-profinet peer on vnet over a mock: the e2e and
  the controller and device harnesses show how.
- A protocol fact learned from a reference implementation gets an interop
  check and a comment naming the implementation.
- Tests that depend on timing wait with deadlines (`eventually`), not
  sleeps, and stay correct under the race detector on a loaded machine.

## When CI runs

| Event | Workflow | What runs |
|---|---|---|
| Pull request | `pr.yml` | `docs.yml` (docsync, otfabric-policy) always; `ci.yml`, `interop.yml`, `kernel-mrp.yml` unless every changed file is documentation; then `OT Fabric Required Checks` |
| Push to a branch | none | nothing; dispatch `ci.yml`, `interop.yml`, `kernel-mrp.yml` to test a branch without a pull request |
| Push to `main` | `docs.yml` | the light checks; the merged commit was tested as the pull request's merge commit |
| Schedule | `extended.yml`, `interop.yml`, `kernel-mrp.yml` | the scheduled runs, on `main` |
| Release | `release.yml` | the release workflow tests the release commit again |

Documentation means an added or modified `*.md` file outside `.github/`, `testdata/` and `vendor/`, other than `AGENTS.md` and `CLAUDE.md`, and other than `gsdml/SCHEMA.md` and `docs/GSDML-TYPED.md`, which code reads or generates. A deleted or renamed document, or any other file, runs everything. `OT Fabric Required Checks` fails unless every job that applies succeeded; its summary lists them.
