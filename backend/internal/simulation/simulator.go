package simulation

import (
	"celestial/internal/ai"
	"celestial/internal/config"
	"celestial/internal/ship"
	"celestial/internal/universe"
	"fmt"
	"log"
	"math"
	"sort"
	"sync"
	"time"
)

const projectileHitRadius = 50.0

const (
	// JumpGateRange is how close the player ship must be to the origin gate.
	JumpGateRange = 1500.0
	// jumpArrivalClearance keeps the ship outside the arrival gate's radius.
	jumpArrivalClearance = 800.0
)

type Simulator struct {
	mu sync.RWMutex

	tickRate int
	dt       float64
	running  bool
	paused   bool
	stopChan chan struct{}

	Ships       map[string]*ship.Ship
	Projectiles map[string]*Projectile
	Objects     map[string]*Object

	ShipClasses   map[string]*config.ShipClass
	ObjectClasses map[string]*config.ObjectClass
	Factions      map[string]*config.Faction

	Universe *universe.Universe
	SystemID string

	AIControllers map[string]*ai.Controller

	CurrentTime   float64
	Snapshots     []*Snapshot
	SnapshotIndex int

	AlertLevel string

	// infinitePower is a development aid applied to current and future ships.
	infinitePower bool

	// Event bookkeeping so notifications fire once per occurrence.
	criticalReported map[string]bool
	waypointHits     map[string]bool

	// OnTick runs after each tick with the sim lock released, so subscribers can
	// read simulator state without deadlocking.
	OnTick func(dt float64)

	// OnEvent emits simulation events (ship_destroyed, waypoint_reached, ...)
	// to subscribers such as the mission engine. It is always called with the
	// sim lock released so handlers can freely use the simulator.
	OnEvent func(event string, data map[string]interface{})

	pendingEvents []pendingEvent
}

type pendingEvent struct {
	name string
	data map[string]interface{}
}

type Projectile struct {
	ID          string
	Type        string
	Position    ship.Vector3
	Velocity    ship.Vector3
	Damage      float64
	SourceID    string
	TargetID    string
	Lifetime    float64
	MaxLifetime float64
}

type Object struct {
	ID       string
	Type     string
	Name     string
	Category string
	Visual   string
	SystemID string
	Color    string
	Position ship.Vector3
	Velocity ship.Vector3
	Rotation ship.Quaternion
	Radius   float64
	Solid    bool
	Data     map[string]interface{}
}

type Snapshot struct {
	Time          float64
	SystemID      string
	Ships         map[string]*ship.Ship
	Projectiles   map[string]*Projectile
	Objects       map[string]*Object
	AIControllers map[string]*ai.Controller
}

func NewSimulator(tickRate int, shipClasses map[string]*config.ShipClass, objectClasses map[string]*config.ObjectClass, factions map[string]*config.Faction) *Simulator {
	return &Simulator{
		tickRate:         tickRate,
		dt:               1.0 / float64(tickRate),
		Ships:            make(map[string]*ship.Ship),
		Projectiles:      make(map[string]*Projectile),
		Objects:          make(map[string]*Object),
		ShipClasses:      shipClasses,
		ObjectClasses:    objectClasses,
		Factions:         factions,
		AIControllers:    make(map[string]*ai.Controller),
		stopChan:         make(chan struct{}),
		Snapshots:        make([]*Snapshot, 0),
		AlertLevel:       "normal",
		criticalReported: make(map[string]bool),
		waypointHits:     make(map[string]bool),
	}
}

// SetUniverse installs the galaxy graph and enters its active system.
func (s *Simulator) SetUniverse(u *universe.Universe) error {
	if u == nil {
		return fmt.Errorf("universe is nil")
	}
	s.mu.Lock()
	previous := s.Universe
	s.Universe = u
	s.mu.Unlock()

	if err := s.EnterSystem(u.Active); err != nil {
		s.mu.Lock()
		s.Universe = previous
		s.mu.Unlock()
		return err
	}
	return nil
}

// EnterSystem swaps the active system's authored objects out and spawns the
// new system's star and bodies. Mission and GM objects are left alone.
func (s *Simulator) EnterSystem(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enterSystemLocked(id)
}

func (s *Simulator) enterSystemLocked(id string) error {
	if s.Universe == nil {
		return fmt.Errorf("no universe loaded")
	}
	system, ok := s.Universe.Systems[id]
	if !ok {
		return fmt.Errorf("unknown system: %s", id)
	}
	if !s.Universe.IsAvailable(id) {
		return fmt.Errorf("system %s is not available", id)
	}
	if s.SystemID == id {
		return nil
	}
	if err := s.validateSystemLocked(system); err != nil {
		return err
	}

	for objID, obj := range s.Objects {
		if obj.SystemID != "" {
			s.removeObjectLocked(objID)
		}
	}

	s.SystemID = id
	if err := s.spawnObjectLocked(system.Star.ID, system.Star.Class, system.Star.Name, toShipVector(system.Star.Position), id, nil); err != nil {
		return err
	}
	for _, spec := range system.Objects {
		if err := s.spawnObjectLocked(spec.ID, spec.Class, spec.Name, toShipVector(spec.Position), id, spec.Data); err != nil {
			return err
		}
	}

	log.Printf("Entered system: %s (%d objects)", system.Name, len(system.Objects)+1)
	return nil
}

