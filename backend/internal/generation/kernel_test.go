package generation

import "testing"

func TestSharedUnitsAndSlotOccupancy(t *testing.T) {
	shared, private := splitUnits("marmot-kernel@link0 marmot-carrier@link1 marmot-kernel@link2")
	if shared != "marmot-kernel@link0 marmot-kernel@link2" || private != "marmot-carrier@link1" {
		t.Fatal(shared, private)
	}
	s := supervisor{active: &worker{slot: slotOf([]byte("# fleet-slot=2\n"))}, other: &worker{slot: 1}, draining: []*worker{{slot: slotOf(nil)}, {slot: 3}}}
	if s.occupied().Uint64() != 15 {
		t.Fatal(s.occupied())
	}
	s.other = &worker{slot: slotOf([]byte("# fleet-slot=129\n"))}
	if s.occupied().Bit(129) != 1 || slotOf([]byte("# fleet-slot=65536\n")) != -1 {
		t.Fatal("invalid extended slot handling")
	}
	s.other = nil
	if s.occupied().Uint64() != 13 {
		t.Fatal(s.occupied())
	}
}
