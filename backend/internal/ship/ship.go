package ship

import (
	"celestial/internal/config"
	"fmt"
	"math"
	"math/rand"
	"sync"
)

// Canonical damage section names: the six directions of the hull.
const (
	SectionForward   = "forward"
	SectionAft       = "aft"
	SectionPort      = "port"
	SectionStarboard = "starboard"
	SectionDorsal    = "dorsal"
	SectionVentral   = "ventral"
)

const (
	// Turn demand is clamped to this multiple of the class TurnRate, so the
	// helm hard-turn buttons can ask for twice the normal rate without runaway.
	maxTurnDemand = 2.0
	// turnAccel is the angular acceleration in rad/s^2 the ship uses to wind
	// up to and unwind from a commanded turn rate. Higher is more responsive,
	// lower is more inertia.
	turnAccel = 6.0
)

const (
	// Drag is a function of throttle rather than a single constant. Under
	// thrust it stays low so that MaxSpeed, not the drag terminal velocity,
	// is what caps the ship, and the engines dominate the ramp. As the
	// throttle closes it ramps up so the ship settles instead of coasting
	// indefinitely. A single rate cannot give both a quick ramp and a
	// decisive stop.
	dragRateThrusting = 0.02
	dragRateCoasting  = 2.0
)

// Canonical power breaker names.
var BreakerNames = []string{
	"reactor", "engines", "shields", "weapons",
	"sensors", "comms", "life_support", "navigation",
}

type Ship struct {
	mu sync.RWMutex

	ID         string
	ClassID    string
	Name       string
	IsPlayer   bool
	Faction    string
	AlertLevel string

	Position        Vector3
	Velocity        Vector3
	Rotation        Quaternion
	AngularVelocity Vector3

	// Flight control inputs (server authoritative).
	Throttle    float64 // -1 (astern) .. 1 (ahead)
	ThrustAxis  Vector3 // desired thrust direction in ship-local space
	TurnCommand Vector3 // commanded turn demand in pitch, yaw, roll

	Mass         float64
	MaxSpeed     float64
	Acceleration float64
	TurnRate     float64

	Engines    map[string]*Engine
	Weapons    map[string]*Weapon
	Shields    *ShieldSystem
	Hull       *HullSystem
	Subsystems map[string]*Subsystem
	LaunchBays map[string]*LaunchBay
	Power      *PowerSystem
	// InfinitePower is a development aid: the reactor covers every demand.
	InfinitePower bool
	LifeSupport   *LifeSupportSystem
	Stores        *Stores

	Crew map[string]*CrewMember

	TargetID      string
	Docked        bool
	DockingTarget string
}

type Vector3 struct {
	X, Y, Z float64
}

type Quaternion struct {
	W, X, Y, Z float64
}

type Engine struct {
	ID        string
	Type      string
	Thrust    float64
	MaxHealth float64
	Health    float64
	Enabled   bool
	PowerDraw float64
	OnFire    bool
}

type Weapon struct {
	ID           string
	Type         string
	Damage       float64
	Range        float64
	CooldownTime float64
	Cooldown     float64
	MaxHealth    float64
	Health       float64
	Enabled      bool
	PowerDraw    float64
	OnFire       bool
	Armed        bool
	Loaded       bool
	AmmoCapacity int
	AmmoCount    int
	Facing       Vector3
}

type ShieldSystem struct {
	Emitters     map[string]*ShieldEmitter
	RechargeRate float64
	PowerDraw    float64
	Enabled      bool
}

type ShieldEmitter struct {
	ID          string
	Facing      string
	MaxStrength float64
	Strength    float64
	MaxHealth   float64
	Health      float64
	OnFire      bool
}

type HullSystem struct {
	Sections map[string]*HullSection
}

type HullSection struct {
	ID        string
	MaxArmor  float64
	Armor     float64
	MaxHealth float64
	Health    float64
	Breached  bool
	OnFire    bool
}

type Subsystem struct {
	ID        string
	Type      string
	MaxHealth float64
	Health    float64
	Enabled   bool
	PowerDraw float64
	OnFire    bool
}

type LaunchBay struct {
	ID        string
	Capacity  int
	Current   int
	MaxHealth float64
	Health    float64
	OnFire    bool
}

type PowerSystem struct {
	MaxCapacity     float64
	CurrentCapacity float64
	Generation      float64
	Consumption     float64
	Breakers        map[string]*Breaker
	// Breaker cards and thermal loop.
	NominalOutput        float64
	OverclockCap         float64
	BatteryCapacity      float64
	BatteryCharge        float64
	Brownout             float64
	ReactorHealth        float64
	CoolantPumpCapacity  float64
	CoolingEffectiveness float64
	PassiveDissipation   float64
	Circuits             map[string]*Circuit
}

type Breaker struct {
	ID      string
	System  string
	Enabled bool
	Load    float64
}

type LifeSupportSystem struct {
	Compartments map[string]*Compartment
}

type Compartment struct {
	ID          string
	MaxPressure float64
	Pressure    float64
	MaxOxygen   float64
	Oxygen      float64
	Temperature float64
	OnFire      bool
	Breached    bool
}

type CrewMember struct {
	Role   string
	Health float64
	Status string
}

