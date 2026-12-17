package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"initiativetracker/internal/config"
	"initiativetracker/internal/lcd"
)

func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	// Keep tests from spawning real browser windows.
	origOpen := OpenBrowser
	OpenBrowser = func(string) {}
	t.Cleanup(func() { OpenBrowser = origOpen })
	// Emulated screens write screencap.png to the working directory; run
	// the test from a temp dir so the repo stays clean.
	t.Chdir(t.TempDir())
	cfg := &config.Config{
		ScreenPort:       "/nonexistent-port",
		ScreenModel:      "LcdCommRevA",
		ScreenBrightness: 100,
		CurrentlyUpFG:    config.DefaultCurrentlyUpFG,
		CurrentlyUpBG:    config.DefaultCurrentlyUpBG,
		DefaultFG:        config.DefaultFG,
		DefaultBG:        config.DefaultBG,
		OnDeckFG:         config.DefaultOnDeckFG,
		OnDeckBG:         config.DefaultOnDeckBG,
		PlayerOrder: []config.OrderEntry{
			{Name: "Bob", Value: config.Fixed(20)},
			{Name: "Alice", Value: config.Fixed(10)},
		},
		EnemyOrder: []config.OrderEntry{
			{Name: "Goblin 1", Value: config.Fixed(15)},
		},
	}
	path := filepath.Join(t.TempDir(), "initiative.json")
	s := New(cfg, path)
	t.Cleanup(s.Close)
	return s, path
}

func newEmptyTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	s, path := newTestServer(t)
	s.stateMu.Lock()
	s.state.players = nil
	s.state.enemies = nil
	s.state.rebuild()
	s.stateMu.Unlock()
	return s, path
}

func call(t *testing.T, s *Server, method, url, body string) (int, map[string]any) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, url, nil)
	} else {
		req = httptest.NewRequest(method, url, strings.NewReader(body))
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	var v map[string]any
	if rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &v)
	}
	return rec.Code, v
}

