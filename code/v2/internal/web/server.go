package web

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"

	"initiativetracker/internal/config"
	"initiativetracker/internal/lcd"
)

//go:embed static
var staticFiles embed.FS

// assetsVersion fingerprints the embedded UI files so open browser tabs
// can detect a rebuilt server and reload themselves.
var assetsVersion = computeAssetsVersion()

func computeAssetsVersion() string {
	h := fnv.New64a()
	for _, name := range []string{"static/index.html", "static/app.js", "static/style.css"} {
		if data, err := staticFiles.ReadFile(name); err == nil {
			h.Write(data)
		}
	}
	return fmt.Sprintf("%x", h.Sum64())
}

// Server owns the tracker state, the LCD connection and the HTTP API.
type Server struct {
	stateMu sync.Mutex
	state   *state

	screenMu   sync.Mutex
	screen     lcd.Lcd
	screenConn bool // a screen is connected
	displayOn  bool

	drawMu   sync.Mutex
	redrawCh chan struct{}

	// sim mirrors the initiative on an emulated screen alongside the real
	// one (nil when the primary screen itself is emulated).
	sim lcd.Lcd

	// drawing reports (for the UI) that a screen redraw is pending or in
	// flight: real hardware takes seconds per redraw.
	drawing atomic.Bool

	cfg        *config.Config
	configFile string
}

// New creates the server and connects (but does not turn on) the screen.
// A failed connection is not fatal: the UI shows "not connected" and the
// display can be started later, retrying the connection.
func New(cfg *config.Config, configFile string) *Server {
	s := &Server{
		state:      newState(),
		cfg:        cfg,
		configFile: configFile,
		redrawCh:   make(chan struct{}, 1),
	}
	s.state.loadFromConfig(cfg)
	if err := s.connectScreen(); err != nil {
		log.Printf("screen not connected: %v", err)
	}
	s.ensureSimMirror()
	go s.drawLoop()
	return s
}

// ensureSimMirror keeps an emulated screen running alongside real
// hardware so its display is always viewable in a browser, and removes it
// when the primary screen is emulated (it already serves the display).
// The mirror is recreated whenever its configured resolution changes.
func (s *Server) ensureSimMirror() {
	s.drawMu.Lock()
	defer s.drawMu.Unlock()
	s.screenMu.Lock()
	defer s.screenMu.Unlock()
	if s.cfg.ScreenModel == "LcdEmulated" {
		if s.sim != nil {
			s.sim.Close()
			s.sim = nil
		}
		return
	}
	portraitW, portraitH := s.simDimsLocked()
	if s.sim != nil {
		if s.sim.Width() == portraitH && s.sim.Height() == portraitW {
			return // already the right size
		}
		s.sim.Close()
		s.sim = nil
	}
	sim, err := lcd.NewEmulated("AUTO", portraitW, portraitH)
	if err != nil {
		log.Printf("emulated mirror failed: %v", err)
		return
	}
	if err := sim.Initialize(); err != nil || sim.SetOrientation(lcd.OrientationLandscape) != nil {
		sim.Close()
		return
	}
	s.sim = sim
}

// simDimsLocked resolves the emulated screen's portrait dimensions from
// the configured resolution: "match" mirrors the real screen (defaulting
// to the RevA 5"), "WxH" selects a fixed landscape resolution.
func (s *Server) simDimsLocked() (portraitW, portraitH int) {
	if s.cfg.EmulatedResolution == "" || s.cfg.EmulatedResolution == "match" {
		if s.screen != nil {
			return s.screen.Height(), s.screen.Width()
		}
		return 480, 800
	}
	var w, h int
	if _, err := fmt.Sscanf(s.cfg.EmulatedResolution, "%dx%d", &w, &h); err != nil || w <= 0 || h <= 0 {
		return 480, 800
	}
	return h, w // landscape WxH -> portrait dims
}

// Status reports the display state shown in the UI.
func (s *Server) Status() string {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if !s.screenConn {
		return "not connected"
	}
	if s.displayOn {
		return "shown"
	}
	return "hidden"
}

