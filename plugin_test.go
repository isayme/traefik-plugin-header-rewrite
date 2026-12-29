package traefik_plugin_header_rewrite

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestNewValidation(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})

	tests := []struct {
		name    string
		config  *Config
		wantErr bool
	}{
		{
			name:    "nil config",
			config:  nil,
			wantErr: true,
		},
		{
			name:    "empty op",
			config:  &Config{Request: []Rule{{Key: "X-Test"}}},
			wantErr: true,
		},
		{
			name:    "unknown request op",
			config:  &Config{Request: []Rule{{Op: "append", Key: "X-Test"}}},
			wantErr: true,
		},
		{
			name:    "unknown response op",
			config:  &Config{Response: []Rule{{Op: "delete", Key: "X-Test"}}},
			wantErr: true,
		},
		{
			name:    "empty key",
			config:  &Config{Request: []Rule{{Op: opSet, Key: ""}}},
			wantErr: true,
		},
		{
			name:    "empty remove key",
			config:  &Config{Request: []Rule{{Op: opRemove, Key: ""}}},
			wantErr: true,
		},
		{
			name:    "invalid remove glob",
			config:  &Config{Request: []Rule{{Op: opRemove, Key: "["}}},
			wantErr: true,
		},
		{
			name: "valid rules",
			config: &Config{
				Request: []Rule{
					{Op: opSet, Key: "X-Set", Value: "v"},
					{Op: opAdd, Key: "X-Add", Value: ""},
					{Op: opReplace, Key: "X-Replace", Value: "v"},
					{Op: opRemove, Key: "X-Forwarded-*"},
				},
				Response: []Rule{
					{Op: opSet, Key: "Cache-Control", Value: "no-cache"},
				},
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, err := New(context.Background(), next, tt.config, "test")
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if handler == nil {
				t.Fatal("expected handler, got nil")
			}
		})
	}

	if _, err := New(context.Background(), nil, &Config{}, "test"); err == nil {
		t.Fatal("expected error for nil next handler")
	}
}

func TestCreateConfig(t *testing.T) {
	cfg := CreateConfig()
	if cfg == nil {
		t.Fatal("expected non-nil config")
	}
	if len(cfg.Request) != 0 || len(cfg.Response) != 0 {
		t.Fatalf("expected empty config, got %+v", cfg)
	}
}

func runRequestRules(t *testing.T, rules []Rule, initial http.Header) http.Header {
	t.Helper()

	var got http.Header
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.WriteHeader(http.StatusNoContent)
	})

	handler, err := New(context.Background(), next, &Config{Request: rules}, "test")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
	if initial != nil {
		req.Header = initial
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if got == nil {
		t.Fatal("next handler was not called")
	}
	return got
}

