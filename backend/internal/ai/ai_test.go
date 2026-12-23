package ai

import (
	"celestial/internal/config"
	"celestial/internal/ship"
	"testing"
)

func testShip(id string) *ship.Ship {
	class := &config.ShipClass{ID: "test", Name: "Test", Mass: 1000, MaxSpeed: 100, Acceleration: 10, TurnRate: 1}
	return ship.NewShip(id, "test", id, class, false)
}

func TestScriptedOrders(t *testing.T) {
	c := NewController()
	sh := testShip("sh")
	all := map[string]*ship.Ship{"sh": sh, "other": testShip("other")}

	c.OrderMove(ship.Vector3{X: 1000})
	if c.State != "move" {
		t.Fatalf("State = %q, want move", c.State)
	}
	c.Update(0.1, sh, all)
	if sh.Throttle == 0 {
		t.Error("move should apply thrust toward the point")
	}

	c.OrderHold()
	c.Update(0.1, sh, all)
	if sh.Throttle != 0 {
		t.Errorf("hold should cut thrust, got %.2f", sh.Throttle)
	}

	c.OrderEscort("other")
	if c.State != "escort" {
		t.Fatalf("State = %q, want escort", c.State)
	}
	c.Update(0.1, sh, all)

	c.OrderPatrol([]ship.Vector3{{X: 100}, {X: 200}})
	if c.State != "patrol_route" {
		t.Fatalf("State = %q, want patrol_route", c.State)
	}
	c.Update(0.1, sh, all)

	clone := c.Clone()
	if len(clone.PatrolPoints) != 2 {
		t.Errorf("clone should carry the patrol route, got %v", clone.PatrolPoints)
	}
	clone.PatrolPoints[0] = ship.Vector3{X: 999}
	if c.PatrolPoints[0].X == 999 {
		t.Error("clone should not alias the live patrol route")
	}
}

func hostilePair(a, b string) bool {
	return a == "pirate" && b == "civilian"
}

func TestHostileHookOverridesLegacyRule(t *testing.T) {
	c := NewController()
	c.Hostile = hostilePair

	pirate := &ship.Ship{ID: "p"}
	pirate.SetFaction("pirate")
	civilian := &ship.Ship{ID: "c"}
	civilian.SetFaction("civilian")

	if !c.isHostileTo(pirate, civilian) {
		t.Error("hooked pairing should be hostile")
	}
	if c.isHostileTo(civilian, pirate) {
		t.Error("reverse pairing should not be hostile")
	}
}

func TestLegacyRuleWithoutHook(t *testing.T) {
	c := NewController()

	a := &ship.Ship{ID: "a"}
	a.SetFaction("pirate")
	b := &ship.Ship{ID: "b"}
	b.SetFaction("civilian")

	if !c.isHostileTo(a, b) {
		t.Error("different factions should be hostile without a hook")
	}
	if c.isHostileTo(a, a) {
		t.Error("same faction should not be hostile without a hook")
	}
}
