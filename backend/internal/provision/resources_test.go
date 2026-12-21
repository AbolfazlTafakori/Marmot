package provision

import (
	"bytes"
	"encoding/json"
	"math/big"
	"testing"

	"marmot/internal/serviceprofile"
)

func TestMembershipLayoutAllModes(t *testing.T) {
	for _, mode := range Modes() {
		t.Run(mode, func(t *testing.T) {
			p := example()
			p.Mode = mode
			p.Exits[1].IP = "198.51.100.2"
			if mode == "ip6gre" {
				p.Exits[0].IP, p.Exits[1].IP = "2001:db8:1::1", "2001:db8:1::2"
				p.Entries[0].IP, p.Entries[1].IP = "2001:db8:2::1", "2001:db8:2::2"
			}
			small := p
			small.Exits = p.Exits[1:]
			small.Entries = p.Entries[1:]
			d := Deployment{Plan: small}
			used := big.NewInt(1)
			original, err := small.compile()
			if err != nil {
				t.Fatal(err)
			}
			for i, next := range []Plan{p, small, p, small} {
				if !d.Plan.liveMembers(next) {
					t.Fatal("not eligible", i)
				}
				op := Operation{Before: d, used: used}
				slot := 0
				for ; slot < 32; slot++ {
					if used.Bit(slot) == 0 && op.planSlot(next, slot) {
						break
					}
				}
				if slot == 32 {
					t.Fatal("no free generation", i)
				}
				a := op.Resources[slot]
				layouts, err := next.compileAllocated(slot, a.Kernel)
				if err != nil {
					t.Fatal(i, err)
				}
				for _, h := range small.hosts() {
					if serviceprofile.FamilyFor(mode) == serviceprofile.Kernel {
						for name, data := range original[h.ID].files {
							if !bytes.Equal(layouts[h.ID].files[name], data) {
								t.Fatal("retained kernel changed", name)
							}
						}
					}
				}
				for id, prev := range op.Resources {
					if id == slot {
						continue
					}
					if a.owns(prev.Base) || prev.owns(a.Base) {
						t.Fatal("overlap")
					}
				}
				used.SetBit(used, slot, 1)
				raw, err := json.Marshal(Deployment{Plan: next, Slot: slot, Resources: op.Resources})
				if err != nil {
					t.Fatal(err)
				}
				d = Deployment{}
				if err = json.Unmarshal(raw, &d); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
