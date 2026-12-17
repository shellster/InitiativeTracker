// Package web serves the tracker's browser interface: a small single-page
// UI on top of a JSON API, mirroring what the LCD shows.
package web

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"

	"initiativetracker/internal/config"
)

// Entity is a player or enemy from the configuration, with the initiative
// number currently shown in the UI. Surprised and Incapacitated are
// per-session effects that are not saved to the configuration.
type Entity struct {
	Name          string `json:"name"`
	Initiative    int    `json:"initiative"`
	Active        bool   `json:"active"`
	Surprised     bool   `json:"surprised"`
	Incapacitated bool   `json:"incapacitated"`
}

// Row is one entry of the built initiative order.
type Row struct {
	Name          string `json:"name"`
	Initiative    int    `json:"initiative"`
	IsEnemy       bool   `json:"isEnemy"`
	Incapacitated bool   `json:"incapacitated"`
}

// rowView is a Row plus its computed display state.
type rowView struct {
	Row
	Status   string `json:"status"` // "up", "deck" or "none"
	InWindow bool   `json:"inWindow"`
	Up       bool   `json:"up"`
}

// state is all mutable tracker state; the server serializes access.
type state struct {
	players []Entity
	enemies []Entity

	enemyBonus int

	built bool
	order []Row
	pos   int
	round int

	// surprise is the ephemeral surprise round: the surprised rows in turn
	// order, with the front (index 0) currently up. It is fully separate
	// from the normal order, so anything done here vanishes when it ends.
	surprise []Row

	dirty bool

	cfg *config.Config
}

func newState() *state {
	return &state{round: 1}
}

// loadFromConfig populates players and enemies from the configuration.
// Range values are rolled once here (enemies add the base bonus); the UI
// then works with fixed numbers, and saving persists what the UI shows.
func (s *state) loadFromConfig(cfg *config.Config) {
	s.cfg = cfg
	s.enemyBonus = cfg.EnemyBonus
	s.players = nil
	s.enemies = nil
	for _, e := range cfg.PlayerOrder {
		s.players = append(s.players, Entity{
			Name:       e.PlainName(),
			Initiative: rollValue(e.Value, 0),
			Active:     !e.Disabled(),
		})
	}
	for _, e := range cfg.EnemyOrder {
		s.enemies = append(s.enemies, Entity{
			Name:       e.PlainName(),
			Initiative: rollValue(e.Value, s.enemyBonus),
			Active:     !e.Disabled(),
		})
	}
	s.rebuild()
}

// rollValue returns the effective initiative for a config value: fixed
// numbers pass through; ranges roll once, adding bonus when asked to.
func rollValue(v config.Value, bonus int) int {
	if v.IsRange() {
		lo, hi := v.Bounds()
		if hi < lo {
			lo, hi = hi, lo
		}
		return lo + rand.Intn(hi-lo+1) + bonus
	}
	return v.Int()
}

// d20 rolls a fresh initiative for a newly added enemy.
func (s *state) d20() int {
	return rand.Intn(20) + 1 + s.enemyBonus
}

