package web

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"initiativetracker/internal/config"
)

func buildState(t *testing.T, players, enemies [][2]any, surpriseE, surpriseP bool) *state {
	t.Helper()
	cfg := &config.Config{}
	st := newState()
	st.loadFromConfig(cfg)
	for _, p := range players {
		st.players = append(st.players, Entity{Name: p[0].(string), Initiative: p[1].(int), Active: true})
	}
	for _, e := range enemies {
		st.enemies = append(st.enemies, Entity{Name: e[0].(string), Initiative: e[1].(int), Active: true})
	}
	if surpriseE {
		for i := range st.enemies {
			st.enemies[i].Surprised = true
		}
	}
	if surpriseP {
		for i := range st.players {
			st.players[i].Surprised = true
		}
	}
	st.rebuild()
	return st
}

func names(st *state) []string {
	out := make([]string, len(st.order))
	for i, r := range st.order {
		out[i] = r.Name
	}
	return out
}

func upName(st *state) string {
	return upNames(st)[0]
}

func upNames(st *state) []string {
	if st.inSurprisePhase() {
		rows := st.surpriseRows()
		if len(rows) > 0 {
			return []string{rows[0].Name}
		}
	}
	var out []string
	for _, v := range st.view(5)["order"].([]rowView) {
		if v.Status == "up" {
			out = append(out, v.Name)
		}
	}
	return out
}

// walkRound advances until the round label changes, collecting every entity
// that was up (ties act as one group).
func walkRound(st *state, t *testing.T) []string {
	t.Helper()
	start := st.roundLabel()
	var visited []string
	for i := 0; i < len(st.order)*3+10; i++ {
		visited = append(visited, upNames(st)...)
		st.advance()
		if st.roundLabel() != start {
			return visited
		}
	}
	t.Fatal("round never ended")
	return nil
}

func boolPtr(b bool) *bool { return &b }

// ---- build and ordering ----

func TestBuildSortsByInitiativeAndTieSemantics(t *testing.T) {
	// Player 15 beats enemy 15; enemy 16 ties player 15 and goes first (v1
	// sort-then-reverse semantics).
	st := buildState(t,
		[][2]any{{"P15", 15}, {"P20", 20}},
		[][2]any{{"E15", 15}, {"E16", 16}},
		false, false)
	want := []string{"P20", "E16", "P15", "E15"}
	got := names(st)
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}

func TestBuildEnemyOverridesSameNamedPlayer(t *testing.T) {
	st := buildState(t,
		[][2]any{{"Spy", 20}},
		[][2]any{{"Spy", 10}},
		false, false)
	if len(st.order) != 1 {
		t.Fatalf("rows = %d, want 1 (same name merges)", len(st.order))
	}
	if !st.order[0].IsEnemy || st.order[0].Initiative != 10 {
		t.Fatalf("merged row = %+v, want enemy with initiative 10", st.order[0])
	}
}

func TestBuildInactiveEntitiesAreExcluded(t *testing.T) {
	st := buildState(t,
		[][2]any{{"A", 20}},
		nil, false, false)
	st.updatePlayer("A", nil, boolPtr(false), nil, nil)
	st.rebuild()
	if st.built {
		t.Fatal("order with no active entities should not be built")
	}
}

// ---- advancing ----

func TestAdvanceTieGroupAndWrap(t *testing.T) {
	// A and B tie at 20: v1's sort-then-reverse puts B first (tied players
	// act in reverse config order), and the tie acts as one group.
	st := buildState(t,
		[][2]any{{"A", 20}, {"B", 20}, {"C", 10}},
		nil, false, false)
	if upName(st) != "B" {
		t.Fatalf("up = %q, want B", upName(st))
	}
	st.advance() // B and A (tie) act together
	if upName(st) != "C" {
		t.Fatalf("up = %q, want C", upName(st))
	}
	st.advance() // wraps
	if upName(st) != "B" {
		t.Fatalf("up = %q, want B after wrap", upName(st))
	}
	if st.round != 2 {
		t.Fatalf("round = %d, want 2", st.round)
	}
}