func (s *Server) connectScreen() error {
	var screen lcd.Lcd
	var err error
	if s.cfg.ScreenModel == "LcdEmulated" {
		s.screenMu.Lock()
		portraitW, portraitH := s.simDimsLocked()
		s.screenMu.Unlock()
		screen, err = lcd.NewEmulated(s.cfg.ScreenPort, portraitW, portraitH)
	} else {
		screen, err = lcd.New(s.cfg.ScreenModel, s.cfg.ScreenPort)
	}
	if err != nil {
		return err
	}
	if err := screen.Initialize(); err != nil {
		screen.Close()
		return err
	}
	if err := screen.SetOrientation(lcd.OrientationLandscape); err != nil {
		screen.Close()
		return err
	}
	if err := screen.SetBrightness(s.cfg.ScreenBrightness); err != nil {
		screen.Close()
		return err
	}
	// Start with the display off: nothing is shown until the user asks.
	if err := screen.ScreenOff(); err != nil {
		screen.Close()
		return err
	}
	s.drawMu.Lock()
	s.screenMu.Lock()
	s.screen = screen
	s.screenConn = true
	s.displayOn = false
	s.screenMu.Unlock()
	s.drawMu.Unlock()
	return nil
}

// Handler builds the HTTP mux with the API and the embedded UI.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	sub, _ := fs.Sub(staticFiles, "static")
	mux.Handle("/", noStore(http.FileServer(http.FS(sub))))

	mux.HandleFunc("GET /api/state", s.withState(func(v map[string]any) {}))
	mux.HandleFunc("POST /api/player", s.withDraw(s.apiPlayer))
	mux.HandleFunc("POST /api/enemy", s.withDraw(s.apiEnemy))
	mux.HandleFunc("POST /api/settings", s.withDraw(s.apiSettings))
	mux.HandleFunc("POST /api/save", s.withNoDraw(s.apiSave))
	mux.HandleFunc("POST /api/restart", s.withDraw(s.apiRestart))
	mux.HandleFunc("POST /api/rebuild", s.withDraw(s.apiRebuild))
	mux.HandleFunc("POST /api/advance", s.withDraw(s.apiAdvance))
	mux.HandleFunc("POST /api/prev", s.withDraw(s.apiPrev))
	mux.HandleFunc("POST /api/reorder", s.withDraw(s.apiReorder))
	mux.HandleFunc("POST /api/row", s.withDraw(s.apiRow))
	mux.HandleFunc("POST /api/display", s.withDraw(s.apiDisplay))
	mux.HandleFunc("POST /api/screen", s.withDraw(s.apiScreen))
	mux.HandleFunc("POST /api/surprise", s.withDraw(s.apiSurprise))
	return mux
}

// noStore marks responses never-cacheable: the UI must always be fetched
// fresh so rebuilt servers are picked up on the next page load.
func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// Serve runs the HTTP server on the listener (never returns normally).
func (s *Server) Serve(l net.Listener) error {
	return http.Serve(l, s.Handler())
}

// Close releases the screens.
func (s *Server) Close() {
	s.drawMu.Lock()
	defer s.drawMu.Unlock()
	s.screenMu.Lock()
	defer s.screenMu.Unlock()
	if s.screen != nil {
		lcd.Resume(s.screen)
		s.screen.ScreenOff()
		s.screen.Close()
		s.screen = nil
	}
	if s.sim != nil {
		s.sim.ScreenOff()
		s.sim.Close()
		s.sim = nil
	}
	s.screenConn = false
}

// ---- API plumbing ----

type apiFunc func(r *http.Request, st *state) (bool, string)

// withDraw wraps an API mutation: it runs under the state lock, schedules a
// screen redraw, and responds with the full state.
func (s *Server) withDraw(fn apiFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.stateMu.Lock()
		ok, errMsg := fn(r, s.state)
		s.stateMu.Unlock()
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": errMsg})
			return
		}
		// Flag the redraw before snapshotting so the response itself shows
		// the screen as updating; request it after the snapshot so the flag
		// stays set until the (possibly seconds-long) draw finishes.
		s.drawing.Store(true)
		s.stateMu.Lock()
		v := s.snapshotLocked()
		s.stateMu.Unlock()
		s.requestRedraw()
		writeJSON(w, http.StatusOK, v)
	}
}

