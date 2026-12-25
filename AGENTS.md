# Keylight

## Device safety

- Bypass HTTP proxies and refuse redirects.
- Serialise device requests. Keep pending edits separate from confirmed settings.
- A timed-out write may reach the light. Discard pending edits and read back the settings once. Never retry the write. If the read fails, block edits until a refresh succeeds.
- Adjusting brightness or temperature must never turn the light on.

## Changes

Keep rendering separate from input handling and device requests. Update `README.md` when user-facing behaviour changes.

## Verification

Run `mise run check`. Use local HTTP servers for protocol tests and the fake device for UI tests.
