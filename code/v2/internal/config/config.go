// Package config loads the initiative tracker JSON configuration.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Color is an RGB color with 8-bit components, mirroring the [r, g, b] arrays
// used by the v1 Python configuration.
type Color struct {
	R, G, B uint8
}

// Value is an initiative value: either a fixed number or an inclusive [lo, hi]
// range that is rolled at runtime.
type Value struct {
	num     int
	isRange bool
	lo, hi  int
}

// Fixed returns a fixed initiative value.
func Fixed(n int) Value { return Value{num: n} }

// Range returns a range initiative value.
func Range(lo, hi int) Value { return Value{isRange: true, lo: lo, hi: hi} }

// IsRange reports whether the value is a range rather than a fixed number.
func (v Value) IsRange() bool { return v.isRange }

// Int returns the fixed number (only valid when IsRange is false).
func (v Value) Int() int { return v.num }

// Bounds returns the inclusive range (only valid when IsRange is true).
func (v Value) Bounds() (lo, hi int) { return v.lo, v.hi }

// OrderEntry is a single named player or enemy entry from the configuration.
// Entries preserve the order in which they appear in the JSON file.
type OrderEntry struct {
	Name  string
	Value Value
}

// Disabled reports whether the entry is disabled by a "-" name prefix (v1
// convention: keep the entity in the file but skip it in the initiative).
func (e OrderEntry) Disabled() bool {
	return strings.HasPrefix(e.Name, "-")
}

// PlainName returns the entry name without the "-" disable prefix.
func (e OrderEntry) PlainName() string {
	return strings.TrimPrefix(e.Name, "-")
}

// Config is the parsed tracker configuration with defaults applied.
type Config struct {
	ScreenPort       string
	ScreenModel      string
	ScreenBrightness int

	CurrentlyUpFG Color
	CurrentlyUpBG Color
	DefaultFG     Color
	DefaultBG     Color
	OnDeckFG      Color
	OnDeckBG      Color
	EnemyFG       *Color
	EnemyBG       *Color
	PlayerFG      *Color
	PlayerBG      *Color

	// TieBreak decides who acts first when a player and an enemy share an
	// initiative: "players", "enemies" or "random" (rolled when the
	// initiative is built).
	TieBreak string

	// EnemyBonus is added to every randomly-rolled enemy initiative
	// (auto-rolled new enemies and range values rolled at load time).
	EnemyBonus int

	// EmulatedResolution is the landscape resolution of the emulated
	// screen: "match" to mirror the real screen, or "WxH" like "800x480".
	EmulatedResolution string

	PlayerOrder []OrderEntry
	EnemyOrder  []OrderEntry
}

// IsEnemy reports whether name appears in the enemy_order section.
func (c *Config) IsEnemy(name string) bool {
	for _, e := range c.EnemyOrder {
		if e.Name == name {
			return true
		}
	}
	return false
}

// Defaults mirroring v1/tracker.py.
const (
	DefaultScreenPort         = "AUTO"
	DefaultScreenModel        = "LcdCommRevA"
	DefaultEmulatedResolution = "match"
	DefaultTieBreak           = "players"
)

var (
	DefaultCurrentlyUpFG = Color{0, 9, 148}
	DefaultCurrentlyUpBG = Color{255, 255, 255}
	DefaultFG            = Color{0, 9, 148}
	DefaultBG            = Color{0, 0, 0}
	DefaultOnDeckFG      = Color{0, 9, 148}
	DefaultOnDeckBG      = Color{229, 194, 157}
)

// Load reads and validates the configuration file, applying defaults.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("cannot open config file %s: %w", path, err)
	}
	defer f.Close()

	cfg := &Config{
		ScreenPort:         DefaultScreenPort,
		ScreenModel:        DefaultScreenModel,
		ScreenBrightness:   100,
		EmulatedResolution: DefaultEmulatedResolution,
		TieBreak:           DefaultTieBreak,
		CurrentlyUpFG:      DefaultCurrentlyUpFG,
		CurrentlyUpBG:      DefaultCurrentlyUpBG,
		DefaultFG:          DefaultFG,
		DefaultBG:          DefaultBG,
		OnDeckFG:           DefaultOnDeckFG,
		OnDeckBG:           DefaultOnDeckBG,
	}

	dec := json.NewDecoder(f)
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, fmt.Errorf("%s: expected JSON object", path)
	}

	havePlayers, haveEnemies := false, false
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		key, ok := tok.(string)
		if !ok {
			return nil, fmt.Errorf("%s: unexpected token in config", path)
		}
		switch key {
		case "player_order":
			cfg.PlayerOrder, err = decodeOrder(dec)
			havePlayers = true
		case "enemy_order":
			cfg.EnemyOrder, err = decodeOrder(dec)
			haveEnemies = true
		default:
			err = applyScalar(cfg, key, dec)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	if _, err := dec.Token(); err != nil { // consume closing '}'
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	if !havePlayers {
		return nil, errors.New("config is missing player_order")
	}
	if !haveEnemies {
		return nil, errors.New("config is missing enemy_order")
	}
	if cfg.ScreenBrightness < 0 || cfg.ScreenBrightness > 100 {
		return nil, fmt.Errorf("screen_brightness_percentage must be 0-100, got %d", cfg.ScreenBrightness)
	}
	return cfg, nil
}
