// Package webbridge serves Pelton's browser client from a loopback-only
// endpoint and carries calls and events between it and the local Go process.
package webbridge

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookie = "pelton_web"
	maxCallBody   = 64 << 20
	eventBuffer   = 128
)

// Call describes one Wails-style binding call from the browser client.
type Call struct {
	CallID     string            `json:"call-id,omitempty"`
	MethodID   *uint32           `json:"methodID,omitempty"`
	MethodName string            `json:"methodName,omitempty"`
	Args       []json.RawMessage `json:"args"`
}

// Invoker dispatches a call to the application.
type Invoker interface {
	Invoke(context.Context, Call) (any, error)
}

// Event is one backend event delivered to a browser client.
type Event struct {
	Name string `json:"name"`
	Data any    `json:"data"`
}

// EventSource supplies backend events to connected browser clients.
type EventSource interface {
	Subscribe() (<-chan Event, func())
}

// Handler serves the browser client and its local API.
type Handler struct {
	assets          fs.FS
	invoker         Invoker
	events          EventSource
	host            string
	origins         map[string]string
	forwardedOrigin string
	token           string
	log             *slog.Logger
	files           http.Handler
}

// New creates a handler for assets and application calls. host must be the
// exact loopback host and port the browser will use.
func New(assets fs.FS, host string, invoker Invoker, events EventSource, log *slog.Logger) (*Handler, error) {
	return NewWithForwardedOrigin(assets, host, "", invoker, events, log)
}

// NewWithForwardedOrigin also permits one exact HTTPS origin from a trusted
// loopback port forwarder.
func NewWithForwardedOrigin(assets fs.FS, host, forwardedOrigin string, invoker Invoker, events EventSource, log *slog.Logger) (*Handler, error) {
	if assets == nil || invoker == nil || events == nil {
		return nil, errors.New("webbridge: assets, invoker, and events are required")
	}
	hostName, _, err := net.SplitHostPort(host)
	if err != nil || hostName != "127.0.0.1" {
		return nil, errors.New("webbridge: host must be an IPv4 loopback address with a port")
	}
	origins := map[string]string{host: "http://" + host}
	if forwardedOrigin != "" {
		parsed, err := url.Parse(forwardedOrigin)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" ||
			parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" ||
			parsed.Fragment != "" || parsed.Opaque != "" || parsed.String() != forwardedOrigin {
			return nil, errors.New("webbridge: forwarded origin must be an exact HTTPS origin")
		}
		if parsed.Host == host {
			return nil, errors.New("webbridge: forwarded origin must use a different host")
		}
		origins[parsed.Host] = forwardedOrigin
	}
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return nil, fmt.Errorf("webbridge: create session token: %w", err)
	}
	if log == nil {
		log = slog.Default()
	}
	return &Handler{
		assets:          assets,
		invoker:         invoker,
		events:          events,
		host:            host,
		origins:         origins,
		forwardedOrigin: forwardedOrigin,
		token:           base64.RawURLEncoding.EncodeToString(tokenBytes),
		log:             log,
		files:           http.FileServer(http.FS(assets)),
	}, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	if _, ok := h.originForRequest(r); !ok {
		h.log.Warn("reject browser request with unexpected host",
			"host", r.Host,
			"remote", r.RemoteAddr,
			"forwarded_host", r.Header.Get("X-Forwarded-Host"),
			"forwarded_proto", r.Header.Get("X-Forwarded-Proto"),
		)
		http.Error(w, "unexpected host", http.StatusMisdirectedRequest)
		return
	}

	switch r.URL.Path {
	case "/__pelton/call":
		h.serveCall(w, r)
	case "/__pelton/events":
		h.serveEvents(w, r)
	case "/__pelton/ping":
		h.servePing(w, r)
	default:
		h.serveAsset(w, r)
	}
}

