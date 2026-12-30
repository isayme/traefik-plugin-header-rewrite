// Package traefik_plugin_header_rewrite implements a Traefik middleware that
// rewrites request and response HTTP headers.
package traefik_plugin_header_rewrite

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/textproto"
	"path"
	"strings"
)

const (
	opAdd     = "add"
	opSet     = "set"
	opReplace = "replace"
	opRemove  = "remove"
)

// Rule describes a single header operation.
type Rule struct {
	Op    string `json:"op,omitempty"`
	Key   string `json:"key,omitempty"`
	Value string `json:"value,omitempty"`
}

// Config holds the plugin configuration.
type Config struct {
	Request  []Rule `json:"request,omitempty"`
	Response []Rule `json:"response,omitempty"`
}

// compiledRule is a validated rule ready to be applied to an http.Header.
type compiledRule struct {
	op      string
	key     string
	value   string
	pattern string
}

// HeaderRewrite is the Traefik middleware handler.
type HeaderRewrite struct {
	next     http.Handler
	name     string
	request  []compiledRule
	response []compiledRule
}

// CreateConfig creates the default plugin configuration.
func CreateConfig() *Config {
	return &Config{}
}

// New creates a header rewrite middleware instance.
func New(ctx context.Context, next http.Handler, config *Config, name string) (http.Handler, error) {
	if next == nil {
		return nil, errors.New("next handler cannot be nil")
	}
	if config == nil {
		return nil, errors.New("config cannot be nil")
	}

	requestRules, err := compileRules("request", config.Request)
	if err != nil {
		return nil, err
	}

	responseRules, err := compileRules("response", config.Response)
	if err != nil {
		return nil, err
	}

	return &HeaderRewrite{
		next:     next,
		name:     name,
		request:  requestRules,
		response: responseRules,
	}, nil
}

func compileRules(section string, rules []Rule) ([]compiledRule, error) {
	compiled := make([]compiledRule, 0, len(rules))

	for i, r := range rules {
		if r.Key == "" {
			return nil, fmt.Errorf("%s[%d]: key cannot be empty", section, i)
		}

		switch r.Op {
		case opAdd, opSet, opReplace:
			compiled = append(compiled, compiledRule{
				op:    r.Op,
				key:   r.Key,
				value: r.Value,
			})
		case opRemove:
			// Match case-insensitively by lower-casing both pattern and header names.
			pattern := strings.ToLower(r.Key)
			if _, err := path.Match(pattern, ""); err != nil {
				return nil, fmt.Errorf("%s[%d]: invalid remove pattern %q: %w", section, i, r.Key, err)
			}
			compiled = append(compiled, compiledRule{
				op:      r.Op,
				key:     r.Key,
				pattern: pattern,
			})
		default:
			return nil, fmt.Errorf("%s[%d]: unknown op %q (must be %q, %q, %q, or %q)", section, i, r.Op, opAdd, opSet, opReplace, opRemove)
		}
	}

	return compiled, nil
}

// ServeHTTP applies request rules, calls the next handler, and rewrites response
// headers before the final response headers are sent.
func (p *HeaderRewrite) ServeHTTP(rw http.ResponseWriter, req *http.Request) {
	if len(p.request) > 0 {
		if req.Header == nil {
			req.Header = make(http.Header)
		}
		applyHostRules(req, p.request)
		applyRules(req.Header, p.request)
	}

	if len(p.response) == 0 {
		p.next.ServeHTTP(rw, req)
		return
	}

	wrapped := &responseWriter{
		ResponseWriter: rw,
		plugin:         p,
	}
	p.next.ServeHTTP(wrapped, req)

	// The handler may return without writing anything. In that case the server
	// sends headers implicitly after we return, so apply rules to the header
	// map without writing anything ourselves.
	if !wrapped.wroteHeader {
		applyRules(wrapped.Header(), p.response)
	}
}

func applyRules(header http.Header, rules []compiledRule) {
	for i := range rules {
		r := &rules[i]

		switch r.op {
		case opAdd:
			addHeader(header, r.key, r.value)
		case opSet:
			setHeader(header, r.key, r.value)
		case opReplace:
			if hasHeader(header, r.key) {
				setHeader(header, r.key, r.value)
			}
		case opRemove:
			removeHeaders(header, r.pattern)
		}
	}
}

