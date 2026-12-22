package network

import (
	"celestial/internal/config"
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