// rebuild recomputes the initiative order from the current lists (v1
// semantics: enemies override same-named players; ties favor later list
// entries after the enemy penalty, matching v1's sort-then-reverse).
//
// The combat position carries over: the currently up entity stays up (by
// name), the round counter and surprise state are kept, and incapacitated
// rows keep their marks. Manual reordering resets to the computed order.
// Rebuilding from an empty or unbuilt order starts a fresh encounter.
func (s *state) rebuild() {
	var rows []Row
	index := map[string]int{}
	for _, p := range s.players {
		if !p.Active {
			continue
		}
		rows = append(rows, Row{Name: p.Name, Initiative: p.Initiative})
		index[p.Name] = len(rows) - 1
	}
	for _, e := range s.enemies {
		if !e.Active {
			continue
		}
		if i, ok := index[e.Name]; ok {
			rows[i].Initiative = e.Initiative
			rows[i].IsEnemy = true
			continue
		}
		rows = append(rows, Row{Name: e.Name, Initiative: e.Initiative, IsEnemy: true})
		index[e.Name] = len(rows) - 1
	}
	// Tie-break: who acts first when a player and an enemy share an
	// initiative. The loser of the tie is penalized by one; "random" rolls
	// the winner when the initiative is (re)built.
	enemyPenalty := 1 // default: players win ties
	switch s.cfg.TieBreak {
	case "enemies":
		enemyPenalty = -1
	case "random":
		if rand.Intn(2) == 0 {
			enemyPenalty = -1
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		ki, kj := rows[i].Initiative, rows[j].Initiative
		if rows[i].IsEnemy {
			ki -= enemyPenalty
		}
		if rows[j].IsEnemy {
			kj -= enemyPenalty
		}
		return ki < kj
	})
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}

	// Per-entity session flags carry over to the rows (incapacitated only;
	// surprise membership lives in the separate surprise list).
	flags := map[string]bool{}
	for _, e := range s.players {
		flags[e.Name] = e.Incapacitated
	}
	for _, e := range s.enemies {
		flags[e.Name] = e.Incapacitated
	}
	for i := range rows {
		if f, ok := flags[rows[i].Name]; ok {
			rows[i].Incapacitated = f
		}
	}

	if s.built && len(s.order) > 0 {
		up := s.order[s.pos].Name
		s.order = rows
		s.pos = 0
		for i, r := range rows {
			if r.Name == up {
				s.pos = i
				break
			}
		}
	} else {
		s.order = rows
		s.round = 1
		s.pos = 0
	}
	s.built = len(rows) > 0
	s.moveToFirstActive()
	s.rebuildSurprise()
}

// rebuildSurprise rebuilds the ephemeral surprise round list from the
// flagged entities, in the same initiative order as the normal order. It is
// called after any change to the entities (a manual reorder reorders the
// list in place instead).
func (s *state) rebuildSurprise() {
	// Inactive entities can never be part of the surprise round.
	for i := range s.players {
		if !s.players[i].Active {
			s.players[i].Surprised = false
		}
	}
	for i := range s.enemies {
		if !s.enemies[i].Active {
			s.enemies[i].Surprised = false
		}
	}
	surprised := map[string]bool{}
	for _, p := range s.players {
		if p.Surprised {
			surprised[p.Name] = true
		}
	}
	for _, e := range s.enemies {
		if e.Surprised {
			surprised[e.Name] = true
		}
	}
	s.surprise = nil
	for _, r := range s.order {
		if surprised[r.Name] {
			s.surprise = append(s.surprise, r)
		}
	}
}

// inSurprisePhase reports whether the surprise round is running right now:
// it engages immediately whenever any entity is flagged, and ends when the
// surprise list is emptied.
func (s *state) inSurprisePhase() bool {
	return len(s.surprise) > 0
}

// acting reports whether the row can take a turn now (surprise membership
// is handled by the separate surprise list, not here).
func (s *state) acting(r Row) bool {
	return !r.Incapacitated
}

// moveToFirstActive points pos at the first row that can act, starting at
// the current position and wrapping once.
func (s *state) moveToFirstActive() {
	s.moveToFirstActiveFrom(s.pos)
}

// moveToFirstActiveFrom points pos at the first acting row at or after
// start, wrapping once. A surprise-phase transition restarts the round
// from the top of the acting group (start 0) instead of carrying the
// current turn over.
func (s *state) moveToFirstActiveFrom(start int) {
	if !s.built || len(s.order) == 0 {
		return
	}
	for i := 0; i < len(s.order); i++ {
		if s.acting(s.order[(start+i)%len(s.order)]) {
			s.pos = (start + i) % len(s.order)
			return
		}
	}
}

// restart rewinds the encounter: round one, the first acting entity up,
// incapacitated marks and surprise flags cleared, and the order re-sorted
// by initiative under the current tie-break rule (manual reordering is
// reset, and a random tie-break is re-rolled).
func (s *state) restart() {
	for i := range s.players {
		s.players[i].Incapacitated = false
		s.players[i].Surprised = false
	}
	for i := range s.enemies {
		s.enemies[i].Incapacitated = false
		s.enemies[i].Surprised = false
	}
	s.built = false // force the fresh-encounter path: round one, top of order
	s.rebuild()
}

