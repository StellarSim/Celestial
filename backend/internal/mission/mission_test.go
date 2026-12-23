package mission

import (
	"celestial/internal/config"
	"celestial/internal/ship"
	"celestial/internal/simulation"
	"celestial/internal/universe"
	"os"
	"path/filepath"
	"testing"
)

func testClasses() map[string]*config.ShipClass {
	return map[string]*config.ShipClass{
		"player_cruiser": {
			ID: "player_cruiser", Name: "Cruiser",
			Mass: 500000, MaxSpeed: 250, Acceleration: 50, TurnRate: 0.8,
			Engines: []config.EngineConfig{
				{ID: "main_1", Type: "main", Thrust: 100000, Health: 100, PowerDraw: 150},
			},
			Weapons: []config.WeaponConfig{},
			Shields: config.ShieldConfig{RechargeRate: 10, PowerDraw: 100,
				Emitters: []config.EmitterConfig{
					{ID: "forward", Facing: "forward", Strength: 500, Health: 100},
				}},
			Hull: config.HullConfig{Sections: []config.HullSectionConfig{
				{ID: "forward", Armor: 200, Health: 500},
				{ID: "aft", Armor: 200, Health: 500},
			}},
			Subsystems: []config.SubsystemConfig{},
			LaunchBays: []config.LaunchBayConfig{},
		},
		"enemy_frigate": {
			ID: "enemy_frigate", Name: "Frigate",
			Mass: 200000, MaxSpeed: 300, Acceleration: 60, TurnRate: 1.0,
			Engines: []config.EngineConfig{
				{ID: "main_1", Type: "main", Thrust: 60000, Health: 100, PowerDraw: 100},
			},
			Weapons: []config.WeaponConfig{},
			Shields: config.ShieldConfig{RechargeRate: 10, PowerDraw: 50,
				Emitters: []config.EmitterConfig{
					{ID: "forward", Facing: "forward", Strength: 300, Health: 100},
				}},
			Hull: config.HullConfig{Sections: []config.HullSectionConfig{
				{ID: "forward", Armor: 120, Health: 300},
				{ID: "aft", Armor: 120, Health: 300},
			}},
			Subsystems: []config.SubsystemConfig{},
			LaunchBays: []config.LaunchBayConfig{},
		},
	}
}

func newTestEngine(t *testing.T) (*Engine, *simulation.Simulator) {
	t.Helper()
	sim := simulation.NewSimulator(60, testClasses(), nil, nil)

	engine := NewEngine(sim)
	sim.OnEvent = func(name string, data map[string]interface{}) {
		engine.TriggerEvent(name, data)
	}
	t.Cleanup(func() { engine.StopMission() })
	return engine, sim
}

func loadShippedMissions(t *testing.T, engine *Engine) {
	t.Helper()
	dir := filepath.Join("..", "..", "missions")
	if _, err := os.Stat(dir); err != nil {
		t.Skipf("missions directory not available: %v", err)
	}
	if err := engine.LoadMissions(dir); err != nil {
		t.Fatalf("LoadMissions: %v", err)
	}
}

func TestLoadShippedMissions(t *testing.T) {
	engine, _ := newTestEngine(t)
	loadShippedMissions(t, engine)

	missions := engine.GetMissions()
	if len(missions) == 0 {
		t.Fatal("No missions were loaded")
	}
	for _, id := range []string{"border_patrol", "rescue_operation"} {
		if _, ok := missions[id]; !ok {
			t.Errorf("Missing shipped mission %q", id)
		}
	}
}

func TestStartMissionReadsNameAndObjectives(t *testing.T) {
	engine, sim := newTestEngine(t)
	loadShippedMissions(t, engine)

	if err := engine.StartMission("rescue_operation"); err != nil {
		t.Fatalf("StartMission: %v", err)
	}

	active := engine.GetActiveMission()
	if active == nil {
		t.Fatal("Mission should be active")
	}
	if active.Name != "Rescue Operation" {
		t.Errorf("Mission name should come from the Lua table, got %q", active.Name)
	}
	if active.Description == "" {
		t.Error("Mission description should come from the Lua table")
	}
	if len(active.Objectives) == 0 {
		t.Error("on_start should set objectives")
	}

	if sim.GetShip("player_1") == nil {
		t.Error("on_start should spawn the player ship")
	}
}

