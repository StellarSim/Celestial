package ship

import (
	"math"
	"testing"

	"celestial/internal/config"
)

// The shipped cruiser must stay steerable at full throttle: throttling up
// must not brown out the maneuvering thrusters completely.
func TestHelmKeepsAuthorityAtFullThrottle(t *testing.T) {
	classes, err := config.LoadShipClasses("../../configs/ships")
	if err != nil {
		t.Fatalf("LoadShipClasses: %v", err)
	}
	class, ok := classes["player_cruiser"]
	if !ok {
		t.Fatal("player_cruiser class missing")
	}

	sh := NewShip("player", "player_cruiser", "Endeavour", class, true)
	sh.SetThrottle(1)
	sh.SetLocalRotationRate(0, 1, 0)
	for i := 0; i < 300; i++ {
		sh.Update(1.0 / 60.0)
	}

	if alloc := sh.Power.Circuits["maneuvering_thrust_port"].Alloc; alloc <= 0 {
		t.Errorf("Maneuvering thrusters lost all power at full throttle (alloc %.2f)", alloc)
	}
	if yaw := math.Abs(sh.AngularVelocity.Y); yaw < 0.05 {
		t.Errorf("Helm should keep turning at full throttle, got yaw rate %.3f", yaw)
	}
}

func TestReactorDefaults(t *testing.T) {
	sh := NewShip("ship_1", "test_ship", "Test Ship", testClass(), true)

	if sh.Power.NominalOutput != 600 {
		t.Errorf("Expected nominal output 600, got %.0f", sh.Power.NominalOutput)
	}
	if sh.Power.OverclockCap != OverclockCapDefault {
		t.Errorf("Expected overclock cap %.1f, got %.1f", OverclockCapDefault, sh.Power.OverclockCap)
	}
}

func TestEveryDeviceHasACircuit(t *testing.T) {
	sh := NewShip("ship_1", "test_ship", "Test Ship", testClass(), true)

	for _, id := range []string{"main_1", "phaser_1", "torpedo_bay_1", "shields_forward", "sensors", "reactor"} {
		c, ok := sh.Power.Circuits[id]
		if !ok {
			t.Errorf("Expected a circuit for %s", id)
			continue
		}
		if c.BaseDraw <= 0 && id != "reactor" {
			t.Errorf("Circuit %s carries no draw", id)
		}
	}
	for _, id := range []string{"viewscreen", "station_weapons", "bridge_lighting_main"} {
		c, ok := sh.Power.Circuits[id]
		if !ok {
			t.Errorf("Expected a room circuit for %s", id)
			continue
		}
		if c.BaseDraw <= 0 {
			t.Errorf("Room circuit %s draws nothing", id)
		}
	}
}

func TestInfinitePowerCoversEveryDemand(t *testing.T) {
	sh := NewShip("ship_1", "test_ship", "Test Ship", testClass(), true)
	sh.SetInfinitePower(true)
	sh.Power.NominalOutput = 1
	for i := 0; i < 10; i++ {
		sh.Update(1.0 / 60.0)
	}
	if sh.Power.Brownout != 1.0 {
		t.Errorf("Infinite power should never brown out, got %.2f", sh.Power.Brownout)
	}
	if c := sh.Power.Circuits["phaser_1"]; c.Alloc != 1.0 {
		t.Errorf("Circuit allocation = %.2f, want 1", c.Alloc)
	}

	sh.SetInfinitePower(false)
	sh.Power.BatteryCharge = 0
	for i := 0; i < 10; i++ {
		sh.Update(1.0 / 60.0)
	}
	if sh.Power.Brownout >= 1.0 {
		t.Errorf("A 1 W reactor should brown out without the dev flag, got %.2f", sh.Power.Brownout)
	}
}

func TestPowerLevelNeedsOverclockPast100(t *testing.T) {
	sh := NewShip("ship_1", "test_ship", "Test Ship", testClass(), true)

	if err := sh.SetPowerLevel("phaser_1", 120); err == nil {
		t.Error("120% without OVR should be rejected")
	}
	if err := sh.SetOverclock("phaser_1", true); err != nil {
		t.Fatalf("SetOverclock: %v", err)
	}
	if err := sh.SetPowerLevel("phaser_1", 150); err != nil {
		t.Fatalf("150%% with OVR should be accepted: %v", err)
	}
	if err := sh.SetOverclock("phaser_1", false); err != nil {
		t.Fatalf("SetOverclock off: %v", err)
	}
	if got := sh.Power.Circuits["phaser_1"].Power; got > 1.0 {
		t.Errorf("Dropping OVR should clamp PWR to 100%%, got %.2f", got)
	}
	if err := sh.SetPowerLevel("viewscreen", 50); err == nil {
		t.Error("Rockers take no PWR level")
	}
}