// nextUp returns the index the initiative moves to on advance, and whether
// the move wraps past the end of the order. The tie-group walk only groups
// rows that can actually act, so an incapacitated entity never consumes a
// tied partner's turn.
func (s *state) nextUp() (index int, wrapped bool) {
	n := len(s.order)
	if !s.built || n == 0 {
		return -1, false
	}
	i := s.pos
	for i+1 < n && s.order[i+1].Initiative == s.order[s.pos].Initiative && s.acting(s.order[i+1]) {
		i++
	}
	for j, steps := i+1, 0; steps <= 2*n; j, steps = j+1, steps+1 {
		if j >= n {
			j = 0
			wrapped = true
		}
		if s.acting(s.order[j]) {
			return j, wrapped
		}
	}
	return -1, false
}

// advance moves the initiative to the next acting entity. During a surprise
// round it instead removes the front (the entity that just acted) from the
// surprise list and unchecks it, so the surprise round shrinks as it plays
// out. The normal order and round counter are never touched by the surprise
// round.
func (s *state) advance() {
	if s.inSurprisePhase() {
		s.surpriseAdvance()
		return
	}
	j, wrapped := s.nextUp()
	if j < 0 {
		return
	}
	if wrapped {
		s.round++
	}
	s.pos = j
}

// surpriseAdvance removes the front of the surprise list and unchecks its
// entity's surprise box. The surprise round ends by itself when the list is
// empty.
func (s *state) surpriseAdvance() {
	if len(s.surprise) == 0 {
		return
	}
	gone := s.surprise[0]
	s.surprise = s.surprise[1:]
	for i := range s.players {
		if s.players[i].Name == gone.Name {
			s.players[i].Surprised = false
		}
	}
	for i := range s.enemies {
		if s.enemies[i].Name == gone.Name {
			s.enemies[i].Surprised = false
		}
	}
}

// prev moves the initiative back to the previous acting entity (the inverse
// of advance, landing at the start of its tie group). Wrapping backwards
// past the start of the order decrements the round (never below one). The
// surprise round only moves forward, so prev is a no-op during it.
func (s *state) prev() {
	if s.inSurprisePhase() {
		return
	}
	n := len(s.order)
	if !s.built || n == 0 {
		return
	}
	for j, steps := s.pos-1, 0; steps <= 2*n; j, steps = j-1, steps+1 {
		if j < 0 {
			j = n - 1
			if s.round > 1 {
				s.round--
			}
		}
		if s.acting(s.order[j]) {
			for j > 0 && s.order[j-1].Initiative == s.order[j].Initiative && s.acting(s.order[j-1]) {
				j--
			}
			s.pos = j
			return
		}
	}
}

// window returns the row indices the LCD shows for the normal round:
// starting at pos and wrapping, with incapacitated rows visible but struck
// through. The surprise round uses the separate surprise list instead.
func (s *state) window(maxRows int) []int {
	n := len(s.order)
	if !s.built || n == 0 {
		return nil
	}
	var out []int
	for i := 0; i < n && len(out) < maxRows; i++ {
		out = append(out, (s.pos+i)%n)
	}
	return out
}

// roundLabel is the human-readable round for the UI.
func (s *state) roundLabel() string {
	if s.inSurprisePhase() {
		return "Surprise Round"
	}
	return fmt.Sprintf("Round %d", s.round)
}

