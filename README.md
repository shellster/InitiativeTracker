# TTRPG Initiative Tracker

This project allows TTRPG initiative tracking via the small USB-C screens typically used for displaying PC hardware stats. The DM controls everything from a web interface in the browser, while the physical screen shows the current initiative to the players.

![Initiative Tracker in Holder](screenshots/holder.jpg "Initiative Tracker in Holder")

## Repository Layout

| Folder | Status | Description |
|---|---|---|
| [code/v2/](code/v2/) | **Current** | The Go rewrite: a single static binary with a full web interface |
| [code/v1/](code/v1/) | Legacy | The original Python implementation (console-driven, no web UI) |
| [3d_models/](3d_models/) | Assets | 3D printable screen holders (STL files and assembly photos) |

**v2 is the actively developed version.** v1 is kept for reference — its
[README](code/v1/README.md) documents the original configuration options (all of
which v2 supports) and the screen compatibility notes. New features land in
v2 only.

## Why the Rewrite?

v2 replaces the Python environment with a single static binary and moves the
DM's controls from the console to the browser:

* Single static binary, no Python environment or dependencies to install
* Cross-platform builds (Linux, Windows, macOS — both amd64 and arm64)
* Fonts are embedded in the binary — no `res/` folder to carry around
* A web interface with a live view of the LCD, player/enemy management,
  drag-and-drop reordering, per-entity surprise rounds, incapacitated
  entities, tie-break rules, and configurable row colors
* A emulated screen always runs alongside the real hardware, so the
  tracker works even without the LCD in view
* Robust screen write path: image data is written in line-sized chunks that
  block until the panel drains them, recovering from serial errors instead
  of dropping data

## The Web Interface

![Web Interface](screenshots/web-interface.png "The Initiative Tracker web interface")

Run the binary and a browser window opens automatically. The page shows:

* **The tracker display** — the initiative order exactly as the LCD shows
  it (enemy/player tags, currently-up and on-deck highlights), rotated so
  the current turn is always at the top and scrolling as the initiative
  advances. **Prev/Next** buttons move the initiative (backing up across a
  round boundary rewinds the round). Rows can be **dragged** anywhere —
  rows visually part to show the drop position, and the position sticks
  regardless of initiative. The ⟳ **Refresh Order** button re-sorts by
  initiative, and ⟲ **Restart Initiative** rewinds the encounter to round
  one.
* **Players and Enemies boxes** — everyone from the config is
  pre-populated with editable initiative numbers. New entries are added
  from the panel at the bottom of each box (enemies auto-roll d20 plus the
  base bonus; players default to initiative 1). Every row has **Show**
  (include in the initiative), **💤** (incapacitated: struck through and
  skipped while set) and **❗** (surprise round) toggles — the ❗ header
  button flags a whole group at once, or flag any mix of individual
  players and enemies for a mixed surprise round.
* **💾 Save Config** — writes the lists, the enemy bonus and all display
  settings back to the JSON config file (a dot marks unsaved changes).

The screen status is always visible: a green/red bubble shows whether the
display is on, and a gold spinner appears whenever the hardware screen is
redrawing (real LCDs take a few seconds per refresh).

### Surprise Rounds

![Surprise Round](screenshots/surprise-round.png "A surprise round in progress")

Flag any subset of players and/or enemies with the ❗ toggle and they get a
free round — in initiative order — before the normal initiative starts.
The round is marked as "Surprise Round" and only the flagged entities are
shown until the round is consumed, after which the flags clear themselves
and normal initiative resumes from the top. A **Goes first on tie**
setting (players / enemies / random) decides who acts first when a player
and an enemy share an initiative.

### The Emulated Screen

![Emulated Screen](screenshots/emulated-screen.png "The emulated screen window")

A emulated screen always runs alongside real hardware — the screen icon
button opens it in its own window, showing exactly what the LCD draws.
Set the display type to **Emulated Only** to skip real hardware entirely.
The emulated resolution is configurable to match your real screen or try
others.