func (s *Simulator) validateSystemLocked(system *universe.System) error {
	if s.ObjectClasses == nil {
		return fmt.Errorf("no object classes loaded")
	}
	if _, ok := s.ObjectClasses[system.Star.Class]; !ok {
		return fmt.Errorf("system %s star uses unknown object class %q", system.ID, system.Star.Class)
	}
	for _, spec := range system.Objects {
		if _, ok := s.ObjectClasses[spec.Class]; !ok {
			return fmt.Errorf("system %s object %s uses unknown object class %q", system.ID, spec.ID, spec.Class)
		}
	}
	return nil
}

// Reports whether every class in a system is loaded, without entering it.
func (s *Simulator) ValidateSystem(id string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.Universe == nil {
		return fmt.Errorf("no universe loaded")
	}
	system, ok := s.Universe.Systems[id]
	if !ok {
		return fmt.Errorf("unknown system: %s", id)
	}
	return s.validateSystemLocked(system)
}

// Enters the destination system and places the player ship just off its
// arrival gate in one locked step.
func (s *Simulator) JumpToSystem(id, arrivalGate string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enterSystemLocked(id); err != nil {
		return err
	}
	gate, ok := s.Objects[arrivalGate]
	if !ok || gate.SystemID != id {
		return fmt.Errorf("arrival gate %s not found in %s", arrivalGate, id)
	}
	offset := gate.Radius + jumpArrivalClearance
	for _, sh := range s.Ships {
		if !sh.IsPlayer {
			continue
		}
		sh.SetPosition(ship.Vector3{
			X: gate.Position.X,
			Y: gate.Position.Y,
			Z: gate.Position.Z + offset,
		})
		sh.SetThrottle(0)
		break
	}
	return nil
}

// Returns the active system id.
func (s *Simulator) CurrentSystem() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.SystemID
}

// Returns the first authored link between two available systems.
func (s *Simulator) LinkBetween(from, to string) (universe.Link, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.Universe == nil || !s.Universe.IsAvailable(from) || !s.Universe.IsAvailable(to) {
		return universe.Link{}, false
	}
	for _, link := range s.Universe.Links {
		if link.From == from && link.To == to {
			return link, true
		}
	}
	return universe.Link{}, false
}

// ResetAvailableSystems exposes the whole authored galaxy again. Called when
// a mission starts so each mission selects from a clean slate.
func (s *Simulator) ResetAvailableSystems() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Universe != nil {
		s.Universe.ResetAvailable()
	}
}

// SetAvailableSystems narrows the galaxy to the given systems. The active
// system must stay available, since the crew is physically there.
func (s *Simulator) SetAvailableSystems(ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Universe == nil {
		return fmt.Errorf("no universe loaded")
	}
	if len(ids) == 0 {
		return fmt.Errorf("at least one system must be available")
	}
	available := make(map[string]bool, len(ids))
	for _, id := range ids {
		if _, ok := s.Universe.Systems[id]; !ok {
			return fmt.Errorf("unknown system: %s", id)
		}
		available[id] = true
	}
	if s.SystemID != "" && !available[s.SystemID] {
		return fmt.Errorf("cannot remove the active system %s", s.SystemID)
	}
	s.Universe.Available = available
	return nil
}

func (s *Simulator) AddAvailableSystem(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Universe == nil {
		return fmt.Errorf("no universe loaded")
	}
	if _, ok := s.Universe.Systems[id]; !ok {
		return fmt.Errorf("unknown system: %s", id)
	}
	if len(s.Universe.Available) == 0 {
		s.Universe.ResetAvailable()
	}
	s.Universe.Available[id] = true
	return nil
}

func (s *Simulator) RemoveAvailableSystem(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Universe == nil {
		return fmt.Errorf("no universe loaded")
	}
	if _, ok := s.Universe.Systems[id]; !ok {
		return fmt.Errorf("unknown system: %s", id)
	}
	if s.SystemID == id {
		return fmt.Errorf("cannot remove the active system %s", id)
	}
	if len(s.Universe.Available) == 0 {
		s.Universe.ResetAvailable()
	}
	delete(s.Universe.Available, id)
	return nil
}