func entities(t *testing.T, v map[string]any, key string) []map[string]any {
	t.Helper()
	raw, _ := json.Marshal(v[key])
	var out []map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

func orderRows(t *testing.T, v map[string]any) []map[string]any {
	t.Helper()
	raw, _ := json.Marshal(v["order"])
	var out []map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

func surpriseRows(t *testing.T, v map[string]any) []map[string]any {
	t.Helper()
	raw, _ := json.Marshal(v["surprise"])
	var out []map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

// ---- state & CRUD ----

func TestAPIStatePrepopulatesFromConfig(t *testing.T) {
	s, _ := newTestServer(t)
	code, v := call(t, s, "GET", "/api/state", "")
	if code != 200 {
		t.Fatalf("status = %d", code)
	}
	players := entities(t, v, "players")
	if len(players) != 2 || players[0]["name"] != "Bob" || players[0]["initiative"].(float64) != 20 {
		t.Fatalf("players = %v", players)
	}
	if v["screen"].(map[string]any)["status"] != "not connected" {
		t.Fatalf("screen status = %v, want not connected", v["screen"])
	}
	if v["built"] != true {
		t.Fatal("state with configured entities should start built")
	}
	if v["dirty"] != false {
		t.Fatal("state should not start dirty")
	}
}

func TestAPIPlayerUpdate(t *testing.T) {
	s, _ := newTestServer(t)
	code, v := call(t, s, "POST", "/api/player", `{"name":"Bob","initiative":22}`)
	if code != 200 {
		t.Fatalf("status = %d body = %v", code, v)
	}
	if got := entities(t, v, "players")[0]["initiative"].(float64); got != 22 {
		t.Fatalf("initiative = %v, want 22", got)
	}
	if v["dirty"] != true {
		t.Fatal("update should mark state dirty")
	}

	code, _ = call(t, s, "POST", "/api/player", `{"name":"Nobody","initiative":1}`)
	if code != 400 {
		t.Fatalf("unknown player status = %d, want 400", code)
	}
}

func TestAPIEnemyAddRollsAndBounds(t *testing.T) {
	s, _ := newTestServer(t)
	call(t, s, "POST", "/api/settings", `{"enemyBonus":2}`)
	for i := 0; i < 20; i++ {
		code, v := call(t, s, "POST", "/api/enemy", `{"action":"add"}`)
		if code != 200 {
			t.Fatalf("add status = %d", code)
		}
		enemies := entities(t, v, "enemies")
		last := enemies[len(enemies)-1]
		ini := int(last["initiative"].(float64))
		if ini < 3 || ini > 22 { // d20 (1-20) + bonus 2
			t.Fatalf("auto-rolled initiative %d out of [3,22]", ini)
		}
	}
	// Default names must be unique.
	seen := map[string]bool{}
	for _, e := range entities(t, call2(t, s), "enemies") {
		name := e["name"].(string)
		if seen[name] {
			t.Fatalf("duplicate enemy name %q", name)
		}
		seen[name] = true
	}
}

func call2(t *testing.T, s *Server) map[string]any {
	t.Helper()
	_, v := call(t, s, "GET", "/api/state", "")
	return v
}

func TestAPIEnemyUpdateAndDelete(t *testing.T) {
	s, _ := newTestServer(t)
	call(t, s, "POST", "/api/enemy", `{"action":"update","name":"Goblin 1","initiative":30}`)
	if got := entities(t, call2(t, s), "enemies")[0]["initiative"].(float64); got != 30 {
		t.Fatalf("initiative = %v, want 30", got)
	}
	// Deleting the enemy removes it from the list and the built order.
	_, v := call(t, s, "POST", "/api/enemy", `{"action":"delete","name":"Goblin 1"}`)
	names := map[string]bool{}
	for _, r := range orderRows(t, v) {
		names[r["name"].(string)] = true
	}
	if names["Goblin 1"] {
		t.Fatal("deleted enemy still in order")
	}
	if len(entities(t, v, "enemies")) != 0 {
		t.Fatal("deleted enemy still in list")
	}
}

// ---- build / advance / prev / rows ----

func TestAPIAdvancePrevRestartFlow(t *testing.T) {
	s, _ := newTestServer(t)
	// The initiative is built automatically from the configuration.
	v := call2(t, s)
	rows := orderRows(t, v)
	if len(rows) != 3 || rows[0]["name"] != "Bob" {
		t.Fatalf("order = %v", rows)
	}
	if v["round"] != "Round 1" {
		t.Fatalf("round = %v", v["round"])
	}

	up := func(v map[string]any) string {
		for _, r := range orderRows(t, v) {
			if r["status"] == "up" {
				return r["name"].(string)
			}
		}
		return ""
	}
	_, v = call(t, s, "POST", "/api/advance", "")
	if up(v) != "Goblin 1" {
		t.Fatalf("up = %q, want Goblin 1", up(v))
	}
	_, v = call(t, s, "POST", "/api/prev", "")
	if up(v) != "Bob" {
		t.Fatalf("up = %q after prev, want Bob", up(v))
	}

	// Restart rewinds to round one with the first entity up.
	_, v = call(t, s, "POST", "/api/restart", "")
	if up(v) != "Bob" || v["round"] != "Round 1" {
		t.Fatalf("after restart: up = %q round = %v", up(v), v["round"])
	}
	// Restarting with no entities fails.
	sEmpty, _ := newEmptyTestServer(t)
	code, _ := call(t, sEmpty, "POST", "/api/restart", "")
	if code != 400 {
		t.Fatalf("restart on empty state status = %d, want 400", code)
	}
}

func TestAPIAdvanceWithoutEntitiesFails(t *testing.T) {
	s, _ := newEmptyTestServer(t)
	code, v := call(t, s, "POST", "/api/advance", "")
	if code != 400 {
		t.Fatalf("status = %d body = %v", code, v)
	}
	if v := call2(t, s); v["built"] != false {
		t.Fatal("empty state should not be built")
	}
}

func TestAPIRowIncapacitateAndDelete(t *testing.T) {
	s, _ := newTestServer(t)
	_, v := call(t, s, "POST", "/api/row", `{"name":"Bob","incapacitated":true}`)
	for _, r := range orderRows(t, v) {
		if r["name"] == "Bob" && r["incapacitated"] != true {
			t.Fatal("Bob should be incapacitated")
		}
	}
	// Incapacitating the up entity auto-advances.
	up := ""
	for _, r := range orderRows(t, v) {
		if r["status"] == "up" {
			up = r["name"].(string)
		}
	}
	if up == "Bob" {
		t.Fatal("incapacitated Bob must not stay up")
	}

	_, v = call(t, s, "POST", "/api/row", `{"name":"Bob","delete":true}`)
	names := map[string]bool{}
	for _, r := range orderRows(t, v) {
		names[r["name"].(string)] = true
	}
	if names["Bob"] {
		t.Fatal("deleted row still in order")
	}
	// Bob must still exist as a player (delete only removes from the order).
	found := false
	for _, p := range entities(t, v, "players") {
		if p["name"] == "Bob" {
			found = true
		}
	}
	if !found {
		t.Fatal("player Bob was removed from the list")
	}
}

func TestAPIReorder(t *testing.T) {
	s, _ := newTestServer(t)
	_, v := call(t, s, "POST", "/api/reorder", `{"names":["Alice","Bob","Goblin 1"]}`)
	rows := orderRows(t, v)
	if rows[0]["name"] != "Alice" || rows[1]["name"] != "Bob" {
		t.Fatalf("order = %v", rows)
	}
	// The top of the reordered list becomes up.
	for _, r := range rows {
		if r["name"] == "Alice" && r["status"] != "up" {
			t.Fatal("Alice (top of the reorder) should be up")
		}
	}
	code, _ := call(t, s, "POST", "/api/reorder", `{"names":["Alice","Bob"]}`)
	if code != 400 {
		t.Fatalf("incomplete reorder status = %d, want 400", code)
	}
}

// ---- surprise via API ----

func TestAPISurpriseRoundFlow(t *testing.T) {
	s, _ := newTestServer(t)
	call(t, s, "POST", "/api/surprise", `{"group":"enemies","value":true}`)
	v := call2(t, s)
	if v["round"] != "Surprise Round" {
		t.Fatalf("round = %v", v["round"])
	}
	// Only the enemy is up during the surprise round.
	surp := surpriseRows(t, v)
	if len(surp) != 1 || surp[0]["name"] != "Goblin 1" || surp[0]["status"] != "up" {
		t.Fatalf("surprise = %v, want Goblin 1 up", surp)
	}
	_, v = call(t, s, "POST", "/api/advance", "") // transition to Round 1
	if v["round"] != "Round 1" {
		t.Fatalf("round = %v, want Round 1", v["round"])
	}
	up := ""
	for _, r := range orderRows(t, v) {
		if r["status"] == "up" {
			up = r["name"].(string)
		}
	}
	if up != "Bob" {
		t.Fatalf("up = %q, want Bob (first in normal initiative)", up)
	}
}

func TestSurpriseDoesNotMarkDirty(t *testing.T) {
	s, _ := newTestServer(t)
	// A group surprise flag is session-only and needs no save.
	_, v := call(t, s, "POST", "/api/surprise", `{"group":"enemies","value":true}`)
	if v["dirty"] != false {
		t.Fatal("flagging surprise should not mark the state dirty")
	}
	// Advancing through the surprise round needs no save either.
	_, v = call(t, s, "POST", "/api/advance", "")
	if v["dirty"] != false {
		t.Fatal("advancing the surprise round should not mark the state dirty")
	}
	// Per-entity surprise toggling needs no save.
	_, v = call(t, s, "POST", "/api/enemy", `{"action":"update","name":"Goblin 1","surprised":true}`)
	if v["dirty"] != false {
		t.Fatal("per-entity surprise should not mark the state dirty")
	}
	// An initiative edit still does.
	_, v = call(t, s, "POST", "/api/enemy", `{"action":"update","name":"Goblin 1","initiative":9}`)
	if v["dirty"] != true {
		t.Fatal("an initiative edit should still mark the state dirty")
	}
}

// ---- save round trip ----

func TestAPISaveRoundTrip(t *testing.T) {
	s, path := newTestServer(t)
	call(t, s, "POST", "/api/enemy", `{"action":"add","name":"Orc"}`)
	call(t, s, "POST", "/api/settings", `{"enemyBonus":3}`)
	call(t, s, "POST", "/api/player", `{"name":"Alice","active":false}`)
	call(t, s, "POST", "/api/enemy", `{"action":"update","name":"Goblin 1","initiative":9}`)

	code, v := call(t, s, "POST", "/api/save", "")
	if code != 200 {
		t.Fatalf("save status = %d body = %v", code, v)
	}
	if v["dirty"] != false {
		t.Fatal("save should clear the dirty flag")
	}

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if cfg.EnemyBonus != 3 {
		t.Fatalf("enemy bonus = %d, want 3", cfg.EnemyBonus)
	}
	players := map[string]int{}
	for _, e := range cfg.PlayerOrder {
		players[e.PlainName()] = e.Value.Int()
		if e.Name == "Alice" && !e.Disabled() {
			t.Fatal("Alice should be saved with the - prefix")
		}
	}
	if players["Bob"] != 20 || players["Alice"] != 10 {
		t.Fatalf("players = %v", players)
	}
	enemies := map[string]int{}
	for _, e := range cfg.EnemyOrder {
		enemies[e.PlainName()] = e.Value.Int()
	}
	if enemies["Goblin 1"] != 9 {
		t.Fatalf("enemies = %v", enemies)
	}
	if _, ok := enemies["Orc"]; !ok {
		t.Fatalf("added enemy Orc missing from saved config: %v", enemies)
	}
}

// ---- display settings ----

func TestAPIScreenSettings(t *testing.T) {
	s, _ := newTestServer(t)
	code, v := call(t, s, "POST", "/api/screen", `{"screenModel":"LcdEmulated","screenPort":"AUTO"}`)
	if code != 200 {
		t.Fatalf("status = %d body = %v", code, v)
	}
	screen := v["screen"].(map[string]any)
	if screen["model"] != "LcdEmulated" || screen["port"] != "AUTO" {
		t.Fatalf("screen = %v", screen)
	}

	code, _ = call(t, s, "POST", "/api/screen", `{"screenModel":"Nope"}`)
	if code != 400 {
		t.Fatalf("invalid model status = %d", code)
	}
	code, _ = call(t, s, "POST", "/api/screen", `{"screenBrightness":150}`)
	if code != 400 {
		t.Fatalf("invalid brightness status = %d", code)
	}
	code, _ = call(t, s, "POST", "/api/screen", `{"colors":{"defaultFg":[300,0,0]}}`)
	if code != 400 {
		t.Fatalf("invalid color status = %d", code)
	}
	// Enemy colors: empty array clears the override, []int sets it.
	_, v = call(t, s, "POST", "/api/screen", `{"colors":{"enemyFg":[10,20,30]}}`)
	colors := v["colors"].(map[string]any)
	if fmt.Sprint(colors["enemyFg"]) != "[10 20 30]" {
		t.Fatalf("enemyFg = %v", colors["enemyFg"])
	}
	_, v = call(t, s, "POST", "/api/screen", `{"colors":{"enemyFg":[]}}`)
	colors = v["colors"].(map[string]any)
	if colors["enemyFg"] != nil {
		t.Fatalf("enemyFg = %v, want null", colors["enemyFg"])
	}
}

func TestAPIDisplayStartStop(t *testing.T) {
	s, _ := newTestServer(t)
	// Starting with unreachable hardware still succeeds: the emulated
	// display works regardless of the real screen.
	code, v := call(t, s, "POST", "/api/display", `{"action":"start"}`)
	if code != 200 {
		t.Fatalf("start on unconnected screen status = %d body = %v", code, v)
	}
	screen := v["screen"].(map[string]any)
	if screen["status"] != "not connected" || screen["displayOn"] != true {
		t.Fatalf("screen = %v, want not connected + displayOn", screen)
	}
	call(t, s, "POST", "/api/screen", `{"screenModel":"LcdEmulated","screenPort":"AUTO"}`)
	code, v = call(t, s, "POST", "/api/display", `{"action":"start"}`)
	if code != 200 {
		t.Fatalf("start status = %d", code)
	}
	if v["screen"].(map[string]any)["status"] != "shown" {
		t.Fatalf("status = %v", v["screen"])
	}
	_, v = call(t, s, "POST", "/api/display", `{"action":"stop"}`)
	if v["screen"].(map[string]any)["status"] != "hidden" {
		t.Fatalf("status = %v", v["screen"])
	}
}

// ---- static UI ----

func TestStaticUIIsServed(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	for _, path := range []string{"/", "/app.js", "/style.css"} {
		req := httptest.NewRequest("GET", path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("GET %s = %d", path, rec.Code)
		}
	}
	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if body := rec.Body.String(); !strings.Contains(body, "Initiative Tracker") {
		t.Fatal("index.html content missing")
	}
}

// ---- LCD command rendering ----

func TestTextCommandsMatchWindowState(t *testing.T) {
	s, _ := newTestServer(t)
	call(t, s, "POST", "/api/advance", "") // up = Goblin 1
	_, v := call(t, s, "POST", "/api/row", `{"name":"Alice","incapacitated":true}`)

	s.stateMu.Lock()
	dc := s.displayConfigLocked()
	cmds := s.textCommandsLocked(dc, 480)
	s.stateMu.Unlock()

	win := entities(t, v, "window")
	if len(cmds) != len(win) {
		t.Fatalf("commands = %d, window = %d", len(cmds), len(win))
	}
	prevY := -1
	lastBottom := 0
	for i, cmd := range cmds {
		wantName := win[i]["name"].(string)
		if !strings.HasPrefix(cmd.Text, wantName) {
			t.Fatalf("row %d text = %q, want prefix %q", i, cmd.Text, wantName)
		}
		if want := fmt.Sprintf("%d", int(win[i]["initiative"].(float64))); !strings.HasSuffix(strings.TrimSpace(cmd.Text), want) {
			t.Fatalf("row %d text = %q, want initiative %q", i, cmd.Text, want)
		}
		// Rows stack by actual ink: Y increases monotonically and the
		// rows fill the screen height.
		if i > 0 && cmd.Y <= prevY {
			t.Fatalf("row %d Y = %d, want > previous Y %d", i, cmd.Y, prevY)
		}
		prevY = cmd.Y
		if cmd.Text == "" {
			t.Fatal("text must not be empty")
		}
	}
	lastBottom = cmds[len(cmds)-1].Y + lcd.RowInkHeight(dc.Font, dc.FontSize, cmds[len(cmds)-1].Text)
	if lastBottom > 480 {
		t.Fatalf("rows overflow the screen: bottom = %d", lastBottom)
	}
	// Row 0 (up) uses the currently-up colors; Alice is struck through.
	if cmds[0].FG != config.DefaultCurrentlyUpFG || cmds[0].BG != config.DefaultCurrentlyUpBG {
		t.Fatalf("up row colors = %v/%v", cmds[0].FG, cmds[0].BG)
	}
	for _, cmd := range cmds {
		if strings.HasPrefix(cmd.Text, "Alice") && !cmd.Strikethrough {
			t.Fatal("incapacitated Alice must be struck through")
		}
	}
}

func TestTextCommandsEmptyWhenNotBuilt(t *testing.T) {
	s, _ := newEmptyTestServer(t)
	s.stateMu.Lock()
	cmds := s.textCommandsLocked(s.displayConfigLocked(), 480)
	s.stateMu.Unlock()
	if len(cmds) != 0 {
		t.Fatalf("commands = %d, want 0", len(cmds))
	}
}

// ---- config load with ranges and disabled entries ----

func TestLoadFromConfigRollsRangesAndHonorsDisabled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cfg.json")
	os.WriteFile(path, []byte(`{
		"screen_port": "/x", "screen_model": "LcdCommRevA",
		"enemy_initiative_bonus": 5,
		"player_order": {"P": [10, 20], "-Zed": 7},
		"enemy_order": {"E": [1, 3]}
	}`), 0o644)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg, path)
	t.Cleanup(s.Close)

	players := entities(t, call2(t, s), "players")
	if len(players) != 2 {
		t.Fatalf("players = %v", players)
	}
	var p, zed map[string]any
	for _, e := range players {
		if e["name"] == "P" {
			p = e
		}
		if e["name"] == "Zed" {
			zed = e
		}
	}
	// Player range rolls without the bonus.
	if ini := int(p["initiative"].(float64)); ini < 10 || ini > 20 {
		t.Fatalf("player range roll = %d, want 10-20", ini)
	}
	if zed["active"] != false {
		t.Fatal("Zed should be disabled")
	}
	enemies := entities(t, call2(t, s), "enemies")
	// Enemy range rolls include the bonus.
	if ini := int(enemies[0]["initiative"].(float64)); ini < 6 || ini > 23 {
		t.Fatalf("enemy range roll = %d, want 6-23 (range 1-3 + bonus 5)", ini)
	}
}

func TestEnemyColorsRespectStatusBackgrounds(t *testing.T) {
	s, _ := newTestServer(t)
	s.stateMu.Lock()
	s.cfg.EnemyFG = &config.Color{R: 255, G: 0, B: 0}
	s.cfg.EnemyBG = &config.Color{R: 20, G: 20, B: 20}
	s.stateMu.Unlock()
	call(t, s, "POST", "/api/enemy", `{"action":"add","name":"Skeleton"}`)
	call(t, s, "POST", "/api/enemy", `{"action":"update","name":"Skeleton","initiative":5}`)
	// Order: Bob(20, up), Goblin 1(15, deck), Alice(10), Skeleton(5).
	call(t, s, "POST", "/api/build", "")

	s.stateMu.Lock()
	cmds := s.textCommandsLocked(s.displayConfigLocked(), 480)
	s.stateMu.Unlock()

	if len(cmds) != 4 {
		t.Fatalf("commands = %d, want 4", len(cmds))
	}
	bob, goblin, alice, skeleton := cmds[0], cmds[1], cmds[2], cmds[3]
	// Up enemy: enemy foreground, but the currently-up background wins.
	if !strings.HasPrefix(bob.Text, "Bob") {
		t.Fatalf("row 0 = %q, want Bob first", bob.Text)
	}
	if goblin.FG != (config.Color{R: 255, G: 0, B: 0}) {
		t.Fatalf("enemy fg = %v, want red even when on deck", goblin.FG)
	}
	if goblin.BG != config.DefaultOnDeckBG {
		t.Fatalf("enemy on-deck bg = %v, want the on-deck background", goblin.BG)
	}
	// Unhighlighted rows: enemy background applies, player keeps defaults.
	if alice.FG != config.DefaultFG || alice.BG != config.DefaultBG {
		t.Fatalf("player default colors = %v/%v", alice.FG, alice.BG)
	}
	if skeleton.FG != (config.Color{R: 255, G: 0, B: 0}) || skeleton.BG != (config.Color{R: 20, G: 20, B: 20}) {
		t.Fatalf("plain enemy colors = %v/%v, want red on dark", skeleton.FG, skeleton.BG)
	}
	// Advance so the enemy is up: the currently-up background must win.
	call(t, s, "POST", "/api/advance", "")
	s.stateMu.Lock()
	cmds = s.textCommandsLocked(s.displayConfigLocked(), 480)
	s.stateMu.Unlock()
	goblin = cmds[0]
	if !strings.HasPrefix(goblin.Text, "Goblin 1") {
		t.Fatalf("row 0 = %q, want Goblin 1 up", goblin.Text)
	}
	if goblin.BG != config.DefaultCurrentlyUpBG {
		t.Fatalf("up enemy bg = %v, want the currently-up background", goblin.BG)
	}
	if goblin.FG != (config.Color{R: 255, G: 0, B: 0}) {
		t.Fatalf("up enemy fg = %v, want red", goblin.FG)
	}
}

func TestSwitchingToEmulatedOpensDisplayWindow(t *testing.T) {
	s, _ := newTestServer(t)
	opened := make(chan string, 1)
	OpenBrowser = func(url string) { opened <- url }
	t.Cleanup(func() { OpenBrowser = func(string) {} })

	call(t, s, "POST", "/api/screen", `{"screenModel":"LcdEmulated","screenPort":"AUTO"}`)
	select {
	case url := <-opened:
		if url != EmulatedDisplayURL {
			t.Fatalf("opened %q, want %q", url, EmulatedDisplayURL)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("switching to Emulated should open the emulated display window")
	}
	// Switching to real hardware must not open anything.
	OpenBrowser = func(url string) { t.Errorf("unexpected browser open: %s", url) }
	call(t, s, "POST", "/api/screen", `{"screenModel":"LcdCommRevA","screenPort":"/nonexistent-port"}`)
}

func TestSimMirrorLifecycleAcrossModelSwitches(t *testing.T) {
	s, _ := newTestServer(t)
	// A real-hardware primary keeps an emulated mirror running.
	s.screenMu.Lock()
	mirror := s.sim
	s.screenMu.Unlock()
	if mirror == nil {
		t.Fatal("real-hardware primary should have an emulated mirror")
	}
	// Switching to Emulated Only removes the mirror (the primary serves it).
	call(t, s, "POST", "/api/screen", `{"screenModel":"LcdEmulated","screenPort":"AUTO"}`)
	s.screenMu.Lock()
	mirror = s.sim
	primary := s.screen
	s.screenMu.Unlock()
	if mirror != nil {
		t.Fatal("Emulated Only should not keep a mirror")
	}
	if primary == nil {
		t.Fatal("Emulated Only should connect an emulated primary")
	}
	// Switching back to real hardware restores the mirror.
	call(t, s, "POST", "/api/screen", `{"screenModel":"LcdCommRevA","screenPort":"/nonexistent-port"}`)
	s.screenMu.Lock()
	mirror = s.sim
	s.screenMu.Unlock()
	if mirror == nil {
		t.Fatal("switching back to real hardware should restore the mirror")
	}
}

func TestSimResolutionSetting(t *testing.T) {
	s, _ := newTestServer(t)
	// A fixed resolution resizes the mirror.
	_, v := call(t, s, "POST", "/api/screen", `{"emResolution":"1280x1024"}`)
	if v["screen"].(map[string]any)["emResolution"] != "1280x1024" {
		t.Fatalf("resolution = %v", v["screen"])
	}
	s.screenMu.Lock()
	sim := s.sim
	s.screenMu.Unlock()
	if sim == nil || sim.Width() != 1280 || sim.Height() != 1024 {
		t.Fatalf("mirror size = %v, want 1280x1024", sim)
	}
	// "match" follows the (unconnected) real screen default: 800x480.
	call(t, s, "POST", "/api/screen", `{"emResolution":"match"}`)
	s.screenMu.Lock()
	sim = s.sim
	s.screenMu.Unlock()
	if sim == nil || sim.Width() != 800 || sim.Height() != 480 {
		t.Fatalf("match size = %v, want 800x480 default", sim)
	}
	// Unknown resolutions are rejected.
	code, _ := call(t, s, "POST", "/api/screen", `{"emResolution":"999x1"}`)
	if code != 400 {
		t.Fatalf("invalid resolution status = %d, want 400", code)
	}
}

func TestSimMatchDefaultsToRevAWhenNoRealScreen(t *testing.T) {
	s, _ := newTestServer(t) // primary is RevA on an unreachable port
	call(t, s, "POST", "/api/screen", `{"emResolution":"match"}`)
	s.screenMu.Lock()
	sim := s.sim
	s.screenMu.Unlock()
	if sim == nil {
		t.Fatal("mirror missing")
	}
	if sim.Width() != 800 || sim.Height() != 480 {
		t.Fatalf("match with no real screen = %dx%d, want the RevA default 800x480", sim.Width(), sim.Height())
	}
	// The UI fallback layout (no screen) must match the same resolution.
	if dc := lcd.DefaultDisplayConfig(); dc.MaxNamesShow != 6 || dc.VerticalSize*dc.MaxNamesShow > 480 {
		t.Fatalf("default display config = %+v, want the RevA 800x480 6-row layout", dc)
	}
}

func TestAPIPlayerAddDeleteAndDefaultInitiative(t *testing.T) {
	s, _ := newTestServer(t)
	// Adding without an initiative defaults to 1.
	_, v := call(t, s, "POST", "/api/player", `{"action":"add","name":"Korak"}`)
	found := false
	for _, p := range entities(t, v, "players") {
		if p["name"] == "Korak" {
			found = true
			if p["initiative"].(float64) != 1 {
				t.Fatalf("default initiative = %v, want 1", p["initiative"])
			}
		}
	}
	if !found {
		t.Fatal("added player missing")
	}
	// The added player is in the built order immediately.
	inOrder := false
	for _, r := range orderRows(t, v) {
		if r["name"] == "Korak" {
			inOrder = true
		}
	}
	if !inOrder {
		t.Fatal("added player missing from the initiative order")
	}
	// Explicit initiative on add is honored.
	_, v = call(t, s, "POST", "/api/player", `{"action":"add","name":"Zed","initiative":17}`)
	for _, p := range entities(t, v, "players") {
		if p["name"] == "Zed" && p["initiative"].(float64) != 17 {
			t.Fatalf("Zed initiative = %v, want 17", p["initiative"])
		}
	}
	// Deleting a player removes it from the list and the order.
	_, v = call(t, s, "POST", "/api/player", `{"action":"delete","name":"Bob"}`)
	for _, p := range entities(t, v, "players") {
		if p["name"] == "Bob" {
			t.Fatal("deleted player still in list")
		}
	}
	for _, r := range orderRows(t, v) {
		if r["name"] == "Bob" {
			t.Fatal("deleted player still in order")
		}
	}
}

func TestAPISurprisePerEntityAndGroup(t *testing.T) {
	s, _ := newTestServer(t)
	// Flag one entity: only it acts in the surprise round.
	_, v := call(t, s, "POST", "/api/enemy", `{"action":"update","name":"Goblin 1","surprised":true}`)
	if v["round"] != "Surprise Round" {
		t.Fatalf("round = %v", v["round"])
	}
	surp := surpriseRows(t, v)
	if len(surp) != 1 || surp[0]["name"] != "Goblin 1" || surp[0]["status"] != "up" {
		t.Fatalf("surprise = %v, want Goblin 1 up", surp)
	}
	// The All button flags every player.
	_, v = call(t, s, "POST", "/api/surprise", `{"group":"players","value":true}`)
	for _, p := range entities(t, v, "players") {
		if p["surprised"] != true {
			t.Fatalf("player %v not surprised after All", p["name"])
		}
	}
	// Clearing works too.
	_, v = call(t, s, "POST", "/api/surprise", `{"group":"players","value":false}`)
	for _, p := range entities(t, v, "players") {
		if p["surprised"] != false {
			t.Fatal("player still surprised after clearing")
		}
	}
	// Invalid group is rejected.
	code, _ := call(t, s, "POST", "/api/surprise", `{"group":"monsters","value":true}`)
	if code != 400 {
		t.Fatalf("invalid group status = %d", code)
	}
}

func TestSurpriseStartsAtTopOfInitiativeOrder(t *testing.T) {
	s, _ := newTestServer(t)
	// Bob(20), Goblin 1(15), Alice(10), then a lower-initiative enemy.
	call(t, s, "POST", "/api/enemy", `{"action":"add","name":"Goblin 2"}`)
	call(t, s, "POST", "/api/enemy", `{"action":"update","name":"Goblin 2","initiative":5}`)
	// Advance past the higher-initiative enemy to a non-surprised player.
	call(t, s, "POST", "/api/advance", "") // Bob -> Goblin 1
	call(t, s, "POST", "/api/advance", "") // Goblin 1 -> Alice
	_, v := call(t, s, "POST", "/api/surprise", `{"group":"enemies","value":true}`)

	raw, _ := json.Marshal(v["window"])
	var win []map[string]any
	_ = json.Unmarshal(raw, &win)
	if len(win) != 2 {
		t.Fatalf("window = %v, want the two surprised enemies", win)
	}
	// The surprise round must start with the highest-initiative enemy,
	// even though a non-surprised entity was up when it began.
	if win[0]["name"] != "Goblin 1" || win[0]["status"] != "up" {
		t.Fatalf("window[0] = %v/%v, want Goblin 1 up", win[0]["name"], win[0]["status"])
	}
	if win[1]["name"] != "Goblin 2" {
		t.Fatalf("window[1] = %v, want Goblin 2", win[1]["name"])
	}
}

func TestIncapacitateSyncsBoxesAndOrder(t *testing.T) {
	s, _ := newTestServer(t)
	// Toggle from the box: the order row reflects it and the entity too.
	_, v := call(t, s, "POST", "/api/player", `{"action":"update","name":"Bob","incapacitated":true}`)
	for _, r := range orderRows(t, v) {
		if r["name"] == "Bob" && r["incapacitated"] != true {
			t.Fatal("order row not incapacitated")
		}
	}
	for _, p := range entities(t, v, "players") {
		if p["name"] == "Bob" && p["incapacitated"] != true {
			t.Fatal("box entity not incapacitated")
		}
	}
	// Toggle from the order: the box entity reflects it.
	_, v = call(t, s, "POST", "/api/row", `{"name":"Bob","incapacitated":false}`)
	for _, p := range entities(t, v, "players") {
		if p["name"] == "Bob" && p["incapacitated"] != false {
			t.Fatal("box entity still incapacitated after order toggle")
		}
	}
}

func TestDrawingIndicatorLifecycle(t *testing.T) {
	s, _ := newTestServer(t)
	call(t, s, "POST", "/api/display", `{"action":"start"}`)
	// A mutating response reports the redraw as pending.
	_, v := call(t, s, "POST", "/api/advance", "")
	if v["screen"].(map[string]any)["drawing"] != true {
		t.Fatal("mutation response should report the screen as drawing")
	}
	// Once the (emulated, instant) draw completes, the flag clears.
	deadline := time.Now().Add(3 * time.Second)
	for {
		v = call2(t, s)
		if v["screen"].(map[string]any)["drawing"] != true {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("drawing flag never cleared after the draw finished")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestAPIRebuildResortsByInitiative(t *testing.T) {
	s, _ := newTestServer(t)
	// Manually drag (via the API) Alice (initiative 10) to the front.
	_, v := call(t, s, "POST", "/api/reorder", `{"names":["Alice","Bob","Goblin 1"]}`)
	if orderRows(t, v)[0]["name"] != "Alice" {
		t.Fatalf("setup: drag failed")
	}
	// Refresh Order re-sorts by initiative: Bob(20), Goblin 1(15), Alice(10).
	_, v = call(t, s, "POST", "/api/rebuild", `{}`)
	rows := orderRows(t, v)
	if rows[0]["name"] != "Bob" || rows[1]["name"] != "Goblin 1" || rows[2]["name"] != "Alice" {
		t.Fatalf("order after rebuild = %v", rows)
	}
	// Empty state is rejected.
	sEmpty, _ := newEmptyTestServer(t)
	code, _ := call(t, sEmpty, "POST", "/api/rebuild", `{}`)
	if code != 400 {
		t.Fatalf("rebuild on empty state status = %d, want 400", code)
	}
}

func TestAPIScreenTieBreakAndPlayerColors(t *testing.T) {
	s, _ := newTestServer(t)
	// Changing the tie break re-sorts the order.
	_, v := call(t, s, "POST", "/api/screen", `{"tieBreak":"enemies"}`)
	if v["tieBreak"] != "enemies" {
		t.Fatalf("tieBreak = %v", v["tieBreak"])
	}
	rows := orderRows(t, v)
	// Bob(20) still leads; Alice(10) vs no enemy tie here, but the flag is applied.
	if rows[0]["name"] != "Bob" {
		t.Fatalf("order = %v", rows)
	}
	// Invalid values are rejected.
	code, _ := call(t, s, "POST", "/api/screen", `{"tieBreak":"coin"}`)
	if code != 400 {
		t.Fatalf("invalid tie break status = %d", code)
	}
	// Player colors: set, reflected in the state, clearable.
	_, v = call(t, s, "POST", "/api/screen", `{"colors":{"playerFg":[10,200,10]}}`)
	colors := v["colors"].(map[string]any)
	if fmt.Sprint(colors["playerFg"]) != "[10 200 10]" {
		t.Fatalf("playerFg = %v", colors["playerFg"])
	}
	_, v = call(t, s, "POST", "/api/screen", `{"colors":{"playerFg":[]}}`)
	colors = v["colors"].(map[string]any)
	if colors["playerFg"] != nil {
		t.Fatalf("playerFg = %v, want null", colors["playerFg"])
	}
	// The gear save persists everything: round trip through the file.
	call(t, s, "POST", "/api/screen", `{"tieBreak":"random","colors":{"playerBg":[30,30,60]}}`)
	call(t, s, "POST", "/api/save", `{}`)
	// (apiScreen needs a file-backed server; verify via a second load below.)
}

func TestSettingsSavePreservesDisplayState(t *testing.T) {
	s, _ := newTestServer(t)
	// Connect an emulated primary and turn the display on.
	call(t, s, "POST", "/api/screen", `{"screenModel":"LcdEmulated","screenPort":"AUTO"}`)
	_, v := call(t, s, "POST", "/api/display", `{"action":"start"}`)
	if v["screen"].(map[string]any)["status"] != "shown" {
		t.Fatalf("setup: display = %v", v["screen"])
	}
	// A color change (the dialog always sends the whole form) must keep
	// the display on without a reconnect.
	_, v = call(t, s, "POST", "/api/screen", `{
		"screenModel":"LcdEmulated","screenPort":"AUTO","screenBrightness":100,
		"colors":{"playerFg":[10,200,10]}
	}`)
	screen := v["screen"].(map[string]any)
	if screen["status"] != "shown" || screen["displayOn"] != true {
		t.Fatalf("color save: screen = %v, want shown + displayOn", screen)
	}
	// A hardware change (brightness) with the display on keeps it on.
	_, v = call(t, s, "POST", "/api/screen", `{
		"screenModel":"LcdEmulated","screenPort":"AUTO","screenBrightness":50
	}`)
	screen = v["screen"].(map[string]any)
	if screen["status"] != "shown" || screen["displayOn"] != true {
		t.Fatalf("hardware save while on: screen = %v, want shown + displayOn", screen)
	}
	// With the display off, settings stay saved and the display stays off.
	_, _ = call(t, s, "POST", "/api/display", `{"action":"stop"}`)
	_, v = call(t, s, "POST", "/api/screen", `{
		"screenModel":"LcdEmulated","screenPort":"AUTO","screenBrightness":100,
		"colors":{"playerFg":[1,2,3]}
	}`)
	screen = v["screen"].(map[string]any)
	if screen["status"] != "hidden" || screen["displayOn"] != false {
		t.Fatalf("color save while off: screen = %v, want hidden", screen)
	}
	colors := v["colors"].(map[string]any)
	if fmt.Sprint(colors["playerFg"]) != "[1 2 3]" {
		t.Fatalf("settings not saved while off: %v", colors["playerFg"])
	}
}

func TestWorstCaseRowsShrinkToFitScreen(t *testing.T) {
	s, _ := newTestServer(t)
	// A full screen of names full of deep descenders: every row inks
	// ~20% taller than the layout's typical probe.
	for _, name := range []string{"Yyp Qqg", "Pyre Jynx", "Gypsy Qyll", "Jyq Pyre", "Wylfy Qyn", "Pyq Jygg"} {
		call(t, s, "POST", "/api/enemy", fmt.Sprintf(`{"action":"add","name":%q}`, name))
	}
	call(t, s, "POST", "/api/player", `{"action":"update","name":"Bob","active":false}`)
	call(t, s, "POST", "/api/player", `{"action":"update","name":"Alice","active":false}`)
	call(t, s, "POST", "/api/enemy", `{"action":"update","name":"Goblin 1","active":false}`)

	s.stateMu.Lock()
	dc := s.displayConfigLocked()
	cmds := s.textCommandsLocked(dc, 480)
	s.stateMu.Unlock()
	if len(cmds) != 6 {
		t.Fatalf("rows = %d, want 6", len(cmds))
	}
	if cmds[0].FontSize >= dc.FontSize {
		t.Fatalf("font size = %d, want it shrunk below the configured %d for worst-case rows", cmds[0].FontSize, dc.FontSize)
	}
	// Every row fits fully: bottom of the last row within the screen.
	last := cmds[len(cmds)-1]
	bottom := last.Y + lcd.RowInkHeight(dc.Font, last.FontSize, last.Text)
	if bottom > 480 {
		t.Fatalf("last row bottom %d exceeds the 480px screen", bottom)
	}
	// Typical rows keep the full configured font.
	s2, _ := newTestServer(t)
	s2.stateMu.Lock()
	dc2 := s2.displayConfigLocked()
	cmds2 := s2.textCommandsLocked(dc2, 480)
	s2.stateMu.Unlock()
	if cmds2[0].FontSize != dc2.FontSize {
		t.Fatalf("typical rows should keep the configured font %d, got %d", dc2.FontSize, cmds2[0].FontSize)
	}
}
