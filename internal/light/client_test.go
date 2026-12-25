package light

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

const validState = `{"numberOfLights":1,"lights":[{"on":0,"brightness":0,"temperature":230}]}`

func testClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := New(strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.CloseIdleConnections)
	return c
}

func TestTarget(t *testing.T) {
	for input, want := range map[string]string{
		"light":           "light:9123",
		"light.example.":  "light.example.:9123",
		"192.0.2.10:8888": "192.0.2.10:8888",
		"::1":             "[::1]:9123",
		"[2001:db8::1]":   "[2001:db8::1]:9123",
		"[::1]:74":        "[::1]:74",
		"fe80::1%en0":     "[fe80::1%en0]:9123",
	} {
		c, err := New(input)
		if err != nil || c.Address() != want {
			t.Errorf("New(%q) = %v, %v; want %s", input, c, err, want)
		}
	}
	for _, input := range []string{
		"", ":9123", "a:", "a:0", "a:65536", "a:http",
		"http://light", "foo/bar", "user@light", " light", "light\n",
		"bad..name", "-light", "[light]:10", "[::1", "fe80::1%a/b",
	} {
		if _, err := New(input); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
}

func TestProtocol(t *testing.T) {
	for _, tt := range []struct {
		name   string
		patch  Patch
		fields map[string]int
		reply  string
		gets   int
	}{
		{"power only, false", Patch{On: new(false)}, map[string]int{"on": 0}, validState, 0},
		{"brightness only, zero", Patch{Brightness: new(0)}, map[string]int{"brightness": 0}, "", 1},
		{"temperature only", Patch{Mired: new(230)}, map[string]int{"temperature": 230}, `{"numberOfLights":1,"lights":[{"temperature":230}]}`, 1},
		{"combined", Patch{On: new(false), Brightness: new(0), Mired: new(230)}, map[string]int{"on": 0, "brightness": 0, "temperature": 230}, validState, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			methods := make(chan string, 5)
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				methods <- r.Method
				if r.URL.RequestURI() != "/elgato/lights" || r.Header.Get("Accept") != "application/json" {
					t.Errorf("unexpected request: %s %s %v", r.Method, r.URL, r.Header)
				}
				switch r.Method {
				case http.MethodGet:
					fmt.Fprint(w, validState)
				case http.MethodPut:
					if v := r.Header.Get("Content-Type"); v != "application/json" {
						t.Errorf("Content-Type = %q", v)
					}
					var e struct {
						Count  int              `json:"numberOfLights"`
						Lights []map[string]int `json:"lights"`
					}
					err := json.NewDecoder(r.Body).Decode(&e)
					if err != nil || e.Count != 1 || len(e.Lights) != 1 || !reflect.DeepEqual(e.Lights[0], tt.fields) {
						t.Errorf("PUT envelope = %+v, %v; want %v", e, err, tt.fields)
					}
					if tt.reply == "" {
						w.WriteHeader(http.StatusNoContent)
					} else {
						fmt.Fprint(w, tt.reply)
					}
				default:
					t.Errorf("unexpected method %s", r.Method)
				}
			})
			want := State{Mired: 230}
			if s, err := c.Read(t.Context()); err != nil || s != want {
				t.Fatalf("Read = %+v, %v; want %+v", s, err, want)
			}
			if s, err := c.Write(t.Context(), tt.patch); err != nil || s != want {
				t.Fatalf("Write = %+v, %v; want %+v", s, err, want)
			}
			got := []string{}
			for len(methods) > 0 {
				got = append(got, <-methods)
			}
			order := []string{"GET", "PUT"}
			if tt.gets == 1 {
				order = append(order, "GET")
			}
			if !reflect.DeepEqual(got, order) {
				t.Errorf("requests = %v; want %v", got, order)
			}
		})
	}
}