func TestIncapacitatedRowsAreSkipped(t *testing.T) {
	st := buildState(t,
		[][2]any{{"A", 20}, {"B", 15}, {"C", 10}},
		nil, false, false)
	st.advance() // B up
	st.setIncapacitated("B", true)
	if upName(st) != "C" {
		t.Fatalf("up = %q, want C (B incapacitated)", upName(st))
	}
	st.advance()
	if upName(st) != "A" {
		t.Fatalf("up = %q, want A (B skipped on wrap)", upName(st))
	}
	st.setIncapacitated("B", false)
	st.advance()
	if upName(st) != "B" {
		t.Fatalf("up = %q, want B after revival", upName(st))
	}
}

// ---- surprise rounds ----

func TestSurpriseRoundForEnemiesOnly(t *testing.T) {
	st := buildState(t,
		[][2]any{{"P", 20}},
		[][2]any{{"E1", 18}, {"E2", 11}},
		true, false)
	if st.roundLabel() != "Surprise Round" {
		t.Fatalf("round = %q, want Surprise Round", st.roundLabel())
	}
	if upName(st) != "E1" {
		t.Fatalf("up = %q, want E1", upName(st))
	}
	st.advance()
	if upName(st) != "E2" {
		t.Fatalf("up = %q, want E2", upName(st))
	}
	st.advance() // surprise round over: normal rounds start at the top
	if st.roundLabel() != "Round 1" {
		t.Fatalf("round = %q, want Round 1", st.roundLabel())
	}
	if upName(st) != "P" {
		t.Fatalf("up = %q, want P", upName(st))
	}
}

func TestSurpriseWithNoMembersFallsBackToNormalRound(t *testing.T) {
	st := buildState(t,
		[][2]any{{"P", 20}},
		nil, // no enemies at all
		true, false)
	if st.roundLabel() != "Round 1" {
		t.Fatalf("round = %q, want Round 1 (empty surprise group is skipped)", st.roundLabel())
	}
}

func TestSurpriseLandsOnFirstNormalEntity(t *testing.T) {
	st := buildState(t,
		[][2]any{{"P1", 20}, {"P2", 15}},
		[][2]any{{"E1", 18}, {"E2", 14}, {"E3", 11}},
		true, false)
	// Order: P1(20), E1(18), P2(15), E2(14), E3(11).
	for i := 0; i < 3; i++ {
		if up := upName(st); up != fmt.Sprintf("E%d", i+1) {
			t.Fatalf("advance %d: up = %q, want E%d", i, up, i+1)
		}
		st.advance()
	}
	if st.roundLabel() != "Round 1" {
		t.Fatalf("round = %q, want Round 1", st.roundLabel())
	}
	if up := upName(st); up != "P1" {
		t.Fatalf("after transition up = %q, want P1 (first in normal order)", up)
	}
}

// ---- prev ----

func TestPrevUndoesAdvance(t *testing.T) {
	st := buildState(t,
		[][2]any{{"A", 20}, {"B", 15}, {"C", 10}},
		nil, false, false)
	st.advance() // B
	st.advance() // C
	st.advance() // wrap -> A, round 2
	if upName(st) != "A" || st.round != 2 {
		t.Fatalf("up = %q round = %d, want A round 2", upName(st), st.round)
	}
	st.prev() // back to C: its last turn was the end of round 1
	if upName(st) != "C" || st.round != 1 {
		t.Fatalf("up = %q round = %d, want C round 1", upName(st), st.round)
	}
	st.prev() // B
	if upName(st) != "B" {
		t.Fatalf("up = %q, want B", upName(st))
	}
	st.prev() // A
	if upName(st) != "A" || st.round != 1 {
		t.Fatalf("up = %q round = %d, want A round 1", upName(st), st.round)
	}
	st.prev() // wraps backwards to C, round stays 1
	if upName(st) != "C" || st.round != 1 {
		t.Fatalf("up = %q round = %d, want C round 1 (floor)", upName(st), st.round)
	}
}

