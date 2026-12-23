package ship

import (
	"fmt"
	"sort"
)

// One breaker per device: full cards where overclock or heat matters,
// plain rockers everywhere else. Breakers never trip.
const (
	OverclockCapDefault = 1.5
	// Shutdown/restart thresholds: the gap between them is hysteresis.
	ThermalShutdownTemp = 100.0
	ThermalRestartTemp  = 60.0
)

// Reserve tiers only order brownout degradation. They never open a breaker.
const (
	TierCritical   = "critical"
	TierEssential  = "essential"
	TierMajor      = "major"
	TierMinor      = "minor"
	TierIncidental = "incidental"
)

// Circuit kinds: card or rocker.
const (
	CircuitCard   = "card"
	CircuitRocker = "rocker"
)

// One breaker. PWR and CLNT read 0..100 on the wire and store
// 0..1, with PWR reaching past 1.0 only while OVR is on.
type Circuit struct {
	ID        string
	Kind      string
	Tier      string
	Enabled   bool
	Power     float64
	Overclock bool
	Coolant   float64
	Temp      float64
	LockedOut bool
	Load      float64
	// Alloc is the brownout share: 1 supplied, 0 shed.
	Alloc    float64
	BaseDraw float64
	BaseHeat float64
	IsRoom   bool
}

type Stores struct {
	Capacity   float64
	Coolant    float64
	SpareParts float64
	Munitions  float64
	Provisions float64
}

type PowerSnapshot struct {
	Enabled   bool
	Kind      string
	Tier      string
	Power     float64
	Overclock bool
	Coolant   float64
	Temp      float64
	LockedOut bool
	Load      float64
	Alloc     float64
	BaseDraw  float64
	IsRoom    bool
}

func (c *Circuit) Snapshot() PowerSnapshot {
	return PowerSnapshot{
		Enabled: c.Enabled, Kind: c.Kind, Tier: c.Tier,
		Power: c.Power, Overclock: c.Overclock, Coolant: c.Coolant,
		Temp: c.Temp, LockedOut: c.LockedOut, Load: c.Load,
		Alloc: c.Alloc, BaseDraw: c.BaseDraw, IsRoom: c.IsRoom,
	}
}

// circuitTier assigns the reserve tier for brownout order.
func circuitTier(id string) string {
	switch id {
	case "life_support", "navigation", "reactor":
		return TierCritical
	case "comms", "sensors":
		return TierEssential
	// Helm authority is not a luxury: a brownout may make the ship answer
	// the stick sluggishly, but it must never leave it unable to turn.
	case "maneuvering_thrust_port", "maneuvering_thrust_starboard",
		"maneuvering_port", "maneuvering_starboard":
		return TierEssential
	case "shields", "shields_forward", "shields_aft", "shields_port", "shields_starboard",
		"shields_dorsal", "shields_ventral":
		return TierEssential
	case "main_engine_1", "main_engine_2", "main_1", "main_2", "main_engine",
		"phaser_array_1", "phaser_array_2", "phaser_1", "phaser_2",
		"heavy_phaser_1", "heavy_phaser_2", "heavy_phaser_3",
		"engines", "weapons":
		return TierMajor
	case "torpedo_bay_1", "torpedo_bay_2", "torpedo_bay_3", "torpedo_bay_4":
		return TierMinor
	default:
		return TierIncidental
	}
}

// Lower rank keeps power first.
func tierRank(tier string) int {
	switch tier {
	case TierCritical:
		return 0
	case TierEssential:
		return 1
	case TierMajor:
		return 2
	case TierMinor:
		return 3
	default:
		return 4
	}
}

func isRoomCircuitID(id string) bool {
	switch id {
	case "bridge_lighting_main", "bridge_lighting_task", "viewscreen", "rear_display",
		"station_engineer", "station_flight", "station_weapons", "station_captain",
		"station_communications", "station_operations", "station_relay", "station_first_officer",
		"power_auxiliary":
		return true
	default:
		return false
	}
}

// Heat rate at 100% PWR; overclock squares it. Pacing wants a playtest.
func baseHeatFor(draw float64) float64 {
	return 1.2 + draw*0.013
}

// A de-powered display shows NO POWER, never black.
func ResolveDisplay(circuitPowered bool, simOnline, simDamaged, simDestroyed bool) string {
	if !circuitPowered {
		return "NO POWER"
	}
	if simDestroyed {
		return "fault: dead"
	}
	if simDamaged {
		return "running with fault"
	}
	if !simOnline {
		return "NO POWER"
	}
	return "normal"
}

func withDefault(v, def float64) float64 {
	if v <= 0 {
		return def
	}
	return v
}

// All helpers below must be called with s.mu held.

func (s *Ship) circuitLevelLocked(id string) float64 {
	c, ok := s.Power.Circuits[id]
	if !ok {
		if s.breakerOn(id) {
			return 1.0
		}
		return 0
	}
	if !c.Enabled || c.LockedOut || !s.breakerOn(id) {
		return 0
	}
	return c.Power
}