// A card run hot force-disables with the breaker where left.
func TestOverheatLocksOutWithoutTrippingBreaker(t *testing.T) {
	sh := NewShip("ship_1", "test_ship", "Test Ship", testClass(), true)

	if err := sh.SetOverclock("phaser_1", true); err != nil {
		t.Fatalf("SetOverclock: %v", err)
	}
	if err := sh.SetPowerLevel("phaser_1", 150); err != nil {
		t.Fatalf("SetPowerLevel: %v", err)
	}
	if err := sh.SetCoolantFlow("phaser_1", 0); err != nil {
		t.Fatalf("SetCoolantFlow: %v", err)
	}

	locked := false
	for i := 0; i < 6000 && !locked; i++ {
		sh.Update(0.1)
		locked = sh.Power.Circuits["phaser_1"].LockedOut
	}
	if !locked {
		t.Fatal("A card run at 150% with no coolant should lock out")
	}
	if !sh.Power.Circuits["phaser_1"].Enabled {
		t.Error("Breakers never trip: the switch must stay where left")
	}
	if sh.FireWeapon("phaser_1", "target_1") {
		t.Error("A locked out array must refuse fire")
	}
	if err := sh.RestartCircuit("phaser_1"); err == nil {
		t.Error("Restart while hot should be rejected")
	}
	for i := 0; i < 6000; i++ {
		sh.Update(0.5)
	}
	if err := sh.RestartCircuit("phaser_1"); err != nil {
		t.Fatalf("Restart once cool should succeed: %v", err)
	}
}

func TestCoolantPumpCapacityAndConsumption(t *testing.T) {
	sh := NewShip("ship_1", "test_ship", "Test Ship", testClass(), true)

	for _, c := range sh.Power.Circuits {
		c.Coolant = 0
	}
	sh.Power.CoolantPumpCapacity = 1.0
	if err := sh.SetCoolantFlow("phaser_1", 80); err != nil {
		t.Fatalf("SetCoolantFlow: %v", err)
	}
	if err := sh.SetCoolantFlow("torpedo_bay_1", 80); err == nil {
		t.Error("Total flow past one pump should be rejected")
	}

	before := sh.Stores.Coolant
	for i := 0; i < 60; i++ {
		sh.Update(1.0 / 60.0)
	}
	if sh.Stores.Coolant >= before {
		t.Error("Cooling should burn the finite reserve")
	}
}

func TestOverloadBrownsOutGradually(t *testing.T) {
	sh := NewShip("ship_1", "test_ship", "Test Ship", testClass(), true)

	sh.Update(0.1)
	if sh.Power.Brownout != 1.0 {
		t.Fatalf("Balanced grid should read 1.0, got %.2f", sh.Power.Brownout)
	}
	for _, c := range sh.Power.Circuits {
		c.Enabled = true
	}
	sh.Power.NominalOutput = 10
	sh.Power.BatteryCharge = 0
	for i := 0; i < 10; i++ {
		sh.Update(0.1)
	}
	if sh.Power.Brownout >= 1.0 {
		t.Error("An overloaded grid should brown out below 1.0")
	}
	for _, c := range sh.Power.Circuits {
		if !c.Enabled {
			t.Error("Brownout must never open a breaker")
		}
	}
}

func TestBrownoutShedsIncidentalFirst(t *testing.T) {
	sh := NewShip("ship_1", "test_ship", "Test Ship", testClass(), true)

	sh.Power.NominalOutput = 200
	sh.Power.BatteryCharge = 0
	for i := 0; i < 10; i++ {
		sh.Update(0.1)
	}
	viewscreen := sh.Power.Circuits["viewscreen"]
	sensors := sh.Power.Circuits["sensors"]
	if viewscreen.Alloc >= 1.0 {
		t.Errorf("Incidental room circuits should shed first, alloc %.2f", viewscreen.Alloc)
	}
	if sensors.Alloc < 1.0 {
		t.Errorf("Essential sensors should keep power longest, alloc %.2f", sensors.Alloc)
	}
}

func TestEmptyCoolantStopsCooling(t *testing.T) {
	sh := NewShip("ship_1", "test_ship", "Test Ship", testClass(), true)

	if err := sh.SetCoolantFlow("phaser_1", 100); err != nil {
		t.Fatalf("SetCoolantFlow: %v", err)
	}
	sh.Stores.Coolant = 0
	before := sh.Power.Circuits["phaser_1"].Temp
	for i := 0; i < 60; i++ {
		sh.Update(1.0 / 60.0)
	}
	if sh.Power.Circuits["phaser_1"].Temp <= before {
		t.Error("With no coolant, full flow should not stop heat climbing")
	}
}

func TestDockedCannotFightOrMove(t *testing.T) {
	sh := NewShip("ship_1", "test_ship", "Test Ship", testClass(), true)
	sh.MutateWeapon("torpedo_bay_1", func(w *Weapon) error {
		w.Armed = true
		w.Loaded = true
		return nil
	})

	sh.SetDocked(true)
	if sh.FireWeapon("torpedo_bay_1", "target_1") {
		t.Error("Docked ships cannot fire")
	}
	sh.SetThrottle(1.0)
	for i := 0; i < 60; i++ {
		sh.Update(1.0 / 60.0)
	}
	if math.Abs(sh.Velocity.Z) > 0.001 {
		t.Errorf("Docked ships cannot move, got velocity %.3f", sh.Velocity.Z)
	}
}

// Room power gates the station, never the ship.
func TestRoomCircuitGatesStationNotShip(t *testing.T) {
	sh := NewShip("ship_1", "test_ship", "Test Ship", testClass(), true)

	sh.SetBreaker("station_weapons", false)
	if sh.StationOnline("weapons") {
		t.Error("station_weapons off should read offline")
	}
	if got := ResolveDisplay(false, true, false, false); got != "NO POWER" {
		t.Errorf("De-powered display should read NO POWER, got %q", got)
	}
	sh.MutateWeapon("torpedo_bay_1", func(w *Weapon) error {
		w.Armed = true
		w.Loaded = true
		return nil
	})
	if !sh.FireWeapon("torpedo_bay_1", "target_1") {
		t.Error("Room display power must not affect ship function")
	}
}
