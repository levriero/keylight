// Package light controls an Elgato Key Light over its local HTTP API.
package light

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// MinMired is the lowest colour temperature value accepted by the protocol.
	MinMired = 143
	// MaxMired is the highest colour temperature value accepted by the protocol.
	MaxMired    = 344
	maxResponse = 16 * 1024
)

// State holds the light’s settings. Brightness is a percentage (0–100).
// Mired is the colour temperature in reciprocal megakelvin, from [MinMired]
// to [MaxMired]. Both settings persist while the light is off.
type State struct {
	On         bool
	Brightness int
	Mired      int
}

// Kelvin converts mired to kelvin, rounded to the nearest integer.
// The input is clamped to [MinMired, MaxMired] before conversion.
func Kelvin(mired int) int {
	mired = clamp(mired, MinMired, MaxMired)
	return (1_000_000 + mired/2) / mired
}

// Mired converts kelvin to mired, rounded to the nearest integer.
// The input is clamped to the kelvin range corresponding to [MinMired, MaxMired].
func Mired(kelvin int) int {
	kelvin = clamp(kelvin, Kelvin(MaxMired), Kelvin(MinMired))
	return (1_000_000 + kelvin/2) / kelvin
}

func clamp(n, low, high int) int {
	return min(max(n, low), high)
}

// Patch updates selected fields of a [State]. Nil fields are unchanged.
// Callers must not modify pointed-to values while the patch is in use.
type Patch struct {
	On         *bool
	Brightness *int
	Mired      *int
}

// Apply returns a copy of s with the non-nil fields of p applied.
// It does not validate field ranges.
func (p Patch) Apply(s State) State {
	if p.On != nil {
		s.On = *p.On
	}
	if p.Brightness != nil {
		s.Brightness = *p.Brightness
	}
	if p.Mired != nil {
		s.Mired = *p.Mired
	}
	return s
}

// ChangesFrom returns a copy of p with fields already equal to s set to nil.
// The remaining fields share their pointers with p.
func (p Patch) ChangesFrom(s State) Patch {
	if p.On != nil && *p.On == s.On {
		p.On = nil
	}
	if p.Brightness != nil && *p.Brightness == s.Brightness {
		p.Brightness = nil
	}
	if p.Mired != nil && *p.Mired == s.Mired {
		p.Mired = nil
	}
	return p
}

type wireLight struct {
	On         *int `json:"on,omitempty"`
	Brightness *int `json:"brightness,omitempty"`
	Mired      *int `json:"temperature,omitempty"`
}

type envelope struct {
	Count  int         `json:"numberOfLights"`
	Lights []wireLight `json:"lights"`
}

// Client controls one light. Construct it with [New]. Concurrent use
// is safe, but callers must serialise requests when order matters.
type Client struct {
	address  string
	endpoint string
	http     *http.Client
}

// New creates a client for a hostname or IP address without contacting the light.
// The port defaults to 9123. Bracket IPv6 addresses when specifying a port.
// Requests use plain HTTP, bypass proxies and refuse redirects.
// The client timeout applies to each request separately.
func New(target string) (*Client, error) {
	address, err := parseTarget(target)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "http", Host: address, Path: "/elgato/lights"}
	return &Client{
		address:  address,
		endpoint: u.String(),
		http: &http.Client{
			Transport: &http.Transport{},
			Timeout:   3 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// Address returns the target as a host:port pair, with IPv6 hosts bracketed.
func (c *Client) Address() string { return c.address }

// CloseIdleConnections closes idle HTTP connections without interrupting
// requests in progress.
func (c *Client) CloseIdleConnections() { c.http.CloseIdleConnections() }

func parseTarget(target string) (string, error) {
	host, port := target, "9123"
	switch {
	case strings.HasPrefix(target, "["):
		if strings.HasSuffix(target, "]") {
			host = target[1 : len(target)-1]
		} else {
			var err error
			host, port, err = net.SplitHostPort(target)
			if err != nil {
				return "", errors.New("use [IPv6]:port for an IPv6 address with a port")
			}
		}
		if ip, err := netip.ParseAddr(host); err != nil || !ip.Is6() {
			return "", errors.New("brackets must contain an IPv6 address")
		}
	case strings.Count(target, ":") == 1:
		host, port, _ = strings.Cut(target, ":")
	}

	if ip, err := netip.ParseAddr(host); err == nil {
		for _, ch := range ip.Zone() {
			if !dnsChar(ch) && ch != '_' && ch != '.' {
				return "", errors.New("invalid IPv6 zone")
			}
		}
		host = ip.String()
	} else if !validHostname(host) {
		return "", errors.New("use a hostname or IP address, not a URL or path")
	}

	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return "", errors.New("port must be a number from 1 to 65535")
	}
	return net.JoinHostPort(host, strconv.FormatUint(n, 10)), nil
}

func dnsChar(ch rune) bool {
	return ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' ||
		ch >= '0' && ch <= '9' || ch == '-'
}

func validHostname(host string) bool {
	host = strings.TrimSuffix(host, ".")
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			if !dnsChar(ch) {
				return false
			}
		}
	}
	return true
}

