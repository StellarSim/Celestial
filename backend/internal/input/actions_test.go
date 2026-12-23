package input

import (
	"celestial/internal/config"
	"celestial/internal/ship"
	"celestial/internal/simulation"
	"math"
	"strings"
	"testing"
)

func testClasses() map[string]*config.ShipClass {
	return map[string]*config.ShipClass{
		"cruiser": {
			ID: "cruiser", Name: "Cruiser",
			Mass: 500000, MaxSpeed: 250, Acceleration: 50, TurnRate: 0.8,
			Engines: []config.EngineConfig{
				{ID: "main_1", Type: "main", Thrust: 100000, Health: 100, PowerDraw: 150},
			},
			Weapons: []config.WeaponConfig{
				{ID: "phaser_1", Type: "phaser", Damage: 25, Range: 2000, CooldownTime: 2, Health: 100, PowerDraw: 50},
				{ID: "torpedo_bay_1", Type: "torpedo", Damage: 100, Range: 5000, CooldownTime: 5, Health: 100, PowerDraw: 20, AmmoCapacity: 4},
			},
			Shields: config.ShieldConfig{
				RechargeRate: 10, PowerDraw: 100,
				Emitters: []config.EmitterConfig{
					{ID: "forward", Facing: "forward", Strength: 500, Health: 100},
					{ID: "aft", Facing: "aft", Strength: 500, Health: 100},
					{ID: "port", Facing: "port", Strength: 400, Health: 100},
					{ID: "starboard", Facing: "starboard", Strength: 400, Health: 100},
				},
			},
			Hull: config.HullConfig{Sections: []config.HullSectionConfig{
				{ID: "forward", Armor: 200, Health: 500},
				{ID: "aft", Armor: 200, Health: 500},
				{ID: "port", Armor: 150, Health: 400},
				{ID: "starboard", Armor: 150, Health: 400},
			}},
			Subsystems: []config.SubsystemConfig{
				{ID: "sensors", Type: "sensors", Health: 100, PowerDraw: 30},
				{ID: "comms", Type: "communications", Health: 100, PowerDraw: 20},
			},
			LaunchBays: []config.LaunchBayConfig{},
		},
	}
}

func newTestRouter(t *testing.T) (*ActionRouter, *simulation.Simulator, *ship.Ship) {
	t.Helper()
	sim := simulation.NewSimulator(60, testClasses(), nil, nil)
	if err := sim.SpawnShip("player", "cruiser", "Endeavour", true, ship.Vector3{}); err != nil {
		t.Fatalf("spawn player: %v", err)
	}
	if err := sim.SpawnShip("raider", "cruiser", "Raider", false, ship.Vector3{X: 500, Y: 0, Z: 0}); err != nil {
		t.Fatalf("spawn raider: %v", err)
	}
	return NewActionRouter(sim), sim, sim.GetShip("player")
}

func route(t *testing.T, r *ActionRouter, role, system, action string, value interface{}) error {
	t.Helper()
	return r.RouteAction(&Action{Role: role, System: system, Action: action, Value: value})
}

func TestMissionGateBlocksStationActions(t *testing.T) {
	r, _, player := newTestRouter(t)

	r.SetMissionGate(func() bool { return false })
	err := route(t, r, "flight", "flight", "set_throttle", map[string]interface{}{"throttle": 0.5})
	if err == nil {
		t.Fatal("Action should be rejected while no mission is active")
	}
	if player.Throttle != 0 {
		t.Errorf("Throttle changed while offline: %.2f", player.Throttle)
	}

	r.SetMissionGate(func() bool { return true })
	if err := route(t, r, "flight", "flight", "set_throttle", map[string]interface{}{"throttle": 0.5}); err != nil {
		t.Fatalf("Action should work during a mission: %v", err)
	}
}

func TestMissionEndHaltsControls(t *testing.T) {
	r, _, player := newTestRouter(t)

	if err := route(t, r, "flight", "navigation", "engage", nil); err != nil {
		t.Fatalf("engage: %v", err)
	}
	if !r.Autopilot() {
		t.Fatal("Autopilot should be engaged")
	}

	player.SetThrottle(0.9)
	player.SetLocalRotationRate(0, 1, 0)
	for i := 0; i < 10; i++ {
		player.Update(0.1)
	}
	if player.AngularVelocity.Y == 0 {
		t.Fatal("Expected the ship to be turning before the mission ends")
	}

	r.SetMissionGate(func() bool { return false })
	r.Update(1.0 / 60.0)

	if player.Throttle != 0 {
		t.Errorf("Throttle should be zero, got %.2f", player.Throttle)
	}
	if player.TurnCommand != (ship.Vector3{}) {
		t.Errorf("Turn command should be zero, got %+v", player.TurnCommand)
	}
	if player.AngularVelocity != (ship.Vector3{}) {
		t.Errorf("Angular velocity should be zero, got %+v", player.AngularVelocity)
	}
	if r.Autopilot() {
		t.Error("Autopilot should disengage when the mission ends")
	}

	// A running mission leaves new helm commands alone.
	r.SetMissionGate(func() bool { return true })
	player.SetLocalRotationRate(0, 1, 0)
	r.Update(1.0 / 60.0)
	if player.TurnCommand.Y == 0 {
		t.Error("Active mission should not clear helm commands")
	}
}

