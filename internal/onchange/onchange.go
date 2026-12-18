// Package onchange calls an application's function for the cyclic frames of a consumer that changed.
package onchange

import (
	"bytes"

	"github.com/otfabric/go-profinet/rt"
)

// Of returns an update function for rt.Consumer.OnUpdate that calls f for the first C_SDU and for each that differs
// from the last one f was called for, in its data or in its data status. The consumer calls it one call at a time.
func Of(f func()) func([]byte, rt.DataStatus) {
	var last []byte
	var lastStatus rt.DataStatus
	first := true
	return func(c []byte, s rt.DataStatus) {
		if !first && s == lastStatus && bytes.Equal(c, last) {
			return
		}
		first, lastStatus = false, s
		last = append(last[:0], c...)
		f()
	}
}