func (h *Handler) servePing(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	expectedOrigin, _ := h.originForRequest(r)
	if origin := r.Header.Get("Origin"); origin != "" && !h.originAllowed(r, origin, expectedOrigin) {
		h.logOriginRefusal(r, expectedOrigin)
		http.Error(w, "origin refused", http.StatusForbidden)
		return
	}
	if r.Header.Get("X-Pelton-Request") != "1" {
		http.Error(w, "request marker missing", http.StatusForbidden)
		return
	}
	if !h.authorized(r) {
		http.Error(w, "session refused", http.StatusUnauthorized)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) serveCall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	expectedOrigin, _ := h.originForRequest(r)
	if !h.originAllowed(r, r.Header.Get("Origin"), expectedOrigin) {
		h.logOriginRefusal(r, expectedOrigin)
		http.Error(w, "origin refused", http.StatusForbidden)
		return
	}
	if r.Header.Get("X-Pelton-Request") != "1" {
		http.Error(w, "request marker missing", http.StatusForbidden)
		return
	}
	if !h.authorized(r) {
		http.Error(w, "session refused", http.StatusUnauthorized)
		return
	}
	mediaType, _, mediaErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaErr != nil || mediaType != "application/json" {
		http.Error(w, "content type must be application/json", http.StatusUnsupportedMediaType)
		return
	}

	body := http.MaxBytesReader(w, r.Body, maxCallBody)
	defer body.Close()
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	var call Call
	if err := decoder.Decode(&call); err != nil {
		writeError(w, http.StatusBadRequest, "TypeError", "invalid call", err.Error())
		return
	}
	if call.MethodID == nil && call.MethodName == "" {
		writeError(w, http.StatusBadRequest, "TypeError", "binding method is missing", "")
		return
	}
	if call.MethodID != nil && call.MethodName != "" {
		writeError(w, http.StatusBadRequest, "TypeError", "binding method is ambiguous", "")
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		writeError(w, http.StatusBadRequest, "TypeError", "multiple JSON values are not allowed", "")
		return
	}

	result, err := h.invoker.Invoke(r.Context(), call)
	if err != nil {
		var invocationError interface{ Kind() string }
		if errors.As(err, &invocationError) {
			status := http.StatusBadRequest
			if invocationError.Kind() == "RuntimeError" {
				status = http.StatusInternalServerError
			}
			writeError(w, status, invocationError.Kind(), err.Error(), "")
			return
		}
		writeError(w, http.StatusInternalServerError, "RuntimeError", err.Error(), "")
		return
	}
	data, err := json.Marshal(result)
	if err != nil {
		h.log.Error("encode browser binding result", "err", err)
		writeError(w, http.StatusInternalServerError, "RuntimeError", "binding result could not be encoded", "")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(append(data, '\n')); err != nil {
		h.log.Debug("write browser binding result", "err", err)
	}
}

func (h *Handler) serveEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	expectedOrigin, _ := h.originForRequest(r)
	if origin := r.Header.Get("Origin"); origin != "" && !h.originAllowed(r, origin, expectedOrigin) {
		h.logOriginRefusal(r, expectedOrigin)
		http.Error(w, "origin refused", http.StatusForbidden)
		return
	}
	if !h.authorized(r) {
		http.Error(w, "session refused", http.StatusUnauthorized)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming is unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	events, unsubscribe := h.events.Subscribe()
	defer unsubscribe()
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	flusher.Flush()

	for {
		select {
		case <-r.Context().Done():
			return
		case event, open := <-events:
			if !open {
				return
			}
			data, err := json.Marshal(event)
			if err != nil {
				h.log.Error("encode browser event", "name", event.Name, "err", err)
				continue
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
				return
			}
			flusher.Flush()
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (h *Handler) serveAsset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if clean == "." || clean == "" || clean == "index.html" {
		h.serveIndex(w, r)
		return
	}
	if _, err := fs.Stat(h.assets, clean); err != nil {
		if strings.HasPrefix(clean, "assets/") || strings.Contains(path.Base(clean), ".") {
			http.NotFound(w, r)
			return
		}
		h.serveIndex(w, r)
		return
	}
	r.URL.Path = "/" + clean
	if strings.EqualFold(path.Ext(clean), ".wasm") {
		w.Header().Set("Content-Type", "application/wasm")
	}
	h.files.ServeHTTP(w, r)
}

func (h *Handler) serveIndex(w http.ResponseWriter, r *http.Request) {
	index, err := fs.ReadFile(h.assets, "index.html")
	if err != nil {
		h.log.Error("read browser entrypoint", "err", err)
		http.Error(w, "browser entrypoint unavailable", http.StatusInternalServerError)
		return
	}
	marker := []byte(`<meta name="pelton-runtime" content="web">`)
	head := []byte("</head>")
	if !strings.Contains(string(index), string(head)) {
		http.Error(w, "browser entrypoint has no head element", http.StatusInternalServerError)
		return
	}
	index = []byte(strings.Replace(string(index), string(head), string(marker)+string(head), 1))
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    h.token,
		Path:     "/",
		HttpOnly: true,
		Secure:   strings.HasPrefix(h.requestOrigin(r), "https://"),
		SameSite: http.SameSiteStrictMode,
	})
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Length", fmt.Sprint(len(index)))
		w.WriteHeader(http.StatusOK)
		return
	}
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(index); err != nil {
		h.log.Debug("write browser entrypoint", "err", err)
	}
}

