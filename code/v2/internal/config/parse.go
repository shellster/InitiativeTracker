package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// decodeOrder reads an ordered {name: value} object. Values are either a
// number or a two-element [min, max] inclusive range. Key order is preserved
// (as in Python's json.load into a dict).
func decodeOrder(dec *json.Decoder) ([]OrderEntry, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("expected an object")
	}

	var entries []OrderEntry
	seen := map[string]int{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		name, ok := tok.(string)
		if !ok {
			return nil, errors.New("expected a name key")
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		val, err := decodeValue(raw)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", name, err)
		}
		if idx, dup := seen[name]; dup {
			entries[idx].Value = val // duplicate keys: last one wins, like Python
			continue
		}
		seen[name] = len(entries)
		entries = append(entries, OrderEntry{Name: name, Value: val})
	}
	if _, err := dec.Token(); err != nil { // consume closing '}'
		return nil, err
	}
	return entries, nil
}

func decodeValue(raw json.RawMessage) (Value, error) {
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "[") {
		var pair [2]int
		if err := json.Unmarshal(raw, &pair); err != nil {
			var f [2]float64
			if err2 := json.Unmarshal(raw, &f); err2 != nil {
				return Value{}, errors.New("range must be [min, max]")
			}
			pair = [2]int{int(f[0]), int(f[1])}
		}
		if pair[0] > pair[1] {
			return Value{}, fmt.Errorf("invalid range [%d, %d]: min is greater than max", pair[0], pair[1])
		}
		return Range(pair[0], pair[1]), nil
	}
	var n int
	if err := json.Unmarshal(raw, &n); err != nil {
		var f float64
		if err2 := json.Unmarshal(raw, &f); err2 != nil {
			return Value{}, errors.New("value must be a number or [min, max] range")
		}
		if f != float64(int(f)) {
			return Value{}, fmt.Errorf("value %v is not an integer", f)
		}
		n = int(f)
	}
	return Fixed(n), nil
}

// applyScalar decodes the non-order keys of the configuration.
func applyScalar(cfg *Config, key string, dec *json.Decoder) error {
	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	switch key {
	case "screen_port":
		return json.Unmarshal(raw, &cfg.ScreenPort)
	case "screen_model":
		if err := json.Unmarshal(raw, &cfg.ScreenModel); err != nil {
			return fmt.Errorf("screen_model must be a string")
		}
		if cfg.ScreenModel == "LcdSimulated" {
			cfg.ScreenModel = "LcdEmulated" // legacy alias
		}
		return nil
	case "screen_brightness_percentage":
		var n int
		if err := json.Unmarshal(raw, &n); err != nil {
			return fmt.Errorf("screen_brightness_percentage must be an integer")
		}
		cfg.ScreenBrightness = n
	case "currently_up_foreground_color":
		return decodeColor(raw, &cfg.CurrentlyUpFG)
	case "currently_up_background_color":
		return decodeColor(raw, &cfg.CurrentlyUpBG)
	case "default_foreground_color":
		return decodeColor(raw, &cfg.DefaultFG)
	case "default_background_color":
		return decodeColor(raw, &cfg.DefaultBG)
	case "on_deck_foreground_color":
		return decodeColor(raw, &cfg.OnDeckFG)
	case "on_deck_background_color":
		return decodeColor(raw, &cfg.OnDeckBG)
	case "enemy_foreground_color":
		return decodeColorPtr(raw, &cfg.EnemyFG)
	case "enemy_background_color":
		return decodeColorPtr(raw, &cfg.EnemyBG)
	case "player_foreground_color":
		return decodeColorPtr(raw, &cfg.PlayerFG)
	case "player_background_color":
		return decodeColorPtr(raw, &cfg.PlayerBG)
	case "goes_first_on_tie":
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return fmt.Errorf("goes_first_on_tie must be a string")
		}
		switch s {
		case "players", "enemies", "random":
			cfg.TieBreak = s
		default:
			return fmt.Errorf("goes_first_on_tie must be players, enemies or random")
		}
	case "emulated_resolution", "simulated_resolution":
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return fmt.Errorf("emulated_resolution must be a string")
		}
		cfg.EmulatedResolution = s
	case "enemy_initiative_bonus":
		var n int
		if err := json.Unmarshal(raw, &n); err != nil {
			return fmt.Errorf("enemy_initiative_bonus must be an integer")
		}
		cfg.EnemyBonus = n
	}
	return nil // unknown keys are ignored, like Python
}

func decodeColor(raw json.RawMessage, dst *Color) error {
	var c []float64
	if err := json.Unmarshal(raw, &c); err != nil {
		return errors.New("color must be [red, green, blue]")
	}
	if len(c) != 3 {
		return errors.New("color must have exactly three components")
	}
	for _, v := range c {
		if v < 0 || v > 255 || v != float64(int(v)) {
			return fmt.Errorf("color component %v is invalid (must be an integer 0-255)", v)
		}
	}
	*dst = Color{R: uint8(c[0]), G: uint8(c[1]), B: uint8(c[2])}
	return nil
}

func decodeColorPtr(raw json.RawMessage, dst **Color) error {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "null" {
		*dst = nil
		return nil
	}
	var c Color
	if err := decodeColor(raw, &c); err != nil {
		return err
	}
	*dst = &c
	return nil
}