// AvailableSystems lists the systems currently exposed, in sorted order.
func (s *Simulator) AvailableSystems() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.Universe == nil {
		return []string{}
	}
	ids := make([]string, 0, len(s.Universe.Systems))
	for _, id := range s.Universe.SystemIDs() {
		if s.Universe.IsAvailable(id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// Returns an authored object in a system when its class is loaded.
func (s *Simulator) SystemObject(systemID, objectID string) (universe.ObjectSpec, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.Universe == nil || s.ObjectClasses == nil {
		return universe.ObjectSpec{}, false
	}
	system, ok := s.Universe.Systems[systemID]
	if !ok {
		return universe.ObjectSpec{}, false
	}
	if system.Star.ID == objectID {
		if _, ok := s.ObjectClasses[system.Star.Class]; !ok {
			return universe.ObjectSpec{}, false
		}
		return universe.ObjectSpec{
			ID: system.Star.ID, Class: system.Star.Class,
			Name: system.Star.Name, Position: system.Star.Position,
		}, true
	}
	for _, spec := range system.Objects {
		if spec.ID != objectID {
			continue
		}
		if _, ok := s.ObjectClasses[spec.Class]; !ok {
			return universe.ObjectSpec{}, false
		}
		return spec, true
	}
	return universe.ObjectSpec{}, false
}

// UniverseSnapshot returns the static galaxy graph.
func (s *Simulator) UniverseSnapshot() map[string]interface{} {
	s.mu.RLock()
	defer s.mu.RUnlock()

	active := s.SystemID
	if active == "" && s.Universe != nil {
		active = s.Universe.Active
	}
	out := map[string]interface{}{
		"active_system": active,
		"systems":       []interface{}{},
		"links":         []interface{}{},
	}
	if s.Universe == nil {
		return out
	}

	systems := make([]interface{}, 0, len(s.Universe.Systems))
	for _, id := range s.Universe.SystemIDs() {
		if !s.Universe.IsAvailable(id) {
			continue
		}
		system := s.Universe.Systems[id]
		objects := make([]interface{}, 0, len(system.Objects))
		for _, spec := range system.Objects {
			objects = append(objects, s.authoredBodyLocked(spec.ID, spec.Name, spec.Class, spec.Position, spec.Parent, spec.Orbit, spec.Data))
		}
		systems = append(systems, map[string]interface{}{
			"id":          system.ID,
			"name":        system.Name,
			"description": system.Description,
			"position":    vec3Map(system.Position),
			"star":        s.authoredBodyLocked(system.Star.ID, system.Star.Name, system.Star.Class, system.Star.Position, "", nil, nil),
			"objects":     objects,
		})
	}
	links := make([]interface{}, 0, len(s.Universe.Links))
	for _, link := range s.Universe.Links {
		if !s.Universe.IsAvailable(link.From) || !s.Universe.IsAvailable(link.To) {
			continue
		}
		links = append(links, map[string]interface{}{
			"from":           link.From,
			"to":             link.To,
			"type":           link.Type,
			"travel_seconds": link.TravelSeconds,
			"gate":           link.Gate,
			"arrival_gate":   link.ArrivalGate,
		})
	}
	out["systems"] = systems
	out["links"] = links
	return out
}

// authoredBodyLocked shapes one star or object for the galaxy map, adding the
// object class details the client needs to draw it.
func (s *Simulator) authoredBodyLocked(id, name, classID string, pos universe.Vec3, parent string, orbit *universe.Orbit, data map[string]interface{}) map[string]interface{} {
	body := map[string]interface{}{
		"id":       id,
		"name":     name,
		"class":    classID,
		"position": vec3Map(pos),
	}
	if parent != "" {
		body["parent"] = parent
	}
	if orbit != nil {
		body["orbit"] = map[string]interface{}{
			"radius":      orbit.Radius,
			"angle":       orbit.Angle,
			"inclination": orbit.Inclination,
		}
	}
	if data != nil {
		body["data"] = data
	}
	if class, ok := s.ObjectClasses[classID]; ok && class != nil {
		body["category"] = class.Category
		body["visual"] = class.Visual
		body["radius"] = class.Radius
		body["color"] = class.Color
	}
	return body
}

// SystemSnapshot returns the active system's metadata and primary star.
func (s *Simulator) SystemSnapshot() map[string]interface{} {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.Universe == nil || s.SystemID == "" {
		return nil
	}
	system, ok := s.Universe.Systems[s.SystemID]
	if !ok {
		return nil
	}

	star := map[string]interface{}{
		"id":           system.Star.ID,
		"name":         system.Star.Name,
		"class":        system.Star.Class,
		"position":     vec3Map(system.Star.Position),
		"light_energy": system.Star.LightEnergy,
	}
	if class, ok := s.ObjectClasses[system.Star.Class]; ok && class != nil {
		star["visual"] = class.Visual
		star["color"] = class.Color
		star["radius"] = class.Radius
	}
	return map[string]interface{}{
		"id":          system.ID,
		"name":        system.Name,
		"description": system.Description,
		"star":        star,
	}
}

func toShipVector(v universe.Vec3) ship.Vector3 {
	return ship.Vector3{X: v.X, Y: v.Y, Z: v.Z}
}

func vec3Map(v universe.Vec3) map[string]float64 {
	return map[string]float64{"x": v.X, "y": v.Y, "z": v.Z}
}

func (s *Simulator) Start() {
	s.mu.Lock()
	s.running = true
	s.mu.Unlock()

	ticker := time.NewTicker(time.Duration(1000/s.tickRate) * time.Millisecond)
	defer ticker.Stop()

	log.Println("Simulator started")

	for {
		select {
		case <-s.stopChan:
			log.Println("Simulator stopped")
			return
		case <-ticker.C:
			if s.IsPaused() {
				continue
			}
			s.Tick()
		}
	}
}

func (s *Simulator) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.running {
		close(s.stopChan)
		s.running = false
	}
}

// Pause stops the sim without blocking, so GM commands never stall.
func (s *Simulator) Pause() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.paused {
		s.paused = true
		log.Println("Simulator paused")
	}
}

