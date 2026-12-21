package provision

import (
	"fmt"

	"marmot/internal/serviceprofile"
)

// An allocation outlives a plan while the supervisor still reports its slot.
// The same slot number can mean different port ranges after a topology edit.
type allocation struct {
	Base, Width int
	Devices     []int
	Kernel      map[string]kernelLease
}
type kernelLease struct{ Device, Port int }

func (b binding) key() string {
	return fmt.Sprintf("%s/%s/%s/%s/%s", b.mode, b.in.ID, b.in.IP, b.out.ID, b.out.IP)
}
func deviceIndex(slot, index, count int) int {
	return index + min(slot, 4)*max(64, count) + max(0, slot-4)*count
}
func (p Plan) allocation(slot int, prior map[string]kernelLease, legacy bool) allocation {
	t, _ := p.topology()
	a := allocation{Base: int(p.TransportPort) + slot*t.width, Width: t.width, Kernel: map[string]kernelLease{}}
	for i := range t.managed {
		b := &t.managed[i]
		n := deviceIndex(slot, b.index, len(t.managed))
		if serviceprofile.FamilyFor(b.mode) == serviceprofile.Kernel {
			k, ok := prior[b.key()]
			if !ok {
				k = kernelLease{n, a.Base + b.offset}
				if legacy {
					k = kernelLease{b.index, int(p.TransportPort) + b.offset}
				}
			}
			a.Kernel[b.key()] = k
		} else {
			a.Devices = append(a.Devices, n)
		}
	}
	return a
}
func (a allocation) owns(port int) bool { return port >= a.Base && port < a.Base+a.Width }
func (op *Operation) planSlot(p Plan, slot int) bool {
	d := op.Before
	if len(d.Resources) == 0 && !d.Plan.MembershipChanged(p) {
		return true
	}
	current := d.Slot
	if d.Alternate {
		current = 1
	}
	live := map[int]allocation{}
	occupied := map[int]bool{}
	for i := 0; i < op.used.BitLen() || i <= current; i++ {
		if i != current && op.used.Bit(i) == 0 {
			continue
		}
		a, ok := d.Resources[i]
		if !ok {
			if len(d.Resources) != 0 {
				return false
			}
			a = d.Plan.allocation(i, nil, true)
		}
		live[i] = a
		for _, n := range a.Devices {
			occupied[n] = true
		}
		for _, k := range a.Kernel {
			occupied[k.Device] = true
		}
	}
	a := p.allocation(slot, live[current].Kernel, false)
	if len(a.Devices)+len(a.Kernel) == 0 && len(d.Resources) == 0 && p.width() == d.Plan.width() {
		return true
	}
	for _, prev := range live {
		if a.owns(prev.Base) || prev.owns(a.Base) {
			return false
		}
		for _, t := range p.allTunnels() {
			for _, svc := range t.Services {
				if prev.owns(int(svc.ListenPort)) || prev.owns(int(svc.TargetPort)) {
					return false
				}
			}
		}
		for _, k := range prev.Kernel {
			if a.owns(k.Port) {
				return false
			}
		}
	}
	for _, n := range a.Devices {
		if occupied[n] {
			return false
		}
	}
	for id, k := range a.Kernel {
		if live[current].Kernel[id] != k && occupied[k.Device] {
			return false
		}
		for _, t := range p.allTunnels() {
			for _, svc := range t.Services {
				if k.Port == int(svc.ListenPort) || k.Port == int(svc.TargetPort) {
					return false
				}
			}
		}
	}
	live[slot] = a
	op.Resources = live
	return true
}