// updatePlayer edits a player's fields. A surprise-flag change rebuilds only
// the surprise list (leaving the normal order and its manual reorder alone);
// any other change rebuilds the whole order.
func (s *state) updatePlayer(name string, initiative *int, active, surprised, incapacitated *bool) bool {
	for i := range s.players {
		if s.players[i].Name == name {
			surpriseOnly := true
			needsSave := false
			if initiative != nil {
				s.players[i].Initiative = *initiative
				surpriseOnly = false
				needsSave = true
			}
			if active != nil {
				s.players[i].Active = *active
				surpriseOnly = false
				needsSave = true
			}
			if surprised != nil {
				s.players[i].Surprised = *surprised
			}
			if incapacitated != nil {
				s.players[i].Incapacitated = *incapacitated
				surpriseOnly = false
			}
			if needsSave {
				s.dirty = true
			}
			if surpriseOnly {
				s.rebuildSurprise()
			} else {
				s.rebuild()
			}
			return true
		}
	}
	return false
}

// addPlayer appends a player. The DM supplies the initiative (real dice);
// when none is given it defaults to 1.
func (s *state) addPlayer(name string, initiative *int) string {
	name = strings.TrimSpace(name)
	if name == "" {
		for i := 1; ; i++ {
			candidate := fmt.Sprintf("Player %d", i)
			taken := false
			for _, p := range s.players {
				if p.Name == candidate {
					taken = true
					break
				}
			}
			if !taken {
				name = candidate
				break
			}
		}
	}
	ini := 1
	if initiative != nil {
		ini = *initiative
	}
	s.players = append(s.players, Entity{Name: name, Initiative: ini, Active: true})
	s.dirty = true
	s.rebuild()
	return name
}

// deletePlayer removes a player from the list.
func (s *state) deletePlayer(name string) bool {
	for i := range s.players {
		if s.players[i].Name == name {
			s.players = append(s.players[:i], s.players[i+1:]...)
			s.dirty = true
			s.rebuild()
			return true
		}
	}
	return false
}

// addEnemy appends an enemy with an auto-rolled initiative (d20 + bonus).
func (s *state) addEnemy(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		for i := 1; ; i++ {
			candidate := fmt.Sprintf("Enemy %d", i)
			taken := false
			for _, e := range s.enemies {
				if e.Name == candidate {
					taken = true
					break
				}
			}
			if !taken {
				name = candidate
				break
			}
		}
	}
	s.enemies = append(s.enemies, Entity{Name: name, Initiative: s.d20(), Active: true})
	s.dirty = true
	s.rebuild()
	return name
}

// updateEnemy edits an enemy's fields. A surprise-flag change rebuilds only
// the surprise list (leaving the normal order and its manual reorder alone);
// any other change rebuilds the whole order.
func (s *state) updateEnemy(name string, initiative *int, active, surprised, incapacitated *bool) bool {
	for i := range s.enemies {
		if s.enemies[i].Name == name {
			surpriseOnly := true
			needsSave := false
			if initiative != nil {
				s.enemies[i].Initiative = *initiative
				surpriseOnly = false
				needsSave = true
			}
			if active != nil {
				s.enemies[i].Active = *active
				surpriseOnly = false
				needsSave = true
			}
			if surprised != nil {
				s.enemies[i].Surprised = *surprised
			}
			if incapacitated != nil {
				s.enemies[i].Incapacitated = *incapacitated
				surpriseOnly = false
			}
			if needsSave {
				s.dirty = true
			}
			if surpriseOnly {
				s.rebuildSurprise()
			} else {
				s.rebuild()
			}
			return true
		}
	}
	return false
}

// deleteEnemy removes an enemy from the list (and from a built order).
func (s *state) deleteEnemy(name string) bool {
	for i := range s.enemies {
		if s.enemies[i].Name == name {
			s.enemies = append(s.enemies[:i], s.enemies[i+1:]...)
			s.dirty = true
			s.rebuild()
			return true
		}
	}
	return false
}

// setIncapacitated toggles an entity's incapacitated state; incapacitated
// rows show struck through and are skipped while the effect lasts.
func (s *state) setIncapacitated(name string, value bool) bool {
	found := false
	for i := range s.players {
		if s.players[i].Name == name {
			s.players[i].Incapacitated = value
			found = true
		}
	}
	for i := range s.enemies {
		if s.enemies[i].Name == name {
			s.enemies[i].Incapacitated = value
			found = true
		}
	}
	if !found {
		return false
	}
	s.rebuild()
	return true
}