// Resume restarts the sim.
func (s *Simulator) Resume() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.paused {
		s.paused = false
		log.Println("Simulator resumed")
	}
}

func (s *Simulator) Tick() {
	s.mu.Lock()
	s.tickLocked()
	events := s.pendingEvents
	s.pendingEvents = nil
	s.mu.Unlock()

	// Hooks and events run without the sim lock so they may use the simulator.
	if s.OnTick != nil {
		s.OnTick(s.dt)
	}
	for _, ev := range events {
		if s.OnEvent != nil {
			s.OnEvent(ev.name, ev.data)
		}
	}
}

func (s *Simulator) tickLocked() {
	s.CurrentTime += s.dt

	for id, sh := range s.Ships {
		sh.Update(s.dt)
		s.checkShipEvents(id, sh)
	}

	s.updateProjectiles()
	s.updateAI()
	s.checkCollisions()
	s.checkWaypoints()
}

// Hull fraction below which a ship is reported as critically damaged.
const criticalHullFraction = 0.25

func (s *Simulator) checkShipEvents(id string, sh *ship.Ship) {
	total, max := shipTotals(sh)
	if max <= 0 {
		return
	}
	health := total / max
	if health <= 0 {
		delete(s.Ships, id)
		delete(s.AIControllers, id)
		s.emitEvent("ship_destroyed", map[string]interface{}{"ship_id": id})
		return
	}
	if health <= criticalHullFraction && !s.criticalReported[id] {
		s.criticalReported[id] = true
		s.emitEvent("damage_critical", map[string]interface{}{
			"ship_id": id, "health": health,
		})
	}
}

func shipTotals(sh *ship.Ship) (total float64, max float64) {
	for _, section := range sh.HullSnapshot() {
		total += section.Health
		max += section.MaxHealth
	}
	return total, max
}

// Fallback arrival radius when an object class does not define one.
const waypointArrivalDistance = 400.0

func (s *Simulator) isWaypoint(obj *Object) bool {
	if obj == nil {
		return false
	}
	if s.ObjectClasses != nil {
		if class, ok := s.ObjectClasses[obj.Type]; ok {
			return class.Category == "waypoint"
		}
	}
	return obj.Type == "waypoint" || obj.Category == "waypoint"
}

func (s *Simulator) arrivalRadius(obj *Object) float64 {
	if s.ObjectClasses != nil {
		if class, ok := s.ObjectClasses[obj.Type]; ok && class.ArrivalRadius > 0 {
			return class.ArrivalRadius
		}
	}
	return waypointArrivalDistance
}

func (s *Simulator) checkWaypoints() {
	if len(s.Objects) == 0 {
		return
	}
	for id, obj := range s.Objects {
		if !s.isWaypoint(obj) {
			continue
		}
		arrival := s.arrivalRadius(obj)
		for shipID, sh := range s.Ships {
			if distance(sh.Position, obj.Position) > arrival {
				continue
			}
			key := id + ":" + shipID
			if s.waypointHits[key] {
				continue
			}
			s.waypointHits[key] = true
			s.emitEvent("waypoint_reached", map[string]interface{}{
				"waypoint": id, "ship_id": shipID,
			})
		}
	}
}

// emitEvent queues an event; it is dispatched with the lock released.
func (s *Simulator) emitEvent(event string, data map[string]interface{}) {
	s.pendingEvents = append(s.pendingEvents, pendingEvent{name: event, data: data})
}

func (s *Simulator) updateProjectiles() {
	toDelete := make([]string, 0)

	for id, proj := range s.Projectiles {
		proj.Position.X += proj.Velocity.X * s.dt
		proj.Position.Y += proj.Velocity.Y * s.dt
		proj.Position.Z += proj.Velocity.Z * s.dt

		proj.Lifetime += s.dt
		if proj.Lifetime > proj.MaxLifetime {
			toDelete = append(toDelete, id)
			continue
		}

		if proj.TargetID != "" {
			target, ok := s.Ships[proj.TargetID]
			if ok {
				dist := distance(proj.Position, target.Position)
				if dist < projectileHitRadius {
					// Phaser beams are visuals only; their damage was
					// resolved instantly at fire time.
					if proj.Type != "phaser" {
						facing := target.FacingFor(proj.Position)
						target.ApplyTypedDamage(proj.Damage, facing, "explosive")
					}
					toDelete = append(toDelete, id)
				}
			}
		}
	}

	for _, id := range toDelete {
		delete(s.Projectiles, id)
	}
}

