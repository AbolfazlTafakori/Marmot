package node

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"marmot/internal/core"
	"marmot/internal/crypto"
	"marmot/internal/frame"
	"marmot/internal/session"
)

type prefixStream struct {
	fakeAwaitStream
	data  string
	short bool
}

func (s *prefixStream) Write(p []byte) (int, error) {
	s.data += string(p)
	if s.short {
		return len(p) - 1, nil
	}
	return len(p), nil
}

func TestPrefixCommit(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		proto                core.Proto
		retry, short, second bool
		reply                error
		want                 string
	}{
		{"success", core.ProtoTCP, false, false, false, nil, "hello"},
		{"lost", core.ProtoTCP, false, false, false, io.ErrUnexpectedEOF, "hello"},
		{"partial", core.ProtoTCP, false, true, false, nil, "hello"},
		{"retry", core.ProtoTCP, true, false, false, nil, ""},
		{"backup", core.ProtoTCP, false, false, true, nil, ""},
		{"datagram", core.ProtoUDP, false, false, false, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &prefixStream{short: tc.short}
			awaited, reads, opens := 0, 0, 0
			st.awaitFn = func(context.Context) error {
				awaited++
				if st.data != tc.want {
					t.Fatalf("before reply got %q", st.data)
				}
				return tc.reply
			}
			links := map[core.NodeID]*peerLink{}
			for _, id := range []core.NodeID{"a", "b"} {
				links[id] = linkWithSession(&fakePeerSession{
					peer: id, caps: crypto.CapUDP, role: session.Initiator,
					stats: readyDirectStats(time.Millisecond), done: make(chan struct{}),
					openFunc: func(context.Context, frame.StreamHeader) (session.Stream, error) {
						opens++
						return st, nil
					},
				})
				if !tc.second {
					break
				}
			}
			n := newRoutingTestNode(links, map[core.NodeID]int{"a": 1, "b": 1}, 7)
			h := frame.StreamHeader{Proto: tc.proto, Class: core.ClassVIP, TargetPort: 22}
			got, err := n.openStream(t.Context(), nil, h, openOptions{
				allowAmbiguousRetry: tc.retry,
				prefix:              func() ([]byte, error) { reads++; return []byte("hello"), nil },
			})
			if got != nil {
				defer func() { _ = got.Close() }()
			}
			wantErr := tc.reply
			wantAwait := 1
			if tc.short {
				wantErr = io.ErrShortWrite
				wantAwait = 0
			}
			if !errors.Is(err, wantErr) {
				t.Fatalf("got %v, want %v", err, wantErr)
			}
			if err != nil && !st.closed.Load() {
				t.Fatal("failed stream left open")
			}
			wantReads := 0
			if tc.want != "" {
				wantReads = 1
			}
			if opens != 1 || reads != wantReads || awaited != wantAwait {
				t.Fatalf("opens=%d reads=%d awaits=%d", opens, reads, awaited)
			}
		})
	}
}

func TestPipelineAccounting(t *testing.T) {
	inner, outer := core.NewQuotaCounter(0), core.NewQuotaCounter(0)
	st := &shapedStream{quota: outer, Stream: &shapedStream{quota: inner, Stream: &prefixStream{}}}
	if !canPipeline(st) {
		t.Fatal("unlimited account blocked")
	}
	if err := session.WritePrefix(t.Context(), st, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if inner.Used() != 5 || outer.Used() != 5 {
		t.Fatal("accounting mismatch")
	}
	inner.SetLimit(10)
	if canPipeline(st) {
		t.Fatal("limited nested account allowed")
	}
	inner.SetLimit(0)
	st.limiter = core.NewRateLimiter(10)
	if canPipeline(st) {
		t.Fatal("rate limited stream allowed")
	}
}
