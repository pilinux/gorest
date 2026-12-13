package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSequenzyTemplatedSend(t *testing.T) {
	var gotAuth string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("failed to decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"emailSendId":"send_123"}`))
	}))
	defer srv.Close()

	prev := sequenzyEndpoint
	sequenzyEndpoint = srv.URL
	t.Cleanup(func() { sequenzyEndpoint = prev })

	trackOpens := false
	res, err := Sequenzy(SequenzyParams{
		APIToken: "seq_live_test",
		From:     "noreply@example.com",
		To:       "user@example.com",
		Slug:     "verify-email",
		Variables: map[string]any{
			"secret_code": "123456",
		},
		TrackOpens: &trackOpens,
		TrackLinks: "None",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.Success || res.EmailSendID != "send_123" {
		t.Fatalf("unexpected response: %+v", res)
	}
	if gotAuth != "Bearer seq_live_test" {
		t.Fatalf("expected Bearer auth header, got %q", gotAuth)
	}
	if gotBody["to"] != "user@example.com" || gotBody["slug"] != "verify-email" {
		t.Fatalf("unexpected payload: %+v", gotBody)
	}
	ts, ok := gotBody["trackingSettings"].(map[string]any)
	if !ok || ts["openTracking"] != false || ts["clickTracking"] != false {
		t.Fatalf("expected explicit tracking opt-outs, got %+v", gotBody["trackingSettings"])
	}
}

func TestSequenzyInlineSendAndErrors(t *testing.T) {
	t.Run("missing token", func(t *testing.T) {
		_, err := Sequenzy(SequenzyParams{To: "user@example.com"})
		if err == nil || !strings.Contains(err.Error(), "token") {
			t.Fatalf("expected missing token error, got %v", err)
		}
	})

	t.Run("api error does not leak key", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"success":false,"error":"Invalid API key"}`))
		}))
		defer srv.Close()

		prev := sequenzyEndpoint
		sequenzyEndpoint = srv.URL
		t.Cleanup(func() { sequenzyEndpoint = prev })

		_, err := Sequenzy(SequenzyParams{
			APIToken: "seq_live_secret_value",
			To:       "user@example.com",
			Subject:  "Verify",
			Body:     "<p>Code: 1234</p>",
		})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "Invalid API key") {
			t.Fatalf("unexpected error message: %v", err)
		}
		if strings.Contains(err.Error(), "seq_live_secret_value") {
			t.Fatalf("error leaked API token: %v", err)
		}
	})
}
