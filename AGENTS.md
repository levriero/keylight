# Keylight

Keylight is a Go terminal app for controlling an Elgato Key Light over a local network.

## Where to make changes

- `main.go`: command-line arguments and startup.
- `internal/light`: device addresses, HTTP requests, response validation and colour temperature conversion.
- `internal/tui/model.go`: Bubble Tea input handling, pending edits and device requests. Keep rendering in `internal/tui/view.go`.
- Update `README.md` when flags, controls or recovery behaviour change.

## Device safety and state

- The device API uses unauthenticated, unencrypted HTTP. Keep requests direct: bypass proxies and refuse redirects.
- Serialise device requests. Show pending edits separately until the device confirms its settings.
- A timed-out write may have reached the light. Discard pending edits and read back the settings instead of retrying the write. If the read fails, block edits until a refresh succeeds.
- Adjusting brightness or temperature while the light is off must leave it off.

## Verification

Use the Go version specified in `go.mod` or later. Format changed Go files with `gofmt -w`, then run `mise run check` from the repository root. Without mise, check that `gofmt -l .` prints nothing, then run:

```sh
go build ./...
go test -race ./...
go vet ./...
```

Cover behaviour changes in the relevant package. Use the local HTTP servers in `internal/light/client_test.go` for protocol tests and the fake device in `internal/tui/model_test.go` for UI tests. No physical light is required.
