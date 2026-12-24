//go:build !linux

package transport

// TCPCounter reads what the kernel knows about the socket below a connection.
type TCPCounter struct{}

// NewTCPCounter returns nil: this platform tells us nothing of use.
func NewTCPCounter(any) *TCPCounter { return nil }

// Read never knows anything.
func (*TCPCounter) Read() (TCPState, bool) { return TCPState{}, false }

// SearchAgain does nothing here.
func (*TCPCounter) SearchAgain() {}
