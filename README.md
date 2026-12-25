# Keylight

Control an Elgato Key Light MK.2 (`20GAK9902`) from your terminal.

## Getting started

Connect your computer and light to the same trusted local network. The light’s [HTTP API](https://github.com/adamesch/elgato-key-light-api/blob/master/resources/lights/PUT_lights.md) has no encryption or authentication. Never expose it to the internet.

Use the Go version in [go.mod](go.mod) or later. Build from the repository root and start Keylight with your light’s IP address or hostname:

```sh
go build -o keylight .
./keylight --host 192.0.2.10
```

## Controls

| Key | Action |
| --- | --- |
| Space | Toggle power |
| Up/down or k/j | Select brightness or colour temperature |
| Left/right or h/l | Adjust by 5 percentage points or roughly 100 K |
| r | Refresh the settings |
| ? | Show or hide help |
| q or Ctrl-C | Quit |

Keylight sends changes automatically. `20% -> 25%` means the change awaits confirmation. Quitting discards unsent edits.

You can adjust brightness and temperature while the light is off without turning it on.

## Troubleshooting

Press **r** to reconnect or see changes made elsewhere. Keylight does not poll for changes.

After a failed update, Keylight discards pending edits and tries to read the settings again. If they remain stale, press **r** before making further changes. A timed-out update may still reach the light.

## Custom ports

The default port is 9123. To use another port, pass `--host light.example:9124` or `--host '[2001:db8::10]:9124'`.

## Development

Run `mise run check`. Tests require no physical light.

## Licence

GNU General Public License, version 3 only (GPL-3.0-only). See [LICENSE](LICENSE).