func TestPrevLandsAtTieGroupStart(t *testing.T) {
	// B and A tie at 20 (B first); prev from C must land on B, not A.
	st := buildState(t,
		[][2]any{{"A", 20}, {"B", 20}, {"C", 10}},
		nil, false, false)
	st.advance() // tie group B+A -> C
	st.prev()
	if upName(st) != "B" {
		t.Fatalf("up = %q, want B (start of tie group)", upName(st))
	}
}

func TestPrevAfterSurpriseRoundWalksNormalOrder(t *testing.T) {
	st := buildState(t,
		[][2]any{{"P", 20}},
		[][2]any{{"E1", 18}},
		true, false)
	st.advance() // surprise round consumed -> P up, Round 1
	if st.roundLabel() != "Round 1" || upName(st) != "P" {
		t.Fatalf("round = %q up = %q, want Round 1 / P", st.roundLabel(), upName(st))
	}
	// The flags cleared with the round: prev walks the normal order.
	st.prev()
	if st.roundLabel() != "Round 1" || upName(st) != "E1" {
		t.Fatalf("round = %q up = %q, want Round 1 / E1 (normal order)", st.roundLabel(), upName(st))
	}
}

func TestSurpriseRoundClearsFlagsWhenConsumed(t *testing.T) {
	st := buildState(t,
		[][2]any{{"P", 20}},
		[][2]any{{"E1", 18}},
		true, false)
	if st.roundLabel() != "Surprise Round" {
		t.Fatalf("round = %q, want Surprise Round (immediate engagement)", st.roundLabel())
	}
	st.advance()
	// Consuming the surprise round clears the flags and does not burn a
	// round number.
	if st.roundLabel() != "Round 1" {
		t.Fatalf("round = %q, want Round 1", st.roundLabel())
	}
	for _, e := range st.enemies {
		if e.Surprised {
			t.Fatal("enemy surprise flag should clear when the round is consumed")
		}
	}
	// Flagging again re-engages the surprise round immediately.
	st.setSurprised("E1", true)
	if st.roundLabel() != "Surprise Round" || upName(st) != "E1" {
		t.Fatalf("round = %q up = %q, want Surprise Round / E1 re-engaged", st.roundLabel(), upName(st))
	}
}

func TestSurpriseRoundIsEphemeral(t *testing.T) {
	st := buildState(t,
		[][2]any{{"P1", 20}, {"P2", 15}},
		[][2]any{{"E1", 18}, {"E2", 11}},
		false, false)
	// A manual reorder of the normal order before the surprise round.
	st.reorder([]string{"P1", "P2", "E1", "E2"})
	before := names(st)

	// Flag enemies, then reorder the surprise round.
	st.setGroupSurprised(true, true)
	if !st.reorder([]string{"E2", "E1"}) {
		t.Fatal("surprise reorder failed")
	}
	// The normal order must be untouched by anything the surprise round does.
	if fmt.Sprint(names(st)) != fmt.Sprint(before) {
		t.Fatalf("normal order changed during the surprise round: %v -> %v", before, names(st))
	}
	// Play the surprise round through.
	if upName(st) != "E2" {
		t.Fatalf("up = %q, want E2 (reordered surprise front)", upName(st))
	}
	st.advance()
	if upName(st) != "E1" {
		t.Fatalf("up = %q, want E1", upName(st))
	}
	st.advance()
	if st.inSurprisePhase() {
		t.Fatal("surprise round should be over")
	}
	// The normal order (with its pre-surprise reorder) is restored exactly.
	if fmt.Sprint(names(st)) != fmt.Sprint(before) {
		t.Fatalf("normal order not restored: %v, want %v", names(st), before)
	}
}

func TestSurpriseRemovesEntityAndUnchecksAsItGoes(t *testing.T) {
	st := buildState(t,
		[][2]any{{"P", 20}},
		[][2]any{{"E1", 18}, {"E2", 11}},
		true, false)
	if upName(st) != "E1" {
		t.Fatalf("up = %q, want E1", upName(st))
	}
	st.advance()
	// E1 has acted: it leaves the surprise round and its box unchecks.
	if upName(st) != "E2" {
		t.Fatalf("up = %q, want E2", upName(st))
	}
	for _, e := range st.enemies {
		if e.Name == "E1" && e.Surprised {
			t.Fatal("E1 should be unchecked after acting")
		}
		if e.Name == "E2" && !e.Surprised {
			t.Fatal("E2 should still be surprised")
		}
	}
	st.advance()
	if st.inSurprisePhase() {
		t.Fatal("surprise round should end after the last entity acts")
	}
	for _, e := range st.enemies {
		if e.Surprised {
			t.Fatalf("%s still surprised after the surprise round", e.Name)
		}
	}
}

