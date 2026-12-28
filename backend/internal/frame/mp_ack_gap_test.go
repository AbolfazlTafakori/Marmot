package frame

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"
)

// An ACK's ranges descend. A gap so large that adding the two skipped numbers
// overflows must be refused, not read as ranges that overlap.
func TestAckGapThatOverflowsIsRejected(t *testing.T) {
	for _, gap := range []uint64{math.MaxUint64 - 1, math.MaxUint64, 100} {
		b := []byte{byte(FrameAck)}
		b = binary.AppendUvarint(b, 100) // largest
		b = binary.AppendUvarint(b, 0)   // delay
		b = binary.AppendUvarint(b, 1)   // one more range
		b = binary.AppendUvarint(b, 10)  // first range: 90..100
		b = binary.AppendUvarint(b, gap)
		b = binary.AppendUvarint(b, 5)
		var f Frame
		if _, err := ParseFrame(b, &f); !errors.Is(err, ErrBadFrame) {
			t.Fatalf("gap %d: %v, ranges %+v", gap, err, f.Ranges)
		}
	}
}