// applyHostRules applies rules targeting the Host header to req.Host. In
// net/http requests the Host header is promoted to req.Host and is no longer
// part of req.Header, so rewriting only req.Header would not affect proxying.
func applyHostRules(req *http.Request, rules []compiledRule) {
	for i := range rules {
		r := &rules[i]
		isHost := r.op != opRemove && strings.EqualFold(r.key, "Host")

		switch r.op {
		case opAdd:
			if !isHost {
				continue
			}
			if req.Host == "" {
				req.Host = r.value
			} else {
				req.Host += ", " + r.value
			}
		case opSet:
			if isHost {
				req.Host = r.value
			}
		case opReplace:
			if isHost && req.Host != "" {
				req.Host = r.value
			}
		case opRemove:
			matched, err := path.Match(r.pattern, strings.ToLower(req.Host))
			if err == nil && matched {
				req.Host = ""
			}
		}
	}
}

// hasHeader reports whether key exists in header, ignoring case.
func hasHeader(header http.Header, key string) bool {
	for name := range header {
		if strings.EqualFold(name, key) {
			return true
		}
	}
	return false
}

// addHeader appends value under the canonical key, merging any existing
// non-canonical case variants so header names behave case-insensitively.
func addHeader(header http.Header, key, value string) {
	canonical := textproto.CanonicalMIMEHeaderKey(key)
	for name := range header {
		if name != canonical && strings.EqualFold(name, key) {
			header[canonical] = append(header[canonical], header[name]...)
			delete(header, name)
		}
	}
	header.Add(canonical, value)
}

// setHeader replaces every case-insensitive match of key with a single value.
func setHeader(header http.Header, key, value string) {
	canonical := textproto.CanonicalMIMEHeaderKey(key)
	for name := range header {
		if name != canonical && strings.EqualFold(name, key) {
			delete(header, name)
		}
	}
	header.Set(canonical, value)
}

// removeHeaders deletes every header whose lower-cased name matches pattern.
func removeHeaders(header http.Header, pattern string) {
	for name := range header {
		matched, err := path.Match(pattern, strings.ToLower(name))
		if err == nil && matched {
			delete(header, name)
		}
	}
}

// responseWriter applies response rules once, immediately before the final
// response status and headers are written to the underlying writer.
type responseWriter struct {
	http.ResponseWriter
	plugin      *HeaderRewrite
	wroteHeader bool
}

func (rw *responseWriter) WriteHeader(statusCode int) {
	// 1xx informational responses other than 101 can be sent before the final
	// response; pass them through without consuming the pending response rules.
	if statusCode >= 100 && statusCode <= 199 && statusCode != http.StatusSwitchingProtocols {
		rw.ResponseWriter.WriteHeader(statusCode)
		return
	}

	if rw.wroteHeader {
		// Match net/http behavior: ignore the repeated final status code so
		// additive rules are never applied twice.
		return
	}

	rw.wroteHeader = true
	applyRules(rw.Header(), rw.plugin.response)
	rw.ResponseWriter.WriteHeader(statusCode)
}

func (rw *responseWriter) Write(b []byte) (int, error) {
	if !rw.wroteHeader {
		rw.WriteHeader(http.StatusOK)
	}
	return rw.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController access optional interfaces of the
// underlying writer.
func (rw *responseWriter) Unwrap() http.ResponseWriter {
	return rw.ResponseWriter
}

func (rw *responseWriter) Flush() {
	if !rw.wroteHeader {
		rw.WriteHeader(http.StatusOK)
	}
	if flusher, ok := rw.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (rw *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := rw.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("response writer does not support hijacking")
	}
	return hijacker.Hijack()
}

func (rw *responseWriter) Push(target string, opts *http.PushOptions) error {
	pusher, ok := rw.ResponseWriter.(http.Pusher)
	if ok {
		return pusher.Push(target, opts)
	}
	return http.ErrNotSupported
}

func (rw *responseWriter) ReadFrom(src io.Reader) (int64, error) {
	if !rw.wroteHeader {
		rw.WriteHeader(http.StatusOK)
	}
	if rf, ok := rw.ResponseWriter.(io.ReaderFrom); ok {
		return rf.ReadFrom(src)
	}
	return io.Copy(rw.ResponseWriter, src)
}