func TestNewSurpriseRoundStartsFreshInInitiativeOrder(t *testing.T) {
	st := buildState(t,
		[][2]any{{"P", 20}},
		[][2]any{{"E1", 18}, {"E2", 11}},
		true, false)
	// Reorder the surprise round, then play it through.
	st.reorder([]string{"E2", "E1"})
	st.advance()
	st.advance()
	if st.inSurprisePhase() {
		t.Fatal("surprise round should be over")
	}
	// A brand-new surprise round starts fresh in initiative order.
	st.setGroupSurprised(true, true)
	got := make([]string, 0, len(st.surprise))
	for _, r := range st.surprise {
		got = append(got, r.Name)
	}
	if fmt.Sprint(got) != "[E1 E2]" {
		t.Fatalf("new surprise round order = %v, want [E1 E2] (initiative order)", got)
	}
}

// ---- rows: delete, reorder ----

func TestRemoveRowAdjustsPosition(t *testing.T) {
	st := buildState(t,
		[][2]any{{"A", 20}, {"B", 15}, {"C", 10}},
		nil, false, false)
	st.advance() // B up
	st.removeRow("A")
	if upName(st) != "B" {
		t.Fatalf("up = %q, want B after deleting earlier row", upName(st))
	}
	st.removeRow("B")
	if upName(st) != "C" {
		t.Fatalf("up = %q, want C after deleting current row", upName(st))
	}
}

func TestReorderMovesUpToTopAndBuildResets(t *testing.T) {
	st := buildState(t,
		[][2]any{{"A", 20}, {"B", 15}, {"C", 10}},
		nil, false, false)
	st.advance() // B up
	if !st.reorder([]string{"C", "A", "B"}) {
		t.Fatal("reorder failed")
	}
	if upName(st) != "C" {
		t.Fatalf("up = %q, want C (top of the reordered list) after reorder", upName(st))
	}
	st.rebuild() // back to default order
	got := names(st)
	if got[0] != "A" || got[1] != "B" || got[2] != "C" {
		t.Fatalf("order after rebuild = %v", got)
	}
}

func TestReorderRejectsIncompleteOrDuplicatedLists(t *testing.T) {
	st := buildState(t,
		[][2]any{{"A", 20}, {"B", 15}, {"C", 10}},
		nil, false, false)
	if st.reorder([]string{"A", "B"}) {
		t.Fatal("reorder with missing row should fail")
	}
	if st.reorder([]string{"A", "B", "B"}) {
		t.Fatal("reorder with duplicate row should fail")
	}
	if st.reorder([]string{"A", "B", "A"}) {
		t.Fatal("reorder with duplicate row should fail")
	}
	if !st.reorder([]string{"B", "C", "A"}) {
		t.Fatal("valid reorder should succeed")
	}
}

// ---- fairness: the invariant that catches every skip ----