// withNoDraw wraps an API mutation that changes nothing on the screen
// (like saving the config): state mutation and response only, no redraw.
func (s *Server) withNoDraw(fn apiFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.stateMu.Lock()
		ok, errMsg := fn(r, s.state)
		v := s.snapshotLocked()
		s.stateMu.Unlock()
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": errMsg})
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
}

// withState serves the plain state snapshot.
func (s *Server) withState(fn func(v map[string]any)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.stateMu.Lock()
		v := s.snapshotLocked()
		s.stateMu.Unlock()
		writeJSON(w, http.StatusOK, v)
	}
}

// snapshotLocked assembles the full UI state; stateMu must be held.
func (s *Server) snapshotLocked() map[string]any {
	dc := s.displayConfigLocked()
	v := s.state.view(dc.MaxNamesShow)
	v["configFile"] = s.configFile
	v["screen"] = map[string]any{
		"status":       s.statusLocked(),
		"model":        s.cfg.ScreenModel,
		"port":         s.cfg.ScreenPort,
		"brightness":   s.cfg.ScreenBrightness,
		"rows":         dc.MaxNamesShow,
		"maxChars":     dc.MaxCharWidth,
		"displayOn":    s.displayOn,
		"drawing":      s.drawing.Load(),
		"emResolution": s.cfg.EmulatedResolution,
	}
	v["colors"] = map[string]any{
		"currentlyUpFg": colorList(s.cfg.CurrentlyUpFG),
		"currentlyUpBg": colorList(s.cfg.CurrentlyUpBG),
		"defaultFg":     colorList(s.cfg.DefaultFG),
		"defaultBg":     colorList(s.cfg.DefaultBG),
		"onDeckFg":      colorList(s.cfg.OnDeckFG),
		"onDeckBg":      colorList(s.cfg.OnDeckBG),
		"enemyFg":       colorPtrList(s.cfg.EnemyFG),
		"enemyBg":       colorPtrList(s.cfg.EnemyBG),
		"playerFg":      colorPtrList(s.cfg.PlayerFG),
		"playerBg":      colorPtrList(s.cfg.PlayerBG),
	}
	v["tieBreak"] = s.cfg.TieBreak
	v["assetsVersion"] = assetsVersion
	return v
}

func (s *Server) statusLocked() string {
	if !s.screenConn {
		return "not connected"
	}
	if s.displayOn {
		return "shown"
	}
	return "hidden"
}

func (s *Server) displayConfigLocked() lcd.DisplayConfig {
	if s.screen != nil {
		return s.screen.DisplayConfig()
	}
	return lcd.DefaultDisplayConfig()
}

func colorList(c lcd.Color) []int { return []int{int(c.R), int(c.G), int(c.B)} }

func colorPtrList(c *lcd.Color) any {
	if c == nil {
		return nil
	}
	return colorList(*c)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func decodeBody(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid request body: %w", err)
	}
	return nil
}

// ---- API endpoints ----

type entityRequest struct {
	Action        string `json:"action"` // "add", "update" or "delete"
	Name          string `json:"name"`
	Initiative    *int   `json:"initiative"`
	Active        *bool  `json:"active"`
	Surprised     *bool  `json:"surprised"`
	Incapacitated *bool  `json:"incapacitated"`
}

func (s *Server) apiPlayer(r *http.Request, st *state) (bool, string) {
	var req entityRequest
	if err := decodeBody(r, &req); err != nil {
		return false, err.Error()
	}
	switch req.Action {
	case "add":
		st.addPlayer(req.Name, req.Initiative)
		return true, ""
	case "delete":
		if req.Name == "" {
			return false, "name is required"
		}
		if !st.deletePlayer(req.Name) {
			return false, fmt.Sprintf("no player named %q", req.Name)
		}
		return true, ""
	default: // update
		if req.Name == "" {
			return false, "name is required"
		}
		if !st.updatePlayer(req.Name, req.Initiative, req.Active, req.Surprised, req.Incapacitated) {
			return false, fmt.Sprintf("no player named %q", req.Name)
		}
		return true, ""
	}
}

