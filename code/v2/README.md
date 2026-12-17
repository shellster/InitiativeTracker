# TTRPG Initiative Tracker (v2 — Go)

This is a Go rewrite of the [v1 Python initiative tracker](../v1). It tracks
TTRPG initiative on the little USB-C status screens typically used for showing
PC hardware stats, while the DM controls everything from a web interface in
the browser.

The configuration file format matches v1 (see `initiative.json.example`),
with one addition: `enemy_initiative_bonus`.

## Advantages over v1

* Single static binary, no Python environment or dependencies to install
* Cross-platform builds (Linux, Windows, macOS) via `just`
* Fonts are embedded in the binary — no `res/` folder to carry around
* Web interface with a live preview of the LCD, player/enemy management,
  drag-and-drop reordering, surprise rounds and incapacitated entities
* Robust screen write path: image data is written in line-sized chunks that
  block until the panel drains them, recovering from serial errors instead
  of dropping data

## Install / Build

Install [Go 1.22+](https://go.dev) and [just](https://github.com/casey/just).

Build for every supported platform (Linux, Windows, macOS — both amd64 and
arm64) into `dist/`:

```
just build-all
```

Build for one platform:

```
just build linux arm64
```

Build natively and run it:

```
just run initiative.json
```

Run the tests:

```
just test
```

**macOS note:** USB serial auto-detection on macOS needs cgo (IOKit), which
cannot be cross-compiled from Linux/Windows. The `just build` darwin binaries
still work, but auto-detection (`"screen_port": "AUTO"`) will ask you to set
`screen_port` manually. Build with `just build-native` on the Mac itself for
full auto-detection. Linux and Windows builds have full auto-detection
everywhere.

## Usage

```
Usage: initiative-tracker [-h] [-port N] [config_file]

TTRPG Initiative Tracker (web interface)

positional arguments:
  config_file

options:
  -h, --help   show this help message and exit
  -port N      web interface port (default 8799)
  -no-browser  do not open the browser automatically
```

Run it, and a browser window opens automatically at
`http://localhost:8799`. The screen starts **off** (nothing is shown on the
LCD until you press **Start Display**); its status — shown, hidden or not
connected — is always visible in the header.

The page shows, top to bottom:

* The tracker display: an emulation of the LCD showing the current round
  and the initiative rows exactly as the screen shows them (enemy/player
  tags, currently-up and on-deck highlights), scrolling as the initiative
  advances. **Prev/Next** buttons move the initiative (backing up across a
  round boundary rewinds the round), and rows can be **dragged** anywhere —
  the position sticks regardless of initiative. The order is built
  automatically from the players and enemies; editing lists mid-combat
  re-sorts it while keeping the current position, round and incapacitated
  marks. **⟲ Restart Initiative** (header) rewinds to round one from the
  top; **💾 Save Config** (header) writes the state to the JSON file
* **Players** and **Enemies** boxes: everyone from the config is
  pre-populated with editable initiative numbers. Both can be added
  (enemies auto-roll d20 plus the base bonus; players default to initiative
  1), edited, or deleted. Every row has **Show** (include in the
  initiative), **💤** (incapacitated: struck through and skipped) and **❗**
  (surprise round: acts before normal initiative) toggles, and the
  **All … Surprise Round** buttons flag a whole group — flag any subset of
  players and enemies for a mixed surprise round
* **Save Config** writes the lists, the enemy bonus and all screen settings
  back to the JSON file (a dot marks unsaved changes)

A emulated screen always runs alongside real hardware (the **Sim ↗**
button opens it in its own window, titled “Initiative Tracker Screen”), so
the tracker can be used without the LCD in view. Set the display type to
**Emulated Only** (⚙ settings) to skip real hardware entirely; the
settings dialog also covers the port, brightness and every row color.

`Ctrl+C` (twice if a screen draw is in flight) turns the screen off and
exits.

## Configuration

See `initiative.json.example` and the [v1 README](../v1/README.md) for the
full option reference — every v1 option is supported:

* `screen_port` (default `"AUTO"`), `screen_model` (default `"LcdCommRevA"`:
  also `LcdCommRevB`, `LcdCommRevC`, `LcdCommRevD`, `LcdEmulated`),
  `screen_brightness_percentage` (default `100`)
* `player_order` / `enemy_order`: names mapped to a fixed initiative number
  or an inclusive `[min, max]` range that is rolled when the app starts
  (enemies add `enemy_initiative_bonus` to range rolls). Prefix a name with
  `-` to disable it. Players win initiative ties; enemies can be given
  distinct colors via `enemy_foreground_color` / `enemy_background_color`
* Row colors: `default_*`, `currently_up_*`, `on_deck_*`, `enemy_*`
  foreground/background pairs as `[r, g, b]`
* `enemy_initiative_bonus` (default `0`): added to every random enemy
  initiative roll — auto-rolled new enemies and range values rolled at
  startup. Manually entered numbers are never modified

Saving from the web interface writes fixed numbers (range entries keep
their last rolled value) and disabled names with the `-` prefix, so the
file stays valid v1 config.

## Screen support

The serial protocols are ported from
[turing-smart-screen-python](https://github.com/mathoudebine/turing-smart-screen-python)
by Matthieu Houdebine and contributors (GPL-3.0). Supported hardware and
known quirks (color glitches on some RevA screens, per-revision differences)
are documented there and in the v1 README.

## License

GPL-3.0 (see `LICENSE`) — inherited from the turing-smart-screen-python
library the screen drivers are derived from. The bundled Roboto Mono fonts
are Apache-2.0 licensed.