// TestFairnessEveryActingEntityActsOncePerRound sweeps surprise flags,
// incapacitated rows and ties: in every round each entity that can act is
// up exactly once, in order.
func TestFairnessEveryActingEntityActsOncePerRound(t *testing.T) {
	cases := []struct {
		name             string
		players, enemies [][2]any
		surpriseE, surpP bool
		incap            []string
	}{
		{"plain", [][2]any{{"A", 20}, {"B", 15}, {"C", 10}}, [][2]any{{"E1", 18}}, false, false, nil},
		{"enemy surprise", [][2]any{{"A", 20}, {"B", 15}}, [][2]any{{"E1", 18}, {"E2", 11}}, true, false, nil},
		{"player surprise", [][2]any{{"A", 20}, {"B", 15}}, [][2]any{{"E1", 18}}, false, true, nil},
		{"both surprise", [][2]any{{"A", 20}, {"B", 15}}, [][2]any{{"E1", 18}}, true, true, nil},
		{"incapacitated", [][2]any{{"A", 20}, {"B", 15}, {"C", 10}}, [][2]any{{"E1", 18}}, false, false, []string{"B"}},
		{"enemy surprise + incapacitated player", [][2]any{{"A", 20}, {"B", 15}}, [][2]any{{"E1", 18}, {"E2", 11}}, true, false, []string{"A"}},
		{"tie group", [][2]any{{"A", 20}, {"B", 20}, {"C", 10}}, [][2]any{{"E1", 20}}, false, false, nil},
		{"tie group with incapacitated middle", [][2]any{{"A", 20}, {"B", 20}, {"C", 20}}, nil, false, false, []string{"B"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := buildState(t, tc.players, tc.enemies, tc.surpriseE, tc.surpP)
			for _, name := range tc.incap {
				st.setIncapacitated(name, true)
			}

			var wantSurprise []string
			for _, r := range st.surprise {
				if !r.Incapacitated {
					wantSurprise = append(wantSurprise, r.Name)
				}
			}
			if st.inSurprisePhase() {
				got := walkRound(st, t)
				if fmt.Sprint(got) != fmt.Sprint(wantSurprise) {
					t.Fatalf("surprise round actors = %v, want %v", got, wantSurprise)
				}
			}
			// Normal rounds: every non-incapacitated row acts once, in order.
			var wantNormal []string
			for _, r := range st.order {
				if !r.Incapacitated {
					wantNormal = append(wantNormal, r.Name)
				}
			}
			for round := 0; round < 2; round++ {
				if st.inSurprisePhase() {
					t.Fatal("surprise phase should be over")
				}
				got := walkRound(st, t)
				if fmt.Sprint(got) != fmt.Sprint(wantNormal) {
					t.Fatalf("normal round %d actors = %v, want %v", round+1, got, wantNormal)
				}
			}
		})
	}
}

// TestTieAcrossPhaseBoundaryPreservesBothTurns: a player tied with the
// last enemy is skipped during the enemy surprise round, then acts together
// with it in the normal round — the tie must never silently consume a turn.
func TestTieAcrossPhaseBoundaryPreservesBothTurns(t *testing.T) {
	// Manually reorder the normal order so a player sits right after an
	// enemy it ties with, then flag the enemies for a surprise round.
	st := buildState(t,
		[][2]any{{"P", 18}},
		[][2]any{{"E1", 20}, {"E2", 18}},
		false, false)
	st.reorder([]string{"E1", "E2", "P"}) // P(18) directly after E2(18)
	st.setGroupSurprised(true, true)

	// Surprise round: E1 then E2 act; P must never be marked up.
	if upName(st) != "E1" {
		t.Fatalf("up = %q, want E1", upName(st))
	}
	st.advance()
	if got := upNames(st); len(got) != 1 || got[0] != "E2" {
		t.Fatalf("up = %v, want only E2 (P cannot act in the surprise round)", got)
	}
	st.advance() // E2 is the last enemy: transition to normal rounds
	if st.roundLabel() != "Round 1" {
		t.Fatalf("round = %q, want Round 1", st.roundLabel())
	}
	if upName(st) != "E1" {
		t.Fatalf("up = %q, want E1 (first in normal initiative)", upName(st))
	}
	st.advance() // E1 -> E2, and P acts together with E2 (tie group)
	if got := upNames(st); fmt.Sprint(got) != "[E2 P]" {
		t.Fatalf("up = %v, want [E2 P] (tied pair acts together, neither turn lost)", got)
	}
}