// Read fetches and validates the light's complete state.
func (c *Client) Read(ctx context.Context) (State, error) {
	data, err := c.request(ctx, http.MethodGet, nil)
	if err != nil {
		return State{}, fmt.Errorf("read: %w", err)
	}
	s, err := decodeState(data)
	if err != nil {
		return State{}, fmt.Errorf("read: %w", err)
	}
	return s, nil
}

// ErrConfirmationFailed means the light accepted an update but the
// subsequent read failed.
var ErrConfirmationFailed = errors.New("confirm write")

// Write sends a non-empty patch and returns the confirmed settings.
// It may make one additional request to confirm the settings. If that
// read fails, the error wraps [ErrConfirmationFailed].
// The light may apply an update even if Write returns an error.
func (c *Client) Write(ctx context.Context, p Patch) (State, error) {
	if p == (Patch{}) {
		return State{}, errors.New("write: no fields to change")
	}
	if err := validateRanges(p.Brightness, p.Mired); err != nil {
		return State{}, fmt.Errorf("write: %w", err)
	}
	w := wireLight{Brightness: p.Brightness, Mired: p.Mired}
	if p.On != nil {
		on := 0
		if *p.On {
			on = 1
		}
		w.On = &on
	}
	payload, err := json.Marshal(envelope{Count: 1, Lights: []wireLight{w}})
	if err != nil {
		return State{}, fmt.Errorf("encode write: %w", err)
	}
	data, err := c.request(ctx, http.MethodPut, payload)
	if err != nil {
		return State{}, fmt.Errorf("write: %w", err)
	}
	if s, err := decodeState(data); err == nil {
		return s, nil
	}
	s, err := c.Read(ctx)
	if err != nil {
		return State{}, fmt.Errorf("%w: %w", ErrConfirmationFailed, err)
	}
	return s, nil
}

func (c *Client) request(ctx context.Context, method string, payload []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return nil, urlErr.Err
		}
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if len(data) > maxResponse {
		return nil, errors.New("response too large")
	}
	return data, nil
}

func decodeState(data []byte) (State, error) {
	var e envelope
	if err := json.Unmarshal(data, &e); err != nil {
		return State{}, fmt.Errorf("invalid JSON: %w", err)
	}
	if e.Count != 1 || len(e.Lights) != 1 {
		return State{}, fmt.Errorf("expected one light; count %d, entries %d", e.Count, len(e.Lights))
	}
	w := e.Lights[0]
	if w.On == nil || w.Brightness == nil || w.Mired == nil {
		return State{}, errors.New("incomplete light state")
	}
	if *w.On != 0 && *w.On != 1 {
		return State{}, errors.New("power must be 0 or 1")
	}
	if err := validateRanges(w.Brightness, w.Mired); err != nil {
		return State{}, err
	}
	return State{On: *w.On == 1, Brightness: *w.Brightness, Mired: *w.Mired}, nil
}

func validateRanges(brightness, mired *int) error {
	if brightness != nil && (*brightness < 0 || *brightness > 100) {
		return errors.New("brightness outside 0–100")
	}
	if mired != nil && (*mired < MinMired || *mired > MaxMired) {
		return fmt.Errorf("temperature outside %d–%d mired", MinMired, MaxMired)
	}
	return nil
}
