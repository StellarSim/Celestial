package input

import (
	"fmt"
	"log"
	"math"

	"celestial/internal/simulation"
)

// Transit describes the current jump between systems.
type Transit struct {
	Origin        string
	Destination   string
	Gate          string
	ArrivalGate   string
	TravelSeconds float64
	Elapsed       float64
	Remaining     float64
}

func (ar *ActionRouter) handleJump(action *Action) error {
	d := valueDict(action)
	target := dictString(d, "system_id")
	if target == "" {
		target = dictString(d, "system")
	}
	if target == "" {
		return fmt.Errorf("jump requires system_id")
	}

	ar.mu.Lock()
	defer ar.mu.Unlock()

	if ar.transit.Destination != "" {
		return fmt.Errorf("ship is already in transit to %s", ar.transit.Destination)
	}
	origin := ar.simulator.CurrentSystem()
	if origin == "" {
		return fmt.Errorf("no active system")
	}
	if target == origin {
		return fmt.Errorf("ship is already in %s", target)
	}
	link, ok := ar.simulator.LinkBetween(origin, target)
	if !ok {
		return fmt.Errorf("no jump route from %s to %s", origin, target)
	}
	if link.Gate == "" || link.ArrivalGate == "" {
		return fmt.Errorf("route %s -> %s has no gates", origin, target)
	}
	if link.TravelSeconds <= 0 {
		return fmt.Errorf("route %s -> %s has no travel time", origin, target)
	}
	originGate, ok := ar.simulator.GetObject(link.Gate)
	if !ok || originGate.SystemID != origin {
		return fmt.Errorf("origin gate %s not found in %s", link.Gate, origin)
	}
	if err := ar.simulator.ValidateSystem(target); err != nil {
		return fmt.Errorf("destination system %s is offline: %w", target, err)
	}
	if _, ok := ar.simulator.SystemObject(target, link.ArrivalGate); !ok {
		return fmt.Errorf("arrival gate %s is offline in %s", link.ArrivalGate, target)
	}
	sh := ar.getPlayerShip()
	if sh == nil {
		return fmt.Errorf("no player ship")
	}
	pos := sh.GetPosition()
	dx := pos.X - originGate.Position.X
	dy := pos.Y - originGate.Position.Y
	dz := pos.Z - originGate.Position.Z
	if math.Sqrt(dx*dx+dy*dy+dz*dz) > simulation.JumpGateRange {
		return fmt.Errorf("ship is not in jump range of gate %s", link.Gate)
	}

	sh.SetPosition(pos)
	sh.SetThrottle(0)
	sh.SetLocalRotationRate(0, 0, 0)
	ar.autopilot = false
	ar.transit = Transit{
		Origin:        origin,
		Destination:   target,
		Gate:          link.Gate,
		ArrivalGate:   link.ArrivalGate,
		TravelSeconds: link.TravelSeconds,
		Remaining:     link.TravelSeconds,
	}
	return nil
}

func (ar *ActionRouter) updateTransit(dt float64) {
	ar.mu.Lock()
	if ar.transit.Destination == "" {
		ar.mu.Unlock()
		return
	}
	ar.transit.Elapsed += dt
	ar.transit.Remaining -= dt
	if ar.transit.Remaining > 0 {
		ar.mu.Unlock()
		return
	}
	done := ar.transit
	ar.transit = Transit{}
	ar.mu.Unlock()

	if err := ar.simulator.JumpToSystem(done.Destination, done.ArrivalGate); err != nil {
		log.Printf("Failed to complete jump to %s: %v", done.Destination, err)
	}
}

// CurrentTransit returns a copy of the active transit, or nil when idle.
func (ar *ActionRouter) CurrentTransit() *Transit {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	if ar.transit.Destination == "" {
		return nil
	}
	t := ar.transit
	return &t
}

// TransitState returns the wire shape for state_update, or nil when idle.
func (ar *ActionRouter) TransitState() map[string]interface{} {
	t := ar.CurrentTransit()
	if t == nil {
		return nil
	}
	remaining := t.Remaining
	if remaining < 0 {
		remaining = 0
	}
	return map[string]interface{}{
		"active":         true,
		"origin":         t.Origin,
		"destination":    t.Destination,
		"gate":           t.Gate,
		"arrival_gate":   t.ArrivalGate,
		"travel_seconds": t.TravelSeconds,
		"elapsed":        t.Elapsed,
		"remaining":      remaining,
	}
}

func blockedDuringTransit(system, action string) bool {
	if system == "navigation" && action == "jump" {
		return false
	}
	switch system {
	case "flight", "navigation", "docking":
		return true
	default:
		return false
	}
}