### Display Settings

![Display Settings](screenshots/display-settings.png "The display settings dialog")

The ⚙ settings dialog covers the display type (Rev A/B/C/D or emulated),
the serial port, brightness, the emulated screen resolution, and every
row color — currently up, on deck, default, enemy and player rows.

## Quick Start

Install [Go 1.22+](https://go.dev) and [just](https://github.com/casey/just),
then run:

```
just run initiative.json
```

Or build a release binary for your platform:

```
just build linux arm64      # or: just build-all for every platform
```

The web interface opens at `http://localhost:8799` (port configurable via
`-port N`; `-no-browser` disables auto-open).

```
Usage: initiative-tracker [-h] [-port N] [config_file]

positional arguments:
  config_file

options:
  -h, --help   show this help message and exit
  -port N      web interface port (default 8799)
  -no-browser  do not open the browser automatically
```

The screen starts **off** — nothing is shown on the LCD until you press
**Start Display**. `Ctrl+C` (twice if a screen draw is in flight) turns
the screen off and exits.

## Configuration

See [code/v2/initiative.json.example](code/v2/initiative.json.example) — the format
matches v1, with these additions:

* `enemy_initiative_bonus` (default `0`): added to every random enemy
  initiative roll (auto-rolled new enemies and range values rolled at
  startup)
* `player_foreground_color` / `player_background_color`: optional color
  overrides for player rows, mirroring the enemy row colors
* `goes_first_on_tie` (default `"players"`): `"players"`, `"enemies"` or
  `"random"` (re-rolled each time the initiative is built)
* `emulated_resolution` (default `"match"`): the emulated screen's
  resolution — `"match"` mirrors the real screen, or a fixed `"WxH"`

The [v1 README](code/v1/README.md) documents the original options (screen
model/port, brightness, row colors, player/enemy orders with ranges and
the `-` disable prefix) — all supported by v2. Saving from the web
interface writes back valid v1-compatible JSON.

## Screen Support

The serial protocols are ported from
[turing-smart-screen-python](https://github.com/mathoudebine/turing-smart-screen-python)
by Matthieu Houdebine and contributors (GPL-3.0). Known quirks (color
glitches on some RevA screens, per-revision differences) are documented
there and in the v1 README.

The following screens are currently supported:

| Model | `screen_model` | Hardware |
|---|---|---|
| Rev A | `LcdCommRevA` | Turing Smart Screen 3.5" and UsbMonitor screens (3.5", 5", 7") |
| Rev B | `LcdCommRevB` | XuanFang 3.5" (rev. B and flagship) |
| Rev C | `LcdCommRevC` | Turing Smart Screen 5" |
| Rev D | `LcdCommRevD` | Kipye Qiye Smart Display 3.5" |
| Emulated | `LcdEmulated` | Software-only emulated screen (no hardware) |

Pull requests for additional screen support are welcome and appreciated.
If a new revision becomes available in the upstream
turing-smart-screen-python library, the driver can be ported into
`code/v2/internal/lcd/` and added to the model list in
`code/v2/internal/lcd/new.go`.

**macOS note:** USB serial auto-detection on macOS needs cgo (IOKit),
which cannot be cross-compiled from Linux/Windows. Build with `just
build-native` on the Mac itself for full auto-detection. Linux and
Windows builds have full auto-detection everywhere.

## 3D Printed Case

The [3d_models folder](3d_models) contains 3D printable holders for your
screen that will clip to the back of a DM screen — STL files for the holder
and the clips, plus assembly photos. Print, clip the screen in, and hang it
over your DM screen.

## License

GPL-3.0 (see [code/v2/LICENSE](code/v2/LICENSE)) — inherited from the
turing-smart-screen-python library the screen drivers are derived from.
The bundled Roboto Mono fonts are Apache-2.0 licensed.
