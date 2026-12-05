// SPDX-License-Identifier: MIT

package device

import (
	"context"
	"log"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/otfabric/go-profinet"
	"github.com/otfabric/go-profinet/controller"
	"github.com/otfabric/go-profinet/dcp"
	"github.com/otfabric/go-profinet/ethernet"
	"github.com/otfabric/go-profinet/internal/hook"
	"github.com/otfabric/go-profinet/pnio"
	"github.com/otfabric/go-profinet/rpc"
	"github.com/otfabric/go-profinet/rt"
)

// heldWriter holds every Write until it is let go; entered is closed at
// the first.
type heldWriter struct {
	once    sync.Once
	entered chan struct{}
	letGo   chan struct{}
}

func newHeldWriter(t *testing.T) *heldWriter {
	w := &heldWriter{entered: make(chan struct{}), letGo: make(chan struct{})}
	// Registered first, so it runs after the device's Close.
	t.Cleanup(func() { close(w.letGo) })
	return w
}

func (w *heldWriter) Write(b []byte) (int, error) {
	w.once.Do(func() { close(w.entered) })
	<-w.letGo
	return len(b), nil
}

// heldLogger returns the library's NewStdLogger on a writer that takes
// nothing until the test ends.
func heldLogger(t *testing.T) (profinet.Logger, *heldWriter) {
	w := newHeldWriter(t)
	return profinet.NewStdLogger(log.New(w, "", 0)), w
}

// outputs sends the AR's output frames from the peer.
func outputs(d *Device, p *peer, u rpc.UUID) (*rt.Provider, *ar) {
	d.mu.Lock()
	a := d.ars[u]
	d.mu.Unlock()
	prov := rt.NewProvider(rt.ProviderConfig{
		FrameID: a.consumer.FrameID(), DataLength: a.outLayout.DataLength, CounterStep: 1,
		Dst: d.mux.HardwareAddr(), Src: p.mux.HardwareAddr(), Send: p.mux.Send,
	})
	// The peer's Send is the library's: Tick calls it, as a controller's.
	hook.RTProviderInline(prov)
	return prov, a
}