func (h *Handler) logOriginRefusal(r *http.Request, expected string) {
	h.log.Warn("reject browser request with unexpected origin",
		"host", r.Host,
		"origin", r.Header.Get("Origin"),
		"expected", expected,
		"remote", r.RemoteAddr,
		"forwarded_host", r.Header.Get("X-Forwarded-Host"),
		"forwarded_proto", r.Header.Get("X-Forwarded-Proto"),
	)
}

func (h *Handler) originForRequest(r *http.Request) (string, bool) {
	if h.isForwardedRequest(r) {
		return h.forwardedOrigin, true
	}
	origin, ok := h.origins[r.Host]
	return origin, ok
}

func (h *Handler) isForwardedRequest(r *http.Request) bool {
	return h.forwardedOrigin != "" && matchesLoopbackHost(r.Host, h.host) &&
		r.Header.Get("X-Forwarded-Host") == strings.TrimPrefix(h.forwardedOrigin, "https://") &&
		r.Header.Get("X-Forwarded-Proto") == "https" && isLoopbackRemote(r.RemoteAddr)
}

func (h *Handler) originAllowed(r *http.Request, actual, expected string) bool {
	if actual == expected {
		return true
	}
	// Codespaces rewrites Origin to the loopback upstream; allow that alias
	// only when its exact forwarded host and loopback peer are verified.
	return h.isForwardedRequest(r) && actual == "https://"+r.Host
}

func matchesLoopbackHost(requestHost, listenerHost string) bool {
	requestName, requestPort, requestErr := net.SplitHostPort(requestHost)
	listenerName, listenerPort, listenerErr := net.SplitHostPort(listenerHost)
	return requestErr == nil && listenerErr == nil &&
		requestPort == listenerPort && (requestName == listenerName || requestName == "localhost")
}

func (h *Handler) requestOrigin(r *http.Request) string {
	origin, _ := h.originForRequest(r)
	return origin
}

func isLoopbackRemote(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (h *Handler) authorized(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || len(cookie.Value) != len(h.token) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(h.token)) == 1
}

type errorResponse struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
	Cause   string `json:"cause,omitempty"`
}

func writeError(w http.ResponseWriter, status int, kind, message, cause string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errorResponse{Kind: kind, Message: message, Cause: cause})
}

// Hub broadcasts app events to active browser clients.
type Hub struct {
	mu     sync.Mutex
	nextID uint64
	subs   map[uint64]chan Event
	log    *slog.Logger
}

// NewHub creates an event hub.
func NewHub(log *slog.Logger) *Hub {
	if log == nil {
		log = slog.Default()
	}
	return &Hub{subs: make(map[uint64]chan Event), log: log}
}

// Publish sends an event to every connected browser. A slow client is
// disconnected rather than blocking mail and sync workers.
func (h *Hub) Publish(name string, data any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, sub := range h.subs {
		select {
		case sub <- Event{Name: name, Data: data}:
		default:
			close(sub)
			delete(h.subs, id)
			h.log.Warn("browser event client disconnected after falling behind", "event", name)
		}
	}
}

// Subscribe registers a browser event stream and returns its unsubscribe
// function.
func (h *Hub) Subscribe() (<-chan Event, func()) {
	h.mu.Lock()
	h.nextID++
	id := h.nextID
	sub := make(chan Event, eventBuffer)
	h.subs[id] = sub
	h.mu.Unlock()
	var once sync.Once
	return sub, func() {
		once.Do(func() {
			h.mu.Lock()
			if current, ok := h.subs[id]; ok {
				delete(h.subs, id)
				close(current)
			}
			h.mu.Unlock()
		})
	}
}
