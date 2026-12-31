# Support, feature and interop matrix

What go-profinet supports, on what, how each feature is tested, and against
what. Status: go-profinet v0.34.2 (2026-12-14; v0.34.0's library with test and interop updates); profinetctl v0.24.8 pins
go-profinet v0.34.1. Main pins
profinet-interop v0.20.4 (contract 1.8, pnio-rs v0.2.1, tshark 4.4.19 and its `fields`, the
profinet-py controller's records of any API and p-net's profile-records
variant; its mrp image
carries one microchip-ung/mrp fix, microchip-ung/mrp#4, since v0.9.1;
scapy 2.8.0).

The interop evidence is that of go-profinet v0.34.1:

- The interop matrix below, published in profinet-interop v0.20.4, was
  generated on 2026-12-14 from 48 test runs of go-profinet v0.34.1
  (54eaa9c) with the images of profinet-interop v0.20.3 (pnio-rs v0.2.1):
  Interop run 49230100233 and Kernel MRP run 49230104713. The matrix has
  402 checks: 383 pass, 0 fail, 5 n/a and 14 peer deviations (one of
  umrp's is timing dependent: the check records it only when it sees it
  within 3 s; v0.20.2's run did not, v0.20.4's did).
- The Interop and Kernel MRP workflows run on pull requests that change
  code, weekly and by hand, not on pushes to `main`; a release is
  covered by the pull request run of its tree.
- go-profinet's controller is tested against an independent device in a
  non-zero API. p-net is built for two APIs, with its sample application
  patched to pass each slot's API. In API 0x4E01 the test covers the
  Connect, records, APIData, RealIdentificationData and cyclic data
  (`TestPnetAPI`, profinet-interop v0.12.0).
- go-profinet's device is tested against an independent controller in a
  non-zero API: profinet-py, unmodified, with slot 3 in API 0x4E01. The
  test covers the Connect from its GSDML, cyclic data, records, APIData,
  RealIdentificationData for that API and the refusal of reads in another
  API (`TestProfinetPyAPI`, profinet-interop v0.13.0).
- Profile records (0xB000–0xBFFF): go-profinet's device is tested
  against profinet-py, which reads and writes 0xB600 in API 0x4E01 and
  meets the device's refusals (`TestProfinetPyAPI`, profinet-interop
  v0.14.0): their transport and access rules, not a profile's meaning.
  The controller side is tested against p-net extended by OT Fabric
  (profinet-interop's profile-records variant, not counted as
  independent): 0xB600 written at Connect and in Data in API 0x4E01 and
  read back, with tshark's addressing and payload checks
  (`TestPnetProfile`, profinet-interop v0.15.0). Unmodified p-net refuses profile records, so no
  unmodified independent IO-Device in profinet-interop accepts one
  (sections 2 and 5, [INTEROPERABILITY.md](../INTEROPERABILITY.md)).

