package server_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dianabarsan/vibe-training/internal/server"
)

// fakeFeature is a feature with one route, GET /api/fake, that counts its
// calls and answers 200.
type fakeFeature struct {
	calls int
}

func (fake *fakeFeature) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/fake": func(writer http.ResponseWriter, _ *http.Request) {
			fake.calls++
			writer.WriteHeader(http.StatusOK)
		},
	}
}

// streamingFeature is a feature with no routes and live streams to end.
type streamingFeature struct {
	ended int
}

func (fake *streamingFeature) Routes() map[string]http.HandlerFunc { return nil }

func (fake *streamingFeature) EndStreams() { fake.ended++ }

func fakeServer(t *testing.T, features ...server.Feature) http.Handler {
	t.Helper()
	return server.New(testConfig(t), testFiles(), features)
}

func TestFeatureRouteNeedsLogin(t *testing.T) {
	fake := &fakeFeature{}
	handler := fakeServer(t, fake)

	rec := do(handler, httptest.NewRequest(http.MethodGet, "/api/fake", http.NoBody))

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
	if fake.calls != 0 {
		t.Errorf("handler ran %d times without login, want 0", fake.calls)
	}
}

func TestFeatureRouteWithLogin(t *testing.T) {
	fake := &fakeFeature{}
	handler := fakeServer(t, fake)
	cookie := loggedInCookie(t, handler)

	rec := do(handler, dataRequest(http.MethodGet, "/api/fake", cookie))

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if fake.calls != 1 {
		t.Errorf("handler ran %d times, want 1", fake.calls)
	}
}

func TestUnknownAPIPathIs404(t *testing.T) {
	handler := fakeServer(t, &fakeFeature{})
	cookie := loggedInCookie(t, handler)

	rec := do(handler, dataRequest(http.MethodGet, "/api/nothing", cookie))

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestOpenRoutesNeedNoLogin(t *testing.T) {
	handler := fakeServer(t)

	if rec := do(handler, httptest.NewRequest(http.MethodGet, "/healthz", http.NoBody)); rec.Code != http.StatusOK {
		t.Errorf("/healthz status = %d, want 200", rec.Code)
	}
	if rec := do(handler, loginRequest(passwordBody(testPassword), clientA)); rec.Code != http.StatusNoContent {
		t.Errorf("login status = %d, want 204", rec.Code)
	}
	if rec := do(handler, httptest.NewRequest(http.MethodPost, "/api/logout", http.NoBody)); rec.Code != http.StatusNoContent {
		t.Errorf("logout status = %d, want 204", rec.Code)
	}
	if rec := do(handler, httptest.NewRequest(http.MethodGet, "/api/me", http.NoBody)); rec.Code != http.StatusUnauthorized {
		t.Errorf("/api/me without login status = %d, want 401", rec.Code)
	}
}

func TestEndStreamsCallsEveryStreamEnder(t *testing.T) {
	plain := &fakeFeature{}
	streaming := &streamingFeature{}

	server.EndStreams([]server.Feature{plain, streaming})

	if streaming.ended != 1 {
		t.Errorf("EndStreams called %d times, want 1", streaming.ended)
	}
}

func TestDuplicateRoutePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("two features with the same route did not panic")
		}
	}()
	fakeServer(t, &fakeFeature{}, &fakeFeature{})
}

func TestCrossOriginPostRejected(t *testing.T) {
	tests := []struct {
		name       string
		site       string
		wantStatus int
	}{
		{"cross-site login is blocked", "cross-site", http.StatusForbidden},
		{"same-origin login is handled", "same-origin", http.StatusNoContent},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := fakeServer(t)
			req := loginRequest(passwordBody(testPassword), clientA)
			req.Header.Set("Sec-Fetch-Site", test.site)

			rec := do(handler, req)

			if rec.Code != test.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, test.wantStatus)
			}
		})
	}
}
