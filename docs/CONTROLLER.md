# IO-Controller

`controller.Controller` connects to IO-Devices, parameterizes them and
exchanges their cyclic data: what a PLC does with the features of
conformance class A. This describes features, not certification.

## Setup

```go
port, _ := osport.Open("eth0", osport.Options{})
mux := l2.NewMux(port)
ctrl, err := controller.New(controller.Config{
	Mux:         mux,
	StationName: "plc-1",       // CMInitiatorStationName
	VendorID: 0xF000, DeviceID: 1, Instance: 1, // the controller's object UUID
	// ListenPacket: nil uses the OS's UDP stack; RPCPort: 34964
})
defer ctrl.Close() // releases every AR
```

The controller listens on UDP 34964 for the devices' ApplicationReady
(`RPCPort`; another port is announced in the ARRPCBlockReq).

## Adding a device

```go
d, err := ctrl.AddDevice(controller.DeviceConfig{
	StationName: "io-rack-1",
	Model:       m,                         // from gsdml.ToModel or written by hand
	IP:          suite, AssignIP: true,     // set the address with DCP if it differs
	ReductionRatio: 4,                      // 4 ms (send clock 1 ms)
	Parameters: []controller.Parameter{{Slot: 2, Subslot: 1, Index: 0x10, Data: []byte{0, 2}}},
	OnState: func(from, to controller.State, err error) { log.Printf("%s → %s %v", from, to, err) },
	OnAlarm: func(a controller.AlarmEvent) { log.Printf("alarm %s slot %d", a.Notification.Type, a.Notification.Slot) },
})
err = d.WaitState(ctx, controller.StateRunning)
```