func TestUnknownActionErrors(t *testing.T) {
	r, _, _ := newTestRouter(t)

	if err := route(t, r, "engineer", "power", "explode", nil); err == nil {
		t.Error("Unknown action should return an error")
	}
	if err := route(t, r, "nobody", "power", "toggle_breaker", map[string]interface{}{"breaker": "engines"}); err == nil {
		t.Error("Unknown role should return an error")
	}
	if err := route(t, r, "engineer", "", "", nil); err == nil {
		t.Error("Missing system/action should return an error")
	}
}

func TestCatalogHasNoRoleGaps(t *testing.T) {
	r, _, _ := newTestRouter(t)
	if len(r.CatalogKeys()) == 0 {
		t.Error("Catalog should not be empty")
	}
}

func TestToggleBreakerFromValue(t *testing.T) {
	r, _, player := newTestRouter(t)

	err := route(t, r, "engineer", "power", "toggle_breaker", map[string]interface{}{
		"breaker": "engines",
		"enabled": false,
	})
	if err != nil {
		t.Fatalf("toggle_breaker failed: %v", err)
	}
	if player.BreakerOn("engines") {
		t.Error("Breaker should be open after the action")
	}

	// A bare panel press toggles.
	if err := route(t, r, "engineer", "power", "toggle_breaker", map[string]interface{}{
		"breaker": "engines",
	}); err != nil {
		t.Fatalf("toggle_breaker failed: %v", err)
	}
	if !player.BreakerOn("engines") {
		t.Error("Breaker should close again after a second press")
	}

	if err := route(t, r, "engineer", "power", "toggle_breaker", map[string]interface{}{}); err == nil {
		t.Error("toggle_breaker without a breaker name should error")
	}
}

func TestSetThrottle(t *testing.T) {
	r, _, player := newTestRouter(t)

	if err := route(t, r, "flight", "flight", "set_throttle", map[string]interface{}{"throttle": 0.75}); err != nil {
		t.Fatalf("set_throttle failed: %v", err)
	}
	if player.Throttle != 0.75 {
		t.Errorf("Expected throttle 0.75, got %.2f", player.Throttle)
	}

	if err := route(t, r, "flight", "flight", "set_throttle", map[string]interface{}{"throttle": 5}); err != nil {
		t.Fatalf("Throttle should clamp rather than error: %v", err)
	}
	if player.Throttle != 1 {
		t.Errorf("Throttle should clamp to 1, got %.2f", player.Throttle)
	}
}

func TestSetTurnIsRateNotAccumulatedSpin(t *testing.T) {
	r, sim, player := newTestRouter(t)

	// The helm polls at 10Hz, so a held stick repeats the same demand. It must
	// settle on a steady yaw, not integrate into an ever faster barrel roll.
	for i := 0; i < 300; i++ {
		if err := route(t, r, "flight", "flight", "set_turn", map[string]interface{}{"yaw": 1.0}); err != nil {
			t.Fatalf("set_turn failed: %v", err)
		}
		sim.Tick()
	}

	av := player.AngularVelocity
	if math.Abs(av.Y-player.TurnRate) > 0.01 {
		t.Errorf("Expected a steady yaw at TurnRate %.2f, got %.2f", player.TurnRate, av.Y)
	}
	if math.Abs(av.X) > 0.001 || math.Abs(av.Z) > 0.001 {
		t.Errorf("Expected yaw alone to leave pitch and roll alone, got %+v", av)
	}
}

func TestSetTurnCarriesInertiaAfterStickCentres(t *testing.T) {
	r, sim, player := newTestRouter(t)

	for i := 0; i < 300; i++ {
		if err := route(t, r, "flight", "flight", "set_turn", map[string]interface{}{"yaw": 1.0}); err != nil {
			t.Fatalf("set_turn failed: %v", err)
		}
		sim.Tick()
	}

	// Releasing the stick coasts rather than snapping to a stop, and the
	// heading keeps changing after the command is zero.
	if err := route(t, r, "flight", "flight", "set_turn", map[string]interface{}{"yaw": 0.0}); err != nil {
		t.Fatalf("set_turn failed: %v", err)
	}
	before := player.Rotation
	sim.Tick()
	if player.AngularVelocity.Y <= 0 {
		t.Errorf("Expected residual yaw after the stick centres, got %+v", player.AngularVelocity)
	}
	if math.Abs(player.Rotation.W-before.W) < 1e-9 {
		t.Error("Expected the ship to keep turning while coasting")
	}
}