func TestMissionChoosesAvailableSystems(t *testing.T) {
	objectClasses := map[string]*config.ObjectClass{
		"star_g": {ID: "star_g", Name: "Star", Category: "star", Visual: "star", Radius: 100},
	}
	sim := simulation.NewSimulator(60, testClasses(), objectClasses, nil)
	u := &universe.Universe{
		Active: "sol",
		Systems: map[string]*universe.System{
			"sol":            {ID: "sol", Name: "Sol", Star: universe.Star{ID: "sol_star", Class: "star_g", Name: "Sol"}},
			"alpha_centauri": {ID: "alpha_centauri", Name: "Alpha Centauri", Star: universe.Star{ID: "alpha_star", Class: "star_g", Name: "Alpha"}},
		},
	}
	if err := sim.SetUniverse(u); err != nil {
		t.Fatalf("SetUniverse: %v", err)
	}

	engine := NewEngine(sim)
	dir := t.TempDir()
	script := `
mission = { name = "System Control", description = "test" }
function on_start()
    set_systems({"sol"})
    add_system("alpha_centauri")
    remove_system("alpha_centauri")
    add_system("alpha_centauri")
end
`
	if err := os.WriteFile(filepath.Join(dir, "system_control.lua"), []byte(script), 0o644); err != nil {
		t.Fatalf("write mission: %v", err)
	}
	if err := engine.LoadMissions(dir); err != nil {
		t.Fatalf("LoadMissions: %v", err)
	}
	if err := engine.StartMission("system_control"); err != nil {
		t.Fatalf("StartMission: %v", err)
	}

	got := sim.AvailableSystems()
	want := []string{"alpha_centauri", "sol"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("Available systems = %v, want %v", got, want)
	}
}

func TestStartUnknownMissionErrors(t *testing.T) {
	engine, _ := newTestEngine(t)
	loadShippedMissions(t, engine)

	if err := engine.StartMission("does_not_exist"); err == nil {
		t.Error("Starting an unknown mission should error")
	}
}

func TestObjectivesUpdateThroughLifecycle(t *testing.T) {
	engine, _ := newTestEngine(t)
	loadShippedMissions(t, engine)

	if err := engine.StartMission("rescue_operation"); err != nil {
		t.Fatalf("StartMission: %v", err)
	}

	if objectiveDescription(engine, "protect") == "" {
		t.Fatal("protect objective should exist after on_start")
	}

	// The mission reacts to what the crew did, not to a kill counter.
	engine.TriggerEvent("crew_action", map[string]interface{}{"action": "hail"})

	desc := objectiveDescription(engine, "protect")
	if desc == "" || desc == "Keep the Aurora alive" {
		t.Errorf("The hail should change the protect objective, got %q", desc)
	}

	engine.TriggerEvent("crew_action", map[string]interface{}{"action": "dock"})
	if !objectiveCompleted(engine.GetActiveMission(), "respond") {
		t.Error("Docking should complete the respond objective")
	}
}

func objectiveDescription(engine *Engine, id string) string {
	for _, o := range engine.GetActiveMission().Objectives {
		if o.ID == id {
			return o.Description
		}
	}
	return ""
}

func objectiveCompleted(m *Mission, id string) bool {
	for _, o := range m.Objectives {
		if o.ID == id {
			return o.Completed
		}
	}
	return false
}

func TestMissionEventsAreBroadcast(t *testing.T) {
	engine, _ := newTestEngine(t)
	loadShippedMissions(t, engine)

	var names []string
	engine.OnEvent = func(name string, data map[string]interface{}) {
		names = append(names, name)
	}

	if err := engine.StartMission("rescue_operation"); err != nil {
		t.Fatalf("StartMission: %v", err)
	}
	names = nil

	engine.TriggerEvent("crew_action", map[string]interface{}{"action": "dock"})

	found := false
	for _, n := range names {
		if n == "mission_win" {
			found = true
		}
	}
	if !found {
		t.Errorf("A mission ending should broadcast mission_win, got %v", names)
	}
}

func TestTriggerEventWithoutMissionIsSafe(t *testing.T) {
	engine, _ := newTestEngine(t)
	loadShippedMissions(t, engine)

	// No active mission: must not panic.
	engine.TriggerEvent("ship_destroyed", map[string]interface{}{"ship_id": "ghost"})
}

