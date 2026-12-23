package input

import (
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"celestial/internal/ship"
)

// Arming window before the destruct sequence runs.
// The countdown lives on the server; clients only render server state.
const SelfDestructDuration = 60.0

type repairTeam struct {
	Name     string
	Status   string
	Location string
}

type waypoint struct {
	ID   string  `json:"id"`
	Name string  `json:"name"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Z    float64 `json:"z"`
}

type scanState struct {
	Active   bool
	TargetID string
	Progress float64
	Mode     string
	Duration float64
}

// ---------------------------------------------------------------------------
// Power
// ---------------------------------------------------------------------------

func (ar *ActionRouter) handleToggleBreaker(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	d := valueDict(action)
	breaker := dictString(d, "breaker")
	if breaker == "" {
		breaker = dictString(d, "breaker_id")
	}
	if breaker == "" {
		return fmt.Errorf("toggle_breaker requires breaker")
	}
	enabled, ok := dictBool(d, "enabled")
	if !ok {
		// Panels send a bare press; toggling is the intent.
		enabled = !sh.BreakerOn(breaker)
	}
	sh.SetBreaker(breaker, enabled)
	return nil
}

func (ar *ActionRouter) handleRoutePower(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	d := valueDict(action)
	target := dictString(d, "system")
	if target == "" {
		target = dictString(d, "target")
	}
	if target == "" {
		return fmt.Errorf("route_power requires system")
	}
	enabled, ok := dictBool(d, "enabled")
	if !ok {
		enabled = true
	}
	sh.SetBreaker(target, enabled)
	return nil
}

// ---------------------------------------------------------------------------
// Breaker cards: PWR pot, OVR switch, CLNT pot, manual restart
// ---------------------------------------------------------------------------

func circuitName(d map[string]interface{}) string {
	if name := dictString(d, "breaker"); name != "" {
		return name
	}
	if name := dictString(d, "circuit"); name != "" {
		return name
	}
	return dictString(d, "system")
}

func (ar *ActionRouter) handleSetPowerLevel(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	d := valueDict(action)
	name := circuitName(d)
	if name == "" {
		return fmt.Errorf("set_level requires breaker")
	}
	level, ok := dictFloat(d, "level")
	if !ok {
		if v, ok := dictFloat(d, "power"); ok {
			level = v
		} else {
			return fmt.Errorf("set_level requires level")
		}
	}
	return sh.SetPowerLevel(name, level)
}

func (ar *ActionRouter) handleSetOverclock(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	d := valueDict(action)
	name := circuitName(d)
	if name == "" {
		return fmt.Errorf("set_overclock requires breaker")
	}
	enabled, ok := dictBool(d, "enabled")
	if !ok {
		enabled = true
	}
	return sh.SetOverclock(name, enabled)
}

func (ar *ActionRouter) handleSetCoolant(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	d := valueDict(action)
	name := circuitName(d)
	if name == "" {
		return fmt.Errorf("set_coolant requires breaker")
	}
	flow, ok := dictFloat(d, "flow")
	if !ok {
		if v, ok := dictFloat(d, "coolant"); ok {
			flow = v
		} else {
			return fmt.Errorf("set_coolant requires flow")
		}
	}
	return sh.SetCoolantFlow(name, flow)
}

func (ar *ActionRouter) handleRestartCircuit(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	d := valueDict(action)
	name := circuitName(d)
	if name == "" {
		return fmt.Errorf("restart requires breaker")
	}
	return sh.RestartCircuit(name)
}

// DockingRange is how close a ship must be to clamp onto a station or ship.
const DockingRange = 300.0

func distanceTo(a, b ship.Vector3) float64 {
	dx, dy, dz := a.X-b.X, a.Y-b.Y, a.Z-b.Z
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}

// Resolves a dockable target by id: another ship or a station object.
func (ar *ActionRouter) dockablePosition(targetID string) (ship.Vector3, bool) {
	if sh := ar.simulator.GetShip(targetID); sh != nil {
		return sh.GetPosition(), true
	}
	if obj, ok := ar.simulator.GetObject(targetID); ok && obj.Category == "station" {
		return obj.Position, true
	}
	return ship.Vector3{}, false
}

// Nearest dockable target within range, used when the crew docks without
// naming one. Ties break on id so the choice is deterministic.
func (ar *ActionRouter) nearestDockable(from ship.Vector3) (string, ship.Vector3, bool) {
	bestID := ""
	bestPos := ship.Vector3{}
	bestDist := DockingRange
	consider := func(id string, pos ship.Vector3) {
		d := distanceTo(from, pos)
		if d < bestDist || (d == bestDist && id < bestID) {
			bestID, bestPos, bestDist = id, pos, d
		}
	}
	for id, sh := range ar.simulator.GetAllShips() {
		if sh.IsPlayer {
			continue
		}
		consider(id, sh.GetPosition())
	}
	for id, obj := range ar.simulator.GetAllObjects() {
		if obj.Category != "station" {
			continue
		}
		consider(id, obj.Position)
	}
	return bestID, bestPos, bestID != ""
}

func (ar *ActionRouter) handleDock(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	if sh.GetDocked() {
		return fmt.Errorf("already docked to %s", sh.GetDockingTarget())
	}

	d := valueDict(action)
	targetID := dictString(d, "target_id")
	if targetID == "" {
		targetID = dictString(d, "object_id")
	}
	if targetID == sh.ID {
		return fmt.Errorf("cannot dock to your own ship")
	}

	var pos ship.Vector3
	if targetID != "" {
		p, ok := ar.dockablePosition(targetID)
		if !ok {
			return fmt.Errorf("not a dockable target: %s", targetID)
		}
		pos = p
	} else {
		id, p, ok := ar.nearestDockable(sh.GetPosition())
		if !ok {
			return fmt.Errorf("no station or ship within %.0f m", DockingRange)
		}
		targetID, pos = id, p
	}

	if dist := distanceTo(sh.GetPosition(), pos); dist > DockingRange {
		return fmt.Errorf("%s is out of docking range (%.0f m)", targetID, dist)
	}

	// Stations require a clearance Comms negotiated over the comms queue.
	// A refused approach opens the station's challenge, so the handshake is
	// reachable from the bridge without a mission script.
	if obj, ok := ar.simulator.GetObject(targetID); ok && obj.Category == "station" {
		if !ar.consumeDockClearance(targetID) {
			if ar.requestDockClearance(targetID) {
				return fmt.Errorf("docking clearance not granted; %s is calling on Comms", targetID)
			}
			return fmt.Errorf("docking clearance not granted (ask Comms)")
		}
	}

	sh.DockTo(targetID)
	ar.emitCrewAction("dock", map[string]interface{}{"target_id": targetID})
	return nil
}

func (ar *ActionRouter) handleLoadCargo(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	d := valueDict(action)
	resource := dictString(d, "resource")
	if resource == "" {
		resource = dictString(d, "store")
	}
	if resource == "" {
		return fmt.Errorf("load requires resource")
	}
	amount := 25.0
	if v, ok := dictFloat(d, "amount"); ok {
		amount = v
	}
	return sh.LoadStores(resource, amount)
}

// ---------------------------------------------------------------------------
// Damage control
// ---------------------------------------------------------------------------

func (ar *ActionRouter) handleRepair(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	d := valueDict(action)
	section, err := normalizeSection(dictString(d, "section"))
	if err != nil {
		return err
	}
	amount := 25.0
	if v, ok := dictFloat(d, "amount"); ok {
		amount = v
	}
	if stores := sh.StoresSnapshot(); stores.SpareParts <= 0 {
		return fmt.Errorf("no spare parts (dock to resupply)")
	}
	sh.RepairSection(section, amount)
	sh.ConsumeSpareParts(1)
	return nil
}

func (ar *ActionRouter) handleExtinguish(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	d := valueDict(action)
	section, err := normalizeSection(dictString(d, "section"))
	if err != nil {
		return err
	}
	sh.ExtinguishFire(section)
	return nil
}

func (ar *ActionRouter) handleSealBreach(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	d := valueDict(action)
	section, err := normalizeSection(dictString(d, "section"))
	if err != nil {
		return err
	}
	sh.SealBreach(section)
	return nil
}

// ---------------------------------------------------------------------------
// Repair teams
// ---------------------------------------------------------------------------

func (ar *ActionRouter) handleDeployRepairTeam(action *Action) error {
	d := valueDict(action)
	idx, ok := dictInt(d, "team")
	if !ok {
		idx = 0
	}
	ar.mu.Lock()
	if idx < 0 || idx >= len(ar.teams) {
		ar.mu.Unlock()
		return fmt.Errorf("no repair team at index %d", idx)
	}
	team := &ar.teams[idx]
	team.Status = "deployed"
	if loc := dictString(d, "section"); loc != "" {
		if section, err := normalizeSection(loc); err == nil {
			team.Location = section
		}
	}
	location := team.Location

	// A deployed team repairs continuously while it holds a location.
	ar.teamTimers[idx] = 2.0
	ar.mu.Unlock()

	ar.emitCrewAction("repair_team", map[string]interface{}{"team": idx, "section": location})
	return nil
}

func (ar *ActionRouter) handleRecallRepairTeam(action *Action) error {
	d := valueDict(action)
	idx, ok := dictInt(d, "team")
	if !ok {
		idx = 0
	}
	ar.mu.Lock()
	defer ar.mu.Unlock()
	if idx < 0 || idx >= len(ar.teams) {
		return fmt.Errorf("no repair team at index %d", idx)
	}
	ar.teams[idx].Status = "standing_by"
	ar.teams[idx].Location = ""
	ar.teamTimers[idx] = 0
	return nil
}

func (ar *ActionRouter) handleRepairTeamSection(action *Action) error {
	d := valueDict(action)
	section, err := normalizeSection(dictString(d, "section"))
	if err != nil {
		return err
	}
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	if sh.StoresSnapshot().SpareParts <= 0 {
		return fmt.Errorf("no spare parts (dock to resupply)")
	}
	sh.RepairSection(section, 10)
	sh.ConsumeSpareParts(1)
	return nil
}

// Advances the server-owned timers. Called once per sim tick with the
// simulator lock released.
func (ar *ActionRouter) Update(dt float64) {
	ar.syncMissionInterlock()
	ar.updateRepairTeams(dt)
	ar.updateScan(dt)
	ar.updateComms()
	ar.updateSelfDestruct(dt)
	ar.updateTransit(dt)
}

// Drops throttle, turn, autopilot, transit and self destruct the moment a
// mission ends, so the ship stops answering a stick nobody is authorised to
// use any more. Runs once per transition, not every tick.
func (ar *ActionRouter) syncMissionInterlock() {
	if ar.missionActive == nil {
		return
	}
	if ar.missionActive() {
		ar.mu.Lock()
		ar.missionInterlock = false
		ar.mu.Unlock()
		return
	}

	ar.mu.Lock()
	stopped := ar.missionInterlock
	ar.missionInterlock = true
	ar.autopilot = false
	ar.transit = Transit{}
	ar.selfDestructAt = 0
	ar.mu.Unlock()
	if stopped {
		return
	}
	if sh := ar.getPlayerShip(); sh != nil {
		sh.HaltControls()
	}
}

func (ar *ActionRouter) updateRepairTeams(dt float64) {
	ar.mu.Lock()
	defer ar.mu.Unlock()

	for i := range ar.teams {
		if ar.teams[i].Status != "deployed" || ar.teams[i].Location == "" {
			continue
		}
		ar.teamTimers[i] -= dt
		if ar.teamTimers[i] > 0 {
			continue
		}
		ar.teamTimers[i] = 2.0
		if sh := ar.getPlayerShip(); sh != nil {
			if sh.StoresSnapshot().SpareParts <= 0 {
				continue
			}
			sh.RepairSection(ar.teams[i].Location, 8)
			sh.ConsumeSpareParts(1)
		}
	}
}

// updateScan advances scan progress on the server; clients only render it.
// Sensor PWR and brownout scale the rate.
func (ar *ActionRouter) updateScan(dt float64) {
	ar.mu.Lock()
	defer ar.mu.Unlock()

	if !ar.scan.Active {
		return
	}
	effectiveness := 1.0
	if sh := ar.getPlayerShip(); sh != nil {
		effectiveness = sh.SensorEffectiveness()
	}
	if effectiveness <= 0 {
		return
	}
	ar.scan.Progress += dt / ar.scan.Duration * effectiveness
	if ar.scan.Progress >= 1.0 {
		ar.scan.Progress = 1.0
		ar.scan.Active = false
	}
}

func (ar *ActionRouter) updateSelfDestruct(dt float64) {
	ar.mu.Lock()
	if ar.selfDestructAt <= 0 {
		ar.mu.Unlock()
		return
	}
	ar.selfDestructAt -= dt
	expired := ar.selfDestructAt <= 0
	if expired {
		ar.selfDestructAt = 0
	}
	ar.mu.Unlock()

	if expired {
		ar.applySelfDestruct()
	}
}

// ---------------------------------------------------------------------------
// Flight
// ---------------------------------------------------------------------------

func (ar *ActionRouter) handleSetThrottle(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	d := valueDict(action)
	throttle, ok := dictFloat(d, "throttle")
	if !ok {
		return fmt.Errorf("set_throttle requires throttle")
	}
	sh.SetThrottle(throttle)
	return nil
}

func (ar *ActionRouter) handleSetTurn(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	d := valueDict(action)
	// The turn buttons and web panels command yaw with a single rate.
	if rate, ok := dictFloat(d, "rate"); ok {
		sh.SetLocalRotationRate(0, rate, 0)
		return nil
	}
	pitch, hasPitch := dictFloat(d, "pitch")
	yaw, hasYaw := dictFloat(d, "yaw")
	roll, hasRoll := dictFloat(d, "roll")
	if !hasPitch && !hasYaw && !hasRoll {
		return fmt.Errorf("set_turn requires rate or pitch/yaw/roll")
	}
	// The yoke polls both axes, and a zero on an axis it omits is a real
	// demand to stop turning about that axis. Turning about the ship's own
	// axes keeps the yoke consistent whatever the current attitude.
	sh.SetLocalRotationRate(pitch, yaw, roll)
	return nil
}

func (ar *ActionRouter) handleSetWaypoint(action *Action) error {
	d := valueDict(action)
	wp := waypoint{
		Name: dictString(d, "name"),
		X:    floatOrZero(d, "x"),
		Y:    floatOrZero(d, "y"),
		Z:    floatOrZero(d, "z"),
	}
	if id := dictString(d, "waypoint_id"); id != "" {
		wp.ID = id
	} else {
		wp.ID = fmt.Sprintf("wp_%d", time.Now().UnixNano())
	}
	if wp.Name == "" {
		wp.Name = wp.ID
	}

	ar.mu.Lock()
	ar.waypoints = append(ar.waypoints, wp)
	ar.mu.Unlock()
	return nil
}

func (ar *ActionRouter) handleClearWaypoint(action *Action) error {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	ar.waypoints = nil
	return nil
}

func (ar *ActionRouter) handleEngageAutopilot(action *Action) error {
	ar.mu.Lock()
	ar.autopilot = true
	ar.mu.Unlock()
	return nil
}

func (ar *ActionRouter) handleDisengageAutopilot(action *Action) error {
	ar.mu.Lock()
	ar.autopilot = false
	ar.mu.Unlock()
	return nil
}

func (ar *ActionRouter) handleReleaseDocking(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	sh.SetDocked(false)
	return nil
}

// ---------------------------------------------------------------------------
// Weapons
// ---------------------------------------------------------------------------

func (ar *ActionRouter) handleSetTarget(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	d := valueDict(action)
	targetID := dictString(d, "target_id")
	if targetID == "" {
		return fmt.Errorf("set_target requires target_id")
	}
	if ar.simulator.GetShip(targetID) == nil {
		return fmt.Errorf("target not found: %s", targetID)
	}
	sh.SetTarget(targetID)
	return nil
}

func (ar *ActionRouter) handleClearTarget(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	sh.SetTarget("")
	return nil
}

func (ar *ActionRouter) handleTorpedoArm(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	d := valueDict(action)
	bay, err := findTorpedoBay(sh, d)
	if err != nil {
		return err
	}
	enabled := true
	if v, ok := dictBool(d, "armed"); ok {
		enabled = v
	} else if v, ok := dictBool(d, "enabled"); ok {
		enabled = v
	}
	return ar.setTorpedoBayFlag(sh, bay.ID, func(w *ship.Weapon) { w.Armed = enabled })
}

func (ar *ActionRouter) handleTorpedoLoad(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	d := valueDict(action)
	bay, err := findTorpedoBay(sh, d)
	if err != nil {
		return err
	}
	return ar.setTorpedoBayFlag(sh, bay.ID, func(w *ship.Weapon) {
		if w.AmmoCount > 0 {
			w.Loaded = true
		}
	})
}

func (ar *ActionRouter) handleTorpedoFire(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	d := valueDict(action)
	bay, err := findTorpedoBay(sh, d)
	if err != nil {
		return err
	}
	if sh.GetDocked() {
		return fmt.Errorf("cannot fire while docked")
	}
	if sh.MunitionsEmpty() {
		return fmt.Errorf("no munitions (dock to resupply)")
	}
	if !bay.Loaded {
		return fmt.Errorf("bay %s is empty (press LOAD)", bay.ID)
	}
	if !bay.Armed {
		return fmt.Errorf("bay %s is not armed (toggle ARM first)", bay.ID)
	}

	targetID := dictString(d, "target_id")
	if targetID == "" {
		targetID = sh.GetTargetID()
	}
	if targetID == "" {
		return fmt.Errorf("no target locked")
	}
	target := ar.simulator.GetShip(targetID)
	if target == nil {
		return fmt.Errorf("target not found: %s", targetID)
	}
	if !sh.InWeaponRange(bay.ID, target.GetPosition()) {
		return fmt.Errorf("target out of range")
	}
	if !sh.FireWeapon(bay.ID, targetID) {
		return fmt.Errorf("bay %s cannot fire (reloading or no ammo)", bay.ID)
	}
	sh.ConsumeMunitions(1)
	ar.simulator.SpawnTorpedo(sh, target, bay.ID)
	ar.emitCrewAction("fire", map[string]interface{}{"target_id": targetID, "weapon": bay.ID})
	return nil
}

func (ar *ActionRouter) handleSetPhaserEnabled(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	d := valueDict(action)
	array, err := findPhaserArray(sh, d)
	if err != nil {
		return err
	}
	enabled := true
	if v, ok := dictBool(d, "enabled"); ok {
		enabled = v
	}
	return sh.MutateWeapon(array.ID, func(w *ship.Weapon) error { w.Enabled = enabled; return nil })
}

func (ar *ActionRouter) handlePhaserFire(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	d := valueDict(action)
	array, err := findPhaserArray(sh, d)
	if err != nil {
		return err
	}
	if sh.GetDocked() {
		return fmt.Errorf("cannot fire while docked")
	}
	if !array.Enabled {
		return fmt.Errorf("%s is offline", array.ID)
	}
	if array.Cooldown > 0 {
		return fmt.Errorf("%s is recharging", array.ID)
	}

	targetID := dictString(d, "target_id")
	if targetID == "" {
		targetID = sh.GetTargetID()
	}
	if targetID == "" {
		return fmt.Errorf("no target set")
	}
	target := ar.simulator.GetShip(targetID)
	if target == nil {
		return fmt.Errorf("target not found: %s", targetID)
	}
	if !sh.InWeaponRange(array.ID, target.GetPosition()) {
		return fmt.Errorf("target out of range")
	}
	if !sh.FireWeapon(array.ID, targetID) {
		return fmt.Errorf("%s cannot fire", array.ID)
	}

	damage := sh.EffectivePhaserDamage(array.ID, array.Damage)
	facing := target.FacingFor(sh.GetPosition())
	target.ApplyTypedDamage(damage, facing, "energy")
	ar.simulator.SpawnPhaserBeam(sh, target)
	ar.emitCrewAction("fire", map[string]interface{}{"target_id": targetID, "weapon": array.ID})
	return nil
}

// Applies a flag change to a bay under the ship lock.
func (ar *ActionRouter) setTorpedoBayFlag(sh *ship.Ship, bayID string, fn func(*ship.Weapon)) error {
	return sh.MutateWeapon(bayID, func(w *ship.Weapon) error {
		fn(w)
		return nil
	})
}

// ---------------------------------------------------------------------------
// Captain
// ---------------------------------------------------------------------------

func (ar *ActionRouter) handleSetAlert(action *Action) error {
	d := valueDict(action)
	level := strings.ToLower(dictString(d, "level"))
	switch level {
	case "normal", "green", "yellow", "red":
	default:
		return fmt.Errorf("invalid alert level: %s", level)
	}
	if level == "green" {
		level = "normal"
	}
	ar.simulator.SetAlertLevel(level)
	sh := ar.getPlayerShip()
	if sh != nil {
		sh.SetAlertLevel(level)
	}
	return nil
}

func (ar *ActionRouter) handleIssueOrder(action *Action) error {
	d := valueDict(action)
	order := dictString(d, "order")
	if order == "" {
		return fmt.Errorf("issue_order requires order")
	}
	ar.mu.Lock()
	ar.orders = append(ar.orders, order)
	ar.mu.Unlock()
	return nil
}

func (ar *ActionRouter) handleClearOrders(action *Action) error {
	ar.mu.Lock()
	ar.orders = nil
	ar.mu.Unlock()
	return nil
}

func (ar *ActionRouter) handleAssignOrder(action *Action) error {
	d := valueDict(action)
	order := dictString(d, "order")
	if order == "" {
		return fmt.Errorf("assign_order requires order")
	}
	role := dictString(d, "role")
	if role != "" {
		order = role + ": " + order
	}
	ar.mu.Lock()
	ar.orders = append(ar.orders, order)
	ar.mu.Unlock()
	return nil
}

func (ar *ActionRouter) handleAddLogEntry(action *Action) error {
	d := valueDict(action)
	text := dictString(d, "text")
	if text == "" {
		return fmt.Errorf("add_entry requires text")
	}
	ar.mu.Lock()
	ar.logEntries = append(ar.logEntries, text)
	ar.mu.Unlock()
	return nil
}

func (ar *ActionRouter) handleSelfDestruct(action *Action) error {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	if ar.selfDestructAt > 0 {
		return fmt.Errorf("self destruct already armed")
	}
	ar.selfDestructAt = SelfDestructDuration
	return nil
}

func (ar *ActionRouter) handleSelfDestructAbort(action *Action) error {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	ar.selfDestructAt = 0
	return nil
}

func (ar *ActionRouter) applySelfDestruct() {
	sh := ar.getPlayerShip()
	if sh == nil {
		return
	}
	log.Printf("Self destruct sequence executed on %s", sh.ID)
	ar.simulator.RemoveShip(sh.ID)
}

// ---------------------------------------------------------------------------
// Communications
// ---------------------------------------------------------------------------

func (ar *ActionRouter) handleHail(action *Action) error {
	d := valueDict(action)
	targetID := dictString(d, "target_id")
	if targetID == "" {
		return fmt.Errorf("hail requires target_id")
	}
	if ar.simulator.GetShip(targetID) == nil {
		return fmt.Errorf("target not found: %s", targetID)
	}
	if sh := ar.getPlayerShip(); sh != nil && !sh.SubsystemOnline("comms") {
		return fmt.Errorf("comms are offline")
	}
	if freq, ok := dictFloat(d, "frequency"); ok {
		ar.mu.Lock()
		ar.frequency = freq
		ar.mu.Unlock()
	}
	ar.mu.Lock()
	ar.hailing = true
	ar.hailTarget = targetID
	ar.mu.Unlock()
	ar.emitCrewAction("hail", map[string]interface{}{"target_id": targetID})
	return nil
}

// Comms transmit: the semantic calls (identify, mayday, ...) that are not a
// hail. Logged on the server and forwarded to missions as a crew action.
func (ar *ActionRouter) handleCommsTransmit(action *Action) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	if !sh.SubsystemOnline("comms") {
		return fmt.Errorf("comms are offline")
	}

	d := valueDict(action)
	kind := dictString(d, "type")
	if kind == "" {
		kind = "identify"
	}
	targetID := dictString(d, "target_id")
	freq, hasFreq := dictFloat(d, "frequency")

	ar.mu.Lock()
	if hasFreq && freq > 0 {
		ar.frequency = freq
	}
	entry := "TX " + strings.ToUpper(kind)
	if targetID != "" {
		entry = targetID + ": " + entry
	}
	entry += fmt.Sprintf(" @ %.1f MHz", ar.frequency)
	ar.appendCommsLogLocked(entry)
	ar.mu.Unlock()

	ar.emitCrewAction(kind, map[string]interface{}{"target_id": targetID, "frequency": freq})
	return nil
}

func (ar *ActionRouter) handleSendMessage(action *Action) error {
	d := valueDict(action)
	message := dictString(d, "message")
	if message == "" {
		message = dictString(d, "type")
	}
	if message == "" {
		return fmt.Errorf("send_message requires message")
	}
	targetID := dictString(d, "target_id")

	ar.mu.Lock()
	defer ar.mu.Unlock()
	entry := message
	if targetID != "" {
		entry = targetID + ": " + message
	}
	ar.appendCommsLogLocked(entry)
	return nil
}

func (ar *ActionRouter) handleBroadcast(action *Action) error {
	d := valueDict(action)
	message := dictString(d, "message")
	if message == "" {
		message = "shipwide broadcast"
	}
	ar.mu.Lock()
	defer ar.mu.Unlock()
	ar.appendCommsLogLocked("ALL CHANNELS: " + message)
	return nil
}

func (ar *ActionRouter) handleSetFrequency(action *Action) error {
	d := valueDict(action)
	freq, ok := dictFloat(d, "frequency")
	if !ok {
		return fmt.Errorf("set_frequency requires frequency")
	}
	if freq <= 0 {
		return fmt.Errorf("frequency must be positive")
	}
	ar.mu.Lock()
	ar.frequency = freq
	ar.mu.Unlock()
	return nil
}

// ---------------------------------------------------------------------------
// Sensors
// ---------------------------------------------------------------------------

func (ar *ActionRouter) handleSetSensorMode(action *Action) error {
	d := valueDict(action)
	mode := dictString(d, "mode")
	switch mode {
	case "passive", "active", "deep_scan":
	default:
		return fmt.Errorf("invalid sensor mode: %s", mode)
	}
	ar.mu.Lock()
	ar.scan.Mode = mode
	ar.scan.Active = false
	ar.scan.Progress = 0
	ar.mu.Unlock()
	return nil
}

func (ar *ActionRouter) handleInitiateScan(action *Action) error {
	d := valueDict(action)
	targetID := dictString(d, "target_id")
	if targetID == "" {
		return fmt.Errorf("initiate_scan requires target_id")
	}
	if ar.simulator.GetShip(targetID) == nil {
		return fmt.Errorf("target not found: %s", targetID)
	}
	sh := ar.getPlayerShip()
	if sh != nil && !sh.SubsystemOnline("sensors") {
		return fmt.Errorf("sensors are offline")
	}
	ar.startScan(targetID, 6.0)
	ar.emitCrewAction("scan", map[string]interface{}{"target_id": targetID, "depth": "active"})
	return nil
}

func (ar *ActionRouter) handleDeepScan(action *Action) error {
	d := valueDict(action)
	targetID := dictString(d, "target_id")
	if targetID == "" {
		return fmt.Errorf("deep_scan requires target_id")
	}
	if ar.simulator.GetShip(targetID) == nil {
		return fmt.Errorf("target not found: %s", targetID)
	}
	sh := ar.getPlayerShip()
	if sh != nil && !sh.SubsystemOnline("sensors") {
		return fmt.Errorf("sensors are offline")
	}
	ar.startScan(targetID, 12.0)
	ar.emitCrewAction("scan", map[string]interface{}{"target_id": targetID, "depth": "deep"})
	return nil
}

func (ar *ActionRouter) startScan(targetID string, duration float64) {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	ar.scan.Active = true
	ar.scan.TargetID = targetID
	ar.scan.Progress = 0
	ar.scan.Duration = duration
	if ar.scan.Mode != "deep_scan" {
		ar.scan.Mode = "active"
	}
}

func (ar *ActionRouter) handleMarkTarget(action *Action) error {
	d := valueDict(action)
	targetID := dictString(d, "target_id")
	if targetID == "" {
		return fmt.Errorf("mark_target requires target_id")
	}
	sh := ar.getPlayerShip()
	if sh == nil {
		return fmt.Errorf("no player ship")
	}
	sh.SetTarget(targetID)
	return nil
}

func (ar *ActionRouter) handleLaunchProbe(action *Action) error {
	sh := ar.getPlayerShip()
	if sh == nil {
		return fmt.Errorf("no player ship")
	}
	ar.mu.Lock()
	defer ar.mu.Unlock()
	if ar.probes <= 0 {
		return fmt.Errorf("no probes remaining")
	}
	ar.probes--
	return nil
}

// ---------------------------------------------------------------------------
// Shields
// ---------------------------------------------------------------------------

func (ar *ActionRouter) handleRaiseShields(action *Action) error {
	return ar.setShields(action, true)
}

func (ar *ActionRouter) handleLowerShields(action *Action) error {
	return ar.setShields(action, false)
}

func (ar *ActionRouter) setShields(action *Action, enabled bool) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	if enabled && !sh.BreakerOn("shields") {
		return fmt.Errorf("shields breaker is off")
	}
	sh.SetShieldsEnabled(enabled)
	return nil
}

func (ar *ActionRouter) handleShieldFrequency(action *Action) error {
	d := valueDict(action)
	freq, ok := dictFloat(d, "frequency")
	if !ok {
		return fmt.Errorf("set_frequency requires frequency")
	}
	ar.mu.Lock()
	ar.shieldFrequency = freq
	ar.mu.Unlock()
	return nil
}

func (ar *ActionRouter) handleRotateShieldFrequency(action *Action) error {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	ar.shieldFrequency = math.Mod(math.Floor(ar.shieldFrequency)+1, 100)
	return nil
}

// ---------------------------------------------------------------------------
// Transporter
// ---------------------------------------------------------------------------

func (ar *ActionRouter) handleTransporterBeamUp(action *Action) error {
	return ar.setTransporter(action, true, false)
}

func (ar *ActionRouter) handleTransporterBeamDown(action *Action) error {
	return ar.setTransporter(action, false, false)
}

func (ar *ActionRouter) handleTransporterEmergency(action *Action) error {
	return ar.setTransporter(action, true, true)
}

func (ar *ActionRouter) setTransporter(action *Action, active, emergency bool) error {
	sh, err := ar.playerShip(action)
	if err != nil {
		return err
	}
	if active && !sh.SubsystemOnline("life_support") {
		return fmt.Errorf("life support is offline")
	}
	ar.mu.Lock()
	defer ar.mu.Unlock()
	ar.transporterActive = active
	ar.transporterEmergency = emergency
	return nil
}

// ---------------------------------------------------------------------------
// State accessors used by the protocol layer
// ---------------------------------------------------------------------------

func (ar *ActionRouter) ScanState() (active bool, targetID string, progress float64, mode string) {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	return ar.scan.Active, ar.scan.TargetID, ar.scan.Progress, ar.scan.Mode
}

func (ar *ActionRouter) CommState() (hailing bool, target string, frequency float64) {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	return ar.hailing, ar.hailTarget, ar.frequency
}

func (ar *ActionRouter) ShieldFrequency() float64 {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	return ar.shieldFrequency
}

func (ar *ActionRouter) TransporterState() (active bool, emergency bool) {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	return ar.transporterActive, ar.transporterEmergency
}

func (ar *ActionRouter) SelfDestructRemaining() float64 {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	return ar.selfDestructAt
}

func (ar *ActionRouter) Orders() []string {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	out := make([]string, len(ar.orders))
	copy(out, ar.orders)
	return out
}

func (ar *ActionRouter) CommsLog() []string {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	out := make([]string, len(ar.commsLog))
	copy(out, ar.commsLog)
	return out
}

func (ar *ActionRouter) LogEntries() []string {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	out := make([]string, len(ar.logEntries))
	copy(out, ar.logEntries)
	return out
}

func (ar *ActionRouter) Autopilot() bool {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	return ar.autopilot
}

func (ar *ActionRouter) Waypoints() []waypoint {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	out := make([]waypoint, len(ar.waypoints))
	copy(out, ar.waypoints)
	return out
}

func (ar *ActionRouter) Probes() int {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	return ar.probes
}

func (ar *ActionRouter) RepairTeams() []map[string]string {
	ar.mu.Lock()
	defer ar.mu.Unlock()
	out := make([]map[string]string, 0, len(ar.teams))
	for _, t := range ar.teams {
		out = append(out, map[string]string{
			"name": t.Name, "status": t.Status, "location": t.Location,
		})
	}
	return out
}

func floatOrZero(d map[string]interface{}, key string) float64 {
	v, _ := dictFloat(d, key)
	return v
}
