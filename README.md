# Keylight

Control an Elgato Key Light from your terminal. Toggle power, adjust brightness and colour temperature, and see which changes the light has confirmed. No account or background service is needed.

## Get started

Connect your computer and light to the same trusted local network and find the light's IP address or hostname. With Go 1.27.4 or later installed, build and launch Keylight from the repository root:

```sh
go build -o keylight .
./keylight --host 192.0.2.10
```

Replace the example address with your light's address. Keylight uses port 9123 by default. You can specify another with `--host light.example:9124`. For IPv6 with a port, use brackets: `--host '[2001:db8::10]:9123'`.

## Control your light

Press **Space** to turn the light on or off. Use **up/down** to select brightness or colour temperature, then **left/right** to adjust it. Changes are sent automatically, with rapid key presses combined into a single update.

| Key | Action |
| --- | --- |
| Space | Toggle power |
| Up/down or k/j | Select brightness or colour temperature |
| Left/right or h/l | Adjust by 5 percentage points or roughly 100 K |
| r | Refresh the settings |
| ? | Show or hide help |
| q or Ctrl-C | Quit |

An arrow such as `20% -> 25%` shows a change waiting to be confirmed. You can adjust brightness and temperature while the light is off without turning it on. Temperature values and steps are approximate because the light uses a different unit internally.

Keylight does not refresh in the background. Press **r** if you change settings from another controller or need to reconnect. After a failed update, Keylight discards pending edits and tries to read the light again. If the settings are marked stale, press **r** to refresh them before making more changes. A timed-out update may still reach the light, so refresh again if the result looks wrong.

If the light accepts an update without reporting complete settings, Keylight reads them back once. If that read fails, press **r** to refresh.

Quitting discards unsent edits and cancels active requests, but cannot undo a change the light has already received.

## Compatibility and safety

Keylight targets the Key Light MK.2 (`20GAK9902`) using a [community-documented API](https://github.com/adamesch/elgato-key-light-api/blob/master/resources/lights/PUT_lights.md).

The light's API is **unencrypted and unauthenticated**. Use it only on a trusted local network and never expose it to the internet. Keylight connects directly, without HTTP proxies or redirects.

## Development

The code is split between `internal/light` (HTTP API and temperature conversion) and `internal/tui` (Bubble Tea model and rendering). Tests use local HTTP servers and a fake device, so no physical light is required.

Run `mise run check` from the repository root to check formatting, build, run tests with race detection and vet the code. If formatting fails, run `gofmt -w` on the listed files.

Without mise, check that `gofmt -l .` prints nothing, then run:

```sh
go build ./...
go test -race ./...
go vet ./...
```

## Licence

GNU General Public License, version 3 only (GPL-3.0-only). See [LICENSE](LICENSE).