func NewShip(id, classID, name string, class *config.ShipClass, isPlayer bool) *Ship {
	faction := "hostile"
	if isPlayer {
		faction = "player"
	}
	sh := &Ship{
		ID:              id,
		ClassID:         classID,
		Name:            name,
		IsPlayer:        isPlayer,
		Faction:         faction,
		AlertLevel:      "normal",
		Position:        Vector3{X: 0, Y: 0, Z: 0},
		Velocity:        Vector3{X: 0, Y: 0, Z: 0},
		Rotation:        Quaternion{W: 1, X: 0, Y: 0, Z: 0},
		AngularVelocity: Vector3{X: 0, Y: 0, Z: 0},
		Throttle:        0,
		ThrustAxis:      Vector3{X: 0, Y: 0, Z: 1},
		TurnCommand:     Vector3{X: 0, Y: 0, Z: 0},
		Mass:            class.Mass,
		MaxSpeed:        class.MaxSpeed,
		Acceleration:    class.Acceleration,
		TurnRate:        class.TurnRate,
		Engines:         make(map[string]*Engine),
		Weapons:         make(map[string]*Weapon),
		Subsystems:      make(map[string]*Subsystem),
		LaunchBays:      make(map[string]*LaunchBay),
		Crew:            make(map[string]*CrewMember),
	}

	for _, engCfg := range class.Engines {
		sh.Engines[engCfg.ID] = &Engine{
			ID:        engCfg.ID,
			Type:      engCfg.Type,
			Thrust:    engCfg.Thrust,
			MaxHealth: engCfg.Health,
			Health:    engCfg.Health,
			Enabled:   true,
			PowerDraw: engCfg.PowerDraw,
		}
	}

	for _, wpnCfg := range class.Weapons {
		facing := Vector3{X: 0, Y: 0, Z: 1}
		loaded := wpnCfg.AmmoCapacity > 0 && wpnCfg.Type == "torpedo"
		sh.Weapons[wpnCfg.ID] = &Weapon{
			ID:           wpnCfg.ID,
			Type:         wpnCfg.Type,
			Damage:       wpnCfg.Damage,
			Range:        wpnCfg.Range,
			CooldownTime: wpnCfg.CooldownTime,
			Cooldown:     0,
			MaxHealth:    wpnCfg.Health,
			Health:       wpnCfg.Health,
			Enabled:      true,
			PowerDraw:    wpnCfg.PowerDraw,
			Armed:        false,
			Loaded:       loaded,
			AmmoCapacity: wpnCfg.AmmoCapacity,
			AmmoCount:    wpnCfg.AmmoCapacity,
			Facing:       facing,
		}
	}

	sh.Shields = &ShieldSystem{
		Emitters:     make(map[string]*ShieldEmitter),
		RechargeRate: class.Shields.RechargeRate,
		PowerDraw:    class.Shields.PowerDraw,
		Enabled:      true,
	}
	for _, emCfg := range class.Shields.Emitters {
		sh.Shields.Emitters[emCfg.ID] = &ShieldEmitter{
			ID:          emCfg.ID,
			Facing:      emCfg.Facing,
			MaxStrength: emCfg.Strength,
			Strength:    emCfg.Strength,
			MaxHealth:   emCfg.Health,
			Health:      emCfg.Health,
		}
	}

	sh.Hull = &HullSystem{Sections: make(map[string]*HullSection)}
	for _, secCfg := range class.Hull.Sections {
		sh.Hull.Sections[secCfg.ID] = &HullSection{
			ID:        secCfg.ID,
			MaxArmor:  secCfg.Armor,
			Armor:     secCfg.Armor,
			MaxHealth: secCfg.Health,
			Health:    secCfg.Health,
		}
	}

	for _, subCfg := range class.Subsystems {
		sh.Subsystems[subCfg.ID] = &Subsystem{
			ID:        subCfg.ID,
			Type:      subCfg.Type,
			MaxHealth: subCfg.Health,
			Health:    subCfg.Health,
			Enabled:   true,
			PowerDraw: subCfg.PowerDraw,
		}
	}

	for _, bayCfg := range class.LaunchBays {
		sh.LaunchBays[bayCfg.ID] = &LaunchBay{
			ID:        bayCfg.ID,
			Capacity:  bayCfg.Capacity,
			Current:   bayCfg.Capacity,
			MaxHealth: bayCfg.Health,
			Health:    bayCfg.Health,
		}
	}

	// Power: reactor generates; each canonical breaker starts closed (on),
	// plus per-device circuits.
	nominal := class.Reactor.NominalOutput
	if nominal <= 0 {
		nominal = 600
	}
	cap := class.Reactor.OverclockCap
	if cap < 1.0 {
		cap = OverclockCapDefault
	}
	batteryCap := class.Reactor.BatteryCapacity
	if batteryCap <= 0 {
		batteryCap = 200
	}
	pumpCap := class.Coolant.PumpCapacity
	if pumpCap <= 0 {
		pumpCap = 12.0
	}
	coolEff := class.Coolant.CoolingEffectiveness
	if coolEff <= 0 {
		coolEff = 6.0
	}
	passive := class.Coolant.PassiveDissipation
	if passive <= 0 {
		passive = 0.5
	}
	sh.Power = &PowerSystem{
		MaxCapacity:          10000,
		CurrentCapacity:      10000,
		Generation:           nominal,
		Consumption:          0,
		Breakers:             make(map[string]*Breaker),
		NominalOutput:        nominal,
		OverclockCap:         cap,
		BatteryCapacity:      batteryCap,
		BatteryCharge:        batteryCap,
		Brownout:             1.0,
		ReactorHealth:        100,
		CoolantPumpCapacity:  pumpCap,
		CoolingEffectiveness: coolEff,
		PassiveDissipation:   passive,
		Circuits:             make(map[string]*Circuit),
	}
	for _, b := range BreakerNames {
		sh.Power.Breakers[b] = &Breaker{ID: b, System: b, Enabled: true}
	}
	sh.addDeviceCircuits(class)

	storesCap := class.Cargo.Capacity
	if storesCap <= 0 {
		storesCap = 1000
	}
	coolant := class.Cargo.Coolant
	if coolant <= 0 {
		coolant = class.Coolant.Reserve
	}
	if coolant <= 0 {
		coolant = 600
	}
	sh.Stores = &Stores{
		Capacity:   storesCap,
		Coolant:    coolant,
		SpareParts: withDefault(class.Cargo.SpareParts, 100),
		Munitions:  withDefault(class.Cargo.Munitions, 100),
		Provisions: withDefault(class.Cargo.Provisions, 100),
	}

	sh.LifeSupport = &LifeSupportSystem{Compartments: make(map[string]*Compartment)}
	for _, name := range []string{"bridge", "engineering", "weapons_bay", "crew_quarters", "cargo_bay"} {
		sh.LifeSupport.Compartments[name] = &Compartment{
			ID:          name,
			MaxPressure: 101.3,
			Pressure:    101.3,
			MaxOxygen:   21.0,
			Oxygen:      21.0,
			Temperature: 20.0,
		}
	}

	if isPlayer {
		for _, role := range []string{"engineer", "flight", "weapons", "captain", "comms", "operations", "relay", "first_officer"} {
			sh.Crew[role] = &CrewMember{Role: role, Health: 100.0, Status: "healthy"}
		}
	}

	return sh
}

// Masters carry no draw; the per-device circuits do.
func (s *Ship) addDeviceCircuits(class *config.ShipClass) {
	add := func(id string, draw float64) {
		if _, ok := s.Power.Circuits[id]; ok {
			return
		}
		kind := CircuitCard
		if isRoomCircuitID(id) {
			kind = CircuitRocker
		}
		power := 1.0
		coolant := 0.5
		if kind == CircuitRocker {
			coolant = 0
		}
		s.Power.Circuits[id] = &Circuit{
			ID: id, Kind: kind, Tier: circuitTier(id),
			Enabled: true, Power: power, Coolant: coolant, Alloc: 1,
			BaseDraw: draw, BaseHeat: baseHeatFor(draw),
			IsRoom: isRoomCircuitID(id),
		}
		if br, ok := s.Power.Breakers[id]; ok {
			br.Enabled = true
		} else if isRoomCircuitID(id) || len(s.Power.Breakers) < 64 {
			s.Power.Breakers[id] = &Breaker{ID: id, System: id, Enabled: true}
		}
	}

	for _, engCfg := range class.Engines {
		add(engCfg.ID, engCfg.PowerDraw)
	}
	for _, wpnCfg := range class.Weapons {
		add(wpnCfg.ID, wpnCfg.PowerDraw)
	}
	emitterShare := 0.0
	if len(class.Shields.Emitters) > 0 {
		if class.Shields.PowerDraw > 0 {
			emitterShare = class.Shields.PowerDraw / float64(len(class.Shields.Emitters))
		}
	}
	for _, emCfg := range class.Shields.Emitters {
		draw := emCfg.PowerDraw
		if draw <= 0 {
			draw = emitterShare
		}
		add("shields_"+emCfg.ID, draw)
	}
	for _, subCfg := range class.Subsystems {
		add(subCfg.ID, subCfg.PowerDraw)
	}
	add("reactor", 0)
	add("power_auxiliary", 20)
	roomDefaults := map[string]float64{
		"bridge_lighting_main": 15, "bridge_lighting_task": 10,
		"viewscreen": 40, "rear_display": 30,
		"station_engineer": 12, "station_flight": 12,
		"station_weapons": 12, "station_captain": 12,
		"station_communications": 12, "station_operations": 12,
		"station_relay": 12, "station_first_officer": 12,
	}
	if len(class.RoomCircuits) == 0 {
		for id, draw := range roomDefaults {
			add(id, draw)
		}
	} else {
		for _, rc := range class.RoomCircuits {
			add(rc.ID, rc.PowerDraw)
		}
	}
	for _, m := range []string{"engines", "shields", "weapons"} {
		if c, ok := s.Power.Circuits[m]; ok {
			c.BaseDraw = 0
			c.BaseHeat = 0
		}
	}
}

