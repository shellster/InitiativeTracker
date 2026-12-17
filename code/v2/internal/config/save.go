package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
)

// Save writes the configuration back as JSON in the same layout as the
// example file. Order entries are written with their fixed initiative
// numbers; inactive entities are stored with a "-" name prefix like v1.
func Save(path string, cfg *Config) error {
	var b bytes.Buffer
	b.WriteString("{\n")
	writeKV(&b, "screen_port", mustJSON(cfg.ScreenPort))
	writeKV(&b, "screen_model", mustJSON(cfg.ScreenModel))
	writeKV(&b, "screen_brightness_percentage", fmt.Sprintf("%d", cfg.ScreenBrightness))
	writeKV(&b, "currently_up_foreground_color", colorJSON(cfg.CurrentlyUpFG))
	writeKV(&b, "currently_up_background_color", colorJSON(cfg.CurrentlyUpBG))
	writeKV(&b, "default_foreground_color", colorJSON(cfg.DefaultFG))
	writeKV(&b, "default_background_color", colorJSON(cfg.DefaultBG))
	writeKV(&b, "on_deck_foreground_color", colorJSON(cfg.OnDeckFG))
	writeKV(&b, "on_deck_background_color", colorJSON(cfg.OnDeckBG))
	writeKV(&b, "enemy_foreground_color", colorPtrJSON(cfg.EnemyFG))
	writeKV(&b, "enemy_background_color", colorPtrJSON(cfg.EnemyBG))
	writeKV(&b, "player_foreground_color", colorPtrJSON(cfg.PlayerFG))
	writeKV(&b, "player_background_color", colorPtrJSON(cfg.PlayerBG))
	tieBreak := cfg.TieBreak
	if tieBreak == "" {
		tieBreak = DefaultTieBreak
	}
	writeKV(&b, "goes_first_on_tie", mustJSON(tieBreak))
	b.WriteString("    \"player_order\": ")
	b.Write(orderJSON(cfg.PlayerOrder))
	b.WriteString(",\n")
	b.WriteString("    \"enemy_order\": ")
	b.Write(orderJSON(cfg.EnemyOrder))
	b.WriteString(",\n")
	writeKV(&b, "enemy_initiative_bonus", fmt.Sprintf("%d", cfg.EnemyBonus))
	resolution := cfg.EmulatedResolution
	if resolution == "" {
		resolution = DefaultEmulatedResolution
	}
	writeKV(&b, "emulated_resolution", mustJSON(resolution))
	b.Truncate(b.Len() - 2) // drop trailing ",\n" from the last entry
	b.WriteString("\n}\n")

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func writeKV(b *bytes.Buffer, key, value string) {
	fmt.Fprintf(b, "    %s: %s,\n", mustJSON(key), value)
}

func mustJSON(v any) string {
	out, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(out)
}

func colorJSON(c Color) string {
	return fmt.Sprintf("[%d, %d, %d]", c.R, c.G, c.B)
}

func colorPtrJSON(c *Color) string {
	if c == nil {
		return "null"
	}
	return colorJSON(*c)
}

func orderJSON(entries []OrderEntry) []byte {
	var b bytes.Buffer
	b.WriteString("{\n")
	for _, e := range entries {
		name := e.PlainName()
		if e.Disabled() {
			name = "-" + name
		}
		fmt.Fprintf(&b, "        %s: %d,\n", mustJSON(name), e.Value.Int())
	}
	s := b.String()
	if s[len(s)-2:] == ",\n" {
		s = s[:len(s)-2] + "\n"
	}
	return []byte(s + "    }")
}