func TestRequestRules(t *testing.T) {
	tests := []struct {
		name     string
		rules    []Rule
		initial  http.Header
		expected http.Header
	}{
		{
			name: "add appends to existing header and creates missing header",
			rules: []Rule{
				{Op: opAdd, Key: "X-Test", Value: "b"},
				{Op: opAdd, Key: "X-New", Value: "v"},
			},
			initial: http.Header{
				"X-Test": {"a"},
			},
			expected: http.Header{
				"X-Test": {"a", "b"},
				"X-New":  {"v"},
			},
		},
		{
			name: "add merges non-canonical existing key",
			rules: []Rule{
				{Op: opAdd, Key: "X-Mixed", Value: "b"},
			},
			initial: http.Header{
				"x-mixed": {"a"},
			},
			expected: http.Header{
				"X-Mixed": {"a", "b"},
			},
		},
		{
			name: "add allows empty value",
			rules: []Rule{
				{Op: opAdd, Key: "X-Empty", Value: ""},
			},
			initial: http.Header{},
			expected: http.Header{
				"X-Empty": {""},
			},
		},
		{
			name: "set overwrites existing values and creates missing header",
			rules: []Rule{
				{Op: opSet, Key: "x-test", Value: "c"},
				{Op: opSet, Key: "X-New", Value: "v"},
			},
			initial: http.Header{
				"X-Test":  {"a", "b"},
				"X-Other": {"keep"},
			},
			expected: http.Header{
				"X-Test":  {"c"},
				"X-New":   {"v"},
				"X-Other": {"keep"},
			},
		},
		{
			name: "replace overwrites existing and ignores missing header",
			rules: []Rule{
				{Op: opReplace, Key: "x-test", Value: "c"},
				{Op: opReplace, Key: "X-Missing", Value: "v"},
			},
			initial: http.Header{
				"X-Test": {"a", "b"},
			},
			expected: http.Header{
				"X-Test": {"c"},
			},
		},
		{
			name: "replace collapses non-canonical existing key",
			rules: []Rule{
				{Op: opReplace, Key: "X-Mixed", Value: "new"},
			},
			initial: http.Header{
				"x-mixed": {"old"},
			},
			expected: http.Header{
				"X-Mixed": {"new"},
			},
		},
		{
			name: "remove supports case-insensitive glob and exact match",
			rules: []Rule{
				{Op: opRemove, Key: "x-forwarded-*"},
				{Op: opRemove, Key: "CACHE-CONTROL"},
			},
			initial: http.Header{
				"X-Forwarded-For":   {"1.2.3.4"},
				"X-Forwarded-Proto": {"https"},
				"x-forwarded-host":  {"example.com"},
				"X-Other":           {"keep"},
				"Cache-Control":     {"no-cache"},
			},
			expected: http.Header{
				"X-Other": {"keep"},
			},
		},
		{
			name: "rules run in declared order",
			rules: []Rule{
				{Op: opRemove, Key: "X-A"},
				{Op: opSet, Key: "X-A", Value: "added"},
				{Op: opAdd, Key: "X-A", Value: "extra"},
				{Op: opReplace, Key: "X-B", Value: "replaced"},
				{Op: opRemove, Key: "X-B"},
			},
			initial: http.Header{
				"X-A": {"old"},
				"X-B": {"old"},
			},
			expected: http.Header{
				"X-A": {"added", "extra"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := runRequestRules(t, tt.rules, tt.initial)
			if !reflect.DeepEqual(got, tt.expected) {
				t.Fatalf("headers mismatch:\ngot:  %#v\nwant: %#v", got, tt.expected)
			}
		})
	}
}

func TestRequestRulesInitializeNilHeader(t *testing.T) {
	got := runRequestRules(t, []Rule{
		{Op: opAdd, Key: "X-New", Value: "v"},
	}, make(http.Header))
	if got.Get("X-New") != "v" {
		t.Fatalf("expected X-New=v, got %q", got.Get("X-New"))
	}
}

func runResponseRules(t *testing.T, rules []Rule, next http.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()

	handler, err := New(context.Background(), next, &Config{Response: rules}, "test")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://example.com/", nil))
	return rec
}

func TestResponseRules(t *testing.T) {
	rules := []Rule{
		{Op: opSet, Key: "x-test", Value: "new"},
		{Op: opAdd, Key: "X-Test", Value: "extra"},
		{Op: opReplace, Key: "X-Existing", Value: "replaced"},
		{Op: opReplace, Key: "X-Missing", Value: "v"},
		{Op: opRemove, Key: "x-remove-*"},
		{Op: opSet, Key: "X-New", Value: "created"},
	}

	rec := runResponseRules(t, rules, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Test", "old")
		w.Header().Set("X-Existing", "old")
		w.Header().Set("X-Remove-One", "1")
		w.Header().Set("X-Remove-Two", "2")
		w.Header().Set("X-Keep", "keep")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("ok"))
	})

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected status %d, got %d", http.StatusCreated, rec.Code)
	}
	if rec.Body.String() != "ok" {
		t.Fatalf("expected body %q, got %q", "ok", rec.Body.String())
	}

	expected := http.Header{
		"X-Test":     {"new", "extra"},
		"X-Existing": {"replaced"},
		"X-Keep":     {"keep"},
		"X-New":      {"created"},
	}
	if !reflect.DeepEqual(rec.Header(), expected) {
		t.Fatalf("headers mismatch:\ngot:  %#v\nwant: %#v", rec.Header(), expected)
	}
}

