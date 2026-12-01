package api

import (
	"net/http"
	"strings"

	"github.com/akaporn-katip/fake-omise/internal/store"
)

// Scopes for an idempotency key. A key is remembered per endpoint, so the same
// string on /charges and /customers is two keys.
const (
	idemCharge   = "charge"
	idemCustomer = "customer"
)

// idempotencyKey reads the header a client uses to make a retry safe. Omise
// documents no such header — see the README's deviations — but merchant code
// written against other gateways sends it, so the fake honours it.
func idempotencyKey(r *http.Request) string {
	return strings.TrimSpace(r.Header.Get("Idempotency-Key"))
}

// chargeIdempotencyKey picks the key a charge is remembered by. Omise's own
// mechanism is the ref_id parameter ("Your idempotency reference ID … to
// prevent a retried request from creating a second charge"), so it wins over
// the header when both are present.
func chargeIdempotencyKey(refID string, r *http.Request) string {
	if refID = strings.TrimSpace(refID); refID != "" {
		return refID
	}
	return idempotencyKey(r)
}

// lockIdempotent serialises the requests that carry a key, so two retries
// racing each other cannot both miss the lookup and both create an object. The
// returned function must be deferred; it is a no-op when there is no key.
func (s *Server) lockIdempotent(key string) func() {
	if key == "" {
		return func() {}
	}
	s.idemMu.Lock()
	return s.idemMu.Unlock
}

// replayCharge answers a retry with the charge an earlier request with this key
// created, and reports whether it wrote a response. The charge's current state
// is what comes back — the fake stores the identifier, not a snapshot of the
// first response.
func (s *Server) replayCharge(w http.ResponseWriter, key string) bool {
	id, err := s.recall(idemCharge, key)
	if err != nil {
		// A lookup failure must not quietly turn a retry into a second charge.
		s.internal(w, err)
		return true
	}
	if id == "" {
		return false
	}
	c, err := s.Store.GetCharge(id)
	if errIs(err, store.ErrNotFound) {
		// The charge is gone from under the key. Let the request create one.
		return false
	}
	if err != nil {
		s.internal(w, err)
		return true
	}
	writeJSON(w, http.StatusOK, s.renderCharge(c))
	return true
}

// replayCustomer is replayCharge for POST /customers.
func (s *Server) replayCustomer(w http.ResponseWriter, key string) bool {
	id, err := s.recall(idemCustomer, key)
	if err != nil {
		s.internal(w, err)
		return true
	}
	if id == "" {
		return false
	}
	c, err := s.Store.GetCustomer(id)
	if errIs(err, store.ErrNotFound) {
		return false
	}
	if err != nil {
		s.internal(w, err)
		return true
	}
	// A soft-deleted customer is still the object this key created; replaying it
	// is truer than quietly creating a second one.
	writeJSON(w, http.StatusOK, s.renderCustomer(c, nil))
	return true
}

// recall returns the object a key produced, "" when the key is new.
func (s *Server) recall(scope, key string) (string, error) {
	if key == "" {
		return "", nil
	}
	id, err := s.Store.IdempotentObject(scope, key)
	if errIs(err, store.ErrNotFound) {
		return "", nil
	}
	return id, err
}

// remember ties a key to the object the request created. It is called only once
// the object exists, so a request that failed before creating anything leaves
// the key free for the retry.
func (s *Server) remember(scope, key, objectID string) {
	if key == "" {
		return
	}
	if err := s.Store.RecordIdempotentObject(scope, key, objectID); err != nil {
		s.Config.Logger.Printf("record idempotency key: %v", err)
	}
}