// setSurprised flags an entity for a surprise round: it acts (in initiative
// order) before the normal initiative starts. Only the surprise list is
// rebuilt; the normal order is left untouched.
func (s *state) setSurprised(name string, value bool) bool {
	found := false
	for i := range s.players {
		if s.players[i].Name == name && s.players[i].Active {
			s.players[i].Surprised = value
			found = true
		}
	}
	for i := range s.enemies {
		if s.enemies[i].Name == name && s.enemies[i].Active {
			s.enemies[i].Surprised = value
			found = true
		}
	}
	if !found {
		return false
	}
	s.rebuildSurprise()
	return true
}

// setGroupSurprised flags (or clears) every active player or every active
// enemy for a surprise round. Only the surprise list is rebuilt; the normal
// order is left untouched.
func (s *state) setGroupSurprised(enemies, value bool) {
	if enemies {
		for i := range s.enemies {
			if s.enemies[i].Active {
				s.enemies[i].Surprised = value
			}
		}
	} else {
		for i := range s.players {
			if s.players[i].Active {
				s.players[i].Surprised = value
			}
		}
	}
	s.rebuildSurprise()
}

// removeRow deletes a row from the built order entirely.
func (s *state) removeRow(name string) bool {
	for i := range s.order {
		if s.order[i].Name == name {
			s.order = append(s.order[:i], s.order[i+1:]...)
			if s.pos >= len(s.order) {
				s.pos = 0
			} else if i < s.pos {
				s.pos--
			}
			if len(s.order) == 0 {
				s.built = false
			} else {
				s.moveToFirstActive()
			}
			for j := range s.surprise {
				if s.surprise[j].Name == name {
					s.surprise = append(s.surprise[:j], s.surprise[j+1:]...)
					break
				}
			}
			return true
		}
	}
	return false
}

// reorder applies a manual drag-and-drop order. During a surprise round it
// reorders only the surprise list; otherwise it reorders the normal order
// (the top of the dragged arrangement becomes up).
func (s *state) reorder(names []string) bool {
	if s.inSurprisePhase() {
		return s.reorderSurprise(names)
	}
	return s.reorderNormal(names)
}

// reorderNormal applies a manual drag-and-drop order to the normal
// initiative. The top of the dragged arrangement becomes up (the first
// acting row), so a drag is reflected on the screen instead of the old
// current turn rotating back to the top.
func (s *state) reorderNormal(names []string) bool {
	if len(names) != len(s.order) {
		return false
	}
	byName := map[string]Row{}
	for _, r := range s.order {
		byName[r.Name] = r
	}
	rows := make([]Row, 0, len(names))
	seen := map[string]bool{}
	for _, n := range names {
		r, ok := byName[n]
		if !ok || seen[n] {
			return false
		}
		seen[n] = true
		rows = append(rows, r)
	}
	s.order = rows
	s.pos = 0
	s.moveToFirstActive()
	return true
}

// reorderSurprise applies a manual drag-and-drop order to the surprise
// round only; the normal order is untouched.
func (s *state) reorderSurprise(names []string) bool {
	if len(names) != len(s.surprise) {
		return false
	}
	byName := map[string]Row{}
	for _, r := range s.surprise {
		byName[r.Name] = r
	}
	rows := make([]Row, 0, len(names))
	seen := map[string]bool{}
	for _, n := range names {
		r, ok := byName[n]
		if !ok || seen[n] {
			return false
		}
		seen[n] = true
		rows = append(rows, r)
	}
	s.surprise = rows
	return true
}

// toConfig converts the current state back into a configuration for saving.
func (s *state) toConfig() *config.Config {
	cfg := *s.cfg
	cfg.EnemyBonus = s.enemyBonus
	cfg.PlayerOrder = entitiesToOrder(s.players)
	cfg.EnemyOrder = entitiesToOrder(s.enemies)
	return &cfg
}

func entitiesToOrder(entities []Entity) []config.OrderEntry {
	out := make([]config.OrderEntry, 0, len(entities))
	for _, e := range entities {
		name := e.Name
		if !e.Active {
			name = "-" + name
		}
		out = append(out, config.OrderEntry{Name: name, Value: config.Fixed(e.Initiative)})
	}
	return out
}

