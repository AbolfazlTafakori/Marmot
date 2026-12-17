package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
)

const (
	idempotencyHeader = "X-Idempotency-Key"
	idempotencyTTL    = 15 * time.Minute
	idempotencyMaxCap = 512
)

type idempotencyRecord struct {
	bodyHash string
	status   int
	body     []byte
	expires  time.Time
}

type idempotencyStore struct {
	mu      sync.Mutex
	records map[string]idempotencyRecord
}

func newIdempotencyStore() *idempotencyStore {
	return &idempotencyStore{records: make(map[string]idempotencyRecord)}
}

func (s *idempotencyStore) lookup(key string, now time.Time) (idempotencyRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.records {
		if now.After(v.expires) {
			delete(s.records, k)
		}
	}
	rec, ok := s.records[key]
	return rec, ok
}

func (s *idempotencyStore) save(key string, rec idempotencyRecord, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.records) >= idempotencyMaxCap {
		for k, v := range s.records {
			if now.After(v.expires) || len(s.records) >= idempotencyMaxCap {
				delete(s.records, k)
			}
		}
	}
	s.records[key] = rec
}

// withIdempotency enforces X-Idempotency-Key semantics for mutating operations
// (Section 4.6): replaying the exact same key+body after a browser/network drop
// returns the cached response without duplicating side effects; reusing the
// same key with a different body is rejected with 409 Conflict.
func (s *Server) withIdempotency(w http.ResponseWriter, r *http.Request, a *authCtx, next func(http.ResponseWriter, *http.Request, *authCtx)) {
	rawKey := strings.TrimSpace(r.Header.Get(idempotencyHeader))
	if rawKey == "" {
		next(w, r, a)
		return
	}
	bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "could not read request body")
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(bodyBytes))
	sum := sha256.Sum256(bodyBytes)
	bodyHash := hex.EncodeToString(sum[:])

	adminID := ""
	if a != nil && a.admin != nil {
		adminID = a.admin.ID
	}
	scopeKey := fmt.Sprintf("%s|%s|%s|%s", adminID, r.Method, r.URL.Path, rawKey)
	now := s.now()
	if rec, ok := s.idemp.lookup(scopeKey, now); ok {
		if rec.bodyHash != bodyHash {
			writeError(w, http.StatusConflict, "idempotency_conflict", "idempotency key already used with a different request payload")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Idempotency-Replayed", "true")
		w.WriteHeader(rec.status)
		_, _ = w.Write(rec.body)
		return
	}

	rr := httptest.NewRecorder()
	next(rr, r, a)
	respBody := rr.Body.Bytes()
	if rr.Code >= 200 && rr.Code < 300 {
		s.idemp.save(scopeKey, idempotencyRecord{
			bodyHash: bodyHash,
			status:   rr.Code,
			body:     append([]byte(nil), respBody...),
			expires:  now.Add(idempotencyTTL),
		}, now)
	}
	for k, vals := range rr.Header() {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(rr.Code)
	_, _ = w.Write(respBody)
}