type enemyRequest struct {
	entityRequest
	Action string `json:"action"` // "add", "update" or "delete"
}

func (s *Server) apiEnemy(r *http.Request, st *state) (bool, string) {
	var req enemyRequest
	if err := decodeBody(r, &req); err != nil {
		return false, err.Error()
	}
	switch req.Action {
	case "add":
		st.addEnemy(req.Name)
		return true, ""
	case "delete":
		if req.Name == "" {
			return false, "name is required"
		}
		if !st.deleteEnemy(req.Name) {
			return false, fmt.Sprintf("no enemy named %q", req.Name)
		}
		return true, ""
	default: // update
		if req.Name == "" {
			return false, "name is required"
		}
		if !st.updateEnemy(req.Name, req.Initiative, req.Active, req.Surprised, req.Incapacitated) {
			return false, fmt.Sprintf("no enemy named %q", req.Name)
		}
		return true, ""
	}
}

type settingsRequest struct {
	EnemyBonus *int `json:"enemyBonus"`
}

func (s *Server) apiSettings(r *http.Request, st *state) (bool, string) {
	var req settingsRequest
	if err := decodeBody(r, &req); err != nil {
		return false, err.Error()
	}
	if req.EnemyBonus != nil {
		st.enemyBonus = *req.EnemyBonus
		st.dirty = true
	}
	return true, ""
}

func (s *Server) apiSave(r *http.Request, st *state) (bool, string) {
	if err := config.Save(s.configFile, st.toConfig()); err != nil {
		return false, err.Error()
	}
	st.dirty = false
	return true, ""
}

func (s *Server) apiRestart(r *http.Request, st *state) (bool, string) {
	if !st.built {
		return false, "no initiative to restart"
	}
	st.restart()
	return true, ""
}

// apiRebuild re-sorts the initiative order by initiative (players first on
// ties), discarding manual positions while keeping the current turn, round
// and status flags.
func (s *Server) apiRebuild(r *http.Request, st *state) (bool, string) {
	if !st.built {
		return false, "no initiative to re-sort"
	}
	st.rebuild()
	return true, ""
}

func (s *Server) apiAdvance(r *http.Request, st *state) (bool, string) {
	if !st.built {
		return false, "no initiative built yet"
	}
	st.advance()
	return true, ""
}

func (s *Server) apiPrev(r *http.Request, st *state) (bool, string) {
	if !st.built {
		return false, "no initiative built yet"
	}
	st.prev()
	return true, ""
}

type reorderRequest struct {
	Names []string `json:"names"`
}

func (s *Server) apiReorder(r *http.Request, st *state) (bool, string) {
	var req reorderRequest
	if err := decodeBody(r, &req); err != nil {
		return false, err.Error()
	}
	if !st.reorder(req.Names) {
		return false, "order must contain every row exactly once"
	}
	return true, ""
}

type rowRequest struct {
	Name          string `json:"name"`
	Incapacitated *bool  `json:"incapacitated"`
	Delete        bool   `json:"delete"`
}

func (s *Server) apiRow(r *http.Request, st *state) (bool, string) {
	var req rowRequest
	if err := decodeBody(r, &req); err != nil {
		return false, err.Error()
	}
	if req.Name == "" {
		return false, "name is required"
	}
	if req.Delete {
		if !st.removeRow(req.Name) {
			return false, fmt.Sprintf("no row named %q", req.Name)
		}
		return true, ""
	}
	if req.Incapacitated != nil {
		if !st.setIncapacitated(req.Name, *req.Incapacitated) {
			return false, fmt.Sprintf("no row named %q", req.Name)
		}
		return true, ""
	}
	return false, "nothing to do"
}

type displayRequest struct {
	Action string `json:"action"` // "start" or "stop"
}