// ---------------------------------------------------------------------------
// Frame update
// ---------------------------------------------------------------------------

func (s *Ship) Update(dt float64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.updatePhysics(dt)
	s.updatePower(dt)
	s.updateShields(dt)
	s.updateWeapons(dt)
	s.updateDamage(dt)
	s.updateLifeSupport(dt)
}

func (s *Ship) updatePhysics(dt float64) {
	// Docked ships hold position.
	if s.Docked {
		s.Velocity.X *= math.Exp(-2.0 * dt)
		s.Velocity.Y *= math.Exp(-2.0 * dt)
		s.Velocity.Z *= math.Exp(-2.0 * dt)
		s.Position.X += s.Velocity.X * dt
		s.Position.Y += s.Velocity.Y * dt
		s.Position.Z += s.Velocity.Z * dt
		return
	}
	mainThrust := 0.0
	enginesOnline := s.breakerOn("engines")
	if enginesOnline {
		for id, engine := range s.Engines {
			if engine.Type == "main" && engine.Enabled && engine.Health > 0 {
				if s.circuitLockedOut(id) || !s.breakerOn(id) {
					continue
				}
				derate := s.circuitDerateLocked(id)
				mainThrust += engine.Thrust * (engine.Health / engine.MaxHealth) * derate
			}
		}
	}

	fwd := s.forwardLocked()
	right := s.rightLocked()
	up := s.upLocked()

	axis := s.ThrustAxis
	// Blend the desired local thrust direction with forward for heading control.
	localX := clampf(axis.X, -1.0, 1.0)
	localY := clampf(axis.Y, -1.0, 1.0)
	localZ := clampf(axis.Z, -1.0, 1.0)
	localMag := math.Sqrt(localX*localX + localY*localY + localZ*localZ)
	if localMag < 0.0001 {
		localX, localY, localZ, localMag = 0, 0, 1, 1
	}
	localX /= localMag
	localY /= localMag
	localZ /= localMag

	dir := Vector3{
		X: right.X*localX + up.X*localY + fwd.X*localZ,
		Y: right.Y*localX + up.Y*localY + fwd.Y*localZ,
		Z: right.Z*localX + up.Z*localY + fwd.Z*localZ,
	}

	// Acceleration comes from ship config, scaled by how much main thrust is
	// actually available (damaged or offline engines accelerate less) and by the
	// throttle setting.
	maxThrust := 0.0
	for _, engine := range s.Engines {
		if engine.Type == "main" {
			maxThrust += engine.Thrust
		}
	}
	thrustFraction := 1.0
	if maxThrust > 0 {
		thrustFraction = mainThrust / maxThrust
		if thrustFraction < 0 {
			thrustFraction = 0
		}
		if thrustFraction > s.Power.OverclockCap {
			thrustFraction = s.Power.OverclockCap
		}
	}

	magnitude := s.Acceleration * thrustFraction * s.Throttle
	accel := Vector3{X: dir.X * magnitude, Y: dir.Y * magnitude, Z: dir.Z * magnitude}

	s.Velocity.X += accel.X * dt
	s.Velocity.Y += accel.Y * dt
	s.Velocity.Z += accel.Z * dt

	// Frame-rate independent drag: velocity *= exp(-k*dt). The rate follows
	// the throttle, so a ship under full thrust accelerates against almost no
	// damping and is limited by MaxSpeed, while releasing the throttle brings
	// damping up sharply and stops the ship in about a second.
	throttleMag := math.Abs(s.Throttle)
	dragRate := dragRateCoasting + (dragRateThrusting-dragRateCoasting)*throttleMag
	damp := math.Exp(-dragRate * dt)
	s.Velocity.X *= damp
	s.Velocity.Y *= damp
	s.Velocity.Z *= damp

	speed := math.Sqrt(s.Velocity.X*s.Velocity.X + s.Velocity.Y*s.Velocity.Y + s.Velocity.Z*s.Velocity.Z)
	if s.MaxSpeed > 0 && speed > s.MaxSpeed {
		scale := s.MaxSpeed / speed
		s.Velocity.X *= scale
		s.Velocity.Y *= scale
		s.Velocity.Z *= scale
	}

	s.Position.X += s.Velocity.X * dt
	s.Position.Y += s.Velocity.Y * dt
	s.Position.Z += s.Velocity.Z * dt

	// Chase the commanded turn rate at a bounded angular acceleration. The
	// ship keeps spinning a little after the stick centres and winds up
	// gradually when the stick deflects, which is what gives the hull its
	// rotational inertia. Spinning up and spinning down share a limit so the
	// helm feels symmetric. Maneuvering circuits scale the helm.
	cmd := s.commandedAngularVelocityLocked()
	cmd = s.scaleTurnLocked(cmd)
	deltaV := Vector3{
		X: cmd.X - s.AngularVelocity.X,
		Y: cmd.Y - s.AngularVelocity.Y,
		Z: cmd.Z - s.AngularVelocity.Z,
	}
	if mag := math.Sqrt(deltaV.X*deltaV.X + deltaV.Y*deltaV.Y + deltaV.Z*deltaV.Z); mag > 0 {
		// Scale the step by the whole gap so a diagonal demand does not
		// accelerate faster than a single axis.
		step := minf(1.0, turnAccel*dt/mag)
		s.AngularVelocity.X += deltaV.X * step
		s.AngularVelocity.Y += deltaV.Y * step
		s.AngularVelocity.Z += deltaV.Z * step
	}

	angSpeed := math.Sqrt(
		s.AngularVelocity.X*s.AngularVelocity.X +
			s.AngularVelocity.Y*s.AngularVelocity.Y +
			s.AngularVelocity.Z*s.AngularVelocity.Z)
	angle := angSpeed * dt
	if angle > 0.0001 {
		axisV := Vector3{
			X: s.AngularVelocity.X / angSpeed,
			Y: s.AngularVelocity.Y / angSpeed,
			Z: s.AngularVelocity.Z / angSpeed,
		}
		deltaQ := axisAngleToQuaternion(axisV, angle)
		s.Rotation = normalizeQuaternion(multiplyQuaternions(deltaQ, s.Rotation))
	}
}

