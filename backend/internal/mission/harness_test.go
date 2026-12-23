package mission

import (
	"celestial/internal/config"
	"celestial/internal/ship"
	"celestial/internal/simulation"
	"celestial/internal/universe"
	"fmt"
	"path/filepath"
	"testing"
)

// harness runs a shipped mission against a real simulator without Godot.
// It loads the actual configs and missions, pumps the mission clock, and
// records events and comms so tests can assert on outcomes.
type harness struct {
	t      *testing.T
	engine *Engine
	sim    *simulation.Simulator
	events []string
	comms  []map[string]interface{}
}

func newHarness(t *testing.T) *harness {
	t.Helper()

	classes, err := config.LoadShipClasses(filepath.Join("..", "..", "configs", "ships"))
	if err != nil {
		t.Fatalf("load ships: %v", err)
	}
	objects, err := config.LoadObjectClasses(filepath.Join("..", "..", "configs", "objects"))
	if err != nil {
		t.Fatalf("load objects: %v", err)
	}
	factions, err := config.LoadFactions(filepath.Join("..", "..", "configs", "factions"))
	if err != nil {
		t.Fatalf("load factions: %v", err)
	}
	galaxy, err := universe.Load(filepath.Join("..", "..", "configs", "systems"), filepath.Join("..", "..", "configs", "universe.yaml"))
	if err != nil {
		t.Fatalf("load universe: %v", err)
	}

	sim := simulation.NewSimulator(60, classes, objects, factions)
	if err := sim.SetUniverse(galaxy); err != nil {
		t.Fatalf("enter system: %v", err)
	}

	h := &harness{t: t, sim: sim}
	h.engine = NewEngine(sim)
	if err := h.engine.LoadMissions(filepath.Join("..", "..", "missions")); err != nil {
		t.Fatalf("load missions: %v", err)
	}
	h.engine.OnEvent = func(name string, data map[string]interface{}) {
		h.events = append(h.events, name)
	}
	h.engine.OnComm = func(comm map[string]interface{}) bool {
		if _, ok := comm["id"]; !ok {
			comm["id"] = fmt.Sprintf("comm_%d", len(h.comms)+1)
		}
		h.comms = append(h.comms, comm)
		return true
	}
	sim.OnEvent = h.engine.TriggerEvent
	t.Cleanup(h.engine.StopMission)
	return h
}

func (h *harness) Start(missionID string) {
	h.t.Helper()
	if err := h.engine.StartMission(missionID); err != nil {
		h.t.Fatalf("start %s: %v", missionID, err)
	}
}

// Advance moves the simulation clock and the mission pump only. Fast, and
// enough for timer and comms driven missions.
func (h *harness) Advance(seconds float64) {
	const dt = 0.1
	for elapsed := 0.0; elapsed < seconds; elapsed += dt {
		h.sim.CurrentTime += dt
		h.engine.Update(dt)
	}
}

// Tick runs the full simulator for the given time, then pumps the mission.
func (h *harness) Tick(seconds float64) {
	steps := int(seconds * 60)
	for i := 0; i < steps; i++ {
		h.sim.Tick()
		h.engine.Update(1.0 / 60.0)
	}
}

func (h *harness) CrewAction(action string) {
	h.engine.TriggerEvent("crew_action", map[string]interface{}{"action": action})
}

func (h *harness) Respond(protocol string) {
	h.t.Helper()
	if len(h.comms) == 0 {
		h.t.Fatal("no comm to respond to")
	}
	comm := h.comms[len(h.comms)-1]
	h.engine.TriggerEvent("crew_action", map[string]interface{}{
		"action":   "comm_response",
		"comm_id":  comm["id"],
		"from":     comm["from"],
		"protocol": protocol,
	})
}

func (h *harness) Status() string {
	return h.engine.MissionStatus()
}

func (h *harness) Var(name string) interface{} {
	if h.engine.GetActiveMission() == nil {
		return nil
	}
	return h.engine.GetActiveMission().State[name]
}

func (h *harness) Objective(id string) *Objective {
	if h.engine.GetActiveMission() == nil {
		return nil
	}
	for i := range h.engine.GetActiveMission().Objectives {
		obj := &h.engine.GetActiveMission().Objectives[i]
		if obj.ID == id {
			return obj
		}
	}
	return nil
}

func (h *harness) Player() *ship.Ship {
	for _, sh := range h.sim.GetAllShips() {
		if sh.IsPlayer {
			return sh
		}
	}
	return nil
}

func TestHarnessRescueOperation(t *testing.T) {
	h := newHarness(t)
	h.Start("rescue_operation")

	if len(h.comms) == 0 {
		t.Fatal("the Aurora should send a distress comm on start")
	}

	h.CrewAction("dock")
	if got := h.Status(); got != "complete" {
		t.Errorf("status = %q, want complete", got)
	}
}

func TestHarnessBorderPatrolDeterrence(t *testing.T) {
	h := newHarness(t)
	h.Start("border_patrol")

	h.Advance(16)
	if len(h.comms) == 0 {
		t.Fatal("the Kestrel should send a distress comm")
	}

	// The raider challenges at 75s, then a scan opens her negotiation channel.
	h.Advance(60)
	h.engine.TriggerEvent("crew_action", map[string]interface{}{"action": "scan", "target_id": "dagger"})
	h.Respond("negotiate")

	if got := h.Var("raider"); got != "stood_down" {
		t.Fatalf("raider = %v, want stood_down", got)
	}
	if got := h.Status(); got != "active" {
		t.Fatalf("status = %q, want active before docking", got)
	}

	h.engine.TriggerEvent("crew_action", map[string]interface{}{"action": "dock", "target_id": "kestrel"})
	if got := h.Status(); got != "complete" {
		t.Errorf("status = %q, want complete", got)
	}
}

func TestHarnessBorderPatrolCanLose(t *testing.T) {
	h := newHarness(t)
	h.Start("border_patrol")

	// Ignore every call: the Kestrel's hull gives out.
	h.Advance(35 * 60)

	if got := h.Status(); got != "failed" {
		t.Errorf("status = %q, want failed", got)
	}
	if obj := h.Objective("resolve"); obj == nil || !obj.Failed {
		t.Errorf("resolve objective should be failed, got %v", obj)
	}
}