func TestReadRejectsInvalidResponses(t *testing.T) {
	for _, tt := range []struct {
		name       string
		code       int
		body, want string
	}{
		{"http failure", 503, validState, "HTTP 503"},
		{"malformed", 200, `not json`, "invalid JSON"},
		{"truncated JSON", 200, validState[:len(validState)-2], "invalid JSON"},
		{"trailing data", 200, validState + " {}", "invalid JSON"},
		{"oversized", 200, validState + strings.Repeat(" ", maxResponse), "response too large"},
		{"missing field", 200, strings.Replace(validState, `"brightness":0,`, "", 1), "incomplete"},
		{"null field", 200, strings.Replace(validState, `"on":0`, `"on":null`, 1), "incomplete"},
		{"power", 200, strings.Replace(validState, `"on":0`, `"on":2`, 1), "power"},
		{"brightness", 200, strings.Replace(validState, `"brightness":0`, `"brightness":101`, 1), "brightness"},
		{"temperature", 200, strings.Replace(validState, `"temperature":230`, `"temperature":142`, 1), "temperature"},
		{"count", 200, strings.Replace(validState, `"numberOfLights":1`, `"numberOfLights":2`, 1), "expected one light"},
		{"entries", 200, `{"numberOfLights":1,"lights":[]}`, "expected one light"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.code)
				fmt.Fprint(w, tt.body)
			})
			if _, err := c.Read(t.Context()); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Read error = %v; want %q", err, tt.want)
			}
		})
	}
}

func TestWriteFailure(t *testing.T) {
	for _, code := range []int{http.StatusNoContent, http.StatusForbidden} {
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut {
				w.WriteHeader(code)
				return
			}
			if code != http.StatusNoContent {
				t.Error("unexpected reconciliation after unsuccessful status")
			}
			w.WriteHeader(http.StatusServiceUnavailable)
		})
		_, err := c.Write(t.Context(), Patch{On: new(true)})
		if errors.Is(err, ErrConfirmationFailed) != (code == http.StatusNoContent) {
			t.Errorf("wrong confirmation failure classification for HTTP %d: %v", code, err)
		}
		want := "write: HTTP 403"
		if code == http.StatusNoContent {
			want = "confirm write: read: HTTP 503"
		}
		if err == nil || err.Error() != want {
			t.Errorf("Write error = %v; want %q", err, want)
		}
	}
}

func TestCancellationAndTimeout(t *testing.T) {
	t.Run("in-flight cancellation", func(t *testing.T) {
		arrived := make(chan struct{})
		release := make(chan struct{})
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
			close(arrived)
			select {
			case <-r.Context().Done():
			case <-release:
			}
		})
		defer close(release)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := c.Write(ctx, Patch{On: new(true)})
			done <- err
		}()
		select {
		case <-arrived:
		case err := <-done:
			t.Fatalf("request did not arrive: %v", err)
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("Write error = %v; want context.Canceled", err)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		release := make(chan struct{})
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
			<-release
		})
		defer close(release)
		c.http.Timeout = 40 * time.Millisecond
		if _, err := c.Read(t.Context()); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Read error = %v; want context.DeadlineExceeded", err)
		}
	})
}

func TestRedirectRefused(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/elgato/lights" {
			t.Error("followed a redirect")
			fmt.Fprint(w, validState)
			return
		}
		http.Redirect(w, r, "/unexpected", http.StatusTemporaryRedirect)
	})
	if _, err := c.Write(t.Context(), Patch{On: new(true)}); err == nil || !strings.Contains(err.Error(), "HTTP 307") {
		t.Errorf("Write error = %v; want HTTP 307", err)
	}
}

func TestProxyEnvironmentIgnored(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://proxy.invalid:1234")
	t.Setenv("NO_PROXY", "")
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "light.example:9123" || r.URL.IsAbs() {
			t.Errorf("not a direct request: %q %s", r.Host, r.URL)
		}
		fmt.Fprint(w, validState)
	})
	loopback := c.Address()
	c.address = "light.example:9123"
	c.endpoint = (&url.URL{Scheme: "http", Host: c.address, Path: "/elgato/lights"}).String()
	c.http.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != c.Address() {
			return nil, fmt.Errorf("attempted to dial %s", addr)
		}
		return (&net.Dialer{}).DialContext(ctx, network, loopback)
	}
	if _, err := c.Read(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestTemperature(t *testing.T) {
	for k, want := range map[int]int{0: 344, 2907: 344, 4348: 230, 3000: 333, 6500: 154, 6993: 143, 10_000: 143} {
		if got := Mired(k); got != want {
			t.Errorf("Mired(%d) = %d; want %d", k, got, want)
		}
	}
	for m, want := range map[int]int{0: 6993, 143: 6993, 230: 4348, 333: 3003, 344: 2907, 800: 2907} {
		if got := Kelvin(m); got != want {
			t.Errorf("Kelvin(%d) = %d; want %d", m, got, want)
		}
	}
}