func (s *Server) apiDisplay(r *http.Request, st *state) (bool, string) {
	var req displayRequest
	if err := decodeBody(r, &req); err != nil {
		return false, err.Error()
	}
	switch req.Action {
	case "start":
		// Reconnecting the real screen is best effort: the emulated
		// display works regardless of whether the hardware responds.
		if !s.screenConn {
			if err := s.connectScreen(); err != nil {
				log.Printf("screen not connected: %v", err)
			}
		}
		s.screenMu.Lock()
		screen := s.screen
		s.displayOn = true
		s.screenMu.Unlock()
		if screen != nil {
			if err := screen.ScreenOn(); err != nil {
				log.Printf("screen on failed: %v", err)
			}
		}
		return true, "" // withDraw schedules exactly one redraw
	case "stop":
		s.screenMu.Lock()
		screen := s.screen
		s.displayOn = false
		s.screenMu.Unlock()
		if screen != nil {
			if err := screen.ScreenOff(); err != nil {
				return false, err.Error()
			}
		}
		return true, ""
	default:
		return false, `action must be "start" or "stop"`
	}
}

type surpriseRequest struct {
	Group string `json:"group"` // "players" or "enemies"
	Value bool   `json:"value"`
}

// apiSurprise flags (or clears) a whole group for a surprise round.
func (s *Server) apiSurprise(r *http.Request, st *state) (bool, string) {
	var req surpriseRequest
	if err := decodeBody(r, &req); err != nil {
		return false, err.Error()
	}
	switch req.Group {
	case "players":
		st.setGroupSurprised(false, req.Value)
	case "enemies":
		st.setGroupSurprised(true, req.Value)
	default:
		return false, `group must be "players" or "enemies"`
	}
	return true, ""
}

type screenRequest struct {
	ScreenModel      string     `json:"screenModel"`
	ScreenPort       *string    `json:"screenPort"`
	ScreenBrightness *int       `json:"screenBrightness"`
	EmResolution     *string    `json:"emResolution"`
	TieBreak         *string    `json:"tieBreak"`
	Colors           *colorSets `json:"colors"`
}

type colorSets struct {
	CurrentlyUpFg []int `json:"currentlyUpFg"`
	CurrentlyUpBg []int `json:"currentlyUpBg"`
	DefaultFg     []int `json:"defaultFg"`
	DefaultBg     []int `json:"defaultBg"`
	OnDeckFg      []int `json:"onDeckFg"`
	OnDeckBg      []int `json:"onDeckBg"`
	EnemyFg       []int `json:"enemyFg"`
	EnemyBg       []int `json:"enemyBg"`
	PlayerFg      []int `json:"playerFg"`
	PlayerBg      []int `json:"playerBg"`
}

var screenModels = map[string]bool{
	"LcdCommRevA": true, "LcdCommRevB": true, "LcdCommRevC": true,
	"LcdCommRevD": true, "LcdEmulated": true, "LcdSimulated": true,
}