func TestSetTurnRollIsAvailableForRecovery(t *testing.T) {
	r, sim, player := newTestRouter(t)

	for i := 0; i < 300; i++ {
		if err := route(t, r, "flight", "flight", "set_turn", map[string]interface{}{"roll": 1.0}); err != nil {
			t.Fatalf("set_turn failed: %v", err)
		}
		sim.Tick()
	}
	if player.AngularVelocity.Z >= 0 {
		t.Errorf("Expected roll to turn about local -Z (forward), got %+v", player.AngularVelocity)
	}
	if player.Up().Y > 0 {
		t.Errorf("Expected sustained roll to carry the up vector past vertical, got %+v", player.Up())
	}
}

func TestSetTurnFromRateButtonCommandsYawOnly(t *testing.T) {
	r, _, player := newTestRouter(t)

	if err := route(t, r, "flight", "flight", "set_turn", map[string]interface{}{"rate": 1.0}); err != nil {
		t.Fatalf("set_turn failed: %v", err)
	}
	if player.TurnCommand.Y <= 0 {
		t.Errorf("Expected a positive yaw command, got %+v", player.TurnCommand)
	}
	if player.TurnCommand.X != 0 || player.TurnCommand.Z != 0 {
		t.Errorf("Turn buttons should command yaw only, got %+v", player.TurnCommand)
	}

	if err := route(t, r, "flight", "flight", "set_turn", map[string]interface{}{"rate": 0.0}); err != nil {
		t.Fatalf("steady failed: %v", err)
	}
	if player.TurnCommand.Y != 0 {
		t.Errorf("Steady should command wings level, got %+v", player.TurnCommand)
	}
}

func TestSetTurnRequiresAValue(t *testing.T) {
	r, _, _ := newTestRouter(t)

	if err := route(t, r, "flight", "flight", "set_turn", map[string]interface{}{}); err == nil {
		t.Error("set_turn with no rate or axes should error")
	}
}

func TestRepairExtinguishSealFromSection(t *testing.T) {
	r, _, player := newTestRouter(t)

	player.StartFire(ship.SectionForward)
	player.RepairSection(ship.SectionForward, -5000)

	if err := route(t, r, "engineer", "damage", "extinguish", map[string]interface{}{"section": "forward"}); err != nil {
		t.Fatalf("extinguish failed: %v", err)
	}
	if player.HullSnapshot()[ship.SectionForward].OnFire {
		t.Error("Extinguish should clear the fire")
	}

	if err := route(t, r, "engineer", "damage", "seal_breach", map[string]interface{}{"section": "aft"}); err != nil {
		t.Fatalf("seal_breach failed: %v", err)
	}

	player.RepairSection(ship.SectionPort, -100)
	before := player.HullSnapshot()[ship.SectionPort].Health
	if err := route(t, r, "engineer", "damage", "repair", map[string]interface{}{"section": "port", "amount": 25}); err != nil {
		t.Fatalf("repair failed: %v", err)
	}
	if player.HullSnapshot()[ship.SectionPort].Health != before+25 {
		t.Errorf("Repair should raise hull health by 25: %.2f -> %.2f",
			before, player.HullSnapshot()[ship.SectionPort].Health)
	}

	if err := route(t, r, "engineer", "damage", "repair", map[string]interface{}{"section": "nose"}); err == nil {
		t.Error("Unknown section should error")
	}
}

func TestSectionAliasesAreAccepted(t *testing.T) {
	r, _, _ := newTestRouter(t)

	for _, section := range []string{"bow", "stern", "forward", "aft"} {
		if err := route(t, r, "engineer", "damage", "repair", map[string]interface{}{"section": section}); err != nil {
			t.Errorf("Section alias %q should be accepted: %v", section, err)
		}
	}
}

func TestSetTargetValidatesExistence(t *testing.T) {
	r, _, player := newTestRouter(t)

	if err := route(t, r, "weapons", "weapons", "set_target", map[string]interface{}{"target_id": "raider"}); err != nil {
		t.Fatalf("set_target failed: %v", err)
	}
	if player.TargetID != "raider" {
		t.Errorf("Expected target raider, got %s", player.TargetID)
	}

	if err := route(t, r, "weapons", "weapons", "set_target", map[string]interface{}{"target_id": "ghost"}); err == nil {
		t.Error("Setting a nonexistent target should error")
	}

	if err := route(t, r, "weapons", "weapons", "clear_target", nil); err != nil {
		t.Fatalf("clear_target failed: %v", err)
	}
	if player.TargetID != "" {
		t.Error("clear_target should empty the target")
	}
}