func (s *Simulator) updateAI() {
	for shipID, controller := range s.AIControllers {
		sh, ok := s.Ships[shipID]
		if !ok {
			continue
		}
		controller.Update(s.dt, sh, s.Ships)
	}
}

const collisionRadius = 60.0

// checkCollisions applies a single separation impulse and one-time damage when
// two ships overlap.
func (s *Simulator) checkCollisions() {
	ships := make([]*ship.Ship, 0, len(s.Ships))
	for _, sh := range s.Ships {
		ships = append(ships, sh)
	}

	for i := 0; i < len(ships); i++ {
		for j := i + 1; j < len(ships); j++ {
			a, b := ships[i], ships[j]
			dist := distance(a.Position, b.Position)
			if dist >= collisionRadius || dist < 0.0001 {
				continue
			}

			// Push apart along the contact normal.
			nx := (b.Position.X - a.Position.X) / dist
			ny := (b.Position.Y - a.Position.Y) / dist
			nz := (b.Position.Z - a.Position.Z) / dist
			overlap := (collisionRadius - dist) * 0.5

			a.Position.X -= nx * overlap
			a.Position.Y -= ny * overlap
			a.Position.Z -= nz * overlap
			b.Position.X += nx * overlap
			b.Position.Y += ny * overlap
			b.Position.Z += nz * overlap

			a.ApplyTypedDamage(10.0, b.FacingFor(a.Position), "kinetic")
			b.ApplyTypedDamage(10.0, a.FacingFor(b.Position), "kinetic")
		}
	}
}

func (s *Simulator) SpawnShip(id, classID, name string, isPlayer bool, position ship.Vector3) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	class, ok := s.ShipClasses[classID]
	if !ok {
		return fmt.Errorf("unknown ship class: %s", classID)
	}

	sh := ship.NewShip(id, classID, name, class, isPlayer)
	sh.Position = position
	sh.SetInfinitePower(s.infinitePower)
	s.Ships[id] = sh

	if !isPlayer {
		controller := ai.NewController()
		// AI runs inside the tick, so its spawner must not re-take the sim lock.
		controller.SetSpawner(tickSpawner{s})
		// Stances come from the faction yaml; the map is fixed at
		// startup so the hook takes no lock.
		controller.Hostile = s.IsHostileTo
		s.AIControllers[id] = controller
	}

	log.Printf("Spawned ship: %s (%s) at position (%.1f, %.1f, %.1f)", name, classID, position.X, position.Y, position.Z)
	return nil
}

// SetInfinitePower flags every current ship and every ship spawned later,
// for development sessions.
func (s *Simulator) SetInfinitePower(enabled bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.infinitePower = enabled
	for _, sh := range s.Ships {
		sh.SetInfinitePower(enabled)
	}
}

func (s *Simulator) RemoveShip(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removeShipLocked(id)
}

func (s *Simulator) removeShipLocked(id string) {
	delete(s.Ships, id)
	delete(s.AIControllers, id)
	delete(s.criticalReported, id)
	log.Printf("Removed ship: %s", id)
}

func (s *Simulator) SpawnProjectile(id, projType, sourceID, targetID string, position, velocity ship.Vector3, damage float64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	proj := &Projectile{
		ID:          id,
		Type:        projType,
		Position:    position,
		Velocity:    velocity,
		Damage:      damage,
		SourceID:    sourceID,
		TargetID:    targetID,
		Lifetime:    0,
		MaxLifetime: 10.0,
	}

	s.Projectiles[id] = proj
	log.Printf("Spawned projectile: %s from %s to %s", id, sourceID, targetID)
}

// tickSpawner lets the AI launch projectiles from inside the tick, where the
// simulator lock is already held.
type tickSpawner struct {
	sim *Simulator
}

func (t tickSpawner) SpawnTorpedo(shooter *ship.Ship, target *ship.Ship, weaponID string) {
	t.sim.spawnTorpedoLocked(shooter, target, weaponID)
}

func (t tickSpawner) SpawnPhaserBeam(shooter *ship.Ship, target *ship.Ship) {
	t.sim.spawnPhaserLocked(shooter, target)
}

// SpawnTorpedo launches a torpedo projectile from shooter toward target.
func (s *Simulator) SpawnTorpedo(shooter *ship.Ship, target *ship.Ship, weaponID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.spawnTorpedoLocked(shooter, target, weaponID)
}

// SpawnPhaserBeam publishes a transient "phaser" projectile so clients can
// render the beam. Phaser damage is resolved instantly at fire time, so the
// projectile carries no damage and the tick never applies any for it.
func (s *Simulator) SpawnPhaserBeam(shooter *ship.Ship, target *ship.Ship) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.spawnPhaserLocked(shooter, target)
}

