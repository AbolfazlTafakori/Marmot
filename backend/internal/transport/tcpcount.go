package transport

import "time"

// TCPState is what the kernel knows about a TCP connection.
type TCPState struct {
	// RTT is the smoothed round trip of single segments. Unlike the one a
	// stream's reader sees, it does not grow while a lost segment is sent
	// again.
	RTT time.Duration
	// Searching: the congestion control has not found the path's rate yet.
	Searching bool
	// Sent counts segments with data, Resent how many of them were repeats.
	Sent, Resent uint32
}
