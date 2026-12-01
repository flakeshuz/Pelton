package webbridge

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

type testInvoker struct {
	called bool
	call   Call
	err    error
}

func (i *testInvoker) Invoke(_ context.Context, call Call) (any, error) {
	i.called = true
	i.call = call
	return map[string]any{"ok": true}, i.err
}

type testInvocationError struct {
	kind string
}

func (e testInvocationError) Error() string { return "test invocation failed" }
func (e testInvocationError) Kind() string  { return e.kind }

func testHandler(t *testing.T, events EventSource) (*Handler, *testInvoker) {
	t.Helper()
	invoker := &testInvoker{}
	if events == nil {
		events = NewHub(slog.New(slog.NewTextHandler(new(strings.Builder), nil)))
	}
	handler, err := New(fstest.MapFS{
		"index.html":    &fstest.MapFile{Data: []byte("<html><head></head><body></body></html>")},
		"assets/app.js": &fstest.MapFile{Data: []byte("app")},
	}, "127.0.0.1:8123", invoker, events, slog.New(slog.NewTextHandler(new(strings.Builder), nil)))
	if err != nil {
		t.Fatal(err)
	}
	return handler, invoker
}

func TestNewRequiresLoopbackHost(t *testing.T) {
	assets := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<html><head></head></html>")}}
	events := NewHub(nil)
	for _, host := range []string{"localhost:8123", "0.0.0.0:8123", "127.0.0.1", ""} {
		t.Run(host, func(t *testing.T) {
			_, err := New(assets, host, &testInvoker{}, events, nil)
			if err == nil {
				t.Fatalf("New(%q) succeeded", host)
			}
		})
	}
}

func TestIndexMarksBrowserRuntimeAndSetsSessionCookie(t *testing.T) {
	handler, _ := testHandler(t, nil)
	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8123/", nil)
	request.Host = handler.host
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if !strings.Contains(response.Body.String(), `<meta name="pelton-runtime" content="web">`) {
		t.Fatalf("browser marker missing from %q", response.Body.String())
	}
	cookie := response.Result().Cookies()
	if len(cookie) != 1 || cookie[0].Name != sessionCookie || !cookie[0].HttpOnly || cookie[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie = %#v", cookie)
	}
}

func TestForwardedOriginServesAssetsAndAcceptsBindingsOnlyOnExactHost(t *testing.T) {
	const forwardedOrigin = "https://pelton-8123.app.github.dev"
	invoker := &testInvoker{}
	handler, err := NewWithForwardedOrigin(fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<html><head></head><body></body></html>")},
	}, "127.0.0.1:8123", forwardedOrigin, invoker, NewHub(nil), nil)
	if err != nil {
		t.Fatal(err)
	}

	indexRequest := httptest.NewRequest(http.MethodGet, forwardedOrigin+"/", nil)
	indexRequest.Host = "pelton-8123.app.github.dev"
	indexResponse := httptest.NewRecorder()
	handler.ServeHTTP(indexResponse, indexRequest)
	if indexResponse.Code != http.StatusOK {
		t.Fatalf("forwarded index status = %d, want %d", indexResponse.Code, http.StatusOK)
	}
	cookies := indexResponse.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].Secure {
		t.Fatalf("forwarded session cookie = %#v, want one secure cookie", cookies)
	}

	callRequest := httptest.NewRequest(http.MethodPost, forwardedOrigin+"/__pelton/call", strings.NewReader(`{"methodID":19,"args":[]}`))
	callRequest.Host = "pelton-8123.app.github.dev"
	callRequest.Header.Set("Origin", forwardedOrigin)
	callRequest.Header.Set("X-Pelton-Request", "1")
	callRequest.Header.Set("Content-Type", "application/json")
	callRequest.AddCookie(cookies[0])
	callResponse := httptest.NewRecorder()
	handler.ServeHTTP(callResponse, callRequest)
	if callResponse.Code != http.StatusOK || !invoker.called {
		t.Fatalf("forwarded call status = %d, called = %t", callResponse.Code, invoker.called)
	}

	untrustedRequest := httptest.NewRequest(http.MethodGet, "https://attacker.invalid/", nil)
	untrustedRequest.Host = "attacker.invalid"
	untrustedResponse := httptest.NewRecorder()
	handler.ServeHTTP(untrustedResponse, untrustedRequest)
	if untrustedResponse.Code != http.StatusMisdirectedRequest {
		t.Fatalf("untrusted host status = %d, want %d", untrustedResponse.Code, http.StatusMisdirectedRequest)
	}
}

