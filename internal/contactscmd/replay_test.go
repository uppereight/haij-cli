package contactscmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/uppereight/haij-cli/internal/idemfake"
)

// TestConsentGrantAfterWithdrawalIsRefused pins #47: grant, withdraw,
// then the same grant again. haij refuses a grant after a withdrawal
// (409 consent_withdrawn), but behind its Idempotency-Key cache a derived
// key replayed the first grant's answer and the CLI said "granted".
func TestConsentGrantAfterWithdrawalIsRefused(t *testing.T) {
	var mu sync.Mutex
	state := "unknown"
	consentPath := "/api/v1/contacts/" + ctID + "/consents"
	backend := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST" && r.URL.Path == consentPath:
			if state == "withdrawn" {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"error":{"code":"consent_withdrawn","message":"This contact has withdrawn email_marketing consent; the API cannot grant it again."}}`))
				return
			}
			state = "granted"
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"data":{"contact_id":"` + ctID + `","purpose":"email_marketing","state":"granted","basis":"b","occurred_at":"2026-09-30T10:00:00Z","recorded_at":"2026-09-30T10:00:01Z","source":"api"}}`))
		case r.Method == "DELETE" && r.URL.Path == consentPath+"/email_marketing":
			state = "withdrawn"
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
	srv := httptest.NewServer(idemfake.Wrap(backend))
	t.Cleanup(srv.Close)
	configHome(t)

	grant := []string{"consent", "grant", ctID, "--basis", "b", "--statement", "s",
		"--obtained-at", "2026-09-30T10:00:00Z", "--acknowledge", "--json"}
	if exit, out, errOut := run(t, srv, grant...); exit != 0 {
		t.Fatalf("first grant: exit=%d %s %s", exit, out, errOut)
	}
	if exit, _, errOut := run(t, srv, "consent", "withdraw", ctID, "--json"); exit != 0 {
		t.Fatalf("withdraw: exit=%d %s", exit, errOut)
	}
	exit, out, _ := run(t, srv, grant...)
	var env struct {
		OK    bool `json:"ok"`
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal([]byte(out), &env)
	if exit == 0 || env.OK || env.Error.Code != "consent_withdrawn" {
		t.Errorf("grant after withdrawal: exit=%d, want haij's consent_withdrawn refusal\n%s", exit, out)
	}
	if strings.Contains(out, `"state":"granted"`) {
		t.Errorf("reported granted after a withdrawal:\n%s", out)
	}
}