func (s *Ship) circuitLockedOut(id string) bool {
	if c, ok := s.Power.Circuits[id]; ok {
		return c.LockedOut
	}
	return false
}

// A device circuit only delivers when its group master is also closed.
func (s *Ship) groupMastersOnLocked(id string) bool {
	if isMainEngineLocked(s, id) || isManeuverEngineLocked(s, id) {
		return s.breakerOn("engines")
	}
	if isWeaponCircuitLocked(s, id) {
		return s.breakerOn("weapons")
	}
	if isShieldCircuitLocked(id) {
		return s.breakerOn("shields")
	}
	return true
}

func isMainEngineLocked(s *Ship, id string) bool {
	if e, ok := s.Engines[id]; ok {
		return e.Type == "main"
	}
	return false
}

func isManeuverEngineLocked(s *Ship, id string) bool {
	if e, ok := s.Engines[id]; ok {
		return e.Type != "main"
	}
	return false
}

func isWeaponCircuitLocked(s *Ship, id string) bool {
	_, ok := s.Weapons[id]
	return ok
}

func isShieldCircuitLocked(id string) bool {
	return len(id) > 8 && id[:8] == "shields_"
}

// Critical keeps power first, incidental degrades first, alphabetical
// within a tier. The cutoff circuit runs partial; breakers never move.
func (s *Ship) allocateBrownoutLocked(demands map[string]float64, supply float64) {
	items := make([]circuitDemand, 0, len(demands))
	for id, want := range demands {
		tier := TierIncidental
		if c, ok := s.Power.Circuits[id]; ok {
			tier = c.Tier
		}
		items = append(items, circuitDemand{id: id, tier: tierRank(tier), want: want})
	}
	sortCircuits(items)
	remaining := supply
	for _, it := range items {
		c := s.Power.Circuits[it.id]
		if c == nil {
			continue
		}
		if it.want <= 0 {
			c.Alloc = 1
			continue
		}
		if remaining >= it.want {
			c.Alloc = 1
			remaining -= it.want
			continue
		}
		if remaining > 0 {
			c.Alloc = remaining / it.want
			remaining = 0
			continue
		}
		c.Alloc = 0
	}
}

// The breaker stays where the Engineer left it; only LockedOut changes.
func (s *Ship) updateThermalLocked(dt float64) {
	totalFlow := 0.0
	for _, c := range s.Power.Circuits {
		if c.Kind != CircuitCard || !c.Enabled || c.LockedOut {
			continue
		}
		totalFlow += c.Coolant
	}
	scale := 1.0
	if totalFlow > s.Power.CoolantPumpCapacity && totalFlow > 0 {
		scale = s.Power.CoolantPumpCapacity / totalFlow
	}
	for _, c := range s.Power.Circuits {
		if c.Kind != CircuitCard {
			continue
		}
		if !c.Enabled || c.BaseHeat <= 0 {
			continue
		}
		heatIn := c.BaseHeat * c.Power * c.Power
		flow := c.Coolant * scale
		// An empty reserve means no active cooling: flow buys nothing and
		// heat climbs on passive dissipation alone.
		if s.Stores == nil || s.Stores.Coolant <= 0 {
			flow = 0
		}
		coolRate := flow*s.Power.CoolingEffectiveness + s.Power.PassiveDissipation
		if c.LockedOut {
			coolRate = flow*s.Power.CoolingEffectiveness + s.Power.PassiveDissipation*2
			heatIn = 0
		}
		c.Temp += (heatIn - coolRate) * dt
		if c.Temp < 0 {
			c.Temp = 0
		}
		used := flow * c.Power * c.Power * 0.05 * dt
		if used > 0 {
			if s.Stores != nil {
				s.Stores.Coolant -= used
				if s.Stores.Coolant < 0 {
					s.Stores.Coolant = 0
				}
			}
		}
		if !c.LockedOut && c.Temp >= ThermalShutdownTemp {
			c.LockedOut = true
		}
	}
}

func (s *Ship) circuitDerateLocked(id string) float64 {
	c, ok := s.Power.Circuits[id]
	if !ok {
		return s.Power.Brownout
	}
	if !c.Enabled || c.LockedOut {
		return 0
	}
	return c.Power * c.Alloc
}

func stationCircuitFor(role string) string {
	switch role {
	case "engineer":
		return "station_engineer"
	case "flight":
		return "station_flight"
	case "weapons":
		return "station_weapons"
	case "captain":
		return "station_captain"
	case "communications":
		return "station_communications"
	case "operations":
		return "station_operations"
	case "relay":
		return "station_relay"
	case "first_officer":
		return "station_first_officer"
	default:
		return ""
	}
}