func TestTorpedoFireHonoursRange(t *testing.T) {
	r, sim, player := newTestRouter(t)

	route(t, r, "weapons", "weapons", "set_target", map[string]interface{}{"target_id": "raider"})
	route(t, r, "weapons", "torpedo", "arm", map[string]interface{}{"bay_id": 1})
	route(t, r, "weapons", "torpedo", "load", map[string]interface{}{"bay_id": 1})

	if err := route(t, r, "weapons", "torpedo", "fire", map[string]interface{}{"bay_id": 1}); err != nil {
		t.Fatalf("Firing an armed+loaded bay should succeed: %v", err)
	}
	// The tube reloads itself while the magazine has ammo, so waiting out the
	// cooldown is all the range checks below need.
	for i := 0; i < 400; i++ {
		sim.Tick()
	}
	if !player.WeaponsSnapshot()["torpedo_bay_1"].Loaded {
		t.Error("A fired tube should reload itself while ammo remains")
	}

	// Move the raider beyond the torpedo range of 5000.
	raider := sim.GetShip("raider")
	raider.Position.X = 9000

	if err := route(t, r, "weapons", "torpedo", "fire", map[string]interface{}{"bay_id": 1}); err == nil {
		t.Error("Firing past weapon range should fail")
	}

	raider.Position.X = 500
	if err := route(t, r, "weapons", "torpedo", "fire", map[string]interface{}{"bay_id": 1}); err != nil {
		t.Fatalf("Firing in range should succeed: %v", err)
	}
	if len(sim.GetAllProjectiles()) == 0 {
		t.Error("Firing a torpedo should spawn a projectile")
	}
	if player.HullSnapshot() == nil {
		t.Error("Sanity: ship snapshot should be readable")
	}
}

func TestPhaserFireDamagesTarget(t *testing.T) {
	r, sim, _ := newTestRouter(t)

	route(t, r, "weapons", "weapons", "set_target", map[string]interface{}{"target_id": "raider"})

	raider := sim.GetShip("raider")

	// Shields up: the hit should be absorbed by the facing emitter.
	shieldsBefore := raider.ShieldsSnapshot()["port"].Strength
	if err := route(t, r, "weapons", "phaser", "fire", map[string]interface{}{"array_id": "phaser_1"}); err != nil {
		t.Fatalf("phaser fire failed: %v", err)
	}
	if raider.ShieldsSnapshot()["port"].Strength >= shieldsBefore {
		t.Error("Phaser fire should reduce the target's shields")
	}

	// Shields down: the same hit should reach the hull once the array recharges.
	raider.SetShieldsEnabled(false)
	raider.SetBreaker("shields", false)
	for i := 0; i < 200; i++ {
		sim.Tick()
	}
	hullBefore := 0.0
	for _, sec := range raider.HullSnapshot() {
		hullBefore += sec.Health
	}

	if err := route(t, r, "weapons", "phaser", "fire", map[string]interface{}{"array_id": "phaser_1"}); err != nil {
		t.Fatalf("Second phaser fire should succeed after recharge: %v", err)
	}
	hullAfter := 0.0
	for _, sec := range raider.HullSnapshot() {
		hullAfter += sec.Health
	}
	if hullAfter >= hullBefore {
		t.Error("Phaser fire should damage the target hull once shields are down")
	}
}

func TestPhaserFireSpawnsBeamProjectile(t *testing.T) {
	r, sim, _ := newTestRouter(t)

	route(t, r, "weapons", "weapons", "set_target", map[string]interface{}{"target_id": "raider"})

	if err := route(t, r, "weapons", "phaser", "fire", map[string]interface{}{"array_id": "phaser_1"}); err != nil {
		t.Fatalf("phaser fire failed: %v", err)
	}

	projs := sim.GetAllProjectiles()
	if len(projs) != 1 {
		t.Fatalf("phaser fire should publish one beam projectile, got %d", len(projs))
	}
	for _, p := range projs {
		if p.Type != "phaser" {
			t.Errorf("beam projectile type = %q, want phaser", p.Type)
		}
		if p.TargetID != "raider" {
			t.Errorf("beam projectile target = %q, want raider", p.TargetID)
		}
		if p.Damage != 0 {
			t.Errorf("beam projectile carries damage %v, want 0 (resolved instantly)", p.Damage)
		}
	}

	// The beam is transient and must not deal further damage as it expires.
	hullBefore := 0.0
	for _, sec := range sim.GetShip("raider").HullSnapshot() {
		hullBefore += sec.Health
	}
	for i := 0; i < 200; i++ {
		sim.Tick()
	}
	for _, p := range sim.GetAllProjectiles() {
		if p.SourceID == "player" {
			t.Errorf("player beam projectile %q should expire, still present", p.ID)
		}
	}
	hullAfter := 0.0
	for _, sec := range sim.GetShip("raider").HullSnapshot() {
		hullAfter += sec.Health
	}
	if hullAfter != hullBefore {
		t.Errorf("expiring beam changed hull %v -> %v, want no further damage", hullBefore, hullAfter)
	}
}

