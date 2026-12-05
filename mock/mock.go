// Package mock provides a Go-only, embed-based fake TVBox HTTP server.
//
// Routes are derived from filenames under data/:
//
//	data/media/playing.json          -> /media state snapshot
//	data/root.json                   -> GET /
//	data/version.json                -> GET /version
//	data/action/control/pause.json   -> POST /action do=control&type=pause
//	data/action/search.json          -> POST /action do=search
//	data/action/refresh/home.json    -> POST /action do=refresh&type=home
//
// Add a new direct endpoint by adding data/<path>.json; add a new action
// variant by adding data/action/<do>[/<type>].json.
package mock

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed data
var dataFS embed.FS

type Options struct {
	Verbose      bool
	InitialMedia string
	// TickStepMs is added to /media position on each Tick. Default 500ms.
	TickStepMs int64
}

type route struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	Body    json.RawMessage   `json:"body"`
	Text    *string           `json:"text"`
	// Next switches the active /media state after the action is accepted.
	Next string `json:"next"`
	// Set mutates the active /media snapshot (for example state/speed).
	Set map[string]any `json:"set"`
}

// Request is a recorded /action request, useful in tests.
type Request struct {
	Method string
	Path   string
	Query  url.Values
	Form   url.Values
}

type Server struct {
	routes       map[string]route
	media        map[string]json.RawMessage
	currentMedia string
	tickStep     int64
	verbose      bool

	mu       sync.RWMutex
	requests []Request
}

func New(opts Options) (*Server, error) {
	server := &Server{
		routes:   make(map[string]route),
		media:    make(map[string]json.RawMessage),
		tickStep: opts.TickStepMs,
		verbose:  opts.Verbose,
	}
	if server.tickStep <= 0 {
		server.tickStep = 500
	}

	err := fs.WalkDir(dataFS, "data", func(filePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			return nil
		}
		data, err := dataFS.ReadFile(filePath)
		if err != nil {
			return err
		}

		key := strings.TrimSuffix(strings.TrimPrefix(filePath, "data/"), ".json")
		if strings.HasPrefix(key, "media/") {
			var raw json.RawMessage
			if err := json.Unmarshal(data, &raw); err != nil {
				return fmt.Errorf("%s: %w", filePath, err)
			}
			server.media[key] = raw
			return nil
		}

		var item route
		if err := json.Unmarshal(data, &item); err != nil {
			return fmt.Errorf("%s: %w", filePath, err)
		}
		if item.Status == 0 {
			item.Status = http.StatusOK
		}
		if item.Headers == nil {
			item.Headers = make(map[string]string)
		}
		server.routes[key] = item
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(server.media) == 0 {
		return nil, errors.New("mock: no media states under data/media")
	}

	initial := opts.InitialMedia
	if initial == "" {
		initial = "media/playing"
	}
	if _, exists := server.media[initial]; !exists {
		keys := make([]string, 0, len(server.media))
		for key := range server.media {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		initial = keys[0]
	}
	server.currentMedia = initial
	return server, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.verbose {
		log.Printf("mock: %s %s", r.Method, r.URL.RequestURI())
	}

	switch r.URL.Path {
	case "/":
		s.serveRoute(w, s.routes["root"])
	case "/media":
		s.serveMedia(w)
	case "/action":
		s.serveAction(w, r)
	default:
		key := strings.Trim(path.Clean("/"+r.URL.Path), "/")
		if item, ok := s.routes[key]; ok {
			s.serveRoute(w, item)
			return
		}
		writeJSON(w, http.StatusNotFound, map[string]string{
			"error": "not found",
			"path":  r.URL.Path,
		})
	}
}

func (s *Server) serveMedia(w http.ResponseWriter) {
	s.mu.RLock()
	raw, ok := s.media[s.currentMedia]
	s.mu.RUnlock()
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "no media state"})
		return
	}

	// state=0 is the TVBox "stopped" state: the session is hidden but the
	// underlying snapshot is kept so a later play can resume it.
	var media map[string]any
	if err := json.Unmarshal(raw, &media); err == nil {
		if state, ok := media["state"].(float64); ok && int(state) == 0 {
			raw = []byte("{}")
		}
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Server) serveAction(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	request := Request{
		Method: r.Method,
		Path:   r.URL.Path,
		Query:  cloneValues(r.URL.Query()),
		Form:   cloneValues(r.Form),
	}
	s.mu.Lock()
	s.requests = append(s.requests, request)
	s.mu.Unlock()

	do := r.Form.Get("do")
	kind := r.Form.Get("type")
	candidates := make([]string, 0, 3)
	if do != "" && kind != "" {
		candidates = append(candidates, "action/"+do+"/"+kind)
	}
	if do != "" {
		candidates = append(candidates, "action/"+do)
	}
	candidates = append(candidates, "action")

	var selected *route
	for _, key := range candidates {
		if item, ok := s.routes[key]; ok {
			copied := item
			selected = &copied
			break
		}
	}
	if selected == nil {
		// TVBox silently returns OK for unknown actions.
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "OK")
		return
	}

	if selected.Next != "" {
		s.mu.Lock()
		if _, ok := s.media[selected.Next]; ok {
			s.currentMedia = selected.Next
		}
		s.mu.Unlock()
	}
	if len(selected.Set) > 0 {
		s.applySet(selected.Set)
	}
	s.serveRoute(w, *selected)
}