func TestShipDestroyedEventFromSim(t *testing.T) {
	engine, sim := newTestEngine(t)
	loadShippedMissions(t, engine)

	if err := engine.StartMission("rescue_operation"); err != nil {
		t.Fatalf("StartMission: %v", err)
	}

	var outcomes []string
	engine.OnEvent = func(name string, data map[string]interface{}) {
		if name == "mission_lose" {
			outcomes = append(outcomes, name)
		}
	}

	// Destroy the player ship outright.
	player := sim.GetShip("player_1")
	for _, section := range []string{ship.SectionForward, ship.SectionAft} {
		player.RepairSection(section, -10000)
	}
	sim.Tick()

	if len(outcomes) == 0 {
		t.Error("Destroying the player ship should end the mission")
	}
}

func TestStopMission(t *testing.T) {
	engine, _ := newTestEngine(t)
	loadShippedMissions(t, engine)

	if err := engine.StartMission("border_patrol"); err != nil {
		t.Fatalf("StartMission: %v", err)
	}
	engine.StopMission()
	if engine.GetActiveMission() != nil {
		t.Error("StopMission should clear the active mission")
	}
}

func TestMissionLoseEndsMission(t *testing.T) {
	engine, _ := newTestEngine(t)
	loadShippedMissions(t, engine)

	if got := engine.MissionStatus(); got != "none" {
		t.Fatalf("Status before start = %q, want none", got)
	}
	if err := engine.StartMission("border_patrol"); err != nil {
		t.Fatalf("StartMission: %v", err)
	}
	if !engine.MissionActive() {
		t.Fatal("Mission should be active after start")
	}

	engine.MissionLose("hull lost")

	if engine.MissionActive() {
		t.Error("Failed mission should not stay active")
	}
	if got := engine.MissionStatus(); got != "failed" {
		t.Errorf("Status = %q, want failed", got)
	}

	// A failed mission stops reacting to crew events.
	events := 0
	engine.OnEvent = func(string, map[string]interface{}) { events++ }
	engine.TriggerEvent("crew_action", map[string]interface{}{"action": "scan"})
	if events != 0 {
		t.Errorf("Failed mission handled %d events, want 0", events)
	}

	// The GM can restart it.
	if err := engine.StartMission("border_patrol"); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	if !engine.MissionActive() {
		t.Error("Restart should make the mission active again")
	}
}

func TestMissionWinEndsMission(t *testing.T) {
	engine, _ := newTestEngine(t)
	loadShippedMissions(t, engine)

	if err := engine.StartMission("rescue_operation"); err != nil {
		t.Fatalf("StartMission: %v", err)
	}
	engine.TriggerEvent("crew_action", map[string]interface{}{"action": "dock"})

	if engine.MissionActive() {
		t.Error("Completed mission should not stay active")
	}
	if got := engine.MissionStatus(); got != "complete" {
		t.Errorf("Status = %q, want complete", got)
	}
}

func TestMissionSandboxHidesDangerousLibraries(t *testing.T) {
	engine, _ := newTestEngine(t)

	dir := t.TempDir()
	script := `
mission = { name = "Sandbox", description = "test" }
function on_start()
    assert(os == nil, "os should not be available")
    assert(io == nil, "io should not be available")
    assert(debug == nil, "debug should not be available")
    assert(dofile == nil, "dofile should not be available")
    assert(loadfile == nil, "loadfile should not be available")
    set_var("sandboxed", true)
end
`
	if err := os.WriteFile(filepath.Join(dir, "sandbox.lua"), []byte(script), 0o644); err != nil {
		t.Fatalf("write mission: %v", err)
	}
	if err := engine.LoadMissions(dir); err != nil {
		t.Fatalf("LoadMissions: %v", err)
	}
	if err := engine.StartMission("sandbox"); err != nil {
		t.Fatalf("StartMission: %v", err)
	}

	// on_start errors are logged, not returned, so assert the effect.
	if got := engine.GetActiveMission().State["sandboxed"]; got != true {
		t.Errorf("sandboxed = %v, want true (a library leaked or an assert failed)", got)
	}
}