// TestIncapacitatedMiddleOfTieGroupKeepsPartnersTurns: incapacitating the
// middle of a tied trio must not burn the third entity's turn.
func TestIncapacitatedMiddleOfTieGroupKeepsPartnersTurns(t *testing.T) {
	st := buildState(t,
		[][2]any{{"A", 20}, {"B", 20}, {"C", 20}, {"D", 10}},
		nil, false, false)
	st.setIncapacitated("B", true)
	seen := map[string]bool{}
	for i := 0; i < 4; i++ {
		seen[upName(st)] = true
		st.advance()
	}
	for _, want := range []string{"C", "A", "D"} {
		if !seen[want] {
			t.Fatalf("%q never got a turn; actors seen: %v", want, seen)
		}
	}
	if seen["B"] {
		t.Fatal("incapacitated B must not act")
	}
}

// ---- display invariants ----

// TestWindowStartsAtUpRowAndNeverShowsIncapacitatedAsUp checks the
// invariants the LCD relies on.
func TestWindowStartsAtUpRowAndNeverShowsIncapacitatedAsUp(t *testing.T) {
	st := buildState(t,
		[][2]any{{"A", 20}, {"B", 15}, {"C", 10}, {"D", 5}},
		nil, false, false)
	st.setIncapacitated("B", true)
	for i := 0; i < 12; i++ {
		win := st.windowRows(5)
		if len(win) == 0 {
			t.Fatalf("iteration %d: empty window", i)
		}
		if win[0].Status != "up" {
			t.Fatalf("iteration %d: first window row %q is %q, want up", i, win[0].Name, win[0].Status)
		}
		for _, w := range win {
			if w.Status == "up" && w.Incapacitated {
				t.Fatalf("iteration %d: incapacitated %q marked up", i, w.Name)
			}
		}
		st.advance()
	}
}

// TestWindowShowsOnlyPhaseMembersDuringSurprise verifies the LCD shows only
// the surprised group during the surprise round (incapacitated members stay
// visible, struck through).
func TestWindowShowsOnlyPhaseMembersDuringSurprise(t *testing.T) {
	st := buildState(t,
		[][2]any{{"P1", 20}, {"P2", 15}},
		[][2]any{{"E1", 18}, {"E2", 11}},
		true, false)
	st.setIncapacitated("E1", true)
	for i := 0; i < 3 && st.inSurprisePhase(); i++ {
		for _, w := range st.windowRows(5) {
			if !w.IsEnemy {
				t.Fatalf("iteration %d: player %q visible during enemy surprise round", i, w.Name)
			}
		}
		st.advance()
	}
}

func TestWindowRespectsMaxRowsAndWraps(t *testing.T) {
	st := buildState(t,
		[][2]any{{"A", 50}, {"B", 40}, {"C", 30}, {"D", 20}, {"E", 10}, {"F", 5}},
		nil, false, false)
	st.advance() // B up
	win := st.windowRows(3)
	if len(win) != 3 {
		t.Fatalf("window rows = %d, want 3", len(win))
	}
	if win[0].Name != "B" || win[1].Name != "C" || win[2].Name != "D" {
		t.Fatalf("window = %v, want B C D", namesOf(win))
	}
	// Near the end of the order the window wraps around.
	for i := 0; i < 4; i++ {
		st.advance()
	}
	win = st.windowRows(3)
	if win[0].Name != "F" || win[1].Name != "A" || win[2].Name != "B" {
		t.Fatalf("wrapped window = %v, want F A B", namesOf(win))
	}
}

func namesOf(rows []rowView) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Name
	}
	return out
}

func TestStatusesUpThenDeck(t *testing.T) {
	st := buildState(t,
		[][2]any{{"A", 20}, {"B", 20}, {"C", 15}, {"D", 15}, {"E", 10}},
		nil, false, false)
	win := st.windowRows(5)
	// A and B tie (B first per v1 semantics): both up. C and D tie: deck.
	if win[0].Status != "up" || win[1].Status != "up" {
		t.Fatalf("statuses = %v %v, want up up", win[0].Status, win[1].Status)
	}
	if win[2].Status != "deck" || win[3].Status != "deck" {
		t.Fatalf("statuses = %v %v, want deck deck", win[2].Status, win[3].Status)
	}
	if win[4].Status != "" {
		t.Fatalf("status = %q, want none", win[4].Status)
	}
}

