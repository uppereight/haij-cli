package webhookscmd

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/uppereight/haij-cli/internal/idemfake"
)

// TestWebhookRetryAfterAnotherFailureQueuesAgain pins #47: retry a failed
// delivery, it fails again, retry it again. Behind haij's
// Idempotency-Key cache a key made from the delivery id replayed the
// first retry and queued nothing.
func TestWebhookRetryAfterAnotherFailureQueuesAgain(t *testing.T) {
	var mu sync.Mutex
	status, retries := "failed", 0
	backend := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method != "POST" || r.URL.Path != "/api/v1/webhooks/wh1/deliveries/d1/retries" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if status != "failed" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = fmt.Fprintf(w, `{"error":{"code":"invalid_state","message":"Only failed deliveries can be retried (current status: %s)."}}`, status)
			return
		}
		retries++
		status = "pending"
		_, _ = w.Write([]byte(`{"data":{"id":"d1","status":"pending"}}`))
	})
	srv := httptest.NewServer(idemfake.Wrap(backend))
	t.Cleanup(srv.Close)
	configHome(t)
	writeProfile(t, srv.URL, "tok")
	retry := func() int {
		var stdout, stderr bytes.Buffer
		return RunWith([]string{"retry", "d1", "--webhook-id", "wh1", "--json"}, "", false, &stdout, &stderr, stubFactory(srv))
	}

	if exit := retry(); exit != 0 {
		t.Fatalf("first retry exit=%d", exit)
	}
	mu.Lock()
	status = "failed" // the retried delivery failed again
	mu.Unlock()
	if exit := retry(); exit != 0 {
		t.Fatalf("second retry exit=%d", exit)
	}
	if retries != 2 {
		t.Errorf("the server queued %d retries, want 2", retries)
	}
	// A third call while the delivery is pending is haij's 422, not a
	// silent success.
	if exit := retry(); exit == 0 {
		t.Errorf("a retry of a pending delivery succeeded")
	}
}