func TestForwardedProxyHeadersRequireLoopbackPeerAndExactOrigin(t *testing.T) {
	const forwardedOrigin = "https://pelton-8123.app.github.dev"
	handler, err := NewWithForwardedOrigin(fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<html><head></head></html>")},
	}, "127.0.0.1:8123", forwardedOrigin, &testInvoker{}, NewHub(nil), nil)
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8123/", nil)
	request.Host = "localhost:8123"
	request.RemoteAddr = "127.0.0.1:9000"
	request.Header.Set("X-Forwarded-Host", "pelton-8123.app.github.dev")
	request.Header.Set("X-Forwarded-Proto", "https")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("proxied index status = %d, want %d", response.Code, http.StatusOK)
	}
	cookies := response.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].Secure {
		t.Fatalf("proxied session cookie = %#v, want one secure cookie", cookies)
	}

	request = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8123/__pelton/ping", nil)
	request.Host = "localhost:8123"
	request.RemoteAddr = "127.0.0.1:9000"
	request.Header.Set("X-Forwarded-Host", "pelton-8123.app.github.dev")
	request.Header.Set("X-Forwarded-Proto", "https")
	request.Header.Set("Origin", "https://localhost:8123")
	request.Header.Set("X-Pelton-Request", "1")
	request.AddCookie(cookies[0])
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("rewritten local origin ping status = %d, want %d", response.Code, http.StatusNoContent)
	}

	request = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8123/__pelton/ping", nil)
	request.Host = "localhost:8123"
	request.RemoteAddr = "127.0.0.1:9000"
	request.Header.Set("X-Forwarded-Host", "pelton-8123.app.github.dev")
	request.Header.Set("X-Forwarded-Proto", "https")
	request.Header.Set("Origin", "https://attacker.invalid")
	request.Header.Set("X-Pelton-Request", "1")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("untrusted origin ping status = %d, want %d", response.Code, http.StatusForbidden)
	}

	request = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8123/__pelton/ping", nil)
	request.Host = handler.host
	request.RemoteAddr = "192.0.2.10:9000"
	request.Header.Set("X-Forwarded-Host", "pelton-8123.app.github.dev")
	request.Header.Set("X-Forwarded-Proto", "https")
	request.Header.Set("Origin", forwardedOrigin)
	request.Header.Set("X-Pelton-Request", "1")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("non-loopback forwarded origin status = %d, want %d", response.Code, http.StatusForbidden)
	}

	request = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8123/", nil)
	request.Host = "localhost:8123"
	request.RemoteAddr = "127.0.0.1:9000"
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusMisdirectedRequest {
		t.Fatalf("unforwarded localhost host status = %d, want %d", response.Code, http.StatusMisdirectedRequest)
	}
}

func TestCallRequiresHostOriginMarkerAndSession(t *testing.T) {
	handler, _ := testHandler(t, nil)
	tests := []struct {
		name       string
		host       string
		origin     string
		marker     string
		cookie     string
		wantStatus int
	}{
		{name: "wrong host", host: "127.0.0.1:8124", origin: handler.origins[handler.host], marker: "1", cookie: handler.token, wantStatus: http.StatusMisdirectedRequest},
		{name: "wrong origin", host: handler.host, origin: "http://attacker.invalid", marker: "1", cookie: handler.token, wantStatus: http.StatusForbidden},
		{name: "missing marker", host: handler.host, origin: handler.origins[handler.host], cookie: handler.token, wantStatus: http.StatusForbidden},
		{name: "missing session", host: handler.host, origin: handler.origins[handler.host], marker: "1", wantStatus: http.StatusUnauthorized},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8123/__pelton/call", strings.NewReader(`{"methodID":1,"args":[]}`))
			request.Host = test.host
			request.Header.Set("Origin", test.origin)
			request.Header.Set("X-Pelton-Request", test.marker)
			request.Header.Set("Content-Type", "application/json")
			if test.cookie != "" {
				request.AddCookie(&http.Cookie{Name: sessionCookie, Value: test.cookie})
			}
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d (%s)", response.Code, test.wantStatus, response.Body.String())
			}
		})
	}
}

