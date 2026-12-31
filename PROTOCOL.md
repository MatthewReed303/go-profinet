# PROFINET protocol introduction

For readers who do not know PROFINET yet. It explains the words and the shape
of the protocol that the other documents of `go-profinet` assume. It does not
replace the PROFINET specifications.

## What it is

PROFINET connects programmable controllers to I/O modules, drives, robots and
sensors over Ethernet. It is best known from Siemens systems and supported by
many vendors. PROFIBUS & PROFINET International (PI) maintains it, and it is
part of IEC 61158 and IEC 61784. It succeeded PROFIBUS, a serial bus.

Its main job is to exchange inputs and outputs every few milliseconds. To be
fast, these frames skip IP altogether and go straight into Ethernet. Setting
up and diagnosis use ordinary UDP/IP next to them.

`go-profinet` implements controller and device; [LIMITATIONS.md](LIMITATIONS.md)
lists what it does not do.

## Roles and data model

| Role | What it is |
|---|---|
| **IO-Controller** | usually the PLC: connects to its devices and runs the process |
| **IO-Device** | an I/O module, a drive, a valve terminal |
| **IO-Supervisor** | an engineering tool or a diagnosis station |

A device is built from **slots** and **subslots**, like a rack with cards. A
**submodule** in a subslot has input data, output data or both, and
**records**, numbered blocks of parameters. The vendor describes all this in
a **GSDML** file, which is XML, and the engineering tool reads it.

A controller finds a device by its **station name**, such as
`conveyor-io-3`, and not by an address. A new device has no name; somebody
has to assign one.

"Input" and "output" are seen from the controller: inputs come from the
device.

## On the wire

```text
Ethernet
  ├─ type 0x8892     real-time frames: cyclic data, alarms, DCP
  ├─ type 0x88CC     LLDP: who is my neighbour
  └─ IP, UDP port 34964     RPC: connect, read and write records
```

| Layer | Role | Package |
|---|---|---|
| Ethernet | frames with a VLAN tag | `ethernet` |
| DCP | find devices, set name and IP address | `dcp` |
| Alarms | plugged, pulled, diagnosis | `alarm` |
| Roles | controller and device, with cyclic data and RPC | `controller`, `device` |
| Description | GSDML files | `gsdml` |

Real-time frames do not cross a router, and a program needs raw access to the
network card to send them.

## A typical exchange

```mermaid
sequenceDiagram
    participant C as Controller
    participant D as Device
    C->>D: DCP Identify (to all): who is "conveyor-io-3"?
    D-->>C: DCP: me
    C->>D: DCP Set: your IP address
    C->>D: RPC Connect: expected modules, cycle time
    D-->>C: accepted, or what differs
    par cyclic data start
        C->>D: outputs
        D-->>C: inputs
    end
    C->>D: RPC Write: parameters, then "end of parameters"
    D-->>C: RPC: application ready
    Note over C,D: data are valid
    D-->>C: alarm: wire break on channel 2
    C->>D: alarm acknowledged
```

- Every value travels with a status that says whether it is good. Until the
  device is ready, its data are marked as bad.
- If cyclic frames stay away for a few cycles, both sides drop the connection,
  and the device sets its outputs to their safe values.

## Terms

| Term | Meaning |
|---|---|
| AR | application relationship: the connection between a controller and a device |
| CR, IOCR | communication relationship: one channel in an AR; the IOCRs carry cyclic data |
| IOPS, IOCS | provider and consumer status: is this value good, did you take it |
| Slot, subslot | the place of a module, and of a submodule in it |
| Record | a numbered block of parameters or diagnosis, read and written acyclically |
| Send clock, reduction ratio | together the cycle time of the data |
| Watchdog, data hold | the time without frames after which the connection ends |
| RT, IRT | real-time, and isochronous real-time, which needs special hardware |
| Station name | the name by which a controller finds a device |
| GSDML | the description file of a device |
| MRP | media redundancy: a ring that survives one broken cable |

## Security

Classic PROFINET has none. Whoever is on the network can rename a device with
DCP, change its address or send it outputs. PI has defined **security
classes** 1 to 3, from hardening up to encrypted communication, and devices
that support them are only beginning to appear. The usual protection is a
network of its own for each cell. [SECURITY.md](SECURITY.md) describes what
this library checks.

## What to read next

- [README.md](README.md): install and quick start
- [docs/README.md](docs/README.md): guides to each part
- [LIMITATIONS.md](LIMITATIONS.md): what is not implemented
- the specifications, from [PI](https://www.profibus.com/), which also has a
  free system description