// apiScreen applies display settings from the gear dialog. Hardware
// changes (model, port) reconnect the screen, preserving whether the
// display was on; everything else — including brightness, which the
// driver re-applies after every redraw — applies without a reconnect.
// Exactly one redraw is scheduled by the withDraw wrapper.
func (s *Server) apiScreen(r *http.Request, st *state) (bool, string) {
	var req screenRequest
	if err := decodeBody(r, &req); err != nil {
		return false, err.Error()
	}
	priorModel := s.cfg.ScreenModel
	priorPort := s.cfg.ScreenPort
	priorBrightness := s.cfg.ScreenBrightness
	if req.ScreenModel != "" {
		if !screenModels[req.ScreenModel] {
			return false, fmt.Sprintf("unknown screen model %q", req.ScreenModel)
		}
		s.cfg.ScreenModel = req.ScreenModel
	}
	if req.ScreenPort != nil {
		s.cfg.ScreenPort = *req.ScreenPort
	}
	if req.EmResolution != nil {
		switch *req.EmResolution {
		case "match", "480x320", "800x480", "1024x600", "800x600", "1280x1024":
			s.cfg.EmulatedResolution = *req.EmResolution
		default:
			return false, fmt.Sprintf("unknown emulated resolution %q", *req.EmResolution)
		}
	}
	if req.TieBreak != nil {
		switch *req.TieBreak {
		case "players", "enemies", "random":
			s.cfg.TieBreak = *req.TieBreak
		default:
			return false, `tie break must be "players", "enemies" or "random"`
		}
	}
	if req.ScreenBrightness != nil {
		if *req.ScreenBrightness < 0 || *req.ScreenBrightness > 100 {
			return false, "brightness must be 0-100"
		}
		s.cfg.ScreenBrightness = *req.ScreenBrightness
	}
	if req.Colors != nil {
		if err := applyColors(s.cfg, req.Colors); err != nil {
			return false, err.Error()
		}
	}
	st.dirty = true

	// Only hardware settings force a reconnect: the settings dialog always
	// submits the whole form, so compare against the current values.
	// Colors, the tie break and the emulated resolution are read at draw
	// time and need no reconnect at all.
	modelChanged := req.ScreenModel != "" && req.ScreenModel != priorModel
	portChanged := req.ScreenPort != nil && *req.ScreenPort != priorPort
	brightnessChanged := req.ScreenBrightness != nil && *req.ScreenBrightness != priorBrightness
	if !modelChanged && !portChanged {
		// No hardware reconnect: a brightness change applies directly to
		// the connected screen, and the driver re-applies it after every
		// redraw (the panel resets its backlight on ScreenOn). Not
		// connected: stored and applied on connect.
		if brightnessChanged {
			s.screenMu.Lock()
			screen := s.screen
			connected := s.screenConn
			s.screenMu.Unlock()
			if connected && screen != nil {
				if err := screen.SetBrightness(s.cfg.ScreenBrightness); err != nil {
					log.Printf("brightness apply failed: %v", err)
				}
			}
		}
		if req.TieBreak != nil {
			st.rebuild() // re-sort under the new tie-break rule
		}
		s.ensureSimMirror()
		return true, "" // withDraw schedules exactly one redraw
	}

	// A reconnect preserves the display state: a screen that was on stays
	// on (and is redrawn once); a screen that was off stays off.
	s.screenMu.Lock()
	wasOn := s.displayOn
	s.screenMu.Unlock()

	// Release the emulated port first: the mirror (and any emulated
	// primary) must be closed before the new screen binds it. The draw
	// lock is held so any in-flight draw finishes before the swap.
	s.drawMu.Lock()
	s.screenMu.Lock()
	if s.cfg.ScreenModel == "LcdEmulated" && s.sim != nil {
		s.sim.Close()
		s.sim = nil
	}
	if s.screen != nil {
		lcd.Resume(s.screen)
		s.screen.Close()
		s.screen = nil
	}
	s.screenConn = false
	s.displayOn = false
	s.screenMu.Unlock()
	s.drawMu.Unlock()
	if err := s.connectScreen(); err != nil {
		log.Printf("screen reconnect failed: %v", err)
	}
	// A real primary (re)gains its emulated mirror here, after the port
	// has been released above.
	s.ensureSimMirror()
	if req.TieBreak != nil {
		st.rebuild() // re-sort under the new tie-break rule
	}
	s.screenMu.Lock()
	screen := s.screen
	connected := s.screenConn
	if wasOn && connected {
		s.displayOn = true
	}
	s.screenMu.Unlock()
	if wasOn && connected && screen != nil {
		if err := screen.ScreenOn(); err != nil {
			log.Printf("screen on failed: %v", err)
		}
	}
	if s.cfg.ScreenModel == "LcdEmulated" {
		// Pop open the emulated display in its own browser window.
		go OpenBrowser(EmulatedDisplayURL)
	}
	return true, ""
}

// EmulatedDisplayURL is where the emulated screen is rendered.
const EmulatedDisplayURL = "http://localhost:5678"

