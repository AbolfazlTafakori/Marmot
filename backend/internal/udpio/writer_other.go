//go:build !linux

package udpio

import "net/netip"

// Write sends every packet to one address, in order.
func (w *Writer) Write(pkts [][]byte, to netip.AddrPort) error {
	for _, p := range pkts {
		if _, err := w.c.WriteToUDPAddrPort(p, to); err != nil {
			return err
		}
	}
	return nil
}
