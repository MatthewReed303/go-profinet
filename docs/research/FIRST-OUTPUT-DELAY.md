# First output after the ApplicationReady: interop campaign

Campaign date 2026-12-08. Follows issue #148 (a CODESYS controller that
started its output frames late) and the v0.32.0 changes: a consumer checks
the data hold time (DHT) only from its first qualifying frame, and
go-profinet's device waits in WaitData, bounded by the CM activity timer,
until the controller's first output frame (LIMITATIONS.md, Timing).

The question: when a controller starts its outputs late, across the DHT and
up to and beyond the CM activity timeout, what do independent devices do?

Labels as in the other research notes: **OBSERVED-IN-IMPLEMENTATION** is
how one implementation behaved in this campaign, which is not necessarily
the norm. No normative statement is made here: the published IEC 61158-6-10
was not checked (LIMITATIONS.md, Timing).

## Set-up

- Controller: go-profinet's, in `otfnode controller`, with the test-only
  hook `internal/hook.ControllerFirstOutputDelay`
  (`-first-output-delay D`). The hook is not exported to applications. With
  it, the controller sends no output frame from the Connect until D after
  the device's ApplicationReady. That holds for every AR, reconnections
  included. Its inputs, records and alarms work as usual.
- Timing: send clock 1 ms, reduction ratio 8, data hold factor 32. The DHT
  is therefore 256 ms. The CM activity timeout is 10 s
  (CMIActivityTimeoutFactor 100, the controller's default).
- Devices:
  - p-net at ea5e554 (profinet-interop's `pnet` image), legacy startup;
  - pnio-rs v0.1.0 (`pnio-rs` image), advanced startup;
  - this commit's go-profinet device, which is not independent. It was
    measured in the first runs and is kept by in-memory tests.
- Cases:

  | Case | D | DHT multiple | Record traffic during D |
  |---|---|---|---|
  | `4xDHT` | 1 s | about 4 × DHT | none |
  | `12xDHT-records` | 3 s | about 12 × DHT | I&M0 and three reads of 0xAFF0 |
  | `beyond-CMI` | 12 s | 1.2 × the activity timeout | none |

- Measurement: the capture on the device's interface, decoded by tshark.
  Every time is counted from the device's ApplicationReady request
  (IOXBlockReq 0x0112). The measured events are:
  - the controller's confirmation (0x8112);
  - the first cyclic frame from each side (FrameID below 0xF800);
  - the device's first alarm frame (0xFC01 or 0xFE01) before the
    controller's Release.

  The controller's report gives the connection and abort counts and its
  last error. The device's events give its AR states.
- Tests: `interop/firstoutput_test.go` (`TestFirstOutputPnet`,
  `TestFirstOutputPnioRs`).

## Results

### p-net and pnio-rs

Run 3 was a local run under Docker Desktop of `TestFirstOutputPnet` and
`TestFirstOutputPnioRs` as committed. Every check passed. The tests write
these numbers into each check's details. Every time is measured from the
ApplicationReady request.

| Device | Case | First output frame | First input frame | Device alarm before Release | Outcome |
|---|---|---|---|---|---|
| p-net | 4xDHT | 1.007 s | 0.008 s | none | AR runs on (1 connect, 0 aborts) |
| p-net | 12xDHT-records | 3.007 s | 0.008 s | none | AR runs on; I&M0 and the three reads are answered |
| p-net | beyond-CMI | none | 0.008 s | 9.999 s, ERR-RTA "AR cmi timeout" | aborted, CF 81 FD 06; the controller connects again |
| pnio-rs | 4xDHT | 1.001 s | 0.016 s | none | AR runs on |
| pnio-rs | 12xDHT-records | 3.001 s | 0.018 s | none | AR runs on; I&M0 and the three reads are answered |
| pnio-rs | beyond-CMI | 12.002 s | 0.024 s | none | AR runs on; the wait is not supervised |

Runs 1 and 2 gave the same outcomes, within a few milliseconds. Their
assertions were still being corrected, in two places:
- p-net reports an ABORT event at every Release;
- tshark prints the FrameID in decimal, so the controller's own alarm
  reply was counted as an output frame.

### go-profinet's device

These numbers come from runs 1 and 2 of an interop test that is not kept
in the suite. In the matrix, go-profinet's own device would be counted as
a peer. The same behaviour is kept by the in-memory tests in
`controller/firstoutput_test.go`, with a 500 ms activity timeout:
`TestFirstOutputDelayHook` and `TestFirstOutputBeyondActivityTimeout`.

| Case | First output frame | First input frame | Device alarm | Device AR states | Outcome |
|---|---|---|---|---|---|
| 4xDHT | 1.000 s | 0.009 s | none | Parameterizing, ApplicationReadyPending, WaitData, Data | AR runs on |
| 12xDHT-records | 3.001 s | 0.009 s | none | as above | AR runs on |
| beyond-CMI | none | 0.007 s | 9.999 s, ERR-RTA "AR cmi timeout" (capture of run 1) | WaitData, then aborted | aborted, CF 81 FD 06 |

## Findings

1. **OBSERVED-IN-IMPLEMENTATION.** None of the three devices checks the
   DHT before the controller's first output frame. A first output frame up
   to 3 s (about 12 × DHT) after the ApplicationReady keeps the AR. This is
   the behaviour issue #148 needed. The three devices also send their own
   input frames from the ApplicationReady on, within 25 ms.
2. **OBSERVED-IN-IMPLEMENTATION.** p-net and go-profinet's device both
   bound the wait by the CM activity timeout. Each aborts the AR 10.0 s
   after the ApplicationReady, with ERR-RTA ErrorCode2 0x06 ("AR cmi
   timeout"), and without output frames. go-profinet's controller reports
   `CF 81 FD 06 (RTA: abort: CM initiator activity timeout)` and connects
   again. go-profinet's behaviour here matches p-net's.
3. **OBSERVED-IN-IMPLEMENTATION.** pnio-rs v0.1.0 does not bound the wait.
   Its AR stays in Data for 12 s without an output frame, and it takes the
   outputs once they start.
4. Record traffic during the delay changed no outcome. Reads and I&M0 were
   answered while the outputs were held back, on all three devices.
   go-profinet's device stops its activity timer for a request and restarts
   it at the response (LIMITATIONS.md). Reads that come only at the start
   of the delay, as here, cannot show whether a peer restarts the timer; no
   case spaced reads across the 10 s timeout.

## Not covered

- **The reverse direction.** This would be an independent controller that
  starts its outputs late against go-profinet's device. None of the
  matrix's controllers (profinet-py, profinet-rs, the otfabric release) can
  hold its outputs back. Only go-profinet's in-memory tests cover it
  (`device` WaitData tests and `controller/firstframe_test.go`).
- **CODESYS,** the peer of issue #148, and any commercial device.
- **Activity timeouts other than 10 s,** and DHTs other than 256 ms.
- **Whether a read or write in the delay extends the activity timeout** at
  p-net or pnio-rs. This would need reads spaced across 10 s.