func TestResponseRulesImplicitStatusFromWrite(t *testing.T) {
	rec := runResponseRules(t, []Rule{
		{Op: opReplace, Key: "x-test", Value: "new"},
	}, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Test", "old")
		_, _ = w.Write([]byte("body"))
	})

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}
	if got := rec.Header().Get("X-Test"); got != "new" {
		t.Fatalf("expected X-Test=new, got %q", got)
	}
	if rec.Body.String() != "body" {
		t.Fatalf("expected body %q, got %q", "body", rec.Body.String())
	}
}

func TestResponseRulesAppliedWhenHandlerWritesNothing(t *testing.T) {
	rec := runResponseRules(t, []Rule{
		{Op: opReplace, Key: "x-test", Value: "new"},
	}, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Test", "old")
	})

	if got := rec.Header().Get("X-Test"); got != "new" {
		t.Fatalf("expected X-Test=new, got %q", got)
	}
}

func TestResponseRulesAppliedOnce(t *testing.T) {
	rec := runResponseRules(t, []Rule{
		{Op: opAdd, Key: "X-Multi", Value: "b"},
	}, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Multi", "a")
		_, _ = w.Write([]byte("one"))
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("two"))
	})

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}
	if got := rec.Header().Values("X-Multi"); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("expected X-Multi=[a b], got %#v", got)
	}
	if rec.Body.String() != "onetwo" {
		t.Fatalf("expected body %q, got %q", "onetwo", rec.Body.String())
	}
}

type statusRecorder struct {
	header http.Header
	codes  []int
	body   bytes.Buffer
}

func (w *statusRecorder) Header() http.Header         { return w.header }
func (w *statusRecorder) WriteHeader(statusCode int)  { w.codes = append(w.codes, statusCode) }
func (w *statusRecorder) Write(p []byte) (int, error) { return w.body.Write(p) }

func TestResponseRulesSkipInformationalResponses(t *testing.T) {
	handler, err := New(context.Background(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusEarlyHints)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("ok"))
	}), &Config{Response: []Rule{
		{Op: opAdd, Key: "X-Added", Value: "v"},
	}}, "test")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	underlying := &statusRecorder{header: make(http.Header)}
	handler.ServeHTTP(underlying, httptest.NewRequest(http.MethodGet, "http://example.com/", nil))

	if !reflect.DeepEqual(underlying.codes, []int{http.StatusEarlyHints, http.StatusCreated}) {
		t.Fatalf("expected codes [103 201], got %#v", underlying.codes)
	}
	if got := underlying.Header().Values("X-Added"); !reflect.DeepEqual(got, []string{"v"}) {
		t.Fatalf("expected X-Added=[v], got %#v", got)
	}
}

func TestNoResponseRulesPreservesResponseWriter(t *testing.T) {
	var got http.ResponseWriter
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = w
	})

	handler, err := New(context.Background(), next, &Config{Request: []Rule{
		{Op: opSet, Key: "X-Test", Value: "v"},
	}}, "test")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://example.com/", nil))

	if got != rec {
		t.Fatalf("expected original response writer to be passed through")
	}
}

type optionalResponseWriter struct {
	header         http.Header
	body           bytes.Buffer
	code           int
	flushed        bool
	headerAtFlush  http.Header
	hijacked       bool
	pushed         []string
	readFromCalled bool
}

func newOptionalResponseWriter() *optionalResponseWriter {
	return &optionalResponseWriter{header: make(http.Header)}
}