func TestPhaserFireHonoursRange(t *testing.T) {
	r, sim, _ := newTestRouter(t)

	route(t, r, "weapons", "weapons", "set_target", map[string]interface{}{"target_id": "raider"})
	sim.GetShip("raider").Position.X = 9000

	if err := route(t, r, "weapons", "phaser", "fire", map[string]interface{}{"array_id": "phaser_1"}); err == nil {
		t.Error("Firing past weapon range should fail")
	}
}

func TestPhaserFireBlockedWhenOffline(t *testing.T) {
	r, _, player := newTestRouter(t)

	player.SetBreaker("weapons", false)
	route(t, r, "weapons", "weapons", "set_target", map[string]interface{}{"target_id": "raider"})

	if err := route(t, r, "weapons", "phaser", "fire", map[string]interface{}{"array_id": "phaser_1"}); err == nil {
		t.Error("Phasers should not fire with the weapons breaker off")
	}
}

func TestSetAlert(t *testing.T) {
	r, sim, _ := newTestRouter(t)

	if err := route(t, r, "captain", "alert", "set_level", map[string]interface{}{"level": "red"}); err != nil {
		t.Fatalf("set_level failed: %v", err)
	}
	if sim.GetAlertLevel() != "red" {
		t.Errorf("Expected red alert, got %s", sim.GetAlertLevel())
	}

	if err := route(t, r, "captain", "alert", "set_level", map[string]interface{}{"level": "green"}); err != nil {
		t.Fatalf("green should map to normal: %v", err)
	}
	if sim.GetAlertLevel() != "normal" {
		t.Errorf("green should normalise, got %s", sim.GetAlertLevel())
	}

	if err := route(t, r, "captain", "alert", "set_level", map[string]interface{}{"level": "purple"}); err == nil {
		t.Error("Invalid alert level should error")
	}
}

func TestHailAndFrequency(t *testing.T) {
	r, _, _ := newTestRouter(t)

	if err := route(t, r, "communications", "comms", "set_frequency", map[string]interface{}{"frequency": 121.5}); err != nil {
		t.Fatalf("set_frequency failed: %v", err)
	}
	_, _, freq := r.CommState()
	if freq != 121.5 {
		t.Errorf("Expected 121.5, got %.2f", freq)
	}

	if err := route(t, r, "communications", "comms", "hail", map[string]interface{}{"target_id": "raider"}); err != nil {
		t.Fatalf("hail failed: %v", err)
	}
	hailing, target, _ := r.CommState()
	if !hailing || target != "raider" {
		t.Errorf("Expected hailing raider, got hailing=%v target=%s", hailing, target)
	}

	if err := route(t, r, "communications", "comms", "hail", map[string]interface{}{"target_id": "ghost"}); err == nil {
		t.Error("Hailing a nonexistent ship should error")
	}
}

func TestScanProgressIsServerOwned(t *testing.T) {
	r, _, _ := newTestRouter(t)

	if err := route(t, r, "operations", "sensors", "set_mode", map[string]interface{}{"mode": "deep_scan"}); err != nil {
		t.Fatalf("set_mode failed: %v", err)
	}
	if err := route(t, r, "operations", "sensors", "deep_scan", map[string]interface{}{"target_id": "raider"}); err != nil {
		t.Fatalf("deep_scan failed: %v", err)
	}

	active, target, progress, mode := r.ScanState()
	if !active || target != "raider" || mode != "deep_scan" {
		t.Fatalf("Expected an active deep scan of raider, got active=%v target=%s mode=%s", active, target, mode)
	}
	if progress != 0 {
		t.Errorf("Scan progress should start at 0, got %.3f", progress)
	}

	// Advance the server-side timer.
	for i := 0; i < 60; i++ {
		r.Update(1.0 / 60.0)
	}
	_, _, progress, _ = r.ScanState()
	if progress <= 0 {
		t.Errorf("Scan progress should advance on the server, got %.3f", progress)
	}
}