// TestLoggingLane (C1, C8): the device's goroutines never wait for its
// Logger. With the library's NewStdLogger on a writer that takes nothing,
// ARs are established and their cyclic data flows both ways; the data
// hold time, the controller's ERR PDU and AbortAR end them; a new AR
// runs after each; Close returns.
func TestLoggingLane(t *testing.T) {
	lg, w := heldLogger(t)
	n := newNet(t)
	h := newRecHandler()
	d, _ := n.device(h, func(c *Config) { c.Logger = lg })
	p := n.peer(d, "192.168.0.2", true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// An AR whose data hold time is about a second.
	req := p.ioCAR()
	req.IOCRs[1].ReductionRatio, req.IOCRs[1].DataHoldFactor = 32, 30
	p.establish(req)
	select {
	case <-w.entered:
	case <-ctx.Done():
		t.Fatal("the Logger was never called")
	}
	prov, a := outputs(d, p, req.AR.ARUUID)
	eventually(t, 5*time.Second, "cyclic data both ways", func() bool {
		prov.Tick(ctx)
		return a.consumer.Stats().Received >= 10 && a.provider.Stats().Sent >= 2
	})
	// The outputs stop: the data hold time ends the AR.
	h.waitReason(t, req.AR.ARUUID, pnio.AbortConsumerDHT)
	waitAR(t, d, req.AR.ARUUID, ARStateClosed)

	// The next AR ends by the controller's ERR PDU.
	req = p.ioCAR()
	resp := p.establish(req)
	prov, a = outputs(d, p, req.AR.ARUUID)
	eventually(t, 5*time.Second, "cyclic data of the second AR", func() bool {
		prov.Tick(ctx)
		return a.consumer.Stats().Received >= 10 && a.provider.Stats().Sent >= 2
	})
	_, lo := p.openAlarms(req, resp, nil)
	if err := lo.SendErr(ctx, pnio.AbortStatus(pnio.AbortUser)); err != nil {
		t.Fatal(err)
	}
	h.waitReason(t, req.AR.ARUUID, pnio.AbortUser)
	waitAR(t, d, req.AR.ARUUID, ARStateClosed)

	// The next AR ends by AbortAR.
	req = p.ioCAR()
	p.establish(req)
	if err := d.AbortAR(req.AR.ARUUID); err != nil {
		t.Fatal(err)
	}
	waitAR(t, d, req.AR.ARUUID, ARStateClosed)

	closed := make(chan struct{})
	go func() {
		_ = d.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("Close did not return")
	}
}

// TestLoggingLaneAcyclic (C1, C8): the RPC and DCP goroutines never wait
// for the Logger. With the library's NewStdLogger on a writer that takes
// nothing, after packets the RPC server and the DCP responder drop (each
// logged at Debug), a DCP Identify, Get and Signal (audited at Info) are answered,
// and an AR is established, read and released.
func TestLoggingLaneAcyclic(t *testing.T) {
	lg, w := heldLogger(t)
	n := newNet(t)
	d, _ := n.device(nil, func(c *Config) { c.Logger = lg })
	p := n.peer(d, "192.168.0.2", true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	conn, err := p.stack.ListenUDP(0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	rpcAddr := &net.UDPAddr{IP: net.ParseIP(devIP).To4(), Port: rpc.Port}
	// A DCP Identify request whose DCPDataLength exceeds the frame.
	bad := (&ethernet.Frame{Dst: d.mux.HardwareAddr(), Src: p.mux.HardwareAddr(), EtherType: ethernet.EtherTypeProfinet,
		Payload: []byte{0xFE, 0xFE, 0x05, 0x00, 0, 0, 0, 1, 0, 0, 0xFF, 0xFF}}).Encode()
	const dropped = 16 // within the receive queues: each one reaches its goroutine
	for range dropped {
		if _, err := conn.WriteTo([]byte{0xde, 0xad}, rpcAddr); err != nil {
			t.Fatal(err)
		}
		if err := p.mux.Send(ctx, bad); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-w.entered:
	case <-ctx.Done():
		t.Fatal("the Logger was never called")
	}
	eventually(t, 10*time.Second, "the drops counted", func() bool {
		s := d.Stats()
		return s.RPC.Malformed == dropped && s.DCP.Malformed == dropped
	})

	cli, err := dcp.NewClient(p.mux, dcp.ClientOptions{Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cli.Close() }()
	id, err := cli.IdentifyName(ctx, "dut", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cli.GetIdentity(ctx, id.MAC); err != nil {
		t.Fatal(err)
	}
	if err := cli.Signal(ctx, id.MAC); err != nil {
		t.Fatal(err)
	}

	req := p.ioCAR()
	p.establish(req)
	if _, err := p.rc.Read(ctx, req.AR.ARUUID, controller.Record{Slot: 0, Subslot: 1, Index: pnio.IndexIM0}, 0); err != nil {
		t.Fatal(err)
	}
	if err := p.release(req); err != nil {
		t.Fatal(err)
	}
	waitAR(t, d, req.AR.ARUUID, ARStateClosed)
}

// TestCyclicPathAllocatesNothingWithALogger (C12): with a Logger set,
// building the input C_SDU and storing the output C_SDU allocate nothing.
func TestCyclicPathAllocatesNothingWithALogger(t *testing.T) {
	lg, _ := heldLogger(t)
	n := newNet(t)
	d, _ := n.device(nil, func(c *Config) { c.Logger = lg })
	p := n.peer(d, "192.168.0.2", true)
	req := p.ioCAR()
	p.establish(req)
	d.mu.Lock()
	a := d.ars[req.AR.ARUUID]
	d.mu.Unlock()
	in := make([]byte, a.inLayout.DataLength)
	out := make([]byte, a.outLayout.DataLength)
	if n := testing.AllocsPerRun(1000, func() {
		d.fillInputs(a, in)
		d.storeOutputs(a, out, rt.DefaultDataStatus)
	}); n != 0 {
		t.Fatalf("%v allocations per cycle", n)
	}
}

// TestNopLoggerHasNoLane: without a Logger, or with NopLogger, the device
// starts no lane.
func TestNopLoggerHasNoLane(t *testing.T) {
	n := newNet(t)
	d, _ := n.device(nil, func(c *Config) { c.Logger = profinet.NopLogger() })
	if d.lane != nil {
		t.Fatal("a lane for NopLogger")
	}
}