// windowStatuses computes the normal-round window row indices and their
// display statuses: the leading rows sharing the up row's initiative are
// "up"; the following distinct initiative group is "deck".
func (s *state) windowStatuses(maxRows int) (idx []int, status map[int]string) {
	idx = s.window(maxRows)
	status = map[int]string{}
	if len(idx) == 0 {
		return
	}
	// The up group is the run of rows that act together with pos (same
	// initiative, consecutive, able to act) — never rows picked up again
	// by the wrapped display window or incapacitated rows.
	upVal := s.order[s.pos].Initiative
	for d := s.pos; d < len(s.order) && s.order[d].Initiative == upVal && s.acting(s.order[d]); d++ {
		status[d] = "up"
	}
	// The deck group is the group that acts after the current one, so
	// incapacitated rows are never highlighted.
	if deck, _ := s.nextUp(); deck >= 0 && deck != s.pos {
		deckVal := s.order[deck].Initiative
		for d := deck; d < len(s.order) && s.order[d].Initiative == deckVal; d++ {
			if s.acting(s.order[d]) && status[d] == "" {
				status[d] = "deck"
			}
		}
	}
	return
}

// surpriseRows returns the surprise round rows in turn order: the front is
// up and the next is on deck. Each is a full participant of the ephemeral
// surprise list.
func (s *state) surpriseRows() []rowView {
	out := make([]rowView, 0, len(s.surprise))
	for i, r := range s.surprise {
		status := ""
		if i == 0 {
			status = "up"
		} else if i == 1 {
			status = "deck"
		}
		out = append(out, rowView{Row: r, Status: status, InWindow: true, Up: status == "up"})
	}
	return out
}

// windowRows returns the LCD window rows in display order with statuses: the
// surprise list during a surprise round, otherwise the normal window.
func (s *state) windowRows(maxRows int) []rowView {
	if s.inSurprisePhase() {
		rows := s.surpriseRows()
		if len(rows) > maxRows {
			rows = rows[:maxRows]
		}
		return rows
	}
	idx, status := s.windowStatuses(maxRows)
	out := make([]rowView, 0, len(idx))
	for _, i := range idx {
		out = append(out, rowView{Row: s.order[i], Status: status[i], InWindow: true, Up: status[i] == "up"})
	}
	return out
}

// view computes the full JSON state for the UI.
func (s *state) view(maxRows int) map[string]any {
	surpriseViews := s.surpriseRows()

	views := make([]rowView, len(s.order))
	windowViews := make([]rowView, 0)
	if s.inSurprisePhase() {
		// During the surprise round the normal order carries no up/deck
		// status; the surprise list owns the current turn. The window is
		// the surprise list itself.
		for i, r := range s.order {
			views[i] = rowView{Row: r}
		}
		windowViews = surpriseViews
		if len(windowViews) > maxRows {
			windowViews = windowViews[:maxRows]
		}
	} else {
		idx, status := s.windowStatuses(maxRows)
		windowSet := map[int]bool{}
		for _, i := range idx {
			windowSet[i] = true
		}
		for i, r := range s.order {
			views[i] = rowView{Row: r, Status: status[i], InWindow: windowSet[i], Up: status[i] == "up"}
		}
		// The window must be listed in display order (starting at pos,
		// wrapping around the end of the order), not order-index order.
		for _, i := range idx {
			windowViews = append(windowViews, views[i])
		}
	}
	players := make([]Entity, len(s.players))
	copy(players, s.players)
	enemies := make([]Entity, len(s.enemies))
	copy(enemies, s.enemies)
	return map[string]any{
		"players":    players,
		"enemies":    enemies,
		"enemyBonus": s.enemyBonus,
		"built":      s.built,
		"order":      views,
		"window":     windowViews,
		"surprise":   surpriseViews,
		"round":      s.roundLabel(),
		"dirty":      s.dirty,
	}
}