func (s *Server) serveRoute(w http.ResponseWriter, item route) {
	status := item.Status
	if status == 0 {
		status = http.StatusOK
	}

	hasContentType := false
	for key, value := range item.Headers {
		if strings.EqualFold(key, "Content-Type") {
			hasContentType = true
		}
		w.Header().Set(key, value)
	}
	if !hasContentType {
		if item.Text != nil {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		} else {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
		}
	}

	w.WriteHeader(status)
	switch {
	case item.Text != nil:
		_, _ = io.WriteString(w, *item.Text)
	case len(item.Body) > 0:
		_, _ = w.Write(item.Body)
	default:
		_, _ = io.WriteString(w, "OK")
	}
}

func (s *Server) applySet(values map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()

	raw, ok := s.media[s.currentMedia]
	if !ok {
		return
	}
	var media map[string]any
	if err := json.Unmarshal(raw, &media); err != nil {
		return
	}
	if media == nil {
		media = make(map[string]any)
	}
	for key, value := range values {
		media[key] = value
	}
	updated, err := json.Marshal(media)
	if err != nil {
		return
	}
	s.media[s.currentMedia] = updated
}

// Tick advances /media position when the active snapshot is playing.
func (s *Server) Tick() {
	s.mu.Lock()
	defer s.mu.Unlock()

	raw, ok := s.media[s.currentMedia]
	if !ok {
		return
	}
	var media map[string]any
	if err := json.Unmarshal(raw, &media); err != nil {
		return
	}
	state, ok := media["state"].(float64)
	if !ok || int(state) != 3 {
		return
	}

	position, _ := media["position"].(float64)
	position += float64(s.tickStep)
	if duration, ok := media["duration"].(float64); ok && duration > 0 && position > duration {
		position = duration
	}
	media["position"] = position

	updated, err := json.Marshal(media)
	if err != nil {
		return
	}
	s.media[s.currentMedia] = updated
}

func (s *Server) RunTicker(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 500 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.Tick()
		}
	}
}

func (s *Server) CurrentMedia() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.currentMedia
}

func (s *Server) Requests() []Request {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Request, len(s.requests))
	for index, request := range s.requests {
		out[index] = Request{
			Method: request.Method,
			Path:   request.Path,
			Query:  cloneValues(request.Query),
			Form:   cloneValues(request.Form),
		}
	}
	return out
}

func cloneValues(values url.Values) url.Values {
	out := make(url.Values, len(values))
	for key, items := range values {
		out[key] = append([]string(nil), items...)
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