func (s *Ship) updatePower(dt float64) {
	for _, br := range s.Power.Breakers {
		br.Load = 0
	}

	// Enemies have no power model: size the bus to the load.
	if !s.IsPlayer {
		s.updatePowerSimple(dt)
		return
	}
	reactorLevel := s.circuitLevelLocked("reactor")
	supply := s.Power.NominalOutput * reactorLevel * (s.Power.ReactorHealth / 100.0)
	if !s.breakerOn("reactor") || s.circuitLockedOut("reactor") {
		supply = 0
	}

	// Engine draw scales with throttle and turn demand.
	throttleMag := math.Abs(s.Throttle)
	turnMag := math.Sqrt(s.TurnCommand.X*s.TurnCommand.X + s.TurnCommand.Y*s.TurnCommand.Y + s.TurnCommand.Z*s.TurnCommand.Z)
	if turnMag > 1 {
		turnMag = 1
	}
	demands := make(map[string]float64, len(s.Power.Circuits))
	consumption := 0.0
	for id, c := range s.Power.Circuits {
		if !c.Enabled || c.LockedOut {
			continue
		}
		if c.BaseDraw <= 0 {
			continue
		}
		if !s.breakerOn(id) {
			continue
		}
		if !s.groupMastersOnLocked(id) {
			continue
		}
		level := c.Power
		draw := c.BaseDraw * level
		if isMainEngineLocked(s, id) {
			draw = c.BaseDraw * level * (0.25 + 0.75*throttleMag)
		} else if isManeuverEngineLocked(s, id) {
			draw = c.BaseDraw * level * (0.3 + 0.7*turnMag)
		}
		demands[id] = draw
		consumption += draw
		c.Load = draw
		if br, ok := s.Power.Breakers[id]; ok {
			br.Load = draw
		}
	}

	if s.InfinitePower {
		supply = consumption
	}

	// The battery covers transient deficits first.
	net := supply - consumption
	s.Power.BatteryCharge += net * dt
	if s.Power.BatteryCharge > s.Power.BatteryCapacity {
		s.Power.BatteryCharge = s.Power.BatteryCapacity
	}
	if s.Power.BatteryCharge < 0 {
		s.Power.BatteryCharge = 0
	}

	brownout := 1.0
	if consumption > 0 {
		if net >= 0 || s.Power.BatteryCharge > 0 {
			brownout = 1.0
		} else {
			brownout = clampf(supply/consumption, 0.0, 1.0)
		}
	}
	if supply <= 0 && s.Power.BatteryCharge <= 0 && consumption > 0 {
		brownout = 0
	}
	s.Power.Brownout = brownout
	if brownout >= 1.0 {
		for _, c := range s.Power.Circuits {
			c.Alloc = 1
		}
	} else {
		s.allocateBrownoutLocked(demands, supply)
	}

	s.Power.Consumption = consumption
	gen := supply
	if !s.breakerOn("reactor") {
		gen = 0
	}
	s.Power.Generation = gen
	s.Power.CurrentCapacity += (gen - consumption) * dt
	if s.Power.CurrentCapacity > s.Power.MaxCapacity {
		s.Power.CurrentCapacity = s.Power.MaxCapacity
	}
	if s.Power.CurrentCapacity < 0 {
		s.Power.CurrentCapacity = 0
	}

	s.updateThermalLocked(dt)

	// Sustained overload damages the reactor. It cools passively back
	// inside budget.
	if rc := s.Power.Circuits["reactor"]; rc != nil {
		if consumption > supply {
			overload := 2.0
			if supply > 0 {
				overload = consumption / supply
			}
			rc.Temp += (overload - 1.0) * 8.0 * dt
			if rc.Temp >= ThermalShutdownTemp {
				rc.Temp = ThermalShutdownTemp
				s.Power.ReactorHealth -= 5.0 * dt
				if s.Power.ReactorHealth < 20 {
					s.Power.ReactorHealth = 20
				}
			}
		} else if rc.Temp > 0 {
			rc.Temp -= s.Power.PassiveDissipation * 4.0 * dt
			if rc.Temp < 0 {
				rc.Temp = 0
			}
		}
	}

	// Per-breaker load readout for panels.
	if br, ok := s.Power.Breakers["reactor"]; ok {
		if s.breakerOn("reactor") {
			br.Load = gen
		} else {
			br.Load = 0
		}
	}
	engineLoad, weaponLoad, shieldLoad := 0.0, 0.0, 0.0
	for id, load := range demands {
		switch {
		case isMainEngineLocked(s, id) || isManeuverEngineLocked(s, id):
			engineLoad += load
		case isWeaponCircuitLocked(s, id):
			weaponLoad += load
		case isShieldCircuitLocked(id):
			shieldLoad += load
		}
	}
	if br, ok := s.Power.Breakers["engines"]; ok {
		br.Load = engineLoad
	}
	if br, ok := s.Power.Breakers["weapons"]; ok {
		br.Load = weaponLoad
	}
	if br, ok := s.Power.Breakers["shields"]; ok {
		br.Load = shieldLoad
	}
	for _, subsystem := range s.Subsystems {
		if load, ok := demands[subsystem.ID]; ok {
			if br, ok := s.Power.Breakers[subsystem.ID]; ok {
				br.Load = load
			}
		}
	}
}

func (s *Ship) updateShields(dt float64) {
	if !s.Shields.Enabled || !s.breakerOn("shields") {
		return
	}
	for id, emitter := range s.Shields.Emitters {
		circuit := "shields_" + id
		if s.circuitLockedOut(circuit) || !s.breakerOn(circuit) {
			continue
		}
		if emitter.Health > 0 && emitter.Strength < emitter.MaxStrength {
			emitter.Strength += s.Shields.RechargeRate * s.circuitDerateLocked(circuit) * dt
			if emitter.Strength > emitter.MaxStrength {
				emitter.Strength = emitter.MaxStrength
			}
		}
	}
}

func (s *Ship) updateWeapons(dt float64) {
	for _, weapon := range s.Weapons {
		if weapon.Cooldown > 0 {
			weapon.Cooldown -= dt
			if weapon.Cooldown < 0 {
				weapon.Cooldown = 0
			}
		}
	}
}

func (s *Ship) updateDamage(dt float64) {
	for _, engine := range s.Engines {
		if engine.OnFire {
			engine.Health -= 5.0 * dt
			if engine.Health < 0 {
				engine.Health = 0
			}
		}
	}
	for _, weapon := range s.Weapons {
		if weapon.OnFire {
			weapon.Health -= 5.0 * dt
			if weapon.Health < 0 {
				weapon.Health = 0
			}
		}
	}
	for _, emitter := range s.Shields.Emitters {
		if emitter.OnFire {
			emitter.Health -= 5.0 * dt
			if emitter.Health < 0 {
				emitter.Health = 0
			}
		}
	}
	for _, section := range s.Hull.Sections {
		if section.OnFire {
			section.Health -= 5.0 * dt
			if section.Health <= 0 {
				section.Health = 0
				section.Breached = true
				s.markCompartmentBreached(section.ID)
			}
		}
	}
	for _, subsystem := range s.Subsystems {
		if subsystem.OnFire {
			subsystem.Health -= 5.0 * dt
			if subsystem.Health <= 0 {
				subsystem.Health = 0
				subsystem.Enabled = false
			}
		}
	}
}

