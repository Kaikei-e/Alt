package webpush

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// A redirected POST would hand the message to another address, and a 303 answered with 200 would pass for a delivery.
func TestClient_Send_NeverFollowsRedirects(t *testing.T) {
	for _, status := range []int{http.StatusSeeOther, http.StatusTemporaryRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var followed atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/elsewhere" {
					followed.Add(1)
					return
				}
				w.Header().Set("Location", "/elsewhere")
				w.WriteHeader(status)
			}))
			defer server.Close()

			httpClient := testHTTPClientForServer(t, server.URL)
			httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return nil }
			sub := rfcSubscription()
			sub.Endpoint = "https://fcm.googleapis.com/push/token"

			result, err := newTestClient(t, httpClient).Send(t.Context(), sub, Message{Payload: []byte(`{}`), TTL: time.Minute})
			if err == nil {
				t.Errorf("Send reported a delivery for a %d answer", status)
			}
			if result.StatusCode != status {
				t.Errorf("status = %d, want %d", result.StatusCode, status)
			}
			if n := followed.Load(); n != 0 {
				t.Errorf("the message was sent on to the redirect target %d time(s)", n)
			}
		})
	}
}