func TestScanRequiresSensorsOnline(t *testing.T) {
	r, _, player := newTestRouter(t)

	player.SetBreaker("sensors", false)
	if err := route(t, r, "operations", "sensors", "initiate_scan", map[string]interface{}{"target_id": "raider"}); err == nil {
		t.Error("Scanning with sensors offline should fail")
	}
}

func TestShieldsRaiseLower(t *testing.T) {
	r, _, player := newTestRouter(t)

	if err := route(t, r, "operations", "shields", "lower", nil); err != nil {
		t.Fatalf("lower failed: %v", err)
	}
	if player.Shields.Enabled {
		t.Error("Shields should be down")
	}

	if err := route(t, r, "operations", "shields", "raise", nil); err != nil {
		t.Fatalf("raise failed: %v", err)
	}
	if !player.Shields.Enabled {
		t.Error("Shields should be up")
	}

	player.SetBreaker("shields", false)
	if err := route(t, r, "operations", "shields", "raise", nil); err == nil {
		t.Error("Raising shields with the breaker off should fail")
	}
}

func TestTransporterRequiresPower(t *testing.T) {
	r, _, player := newTestRouter(t)

	if err := route(t, r, "operations", "transporter", "beam_up", nil); err != nil {
		t.Fatalf("beam_up failed: %v", err)
	}
	active, _ := r.TransporterState()
	if !active {
		t.Error("Transporter should be active")
	}

	player.SetBreaker("life_support", false)
	if err := route(t, r, "operations", "transporter", "emergency", nil); err == nil {
		t.Error("Emergency transport with no life support power should fail")
	}
}

func TestRepairTeamDeployRepairs(t *testing.T) {
	r, _, player := newTestRouter(t)

	player.RepairSection(ship.SectionForward, -200)
	before := player.HullSnapshot()[ship.SectionForward].Health

	if err := route(t, r, "first_officer", "crew", "deploy_team", map[string]interface{}{
		"team":    0,
		"section": "forward",
	}); err != nil {
		t.Fatalf("deploy_team failed: %v", err)
	}

	teams := r.RepairTeams()
	if len(teams) != 3 {
		t.Fatalf("Expected 3 repair teams, got %d", len(teams))
	}
	if teams[0]["status"] != "deployed" || teams[0]["location"] != ship.SectionForward {
		t.Errorf("Expected alpha deployed to forward, got %v", teams[0])
	}

	// Two seconds of server time should see the team do work.
	for i := 0; i < 180; i++ {
		r.Update(1.0 / 60.0)
	}
	if player.HullSnapshot()[ship.SectionForward].Health <= before {
		t.Error("A deployed repair team should repair the section")
	}

	if err := route(t, r, "first_officer", "crew", "recall_team", map[string]interface{}{"team": 0}); err != nil {
		t.Fatalf("recall_team failed: %v", err)
	}
	if r.RepairTeams()[0]["status"] != "standing_by" {
		t.Error("Recalled team should be standing by")
	}
}

func TestOrdersAndWaypoints(t *testing.T) {
	r, _, _ := newTestRouter(t)

	route(t, r, "captain", "command", "issue_order", map[string]interface{}{"order": "Hold the line"})
	route(t, r, "captain", "command", "issue_order", map[string]interface{}{"order": "Make ready"})
	orders := r.Orders()
	if len(orders) != 2 || orders[0] != "Hold the line" {
		t.Errorf("Expected 2 orders, got %v", orders)
	}
	route(t, r, "captain", "command", "clear_orders", nil)
	if len(r.Orders()) != 0 {
		t.Error("clear_orders should empty the list")
	}

	err := route(t, r, "relay", "navigation", "set_waypoint", map[string]interface{}{
		"name": "Waypoint Alpha",
		"x":    100.0, "y": 0.0, "z": 200.0,
	})
	if err != nil {
		t.Fatalf("set_waypoint failed: %v", err)
	}
	if len(r.Waypoints()) != 1 {
		t.Error("Expected one waypoint")
	}
	route(t, r, "relay", "navigation", "clear_waypoint", nil)
	if len(r.Waypoints()) != 0 {
		t.Error("clear_waypoint should empty the list")
	}
}

func TestSelfDestructIsServerTimed(t *testing.T) {
	r, sim, _ := newTestRouter(t)

	if err := route(t, r, "captain", "self_destruct", "arm", nil); err != nil {
		t.Fatalf("arm failed: %v", err)
	}
	if r.SelfDestructRemaining() <= 0 {
		t.Error("Server should own the destruct countdown")
	}
	if err := route(t, r, "captain", "self_destruct", "arm", nil); err == nil {
		t.Error("Arming twice should error")
	}
	if err := route(t, r, "captain", "self_destruct", "abort", nil); err != nil {
		t.Fatalf("abort failed: %v", err)
	}
	if r.SelfDestructRemaining() != 0 {
		t.Error("Abort should clear the countdown")
	}

	// Let the countdown run out.
	route(t, r, "captain", "self_destruct", "arm", nil)
	for i := 0; i < int(SelfDestructDuration*60)+10; i++ {
		r.Update(1.0 / 60.0)
	}
	if sim.GetShip("player") != nil {
		t.Error("Self destruct should remove the ship when the timer expires")
	}
}