func (s *Ship) updateLifeSupport(dt float64) {
	if !s.breakerOn("life_support") || s.circuitLockedOut("life_support") {
		return
	}
	recovery := s.circuitDerateLocked("life_support")
	for _, comp := range s.LifeSupport.Compartments {
		if comp.Breached {
			comp.Pressure -= 10.0 * dt
			comp.Oxygen -= 2.0 * dt
			if comp.Pressure < 0 {
				comp.Pressure = 0
			}
			if comp.Oxygen < 0 {
				comp.Oxygen = 0
			}
		} else {
			comp.Pressure += (101.3 - comp.Pressure) * 0.05 * recovery * dt
			comp.Oxygen += (21.0 - comp.Oxygen) * 0.05 * recovery * dt
		}
		if comp.OnFire {
			comp.Oxygen -= 0.5 * dt
			comp.Temperature += 10.0 * dt
		} else if comp.Temperature > 20.0 {
			comp.Temperature -= (comp.Temperature - 20.0) * 0.05 * recovery * dt
		}
	}
	if s.Stores != nil && s.Stores.Provisions > 0 {
		s.Stores.Provisions -= 0.02 * dt
		if s.Stores.Provisions < 0 {
			s.Stores.Provisions = 0
		}
	}
}

// ---------------------------------------------------------------------------
// Orientation helpers
// ---------------------------------------------------------------------------

func (s *Ship) forwardLocked() Vector3 {
	// Forward is local -Z mapped into world space.
	return rotateVectorByQuaternion(Vector3{X: 0, Y: 0, Z: -1}, s.Rotation)
}

func (s *Ship) rightLocked() Vector3 {
	return rotateVectorByQuaternion(Vector3{X: 1, Y: 0, Z: 0}, s.Rotation)
}

func (s *Ship) upLocked() Vector3 {
	return rotateVectorByQuaternion(Vector3{X: 0, Y: 1, Z: 0}, s.Rotation)
}

func (s *Ship) Forward() Vector3 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.forwardLocked()
}

func (s *Ship) GetPosition() Vector3 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Position
}

func (s *Ship) GetVelocity() Vector3 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Velocity
}

// Copies of weapon state for safe external reads.
func (s *Ship) WeaponsSnapshot() map[string]Weapon {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]Weapon, len(s.Weapons))
	for k, v := range s.Weapons {
		out[k] = *v
	}
	return out
}

// Copies of hull section state for safe external reads.
func (s *Ship) HullSnapshot() map[string]HullSection {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]HullSection, len(s.Hull.Sections))
	for k, v := range s.Hull.Sections {
		out[k] = *v
	}
	return out
}

// Copies of shield emitter state for safe external reads.
func (s *Ship) ShieldsSnapshot() map[string]ShieldEmitter {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]ShieldEmitter, len(s.Shields.Emitters))
	for k, v := range s.Shields.Emitters {
		out[k] = *v
	}
	return out
}

func (s *Ship) Right() Vector3 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rightLocked()
}

// Returns the ship's world-space up vector.
func (s *Ship) Up() Vector3 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.upLocked()
}

// Returns which damage section a world-space point falls into relative
// to the ship's orientation: forward, aft, port, starboard, dorsal, or ventral.
func (s *Ship) FacingFor(point Vector3) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.facingForLocked(point)
}

func (s *Ship) facingForLocked(point Vector3) string {
	rel := Vector3{X: point.X - s.Position.X, Y: point.Y - s.Position.Y, Z: point.Z - s.Position.Z}
	fwd := s.forwardLocked()
	right := s.rightLocked()
	up := s.upLocked()
	// Choose the axis the point is most aligned with.
	fDot := rel.X*fwd.X + rel.Y*fwd.Y + rel.Z*fwd.Z
	rDot := rel.X*right.X + rel.Y*right.Y + rel.Z*right.Z
	uDot := rel.X*up.X + rel.Y*up.Y + rel.Z*up.Z
	af, ar, au := math.Abs(fDot), math.Abs(rDot), math.Abs(uDot)
	if au >= af && au >= ar {
		if uDot >= 0 {
			return SectionDorsal
		}
		return SectionVentral
	}
	if af >= ar {
		if fDot >= 0 {
			return SectionForward
		}
		return SectionAft
	}
	if rDot >= 0 {
		return SectionStarboard
	}
	return SectionPort
}

func rotateVectorByQuaternion(v Vector3, q Quaternion) Vector3 {
	// Standard v' = v + 2*w*(q_vec x v) + 2*(q_vec x (q_vec x v))
	qx, qy, qz := q.X, q.Y, q.Z

	c1 := Vector3{
		X: 2.0 * (qy*v.Z - qz*v.Y),
		Y: 2.0 * (qz*v.X - qx*v.Z),
		Z: 2.0 * (qx*v.Y - qy*v.X),
	}
	// c1 is already twice q x v, so the second cross product is q x c1,
	// not twice it: v' = v + w*c1 + q x c1.
	c2 := Vector3{
		X: qy*c1.Z - qz*c1.Y,
		Y: qz*c1.X - qx*c1.Z,
		Z: qx*c1.Y - qy*c1.X,
	}
	return Vector3{
		X: v.X + q.W*c1.X + c2.X,
		Y: v.Y + q.W*c1.Y + c2.Y,
		Z: v.Z + q.W*c1.Z + c2.Z,
	}
}

// ---------------------------------------------------------------------------
// Input (server authoritative flight control)
// ---------------------------------------------------------------------------

func (s *Ship) ApplyThrust(x, y, z float64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.Throttle = clampf(z, -1.0, 1.0)
	s.ThrustAxis = Vector3{X: x, Y: y, Z: z}
}

func (s *Ship) SetThrottle(t float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Throttle = clampf(t, -1.0, 1.0)
}

// SetInfinitePower is a development aid: the reactor covers every demand
// while it is on.
func (s *Ship) SetInfinitePower(enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.InfinitePower = enabled
}

func (s *Ship) InfinitePowerEnabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.InfinitePower
}

// HaltControls drops every commanded motion and rotation at once, for when a
// mission ends and the crew must not keep flying on stale stick input.
func (s *Ship) HaltControls() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Throttle = 0
	s.ThrustAxis = Vector3{}
	s.TurnCommand = Vector3{}
	s.AngularVelocity = Vector3{}
}

// Commands a turn rate about the ship's own pitch, yaw
// and roll axes. Each argument is a demand in the range
// -maxTurnDemand..maxTurnDemand, scaled by the class TurnRate, and the call
// overwrites the previous command rather than adding to it, so the turn rate
// depends on the stick position and not on how often commands arrive. The
// ship accelerates toward the commanded rate over time rather than snapping
// to it, so it still carries rotational inertia when the stick centres.
func (s *Ship) SetLocalRotationRate(pitch, yaw, roll float64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.TurnCommand = Vector3{
		X: clampf(pitch, -maxTurnDemand, maxTurnDemand),
		Y: clampf(yaw, -maxTurnDemand, maxTurnDemand),
		Z: clampf(roll, -maxTurnDemand, maxTurnDemand),
	}
}

// Resolves TurnCommand into a world space
// angular velocity from the ship's current basis.
func (s *Ship) commandedAngularVelocityLocked() Vector3 {
	p := s.TurnCommand.X * s.TurnRate
	y := s.TurnCommand.Y * s.TurnRate
	r := s.TurnCommand.Z * s.TurnRate
	if p == 0 && y == 0 && r == 0 {
		return Vector3{}
	}

	right := s.rightLocked()
	up := s.upLocked()
	forward := s.forwardLocked()
	return Vector3{
		X: right.X*p + up.X*y + forward.X*r,
		Y: right.Y*p + up.Y*y + forward.Y*r,
		Z: right.Z*p + up.Z*y + forward.Z*r,
	}
}