func applyColors(cfg *config.Config, c *colorSets) error {
	if err := setColor(&cfg.CurrentlyUpFG, "currentlyUpFg", c.CurrentlyUpFg); err != nil {
		return err
	}
	if err := setColor(&cfg.CurrentlyUpBG, "currentlyUpBg", c.CurrentlyUpBg); err != nil {
		return err
	}
	if err := setColor(&cfg.DefaultFG, "defaultFg", c.DefaultFg); err != nil {
		return err
	}
	if err := setColor(&cfg.DefaultBG, "defaultBg", c.DefaultBg); err != nil {
		return err
	}
	if err := setColor(&cfg.OnDeckFG, "onDeckFg", c.OnDeckFg); err != nil {
		return err
	}
	if err := setColor(&cfg.OnDeckBG, "onDeckBg", c.OnDeckBg); err != nil {
		return err
	}
	if err := setColorPtr(&cfg.EnemyFG, "enemyFg", c.EnemyFg); err != nil {
		return err
	}
	if err := setColorPtr(&cfg.EnemyBG, "enemyBg", c.EnemyBg); err != nil {
		return err
	}
	if err := setColorPtr(&cfg.PlayerFG, "playerFg", c.PlayerFg); err != nil {
		return err
	}
	return setColorPtr(&cfg.PlayerBG, "playerBg", c.PlayerBg)
}

func setColor(dst *lcd.Color, name string, rgb []int) error {
	c, err := toColor(name, rgb)
	if err != nil {
		return err
	}
	if c != nil {
		*dst = *c
	}
	return nil
}

func setColorPtr(dst **lcd.Color, name string, rgb []int) error {
	if rgb == nil {
		return nil // not provided: keep current
	}
	if len(rgb) == 0 { // empty array: clear the override
		*dst = nil
		return nil
	}
	c, err := toColor(name, rgb)
	if err != nil {
		return err
	}
	*dst = c
	return nil
}

// toColor converts a [r,g,b] array; nil means "not provided" for normal
// colors and "unset" (null) for enemy colors.
func toColor(name string, rgb []int) (*lcd.Color, error) {
	if rgb == nil {
		return nil, nil
	}
	if len(rgb) != 3 {
		return nil, fmt.Errorf("color %s must have exactly three components", name)
	}
	for _, v := range rgb {
		if v < 0 || v > 255 {
			return nil, fmt.Errorf("color %s component %d out of range 0-255", name, v)
		}
	}
	return &lcd.Color{R: uint8(rgb[0]), G: uint8(rgb[1]), B: uint8(rgb[2])}, nil
}

// ---- screen drawing ----

// requestRedraw schedules an asynchronous screen redraw (coalesced).
func (s *Server) requestRedraw() {
	select {
	case s.redrawCh <- struct{}{}:
	default:
	}
}

func (s *Server) drawLoop() {
	for range s.redrawCh {
		s.draw()
		// Keep the indicator lit while more redraws are queued; clear it
		// only once the screens are fully up to date.
		if len(s.redrawCh) == 0 {
			s.drawing.Store(false)
		}
	}
}

// draw renders the current initiative window to the screens. It runs
// outside the state lock because a full redraw takes seconds on the
// hardware; the draw mutex serializes concurrent draws. The emulated
// display always renders when the display is on — even when the real
// screen is missing or malfunctioning.
func (s *Server) draw() {
	// Capture the state first: the state lock is never held together with
	// the draw lock, so API handlers (holding the state lock) can safely
	// take the draw lock to swap screens without deadlocking.
	s.stateMu.Lock()
	s.screenMu.Lock()
	screen, on, sim := s.screen, s.displayOn, s.sim
	s.screenMu.Unlock()
	var cmds, simCmds []lcd.TextCommand
	if screen != nil {
		cmds = s.textCommandsLocked(screen.DisplayConfig(), screen.Height())
	}
	if sim != nil {
		simCmds = s.textCommandsLocked(sim.DisplayConfig(), sim.Height())
	}
	s.stateMu.Unlock()

	s.drawMu.Lock()
	defer s.drawMu.Unlock()

	// The emulated display updates first: it renders instantly, while the
	// real screen takes seconds per redraw over serial.
	if sim != nil {
		if !on || len(simCmds) == 0 {
			_ = sim.ScreenOff() // blank like a real screen that is off
		} else {
			_ = lcd.DrawScreen(sim, simCmds)
		}
	}
	if on && screen != nil {
		var err error
		if len(cmds) == 0 {
			err = lcd.ClearScreen(screen)
		} else {
			err = lcd.DrawScreen(screen, cmds)
		}
		if err != nil {
			s.drawFailure(err)
		}
	}
}