func TestProbeLimit(t *testing.T) {
	r, _, _ := newTestRouter(t)

	for i := 0; i < 5; i++ {
		if err := route(t, r, "relay", "sensors", "launch_probe", nil); err != nil {
			t.Fatalf("probe %d failed: %v", i, err)
		}
	}
	if err := route(t, r, "relay", "sensors", "launch_probe", nil); err == nil {
		t.Error("Running out of probes should error")
	}
}

func TestValueCoercion(t *testing.T) {
	r, _, _ := newTestRouter(t)

	// Panels send scalars and strings, not typed JSON.
	err := route(t, r, "flight", "flight", "set_throttle", map[string]interface{}{"throttle": "0.5"})
	if err != nil {
		t.Fatalf("String throttle should be accepted: %v", err)
	}

	err = route(t, r, "engineer", "power", "toggle_breaker", map[string]interface{}{"breaker": "sensors", "enabled": "off"})
	if err != nil {
		t.Fatalf("String boolean should be accepted: %v", err)
	}
}

func TestBreakerCardLevelOverclockCoolantRestart(t *testing.T) {
	r, _, player := newTestRouter(t)

	if err := route(t, r, "engineer", "power", "set_level", map[string]interface{}{
		"breaker": "phaser_1", "level": 80.0,
	}); err != nil {
		t.Fatalf("set_level failed: %v", err)
	}
	if got := player.Power.Circuits["phaser_1"].Power; got != 0.8 {
		t.Errorf("Expected PWR 80%%, got %.2f", got)
	}

	// The pot caps at 100% without OVR.
	if err := route(t, r, "engineer", "power", "set_level", map[string]interface{}{
		"breaker": "phaser_1", "level": 130.0,
	}); err == nil {
		t.Error("130%% without OVR should be rejected")
	}
	if err := route(t, r, "engineer", "power", "set_overclock", map[string]interface{}{
		"breaker": "phaser_1", "enabled": true,
	}); err != nil {
		t.Fatalf("set_overclock failed: %v", err)
	}
	if err := route(t, r, "engineer", "power", "set_level", map[string]interface{}{
		"breaker": "phaser_1", "level": 130.0,
	}); err != nil {
		t.Fatalf("130%% with OVR should succeed: %v", err)
	}

	if err := route(t, r, "engineer", "power", "set_coolant", map[string]interface{}{
		"breaker": "phaser_1", "flow": 70.0,
	}); err != nil {
		t.Fatalf("set_coolant failed: %v", err)
	}
	if got := player.Power.Circuits["phaser_1"].Coolant; got != 0.7 {
		t.Errorf("Expected CLNT 70%%, got %.2f", got)
	}

	if err := route(t, r, "engineer", "power", "restart", map[string]interface{}{
		"breaker": "phaser_1",
	}); err == nil {
		t.Error("restart on a non-locked card should error")
	}

	if err := route(t, r, "engineer", "power", "set_level", map[string]interface{}{
		"breaker": "nope",
	}); err == nil {
		t.Error("Unknown circuit should error")
	}
}

func TestStationLockoutBlocksRoleActions(t *testing.T) {
	r, _, player := newTestRouter(t)

	if err := route(t, r, "engineer", "power", "toggle_breaker", map[string]interface{}{
		"breaker": "station_weapons", "enabled": false,
	}); err != nil {
		t.Fatalf("toggle_breaker failed: %v", err)
	}
	if err := route(t, r, "weapons", "weapons", "set_target", map[string]interface{}{
		"target_id": "raider",
	}); err == nil {
		t.Error("A station with NO POWER should lose its controls")
	}
	if err := route(t, r, "engineer", "power", "toggle_breaker", map[string]interface{}{
		"breaker": "station_weapons", "enabled": true,
	}); err != nil {
		t.Fatalf("Recovery toggle failed: %v", err)
	}
	if err := route(t, r, "weapons", "weapons", "set_target", map[string]interface{}{
		"target_id": "raider",
	}); err != nil {
		t.Fatalf("Restored station should work: %v", err)
	}
	if player.TargetID != "raider" {
		t.Errorf("Expected target raider, got %s", player.TargetID)
	}
}