// ---------------------------------------------------------------------------
// Power breakers
// ---------------------------------------------------------------------------

func (s *Ship) SetBreaker(name string, enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if br, ok := s.Power.Breakers[name]; ok {
		br.Enabled = enabled
	} else {
		s.Power.Breakers[name] = &Breaker{ID: name, System: name, Enabled: enabled}
	}
	if c, ok := s.Power.Circuits[name]; ok {
		c.Enabled = enabled
	}
}

// Must be called with s.mu held (read or write). Unknown breakers
// read closed so legacy ships without room circuits keep working.
func (s *Ship) breakerOn(name string) bool {
	br, ok := s.Power.Breakers[name]
	if !ok {
		return true
	}
	return br.Enabled
}

// Reports whether a named breaker is closed (supplying power).
func (s *Ship) BreakerOn(name string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.breakerOn(name)
}

// Percent 0..100, past 100 needs OVR on. Rockers reject levels.
func (s *Ship) SetPowerLevel(name string, percent float64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.Power.Circuits[name]
	if !ok {
		return fmt.Errorf("unknown circuit: %s", name)
	}
	if c.Kind != CircuitCard {
		return fmt.Errorf("%s is a rocker, not a card", name)
	}
	limit := 1.0
	if c.Overclock {
		limit = s.Power.OverclockCap
	}
	level := percent / 100.0
	if percent > 100 && !c.Overclock {
		return fmt.Errorf("overclock requires the OVR switch on %s", name)
	}
	if level < 0 {
		level = 0
	}
	if level > limit {
		level = limit
	}
	c.Power = level
	return nil
}

// Off clamps PWR back to 100%.
func (s *Ship) SetOverclock(name string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.Power.Circuits[name]
	if !ok {
		return fmt.Errorf("unknown circuit: %s", name)
	}
	if c.Kind != CircuitCard {
		return fmt.Errorf("%s is a rocker, not a card", name)
	}
	c.Overclock = enabled
	if !enabled && c.Power > 1.0 {
		c.Power = 1.0
	}
	return nil
}

// Total flow across all cards cannot exceed one shared pump capacity.
func (s *Ship) SetCoolantFlow(name string, percent float64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.Power.Circuits[name]
	if !ok {
		return fmt.Errorf("unknown circuit: %s", name)
	}
	if c.Kind != CircuitCard {
		return fmt.Errorf("%s is a rocker, not a card", name)
	}
	flow := percent / 100.0
	if flow < 0 {
		flow = 0
	}
	if flow > 1 {
		flow = 1
	}
	total := flow
	for id, other := range s.Power.Circuits {
		if id == name || other.Kind != CircuitCard {
			continue
		}
		total += other.Coolant
	}
	if total > s.Power.CoolantPumpCapacity {
		return fmt.Errorf("coolant pump at capacity (%.1f)", s.Power.CoolantPumpCapacity)
	}
	c.Coolant = flow
	return nil
}

// Rejected while still above the restart threshold.
func (s *Ship) RestartCircuit(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.Power.Circuits[name]
	if !ok {
		return fmt.Errorf("unknown circuit: %s", name)
	}
	if !c.LockedOut {
		return fmt.Errorf("%s is not locked out", name)
	}
	if c.Temp > ThermalRestartTemp {
		return fmt.Errorf("%s still hot (%.0f), cool below %.0f to restart", name, c.Temp, ThermalRestartTemp)
	}
	c.LockedOut = false
	return nil
}

func (s *Ship) CircuitSnapshot(name string) (PowerSnapshot, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.Power.Circuits[name]
	if !ok {
		return PowerSnapshot{}, false
	}
	return c.Snapshot(), true
}

func (s *Ship) PowerCircuits() map[string]PowerSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]PowerSnapshot, len(s.Power.Circuits))
	for id, c := range s.Power.Circuits {
		out[id] = c.Snapshot()
	}
	return out
}

func (s *Ship) Brownout() float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Power.Brownout
}

func (s *Ship) SensorEffectiveness() float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return clampf(s.circuitDerateLocked("sensors"), 0.0, s.Power.OverclockCap)
}

func (s *Ship) StationOnline(role string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.stationOnlineLocked(role)
}

// Reports whether a subsystem is powered and undamaged.
func (s *Ship) SubsystemOnline(name string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.subsystemOnlineLocked(name)
}

func (s *Ship) subsystemOnlineLocked(name string) bool {
	if !s.breakerOn(name) {
		return false
	}
	if s.circuitLockedOut(name) {
		return false
	}
	if c, ok := s.Power.Circuits[name]; ok {
		if !c.Enabled {
			return false
		}
	}
	if sub, ok := s.Subsystems[name]; ok {
		return sub.Enabled && sub.Health > 0
	}
	return true
}

func (s *Ship) SetShieldsEnabled(enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Shields.Enabled = enabled
}

func (s *Ship) SetPosition(p Vector3) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Position = p
	s.Velocity = Vector3{}
}

func (s *Ship) RestoreShields() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Shields == nil {
		return
	}
	for _, e := range s.Shields.Emitters {
		e.Strength = e.MaxStrength
	}
	s.Shields.Enabled = true
}

func (s *Ship) DamageShields(amount float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Shields == nil {
		return
	}
	for _, e := range s.Shields.Emitters {
		e.Strength = math.Max(0, e.Strength-amount)
	}
}

func (s *Ship) RestoreHull() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Hull == nil {
		return
	}
	for _, sec := range s.Hull.Sections {
		sec.Health = sec.MaxHealth
		sec.Breached = false
		sec.OnFire = false
	}
}

func (s *Ship) SetName(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Name = name
}

func (s *Ship) SetFaction(faction string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Faction = faction
}

func (s *Ship) GetFaction() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Faction
}

// Applies fn to a weapon under the ship lock.
func (s *Ship) MutateWeapon(weaponID string, fn func(*Weapon) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.Weapons[weaponID]
	if !ok {
		return fmt.Errorf("weapon not found: %s", weaponID)
	}
	return fn(w)
}

// ---------------------------------------------------------------------------
// Weapons
// ---------------------------------------------------------------------------

// Attempts to fire. Checks range, cooldown, power, and (for
// torpedoes) armed/loaded/locked/ammo gating. Returns success.
func (s *Ship) FireWeapon(weaponID string, targetID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fireWeaponLocked(weaponID, targetID)
}