// spawnPhaserLocked must be called with s.mu held.
func (s *Simulator) spawnPhaserLocked(shooter *ship.Ship, target *ship.Ship) {
	fwd := shooter.Forward()
	origin := shooter.GetPosition()
	launchPos := ship.Vector3{
		X: origin.X + fwd.X*50,
		Y: origin.Y + fwd.Y*50,
		Z: origin.Z + fwd.Z*50,
	}

	targetPos := target.GetPosition()
	toTarget := ship.Vector3{
		X: targetPos.X - launchPos.X,
		Y: targetPos.Y - launchPos.Y,
		Z: targetPos.Z - launchPos.Z,
	}
	dist := math.Sqrt(toTarget.X*toTarget.X + toTarget.Y*toTarget.Y + toTarget.Z*toTarget.Z)
	if dist < 0.0001 {
		return
	}
	dir := ship.Vector3{X: toTarget.X / dist, Y: toTarget.Y / dist, Z: toTarget.Z / dist}

	const beamSpeed = 6000.0
	velocity := ship.Vector3{X: dir.X * beamSpeed, Y: dir.Y * beamSpeed, Z: dir.Z * beamSpeed}

	id := fmt.Sprintf("phaser_%s_%.0f", shooter.ID, s.CurrentTime)
	s.Projectiles[id] = &Projectile{
		ID:          id,
		Type:        "phaser",
		Position:    launchPos,
		Velocity:    velocity,
		Damage:      0,
		SourceID:    shooter.ID,
		TargetID:    target.ID,
		MaxLifetime: 1.0,
	}
}

// spawnTorpedoLocked must be called with s.mu held.
func (s *Simulator) spawnTorpedoLocked(shooter *ship.Ship, target *ship.Ship, weaponID string) {
	weapons := shooter.WeaponsSnapshot()
	weapon, ok := weapons[weaponID]
	if !ok {
		return
	}

	fwd := shooter.Forward()
	origin := shooter.GetPosition()
	launchPos := ship.Vector3{
		X: origin.X + fwd.X*50,
		Y: origin.Y + fwd.Y*50,
		Z: origin.Z + fwd.Z*50,
	}

	toTarget := ship.Vector3{
		X: target.Position.X - launchPos.X,
		Y: target.Position.Y - launchPos.Y,
		Z: target.Position.Z - launchPos.Z,
	}
	dist := math.Sqrt(toTarget.X*toTarget.X + toTarget.Y*toTarget.Y + toTarget.Z*toTarget.Z)
	if dist < 0.0001 {
		return
	}
	dir := ship.Vector3{X: toTarget.X / dist, Y: toTarget.Y / dist, Z: toTarget.Z / dist}

	const torpedoSpeed = 400.0
	velocity := ship.Vector3{X: dir.X * torpedoSpeed, Y: dir.Y * torpedoSpeed, Z: dir.Z * torpedoSpeed}

	id := fmt.Sprintf("torpedo_%s_%.0f", weaponID, s.CurrentTime)
	s.Projectiles[id] = &Projectile{
		ID:          id,
		Type:        "torpedo",
		Position:    launchPos,
		Velocity:    velocity,
		Damage:      weapon.Damage,
		SourceID:    shooter.ID,
		TargetID:    target.ID,
		MaxLifetime: 10.0,
	}
}

func (s *Simulator) SpawnObject(id, objType string, position ship.Vector3) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.spawnObjectLocked(id, objType, "", position, "", nil)
}

// spawnObjectLocked creates an object from its class. SystemID is empty for
// mission and GM objects so EnterSystem never removes them.
func (s *Simulator) spawnObjectLocked(id, objType, name string, position ship.Vector3, systemID string, data map[string]interface{}) error {
	if objType == "" {
		return fmt.Errorf("unknown object class: %q", objType)
	}
	var class *config.ObjectClass
	if s.ObjectClasses != nil {
		var ok bool
		class, ok = s.ObjectClasses[objType]
		if !ok {
			return fmt.Errorf("unknown object class: %s", objType)
		}
	}

	delete(s.waypointHits, id+":player")
	obj := &Object{
		ID:       id,
		Type:     objType,
		Name:     name,
		SystemID: systemID,
		Position: position,
		Velocity: ship.Vector3{X: 0, Y: 0, Z: 0},
		Rotation: ship.Quaternion{W: 1, X: 0, Y: 0, Z: 0},
		Data:     make(map[string]interface{}),
	}
	if class != nil {
		if obj.Name == "" {
			obj.Name = class.Name
		}
		obj.Category = class.Category
		obj.Visual = class.Visual
		obj.Radius = class.Radius
		obj.Solid = class.Solid
		obj.Color = class.Color
	}
	for key, value := range data {
		obj.Data[key] = value
	}

	s.Objects[id] = obj
	log.Printf("Spawned object: %s (%s) at position (%.1f, %.1f, %.1f)", id, objType, position.X, position.Y, position.Z)
	return nil
}

func (s *Simulator) RemoveObject(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removeObjectLocked(id)
}

func (s *Simulator) removeObjectLocked(id string) {
	delete(s.Objects, id)
	for key := range s.waypointHits {
		if len(key) > len(id) && key[:len(id)+1] == id+":" {
			delete(s.waypointHits, key)
		}
	}
	log.Printf("Removed object: %s", id)
}