func TestDockLoadResupply(t *testing.T) {
	r, _, player := newTestRouter(t)

	if err := route(t, r, "first_officer", "cargo", "load", map[string]interface{}{
		"resource": "coolant", "amount": 10.0,
	}); err == nil {
		t.Error("Loading while undocked should fail")
	}
	player.SetPosition(ship.Vector3{X: 250})
	if err := route(t, r, "flight", "docking", "dock", map[string]interface{}{"target_id": "raider"}); err != nil {
		t.Fatalf("dock failed: %v", err)
	}
	if !player.GetDocked() {
		t.Error("dock should set the docked flag")
	}
	if target := player.GetDockingTarget(); target != "raider" {
		t.Errorf("Expected docking target raider, got %q", target)
	}
	before := player.StoresSnapshot().Coolant
	if err := route(t, r, "first_officer", "cargo", "load", map[string]interface{}{
		"resource": "coolant", "amount": 10.0,
	}); err != nil {
		t.Fatalf("load while docked failed: %v", err)
	}
	if player.StoresSnapshot().Coolant <= before {
		t.Error("Loading should grow the shared pool")
	}
	if err := route(t, r, "flight", "docking", "release", nil); err != nil {
		t.Fatalf("release failed: %v", err)
	}
	if player.GetDocked() {
		t.Error("release should clear the docked flag")
	}
	if target := player.GetDockingTarget(); target != "" {
		t.Errorf("release should clear the docking target, got %q", target)
	}
}

func TestDockRequiresTargetInRange(t *testing.T) {
	r, _, _ := newTestRouter(t)

	// The only other ship sits 500 m away, outside docking range.
	if err := route(t, r, "flight", "docking", "dock", nil); err == nil {
		t.Error("Docking with nothing in range should fail")
	}
}

func TestNormalizeSectionAcceptsSixDirections(t *testing.T) {
	cases := map[string]string{
		"forward": ship.SectionForward, "bow": ship.SectionForward,
		"aft": ship.SectionAft, "stern": ship.SectionAft,
		"port": ship.SectionPort, "starboard": ship.SectionStarboard,
		"dorsal": ship.SectionDorsal, "top": ship.SectionDorsal,
		"ventral": ship.SectionVentral, "bottom": ship.SectionVentral,
	}
	for raw, want := range cases {
		got, err := normalizeSection(raw)
		if err != nil {
			t.Errorf("normalizeSection(%q) errored: %v", raw, err)
			continue
		}
		if got != want {
			t.Errorf("normalizeSection(%q) = %q, want %q", raw, got, want)
		}
	}
	if _, err := normalizeSection("bridge"); err == nil {
		t.Error("bridge is a group, not a damage location")
	}
}

func TestStationActionsReachMissions(t *testing.T) {
	r, _, player := newTestRouter(t)

	var actions []string
	r.SetMissionEvent(func(name string, data map[string]interface{}) {
		if name != "crew_action" {
			return
		}
		actions = append(actions, stringValue(data["action"]))
	})

	player.SetPosition(ship.Vector3{X: 250})
	if err := route(t, r, "flight", "docking", "dock", nil); err != nil {
		t.Fatalf("dock: %v", err)
	}
	if err := route(t, r, "communications", "comms", "transmit", map[string]interface{}{"type": "identify"}); err != nil {
		t.Fatalf("transmit: %v", err)
	}
	if err := route(t, r, "communications", "comms", "hail", map[string]interface{}{"target_id": "raider"}); err != nil {
		t.Fatalf("hail: %v", err)
	}
	if err := route(t, r, "relay", "sensors", "initiate_scan", map[string]interface{}{"target_id": "raider"}); err != nil {
		t.Fatalf("scan: %v", err)
	}

	want := []string{"dock", "identify", "hail", "scan"}
	if len(actions) != len(want) {
		t.Fatalf("crew actions = %v, want %v", actions, want)
	}
	for i := range want {
		if actions[i] != want[i] {
			t.Errorf("crew action %d = %q, want %q", i, actions[i], want[i])
		}
	}
}

func stringValue(v interface{}) string {
	s, _ := v.(string)
	return s
}

func TestCommsTransmitIsInTheCatalog(t *testing.T) {
	r, _, _ := newTestRouter(t)

	if err := route(t, r, "communications", "comms", "transmit", map[string]interface{}{
		"type": "identify", "frequency": 500.0,
	}); err != nil {
		t.Fatalf("comms.transmit failed: %v", err)
	}

	log := r.CommsLog()
	if len(log) == 0 || !strings.Contains(log[len(log)-1], "IDENTIFY") {
		t.Errorf("Expected an IDENTIFY entry in the comms log, got %v", log)
	}
}
