# Known limitations

What go-profinet does not do, or does with restrictions. Each item says why
and what would lift it.

## Protocol scope

| Not implemented | Notes |
|-----------------|-------|
| IRT (RT_CLASS_3), PTCP time synchronization and line delay measurement, isochronous mode | needs hardware timestamping and scheduling a general-purpose OS cannot give; out of scope for a pure Go library |
| MRP (media redundancy), MRPD | MRP client and manager (`mrp`, on a multiport device): state machines and default timers as microchip-ung/mrp and the Linux bridge implement them, not checked against IEC 62439-2 (only the MRA state machine table of its public preview was read, for MRP_TSTshortT); profiles 200 ms and 500 ms only (30 ms and 10 ms need timers a general-purpose OS does not keep); the automatic manager (MRA, `mrp.RoleAuto`) negotiates by priority with MRP_TestMgrNAck/TestPropagate as microchip-ung/mrp and umrp do, but it is a role of the device's configuration only (PROFINET's MRP_Role has no value for it) and its option frames carry the OUI Wireshark decodes (08-00-06), where the open implementations send 00-00-00 (both parse either); no interconnection (MIM/MIC), no MRPD; written MrpManagerParams/MrpClientParams timers select the 200 ms or 500 ms profile, field for field in the units Wireshark's dissector states, and any other set is refused; MRP_TSTshortT is applied as IEC 62439-2:2016 Table 45 (the MRA state machine of the public preview) states it: a client's LinkChange makes the manager test at once and again after TSTshortT (ADD_TEST), then at TSTdefaultT; the CHK_RC rows for a LinkChange are not in the preview, so the manager's own reaction to MRP_LinkDown (the ring opens at once) is kept, and with a profile without MRP_TSTshortT its test round at once on an MRP_LinkUp; the test intervals are timed per deadline on a general-purpose OS, with no real-time bound (medians within about 1 ms on a development machine); when no MRP entity runs after a failed start, none is advertised or reported as real, and the ring ports keep their last forwarding state, including a port a client still held blocked in its link-up wait (MRP_LNKupT × MRP_LNKNRmax): a controller behind that port loses its path to the device until an entity runs again. Restoring the configuration, running an entity and the ports' forwarding state are separate: the configuration is always restored, an entity runs again only when one starts (a later write, the same configuration included, starts it; after a start and a restore that both failed for a reason of the moment, the device retries the restored configuration with a backoff from 200 ms to 30 s until it runs, the configuration is found unable to run, a newer one is written or the device closes), and the forwarding state is never repaired without an entity; a configuration `mrp.New` refuses is refused before the running entity stops; all-zero timers keep the profile, an OT Fabric convention for the go-profinet controller, which writes the manager priority alone (no standard or other implementation is known to do this); a write whose entity does not start is refused and changes nothing; PDInterfaceMrpDataCheck is honoured for its MRP_DomainUUID check only (a ring port whose LLDP neighbor announces another MRP domain reports extended error type 0x8004; a neighbor without MRP port status, such as a device that sends no MRP TLV, is no mismatch, where p-net reports one; the check is the interface's, kept across ARs as p-net keeps it, and dropped when an adjustment changes the domain), the MediaRedundancyManager check, several MRP instances and the manager diagnoses are refused or not reported (their codes are not public); see docs/research/PNET-V2-MRP.md; recovery times are measured, not claimed; tested against umrp and microchip-ung/mrp (manager, client and automatic manager; since profinet-interop v0.9.1 microchip-ung/mrp carries one fix, microchip-ung/mrp#4: an automatic manager that gave way kept its secondary port blocked) in rings of veth cables, the kernel one in micro-VMs with a kernel built without switchdev (the distribution kernels refuse MRP on a software bridge); tshark decodes its frames and records, scapy has no MRP dissector |
| System redundancy (IOCARSR, S2/R1/R2), shared input, MCR (multicast CRs) | S2 is an EXPERIMENT, off by default (`device.Config.SystemRedundancy`, `controller.DeviceConfig.SystemRedundancy`): an AR set of two IOCARSRs, outputs from the AR that requests primary, primary/backup acknowledge on the inputs, outputs held for RDHT (× 1 ms, the unit p-net's comment gives) and abort reason 38 when no AR becomes primary, writes and alarms through the primary only. It follows from the wire elements Wireshark dissects, not from the standard; it is not interoperable with PLCs (no open S2 implementation exists to test against) and its failure detection is the AR's data hold. R1/R2, MTOT, PrmBegin re-parameterization of a backup and the redundancy diagnoses are not implemented; MCR is refused. Their blocks are encoded and decoded (`pnio.SRInfoBlock`, `ARSetID`, `MCRBlockReq`, the `rt` redundancy DataStatus codes): no open implementation of their behaviour exists to test against, and the switchover sequence, MCR address resolution and the RedundancyDataHoldFactor unit are not public. Shared device (several controllers, one owner per submodule) is implemented; shared input is not: what a non-owner receives is not public |
| The DCP unicast server state machine (DCPUCS) of IEC 61158-6-10 | not checked against the standard's text (not public). The responder answers Get and Set of any requester; within a Control/Start … End Transaction of one requester it answers other requesters' Sets with "resource error", ending the transaction 3 s after the holder's last Set (the client hold time rt-labs p-net uses); a Start or End Transaction the responder refuses (while RejectDCPsetRequests is in force) opens or ends nothing (since v0.28.1). p-net instead ignores every other requester for 3 s after any Get or Set; go-profinet's `dcp.Client` retransmits long enough for both |
| PROFINET security classes 1–3, PROFIsafe | no security class is implemented, Security Class 1 included, and none is claimed. Two Security Class 1 capabilities are (since v0.28.0): RejectDCPsetRequests (the device refuses DCP Set but Signal while an AR that set it exists; the controller can set it) and the SNMP records CIMSNMPAdjust/CIMSNMPReal (opt-in, `SNMPConfig.Adjustable`), both as Wireshark decodes them and p-net implements them, since PI's Security Class 1 guideline is for members only. Two behaviours are interoperability interpretations taken from p-net, pending PI's normative text: an empty community name in CIMSNMPAdjust keeps the current one (those two names only), and the DCP Start/Stop brackets are refused under RejectDCPsetRequests (DCP Set transaction control only, not the controller's lifecycle or a safety stop). Not implemented: signed GSD files (GSDX, members-only), any default class 1 may require (SNMP off by default, for instance), SNMP writes and SNMPv3, and classes 2 and 3 (cryptographic integrity, authentication and confidentiality: the PROFINET security specifications are for members only; Wireshark decodes the framing of secured RT and alarm frames, but the key establishment, key derivation and checksum computation are in no public source). No authentication, integrity protection or safety layer (see [SECURITY.md](SECURITY.md#profinet-security-classes)) |
| Fast Startup beyond DCP Hello | the device sends DCP Hello and the controller connects through it; the rest of Fast Startup (fixed MAU type with autonegotiation off, stored parameters, ARFSUBlock) needs control over the link and persistence that a library on a general-purpose OS does not have |
| A DHCP client | DCP's DHCP blocks (option 3) are decoded and encoded, the device reports configured DHCP options and "IP set by DHCP", and passes a DCP Set of them to `Config.SetDHCP` (refused without it). Obtaining an address by DHCP stays with the operating system; no public PI guidance on DHCP use was found |
| Port checks and adjustments beyond peers and boundaries | the device evaluates CheckPeers and applies PeerToPeerBoundary, DCPBoundary and PDInterfaceAdjust; it refuses CheckMAUType, CheckLinkState, CheckLineDelay (the real MAU type is not known to a library, the line delay is not measured, the link-state diagnosis code is not public) and the domain, multicast, MAU, link-state and preamble adjustments (no frame forwarding with one port; the link belongs to the operating system), with PNIORW "feature not supported" (0xA9), a code PI may define differently |
| RT over UDP (RT_CLASS_UDP), RT_CLASS_STREAM (TSN) | RT_CLASS_UDP has codecs only (`rt.AppendUDPPayload`/`DecodeUDP` for the RT payload on UDP port 34962, the RTClass, LT and AlarmCR transport fields in `pnio`), checked by tshark and scapy; the device refuses an RT_CLASS_UDP Connect (PNIO status DB 81 02 07, IOCRProperties) and the controller refuses to build one. No open implementation has a UDP data path to test against (p-net validates the fields only) |
| SNMP beyond a read-only v1/v2c agent | the `snmp` agent answers Get, GetNext and GetBulk and refuses every Set; no SNMPv3 (USM, VACM: a v3 message is dropped and counted), no traps or informs, the community string is the only (clear-text) access control. MIB-II system, interfaces (one row per port, no traffic counters from the device) and snmp groups and the LLDP-MIB local data and lldpRemTable are served; lldpLocSysCap*, lldpLocManAddrTable, lldpRemManAddrTable, the LLDP statistics and configuration objects, ifXTable and the PNO's PROFINET LLDP extension MIB are not (the extension's text is not public). lldpRemIndex is given to a neighbor once and kept while it stays; lldpRemTimeMark is a TimeFilter whose walks list every row at filter 0 |
| GSDX rules and signing, MRCD | their formats are not public (PI members only): see [docs/research/GSDML.md](docs/research/GSDML.md). `gsdml/gsdx` inspects the public OPC layer of a GSDX (see below); MRCD is not implemented |

What of this list can be built without PI membership or PROFINET hardware,
with the protocol evidence for each feature and the order of work, is in
[docs/research/SOFTWARE-ONLY-ROADMAP.md](docs/research/SOFTWARE-ONLY-ROADMAP.md).

## APIs (application processes)

A submodule carries its API (`model.Submodule.API`, from GSDML
`VirtualSubmoduleItem` `API`); API 0 is the default. The controller and
the device address a submodule by (API, slot, subslot): the
ExpectedSubmoduleBlockReq has one API entry per API of a slot, the IOCRs
list each IO data object under its API, the read and write headers, the
identification, ModuleDiffBlock, DiagnosisData and alarms carry it.
Restrictions:

- The API is an address only. No profile is implemented: what IO-Link
  (0x4E01) or another profile defines for its submodules, records or
  diagnoses is the application's.
- A submodule's records may use the user range 0x0000–0x7FFF and the
  profile range of a subslot, 0xB000–0xBFFF (Wireshark's PNIO dissector:
  "Reserved for Profiles (subslot specific)"; IEC 61158-6-10 not read).
  A record there is a plain parameter record: the model's Length, Default
  and ReadOnly, written at Connect like a user record. No profile's
  protocol is implemented, PROFIdrive's parameter access (0xB02E, 0xB02F)
  included: a Handler implements it. The other ranges Wireshark reserves
  for profiles (slot 0xD000–0xDFFF, AR 0xEC00–0xEFFF, API 0xF400–0xF7FF,
  device 0xFC00–0xFFFF) are not a submodule's records and stay refused in
  a model. go-profinet's device serves them to an independent controller:
  profinet-py reads and writes 0xB600 in API 0x4E01, and the device
  refuses another API, a read-only record and a wrong length
  (`TestProfinetPyAPI`). No independent IO-Device in profinet-interop
  accepts a record of 0xB000–0xBFFF (p-net hands its application indexes
  up to 0x7FFF only), so the controller side's evidence is tshark's decoding
  of the wire format, go-profinet's own device and p-net extended by OT
  Fabric (profinet-interop's profile-records variant, not independent:
  `TestPnetProfile` writes 0xB600 at Connect and in Data in API 0x4E01 and
  reads it back).
- A subslot number is unique in its slot whatever the API
  (`model.Device.Validate`), so the device can find a submodule by slot and
  subslot; a device that numbers subslots per API cannot be modelled.
- The DAP's submodules (identity, interface, ports) are API 0: the device
  serves the I&M0 filter data and the PDEV records there. `ToModel` refuses
  a DAP submodule of another API (`ErrUnsupported`); no file of the local
  GSDML corpus has one.
- A module without submodules has no API of its own: it is in API 0 (the
  ExpectedSubmoduleBlockReq, the identification and the ModuleDiffBlock),
  as before APIs. That keeps the encoding of v0.19.0; it is not taken from
  IEC 61158-6-10 or a reference implementation.
- Which part of the identification and diagnosis a read returns follows
  the read header's address and the index range: a subslot-level index
  (0x8000) the header's API, slot and subslot; a slot-level one (0xC000)
  its API and slot; an AR-level one (0xE000) every API; an API-level one
  (0xF000) the header's API; 0xF80C everything. A subslot-level read whose
  API is not the submodule's, or another read in an API the device does not
  have, is refused with "invalid area/API". Not checked against IEC
  61158-6-10 (not read). Against independent peers with an API other than
  0: p-net's answers to 0xE001, 0xF000, 0xC001 and 0x8001 (`TestPnetAPI`),
  and profinet-py's reads of go-profinet's device, 0xF000, 0xC001 and
  0x8001 per API and record reads refused with invalid area/API
  (`TestProfinetPyAPI`). Where the address has no submodule in the read's
  API, p-net answers 0xC001 and 0x8001 with no record data; go-profinet
  answers 0xC001 with the API and no slot and refuses 0x8001. Neither is
  checked against the standard. tshark and scapy decode the
  frames without a malformed frame (the interop suite's codec scenario);
  the field values they decode are not compared.
- APIData (index 0xF821) lists the device's APIs, API 0 among them, in
  ascending order, inside an AR or by ReadImplicit;
  `RecordClient.ReadAPIData` reads it. The layout is the one Wireshark's
  PNIO dissector reads, and p-net answers the read with it; IEC 61158-6-10
  was not read. A device of two APIs is p-net built for two APIs
  (`TestPnetAPI`), whose sample application keeps records by slot and
  subslot: that a device scopes records by API is not tested against an
  independent device. go-profinet's device answering with two APIs is
  read by profinet-py (`TestProfinetPyAPI`).
- `controller.Parameter` has no API: a parameter is written at the API of
  the model's submodule in its slot and subslot (API 0 where the model has
  none). `RecordClient.ReadDiagnosis` reads a subslot at API 0;
  `ReadSubmoduleDiagnosis` takes the API. profinetctl discovers APIs in
  `device info` via APIData (0xF821), followed by RealIdentificationData
  (0xF000) per API (since v0.18.0), and reports incomplete discovery on
  failure; `record read`/`write` take `--api`, and since v0.20.0 so do
  `im read` and per-submodule `diagnostics`.

## Without PI membership

Several artefacts are published by PROFIBUS & PROFINET International to
members only: the GSDML XSDs, GSDX, MRCD, the PROFINET security and test
specifications. [docs/PI-MEMBERSHIP.md](docs/PI-MEMBERSHIP.md) lists, feature by
feature, what is missing or degraded as a result, and what membership would
change.

## GSDML

The official GSDML schemas and specification are licensed by PROFIBUS &
PROFINET International to its members and are not redistributable.

**The generated model** (`gsdml/typed`, `gsdml/versions/vNNN`) and the
schema validation of `gsdml.CheckBytes` and `ValidateBytes` are generated
from the reference schemas V1.0 to V2.46 that the maintainers keep in a
private repository (the copies TIA Portal V21 installs, reserialised; not
PI's specification package). The evidence that the generated validator
decides as the schemas do is agreement with libxml2's `xmllint`, one other
implementation and not PI's checker: the four committed fixtures against
all 18 versions, 127 public vendor files against their own version (three more name no version), 29
hand-written one-rule mutants, about 3 200 seeded mutants, and the
re-encoding of every valid input (`make gsdml-differential`, no
allowlist). Where `xmllint` deviates from XML Schema 1.0, the validator
would deviate with it unnoticed. Not implemented, and refused where a
document uses them: `xsi:type` and `xsi:nil`. Not implemented, so
generation fails if a later schema uses them: `xsd:all`, `xsd:include`,
`xsd:redefine`, attribute groups, `nillable`, identity-constraint XPath
beyond child steps, `.//`, `*`, `p:*`, `.` and `@attr`, and pattern
constructs without an exact RE2 translation (class subtraction, block
escapes `\p{Is…}`). After an element that does not fit its parent's
content model, the parent's later children are not assessed: the verdict
is the same, but fewer issues are listed than `xmllint` lists. A
`SchemaError` lists at most 1000 issues. There are no types for V2.5x:
its schema is not in the private repository. Encoding keeps the schema's
content, attribute values and element order, but not comments,
processing instructions, the declared encoding (it writes UTF-8) or the
namespace prefixes (it writes `xsi` and `ns1`…). `gsdml.Check` and
`Validate`, on a `*Document` in memory, still apply the catalog's rules
below: the catalog's encoding (`Marshal`) adds defaults and uses the
newest element order, which is not valid against every older version, so
only the original octets can be validated against their own version.
A program that imports `gsdml` but never calls `CheckBytes` links none of
the generated code; validation of all 18 versions adds about 1 MB to a
binary, the decoders of one version (a `versions/vNNN` package) about
1 MB more, those of all versions about 4 MB (measured on darwin/arm64,
docs/research/GSDML-CODEGEN.md).

**The catalog.**
go-profinet generates its GSDML types from an independently written catalog
of the schema (`gsdml/schema/catalog.json`) and validates against it: the
structure, attribute types and references that a device model relies on.
`gengsdml -xsd DIR` compares the catalog with a licensed local copy of the
XSDs; the maintainers keep theirs, V1.0 to V2.46, in a private repository,
used only locally. Against V2.35 the modelled elements and attributes
match in structure, but the catalog records none of the 56 schema defaults
of those attributes, and its requiredness is V2.35's for every version.
`Validate` is stricter than the schemas: of 125 public vendor files that
`xmllint` accepts against their own schema version, it rejects 114 (118
before IDs became `xsd:token`), for IDs it takes as unique across the
document (the schemas scope uniqueness), attributes and elements that
older versions do not require, a choice of `ChannelDiagList` items it
takes as one required item, and required attributes given empty, which
it reports missing. `make gsdml-differential` checks that these are the
only differences (docs/research/GSDML-SCHEMA-PROPOSAL.md). `ToModel`
converts 129 of the 130 files. `ToModel` is all or nothing per device
access point: one module it cannot convert fails the DAP. `AnalyzeModels`
reports, per DAP and module, why; it is a diagnostic and returns no model
for a DAP `ToModel` refuses. **`ToModel` does not convert configurable
submodules; `gsdml.Configuration` does.** `ToModel` builds submodules from
the `VirtualSubmoduleList` of the DAP and of each module only, and since
v0.23.0 refuses (`ErrUnsupported`) a DAP whose own references, or those of
a module it plugs, put a configurable submodule (`UseableSubmodules`,
`SubmoduleItemRef` to the `SubmoduleList`) in a subslot
(`FixedInSubslots` or `UsedInSubslots`); a module only in its catalog
that needs one is left out of `Catalog`, and optional references are left
out of the model. That is unchanged. Since v0.24.0
`gsdml.NewConfiguration` resolves them: its default configuration plugs
the modules `ToModel` plugs and puts each configurable submodule in the
subslots it is fixed or used in; `Plug`, `Select` and `ClearSubslot`
change it, and `Resolve` returns a validated `model.Device`. The reading
of the subslot attributes is this package's, not checked against PI's
specification or an engineering tool: fixed means present and not
removable, replaceable or movable; used means present by default,
replaceable by a submodule allowed there and removable; without
`AllowedInSubslots` a submodule is allowed only where it is fixed or used;
the `PhysicalSubslots` of a DAP or module bound the subslots of its
configurable submodules but not those of its virtual ones (most corpus
files do not list those there); a subslot several references use by
default needs a choice. A module or submodule referenced more than once
is placed by the one reference that applies to the slot or subslot (one
that fixes, else uses, it there, else the first that allows it); the
references' attributes are never combined, and a position none allows is
refused. The same reading for modules is `ToModel`'s
(`FixedInSlots`, else `UsedInSlots`, the first reference taking a slot);
`Configuration` adds that a module fixed in a slot cannot be unplugged or
replaced. A configurable `PortSubmoduleItem` is a port of the DAP only
(one in a module is refused, `ErrUnsupported`), with no records, like a
built-in port; the port's `RecordDataList`, a module's
`SystemDefinedSubmoduleList` ports and the `ApplicationProcess`-level
`RecordDataList` are not converted. On the local corpus (249 files, 779
DAPs) the default configuration resolves for 778 DAPs, among them all 68
`ToModel` refuses for a configurable submodule, and for 710 of the 711
DAPs `ToModel` converts it is `ToModel`'s plugged configuration (the
other's model fails `model.Device.Validate`, which `Resolve` applies and
`ToModel` does not); 238 of them gain catalog modules. A resolved model's
`Catalog` holds a module with its default submodules; `FromModel` and
`model.Device.ModuleTypes` take a module type by ident number, so two
slots of one module with different submodules are one module type there.
`profinetctl connect --plug` chooses modules, not submodules. `gsdml.Validate` is not PI's GSDML
checker, and a file it accepts may still fail PI's. Elements and attributes
outside the catalog are kept verbatim and reported as unvalidated by
`gsdml.Check`; its semantic rules are a small set, each with its basis
(docs/GSDML.md), several of them local heuristics. Its reference rule
uses one table of every ID in the document, which misses IDs in elements
the catalog does not model: one schema-valid V2.45 vendor file has 255
references `Check` reports as unresolved. `CheckBytes` uses the schema's
keyrefs, in their scopes, instead. A document may have at
most 1 048 576 elements and a module at most 1440 submodules; `Check` lists
at most 16 384 issues per severity (SECURITY.md lists every fixed bound). Schema versions after 2.45
(2.46, 2.50) are not in the catalog; `CheckBytes` validates V2.46
documents against the V2.46 schema.
The defaults of optional attributes come from public sources, not the
XSDs: Ref BitOffset 0 and BitLength 1 from ISO 15745-4:2003/Amd 1:2006
(docs/GSDML.md). The reference schemas V1.0 to V2.46 give a parameter
record's Ref the same two, and Changeable and Visible true, the defaults
`SubmoduleParameters` reports. An empty
optional attribute (`BitLength=""`) is told from an absent one only in a
parsed document, and only until it is encoded: encoding omits it. A BitArea Ref must lie in
one octet (BitOffset + BitLength ≤ 8), although the 2006 definition allows
BitLength up to 15. A Ref DefaultValue in 0x hexadecimal is accepted as a
compatibility tolerance, as every number of the package is, although the
2006 definition (ISO 15745-4:2003/Amd 1:2006, Table D.31, pattern
`\-?[\d+]{1,20}`) allows decimal digits only; whether the current GSDML
specification allows it is not known (its text is members-only), and how
often vendor files use it has not been measured. A string or OctetString
Ref default shorter than its Length is zero-padded: no public source states
a padding rule (OPC 30144 v1.00 Table 58 does not), so this is the
package's policy; the lexical form of an OctetString DefaultValue (read as
Const data, `"0x01,0x02"`) is likewise unverified, and a VisibleString
default is not checked for characters outside its character set.
The embedded-status codecs of `pnio` follow IEC 61158-5-10:2023, read in
its indexed text (the PDF was not available), and RIO for Process
Automation, PNO 3.132 V1.0 (2003); they encode the four status codes
without judging the context (IEC marks the output-channel codes reserved).
Integer32_S and Unsigned32_S have no codec: no source defines them.
A Ref DefaultValue of a `_S`, composite, date and time, PROFIdrive (`N2`,
`V2`, …) or F_MessageTrailer DataType is refused (`ErrUnsupported`): how a
DefaultValue writes the value and status of a `_S` type, and the lexical
forms of the others, are not in a public source (OPC 30144 v1.00 Table 58
says "plus status" without a grammar, and no corpus file uses one), so a
record with such a Ref does not convert. That a Boolean DefaultValue is
written true, false, 1 or 0 is the xsd:boolean form, not verified against
the GSDML specification.
**Parameter records** (`SubmoduleParameters`, `ParameterRecord.Set`,
`Encode`): a field is written with the encoder of `ToModel`'s defaults, so
the same DataTypes are refused and the same policies apply (zero padding,
the OctetString form, hexadecimal integers). The rules taken from ISO
15745-4:2003/Amd 1:2006, Annex D (D.4.7.1 to D.4.7.4, Tables D.28 and
D.31) are as the maintainer's review states them; the amendment is not in
this repository. `Set` writes a field that is not `Changeable` (only
`PlanParameters` refuses one), and `Visible` is not used. `AllowedValues`
is compared for numeric, Bit, BitArea and Boolean fields only; ValueItem
values of every DataType go through the field's encoder. A
ValueItemTarget that names no ValueItem is refused, not taken as
unrestricted. Fields that share bits with each other are reported by
`ParameterRecord.Check` as a warning, not refused: no source this package
has says whether that is allowed. Consts that share octets are an error
(D.4.7.3); a field over a Const is allowed, the Ref taking precedence
(D.4.7.4). `Encode` refuses two given values for such
fields; `Set` of one changes the bits of the other. A default outside its
own `AllowedValues` is a warning of `Check`; `ToModel` and `Encode` keep
it. `Field` falls back to a field's name, which is the text of the primary
language, when the file's Refs have no IDs (before V2.3). A float is
compared with AllowedValues at the precision of its DataType, value and
bounds rounded alike: a package policy, not taken from a source. The golden octets of
the tests are derived by hand from the encodings; no engineering tool or
captured parameter write has confirmed them.
**Parameterization plan** (`PlanParameters`): the TransferSequence rule
(1 to N within a submodule, ascending, 0 undefined) is ISO 15745-4:2003/Amd
1:2006, Table D.28, as the maintainer read it, not checked against PI's
current GSDML specification. Where records of 0 go among sequenced ones,
and the slot and subslot order across submodules, are policies of this
package. A model must match the file: `ToModel` refuses a file with a
record field without a verified encoding, so such a device's model is
plugged by hand. Only `PhysicalSlots` and `AllowedInSlots` are checked,
not `FixedInSlots`, `UsedInSlots` or module counts. A plan has been
written only to go-profinet's own device (e2e), not to an independent one.
DataType legality by context is known for the 18 versions from V1.0 to
V2.46. The evidence is the schemas as TIA Portal V21 installs them, a
reserialised copy without XML comments rather than PI's specification
package (docs/research/GSDML-XSD-AUDIT.md), so `Check` warns about a
forbidden value and `Validate` does not fail on it. A newer version, such
as V2.5x, is unverified, and nothing is inferred across versions. The unit diagnosis, channel diagnosis and process alarm
contexts are not modelled, so they are not checked.
Float64+Status8, Integer32_S, Unsigned32_S and UTF8String are in no
schema up to V2.46 and their source is not recorded. UnicodeString8,
61131_STRING, 61131_WSTRING and the four composites V2.46 adds
(Unsigned16+Unsigned8, Integer16+Unsigned8, Unsigned32+Unsigned8,
Integer32+Unsigned8) have no known size, so a submodule or record
that uses one does not convert.
A document type declaration with an internal subset is refused
(`ErrUnsupported`): its attribute defaults and entities are not applied, so
the document is not read at all rather than read differently.

## GSDX containers

`gsdml/gsdx` is a generic Open Packaging Conventions inspector (ISO/IEC
29500-2 / Ecma-376 Part 2), not a GSDX implementation: PI's container
specification, signing policy and MRCD are members-only. It applies no
PI-specific rule and never says that a file is a valid GSDX. Digital
signatures are reported (references, signature time, signer certificate),
never verified: there is no XML canonicalization, no SignatureValue check
and no trust decision, so `Signature.Verified` is always false. Only the
digest of a part reference without transforms is compared with the part.
Which parts hold GSDML is guessed from the content type or the
`GSDML-*.xml` file name. Interleaved part pieces are kept, not reassembled.
`WriteTo` keeps every entry's name, method, time and content but compresses
again, so the compressed octets may differ.

## Timing

- Cyclic data runs on Go timers on a general-purpose OS. On Linux and macOS
  a 1 ms cycle is held with a mean lateness well below the cycle and
  occasional outliers; the watchdog and data hold factors absorb them. See
  [docs/CYCLIC.md](docs/CYCLIC.md) and [docs/BENCHMARKS.md](docs/BENCHMARKS.md)
  for measurements. In Docker Desktop's VM under the race detector, cycles
  below 4 ms are not reliable.
- There is no real-time guarantee: go-profinet is not for applications that
  need IRT, motion control or safety reaction times.
- The start of cyclic data follows the draft PN-AL-Protocol V2.4MU5 (March
  2024, marked IEC CD 61158-6-10), as read in a publicly readable copy, and
  rt-labs p-net. The current published edition of IEC 61158-6-10 was not
  checked. Since v0.32.0 (issue #148):
  - A consumer does not check the data hold time before its first
    qualifying frame (CPM Table 240, FRUN).
  - A frame qualifies when its DataStatus is valid or backup. A primary
    frame without DataValid neither starts nor reloads the data hold time
    (Table 247).
  - The device waits in WaitData after the ApplicationReady until the
    controller's first qualifying output frame (CMDEV Table 1160).
  - The CM activity timer bounds that wait. A Read, Write or Control
    request stops it, and the response restarts it (CMSM Table 1188). The
    trigger read (0xFBFF) returns no data; its request and response alone
    retrigger the timer.
  - The controller waits for the device's first qualifying input frame at
    most `ActivityTimeout` after the ApplicationReady.

  rt-labs p-net, at ea5e554 (the revision profinet-interop builds) and on
  `public` (67301c5), differs in two places:
  - It drops every frame without DataValid before its reload check, so a
    backup frame without DataValid does not reload the data hold time
    there (src/common/pf_cpm_driver_sw.c).
  - It restarts the CM activity timer when a read or write arrives, not at
    its response (src/device/pf_cmsm.c).

  This was tested against hand-made late peers on the in-memory network and
  the interop matrix, not against CODESYS (the peer of issue #148). The
  first-output campaign (docs/research/FIRST-OUTPUT-DELAY.md) delays
  go-profinet's controller outputs against p-net and pnio-rs. Within the
  CM activity timeout both keep the AR. Beyond it, p-net aborts as
  go-profinet's device does, and pnio-rs keeps the AR. No independent
  controller in the matrix can start its outputs late, so go-profinet's
  device is checked against a late controller only in memory. The
  system-redundancy backup rules beyond the frame guard are the EXPERIMENT
  described under System redundancy.

## Platforms

| Backend | State |
|---------|-------|
| Linux AF_PACKET | tested on a veth pair in Docker (`make l2-test`) and by the interop suite; a CI job runs the same tests on a veth pair |
| macOS / BSD BPF | macOS: a CI job tests it on a feth pair as root; locally, opening and reading an interface was verified (profinetctl on macOS). FreeBSD, NetBSD and DragonFly: cross-compiled and vetted only; the walk of a read buffer is unit-tested with the record layout of the 64-bit BSDs, no BSD kernel has run it |
| Windows Npcap | cross-compiled only: the package has no tests and was not run against Npcap (the hosted runners have none) |

32-bit: the tests run on linux/386 in CI (`make test-32bit`); linux/386
and linux/arm are cross-built. The e2e suite there runs without the race
detector, which 386 lacks.

Sizes: every 16-bit length, count and port is checked, never wrapped; the
limits and their errors are listed in ERRORS.md, "Values that do not fit
their field".

VLAN-tagged reception: the kernel strips the 802.1Q header before AF_PACKET
delivers a frame; the backend restores the tag from the packet's auxiliary
data (PACKET_AUXDATA).

Checksum offload on reception: a frame sent with checksum offload by the
same host, or through a virtual link such as a veth pair, reaches AF_PACKET
with its transport checksum not computed (TP_STATUS_CSUMNOTREADY in the
auxiliary data). The backend completes it for an unfragmented IPv4 UDP or
TCP segment behind at most two VLAN tags (since v0.33.2); IPv6, IPv4
fragments and frames with three or more tags are delivered as the kernel
hands them over, so `netstack` counts such a UDP datagram in
`Stats.BadChecksum`. The BPF and Npcap backends do not look at checksums.

## Devices

- One owner AR per submodule (shared device); several ARs per device up to
  `MaxARs`.
- One Ethernet port by default; with `Config.Bridge` a multiport device
  (`l2/bridge`): each port has its own MAC, LLDP agent, link state and port
  data. The bridge forwards in software (a goroutine hop and a copy per
  frame, no cut-through, no hardware queues): it suits tests and software
  devices, not deterministic forwarding; its ports must receive every frame
  (promiscuous). Its forwarding database is bounded (1024 stations by
  default; beyond that frames are flooded).
- Persistence is opt-in (`Config.Store`, package `store`): the permanent
  station name and IP suite, permanent DHCP options and I&M1–4 survive a
  restart; port, interface and MRP adjustments and user records are not
  stored (the IO controller writes them at every startup), so the
  boundaries and MRP role they set apply again only after the next
  connect. The semantics of a temporary Set follow p-net's reading of the
  CMINA state table, not the (non-public) text itself.
- Diagnoses (`AddDiagnosis`): the identity of a diagnosis, the update of
  a changed one and the AlarmSpecifier summary follow p-net v2.0.0
  (`pf_diag.c`, `pf_alarm.c`), not the standard's text. Not established:
  whether ARDiagnosisState covers the other submodules of the AR (it
  summarises the alarm's submodule, as p-net does). Not implemented: the
  MaintenanceItem (USI 0x8100) p-net puts before a maintenance alarm's
  diagnosis item, manufacturer-specific diagnoses (USI below 0x8000), and
  the PortDataChangeNotification alarm type p-net uses for remote mismatch
  diagnoses (go-profinet sends a Diagnosis alarm). Alarms of one priority are sent one at a time, each after
  the previous one's AlarmAck (p-net's behaviour; the standard's alarm
  machine text is not read). A transmitted alarm stays outstanding until
  its AlarmAck (positive or negative), a transport timeout (which aborts
  the AR) or the end of the AR, whatever its caller does: no timer ends
  it, as p-net keeps ALPMI in W_ACK. A controller that never sends an
  AlarmAck therefore holds that priority of its AR until the AR ends; the
  later alarms wait within their callers' contexts, and diagnosis alarms
  that could not go are owed. See
  [docs/DIAGNOSTICS.md](docs/DIAGNOSTICS.md).
- Port checks and adjustments (PDPortDataCheck, PDPortDataAdjust) and the
  remote mismatch diagnoses they cause belong to the AR that wrote them:
  the Connect of an IOCAR resets them for the DAP ports it takes, as
  p-net v2.0.0's `pf_pdport_reset_ar`; an IOSAR and S2 ARs keep them, and
  a port another AR holds keeps its state. A Connect refused after the
  reset gives the ports their state back (go-profinet's rule; p-net's
  source does not show it). The standard's text on this is not read.
- An alarm endpoint whose DATA PDU was not acknowledged within its
  retries sends no further DATA PDU: the AR is expected to be aborted, as
  the device does. Whether the standard's alarm machine allows anything
  else is not read.
- A diagnosis alarm whose caller stopped waiting after it was
  transmitted is not owed: the AR owns it (see above). When its AlarmAck
  later refuses it, the device logs the refusal and does not report it
  again, as p-net does not resend a refused alarm; the diagnosis records
  stay authoritative. A refusal the caller still waits for is owed and
  retried (go-profinet's rule since v0.25.0, kept).
- RecordOutputDataObjectElement (0x8029, since v0.33.0) reports the
  output image as the device holds it: the last data and IOPS of the AR
  that owns the submodule, the device's IOCS (GOOD while an AR owns it)
  and SubstituteActiveFlag 1 unless both are GOOD, the definition TI's
  PROFINET device API gives (p-net always reports 0). go-profinet applies
  no substitute value itself: what outputs do while their IOPS is BAD is
  the application's (`Device.Output` reports the IOPS). The record's
  SubstituteValue block therefore states SubstitutionMode zero with zero
  data; there is no setting for another mode or a replacement value. The
  standard's text on substitution was not read.
- `controller.Device.SetRun(false)` (since v0.35.0) clears ProviderState and
  sets every output's IOPS bad. That a controller marks its outputs bad when
  its application stops is what CODESYS documents for its PROFINET
  controller; that ProviderState 0 means STOP is p-net's and Wireshark's
  reading. Whether IEC 61158 asks for both, or for bad IOCS as well, was not
  read: go-profinet leaves the IOCS of the inputs good, as it goes on taking
  them. What a device's outputs do is the device's. It was tested against
  go-profinet's device only.
- The LLDP TTL of 21 s is p-net v2.0.0's (its release notes cite the
  PROFINET test specification, which go-profinet has not read).

## Decision points and security-relevant facts

The decision points and what they cover are in [SECURITY.md](SECURITY.md#decision-points-of-the-application);
the facts in [OBSERVABILITY.md](OBSERVABILITY.md#security-relevant-facts).
What has none, and why:

| Class of operation | Decision point | Why |
|---|---|---|
| Release of an AR | none: it is always served for the AR's UUID and session key | it ends what the Connect granted; a refusal would keep only the AR's resources, until the controller's silence ends it |
| DCP Identify, Get, Hello; the transaction brackets of a Set | none | DCP answers whoever asks; the brackets change nothing |
| Cyclic frames | none per frame | decided with the Connect: the AR owns its submodules. Per frame the device compares the source MAC address, the cycle counter and the length with the AR and counts what it drops (`Device.Stats`); a callback per frame would cost time on the cyclic goroutines and could miss the watchdog |
| Alarms and AlarmAcks of an AR | none | they belong to the AR the Connect granted; the protocol has no refusal for them |
| ApplicationReady (device to controller) | `Handler.PrmEnd` on the device; none on the controller | the controller acknowledges the device's ApplicationReady of the AR it made |
| What a controller sends (Connect, Read, Write, Control, DCP Set) | the application's allow-list, `controller.Allowlist` and `dcp.SetAllowlist` (since v0.27.0; [SECURITY.md](SECURITY.md#what-a-controller-may-send)) | a local restriction by operation class, record index range and DCP block; it does not cover Release, DCP Identify and Get, alarm acknowledgements, the answer to ApplicationReady, the cyclic outputs and calls made directly on `Controller.RPC()` |
| SNMP | the read community (`SNMPConfig.Community`); with `SNMPConfig.Adjustable` a controller's CIMSNMPAdjust write, decided by `Config.Authorize` like every record | the agent is read-only |

Exemptions inside a class: a request the device refuses itself (a
malformed request, a slot or API the device does not have, a submodule
another controller owns) is answered without asking `Config.Authorize`.

The PROFINET security classes 2 and 3 are not implemented, so every identity a
decision sees is a claim or a network address, and a Read, Write or Control
needs only the AR UUID (and for a Control the session key), both sent in
clear by the protocol.

`rpc.Server` runs every `rpc.Handler` guarded (since v0.27.0): one that
panics or calls `runtime.Goexit` is answered with a FAULT and counted. What
such a handler changed before it failed is not undone.

A device, a controller and a DCP responder abandon an application callback
that is still running when `Close` reaches its bound (`CloseTimeout`,
since v0.29.0), and a device abandons an `AlarmAck` or `PrmEnd` of an AR
whose abort was admitted. An abandoned callback goes on running on its own
goroutine until it returns: the library cannot stop application code, it
only stops waiting for it. A device's RPC worker also stops waiting for
`Authorize`, `ReadRecord` and `WriteRecord` at their request's deadline;
an abandoned one keeps its request's reservation (6 for the device's 8 RPC
workers, one per source address) until it returns, so callbacks that never return make the device
refuse Connect, Control, Read and Write at once, though it still serves
Release. Outside `Close` every application callback runs under a bound or
on a queue of its own: a device's DCP callbacks end at the Set's deadline
(`dcp.Policy.SetTimeout`, 2 s by default, since v0.34.0), its
`Store.Save` with the request's context plus `StoreTimeout`; a
controller's `OnState` and `OnAlarm`, a device's `StateChanged` and
`Metrics`, and the security events (`Events`, a controller's `Refused`,
`dcp.Policy.Audit`) are delivered by queues of 256 entries, which drop
and count what does not fit. `OnInput` and `OnOutput` have a queue of one:
they report the newest values, not each one. An `rpc.Handler` of a standalone
`rpc.Server` holds its worker until it returns; `Server.Close` waits for
it at most one second.

What an abandoned callback still does is not undone: a DCP Set callback
abandoned at `SetTimeout` may still take effect after the peer was told
"SET not possible", and the device answers further Sets "resource error"
until it returns. The 2 s default is go-profinet's, derived from its own
client's timing, not from IEC 61158-6-10. The limits on abandoned calls
(16 `Refused` calls per allow-list, `MaxARs` `PrmEnd` and 2 × `MaxARs`
`AlarmAck` calls) are the library's choices; beyond them the library acts
without calling the application.

Library work that overruns `Close`'s end time (`CloseTimeout` plus one
second) finishes on its own goroutine after `Close` returns.

Security events are optional observations: delivered in order within
their queue, dropped and counted in `CallbackStats.SecurityEvents` when it
is full, and not ordered with `Metrics` or `StateChanged`.

## Verification

- Interoperability is verified against four open PROFINET implementations
  (p-net, pnio-rs, profinet-py, pnio-dcp), and against profinet-rs,
  a Rust port of profinet-py (not independent of it), two MRP implementations (umrp;
  microchip-ung/mrp on the Linux kernel's bridge MRP, in micro-VMs), an
  SNMP manager (Net-SNMP) and two decoders (scapy, Wireshark). There is no
  second open IO-Controller (CODESYS by hand: not run); no commercial PLC,
  device or engineering tool has been tested.
- Recorded traffic of real equipment ([testdata/captures](testdata/captures/README.md))
  is replayed offline. Only the frames a CPU 1515-2 PN sent (recorded by
  pnio-rs, firmware V2.9.4) are documented hardware traffic (class B); the
  IO-Device in those recordings was p-net, software. What the CPU would do
  with go-profinet's answers is not recorded, so the device is not
  "tested with an S7-1500": it answers the requests an S7-1500 sent. The
  other recordings (S7-300, S7-1200, KTP700, SCALANCE, a GE device) have no
  documented origin (class C).
- No PI certification test has been run. go-profinet claims no conformance.