// Moves a ship instantly (GM move tool).
func (s *Simulator) TeleportShip(id string, pos ship.Vector3) error {
	sh := s.GetShip(id)
	if sh == nil {
		return fmt.Errorf("ship not found: %s", id)
	}
	sh.SetPosition(pos)
	return nil
}

// Re-tags a ship under the sim lock. When factions are configured,
// unknown ids are rejected so typos fail loudly.
func (s *Simulator) SetShipFaction(id, faction string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	sh, ok := s.Ships[id]
	if !ok || faction == "" {
		return false
	}
	if len(s.Factions) > 0 {
		if _, ok := s.Factions[faction]; !ok {
			log.Printf("Unknown faction: %s", faction)
			return false
		}
	}
	sh.SetFaction(faction)
	return true
}

// StanceOf reports how viewer regards target: friendly, hostile, or
// neutral. Same faction is always friendly; listed stances come from the
// faction yaml; anything unlisted is neutral. The factions map is fixed
// at startup, so this takes no lock and is safe to call from inside
// the tick.
func (s *Simulator) StanceOf(viewer, target string) string {
	if viewer == target {
		return "friendly"
	}
	if f, ok := s.Factions[viewer]; ok && f != nil {
		for _, id := range f.FriendlyTo {
			if id == target {
				return "friendly"
			}
		}
		for _, id := range f.HostileTo {
			if id == target {
				return "hostile"
			}
		}
	}
	return "neutral"
}

// IsHostileTo reports whether faction a treats faction b as hostile.
func (s *Simulator) IsHostileTo(a, b string) bool {
	return s.StanceOf(a, b) == "hostile"
}

// SetShipAggression tunes how readily an AI ship fires (0 holds fire).
func (s *Simulator) SetShipAggression(id string, aggression float64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctl, ok := s.AIControllers[id]
	if !ok || ctl == nil {
		return false
	}
	if aggression < 0 {
		aggression = 0
	}
	if aggression > 1 {
		aggression = 1
	}
	ctl.AggressionLevel = aggression
	return true
}

// OrderShipAttack forces an AI ship onto a target under the sim lock.
func (s *Simulator) OrderShipAttack(id, targetID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctl, ok := s.AIControllers[id]
	if !ok || ctl == nil || targetID == "" {
		return false
	}
	if _, ok := s.Ships[targetID]; !ok {
		return false
	}
	ctl.OrderAttack(targetID)
	return true
}

// OrderShipMove sends an AI ship to a point and holds it there.
func (s *Simulator) OrderShipMove(id string, point ship.Vector3) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctl, ok := s.AIControllers[id]
	if !ok || ctl == nil {
		return false
	}
	ctl.OrderMove(point)
	return true
}

// OrderShipHold stops an AI ship where it is.
func (s *Simulator) OrderShipHold(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctl, ok := s.AIControllers[id]
	if !ok || ctl == nil {
		return false
	}
	ctl.OrderHold()
	return true
}

// OrderShipEscort makes an AI ship follow another.
func (s *Simulator) OrderShipEscort(id, targetID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctl, ok := s.AIControllers[id]
	if !ok || ctl == nil {
		return false
	}
	if _, ok := s.Ships[targetID]; !ok {
		return false
	}
	ctl.OrderEscort(targetID)
	return true
}

// OrderShipPatrol makes an AI ship cycle a fixed route.
func (s *Simulator) OrderShipPatrol(id string, points []ship.Vector3) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctl, ok := s.AIControllers[id]
	if !ok || ctl == nil || len(points) == 0 {
		return false
	}
	ctl.OrderPatrol(points)
	return true
}

// Returns a copy of the object map for broadcasts.
func (s *Simulator) GetAllObjects() map[string]*Object {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]*Object, len(s.Objects))
	for k, v := range s.Objects {
		out[k] = v
	}
	return out
}

// GetObject returns a copy of an object by id.
func (s *Simulator) GetObject(id string) (Object, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	obj, ok := s.Objects[id]
	if !ok {
		return Object{}, false
	}
	return *obj, true
}

// Lists known ship classes for GM clients.
func (s *Simulator) ShipClassCatalog() []map[string]interface{} {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]map[string]interface{}, 0, len(s.ShipClasses))
	for _, c := range s.ShipClasses {
		if c == nil {
			continue
		}
		out = append(out, map[string]interface{}{"id": c.ID, "name": c.Name})
	}
	sortMaps(out)
	return out
}

// Lists known object classes for GM clients.
func (s *Simulator) ObjectClassCatalog() []map[string]interface{} {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]map[string]interface{}, 0, len(s.ObjectClasses))
	for _, c := range s.ObjectClasses {
		if c == nil {
			continue
		}
		out = append(out, map[string]interface{}{
			"id": c.ID, "name": c.Name, "category": c.Category, "visual": c.Visual,
		})
	}
	sortMaps(out)
	return out
}