func (s *Ship) fireWeaponLocked(weaponID string, targetID string) bool {
	weapon, ok := s.Weapons[weaponID]
	if !ok || weapon.Health <= 0 || weapon.Cooldown > 0 {
		return false
	}
	if s.Docked {
		return false
	}
	if !weapon.Enabled || !s.breakerOn("weapons") {
		return false
	}
	if !s.breakerOn(weaponID) || s.circuitLockedOut(weaponID) {
		return false
	}

	if weapon.Type == "torpedo" {
		if !weapon.Armed || !weapon.Loaded {
			return false
		}
		if weapon.AmmoCount <= 0 {
			return false
		}
		weapon.AmmoCount--
		// A real magazine feeds the next round while the tube cycles, so a
		// single LOAD keeps the tube firing instead of requiring one LOAD
		// press per torpedo.
		weapon.Loaded = weapon.AmmoCount > 0
	}

	derate := s.circuitDerateLocked(weaponID)
	if derate <= 0 {
		return false
	}
	cooldown := weapon.CooldownTime
	if weapon.Type != "torpedo" {
		cooldown = weapon.CooldownTime / clampf(derate, 0.2, s.Power.OverclockCap)
	}
	weapon.Cooldown = cooldown
	s.TargetID = targetID
	return true
}

func (s *Ship) EffectivePhaserDamage(weaponID string, base float64) float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return base * clampf(s.circuitDerateLocked(weaponID), 0.0, s.Power.OverclockCap)
}

// Reports whether target is within the weapon's configured range.
func (s *Ship) InWeaponRange(weaponID string, targetPos Vector3) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	w, ok := s.Weapons[weaponID]
	if !ok {
		return false
	}
	if w.Range <= 0 {
		return true
	}
	d := Vector3{X: targetPos.X - s.Position.X, Y: targetPos.Y - s.Position.Y, Z: targetPos.Z - s.Position.Z}
	return math.Sqrt(d.X*d.X+d.Y*d.Y+d.Z*d.Z) <= w.Range
}

// ---------------------------------------------------------------------------
// Damage
// ---------------------------------------------------------------------------

// Applies damage at a damage-section location. Shields absorb first;
// overflow goes to hull, possibly starting fires / causing breaches.
func (s *Ship) TakeDamage(amount float64, location string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.takeDamageLocked(amount, location, "kinetic")
}

// Applies damage of a given type, which affects fire/overload
// chances for energy and explosive ordnance.
func (s *Ship) ApplyTypedDamage(amount float64, location, damageType string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	switch damageType {
	case "energy":
		s.takeDamageLocked(amount*1.5, location, damageType)
		s.causeSystemOverloadLocked()
	case "explosive":
		s.takeDamageLocked(amount, location, damageType)
		for _, loc := range adjacentLocations(location) {
			s.takeDamageLocked(amount*0.5, loc, damageType)
		}
		if math_rand() < 0.5 {
			s.startFireLocked(location)
		}
	default:
		s.takeDamageLocked(amount, location, damageType)
	}
	s.checkCascadingFailuresLocked(location)
}

func (s *Ship) takeDamageLocked(amount float64, location string, damageType string) {
	if location == "" {
		location = SectionForward
	}

	if s.Shields.Enabled && s.breakerOn("shields") {
		if emitter, has := s.Shields.Emitters[location]; has && emitter.Strength > 0 {
			circuit := "shields_" + location
			if !s.circuitLockedOut(circuit) && s.breakerOn(circuit) {
				emitter.Strength -= amount
				if emitter.Strength < 0 {
					amount = -emitter.Strength
					emitter.Strength = 0
				} else {
					return
				}
			}
		}
	}

	section, hasSection := s.Hull.Sections[location]
	if hasSection {
		if section.Armor > 0 {
			section.Armor -= amount * 0.5
			if section.Armor < 0 {
				section.Armor = 0
			}
		}
		section.Health -= amount
		if damageType == "kinetic" && math_rand() < 0.3 {
			s.startFireLocked(location)
		}
		if section.Health <= 0 {
			section.Health = 0
			section.Breached = true
			s.markCompartmentBreached(location)
		}
	}
}

func (s *Ship) checkCascadingFailuresLocked(location string) {
	section, ok := s.Hull.Sections[location]
	if !ok {
		return
	}
	if section.Health <= 0 && !section.Breached {
		section.Breached = true
		s.markCompartmentBreached(location)
	}
	if section.OnFire {
		for _, adj := range adjacentLocations(location) {
			if math_rand() < 0.1 {
				s.startFireLocked(adj)
			}
		}
	}
}

func (s *Ship) startFireLocked(location string) {
	if sec, ok := s.Hull.Sections[location]; ok {
		sec.OnFire = true
	}
	// Fire in a hull section burns in the compartment behind it.
	if comp, ok := s.LifeSupport.Compartments[sectionCompartment(location)]; ok {
		comp.OnFire = true
	}
}

func (s *Ship) causeSystemOverloadLocked() {
	for _, subsystem := range s.Subsystems {
		if math_rand() < 0.1 {
			subsystem.Health -= 20
			if subsystem.Health <= 0 {
				subsystem.Health = 0
				subsystem.Enabled = false
			}
		}
	}
}

func (s *Ship) markCompartmentBreached(sectionID string) {
	compartment := sectionCompartment(sectionID)
	if comp, ok := s.LifeSupport.Compartments[compartment]; ok {
		comp.Breached = true
	}
}

func sectionCompartment(sectionID string) string {
	switch sectionID {
	case SectionForward, SectionDorsal:
		return "bridge"
	case SectionAft, SectionVentral:
		return "engineering"
	case SectionPort, SectionStarboard:
		return "crew_quarters"
	default:
		return sectionID
	}
}

// Every section cascades to the four that are neither itself nor its
// opposite, so a fire can spread around the hull from any hit.
func adjacentLocations(location string) []string {
	switch location {
	case SectionForward:
		return []string{SectionPort, SectionStarboard, SectionDorsal, SectionVentral}
	case SectionAft:
		return []string{SectionPort, SectionStarboard, SectionDorsal, SectionVentral}
	case SectionPort:
		return []string{SectionForward, SectionAft, SectionDorsal, SectionVentral}
	case SectionStarboard:
		return []string{SectionForward, SectionAft, SectionDorsal, SectionVentral}
	case SectionDorsal:
		return []string{SectionForward, SectionAft, SectionPort, SectionStarboard}
	case SectionVentral:
		return []string{SectionForward, SectionAft, SectionPort, SectionStarboard}
	default:
		return nil
	}
}

func math_rand() float64 {
	return rand.Float64()
}

// Public mutation helpers for the action catalog (all lock-protected).

func (s *Ship) StartFire(section string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.startFireLocked(section)
}

func (s *Ship) ExtinguishFire(section string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sec, ok := s.Hull.Sections[section]; ok {
		sec.OnFire = false
	}
	// The fire burns in the compartment behind the section, not in a
	// compartment named after the section.
	if comp, ok := s.LifeSupport.Compartments[sectionCompartment(section)]; ok {
		comp.OnFire = false
	}
}

func (s *Ship) SealBreach(section string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sec, ok := s.Hull.Sections[section]; ok {
		sec.Breached = false
		if sec.Health > 0 {
			sec.Armor = math.Min(sec.Armor, sec.MaxArmor)
		}
	}
	if comp, ok := s.LifeSupport.Compartments[sectionCompartment(section)]; ok {
		comp.Breached = false
		comp.Pressure = comp.MaxPressure
		comp.Oxygen = comp.MaxOxygen
	}
}

// Restores hull health and clears damage state. A negative amount
// removes health instead, which is how tests and GM tooling tear a section down.
func (s *Ship) RepairSection(section string, amount float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sec, ok := s.Hull.Sections[section]; ok {
		sec.Health = math.Max(0, math.Min(sec.Health+amount, sec.MaxHealth))
		if sec.Health <= 0 {
			sec.Breached = true
			s.markCompartmentBreached(section)
			return
		}
		sec.Breached = false
		sec.OnFire = false
	}
}