func (w *optionalResponseWriter) Header() http.Header         { return w.header }
func (w *optionalResponseWriter) WriteHeader(statusCode int)  { w.code = statusCode }
func (w *optionalResponseWriter) Write(p []byte) (int, error) { return w.body.Write(p) }

func (w *optionalResponseWriter) Flush() {
	w.flushed = true
	w.headerAtFlush = w.header.Clone()
}

func (w *optionalResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.hijacked = true
	return nil, nil, nil
}

func (w *optionalResponseWriter) Push(target string, opts *http.PushOptions) error {
	w.pushed = append(w.pushed, target)
	return nil
}

func (w *optionalResponseWriter) ReadFrom(src io.Reader) (int64, error) {
	w.readFromCalled = true
	return w.body.ReadFrom(src)
}

func TestResponseWriterFlushAppliesRulesBeforeFlushing(t *testing.T) {
	handler, err := New(context.Background(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Error("expected http.Flusher to be supported")
			return
		}
		flusher.Flush()
	}), &Config{Response: []Rule{
		{Op: opAdd, Key: "X-Flush", Value: "yes"},
	}}, "test")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	underlying := newOptionalResponseWriter()
	handler.ServeHTTP(underlying, httptest.NewRequest(http.MethodGet, "http://example.com/", nil))

	if !underlying.flushed {
		t.Fatal("expected underlying writer to be flushed")
	}
	if underlying.code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, underlying.code)
	}
	if got := underlying.headerAtFlush.Get("X-Flush"); got != "yes" {
		t.Fatalf("expected X-Flush=yes at flush time, got %q", got)
	}
}

func TestResponseWriterForwardsOptionalInterfaces(t *testing.T) {
	underlying := newOptionalResponseWriter()

	handler, err := New(context.Background(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if unwrapper, ok := w.(interface{ Unwrap() http.ResponseWriter }); !ok {
			t.Error("expected response writer to provide Unwrap")
		} else if unwrapper.Unwrap() != underlying {
			t.Error("expected Unwrap to return the underlying response writer")
		}

		hijacker, ok := w.(http.Hijacker)
		if !ok {
			t.Error("expected http.Hijacker to be supported")
		} else if _, _, err := hijacker.Hijack(); err != nil {
			t.Errorf("unexpected hijack error: %v", err)
		}

		pusher, ok := w.(http.Pusher)
		if !ok {
			t.Error("expected http.Pusher to be supported")
		} else if err := pusher.Push("/asset.js", nil); err != nil {
			t.Errorf("unexpected push error: %v", err)
		}

		if _, ok := w.(io.ReaderFrom); !ok {
			t.Error("expected io.ReaderFrom to be supported")
		}
		// Hide strings.Reader's WriteTo method so io.Copy uses the writer's ReadFrom.
		src := struct{ io.Reader }{strings.NewReader("payload")}
		if _, err := io.Copy(w, src); err != nil {
			t.Errorf("unexpected copy error: %v", err)
		}
	}), &Config{Response: []Rule{
		{Op: opAdd, Key: "X-ReadFrom", Value: "yes"},
	}}, "test")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	handler.ServeHTTP(underlying, httptest.NewRequest(http.MethodGet, "http://example.com/", nil))

	if !underlying.hijacked {
		t.Fatal("expected underlying writer to be hijacked")
	}
	if !reflect.DeepEqual(underlying.pushed, []string{"/asset.js"}) {
		t.Fatalf("expected pushed [/asset.js], got %#v", underlying.pushed)
	}
	if !underlying.readFromCalled {
		t.Fatal("expected underlying ReadFrom to be called")
	}
	if underlying.body.String() != "payload" {
		t.Fatalf("expected body %q, got %q", "payload", underlying.body.String())
	}
	if underlying.code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, underlying.code)
	}
	if got := underlying.Header().Get("X-ReadFrom"); got != "yes" {
		t.Fatalf("expected X-ReadFrom=yes, got %q", got)
	}
}