// TestViewWindowInDisplayOrderWhenWrapped pins the wrong-order bug: the
// API's window list must be in display order (from pos, wrapping around),
// matching exactly what the LCD draws.
func TestViewWindowInDisplayOrderWhenWrapped(t *testing.T) {
	st := buildState(t,
		[][2]any{{"A", 50}, {"B", 40}, {"C", 30}, {"D", 20}, {"E", 10}, {"F", 5}},
		nil, false, false)
	for i := 0; i < 5; i++ {
		st.advance()
	} // F up (last row); the window wraps: F, A, B, C, D
	v := st.view(5)
	raw, _ := json.Marshal(v["window"])
	var win []rowView
	_ = json.Unmarshal(raw, &win)
	want := []string{"F", "A", "B", "C", "D"}
	if len(win) != len(want) {
		t.Fatalf("window = %v", namesOf(win))
	}
	for i := range want {
		if win[i].Name != want[i] {
			t.Fatalf("window = %v, want %v (display order after wrap)", namesOf(win), want)
		}
	}
	// The window must match the LCD's own row list exactly.
	lcdRows := namesOf(st.windowRows(5))
	if fmt.Sprint(lcdRows) != fmt.Sprint(want) {
		t.Fatalf("LCD rows = %v, want %v", lcdRows, want)
	}
}

func TestRebuildPreservesCombatState(t *testing.T) {
	st := buildState(t,
		[][2]any{{"A", 20}, {"B", 15}, {"C", 10}},
		nil, false, false)
	st.advance() // B up
	st.advance() // C up
	st.advance() // wrap: A up, round 2
	st.setIncapacitated("B", true)

	// The DM tweaks an initiative mid-combat: the encounter position,
	// round and incapacitated marks carry over.
	st.updatePlayer("A", intPtr(18), nil, nil, nil)
	if st.round != 2 {
		t.Fatalf("round = %d, want 2 (rebuild must not restart the encounter)", st.round)
	}
	if upName(st) != "A" {
		t.Fatalf("up = %q, want A (position preserved by name)", upName(st))
	}
	for _, r := range st.order {
		if r.Name == "B" && !r.Incapacitated {
			t.Fatal("B should stay incapacitated across rebuilds")
		}
	}
	// The edited initiative re-sorts the order.
	st.updatePlayer("A", intPtr(8), nil, nil, nil)
	if got := names(st); got[2] != "A" {
		t.Fatalf("order = %v, want A last after dropping to 8", got)
	}
}

func TestRebuildFromEmptyStartsFreshEncounter(t *testing.T) {
	st := buildState(t,
		[][2]any{{"A", 20}},
		[][2]any{{"E", 18}},
		true, false)
	st.advance() // surprise round consumed; the round number is untouched
	if st.round != 1 {
		t.Fatalf("round = %d, want 1 (the surprise round is a bonus round)", st.round)
	}
	// Everyone leaves: the order empties and the state unbuilds.
	st.updatePlayer("A", nil, boolPtr(false), nil, nil)
	st.deleteEnemy("E")
	if st.built {
		t.Fatal("empty lists should unbuild the order")
	}
	// New encounter: fresh round one; flag the new enemy for surprise.
	st.updatePlayer("A", nil, boolPtr(true), nil, nil)
	st.addEnemy("E2")
	st.setSurprised("E2", true)
	if st.roundLabel() != "Surprise Round" {
		t.Fatalf("round = %q, want Surprise Round for the new encounter", st.roundLabel())
	}
	if upName(st) != "E2" {
		t.Fatalf("up = %q, want E2 (enemies act first in their surprise round)", upName(st))
	}
}

func TestRestartRewindsEncounter(t *testing.T) {
	st := buildState(t,
		[][2]any{{"A", 20}, {"B", 15}, {"C", 10}},
		nil, false, false)
	st.advance()
	st.advance()
	st.advance() // wrap: round 2
	st.setIncapacitated("B", true)
	st.restart()
	if st.round != 1 || upName(st) != "A" {
		t.Fatalf("after restart: round = %d up = %q, want 1 / A", st.round, upName(st))
	}
	for _, r := range st.order {
		if r.Incapacitated {
			t.Fatal("restart should clear incapacitated marks")
		}
	}
}