How go-profinet compares with other PROFINET stacks is
in the [README](../README.md#go-profinet-vs-p-net-pnio-rs-profinet-py-and-the-pi-community-stack);
what is out of scope in [LIMITATIONS.md](../LIMITATIONS.md).

None of this is a conformance claim: no PI test has been run, nothing is
certified, and no measured time is a real-time guarantee
([PI-MEMBERSHIP.md](PI-MEMBERSHIP.md)).

## 1. Versions

| go-profinet | Go | profinet-interop (contract) | profinetctl | Supported |
|---|---|---|---|---|
| **v0.34.2** | 1.26 or later (CI: 1.26–1.27) | v0.20.4 (1.8) | v0.24.8 (on v0.34.1, the same library) | **yes** |
| v0.24.0 | 1.26 or later (CI: 1.26–1.27) | v0.15.0 (1.5) | v0.22.0 | no: only the latest release is supported (SECURITY.md); v0.24.1 to v0.33.3 are in RELEASE.md |
| v0.23.0 | 1.26 or later (CI: 1.26–1.27) | v0.15.0 (1.5) | v0.21.0 | no: v0.24.0 resolves configurations with configurable submodules (`gsdml.Configuration`) |
| v0.22.1 | 1.26 or later (CI: 1.26–1.27) | v0.11.1 (1.4) | none | no: v0.23.0 refuses configurations that need configurable submodules |
| v0.22.0 | 1.26 or later (CI: 1.26–1.27) | v0.11.0 (1.4) | v0.19.0–v0.20.1 | no: v0.22.1 checks the addresses of converted models in the corpus run (no library change) |
| v0.21.0 | 1.26 or later (CI: 1.26–1.27) | v0.10.0 (1.4) | v0.18.0 | no: v0.22.0 accepts parameter records in the profile range 0xB000–0xBFFF |
| v0.20.0 | 1.26 or later (CI: 1.26–1.27) | v0.9.2 (1.3) | none | no: v0.21.0 answers APIData (0xF821) itself |
| v0.19.0 | 1.26 or later (CI: 1.26–1.27) | v0.9.2 (1.3) | none | no: v0.20.0 sends the submodule APIs of a GSDML file |
| v0.18.0 | 1.26 or later (CI: 1.26–1.27) | v0.9.2 (1.3) | none | no |
| v0.17.0 | 1.26 or later (CI: 1.26–1.27) | v0.9.2 (1.3) | v0.17.0, v0.17.1 | no: v0.18.0 makes `Check` run the parameter record rules |
| v0.16.0 | 1.26 or later (CI: 1.26–1.27) | v0.9.2 (1.3) | none | no |
| v0.15.0 | 1.26 or later (CI: 1.26–1.27) | v0.9.2 (1.3) | none | no |
| v0.14.1 | 1.26 or later (CI: 1.26–1.27) | v0.9.2 (1.3) | v0.15.1, v0.16.0 | no |
| v0.14.0 | 1.26 or later (CI: 1.26–1.27) | v0.9.0 (1.3) | v0.15.0 | no |
| v0.13.0 | 1.26 or later (CI: 1.26–1.27) | v0.9.0 (1.3) | none | no |
| v0.12.0 | 1.26 or later (CI: 1.26–1.27) | v0.8.0 (1.3) | v0.14.0 | no |
| v0.11.0 | 1.26 or later (CI: 1.26–1.27) | v0.8.0 (1.3) | none | no: v0.12.0 refuses GSDML input it used to turn into defaults |
| v0.10.0 | 1.26 or later (CI: 1.26–1.27) | v0.8.0 (1.3) | v0.13.1 | no: v0.11.0 changes the ModuleDiffBlock of the device |
| v0.9.1 | 1.26 or later (CI: 1.26–1.27) | v0.8.0 (1.3) | v0.11.1–v0.13.0 | no: v0.10.0 bounds work and memory and fixes lifecycles |
| v0.9.0 | 1.26 or later (CI: 1.26–1.27) | v0.8.0 (1.3) | v0.11.0 | no: v0.9.1 fixes the DCP responder |
| v0.8.1 | 1.26 or later (CI: 1.26–1.27) | v0.8.0 (1.3) | v0.10.1 | no: v0.9.0 bounds peers and files |
| v0.8.0 | 1.26 or later (CI: 1.26–1.27) | v0.7.1 (1.2) | v0.10.0 | no: v0.8.1 moves the interop pin to profinet-interop v0.8.0 (no code change) |
| v0.7.0 | 1.26 or later (CI: 1.26–1.27) | v0.7.1 (1.2) | v0.8.0, v0.9.0 | no: v0.8.0 fixes the alarm sequence numbers and ERR-RTA answers the recorded traffic showed |
| v0.6.0 | 1.23 or later (CI: 1.23–1.26) | v0.6.0 (1.2) | v0.6.0 | no: v0.7.0 raises the Go floor and refuses out-of-range values |
| v0.5.1 | 1.23 or later | v0.4.1 (1.2) | v0.3.2 | no: v0.6.0 only adds API (apidiff: compatible) |
| v0.5.0 | 1.23 or later | v0.4.0 (1.2) | v0.3.1 | no |
| v0.4.0 | 1.23 or later | v0.3.0 (1.1) | v0.3.0 | no |
| < v0.4.0 | 1.23 or later | ≤ v0.2.1 | ≤ v0.2.x | no |

From v0.6.0 the three repositories are released together with the same
version number: profinetctl v0.6.0 is built on go-profinet v0.6.0, whose
interop suite runs profinet-interop v0.6.0. A patch release of one of them
does not move the others.

Security fixes go into the latest minor version only ([SECURITY.md](../SECURITY.md)).
go-profinet is pre-1.0: a minor version may change the API, and its notes
say so (apidiff against the previous release, [RELEASE.md](../RELEASE.md)).

## 2. Platforms

| Platform | Raw Ethernet backend | Tested in CI | Notes |
|---|---|---|---|
| Linux amd64, arm64 | AF_PACKET (`l2/afpacket`), allocation-free; an IPv4 UDP/TCP checksum the kernel left to offload (`TP_STATUS_CSUMNOTREADY`) is completed | the full test suite with the race detector; real veth pairs (`make l2-test`); Interop; Kernel MRP in micro-VMs | `CAP_NET_RAW` (and `CAP_NET_ADMIN` to set an IP) |
| macOS amd64, arm64 | BPF (`l2/bpf`) | the full test suite; a real feth pair | root or access to `/dev/bpf*` |
| FreeBSD and other BSDs | BPF (`l2/bpf`) | cross-compiled only | |
| Windows amd64, arm64 | Npcap (`l2/npcap`) | the full test suite (in-memory network) | not run against Npcap (the hosted runners have none) |
| any (tests, simulation) | in-memory network (`vnet`) | everything | no privileges, seeded faults |

Every library package is pure Go with the standard library only.

## 3. Feature support

✅ supported · ◐ partly (see the notes) · 🧪 experimental (off by default,
not interoperable) · ⚙ codec only (encode and decode, no behaviour) · —
not implemented · n/a not applicable. **E2E**: a go-profinet controller
and device (or several devices) exercise it on the in-memory network, with
seeded faults where it takes network input. **Independent**: software that
is not go-profinet exchanged it with go-profinet in profinet-interop's
matrix (section 5).

| Feature | Device | Controller | profinetctl | E2E | Independent |
|---|:---:|:---:|:---:|:---:|---|
| DCP Identify, Get, Set (name, IP; temporary, permanent), Signal, ResetToFactory | ✅ responder | ✅ requester | ✅ | ✅ | p-net, pnio-rs, profinet-py, pnio-dcp |
| DCP Hello, DeviceInitiative | ✅ | ✅ | ✅ `hello listen` | ✅ | p-net |
| DCP DHCP blocks | ◐ codec; Set through a handler | ◐ codec | — | ✅ | decoders only |
| DCP read-only mode, rate limits, audit | ✅ | n/a | n/a | ✅ | n/a (local policy) |
| LLDP with the PNO TLVs, neighbor table; the device announces a TTL of 21 s (p-net v2.0.0's value; v0.25.0) | ✅ | ✅ reads PDRealData | ✅ `lldp neighbors`, `topology` | ✅ | p-net (`ea5e554`, before its 21 s change); pnio-rs v0.2.0 (`TestPnioRsLLDP`, and its PDPortDataReal and PDRealData read by the controller); Net-SNMP (LLDP-MIB) |
| Connect: IOCARSingle, legacy (RT_CLASS_1) and advanced (RT_CLASS_2) startup | ✅ | ✅ | ✅ `connect`, `ar` | ✅ | p-net, pnio-rs, profinet-py |
| Device access AR (IOSAR) | ✅ | ✅ | ✅ record and I&M commands | ✅ | profinet-py |
| Records: user, I&M0–4, WriteMultiple, ReadImplicit, ModuleDiff, identification, diagnosis, RecordInputData and RecordOutputData (0x8028, 0x8029 since v0.33.0) | ✅ | ✅ | ✅ | ✅ | p-net, pnio-rs, profinet-py; 0x8029: p-net (decoded), profinet-rs (verifies its safe shutdown with it) |
| APIData (0xF821): the APIs of a device, within an AR or implicitly (`RecordClient.ReadAPIData`) | ✅ | ✅ | ✅ `device info` (v0.18.0) | ✅ | p-net (API 0, outside and inside an AR); tshark decodes a two-API block's values (`TestCodecDecoders`, `fields`) |
| Parameter records in the profile range 0xB000–0xBFFF (`pnio.Index.IsSubslotProfileIndex`): in a model, from and to GSDML, written at Connect, served and written by the device, the Handler for the ones the model lacks | ✅ | ✅ | — | ✅ (`TestProfileRecords`) | device: profinet-py reads, writes and reads back 0xB600 in API 0x4E01; reads in another API, a write of a read-only record and a write of the wrong length refused (`TestProfinetPyAPI`); controller: against p-net extended by OT Fabric (profinet-interop's profile-records variant, not independent: its profile-record handling is OT Fabric's), 0xB600 written before PrmEnd and in Data in API 0x4E01 and read back, undeclared profile indexes and a write of the wrong length refused by its application, tshark checking the API, slot, subslot and the 16 octets of every 0xB600 request and answer (`TestPnetProfile`); unmodified p-net hands the application indexes up to 0x7FFF only and refuses 0xB600 (DF 80 B4 02); tshark decodes a Write of 0xB600 in API 0x4E01 with its values (`TestCodecDecoders`, `fields`) |
| Submodules of an API other than 0 (`model.Submodule.API`, GSDML `VirtualSubmoduleItem` `API`): expected and real identification, IOCR data objects, records, ModuleDiff, diagnosis and alarms addressed by (API, slot, subslot) | ✅ | ✅ | ✅ `device info` discovers APIs via APIData and reads 0xF000 per API (v0.18.0; warns when unavailable); `record read`/`write` take `--api`; `im read --api` and `diagnostics --api` address a submodule in its API (v0.20.0) | ✅ | controller: p-net with the IO module in API 0x4E01: Connect, records, APIData, RealIdentificationData (0xE001, 0xF000, 0xC001, 0x8001), cyclic data with the IO module's input in API 0x4E01 (IOPS good, its data changing) (`TestPnetAPI`; p-net built for two APIs, its sample patched to pass each slot's API); device: profinet-py with slot 3 in API 0x4E01: Connect from go-profinet's GSDML, cyclic data, records written and read, reads in API 0 and 0x4E02 refused with invalid area/API, APIData, RealIdentificationData (0xF000, 0xC001, 0x8001; 0x8001 in API 0 refused), profile records 0xB600 and read-only 0xB900 (`TestProfinetPyAPI`) |
| Alarms: both priorities, process and diagnosis, acknowledgement | ✅ | ✅ | ✅ `alarms` | ✅ chaos | p-net, profinet-py |
| Diagnoses as a set: an identical `AddDiagnosis` sends nothing, a changed one replaces the active one; the AlarmSpecifier's fault bits from the active diagnoses, so a maintenance diagnosis advertises no fault; qualified diagnoses in USI 0x8003 (v0.25.0) | ✅ | n/a | n/a | device tests | none: identity, update and summary follow p-net v2.0.0's source (issues 2729, 2727), not tested against it (the harness builds `ea5e554`) or the standard (docs/DIAGNOSTICS.md) |
| Cyclic data RT_CLASS_1/2, IOPS/IOCS, DataStatus, watchdog | ✅ | ✅ | ✅ `io` | ✅ | p-net (1 ms), pnio-rs, profinet-py |
| `controller.DeviceConfig.OnInput` and `device.Config.OnOutput` (v0.35.0): the application is called when cyclic data, an IOPS, an IOCS or the DataStatus changed, for an AR's first frame and at its end | ✅ `OnOutput` | ✅ `OnInput` | — | ✅ (`TestInputOutputEvents`); device `TestOnOutput`, controller `TestOnInput` | n/a (local) |
| The controller's RUN or STOP at the device: `device.ARInfo.OutputStatus`, the DataStatus of the newest output frame (v0.35.0) | ✅ | n/a | — | device tests (`TestOutputStatus`) | none: no independent controller in the matrix is put in STOP |
| The application's RUN or STOP at the controller: `controller.Device.SetRun` (v0.35.0): ProviderState STOP and every output's IOPS bad, the AR kept | n/a | ✅ | — | ✅ (`TestApplicationStop`, read through `ARInfo.OutputStatus`) | none: checked against go-profinet's own device only; the bad IOPS follows CODESYS's documentation, the standard's text was not read |
| Data hold time from the peer's first qualifying frame (valid or backup; invalid primary frames fail the frame guard); the device waits in WaitData for the controller's first qualifying output frame, bounded by the CM activity timer, which Read, Write and Control requests stop and their responses restart; the trigger read (0xFBFF) (v0.32.0; draft PN-AL-Protocol V2.4MU5 and rt-labs p-net, published edition not checked; [LIMITATIONS.md](../LIMITATIONS.md#timing)) | ✅ | ✅ | — | ✅ | p-net (go-profinet as controller), pnio-rs and profinet-py (go-profinet as device) start cyclic data with it (profinet-interop v0.16.1, `TestPnetController`, `TestPnioRsController`, `TestProfinetPyController`); late outputs from go-profinet's controller (a test-only hook, 1 s, 3 s and 12 s after the ApplicationReady) keep the AR at p-net and pnio-rs within the 10 s CM activity timeout, p-net aborts at it as go-profinet's device does, and pnio-rs does not bound the wait (`TestFirstOutputPnet`, `TestFirstOutputPnioRs`, [docs/research/FIRST-OUTPUT-DELAY.md](research/FIRST-OUTPUT-DELAY.md)); an independent controller whose outputs start late (CODESYS, issue #148) is not in the matrix |
| Shared device (several IOCARs, one owner per submodule) | ✅ | ✅ | ◐ `connect --slot` | ✅ | p-net |
| Re-parameterization in Data (PrmBegin … PrmEnd) | ✅ | ✅ | ✅ `connect --reparam` | ✅ | profinet-py (p-net, pnio-rs refuse PrmBegin) |
| Port checks (CheckPeers), boundaries, topology check | ✅ | ✅ | ✅ `--peer-check`, `topology check` | ✅ | p-net |
| Multiport device (software bridge) | ✅ | n/a | n/a | ✅ | umrp, microchip-ung/mrp forward through it |
| MRP client and manager, PROFINET MRP records | ✅ | ✅ writes the role | ✅ `--mrp-role`, `mrp status` | ✅ | umrp; microchip-ung/mrp (kernel) |
| MRP automatic manager (MRA) | ✅ configuration only | n/a | ◐ `mrp status` shows the acting role | ✅ | umrp; microchip-ung/mrp (kernel) |
| SNMP agent v1/v2c (MIB-II, LLDP-MIB) | ✅ | n/a | — | ✅ | Net-SNMP |
| Security Class 1 capability (not Security Class 1): RejectDCPsetRequests (ARProperties bit 27; v0.28.0); see SECURITY.md | ✅ refuses DCP Set but Signal while such an AR exists; the refusal of the Start/Stop brackets is an interoperability interpretation pending PI's text | ✅ `DeviceConfig.RejectDCPSet` | — | ✅ (`TestSecurityClass1Parts`) | none run: tshark 4.6.10 (local, not profinet-interop's 4.0.17, which predates the field) decodes go-profinet's Connect as "RejectDCPsetRequests: Rejected"; behaviour as p-net 67301c5fc7's source, not run (its public tree does not build) |
| Security Class 1 capability (not Security Class 1): CIMSNMPAdjust (0x8200) and CIMSNMPReal (0x8201) records (v0.28.0) | ◐ opt-in `SNMPConfig.Adjustable`; read-write access serves reads only (the agent is read-only); an empty name keeping the current one is an interoperability interpretation pending PI's text | ⚙ `pnio.CIMSNMPAdjust`, `CIMSNMPReal` with the generic record write | — | ✅ (`TestSecurityClass1Parts`) | none run: tshark 4.6.10 (local) decodes go-profinet's write and read without an expert note; behaviour as p-net 67301c5fc7's source, not run |
| Persistence of name, IP, DHCP options, I&M | ✅ | n/a | n/a | ✅ restart, corruption | n/a (local) |
| GSDML: parse, validate, check, model, generate, GSDX inspection | ✅ library | ✅ library | ✅ `gsdml` | ✅ fixtures | pnio-rs's GSDML; profinet-py parses go-profinet's |
| GSDML configurable submodules (`UseableSubmodules`, `SubmoduleItemRef`, `SubmoduleList` with `SubmoduleItem` and `PortSubmoduleItem`): a catalog of them per DAP and module, a configuration that plugs modules and chooses a submodule per subslot, resolved into a validated `model.Device` (`gsdml.NewConfiguration`, `Plug`, `Select`, `ClearSubslot`, `Resolve`); `PlanParameters` and `SubmoduleParameters` for the resolved model | ✅ library | ✅ library | ✅ `gsdml config`, `--plug-submodule` (v0.22.0) | ✅ fixtures: each rule and error path, two slots of one module with different submodules, a DAP's configurable port, equality with `ToModel` without configurable submodules; e2e: a go-profinet controller and device from a resolved model, with planned records of a configurable submodule written and read back, and a two-port device whose second port is configurable; local corpus (249 files, 779 DAPs): the default configuration resolves for 778 DAPs, all 68 `ToModel` refuses for a configurable submodule among them, and for 710 of the 711 it converts to `ToModel`'s plugged configuration (the other's model fails `model.Device.Validate`) | none: the reading of `FixedInSubslots`, `UsedInSubslots` and `AllowedInSubslots` is this package's, mirroring `ToModel`'s for slots, not checked against PI's specification or an engineering tool (LIMITATIONS.md, GSDML); no resolved model compared with an independent device |
| GSDML parameter records: fields, AllowedValues, ValueItem texts, records built from chosen values (`gsdml.SubmoduleParameters`, `ParameterRecord.Set`, typed setters, `Encode`, `Field`); record checks: layout, overlaps, defaults against AllowedValues (`ParameterRecord.Check`, and `gsdml.Check` for every record of a document) | ✅ library | n/a | — | ✅ fixture with hand-derived golden octets, fuzz | none: no engineering tool or captured parameter write compared yet |
| GSDML parameterization plan: records to write for a plugged model, checked against the device identity and slot rules, values only for Changeable fields, ordered by TransferSequence (`gsdml.PlanParameters`) | ✅ library | n/a | — | ✅ fixture; e2e: a plan written by the controller to a go-profinet device and read back | none: no plan written to an independent device; TransferSequence rule from ISO 15745-4 Amd 1 Table D.28 as the maintainer read it |
| GSDML conversion report: per device access point and module, why `ToModel` does or does not convert (`gsdml.AnalyzeModels`; outcomes converted, malformed, unsupported, resource_exhausted, with a reference and a module status per reference and a blocked flag per DAP; configurable submodules and the catalog modules `ToModel` leaves out, with why) | ✅ library | n/a | — | ✅ fixtures: equivalence with `ToModel` (structural and JSON), each outcome, reference and module errors apart, the aggregate record limit with and without a malformed module, configurable submodules and omitted modules | none: not yet run over a vendor corpus (profinet-interop) |
| GSDML typed model and schema validation, V1.0–V2.46 (`gsdml/typed`, `gsdml/versions`, `gsdml.CheckBytes`), generated from the reference schemas | ✅ library | ✅ library | — | ✅ fixtures, mutants | libxml2's xmllint agrees on every file and mutant of the differential test |
| System redundancy S2 | 🧪 | 🧪 | — | ✅ | none exists |
| RT_CLASS_UDP, MCR, PTCP delay frames | ⚙ | ⚙ | — | refusal | decoders only |
| Observability: `profinet.Metrics` callbacks, slog structured logging, per-component counters | ✅ | ✅ | ◐ `--debug` logs, `io statistics` | ✅ | n/a (local) |
| Reconnection with exponential backoff and jitter; DCP, RPC and alarm retransmission | n/a (RPC response cache) | ✅ | ✅ (library defaults) | ✅ chaos | n/a (local behaviour) |
| I&M5–I&M7, LogBook entries | — | — | — | — | — |
| IRT, PTCP synchronisation, isochronous mode, MRPD, MRP interconnection, TSN, PROFIsafe, security classes (the rest of class 1: signed GSD; classes 2 and 3), SXP, SNMPv3 | — | — | — | — | — |

## 4. API and engineering

How the library is built, the same way as the other OT Fabric Go
libraries (go-modbus, go-ethernetip, go-canbus, …):

| Area | go-profinet | Where |
|---|---|---|
| Dependencies | the standard library only; no cgo | `go.mod` |
| Errors | twelve sentinels in the root package (`ErrTimeout`, `ErrNotFound`, `ErrRejected`, …); typed errors that carry the protocol's codes (`*pnio.StatusError`, `*dcp.SetError`, `*rpc.Fault`, `*gsdml.ValidationError`) and match the sentinels with `errors.Is` | [ERRORS.md](../ERRORS.md) |
| Logging | `profinet.Logger`, `FieldLogger` (structured), `ContextLogger` (the entries of a request, with its context); adapters for `log/slog` and `log`; silent by default, never per cyclic frame | [OBSERVABILITY.md](../OBSERVABILITY.md) |
| Metrics | `profinet.Metrics` callbacks on controllers and devices (state changes, connects, aborts, records with durations, alarms, retries) plus pull counters on every component; security events (`Events`, allow-list refusals, DCP audits) on a queue of their own, losses counted apart in `CallbackStats.SecurityEvents` (OBS-R03, v0.34.0) | [OBSERVABILITY.md](../OBSERVABILITY.md#metrics), [examples/observability](../examples/observability/main.go) |
| Retries and backoff | DCP retransmission, RPC retransmission with at-most-once execution, RTA retransmission, the controller's reconnection with `profinet.Backoff` (exponential, jitter); record calls are not retried behind the application's back | [ERRORS.md](../ERRORS.md#retries-and-backoff) |
| Context and concurrency | every blocking call takes a `context.Context`; components are safe for concurrent use; `Close` returns within `CloseTimeout` plus one second (device, controller; since v0.34.0), waiting for application callbacks up to `CloseTimeout`, then abandoning and counting them, and does not wait for the callback it is called from; a DCP Set's decision and effects end at `dcp.Policy.SetTimeout` (2 s, the library's choice); no application function runs under a lock of the cyclic path; every callback's C1–C12 regression rows are in [TESTING.md](TESTING.md#callback-regression-evidence-policy-18); a device keeps 2 of its 8 RPC workers for requests that run no application code and refuses the others at once when 6 hold reservations or their source holds one | [API.md](../API.md#conventions) |
| Types | typed identifiers and enums (`pnio.Index`, `pnio.RTClass`, `controller.State`, `device.ARState`, `mrp.Role`, …) with `String` methods; codecs with `Append`/`Decode` pairs | [API.md](../API.md) |
| Tests | 97.2 % statement coverage (v0.8.1); race detector on every package; 34 fuzz targets; seeded chaos and chaos-monkey suites; a 25-run soak before every release; benchmarks | [TESTING.md](TESTING.md), [COVERAGE.md](COVERAGE.md) |
| Interop | independent stacks in containers, pinned by version and digest; every capture decoded by tshark and scapy | section 5, [INTEROPERABILITY.md](../INTEROPERABILITY.md) |
| Examples | 12 self-contained examples that CI runs, with their real output, and a device and a controller for a real interface | [examples/](../examples/README.md) |

## 5. Interop matrix

Each peer runs in a container of
[profinet-interop](https://github.com/otfabric/profinet-interop) against
go-profinet (the Interop workflow builds v0.20.4; the counts below are the
matrix of 2026-12-14, 48 test runs of go-profinet v0.34.1, published in
profinet-interop v0.20.4); every exchange is captured and decoded
by tshark and scapy. Full evidence, check by check:
[MATRIX.md](https://github.com/otfabric/profinet-interop/blob/v0.20.4/docs/MATRIX.md).

| Peer | go-profinet as | DCP | LLDP | AR, startup | Records, I&M | Alarms | Cyclic | Shared device | Port checks | Re-param. | MRP | MRA | SNMP | pass | fail | n/a | dev. |
|---|---|:---:|:---:|:---:|:---:|:---:|:---:|:---:|:---:|:---:|:---:|:---:|:---:|---:|---:|---:|---:|
| rt-labs p-net `ea5e554` (device) | controller | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ 1 ms | ✅ | ✅ | n/a¹ | | | | 83 | 0 | 1 | 1 |
| p-net `ea5e554`, profile-records variant (device; extended by OT Fabric, not independent) | controller | | | ✅ | ✅⁸ | | | | | | | | | 16 | 0 | 0 | 0 |
| pnio-rs v0.2.1 (device) | controller | ✅² | ✅² | ✅ | ✅³ | | ✅ | | | n/a¹ | | | | 32 | 0 | 2 | 0 |
| profinet-py 0.6.6 (controller) | device | ✅ | | ✅ | ✅⁴ | ✅ | ✅ | | | ✅ | | | | 59 | 0 | 1 | 1 |
| profinet-rs `c9b6f15`, crate 0.6.0 (controller; a port of profinet-py, not independent of it) | device | ✅⁹ | | ✅ | ✅ | ✅ | ✅ | | | | | | | 34 | 0 | 0 | 1 |
| pnio-dcp 1.2.0 (DCP tool) | device | ✅ | | | | | | | | | | | | 8 | 0 | 0 | 0 |
| umrp v4.0 (MRP node) | MRP node | | | | | | | | | | ✅ | ✅⁵ | | 32 | 0 | 0 | 2 |
| microchip-ung/mrp `177717e` on the Linux bridge (MRP node) | MRP node | | | | | | | | | | ✅⁶ | ✅ | | 31 | 0 | 1 | 0 |
| Net-SNMP 5.9.3 (SNMP manager) | device | | ✅ LLDP-MIB | | | | | | | | | | ✅ | 29 | 0 | 0 | 0 |
| tshark 4.4.19, scapy 2.8.0 (decoders) | every role | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | | | ✅ | ✅⁷ | ✅⁷ | ✅ | 59 | 0 | 0 | 9 |
| **total** | | | | | | | | | | | | | | **383** | **0** | **5** | **14** |

✅ tested and passing · ◐ partly · empty: the peer does not have the
feature. **n/a** and **dev.** are profinet-interop's outcomes: the peer
lacks a feature the test needs, or deviates in an attributed way:

1. p-net and pnio-rs refuse PrmBegin in Data; the AR keeps running.
2. pnio-rs (since v0.2.0) answers DCP Get, Set NameOfStation, Signal and
   ResetToFactory (`TestPnioRsDCP`), sends LLDP with the PNIO PortStatus
   and ChassisMAC TLVs (`TestPnioRsLLDP`) and serves PDPortDataReal
   (0x802A) and PDRealData (0xF841) (`TestPnioRsController`); v0.1.0
   answered Identify only.
3. pnio-rs has no diagnosis records.
4. profinet-py writes I&M1 with BlockLength 58 (one deviation; tshark
   4.0.17 also flagged the two padding octets as stray, 4.4.19 does not);
   it ignores a GSDML fixture's UsedInSlots (n/a).
5. umrp's MRA, as a client, keeps reclaiming the manager role.
6. The kernel flushes its FDB where the adapter cannot observe it. Runs in
   go-profinet's Kernel MRP workflow: micro-VMs with a Linux 6.12 built
   without switchdev, because the hosted runners' kernels refuse MRP on a
   software bridge.
7. tshark decodes every MRP frame; scapy has no MRP dissector (and no DCP
   DHCP block class), and Wireshark decodes the data of DHCP options 61
   and 255 only: decoder limits, recorded as deviations.
8. Profile records 0xB600 written at Connect and in Data in API 0x4E01
   and read back (`TestPnetProfile`). profinet-interop built this image
   from p-net with a local extension of its stack (profile indexes
   0xB000–0xBFFF to the application) and records it as not independent:
   unmodified p-net refuses profile records.

9. profinet-rs (a Rust port of profinet-py, so no second independent
   controller) sends DCP Signal with SignalValue 0x001E, likely an
   encoding defect of profinet-rs, which go-profinet refuses (the
   deviation). It reads 0x8029, which go-profinet serves since v0.33.0,
   before its takeover and verifies its safe shutdown with it.

No independent IO-Controller runs in CI for go-profinet's device in
RT_CLASS_1/2 besides profinet-py (profinet-rs derives from it); CODESYS Control for Linux SL is a manual
recipe ([INDEPENDENT-CONTROLLER.md](research/INDEPENDENT-CONTROLLER.md)).
No engineering tool has imported the GSDML fixtures yet
([GSDML-TOOLS.md](research/GSDML-TOOLS.md)).

### Recorded traffic

Besides the independent stacks, frames recorded from real equipment check
DCP, LLDP, Connect, records, control, cyclic data and alarms
([testdata/captures](../testdata/captures/README.md)). Of these only the
frames of a SIMATIC S7-1500 CPU 1515-2 PN (FW V2.9.4, recorded by pnio-rs
against p-net) are documented hardware traffic; go-profinet's device answers
them as p-net did, apart from the differences listed there. They add no
✅ to the matrix above: they show what a CPU sent, not that it accepted
go-profinet.

## 6. Evidence and limits by feature

**Normative source** says where the behaviour comes from when the IEC/PI
text is not available to the project.

| Feature | Normative source | Known limitations |
|---|---|---|
| DCP | IEC 61158-6-10 (not read); Wireshark's dissector; the reference stacks | p-net ignores the AllSelector; no DHCP client; rest of Fast Startup not implemented |
| DCP policy (read-only, rate limits, audit) | local design | not a security class; source MACs can be forged |
| LLDP | IEEE 802.1AB; Wireshark | line delay not measured |
| Connect, PrmEnd, ApplicationReady, Release, abort, CM activity timeout | Wireshark; reference stacks | — |
| Re-parameterization | Wireshark; p-net's CMPBE | no independent device accepts PrmBegin |
| Submodule APIs | the API fields of the blocks and headers as Wireshark dissects them; the scope of a read by index range (subslot, slot, AR, API, device) follows the header's address (IEC 61158-6-10 not read) | no profile behaviour; DAP submodules API 0; a subslot number unique in its slot across APIs (LIMITATIONS.md) |
| Profile record indexes (0xB000–0xBFFF) | Wireshark's PNIO dissector: `indexReservedForProfiles` ("Reserved for Profiles (subslot specific)"), the `pn_io_index` table (0xB02E/0xB02F PROFIdrive parameter access); GSDML files of IO-Link Wireless masters (records 0xB600, 0xB701–0xB703, 0xB900, "Profile Index"); IEC 61158-6-10 not read | the subslot range only (not 0xD000–0xDFFF, 0xEC00–0xEFFF, 0xF400–0xF7FF, 0xFC00–); no profile behaviour, a record's meaning is its GSDML file's or the application's |
| APIData (0xF821) | Wireshark's `dissect_APIData_block` (block version 1.0: NumberOfAPIs, then one Unsigned32 API each); p-net's answer to the read (IEC 61158-6-10 not read) | the read header addresses slot 0, subslot 1 at API 0; no padding is accepted after the APIs |
| Records, I&M0–4, diagnosis | Wireshark; reference stacks | I&M5 (Wireshark and profinet-py disagree), I&M6/7 (not public), LogBook entries (time stamp layouts disagree) deferred |
| Alarms | Wireshark; reference stacks | — |
| Cyclic data | Wireshark; reference stacks | timing of a general-purpose OS ([CYCLIC.md](CYCLIC.md), [BENCHMARKS.md](BENCHMARKS.md)) |
| Shared device | Wireshark; p-net | shared input not implemented (not public) |
| Port checks, boundaries | Wireshark; p-net (also the reset at an IOCAR's Connect, `pf_pdport_reset_ar`) | MAU, link state and line delay checks refused |
| Multiport device | IEEE 802.1D behaviour (learning bridge) | software forwarding, not deterministic |
| MRP client and manager | microchip-ung/mrp, umrp and the Linux bridge (IEC 62439-2 not read); written timers in Wireshark's units; the MRP_DomainUUID check from Wireshark (bit, error code, LLDP TLV) and p-net (behaviour) | 200/500 ms profiles only; no interconnection, MRPD, manager diagnoses; the domain check is not tested against another stack |
| MRA | microchip-ung/mrp and umrp (NAck/Propagate, priorities); Wireshark (option layout) | a role of the device configuration only (PROFINET's MRP_Role has no value for it); sends the OUI 08-00-06 Wireshark decodes, where the open implementations send 00-00-00 (both parse either) |
| SNMP agent | RFC 1157/3416/3418/1213, IEEE 802.1AB LLDP-MIB, RFC 2021 TimeFilter | no v3, no traps, no PNO LLDP extension MIB |
| RejectDCPsetRequests | Wireshark's PNIO dissector (bit 27 of ARProperties); p-net 67301c5fc7 `pf_dcp.c` (every Set block but Signal refused with "SET not possible by local reasons" while such an AR is in use); PI's Security Class 1 guideline not read | a claim of whoever sends the Connect; not run against an independent stack; refusing Control/Start and Stop is p-net's reading, an interoperability interpretation pending PI's text, about DCP Set transaction control only (a refused bracket has no effect since v0.28.1) |
| CIMSNMPAdjust, CIMSNMPReal | Wireshark's PNIO dissector (layout, "according to 2.43 pnio version"); p-net 67301c5fc7 `pf_snmp.c`, `pf_cmrdr.c`, `pf_cim.c` (validation, names not disclosed on read, reset with the communication parameters, interface submodule); PI's Security Class 1 guideline not read | padding: go-profinet aligns to four octets, p-net appends four; an empty name keeps the current one (p-net's documented intent; an interoperability interpretation pending PI's text, for these two names only); read-write access does not make the agent writable; not run against an independent stack |
| Persistence | temporary vs permanent as p-net reads the CMINA state table | port, interface and MRP adjustments not stored |
| System redundancy S2 | Wireshark's elements; p-net's comment for the RDHT unit | not interoperable; R1/R2, MTOT, backup re-parameterization not implemented |
| RT_CLASS_UDP, MCR, PTCP | Wireshark | no behaviour: no open implementation to check against |
| GSDML | an independent catalog of the schema (the XSDs are members-only); DataType legality per context from the schemas V1.0–V2.46 as TIA Portal V21 installs them (docs/research/GSDML-XSD-AUDIT.md) | not PI's checker; with the catalog alone (`Check`, `Validate`), GSDML 2.46 content other than DataTypes, and 2.50, unvalidated |
| GSDML typed model, `CheckBytes` | generated from the 18 reference schemas V1.0–V2.46 (the copies TIA Portal V21 installs) by `internal/cmd/gsdmlc`; differential test against libxml2's xmllint: fixtures × 18 versions, 127 vendor files, 29 hand-written and about 3 200 seeded mutants, re-encodings (docs/research/GSDML-CODEGEN.md) | not PI's checker; agreement with one other XSD implementation; no V2.5x; `xsi:type` refused ([LIMITATIONS.md](../LIMITATIONS.md#gsdml)) |
| AF_PACKET transport | Linux packet(7) | no rings (TPACKET_V3), no qdisc bypass: not measured to help |
| Out of scope (IRT, PTCP sync, isochronous mode, MRPD, TSN, PROFIsafe, security classes as such, GSD signing, SXP, CC-E, certification) | members-only or hardware-bound | [research/NEXT-PROGRAM-REPORT.md](research/NEXT-PROGRAM-REPORT.md) |
