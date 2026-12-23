package input

import (
	"celestial/internal/config"
	"celestial/internal/ship"
	"celestial/internal/simulation"
	"strings"
	"testing"
)

func queueTestComm(t *testing.T, r *ActionRouter, data map[string]interface{}) string {
	t.Helper()
	if !r.QueueInboundComm(data) {
		t.Fatal("comm should be queued")
	}
	comms := r.InboundComms()
	if len(comms) == 0 {
		t.Fatal("queue should hold the comm")
	}
	id, _ := comms[len(comms)-1]["id"].(string)
	if id == "" {
		t.Fatal("queued comm should have an id")
	}
	return id
}

func TestInboundCommArrives(t *testing.T) {
	r, sim, _ := newTestRouter(t)

	var events []string
	r.SetBroadcast(func(name string, data map[string]interface{}) {
		events = append(events, name)
	})

	start := sim.GetCurrentTime()
	id := queueTestComm(t, r, map[string]interface{}{
		"from": "raider_1", "kind": "challenge", "priority": 2,
		"body": "State your business.", "frequency": 243.0,
		"lifetime": 30.0, "options": []string{"hail", "identify"},
	})

	comm := r.InboundComms()[0]
	if comm["id"] != id || comm["from"] != "raider_1" || comm["kind"] != "challenge" {
		t.Errorf("unexpected comm %v", comm)
	}
	if comm["priority"] != 2 {
		t.Errorf("priority = %v, want 2", comm["priority"])
	}
	if comm["answered"] != false {
		t.Error("a fresh comm is unanswered")
	}
	if arrived, _ := comm["arrived"].(float64); arrived < start {
		t.Errorf("arrived = %.2f, want >= %.2f", arrived, start)
	}
	if expires, _ := comm["expires"].(float64); expires <= start {
		t.Errorf("expires = %.2f, want > %.2f", expires, start)
	}
	options, _ := comm["options"].([]interface{})
	if len(options) != 2 {
		t.Errorf("options = %v, want 2", options)
	}
	if len(events) != 1 || events[0] != "incoming_comm" {
		t.Errorf("events = %v, want [incoming_comm]", events)
	}
}

func TestInboundCommExpires(t *testing.T) {
	r, sim, _ := newTestRouter(t)

	queueTestComm(t, r, map[string]interface{}{
		"from": "raider_1", "kind": "hail", "body": "Anyone there?", "lifetime": 1.0,
	})

	sim.CurrentTime = 5.0
	r.Update(0)

	if comms := r.InboundComms(); len(comms) != 0 {
		t.Errorf("expired comm should be dropped, got %v", comms)
	}
	log := r.CommsLog()
	if len(log) == 0 || !strings.Contains(log[len(log)-1], "MISSED") {
		t.Errorf("expiry should be logged as missed, got %v", log)
	}
}

func TestInboundCommReply(t *testing.T) {
	r, _, _ := newTestRouter(t)

	id := queueTestComm(t, r, map[string]interface{}{
		"from": "raider_1", "kind": "hail", "options": []string{"hail", "identify"},
	})

	if err := route(t, r, "communications", "comms", "respond", map[string]interface{}{
		"comm_id": id, "protocol": "identify",
	}); err != nil {
		t.Fatalf("respond failed: %v", err)
	}

	comm := r.InboundComms()[0]
	if comm["answered"] != true {
		t.Error("reply should mark the comm answered")
	}
	if comm["protocol"] != "identify" {
		t.Errorf("protocol = %v, want identify", comm["protocol"])
	}

	if err := route(t, r, "communications", "comms", "respond", map[string]interface{}{
		"comm_id": id, "protocol": "hail",
	}); err == nil {
		t.Error("answering twice should fail")
	}

	unknown := queueTestComm(t, r, map[string]interface{}{
		"from": "raider_1", "options": []string{"hail"},
	})
	if err := route(t, r, "communications", "comms", "respond", map[string]interface{}{
		"comm_id": unknown, "protocol": "negotiate",
	}); err == nil {
		t.Error("a protocol that was not offered should fail")
	}
}