// Absent circuits default to online.
func (s *Ship) stationOnlineLocked(role string) bool {
	id := stationCircuitFor(role)
	if id == "" {
		return true
	}
	c, ok := s.Power.Circuits[id]
	if !ok {
		return true
	}
	if !s.breakerOn(id) {
		return false
	}
	return c.Enabled
}

func sortCircuits(items []circuitDemand) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].tier != items[j].tier {
			return items[i].tier < items[j].tier
		}
		return items[i].id < items[j].id
	})
}

type circuitDemand struct {
	id   string
	tier int
	want float64
}

type StoresSnapshot struct {
	Capacity   float64
	Coolant    float64
	SpareParts float64
	Munitions  float64
	Provisions float64
}

func (s *Ship) StoresSnapshot() StoresSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.Stores == nil {
		return StoresSnapshot{}
	}
	return StoresSnapshot{
		Capacity: s.Stores.Capacity, Coolant: s.Stores.Coolant,
		SpareParts: s.Stores.SpareParts, Munitions: s.Stores.Munitions,
		Provisions: s.Stores.Provisions,
	}
}

// Loading needs the ship docked.
func (s *Ship) LoadStores(resource string, amount float64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.Docked {
		return fmt.Errorf("must be docked to load stores")
	}
	if amount <= 0 {
		return fmt.Errorf("load amount must be positive")
	}
	if s.Stores == nil {
		return fmt.Errorf("no cargo pool")
	}
	used := s.Stores.Coolant + s.Stores.SpareParts + s.Stores.Munitions + s.Stores.Provisions
	free := s.Stores.Capacity - used
	if free <= 0 {
		return fmt.Errorf("cargo hold is full")
	}
	if amount > free {
		amount = free
	}
	switch resource {
	case "coolant":
		s.Stores.Coolant += amount
	case "spare_parts", "spares":
		s.Stores.SpareParts += amount
	case "munitions", "torpedoes":
		s.Stores.Munitions += amount
	case "provisions", "food":
		s.Stores.Provisions += amount
	default:
		return fmt.Errorf("unknown store: %s", resource)
	}
	return nil
}

func (s *Ship) scaleTurnLocked(cmd Vector3) Vector3 {
	sum, n := 0.0, 0
	for id, e := range s.Engines {
		if e.Type == "main" {
			continue
		}
		n++
		if !e.Enabled || e.Health <= 0 || s.circuitLockedOut(id) || !s.breakerOn(id) {
			continue
		}
		sum += s.circuitDerateLocked(id)
	}
	if n == 0 {
		return cmd
	}
	factor := sum / float64(n)
	if factor < 0 {
		factor = 0
	}
	if factor > s.Power.OverclockCap {
		factor = s.Power.OverclockCap
	}
	return Vector3{X: cmd.X * factor, Y: cmd.Y * factor, Z: cmd.Z * factor}
}

// updatePowerSimple is the NPC bus: sizes supply to demand so enemies never
// brown out or overheat. Must be called with s.mu held.
func (s *Ship) updatePowerSimple(dt float64) {
	consumption := 0.0
	for id, c := range s.Power.Circuits {
		if !c.Enabled || c.BaseDraw <= 0 || !s.breakerOn(id) || !s.groupMastersOnLocked(id) {
			continue
		}
		draw := c.BaseDraw * c.Power
		consumption += draw
		c.Load = draw
		c.Alloc = 1
		if br, ok := s.Power.Breakers[id]; ok {
			br.Load = draw
		}
	}
	supply := s.Power.NominalOutput
	if supply < consumption {
		supply = consumption
	}
	if !s.breakerOn("reactor") {
		supply = 0
	}
	s.Power.Brownout = 1.0
	s.Power.Consumption = consumption
	s.Power.Generation = supply
	s.Power.CurrentCapacity += (supply - consumption) * dt
	if s.Power.CurrentCapacity > s.Power.MaxCapacity {
		s.Power.CurrentCapacity = s.Power.MaxCapacity
	}
	if s.Power.CurrentCapacity < 0 {
		s.Power.CurrentCapacity = 0
	}
	if br, ok := s.Power.Breakers["reactor"]; ok {
		br.Load = supply
	}
}

func (s *Ship) ConsumeSpareParts(n float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Stores == nil {
		return
	}
	s.Stores.SpareParts -= n
	if s.Stores.SpareParts < 0 {
		s.Stores.SpareParts = 0
	}
}

func (s *Ship) ConsumeProvisions(n float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Stores == nil {
		return
	}
	s.Stores.Provisions -= n
	if s.Stores.Provisions < 0 {
		s.Stores.Provisions = 0
	}
}

func (s *Ship) ConsumeMunitions(n float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Stores == nil {
		return
	}
	s.Stores.Munitions -= n
	if s.Stores.Munitions < 0 {
		s.Stores.Munitions = 0
	}
}

// Reports whether the shared pool has no munitions left.
func (s *Ship) MunitionsEmpty() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Stores != nil && s.Stores.Munitions <= 0
}