func TestMissionAPITimersVarsAndOrders(t *testing.T) {
	engine, sim := newTestEngine(t)

	dir := t.TempDir()
	script := `
mission = { name = "API", description = "test" }
function on_start()
    spawn_ship("p", "player_cruiser", "Player", true, {x = 100, y = 0, z = 0})
    spawn_ship("e", "enemy_frigate", "Enemy", false, {x = 500, y = 0, z = 0})
    set_objective("watch", "watch this")
    set_var("phase", 1)
    after(1.0, function()
        set_var("phase", 2)
        set_objective_state("watch", "failed")
        order_hold("e")
        after(1.0, function()
            set_var("nested", true)
            set_var("px", player_position().x)
            set_var("dist", player_distance_to("e"))
        end)
    end)
end
`
	if err := os.WriteFile(filepath.Join(dir, "api_test.lua"), []byte(script), 0o644); err != nil {
		t.Fatalf("write mission: %v", err)
	}
	if err := engine.LoadMissions(dir); err != nil {
		t.Fatalf("LoadMissions: %v", err)
	}
	if err := engine.StartMission("api_test"); err != nil {
		t.Fatalf("StartMission: %v", err)
	}

	state := engine.GetActiveMission().State
	if state["phase"] != 1.0 {
		t.Fatalf("phase = %v, want 1", state["phase"])
	}

	engine.Update(0.5)
	if state["phase"] != 1.0 {
		t.Fatal("timer fired early")
	}

	engine.Update(0.6)
	if state["phase"] != 2.0 {
		t.Errorf("phase = %v, want 2", state["phase"])
	}
	if obj := engine.GetActiveMission().Objectives[0]; !obj.Failed {
		t.Error("set_objective_state should mark the objective failed")
	}
	if ctl := sim.AIControllers["e"]; ctl == nil || ctl.State != "hold" {
		t.Errorf("order_hold should set the AI to hold, got %v", ctl)
	}

	engine.Update(1.1)
	if state["nested"] != true {
		t.Error("a timer scheduled inside a callback should run")
	}
	if state["px"] != 100.0 {
		t.Errorf("player_position x = %v, want 100", state["px"])
	}
	if dist, _ := state["dist"].(float64); dist < 399 || dist > 401 {
		t.Errorf("player_distance_to = %v, want ~400", state["dist"])
	}
}

func TestMissionCanSendComm(t *testing.T) {
	engine, _ := newTestEngine(t)

	var got map[string]interface{}
	engine.OnComm = func(comm map[string]interface{}) bool {
		got = comm
		return true
	}

	dir := t.TempDir()
	script := `
mission = { name = "Comm Test", description = "test" }
function on_start()
    send_comm({
        from = "Aurora",
        kind = "distress",
        priority = 3,
        body = "We are losing pressure",
        frequency = 121.5,
        lifetime = 90,
        options = {"hail", "request_medical"}
    })
end
`
	if err := os.WriteFile(filepath.Join(dir, "comm_test.lua"), []byte(script), 0o644); err != nil {
		t.Fatalf("write mission: %v", err)
	}
	if err := engine.LoadMissions(dir); err != nil {
		t.Fatalf("LoadMissions: %v", err)
	}
	if err := engine.StartMission("comm_test"); err != nil {
		t.Fatalf("StartMission: %v", err)
	}

	if got == nil {
		t.Fatal("send_comm should reach OnComm")
	}
	if got["from"] != "Aurora" || got["body"] != "We are losing pressure" {
		t.Errorf("unexpected comm %v", got)
	}
	if got["priority"] != 3 {
		t.Errorf("priority = %v, want 3", got["priority"])
	}
	if got["frequency"] != 121.5 || got["lifetime"] != 90.0 {
		t.Errorf("frequency/lifetime = %v/%v", got["frequency"], got["lifetime"])
	}
	options, _ := got["options"].([]string)
	if len(options) != 2 || options[0] != "hail" || options[1] != "request_medical" {
		t.Errorf("options = %v", got["options"])
	}
}

func TestRestartResetsObjectives(t *testing.T) {
	engine, _ := newTestEngine(t)
	loadShippedMissions(t, engine)

	if err := engine.StartMission("rescue_operation"); err != nil {
		t.Fatalf("StartMission: %v", err)
	}
	first := len(engine.GetActiveMission().Objectives)
	if first == 0 {
		t.Fatal("First run should set objectives")
	}

	// Complete one, then restart the same mission.
	engine.TriggerEvent("crew_action", map[string]interface{}{"action": "dock"})
	if !objectiveCompleted(engine.GetActiveMission(), "respond") {
		t.Fatal("Dock should complete the respond objective")
	}

	if err := engine.StartMission("rescue_operation"); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	if got := len(engine.GetActiveMission().Objectives); got != first {
		t.Errorf("Restart should reset objectives: %d, want %d", got, first)
	}
	if objectiveCompleted(engine.GetActiveMission(), "respond") {
		t.Error("Restart should clear completed objectives")
	}
}
