package udp

import "sync"

// packetQueue hands received datagrams from the socket's reader to the
// connection's. The reader of a busy socket gets many at once: it adds them
// all, then wakes the other side once.
type packetQueue struct {
	mu    sync.Mutex
	items [][]byte
	head  int
	ready chan struct{} // holds a token while items may be waiting
}

func newPacketQueue() *packetQueue { return &packetQueue{ready: make(chan struct{}, 1)} }

// add queues d, or drops it as the network would if the reader is far behind.
func (q *packetQueue) add(d []byte) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items)-q.head >= recvQueue {
		return
	}
	if q.head > 0 && len(q.items) == cap(q.items) {
		n := copy(q.items, q.items[q.head:])
		clear(q.items[n:])
		q.items, q.head = q.items[:n], 0
	}
	q.items = append(q.items, d)
}

// wake tells the reader that datagrams were added.
func (q *packetQueue) wake() {
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

func (q *packetQueue) take() ([]byte, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.head == len(q.items) {
		return nil, false
	}
	d := q.items[q.head]
	q.items[q.head] = nil
	if q.head++; q.head == len(q.items) {
		q.items, q.head = q.items[:0], 0
	}
	return d, true
}

func (q *packetQueue) len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items) - q.head
}
