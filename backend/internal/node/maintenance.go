package node

import "time"

// HoldIfIdle closes admission only after all accepted streams and outbound
// OPENs have completed. Existing user traffic never waits for maintenance.
// The bounded lease reopens admission if the installer disappears.
func (n *Node) HoldIfIdle() bool { return n.holdIfIdle(30 * time.Second) }

func (n *Node) admit() bool {
	n.admission.RLock()
	if n.reserved {
		n.admission.RUnlock()
		return false
	}
	return true
}

func (n *Node) holdIfIdle(lease time.Duration) bool {
	if !n.admission.TryLock() {
		return false
	}
	defer n.admission.Unlock()
	if n.reserved {
		return false
	}
	n.mu.RLock()
	idle := n.running
	if idle {
		for _, ref := range n.liveSessionInventoryLocked() {
			if ref.s.NumStreams() != 0 {
				idle = false
				break
			}
		}
	}
	n.mu.RUnlock()
	if !idle {
		return false
	}
	n.reserved = true
	time.AfterFunc(lease, func() { n.admission.Lock(); n.reserved = false; n.admission.Unlock() })
	return true
}