// HealMostHurtCrew treats the crew member with the lowest health. It returns
// the role treated and the health restored (0 when nobody needed aid).
func (s *Ship) HealMostHurtCrew(amount float64) (string, float64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	role := ""
	worst := math.Inf(1)
	for r, c := range s.Crew {
		if c == nil || c.Health >= 100 {
			continue
		}
		if c.Health < worst {
			worst = c.Health
			role = r
		}
	}
	if role == "" || amount <= 0 {
		return "", 0
	}

	member := s.Crew[role]
	before := member.Health
	member.Health = math.Min(100, member.Health+amount)
	if member.Health > 0 {
		member.Status = "healthy"
	}
	return role, member.Health - before
}

func (s *Ship) SetTarget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.TargetID = id
}

func (s *Ship) SetAlertLevel(level string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.AlertLevel = level
}

func (s *Ship) GetAlertLevel() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.AlertLevel
}

func (s *Ship) SetDocked(docked bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Docked = docked
	if !docked {
		s.DockingTarget = ""
	}
}

// DockTo clamps the ship to a target and records what it is clamped to.
func (s *Ship) DockTo(targetID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Docked = true
	s.DockingTarget = targetID
}

func (s *Ship) GetDocked() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Docked
}

func (s *Ship) GetDockingTarget() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.DockingTarget
}

func (s *Ship) GetTargetID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.TargetID
}

// ---------------------------------------------------------------------------
// Deep copy for snapshots
// ---------------------------------------------------------------------------

func (s *Ship) Clone() *Ship {
	s.mu.RLock()
	defer s.mu.RUnlock()

	cp := &Ship{
		ID:              s.ID,
		ClassID:         s.ClassID,
		Name:            s.Name,
		IsPlayer:        s.IsPlayer,
		Faction:         s.Faction,
		AlertLevel:      s.AlertLevel,
		Position:        s.Position,
		Velocity:        s.Velocity,
		Rotation:        s.Rotation,
		AngularVelocity: s.AngularVelocity,
		Throttle:        s.Throttle,
		ThrustAxis:      s.ThrustAxis,
		TurnCommand:     s.TurnCommand,
		InfinitePower:   s.InfinitePower,
		Mass:            s.Mass,
		MaxSpeed:        s.MaxSpeed,
		Acceleration:    s.Acceleration,
		TurnRate:        s.TurnRate,
		TargetID:        s.TargetID,
		Docked:          s.Docked,
		DockingTarget:   s.DockingTarget,
	}

	cp.Engines = make(map[string]*Engine, len(s.Engines))
	for k, v := range s.Engines {
		e := *v
		cp.Engines[k] = &e
	}
	cp.Weapons = make(map[string]*Weapon, len(s.Weapons))
	for k, v := range s.Weapons {
		w := *v
		cp.Weapons[k] = &w
	}

	cp.Shields = &ShieldSystem{
		Emitters:     make(map[string]*ShieldEmitter, len(s.Shields.Emitters)),
		RechargeRate: s.Shields.RechargeRate,
		PowerDraw:    s.Shields.PowerDraw,
		Enabled:      s.Shields.Enabled,
	}
	for k, v := range s.Shields.Emitters {
		e := *v
		cp.Shields.Emitters[k] = &e
	}

	cp.Hull = &HullSystem{Sections: make(map[string]*HullSection, len(s.Hull.Sections))}
	for k, v := range s.Hull.Sections {
		sec := *v
		cp.Hull.Sections[k] = &sec
	}

	cp.Subsystems = make(map[string]*Subsystem, len(s.Subsystems))
	for k, v := range s.Subsystems {
		sub := *v
		cp.Subsystems[k] = &sub
	}

	cp.LaunchBays = make(map[string]*LaunchBay, len(s.LaunchBays))
	for k, v := range s.LaunchBays {
		b := *v
		cp.LaunchBays[k] = &b
	}

	cp.Power = &PowerSystem{
		MaxCapacity:          s.Power.MaxCapacity,
		CurrentCapacity:      s.Power.CurrentCapacity,
		Generation:           s.Power.Generation,
		Consumption:          s.Power.Consumption,
		Breakers:             make(map[string]*Breaker, len(s.Power.Breakers)),
		NominalOutput:        s.Power.NominalOutput,
		OverclockCap:         s.Power.OverclockCap,
		BatteryCapacity:      s.Power.BatteryCapacity,
		BatteryCharge:        s.Power.BatteryCharge,
		Brownout:             s.Power.Brownout,
		ReactorHealth:        s.Power.ReactorHealth,
		CoolantPumpCapacity:  s.Power.CoolantPumpCapacity,
		CoolingEffectiveness: s.Power.CoolingEffectiveness,
		PassiveDissipation:   s.Power.PassiveDissipation,
		Circuits:             make(map[string]*Circuit, len(s.Power.Circuits)),
	}
	for k, v := range s.Power.Breakers {
		b := *v
		cp.Power.Breakers[k] = &b
	}
	for k, v := range s.Power.Circuits {
		c := *v
		cp.Power.Circuits[k] = &c
	}
	if s.Stores != nil {
		st := *s.Stores
		cp.Stores = &st
	}

	cp.LifeSupport = &LifeSupportSystem{Compartments: make(map[string]*Compartment, len(s.LifeSupport.Compartments))}
	for k, v := range s.LifeSupport.Compartments {
		c := *v
		cp.LifeSupport.Compartments[k] = &c
	}

	cp.Crew = make(map[string]*CrewMember, len(s.Crew))
	for k, v := range s.Crew {
		c := *v
		cp.Crew[k] = &c
	}

	return cp
}

// ---------------------------------------------------------------------------
// Quaternion math
// ---------------------------------------------------------------------------

func axisAngleToQuaternion(axis Vector3, angle float64) Quaternion {
	half := angle * 0.5
	s := math.Sin(half)
	return Quaternion{W: math.Cos(half), X: axis.X * s, Y: axis.Y * s, Z: axis.Z * s}
}

func multiplyQuaternions(q1, q2 Quaternion) Quaternion {
	return Quaternion{
		W: q1.W*q2.W - q1.X*q2.X - q1.Y*q2.Y - q1.Z*q2.Z,
		X: q1.W*q2.X + q1.X*q2.W + q1.Y*q2.Z - q1.Z*q2.Y,
		Y: q1.W*q2.Y - q1.X*q2.Z + q1.Y*q2.W + q1.Z*q2.X,
		Z: q1.W*q2.Z + q1.X*q2.Y - q1.Y*q2.X + q1.Z*q2.W,
	}
}

func normalizeQuaternion(q Quaternion) Quaternion {
	mag := math.Sqrt(q.W*q.W + q.X*q.X + q.Y*q.Y + q.Z*q.Z)
	if mag < 0.0001 {
		return Quaternion{W: 1, X: 0, Y: 0, Z: 0}
	}
	return Quaternion{W: q.W / mag, X: q.X / mag, Y: q.Y / mag, Z: q.Z / mag}
}

func clampf(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func minf(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
