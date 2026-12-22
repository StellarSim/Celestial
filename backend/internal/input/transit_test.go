package input

import (
	"celestial/internal/config"
	"celestial/internal/ship"
	"celestial/internal/simulation"
	"celestial/internal/universe"
	"math"
	"testing"
)

func jumpObjectClasses() map[string]*config.ObjectClass {
	return map[string]*config.ObjectClass{
		"star":     {ID: "star", Name: "Star", Category: "star", Visual: "star", Radius: 100, Color: "#fff3d6"},
		"wormhole": {ID: "wormhole", Name: "Wormhole", Category: "wormhole", Visual: "wormhole", Radius: 400, Color: "#7fd4ff"},
	}
}

func jumpUniverse(travelSeconds float64, arrivalGate string) *universe.Universe {
	return &universe.Universe{
		Active: "a",
		Systems: map[string]*universe.System{
			"a": {
				ID: "a", Name: "Alpha",
				Star: universe.Star{ID: "a_star", Class: "star", Name: "A"},
				Objects: []universe.ObjectSpec{{
					ID: "a_gate", Class: "wormhole", Name: "A Gate",
					Position: universe.Vec3{X: 1000, Z: 2000},
				}},
			},
			"b": {
				ID: "b", Name: "Beta",
				Star: universe.Star{ID: "b_star", Class: "star", Name: "B"},
				Objects: []universe.ObjectSpec{{
					ID: "b_gate", Class: "wormhole", Name: "B Gate",
					Position: universe.Vec3{X: -4000, Y: 1000, Z: -8000},
				}},
			},
		},
		Links: []universe.Link{{
			From: "a", To: "b", Type: "jump_gate",
			TravelSeconds: travelSeconds, Gate: "a_gate", ArrivalGate: arrivalGate,
		}},
	}
}

func newJumpFixture(t *testing.T, travelSeconds float64, arrivalGate string) (*ActionRouter, *simulation.Simulator, *ship.Ship) {
	t.Helper()
	sim := simulation.NewSimulator(60, testClasses(), jumpObjectClasses(), nil)
	if err := sim.SetUniverse(jumpUniverse(travelSeconds, arrivalGate)); err != nil {
		t.Fatalf("SetUniverse: %v", err)
	}
	if err := sim.SpawnShip("player", "cruiser", "Endeavour", true, ship.Vector3{X: 1000, Z: 2000}); err != nil {
		t.Fatalf("spawn player: %v", err)
	}
	return NewActionRouter(sim), sim, sim.GetShip("player")
}

func TestJumpStartsAndCompletesTransit(t *testing.T) {
	r, sim, player := newJumpFixture(t, 100, "b_gate")

	if err := route(t, r, "flight", "navigation", "jump", map[string]interface{}{"system_id": "b"}); err != nil {
		t.Fatalf("jump: %v", err)
	}
	tr := r.TransitState()
	if tr == nil {
		t.Fatal("transit should be active after jump")
	}
	if tr["active"] != true || tr["origin"] != "a" || tr["destination"] != "b" ||
		tr["gate"] != "a_gate" || tr["arrival_gate"] != "b_gate" {
		t.Errorf("transit state = %v", tr)
	}
	if tr["travel_seconds"] != 100.0 {
		t.Errorf("travel_seconds = %v, want 100", tr["travel_seconds"])
	}

	if err := route(t, r, "flight", "navigation", "jump", map[string]interface{}{"system_id": "b"}); err == nil {
		t.Error("second jump while in transit should fail")
	}
	if err := route(t, r, "flight", "flight", "set_throttle", map[string]interface{}{"throttle": 1.0}); err == nil {
		t.Error("helm throttle should be blocked in transit")
	}
	if err := route(t, r, "flight", "flight", "set_turn", map[string]interface{}{"rate": 1.0}); err == nil {
		t.Error("helm turn should be blocked in transit")
	}
	if err := route(t, r, "flight", "navigation", "set_waypoint", map[string]interface{}{"x": 1.0}); err == nil {
		t.Error("navigation waypoint should be blocked in transit")
	}
	if err := route(t, r, "relay", "navigation", "set_waypoint", map[string]interface{}{"x": 1.0}); err == nil {
		t.Error("relay waypoint should be blocked in transit")
	}

	r.Update(99.9)
	if sim.CurrentSystem() != "a" {
		t.Fatalf("system changed before transit finished: %s", sim.CurrentSystem())
	}
	r.Update(0.2)
	if sim.CurrentSystem() != "b" {
		t.Fatalf("system = %s, want b", sim.CurrentSystem())
	}
	if r.TransitState() != nil {
		t.Error("transit should clear on arrival")
	}

	gate, ok := sim.GetObject("b_gate")
	if !ok {
		t.Fatal("arrival gate missing after jump")
	}
	pos := player.GetPosition()
	dx := pos.X - gate.Position.X
	dy := pos.Y - gate.Position.Y
	dz := pos.Z - gate.Position.Z
	dist := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if dist > simulation.JumpGateRange {
		t.Errorf("player %.0f m from arrival gate, want within %.0f", dist, simulation.JumpGateRange)
	}
	if dist <= gate.Radius {
		t.Errorf("player %.0f m from arrival gate, should be outside its radius %.0f", dist, gate.Radius)
	}
}

func TestJumpValidatesRouteAndProximity(t *testing.T) {
	r, sim, player := newJumpFixture(t, 100, "b_gate")

	if err := route(t, r, "flight", "navigation", "jump", map[string]interface{}{}); err == nil {
		t.Error("jump without system_id should fail")
	}
	if err := route(t, r, "flight", "navigation", "jump", map[string]interface{}{"system_id": "a"}); err == nil {
		t.Error("jump to the current system should fail")
	}
	if err := route(t, r, "flight", "navigation", "jump", map[string]interface{}{"system_id": "missing"}); err == nil {
		t.Error("jump without a route should fail")
	}
	if err := sim.TeleportShip("player", ship.Vector3{X: 50000}); err != nil {
		t.Fatalf("teleport: %v", err)
	}
	if err := route(t, r, "flight", "navigation", "jump", map[string]interface{}{"system_id": "b"}); err == nil {
		t.Error("jump from outside gate range should fail")
	}
	player.SetPosition(ship.Vector3{X: 1000, Z: 2000})
	if err := route(t, r, "flight", "navigation", "jump", map[string]interface{}{"system_id": "b"}); err != nil {
		t.Fatalf("in-range jump should succeed: %v", err)
	}
}

func TestJumpRejectsOfflineArrivalGate(t *testing.T) {
	r, _, _ := newJumpFixture(t, 100, "b_ghost")
	if err := route(t, r, "flight", "navigation", "jump", map[string]interface{}{"system_id": "b"}); err == nil {
		t.Error("jump with a missing arrival gate should fail")
	}
	if r.TransitState() != nil {
		t.Error("failed jump should not start transit")
	}
}

func TestGalaxyMapRoleCanJump(t *testing.T) {
	r, _, _ := newJumpFixture(t, 100, "b_gate")
	if err := route(t, r, "galaxy_map", "navigation", "jump", map[string]interface{}{"system_id": "b"}); err != nil {
		t.Fatalf("galaxy_map jump: %v", err)
	}
	if r.TransitState() == nil {
		t.Error("galaxy_map jump should start transit")
	}
}
