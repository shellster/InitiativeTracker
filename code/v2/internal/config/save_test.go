package config

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSaveRoundTripPreservesEverything(t *testing.T) {
	path := filepath.Join(t.TempDir(), "initiative.json")
	original := `{
    "screen_port": "COM7",
    "screen_model": "LcdCommRevB",
    "screen_brightness_percentage": 80,
    "currently_up_foreground_color": [1, 2, 3],
    "currently_up_background_color": [4, 5, 6],
    "default_foreground_color": [7, 8, 9],
    "default_background_color": [10, 11, 12],
    "on_deck_foreground_color": [13, 14, 15],
    "on_deck_background_color": [16, 17, 18],
    "enemy_foreground_color": [19, 20, 21],
    "enemy_background_color": null,
    "player_order": {
        "Bob": 22,
        "-Zed": 5
    },
    "enemy_order": {
        "Goblin": [3, 18]
    },
    "enemy_initiative_bonus": 2
}`
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}

	cfg2, err := Load(path)
	if err != nil {
		t.Fatalf("reload after save: %v", err)
	}
	if cfg2.ScreenPort != "COM7" || cfg2.ScreenModel != "LcdCommRevB" || cfg2.ScreenBrightness != 80 {
		t.Fatalf("scalars changed: %+v", cfg2)
	}
	if cfg2.EnemyBonus != 2 {
		t.Fatalf("enemy bonus = %d, want 2", cfg2.EnemyBonus)
	}
	if cfg2.CurrentlyUpFG != (Color{1, 2, 3}) || cfg2.DefaultBG != (Color{10, 11, 12}) {
		t.Fatalf("colors changed: %+v", cfg2)
	}
	if cfg2.EnemyFG == nil || *cfg2.EnemyFG != (Color{19, 20, 21}) {
		t.Fatalf("enemy fg changed: %v", cfg2.EnemyFG)
	}
	if cfg2.EnemyBG != nil {
		t.Fatalf("enemy bg = %v, want nil", cfg2.EnemyBG)
	}
	if len(cfg2.PlayerOrder) != 2 || cfg2.PlayerOrder[0].Name != "Bob" || cfg2.PlayerOrder[0].Value.Int() != 22 {
		t.Fatalf("players = %v", cfg2.PlayerOrder)
	}
	if p := cfg2.PlayerOrder[1]; p.PlainName() != "Zed" || !p.Disabled() || p.Value.Int() != 5 {
		t.Fatalf("disabled player = %+v", p)
	}
	// Range values are saved as their rolled fixed number (WYSIWYG).
	lo, hi := cfg2.EnemyOrder[0].Value.Bounds()
	if lo > hi {
		lo, hi = hi, lo
	}
	if got := cfg2.EnemyOrder[0].Value.Int(); got < lo || got > hi {
		t.Fatalf("rolled enemy initiative %d out of [%d,%d]", got, lo, hi)
	}
}

func TestSaveWritesValidOrderedJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "initiative.json")
	cfg := &Config{
		ScreenPort: "AUTO", ScreenModel: "LcdCommRevA", ScreenBrightness: 100,
		CurrentlyUpFG: DefaultCurrentlyUpFG, CurrentlyUpBG: DefaultCurrentlyUpBG,
		DefaultFG: DefaultFG, DefaultBG: DefaultBG,
		OnDeckFG: DefaultOnDeckFG, OnDeckBG: DefaultOnDeckBG,
		EnemyBonus:  0,
		PlayerOrder: []OrderEntry{{Name: "Bob", Value: Fixed(2)}},
		EnemyOrder:  []OrderEntry{{Name: "-Zed", Value: Fixed(5)}},
	}
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	// The saved file must be loadable and keep entry order.
	cfg2, err := Load(path)
	if err != nil {
		t.Fatalf("saved file is not valid: %v", err)
	}
	if cfg2.PlayerOrder[0].Name != "Bob" || cfg2.EnemyOrder[0].PlainName() != "Zed" {
		t.Fatalf("entries = %v / %v", cfg2.PlayerOrder, cfg2.EnemyOrder)
	}
}

func TestParseEnemyInitiativeBonus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	os.WriteFile(path, []byte(`{
		"player_order": {}, "enemy_order": {}, "enemy_initiative_bonus": -3
	}`), 0o644)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EnemyBonus != -3 {
		t.Fatalf("bonus = %d, want -3", cfg.EnemyBonus)
	}
	// Invalid values are rejected.
	os.WriteFile(path, []byte(`{
		"player_order": {}, "enemy_order": {}, "enemy_initiative_bonus": "x"
	}`), 0o644)
	if _, err := Load(path); err == nil {
		t.Fatal("non-integer bonus should fail")
	}
}

func TestSaveRoundTripPlayerColorsAndTieBreak(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	original := `{
		"player_order": {"Bob": 2},
		"enemy_order": {},
		"player_foreground_color": [10, 200, 10],
		"player_background_color": null,
		"goes_first_on_tie": "enemies"
	}`
	os.WriteFile(path, []byte(original), 0o644)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TieBreak != "enemies" || cfg.PlayerFG == nil || *cfg.PlayerFG != (Color{10, 200, 10}) || cfg.PlayerBG != nil {
		t.Fatalf("parsed cfg = %+v", cfg)
	}
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	cfg2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg2.TieBreak != "enemies" || cfg2.PlayerFG == nil || cfg2.PlayerBG != nil {
		t.Fatalf("round trip cfg = %+v", cfg2)
	}
	// Defaults when absent.
	os.WriteFile(path, []byte(`{"player_order": {}, "enemy_order": {}}`), 0o644)
	cfg3, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg3.TieBreak != "players" || cfg3.PlayerFG != nil || cfg3.PlayerBG != nil {
		t.Fatalf("defaults cfg = %+v", cfg3)
	}
	// Invalid tie-break value is rejected.
	os.WriteFile(path, []byte(`{"player_order": {}, "enemy_order": {}, "goes_first_on_tie": "coin"}`), 0o644)
	if _, err := Load(path); err == nil {
		t.Fatal("invalid tie break should fail to load")
	}
}

func TestSaveRoundTripEmulatedResolutionAndModelAlias(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	// The legacy "LcdSimulated" model value is normalized on load.
	os.WriteFile(path, []byte(`{
		"screen_model": "LcdSimulated",
		"player_order": {}, "enemy_order": {},
		"simulated_resolution": "1024x600"
	}`), 0o644)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ScreenModel != "LcdEmulated" {
		t.Fatalf("model = %q, want the LcdEmulated normalization", cfg.ScreenModel)
	}
	if cfg.EmulatedResolution != "1024x600" {
		t.Fatalf("resolution = %q (legacy key not parsed)", cfg.EmulatedResolution)
	}
	// Saving writes the new key names.
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if !bytes.Contains(raw, []byte(`"emulated_resolution": "1024x600"`)) {
		t.Fatalf("saved file lacks emulated_resolution: %s", raw)
	}
	if bytes.Contains(raw, []byte("LcdSimulated")) {
		t.Fatalf("saved file kept the legacy model name: %s", raw)
	}
	cfg2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg2.ScreenModel != "LcdEmulated" || cfg2.EmulatedResolution != "1024x600" {
		t.Fatalf("round trip = %q / %q", cfg2.ScreenModel, cfg2.EmulatedResolution)
	}
}
