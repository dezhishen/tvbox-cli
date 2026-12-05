package tvbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const maxResponseBytes = 64 << 10

// Response is a raw HTTP response. Adapters interpret the body.
type Response struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

func (r *Response) Text() string { return strings.TrimSpace(string(r.Body)) }

// Transport owns HTTP, port discovery and request encoding. It is the only
// layer that knows about URLs or form encoding.
type Transport struct {
	host      string
	timeout   time.Duration
	client    *http.Client
	portStart int
	portEnd   int

	mu   sync.RWMutex
	port int
}

func newTransport(host string, port int, timeout time.Duration, start, end int) *Transport {
	return &Transport{
		host:      host,
		timeout:   timeout,
		client:    &http.Client{Timeout: timeout},
		portStart: start,
		portEnd:   end,
		port:      port,
	}
}

func (t *Transport) Host() string { return t.host }

func (t *Transport) Port() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.port
}

func (t *Transport) setPort(port int) {
	t.mu.Lock()
	t.port = port
	t.mu.Unlock()
}

// EnsurePort returns the cached port or discovers one.
func (t *Transport) EnsurePort(ctx context.Context) (int, error) {
	if port := t.Port(); port > 0 {
		return port, nil
	}
	return t.Discover(ctx)
}

// Discover checks the configured port, then scans start..end concurrently and
// picks the lowest responsive port.
func (t *Transport) Discover(ctx context.Context) (int, error) {
	if port := t.Port(); port > 0 && t.ping(ctx, port) {
		return port, nil
	}
	if t.portEnd < t.portStart {
		return 0, &InvalidArgumentError{Field: "discovery range", Reason: "end must be >= start"}
	}

	count := t.portEnd - t.portStart + 1
	scanCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	results := make(chan int, count)
	var wg sync.WaitGroup
	for port := t.portStart; port <= t.portEnd; port++ {
		wg.Add(1)
		go func(p int) {
			defer wg.Done()
			if t.ping(scanCtx, p) {
				results <- p
			}
		}(port)
	}
	wg.Wait()
	close(results)

	best := 0
	for port := range results {
		if best == 0 || port < best {
			best = port
		}
	}
	if best == 0 {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		return 0, &PortNotFoundError{Host: t.host, Start: t.portStart, End: t.portEnd}
	}
	t.setPort(best)
	return best, nil
}

func (t *Transport) ping(ctx context.Context, port int) bool {
	pingCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	endpoint := fmt.Sprintf("http://%s:%d/", t.host, port)
	req, err := http.NewRequestWithContext(pingCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return false
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode == http.StatusOK
}

// Do performs one request. A retryable network error triggers one automatic
// port rediscovery and retry. HTTP non-2xx is returned as a Response, not an
// error, so adapters can decide what it means.
func (t *Transport) Do(ctx context.Context, method, path string, form url.Values) (*Response, error) {
	port, err := t.EnsurePort(ctx)
	if err != nil {
		return nil, err
	}

	resp, err := t.doOnce(ctx, port, method, path, form)
	if err == nil {
		return resp, nil
	}

	var transportErr *TransportError
	if !errors.As(err, &transportErr) || !transportErr.retryable || ctx.Err() != nil {
		return nil, err
	}

	t.setPort(0)
	newPort, discoverErr := t.Discover(ctx)
	if discoverErr != nil {
		if notFound, ok := discoverErr.(*PortNotFoundError); ok {
			notFound.Err = err
			return nil, notFound
		}
		return nil, discoverErr
	}
	return t.doOnce(ctx, newPort, method, path, form)
}

func (t *Transport) doOnce(ctx context.Context, port int, method, path string, form url.Values) (*Response, error) {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	endpoint := fmt.Sprintf("http://%s:%d%s", t.host, port, path)

	var body io.Reader
	if form != nil && method == http.MethodGet {
		if encoded := form.Encode(); encoded != "" {
			endpoint += "?" + encoded
		}
	} else if form != nil {
		body = strings.NewReader(form.Encode())
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, &TransportError{Op: method, URL: endpoint, Err: err}
	}
	if form != nil && method != http.MethodGet {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("User-Agent", "tvbox-sdk-go/1.0")

	resp, err := t.client.Do(req)
	if err != nil {
		return nil, &TransportError{Op: method, URL: endpoint, Err: err, retryable: true}
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, &TransportError{Op: method, URL: endpoint, Err: err, retryable: true}
	}
	return &Response{StatusCode: resp.StatusCode, Header: resp.Header.Clone(), Body: data}, nil
}

func splitHostPort(raw string, explicitPort int) (string, int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", 0, &InvalidArgumentError{Field: "host", Reason: "must not be empty"}
	}
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimPrefix(s, "https://")
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}

	host := s
	port := 0
	if h, portText, err := net.SplitHostPort(s); err == nil {
		parsed, err := strconv.Atoi(portText)
		if err != nil {
			return "", 0, &InvalidArgumentError{Field: "port", Value: portText, Reason: "not a number"}
		}
		host, port = h, parsed
	}
	if explicitPort < 0 || explicitPort > 65535 {
		return "", 0, &InvalidArgumentError{Field: "port", Value: strconv.Itoa(explicitPort), Reason: "must be within 0-65535"}
	}
	if explicitPort > 0 {
		port = explicitPort
	}
	if port < 0 || port > 65535 {
		return "", 0, &InvalidArgumentError{Field: "port", Value: strconv.Itoa(port), Reason: "must be within 0-65535"}
	}
	if host == "" {
		return "", 0, &InvalidArgumentError{Field: "host", Reason: "must not be empty"}
	}
	return host, port, nil
}
