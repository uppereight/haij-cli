// Package idemfake wraps a test server's handler in the Idempotency-Key
// cache haij's API v1 puts in front of every write (Api::V1::Idempotency),
// so tests can run a sequence of commands against a server that replays
// the way the real one does (#47). Tests only: nothing outside a _test.go
// file imports it.
//
// What it copies from haij:
//   - only POST, PATCH and PUT with an Idempotency-Key header go through
//     the cache; DELETE and a request without a key always run;
//   - the fingerprint is method + "\n" + path + "\n" + raw body;
//   - a stored key with the same fingerprint answers the stored body with
//     status 200, whatever the first status was, without running the
//     handler; another fingerprint answers 409 idempotency_conflict;
//   - only a 2xx answer with a JSON body is stored.
//
// haij keeps a key 24 hours; a test's server lives shorter than that, so
// keys never expire here.
package idemfake

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
)

// Server is an http.Handler that caches writes by Idempotency-Key in
// front of Next.
type Server struct {
	Next http.Handler
	// ReplayHeader makes a replay carry `Idempotent-Replayed: true`, as
	// haij does since haij#2571. Off, a replay looks like an older
	// server's, which the CLI still recognises (client.ReplayHeader).
	ReplayHeader bool

	mu      sync.Mutex
	stored  map[string]entry
	replays int
}

type entry struct {
	fingerprint string
	body        []byte
}

// Wrap returns a Server in front of next.
func Wrap(next http.Handler) *Server {
	return &Server{Next: next, stored: map[string]entry{}}
}

// Replays is how many requests the cache answered without running Next.
func (s *Server) Replays() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.replays
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get("Idempotency-Key")
	switch r.Method {
	case http.MethodPost, http.MethodPatch, http.MethodPut:
	default:
		key = ""
	}
	if key == "" {
		s.Next.ServeHTTP(w, r)
		return
	}

	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	fingerprint := r.Method + "\n" + r.URL.Path + "\n" + string(body)

	s.mu.Lock()
	e, ok := s.stored[key]
	if ok {
		if e.fingerprint != fingerprint {
			s.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":{"code":"idempotency_conflict","message":"Idempotency key reuse with different request body."}}`))
			return
		}
		s.replays++
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if s.ReplayHeader {
			w.Header().Set("Idempotent-Replayed", "true")
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(e.body)
		return
	}
	s.mu.Unlock()

	rec := httptest.NewRecorder()
	s.Next.ServeHTTP(rec, r)
	res := rec.Result()
	out, _ := io.ReadAll(res.Body)
	if res.StatusCode/100 == 2 && json.Valid(out) {
		s.mu.Lock()
		if _, raced := s.stored[key]; !raced {
			s.stored[key] = entry{fingerprint: fingerprint, body: out}
		}
		s.mu.Unlock()
	}
	for k, v := range res.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(res.StatusCode)
	_, _ = w.Write(out)
}
