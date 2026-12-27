package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	idempotencyHeader  = "X-Idempotency-Key"
	idempotencyTTL     = 15 * time.Minute
	idempotencyMaxCap  = 512
	idempotencyMaxBody = 1 << 20
)

type idempotencyRecord struct {
	BodyHash string    `json:"bodyHash"`
	Status   int       `json:"status"`
	Body     []byte    `json:"body"`
	Expires  time.Time `json:"expires"`
}

type inflightOp struct {
	bodyHash string
	done     chan struct{}
	rec      idempotencyRecord
	saved    bool
}

type idempotencyStore struct {
	mu       sync.Mutex
	path     string
	records  map[string]idempotencyRecord
	inflight map[string]*inflightOp
}

func newIdempotencyStore(persistPath string) *idempotencyStore {
	st := &idempotencyStore{
		path:     persistPath,
		records:  make(map[string]idempotencyRecord),
		inflight: make(map[string]*inflightOp),
	}
	if persistPath != "" {
		if b, err := os.ReadFile(persistPath); err == nil {
			var loaded map[string]idempotencyRecord
			if json.Unmarshal(b, &loaded) == nil && loaded != nil {
				now := time.Now()
				for k, v := range loaded {
					if now.Before(v.Expires) {
						st.records[k] = v
					}
				}
			}
		}
	}
	return st
}

// acquire checks completed records and in-flight operations atomically.
// If another identical request is already running, it waits for it to finish.
func (s *idempotencyStore) acquire(key, bodyHash string, now time.Time) (rec idempotencyRecord, replayed, conflict bool, leader *inflightOp) {
	for {
		s.mu.Lock()
		for k, v := range s.records {
			if now.After(v.Expires) {
				delete(s.records, k)
			}
		}
		if existing, ok := s.records[key]; ok {
			s.mu.Unlock()
			if existing.BodyHash != bodyHash {
				return idempotencyRecord{}, false, true, nil
			}
			return existing, true, false, nil
		}
		if in, ok := s.inflight[key]; ok {
			if in.bodyHash != bodyHash {
				s.mu.Unlock()
				return idempotencyRecord{}, false, true, nil
			}
			ch := in.done
			s.mu.Unlock()
			<-ch
			if in.saved {
				return in.rec, true, false, nil
			}
			// Leader failed (non-2xx): loop and let a waiting request become leader.
			continue
		}
		op := &inflightOp{bodyHash: bodyHash, done: make(chan struct{})}
		s.inflight[key] = op
		s.mu.Unlock()
		return idempotencyRecord{}, false, false, op
	}
}

func (s *idempotencyStore) complete(key string, op *inflightOp, rec idempotencyRecord, save bool, now time.Time) {
	s.mu.Lock()
	var persistData []byte
	if save {
		if len(s.records) >= idempotencyMaxCap {
			for k, v := range s.records {
				if now.After(v.Expires) || len(s.records) >= idempotencyMaxCap {
					delete(s.records, k)
				}
			}
		}
		s.records[key] = rec
		op.rec = rec
		op.saved = true
		if s.path != "" {
			persistData, _ = json.Marshal(s.records)
		}
	}
	delete(s.inflight, key)
	close(op.done)
	s.mu.Unlock()

	if len(persistData) > 0 && s.path != "" {
		_ = writeFileAtomic(s.path, persistData)
	}
}

// withIdempotency enforces X-Idempotency-Key semantics for mutating operations
// (Section 4.6 / R02):
//   - Rejects request bodies exceeding idempotencyMaxBody with 413 (no silent truncation).
//   - Deduplicates concurrent in-flight bursts via singleflight so 20 parallel
//     identical requests execute side effects exactly once.
//   - Replays cached responses (surviving restart when persisted) and returns
//     409 Conflict when the same key is reused with a different payload.
func (s *Server) withIdempotency(w http.ResponseWriter, r *http.Request, a *authCtx, next func(http.ResponseWriter, *http.Request, *authCtx)) {
	s.idemp.serve(w, r, a, s.now(), next)
}

func (s *idempotencyStore) serve(w http.ResponseWriter, r *http.Request, a *authCtx, now time.Time, next func(http.ResponseWriter, *http.Request, *authCtx)) {
	rawKey := strings.TrimSpace(r.Header.Get(idempotencyHeader))
	if rawKey == "" {
		rawKey = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	if rawKey == "" {
		next(w, r, a)
		return
	}
	bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, idempotencyMaxBody+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "could not read request body")
		return
	}
	if len(bodyBytes) > idempotencyMaxBody {
		writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body exceeds maximum allowed size")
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
	rec, replayed, conflict, op := s.acquire(scopeKey, bodyHash, now)
	if conflict {
		writeError(w, http.StatusConflict, "idempotency_conflict", "idempotency key already used with a different request payload")
		return
	}
	if replayed {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Idempotency-Replayed", "true")
		w.WriteHeader(rec.Status)
		_, _ = w.Write(rec.Body)
		return
	}

	rr := httptest.NewRecorder()
	next(rr, r, a)
	respBody := append([]byte(nil), rr.Body.Bytes()...)
	save := rr.Code >= 200 && rr.Code < 300
	s.complete(scopeKey, op, idempotencyRecord{
		BodyHash: bodyHash,
		Status:   rr.Code,
		Body:     respBody,
		Expires:  now.Add(idempotencyTTL),
	}, save, now)

	for k, vals := range rr.Header() {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(rr.Code)
	_, _ = w.Write(respBody)
}