func TestHailProtocolOpensChannel(t *testing.T) {
	r, _, _ := newTestRouter(t)

	id := queueTestComm(t, r, map[string]interface{}{
		"from": "raider_1", "frequency": 243.0, "options": []string{"hail"},
	})
	if err := route(t, r, "communications", "comms", "respond", map[string]interface{}{
		"comm_id": id, "protocol": "hail",
	}); err != nil {
		t.Fatalf("respond failed: %v", err)
	}

	hailing, target, frequency := r.CommState()
	if !hailing || target != "raider_1" {
		t.Errorf("hail should open a channel to raider_1, got hailing=%v target=%q", hailing, target)
	}
	if frequency != 243.0 {
		t.Errorf("hail should tune to the comm frequency, got %.1f", frequency)
	}
}

func TestSurrenderProtocolStandsDownContact(t *testing.T) {
	r, sim, _ := newTestRouter(t)

	id := queueTestComm(t, r, map[string]interface{}{
		"from": "raider", "options": []string{"request_surrender"},
	})
	if err := route(t, r, "communications", "comms", "respond", map[string]interface{}{
		"comm_id": id, "protocol": "request_surrender",
	}); err != nil {
		t.Fatalf("respond failed: %v", err)
	}

	if got := sim.GetShip("raider").GetFaction(); got != "neutral" {
		t.Errorf("surrendered contact faction = %q, want neutral", got)
	}
}

func TestMedicalProtocolTreatsCrew(t *testing.T) {
	r, _, player := newTestRouter(t)

	player.Crew["engineer"].Health = 40
	before := player.StoresSnapshot().Provisions

	id := queueTestComm(t, r, map[string]interface{}{
		"from": "raider_1", "options": []string{"request_medical"},
	})
	if err := route(t, r, "communications", "comms", "respond", map[string]interface{}{
		"comm_id": id, "protocol": "request_medical",
	}); err != nil {
		t.Fatalf("respond failed: %v", err)
	}

	if got := player.Crew["engineer"].Health; got <= 40 {
		t.Errorf("medical aid should heal the crew, health = %.0f", got)
	}
	if after := player.StoresSnapshot().Provisions; after >= before {
		t.Errorf("medical aid should consume provisions, %.0f -> %.0f", before, after)
	}
}

func TestDockClearanceGatesStationDocking(t *testing.T) {
	objectClasses := map[string]*config.ObjectClass{
		"station": {ID: "station", Name: "Station", Category: "station"},
	}
	sim := simulation.NewSimulator(60, testClasses(), objectClasses, nil)
	if err := sim.SpawnShip("player", "cruiser", "Endeavour", true, ship.Vector3{}); err != nil {
		t.Fatalf("spawn player: %v", err)
	}
	if err := sim.SpawnObject("station_1", "station", ship.Vector3{X: 100}); err != nil {
		t.Fatalf("spawn station: %v", err)
	}
	r := NewActionRouter(sim)

	if err := route(t, r, "flight", "docking", "dock", map[string]interface{}{"target_id": "station_1"}); err == nil {
		t.Fatal("docking a station without clearance should fail")
	}

	// The refused approach opens the station's challenge instead of
	// leaving the crew with no way to get clearance.
	comms := r.InboundComms()
	if len(comms) != 1 || comms[0]["from"] != "station_1" {
		t.Fatalf("refused approach should open the station challenge, got %v", comms)
	}
	id, _ := comms[0]["id"].(string)

	if err := route(t, r, "flight", "docking", "dock", map[string]interface{}{"target_id": "station_1"}); err == nil {
		t.Fatal("still no clearance")
	}
	if len(r.InboundComms()) != 1 {
		t.Error("a second attempt should not open a second challenge")
	}

	if err := route(t, r, "communications", "comms", "respond", map[string]interface{}{
		"comm_id": id, "protocol": "request_dock",
	}); err != nil {
		t.Fatalf("respond failed: %v", err)
	}
	if len(r.DockingClearance()) != 1 {
		t.Fatalf("clearance should be recorded, got %v", r.DockingClearance())
	}

	if err := route(t, r, "flight", "docking", "dock", map[string]interface{}{"target_id": "station_1"}); err != nil {
		t.Fatalf("docking with clearance failed: %v", err)
	}
	if len(r.DockingClearance()) != 0 {
		t.Error("docking should consume the clearance")
	}
}