func intPtr(n int) *int { return &n }

func TestTieBreakEnemiesWinTies(t *testing.T) {
	st := buildState(t,
		[][2]any{{"P", 15}},
		[][2]any{{"E", 15}},
		false, false)
	st.cfg.TieBreak = "enemies"
	st.rebuild()
	if got := names(st); got[0] != "E" || got[1] != "P" {
		t.Fatalf("order = %v, want the enemy first on a tie", got)
	}
}

func TestTieBreakPlayersWinTies(t *testing.T) {
	st := buildState(t,
		[][2]any{{"P", 15}},
		[][2]any{{"E", 15}},
		false, false)
	if got := names(st); got[0] != "P" || got[1] != "E" {
		t.Fatalf("order = %v, want the player first on a tie (default)", got)
	}
}

func TestTieBreakRandomKeepsInitiativeOrder(t *testing.T) {
	// Random must still produce a strictly initiative-descending order.
	for i := 0; i < 20; i++ {
		st := buildState(t,
			[][2]any{{"P1", 20}, {"P2", 15}},
			[][2]any{{"E1", 15}, {"E2", 10}},
			false, false)
		st.cfg.TieBreak = "random"
		st.rebuild()
		for j := 1; j < len(st.order); j++ {
			if st.order[j-1].Initiative < st.order[j].Initiative {
				t.Fatalf("iteration %d: order = %v (not initiative-descending)", i, names(st))
			}
		}
		// The tie P2/E1 resolves either way, consistently within one build.
	}
}

func TestRestartResortsUnderTieBreak(t *testing.T) {
	st := buildState(t,
		[][2]any{{"P", 15}},
		[][2]any{{"E", 15}},
		false, false)
	st.cfg.TieBreak = "enemies"
	st.rebuild()
	if got := names(st); got[0] != "E" {
		t.Fatalf("setup: tie break not applied, order = %v", got)
	}
	// Manually drag the player to the front, mid-encounter.
	st.reorder([]string{"P", "E"})
	if got := names(st); got[0] != "P" {
		t.Fatalf("setup: drag failed, order = %v", got)
	}
	// Restart re-sorts under the tie-break rule and rewinds the encounter.
	st.advance() // round 2
	st.restart()
	if st.round != 1 || upName(st) != "E" {
		t.Fatalf("after restart: round = %d up = %q, want 1 / E", st.round, upName(st))
	}
	if got := names(st); got[0] != "E" || got[1] != "P" {
		t.Fatalf("order after restart = %v, want the tie-broken order", got)
	}
}

func TestTieBreakOrderIsTheSameEverywhere(t *testing.T) {
	s, _ := newTestServer(t)
	// Darius(10) ties Goblin 1; make them equal via the API.
	call(t, s, "POST", "/api/enemy", `{"action":"update","name":"Goblin 1","initiative":10}`)
	call(t, s, "POST", "/api/screen", `{"tieBreak":"enemies"}`)

	// The web view order (what the tracker renders)...
	v := call2(t, s)
	viewOrder := []string{}
	for _, r := range orderRows(t, v) {
		viewOrder = append(viewOrder, r["name"].(string))
	}
	// ...and the LCD row commands (what the real and emulated screens
	// draw) must be the same order.
	s.stateMu.Lock()
	cmds := s.textCommandsLocked(s.displayConfigLocked(), 480)
	s.stateMu.Unlock()
	cmdOrder := make([]string, len(cmds))
	for i, c := range cmds {
		cmdOrder[i] = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(c.Text), "0123456789-"))
	}
	if fmt.Sprint(viewOrder[:len(cmdOrder)]) != fmt.Sprint(cmdOrder) {
		t.Fatalf("view order %v != LCD order %v", viewOrder, cmdOrder)
	}
	// Under the enemies tie break, the Alice/Goblin-1 tie (both 10)
	// resolves to the enemy in both the view and the LCD rows.
	if viewOrder[1] != "Goblin 1" || viewOrder[2] != "Alice" {
		t.Fatalf("view order = %v, want Goblin 1 before Alice on the tie", viewOrder)
	}
}
