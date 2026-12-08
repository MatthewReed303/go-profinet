// SPDX-License-Identifier: MIT

package e2e

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/otfabric/go-profinet/controller"
	"github.com/otfabric/go-profinet/dcp"
	"github.com/otfabric/go-profinet/device"
	"github.com/otfabric/go-profinet/model"
	"github.com/otfabric/go-profinet/pnio"
	"github.com/otfabric/go-profinet/snmp"
)

// snmpAnswers reports whether the agent at ip answers a GetRequest with
// community c.
func snmpAnswers(t *testing.T, conn net.PacketConn, ip, c string) bool {
	t.Helper()
	m := snmp.Message{Version: snmp.Version2c, Community: []byte(c), PDU: snmp.PDU{Type: snmp.PDUGetRequest, RequestID: 3,
		VarBinds: []snmp.VarBind{{Name: snmp.MustParseOID("1.3.6.1.2.1.1.5.0"), Value: snmp.Null()}}}}
	b, err := m.AppendTo(nil)
	if err != nil {
		t.Fatal(err)
	}
	dst := &net.UDPAddr{IP: net.ParseIP(ip).To4(), Port: snmp.Port}
	buf := make([]byte, 2000)
	for range 3 {
		if _, err := conn.WriteTo(b, dst); err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		if _, _, err := conn.ReadFrom(buf); err == nil {
			return true
		}
	}
	return false
}

// TestSecurityClass1Parts: the two parts of PROFINET Security Class 1
// this library implements, between its controller and its device. A
// controller that sets RejectDCPsetRequests makes the device refuse a
// tool's DCP Set (but not Signal) while the AR runs; the controller
// replaces the SNMP community with CIMSNMPAdjust and reads CIMSNMPReal;
// once the controller is gone, DCP Set works again.
func TestSecurityClass1Parts(t *testing.T) {
	e := newEnv(t, 11)
	audit := &auditRecorder{}
	dev, dn := e.device("dut", "192.168.0.10", testModel(), nil, func(c *device.Config) {
		c.SNMP = &device.SNMPConfig{Community: "public", Adjustable: true}
		c.DCPPolicy = dcp.Policy{Audit: audit.add}
	})
	ctrl, _ := e.controller("192.168.0.1")
	// stallHold: the test is about DCP and SNMP, not cyclic timing; a
	// runner stall beyond the default hold time aborted the AR (macOS CI,
	// and 4 of 300 runs with GOMAXPROCS=1 under -race, on main as well).
	cd, err := ctrl.AddDevice(controller.DeviceConfig{StationName: "dut", Model: testModel(), RejectDCPSet: true,
		DataHoldFactor: stallHold, WatchdogFactor: stallHold})
	if err != nil {
		t.Fatal(err)
	}
	waitState(t, cd, controller.StateRunning, 10*time.Second)
	if ars := dev.ARs(); len(ars) != 1 || !ars[0].RejectDCPSet {
		t.Fatalf("ARs %+v", ars)
	}

	tool := e.node("192.168.0.50")
	cli, err := dcp.NewClient(tool.mux, dcp.ClientOptions{Timeout: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cli.Close() }()
	ctx := context.Background()
	mac := dn.mux.HardwareAddr()
	var se *dcp.SetError
	if err := cli.SetName(ctx, mac, "renamed", true); !errors.As(err, &se) || se.Code != dcp.BlockErrorSetNotPossible {
		t.Fatalf("set name: %v", err)
	}
	if err := cli.Signal(ctx, mac); err != nil {
		t.Fatalf("signal: %v", err)
	}
	// Audit runs on the responder's observation goroutine, after the
	// answer went out.
	eventually(t, 5*time.Second, "the audit event", func() bool { return audit.count(dcp.AuditRejectedByAR) == 1 })
	if st, _ := cd.State(); audit.count(dcp.AuditRejectedByAR) != 1 || dev.StationName() != "dut" || st != controller.StateRunning {
		t.Fatal("the refused Set changed something")
	}

	conn, err := tool.stack.ListenPacket(ctx, "udp4", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if !snmpAnswers(t, conn, "192.168.0.10", "public") {
		t.Fatal("configured community")
	}
	ifc := controller.Record{Slot: 0, Subslot: model.SubslotInterface, Index: pnio.IndexCIMSNMPAdjust}
	adj := pnio.CIMSNMPAdjust{Control: pnio.SNMPReadOnly, ReadOnlyCommunity: "plant-7"}
	if err := cd.WriteRecord(ctx, ifc, adj.Append(nil)); err != nil {
		t.Fatal(err)
	}
	if snmpAnswers(t, conn, "192.168.0.10", "public") || !snmpAnswers(t, conn, "192.168.0.10", "plant-7") {
		t.Fatal("community not replaced")
	}
	ifc.Index = pnio.IndexCIMSNMPReal
	b, err := cd.ReadRecord(ctx, ifc, 0)
	blk, _, _ := pnio.ReadBlock(b)
	if r, derr := pnio.DecodeCIMSNMPReal(blk); err != nil || derr != nil || r.Control != pnio.SNMPReadOnly {
		t.Fatalf("CIMSNMPReal %+v %v %v", r, err, derr)
	}

	if err := cd.Close(); err != nil {
		t.Fatal(err)
	}
	eventually(t, 10*time.Second, "AR gone", func() bool { return len(dev.ARs()) == 0 })
	if err := cli.SetName(ctx, mac, "renamed", true); err != nil {
		t.Fatalf("set name after the AR: %v", err)
	}
}