func TestCallInvokesBindingAndReturnsResult(t *testing.T) {
	handler, invoker := testHandler(t, nil)
	methodID := uint32(19)
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8123/__pelton/call", strings.NewReader(`{"call-id":"request-1","methodID":19,"args":[{"id":7}]}`))
	request.Host = handler.host
	request.Header.Set("Origin", handler.origins[handler.host])
	request.Header.Set("X-Pelton-Request", "1")
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: handler.token})
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (%s)", response.Code, http.StatusOK, response.Body.String())
	}
	if !invoker.called || invoker.call.CallID != "request-1" || invoker.call.MethodID == nil || *invoker.call.MethodID != methodID {
		t.Fatalf("invocation = %#v", invoker.call)
	}
	if len(invoker.call.Args) != 1 || string(invoker.call.Args[0]) != `{"id":7}` {
		t.Fatalf("arguments = %q", invoker.call.Args)
	}
	var result map[string]bool
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result["ok"] {
		t.Fatalf("result = %#v", result)
	}
}

func TestPingRequiresRequestMarkerAndSession(t *testing.T) {
	handler, _ := testHandler(t, nil)
	tests := []struct {
		name       string
		origin     string
		marker     string
		cookie     string
		wantStatus int
	}{
		{name: "valid", origin: handler.origins[handler.host], marker: "1", cookie: handler.token, wantStatus: http.StatusNoContent},
		{name: "wrong origin", origin: "http://attacker.invalid", marker: "1", cookie: handler.token, wantStatus: http.StatusForbidden},
		{name: "missing marker", origin: handler.origins[handler.host], cookie: handler.token, wantStatus: http.StatusForbidden},
		{name: "missing session", origin: handler.origins[handler.host], marker: "1", wantStatus: http.StatusUnauthorized},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8123/__pelton/ping", nil)
			request.Host = handler.host
			request.Header.Set("Origin", test.origin)
			request.Header.Set("X-Pelton-Request", test.marker)
			if test.cookie != "" {
				request.AddCookie(&http.Cookie{Name: sessionCookie, Value: test.cookie})
			}
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d", response.Code, test.wantStatus)
			}
		})
	}
}

func TestCallReturnsRuntimeBindingErrorsAsServerErrors(t *testing.T) {
	handler, invoker := testHandler(t, nil)
	invoker.err = testInvocationError{kind: "RuntimeError"}
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8123/__pelton/call", strings.NewReader(`{"methodID":19,"args":[]}`))
	request.Host = handler.host
	request.Header.Set("Origin", handler.origins[handler.host])
	request.Header.Set("X-Pelton-Request", "1")
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: handler.token})
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusInternalServerError)
	}
	var result errorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Kind != "RuntimeError" || result.Message != "test invocation failed" {
		t.Fatalf("error response = %+v", result)
	}
}

func TestCallRejectsMalformedAndTrailingJSON(t *testing.T) {
	for _, body := range []string{`{"methodID":19,"args":[`, `{"methodID":19,"args":[]} {}`} {
		t.Run(body, func(t *testing.T) {
			handler, invoker := testHandler(t, nil)
			request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8123/__pelton/call", strings.NewReader(body))
			request.Host = handler.host
			request.Header.Set("Origin", handler.origins[handler.host])
			request.Header.Set("X-Pelton-Request", "1")
			request.Header.Set("Content-Type", "application/json")
			request.AddCookie(&http.Cookie{Name: sessionCookie, Value: handler.token})
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
			}
			if invoker.called {
				t.Fatal("invalid request reached the invoker")
			}
		})
	}
}

func TestHubPublishesAndUnsubscribes(t *testing.T) {
	hub := NewHub(nil)
	events, unsubscribe := hub.Subscribe()
	hub.Publish("mail:new", map[string]int{"count": 2})
	event, ok := <-events
	if !ok {
		t.Fatal("event channel closed")
	}
	if event.Name != "mail:new" || event.Data.(map[string]int)["count"] != 2 {
		t.Fatalf("event = %#v", event)
	}
	unsubscribe()
	if _, ok := <-events; ok {
		t.Fatal("event channel remained open after unsubscribe")
	}
}

var _ fs.FS = fstest.MapFS{}