// Lists known factions for GM clients.
func (s *Simulator) FactionCatalog() []map[string]interface{} {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]map[string]interface{}, 0, len(s.Factions))
	for _, f := range s.Factions {
		if f == nil {
			continue
		}
		friendly := f.FriendlyTo
		if friendly == nil {
			friendly = []string{}
		}
		hostile := f.HostileTo
		if hostile == nil {
			hostile = []string{}
		}
		out = append(out, map[string]interface{}{
			"id": f.ID, "name": f.Name, "color": f.Color,
			"friendly_to": friendly, "hostile_to": hostile,
		})
	}
	sortMaps(out)
	return out
}

func sortMaps(out []map[string]interface{}) {
	sort.Slice(out, func(i, j int) bool {
		ai, _ := out[i]["id"].(string)
		bi, _ := out[j]["id"].(string)
		return ai < bi
	})
}

func (s *Simulator) GetShip(id string) *ship.Ship {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.Ships[id]
}

func (s *Simulator) GetAllShips() map[string]*ship.Ship {
	s.mu.RLock()
	defer s.mu.RUnlock()

	ships := make(map[string]*ship.Ship)
	for k, v := range s.Ships {
		ships[k] = v
	}
	return ships
}

func (s *Simulator) GetAllProjectiles() map[string]*Projectile {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make(map[string]*Projectile, len(s.Projectiles))
	for k, v := range s.Projectiles {
		out[k] = v
	}
	return out
}

func (s *Simulator) GetCurrentTime() float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.CurrentTime
}

func (s *Simulator) IsPaused() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.paused
}

func (s *Simulator) GetAlertLevel() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.AlertLevel == "" {
		return "normal"
	}
	return s.AlertLevel
}

func (s *Simulator) SetAlertLevel(level string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.AlertLevel = level
}

func (s *Simulator) CreateSnapshot() {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot := &Snapshot{
		Time:          s.CurrentTime,
		SystemID:      s.SystemID,
		Ships:         s.copyShips(),
		Projectiles:   s.copyProjectiles(),
		Objects:       s.copyObjects(),
		AIControllers: copyAIControllers(s.AIControllers),
	}

	s.Snapshots = append(s.Snapshots, snapshot)
	log.Printf("Created snapshot at time %.2f (total: %d)", s.CurrentTime, len(s.Snapshots))
}

func (s *Simulator) RestoreSnapshot(index int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if index < 0 || index >= len(s.Snapshots) {
		return fmt.Errorf("invalid snapshot index: %d", index)
	}

	snapshot := s.Snapshots[index]
	s.CurrentTime = snapshot.Time
	s.SystemID = snapshot.SystemID
	// Deep-copy on restore so post-restore ticks never mutate the stored
	// snapshot. The old code aliased the snapshot maps directly.
	restoredShips := make(map[string]*ship.Ship, len(snapshot.Ships))
	for k, v := range snapshot.Ships {
		restoredShips[k] = v.Clone()
	}
	restoredProjs := make(map[string]*Projectile, len(snapshot.Projectiles))
	for k, v := range snapshot.Projectiles {
		cp := *v
		restoredProjs[k] = &cp
	}
	restoredObjs := make(map[string]*Object, len(snapshot.Objects))
	for k, v := range snapshot.Objects {
		cp := *v
		restoredObjs[k] = &cp
	}
	s.Ships = restoredShips
	s.Projectiles = restoredProjs
	s.Objects = restoredObjs
	s.AIControllers = copyAIControllers(snapshot.AIControllers)
	// Restored controllers are state copies; re-wire them to this simulator
	// so AI fire keeps spawning projectiles after a restore.
	for _, ctl := range s.AIControllers {
		ctl.SetSpawner(tickSpawner{s})
	}

	log.Printf("Restored snapshot from time %.2f", snapshot.Time)
	return nil
}

// SnapshotInfo describes every stored snapshot for the GM client.
func (s *Simulator) SnapshotInfo() []map[string]interface{} {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]map[string]interface{}, 0, len(s.Snapshots))
	for i, snap := range s.Snapshots {
		out = append(out, map[string]interface{}{
			"index": i,
			"time":  snap.Time,
		})
	}
	return out
}

func copyAIControllers(src map[string]*ai.Controller) map[string]*ai.Controller {
	out := make(map[string]*ai.Controller, len(src))
	for id, c := range src {
		out[id] = c.Clone()
	}
	return out
}

func (s *Simulator) copyShips() map[string]*ship.Ship {
	ships := make(map[string]*ship.Ship, len(s.Ships))
	for k, v := range s.Ships {
		ships[k] = v.Clone()
	}
	return ships
}

func (s *Simulator) copyProjectiles() map[string]*Projectile {
	projectiles := make(map[string]*Projectile)
	for k, v := range s.Projectiles {
		projCopy := *v
		projectiles[k] = &projCopy
	}
	return projectiles
}

func (s *Simulator) copyObjects() map[string]*Object {
	objects := make(map[string]*Object)
	for k, v := range s.Objects {
		objCopy := *v
		objects[k] = &objCopy
	}
	return objects
}

// distance returns the linear distance between two points.
func distance(a, b ship.Vector3) float64 {
	dx := a.X - b.X
	dy := a.Y - b.Y
	dz := a.Z - b.Z
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}
