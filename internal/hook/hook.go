// SPDX-License-Identifier: MIT

// Package hook lets the library's own packages reach unexported
// mechanisms of other packages without exporting them to applications.
package hook

import "time"

// RTInline, set by package rt, registers fn (a func([]byte,
// rt.DataStatus)) as the library's own update function of consumer (an
// *rt.Consumer): it runs on the receiving goroutine, which an
// application's OnUpdate never does. Only the device and the controller
// use it, with functions of their own that do not block.
var RTInline func(consumer, fn any)

// RTProviderInline, set by package rt, marks the Fill and Send of
// provider (an *rt.Provider) as the library's own: Tick calls them
// itself, which it never does with an application's. Only the device and
// the controller use it, with functions of their own that do not block.
var RTProviderInline func(provider any)

// DCPLiveIdentity, set by package dcp, registers identity (a func()
// dcp.Identity) as the library's own identity function of responder (a
// *dcp.Responder): Identify, Get and Hello call it instead of answering
// from the snapshot. Only the device uses it, with a function of its own
// that does not block.
var DCPLiveIdentity func(responder, identity any)

// ControllerFirstOutputDelay, set by package controller, makes the devices
// of controller (a *controller.Controller) send no output frame from the
// Connect until delay after the device's ApplicationReady, for every AR
// that starts from then on; 0 turns it off. It exists for the interop campaign on the first output's timing
// (docs/research/FIRST-OUTPUT-DELAY.md): a controller that starts its
// outputs late, as CODESYS did in issue #148. Only otfnode uses it.
var ControllerFirstOutputDelay func(controller any, delay time.Duration)