func (s *Server) drawFailure(err error) {
	log.Printf("screen draw failed: %v", err)
	if !errors.Is(err, lcd.ErrAborted) {
		// Drop the broken screen, but keep the display logically on: the
		// emulated screen keeps working.
		s.screenMu.Lock()
		if s.screen != nil {
			s.screen.Close()
		}
		s.screen = nil
		s.screenConn = false
		s.screenMu.Unlock()
	}
}

// textCommandsLocked builds the LCD rows from the state; stateMu must be
// held. Colors follow the v1 rules: currently-up rows first, then the
// on-deck group, with enemy colors overriding both. Rows are stacked by
// their actual rendered ink height (not fixed slots), with the leftover
// screen space distributed evenly into the gaps so the rows stay tight
// while filling the display.
func (s *Server) textCommandsLocked(dc lcd.DisplayConfig, screenHeight int) []lcd.TextCommand {
	if !s.state.built || len(s.state.order) == 0 {
		return nil
	}
	nameChars := dc.NameChars()
	cfg := s.cfg

	rows := s.state.windowRows(dc.MaxNamesShow)
	texts := make([]string, len(rows))
	for i, r := range rows {
		texts[i] = fmt.Sprintf("%-*s %2d", nameChars, lcd.TruncateName(r.Name, nameChars), r.Initiative)
	}

	// Fit the font to the actual rows: names full of deep descenders
	// (y/p/q/j) ink ~20% taller than typical. When the rows would overflow
	// the screen, shrink the font until they fit instead of clipping the
	// last row off the bottom.
	size := dc.FontSize
	measure := func(sz int) ([]int, int) {
		inks := make([]int, len(texts))
		total := 0
		for i, t := range texts {
			inks[i] = lcd.RowInkHeight(dc.Font, sz, t)
			total += inks[i]
		}
		return inks, total
	}
	inks, totalInk := measure(size)
	if totalInk+lcd.RowGap*(len(rows)-1) > screenHeight && size > 8 {
		size = max(8, size*screenHeight/(totalInk+lcd.RowGap*(len(rows)-1)))
		inks, totalInk = measure(size)
		for totalInk+lcd.RowGap*(len(rows)-1) > screenHeight && size > 8 {
			size--
			inks, totalInk = measure(size)
		}
	}

	// Rows are top-anchored with a fixed separator of background between
	// them; all leftover space stays at the bottom of the screen.
	sep := lcd.RowGap
	cmds := make([]lcd.TextCommand, 0, len(rows))
	y := 0
	_ = totalInk
	for i, r := range rows {
		fg, bg := cfg.DefaultFG, cfg.DefaultBG
		switch r.Status {
		case "up":
			fg, bg = cfg.CurrentlyUpFG, cfg.CurrentlyUpBG
		case "deck":
			fg, bg = cfg.OnDeckFG, cfg.OnDeckBG
		}
		if r.IsEnemy {
			if cfg.EnemyFG != nil {
				fg = *cfg.EnemyFG
			}
			// The currently-up / on-deck backgrounds are the "whose turn
			// is it" signal and always win; the enemy background only
			// marks rows that are not highlighted.
			if cfg.EnemyBG != nil && r.Status == "" {
				bg = *cfg.EnemyBG
			}
		} else if cfg.PlayerFG != nil || cfg.PlayerBG != nil {
			if cfg.PlayerFG != nil {
				fg = *cfg.PlayerFG
			}
			if cfg.PlayerBG != nil && r.Status == "" {
				bg = *cfg.PlayerBG
			}
		}
		cmds = append(cmds, lcd.TextCommand{
			Text:          texts[i],
			X:             dc.LeftPad,
			Y:             y,
			FG:            fg,
			BG:            bg,
			Strikethrough: r.Incapacitated,
			FontSize:      size,
		})
		y += inks[i] + sep
	}
	return cmds
}

// OpenBrowser tries to open a URL in the system browser. It is a variable
// so tests can stub it.
var OpenBrowser = defaultOpenBrowser

func defaultOpenBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		log.Printf("could not open browser: %v (open %s manually)", err, url)
	}
}
