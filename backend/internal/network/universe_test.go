package network

import (
	"celestial/internal/config"
	"celestial/internal/input"
	"celestial/internal/ship"
	"celestial/internal/simulation"
	"celestial/internal/universe"
	"testing"
)

func newUniverseTestSim(t *testing.T) (*simulation.Simulator, *WebSocketServer) {
	t.Helper()
	objectClasses := map[string]*config.ObjectClass{
		"star_g": {ID: "star_g", Name: "G-Type Star", Category: "star", Visual: "star", Radius: 100, Color: "#fff3d6"},
	}
	sim := simulation.NewSimulator(60, testClasses(), objectClasses, nil)
	u := &universe.Universe{
		Active: "sol",
		Systems: map[string]*universe.System{
			"sol": {
				ID:   "sol",
				Name: "Sol",
				Star: universe.Star{
					ID: "sol_star", Class: "star_g", Name: "Sol",
					Position: universe.Vec3{X: 1, Y: 2, Z: 3}, LightEnergy: 1.4,
				},
			},
			"alpha_centauri": {
				ID:   "alpha_centauri",
				Name: "Alpha Centauri",
				Star: universe.Star{
					ID: "alpha_star", Class: "star_g", Name: "Alpha Centauri A",
					Position: universe.Vec3{X: 30}, LightEnergy: 0.9,
				},
			},
		},
	}
	if err := sim.SetUniverse(u); err != nil {
		t.Fatalf("SetUniverse: %v", err)
	}
	return sim, NewWebSocketServer(0, sim, nil)
}

func TestStateMessageIncludesUniverseAndSystem(t *testing.T) {
	_, ws := newUniverseTestSim(t)
	msg := ws.buildStateMessage()

	universeMsg, ok := msg["universe"].(map[string]interface{})
	if !ok {
		t.Fatalf("universe missing from state: %v", msg["universe"])
	}
	if universeMsg["active_system"] != "sol" {
		t.Errorf("active_system = %v, want sol", universeMsg["active_system"])
	}

	systemMsg, ok := msg["system"].(map[string]interface{})
	if !ok || systemMsg["id"] != "sol" {
		t.Fatalf("system missing from state: %v", msg["system"])
	}

	objects, ok := msg["objects"].([]interface{})
	if !ok || len(objects) != 1 {
		t.Fatalf("objects = %v", msg["objects"])
	}
	star := objects[0].(map[string]interface{})
	if star["color"] != "#fff3d6" {
		t.Errorf("object colour = %v", star["color"])
	}
	if star["system_id"] != "sol" {
		t.Errorf("object system_id = %v", star["system_id"])
	}
	if star["visual"] != "star" {
		t.Errorf("object visual = %v", star["visual"])
	}
	if msg["mission_status"] != "none" {
		t.Errorf("mission_status = %v, want none", msg["mission_status"])
	}
}

func TestStateMessageIncludesGateLinksAndTransit(t *testing.T) {
	objectClasses := map[string]*config.ObjectClass{
		"star_g":   {ID: "star_g", Name: "G-Type Star", Category: "star", Visual: "star", Radius: 100, Color: "#fff3d6"},
		"wormhole": {ID: "wormhole", Name: "Wormhole", Category: "wormhole", Visual: "wormhole", Radius: 400, Color: "#7fd4ff"},
	}
	sim := simulation.NewSimulator(60, testClasses(), objectClasses, nil)
	u := &universe.Universe{
		Active: "sol",
		Systems: map[string]*universe.System{
			"sol": {
				ID: "sol", Name: "Sol",
				Star: universe.Star{ID: "sol_star", Class: "star_g", Name: "Sol"},
				Objects: []universe.ObjectSpec{{
					ID: "sol_wormhole", Class: "wormhole", Name: "Sol Gate",
					Position: universe.Vec3{X: 9000, Y: 2000, Z: -36000},
				}},
			},
			"alpha_centauri": {
				ID: "alpha_centauri", Name: "Alpha Centauri",
				Star: universe.Star{ID: "alpha_star", Class: "star_g", Name: "Alpha Centauri A"},
				Objects: []universe.ObjectSpec{{
					ID: "alpha_wormhole", Class: "wormhole", Name: "Centauri Gate",
					Position: universe.Vec3{X: -4000, Y: 1000, Z: -8000},
				}},
			},
		},
		Links: []universe.Link{{
			From: "sol", To: "alpha_centauri", Type: "jump_gate",
			TravelSeconds: 300, Gate: "sol_wormhole", ArrivalGate: "alpha_wormhole",
		}},
	}
	if err := sim.SetUniverse(u); err != nil {
		t.Fatalf("SetUniverse: %v", err)
	}
	if err := sim.SpawnShip("player", "cruiser", "Endeavour", true, ship.Vector3{X: 9000, Y: 2000, Z: -36000}); err != nil {
		t.Fatalf("spawn player: %v", err)
	}
	ws := NewWebSocketServer(0, sim, nil)

	links := ws.buildStateMessage()["universe"].(map[string]interface{})["links"].([]interface{})
	link := links[0].(map[string]interface{})
	if link["gate"] != "sol_wormhole" || link["arrival_gate"] != "alpha_wormhole" {
		t.Errorf("link = %v", link)
	}
	if ws.buildStateMessage()["transit"] != nil {
		t.Error("idle transit should be nil")
	}

	err := ws.actionRouter.RouteAction(&input.Action{
		Role: "flight", System: "navigation", Action: "jump",
		Value: map[string]interface{}{"system_id": "alpha_centauri"},
	})
	if err != nil {
		t.Fatalf("jump: %v", err)
	}
	transit, ok := ws.buildStateMessage()["transit"].(map[string]interface{})
	if !ok {
		t.Fatalf("transit missing after jump")
	}
	if transit["origin"] != "sol" || transit["destination"] != "alpha_centauri" ||
		transit["gate"] != "sol_wormhole" || transit["arrival_gate"] != "alpha_wormhole" {
		t.Errorf("transit = %v", transit)
	}
}

func TestEnterSystemGMCommand(t *testing.T) {
	sim, ws := newUniverseTestSim(t)
	client := &Client{role: "gm", send: make(chan []byte, 4)}

	ws.handleGMCommand(client, map[string]interface{}{
		"command": "enter_system", "system_id": "alpha_centauri",
	})

	select {
	case <-client.send:
	default:
		t.Fatal("enter_system should send feedback")
	}
	if sim.SystemID != "alpha_centauri" {
		t.Errorf("system = %q, want alpha_centauri", sim.SystemID)
	}
	if _, ok := sim.GetObject("alpha_star"); !ok {
		t.Error("alpha_centauri star should be spawned")
	}
	if _, ok := sim.GetObject("sol_star"); ok {
		t.Error("sol star should be removed")
	}
}