Each device runs its lifecycle on its own goroutine (see
[ARCHITECTURE.md](../ARCHITECTURE.md#the-controller)):
Resolving (DCP Identify by name, optional Set IP) → Connecting → Parameterizing
(the `Parameters`, PrmEnd) → WaitApplicationReady → Running. A failure in any
state returns to Offline and retries after a backoff (`ReconnectMin` 200 ms,
doubling to `ReconnectMax` 10 s; `ReconnectJitter`, 0 to 1, shortens each
wait randomly by up to that fraction so that many devices that failed
together do not reconnect in step). `d.Close()` releases the AR and removes the
device.

| `DeviceConfig` | Default | |
|----------------|---------|--|
| `SendClockFactor`, `ReductionRatio` | 32, 4 | the cycle: 4 ms |
| `WatchdogFactor`, `DataHoldFactor` | 10, 10 | see [CYCLIC.md](CYCLIC.md#why-the-default-hold-is-10-cycles) |
| `Advanced` | false | advanced startup with RT_CLASS_2 (pnio-rs needs it); legacy with RT_CLASS_1 otherwise |
| `ActivityTimeout` | 10 s | CM initiator activity timeout |
| `RTATimeoutFactor`, `RTARetries` | 5 (500 ms), 3 | alarm transport |
| `RPCTimeout` | 5 s | each RPC call |

## Running

```go
d.SetOutput(2, 1, out, pnio.IOxSGood)
d.SetRun(false)        // the application stops: ProviderState STOP, outputs' IOPS bad
d.SetRun(true)         // it runs again: the outputs as last set
in, iops, ok := d.Input(1, 1)
b, err := d.ReadRecord(ctx, controller.Record{Slot: 1, Subslot: 1, Index: 0x10}, 0)
err = d.WriteRecord(ctx, controller.Record{Slot: 2, Subslot: 1, Index: 0x10}, []byte{0, 3})
im0, err := d.ReadIM0(ctx)
diags, err := d.ReadDiagnosis(ctx)
info, ok := d.AR()     // AR UUID, IOCRs, layout
diff := d.ModuleDiff() // what the device reported as different
st := d.Stats()        // connects, aborts, alarms, provider, consumer, cycle jitter
```

Alarms are acknowledged by the controller before `OnAlarm` is called.
A device whose real configuration differs still runs; the ModuleDiffBlock
says which submodules are wrong, and their IO data has IOPS bad.

## Without a lifecycle: engineering access

```go
rc := controller.NewRecordClient(ctrl.RPC(), &net.UDPAddr{IP: ip, Port: rpc.Port}, pnio.ObjectUUID(inst, devID, vendorID))
im0, err := rc.ReadIM0(ctx, rpc.NilUUID, 0, 1) // ReadImplicit: no AR
sar, err := rc.OpenSupervisor(ctx, controller.SupervisorConfig{InitiatorMAC: mux.HardwareAddr(), InitiatorObject: ctrl.ObjectUUID()})
err = sar.Write(ctx, controller.Record{Slot: 2, Subslot: 1, Index: 0x10}, data)
err = sar.Release(ctx)
```

A device access AR (IOSAR) gives read and write access without IO data;
devices that do not support it (p-net) reject it. All calls of one AR use
the RPC activity of its Connect.

## Restricting what the controller sends

```go
ctrl, err := controller.New(controller.Config{Mux: mux, Allowed: &controller.Allowlist{
	Operations:  []controller.Operation{controller.OpConnect, controller.OpPrmEnd, controller.OpRead, controller.OpReadImplicit},
	ReadIndexes: []controller.IndexRange{{First: 0x0000, Last: 0x7FFF}, {First: 0xAFF0, Last: 0xAFFF}},
	Refused:     func(r controller.Refusal) { audit(r) },
}})
rc, err := controller.NewRecordClientWith(ctrl.RPC(), addr, object, controller.RecordClientOptions{Allowed: &readOnly})
```

`Config.Allowed` (since v0.27.0) is a local allow-list of what the
controller sends: by operation class, record index range and, with
`OpDCPSet` and `DCPBlocks`, DCP Set block. A request outside it returns a
`*controller.NotAllowedError` (`profinet.ErrNotAllowed`) before anything is
sent, is reported to `Refused` and logged, and is no `Metrics.OnRecord`.
`AddDevice` refuses a device whose startup it does not allow, and
`Reparameterize` checks every step before PrmBegin, and before it waits
for a re-parameterization of the device in progress: `Refused` runs with
no lock of the device held, and may call `Reparameterize`. A Release is never
refused. A `RecordClient` of the application's takes one with
`NewRecordClientWith`. What it covers and what it does not: SECURITY.md,
"What a controller may send".

`DeviceConfig.RejectDCPSet` sets RejectDCPsetRequests in the AR's
properties: a device that honours it (go-profinet's does) refuses DCP Set
requests, of any tool, while the AR exists. It is one capability of
PROFINET Security Class 1, not the class, and authenticates nothing
([SECURITY.md](../SECURITY.md#profinet-security-classes)).

## Shared devices

Several controllers can share a device, each owning the submodules it
connects first. Give each controller a model with only its modules:

```go
cd, _ := ctrl.AddDevice(controller.DeviceConfig{StationName: "rack-1", Model: m.WithSlots(1, 3)})
```

A submodule another controller owns comes back in the ModuleDiff as locked
(`cd.ModuleDiff()`): the controller exchanges no data for it. When the
owner leaves, the device hands it over with a "Released" alarm; the
controller writes the submodule's `Parameters`, sends PrmEnd (plug) and,
on the device's ApplicationReady (plug), exchanges its data from then on.

## Re-parameterization, port checks and MRP

`cd.Reparameterize(ctx, params)` re-parameterizes a running AR: PrmBegin,
the record writes, PrmEnd and the device's ApplicationReady while cyclic
data goes on; the parameters replace the device's `Parameters` for later
reconnects. Devices that refuse PrmBegin (p-net, pnio-rs) keep running
with their old parameters. `DeviceConfig.PeerChecks` writes CheckPeers
(the expected neighbor of a port) before PrmEnd, and `DeviceConfig.MRP`
(`MRPSetting`) the MRP role of a multiport device (client, manager or
off). `DeviceConfig.SystemRedundancy` connects an S2 AR set: an
experiment, not interoperable ([LIMITATIONS.md](../LIMITATIONS.md)).

## Discovery and addressing

`ctrl.DCP()` is the controller's DCP requester ([DCP.md](DCP.md)): Identify,
Set the name and the IP address, Signal, ResetToFactory.

The controller listens for DCP Hello requests: a Hello that names a
configured device which is not connected starts its connection at once,
with the MAC and IP address from the Hello and without an Identify, instead
of waiting for the next attempt. A Hello stands in for an Identify for 3 s;
one without an IP address is not used. `DeviceStats.Hellos` counts the
connections a Hello started; `Config.IgnoreHello` turns this off.
