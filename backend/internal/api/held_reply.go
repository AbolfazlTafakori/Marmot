package api

import (
	"bytes"
	"net/http"
)

// heldReply keeps a reply in memory until it is sent. A handler that answers
// while it holds a lock would otherwise hold it for as long as its client
// takes to read. Defer send before locking, so that it runs after unlocking.
type heldReply struct {
	to     http.ResponseWriter
	status int
	body   bytes.Buffer
}

func holdReply(w http.ResponseWriter) (held *heldReply, send func()) {
	held = &heldReply{to: w}
	return held, func() {
		if held.status == 0 {
			return
		}
		held.to.WriteHeader(held.status)
		if held.body.Len() > 0 {
			_, _ = held.to.Write(held.body.Bytes())
		}
	}
}

func (h *heldReply) Header() http.Header { return h.to.Header() }

func (h *heldReply) WriteHeader(status int) {
	if h.status == 0 {
		h.status = status
	}
}

func (h *heldReply) Write(b []byte) (int, error) {
	h.WriteHeader(http.StatusOK)
	return h.body.Write(b)
}
