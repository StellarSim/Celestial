package mission

import (
	"celestial/internal/ship"
	"celestial/internal/simulation"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"sync"

	lua "github.com/yuin/gopher-lua"
)

type Engine struct {
	simulator *simulation.Simulator
	missions  map[string]*Mission
	active    *Mission
	L         *lua.LState
	OnEvent   func(event string, data map[string]interface{})
	// OnComm hands a mission-authored transmission to the bridge queue.
	OnComm func(comm map[string]interface{}) bool

	// luaMu serializes the Lua state: sim events, GM commands, crew
	// actions and the timer pump can all reach it from different goroutines.
	luaMu sync.Mutex

	// timers are the mission's pending `after` callbacks, driven by Update.
	timers []missionTimer
}

// missionTimer is one scheduled Lua callback.
type missionTimer struct {
	remaining float64
	callback  lua.LValue
}

type Mission struct {
	ID          string
	Name        string
	Description string
	Script      string
	Objectives  []Objective
	State       map[string]interface{}
	// Ended marks a mission the script or GM has failed. It stays loaded so
	// the GM can read it, but the crew stops flying it.
	Ended   bool
	Outcome string
}

type Objective struct {
	ID          string
	Description string
	Completed   bool
	Failed      bool
}

func NewEngine(sim *simulation.Simulator) *Engine {
	return &Engine{
		simulator: sim,
		missions:  make(map[string]*Mission),
	}
}

func (e *Engine) LoadMissions(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("reading missions directory: %w", err)
	}

	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".lua" {
			continue
		}

		path := filepath.Join(dir, entry.Name())
		script, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("reading mission %s: %w", entry.Name(), err)
		}

		missionID := entry.Name()[:len(entry.Name())-4]
		mission := &Mission{
			ID:         missionID,
			Script:     string(script),
			Objectives: make([]Objective, 0),
			State:      make(map[string]interface{}),
		}

		e.missions[missionID] = mission
		log.Printf("Loaded mission: %s", missionID)
	}

	return nil
}

// newSandboxState opens only the libraries missions need: no os, io,
// package or debug, and the base library's file loaders are removed.
func newSandboxState() (*lua.LState, error) {
	L := lua.NewState(lua.Options{SkipOpenLibs: true})
	for _, open := range []lua.LGFunction{
		lua.OpenBase, lua.OpenTable, lua.OpenString, lua.OpenMath,
	} {
		if err := L.CallByParam(lua.P{
			Fn:      L.NewFunction(open),
			NRet:    0,
			Protect: true,
		}); err != nil {
			L.Close()
			return nil, err
		}
	}
	for _, name := range []string{"dofile", "loadfile", "load", "require"} {
		L.SetGlobal(name, lua.LNil)
	}
	return L, nil
}

func (e *Engine) StartMission(missionID string) error {
	e.luaMu.Lock()
	defer e.luaMu.Unlock()

	mission, ok := e.missions[missionID]
	if !ok {
		return fmt.Errorf("mission not found: %s", missionID)
	}

	// Close any previous Lua state before starting a new one.
	if e.L != nil {
		e.L.Close()
		e.L = nil
	}
	e.active = mission
	// A restart begins from a clean objective list, timer set and outcome.
	mission.Objectives = make([]Objective, 0)
	mission.State = make(map[string]interface{})
	mission.Ended = false
	mission.Outcome = ""
	e.timers = nil
	L, err := newSandboxState()
	if err != nil {
		return fmt.Errorf("creating mission state: %w", err)
	}
	e.L = L
	defer func() {
		if r := recover(); r != nil {
			log.Printf("Mission panic: %v", r)
		}
	}()

	// Each mission chooses its systems from the full authored galaxy.
	e.simulator.ResetAvailableSystems()
	e.registerAPI()

	if err := e.L.DoString(mission.Script); err != nil {
		return fmt.Errorf("executing mission script: %w", err)
	}

	e.readMissionTable(mission)

	if err := e.L.CallByParam(lua.P{
		Fn:      e.L.GetGlobal("on_start"),
		NRet:    0,
		Protect: true,
	}); err != nil {
		log.Printf("Mission on_start error: %v", err)
	}

	log.Printf("Started mission: %s", missionID)
	return nil
}

func (e *Engine) StopMission() {
	e.luaMu.Lock()
	defer e.luaMu.Unlock()

	if e.active == nil {
		return
	}

	if e.L != nil {
		e.L.Close()
		e.L = nil
	}
	e.timers = nil

	log.Printf("Stopped mission: %s", e.active.ID)
	e.active = nil
}

// Update pumps the mission's clock. `after` callbacks fire here, so the engine
// needs one call per simulation tick (or whatever real time the caller owns).
func (e *Engine) Update(dt float64) {
	e.luaMu.Lock()
	defer e.luaMu.Unlock()

	if e.active == nil || e.L == nil {
		return
	}
	if e.active.Ended {
		e.timers = nil
		return
	}
	if dt <= 0 {
		return
	}

	due := make([]lua.LValue, 0, len(e.timers))
	kept := e.timers[:0]
	for _, timer := range e.timers {
		timer.remaining -= dt
		if timer.remaining <= 0 {
			due = append(due, timer.callback)
			continue
		}
		kept = append(kept, timer)
	}
	e.timers = kept

	for _, fn := range due {
		if e.active == nil || e.active.Ended {
			break
		}
		if err := e.L.CallByParam(lua.P{Fn: fn, NRet: 0, Protect: true}); err != nil {
			log.Printf("Mission timer error: %v", err)
		}
	}
}

func (e *Engine) TriggerEvent(eventName string, params map[string]interface{}) {
	e.luaMu.Lock()
	defer e.luaMu.Unlock()

	if e.active == nil || e.L == nil || e.active.Ended {
		return
	}

	fn := e.L.GetGlobal("on_event")
	if fn.Type() != lua.LTFunction {
		return
	}

	e.L.Push(fn)
	e.L.Push(lua.LString(eventName))

	table := e.L.NewTable()
	for k, v := range params {
		e.L.SetField(table, k, e.goToLua(v))
	}
	e.L.Push(table)

	if err := e.L.PCall(2, 0, nil); err != nil {
		log.Printf("Event trigger error: %v", err)
	}
}

func (e *Engine) registerAPI() {
	e.L.SetGlobal("after", e.L.NewFunction(e.luaAfter))
	e.L.SetGlobal("set_var", e.L.NewFunction(e.luaSetVar))
	e.L.SetGlobal("get_var", e.L.NewFunction(e.luaGetVar))
	e.L.SetGlobal("set_objective_state", e.L.NewFunction(e.luaSetObjectiveState))
	e.L.SetGlobal("order_move", e.L.NewFunction(e.luaOrderMove))
	e.L.SetGlobal("order_hold", e.L.NewFunction(e.luaOrderHold))
	e.L.SetGlobal("order_escort", e.L.NewFunction(e.luaOrderEscort))
	e.L.SetGlobal("order_patrol", e.L.NewFunction(e.luaOrderPatrol))
	e.L.SetGlobal("player_position", e.L.NewFunction(e.luaPlayerPosition))
	e.L.SetGlobal("player_distance_to", e.L.NewFunction(e.luaPlayerDistanceTo))
	e.L.SetGlobal("spawn_ship", e.L.NewFunction(e.luaSpawnShip))
	e.L.SetGlobal("remove_ship", e.L.NewFunction(e.luaRemoveShip))
	e.L.SetGlobal("spawn_object", e.L.NewFunction(e.luaSpawnObject))
	e.L.SetGlobal("remove_object", e.L.NewFunction(e.luaRemoveObject))
	e.L.SetGlobal("damage_ship", e.L.NewFunction(e.luaDamageShip))
	e.L.SetGlobal("set_objective", e.L.NewFunction(e.luaSetObjective))
	e.L.SetGlobal("complete_objective", e.L.NewFunction(e.luaCompleteObjective))
	e.L.SetGlobal("mission_win", e.L.NewFunction(e.luaMissionWin))
	e.L.SetGlobal("mission_lose", e.L.NewFunction(e.luaMissionLose))
	e.L.SetGlobal("log", e.L.NewFunction(e.luaLog))
	e.L.SetGlobal("ship_exists", e.L.NewFunction(e.luaShipExists))
	e.L.SetGlobal("ship_health", e.L.NewFunction(e.luaShipHealth))
	e.L.SetGlobal("ship_distance", e.L.NewFunction(e.luaShipDistance))
	e.L.SetGlobal("set_faction", e.L.NewFunction(e.luaSetFaction))
	e.L.SetGlobal("order_attack", e.L.NewFunction(e.luaOrderAttack))
	e.L.SetGlobal("player_ship", e.L.NewFunction(e.luaPlayerShip))
	e.L.SetGlobal("get_object", e.L.NewFunction(e.luaGetObject))
	e.L.SetGlobal("send_comm", e.L.NewFunction(e.luaSendComm))
	e.L.SetGlobal("set_systems", e.L.NewFunction(e.luaSetSystems))
	e.L.SetGlobal("add_system", e.L.NewFunction(e.luaAddSystem))
	e.L.SetGlobal("remove_system", e.L.NewFunction(e.luaRemoveSystem))
	e.L.SetGlobal("available_systems", e.L.NewFunction(e.luaAvailableSystems))
}

// luaSendComm queues an inbound transmission the crew can answer:
//
//	send_comm({from = "Aurora", kind = "distress", priority = 3,
//	           body = "We are losing pressure", lifetime = 120,
//	           options = {"hail", "request_medical", "identify"}})
//
// The fields map straight onto the inbound queue entry; the bridge owns
// expiry and the protocol effects.
func (e *Engine) luaSendComm(L *lua.LState) int {
	tbl := L.CheckTable(1)
	comm := map[string]interface{}{
		"from": luaTableString(tbl, "from"),
		"kind": luaTableString(tbl, "kind"),
		"body": luaTableString(tbl, "body"),
	}
	if v, ok := tbl.RawGetString("priority").(lua.LNumber); ok {
		comm["priority"] = int(v)
	}
	if v, ok := tbl.RawGetString("frequency").(lua.LNumber); ok {
		comm["frequency"] = float64(v)
	}
	if v, ok := tbl.RawGetString("lifetime").(lua.LNumber); ok {
		comm["lifetime"] = float64(v)
	}
	if opts, ok := tbl.RawGetString("options").(*lua.LTable); ok {
		list := make([]string, 0, opts.Len())
		opts.ForEach(func(_, item lua.LValue) {
			if item.Type() == lua.LTString {
				list = append(list, item.String())
			}
		})
		comm["options"] = list
	}

	if e.OnComm == nil {
		L.Push(lua.LBool(false))
		return 1
	}
	L.Push(lua.LBool(e.OnComm(comm)))
	return 1
}

func luaTableString(tbl *lua.LTable, key string) string {
	if v, ok := tbl.RawGetString(key).(lua.LString); ok {
		return string(v)
	}
	return ""
}

// luaAfter schedules a callback after `seconds` of mission time. Callbacks
// fire from Engine.Update, so they follow the simulation clock, not wall time.
func (e *Engine) luaAfter(L *lua.LState) int {
	seconds := float64(L.CheckNumber(1))
	fn := L.CheckFunction(2)
	if seconds < 0 {
		seconds = 0
	}
	e.timers = append(e.timers, missionTimer{remaining: seconds, callback: fn})
	return 0
}

// luaSetVar stores a mission variable. Go (the GM, the harness) can read it
// from Mission.State, and get_var reads it back into Lua.
func (e *Engine) luaSetVar(L *lua.LState) int {
	name := L.CheckString(1)
	if e.active == nil {
		return 0
	}
	e.active.State[name] = luaToGo(L.Get(2))
	return 0
}

func (e *Engine) luaGetVar(L *lua.LState) int {
	name := L.CheckString(1)
	if e.active == nil {
		L.Push(lua.LNil)
		return 1
	}
	L.Push(e.goToLua(e.active.State[name]))
	return 1
}

func luaToGo(v lua.LValue) interface{} {
	switch val := v.(type) {
	case lua.LString:
		return string(val)
	case lua.LNumber:
		return float64(val)
	case lua.LBool:
		return bool(val)
	case *lua.LNilType:
		return nil
	default:
		return v.String()
	}
}

// luaSetObjectiveState moves an objective between active, complete and failed
// so a mission can rewrite its board instead of only completing entries.
func (e *Engine) luaSetObjectiveState(L *lua.LState) int {
	id := L.CheckString(1)
	state := L.CheckString(2)
	if e.active == nil {
		return 0
	}
	for i := range e.active.Objectives {
		obj := &e.active.Objectives[i]
		if obj.ID != id {
			continue
		}
		switch state {
		case "active":
			obj.Completed, obj.Failed = false, false
		case "complete", "completed":
			obj.Completed, obj.Failed = true, false
		case "failed":
			obj.Completed, obj.Failed = false, true
		default:
			log.Printf("set_objective_state: unknown state %q for %s", state, id)
			return 0
		}
		e.emitEvent("objective_set", map[string]interface{}{"objective_id": id, "state": state})
		return 0
	}
	log.Printf("set_objective_state: no objective %s", id)
	return 0
}

func (e *Engine) luaOrderMove(L *lua.LState) int {
	id := L.CheckString(1)
	point := ship.Vector3{
		X: float64(L.CheckNumber(2)),
		Y: float64(L.CheckNumber(3)),
		Z: float64(L.CheckNumber(4)),
	}
	L.Push(lua.LBool(e.simulator.OrderShipMove(id, point)))
	return 1
}

func (e *Engine) luaOrderHold(L *lua.LState) int {
	L.Push(lua.LBool(e.simulator.OrderShipHold(L.CheckString(1))))
	return 1
}

func (e *Engine) luaOrderEscort(L *lua.LState) int {
	id := L.CheckString(1)
	target := L.CheckString(2)
	L.Push(lua.LBool(e.simulator.OrderShipEscort(id, target)))
	return 1
}

func (e *Engine) luaOrderPatrol(L *lua.LState) int {
	id := L.CheckString(1)
	points := L.CheckTable(2)
	list := make([]ship.Vector3, 0, points.Len())
	points.ForEach(func(_, value lua.LValue) {
		pt, ok := value.(*lua.LTable)
		if !ok {
			return
		}
		x, _ := pt.RawGetString("x").(lua.LNumber)
		y, _ := pt.RawGetString("y").(lua.LNumber)
		z, _ := pt.RawGetString("z").(lua.LNumber)
		list = append(list, ship.Vector3{X: float64(x), Y: float64(y), Z: float64(z)})
	})
	L.Push(lua.LBool(e.simulator.OrderShipPatrol(id, list)))
	return 1
}

func (e *Engine) findPlayerShip() *ship.Ship {
	for _, sh := range e.simulator.GetAllShips() {
		if sh.IsPlayer {
			return sh
		}
	}
	return nil
}

func (e *Engine) luaPlayerPosition(L *lua.LState) int {
	sh := e.findPlayerShip()
	if sh == nil {
		L.Push(lua.LNil)
		return 1
	}
	pos := sh.GetPosition()
	tbl := L.NewTable()
	L.SetField(tbl, "x", lua.LNumber(pos.X))
	L.SetField(tbl, "y", lua.LNumber(pos.Y))
	L.SetField(tbl, "z", lua.LNumber(pos.Z))
	L.Push(tbl)
	return 1
}

// luaPlayerDistanceTo measures the player ship to a ship or object id.
func (e *Engine) luaPlayerDistanceTo(L *lua.LState) int {
	targetID := L.CheckString(1)
	player := e.findPlayerShip()
	if player == nil {
		L.Push(lua.LNumber(-1))
		return 1
	}
	pos := player.GetPosition()
	if target := e.simulator.GetShip(targetID); target != nil {
		L.Push(lua.LNumber(distance(pos, target.GetPosition())))
		return 1
	}
	if obj, ok := e.simulator.GetObject(targetID); ok {
		L.Push(lua.LNumber(distance(pos, obj.Position)))
		return 1
	}
	L.Push(lua.LNumber(-1))
	return 1
}

// luaShipExists reports whether a ship is still in the simulation.
func (e *Engine) luaShipExists(L *lua.LState) int {
	L.Push(lua.LBool(e.simulator.GetShip(L.ToString(1)) != nil))
	return 1
}

// luaShipHealth returns a ship's remaining hull as a 0..1 fraction.
func (e *Engine) luaShipHealth(L *lua.LState) int {
	sh := e.simulator.GetShip(L.ToString(1))
	if sh == nil {
		L.Push(lua.LNumber(0))
		return 1
	}
	total, max := 0.0, 0.0
	for _, section := range sh.HullSnapshot() {
		total += section.Health
		max += section.MaxHealth
	}
	if max <= 0 {
		L.Push(lua.LNumber(0))
		return 1
	}
	L.Push(lua.LNumber(total / max))
	return 1
}

// luaShipDistance returns the distance between two ships in sim meters.
func (e *Engine) luaShipDistance(L *lua.LState) int {
	a := e.simulator.GetShip(L.ToString(1))
	b := e.simulator.GetShip(L.ToString(2))
	if a == nil || b == nil {
		L.Push(lua.LNumber(-1))
		return 1
	}
	L.Push(lua.LNumber(distance(a.GetPosition(), b.GetPosition())))
	return 1
}

// luaSetFaction re-tags a ship so AI hostility follows the mission script
// (for example a merchant sailing as "civilian" while pirates stay hostile).
func (e *Engine) luaSetFaction(L *lua.LState) int {
	shipID := L.ToString(1)
	faction := L.ToString(2)
	L.Push(lua.LBool(e.simulator.SetShipFaction(shipID, faction)))
	return 1
}

// luaOrderAttack forces an AI ship onto a target immediately, regardless of
// range. Used for scripted attacks such as a pirate ordered onto a merchant.
func (e *Engine) luaOrderAttack(L *lua.LState) int {
	shipID := L.ToString(1)
	targetID := L.ToString(2)
	L.Push(lua.LBool(e.simulator.OrderShipAttack(shipID, targetID)))
	return 1
}

// luaPlayerShip returns the id of the player ship, if any.
func (e *Engine) luaPlayerShip(L *lua.LState) int {
	if sh := e.findPlayerShip(); sh != nil {
		L.Push(lua.LString(sh.ID))
		return 1
	}
	L.Push(lua.LNil)
	return 1
}

// luaSetSystems replaces the systems this mission exposes on the map.
func (e *Engine) luaSetSystems(L *lua.LState) int {
	tbl := L.CheckTable(1)
	ids := make([]string, 0, tbl.Len())
	tbl.ForEach(func(_, value lua.LValue) {
		if value.Type() == lua.LTString {
			ids = append(ids, value.String())
		}
	})
	if err := e.simulator.SetAvailableSystems(ids); err != nil {
		log.Printf("Lua set_systems error: %v", err)
		L.Push(lua.LBool(false))
		return 1
	}
	L.Push(lua.LBool(true))
	return 1
}

func (e *Engine) luaAddSystem(L *lua.LState) int {
	if err := e.simulator.AddAvailableSystem(L.ToString(1)); err != nil {
		log.Printf("Lua add_system error: %v", err)
		L.Push(lua.LBool(false))
		return 1
	}
	L.Push(lua.LBool(true))
	return 1
}

func (e *Engine) luaRemoveSystem(L *lua.LState) int {
	if err := e.simulator.RemoveAvailableSystem(L.ToString(1)); err != nil {
		log.Printf("Lua remove_system error: %v", err)
		L.Push(lua.LBool(false))
		return 1
	}
	L.Push(lua.LBool(true))
	return 1
}

func (e *Engine) luaAvailableSystems(L *lua.LState) int {
	tbl := L.NewTable()
	for _, id := range e.simulator.AvailableSystems() {
		tbl.Append(lua.LString(id))
	}
	L.Push(tbl)
	return 1
}

// luaGetObject returns {x, y, z} for a spawned object.
func (e *Engine) luaGetObject(L *lua.LState) int {
	obj, ok := e.simulator.GetObject(L.ToString(1))
	if !ok {
		L.Push(lua.LNil)
		return 1
	}
	tbl := L.NewTable()
	L.SetField(tbl, "x", lua.LNumber(obj.Position.X))
	L.SetField(tbl, "y", lua.LNumber(obj.Position.Y))
	L.SetField(tbl, "z", lua.LNumber(obj.Position.Z))
	L.Push(tbl)
	return 1
}

func distance(a, b ship.Vector3) float64 {
	dx := a.X - b.X
	dy := a.Y - b.Y
	dz := a.Z - b.Z
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}

func (e *Engine) luaSpawnShip(L *lua.LState) int {
	shipID := L.ToString(1)
	classID := L.ToString(2)
	name := L.ToString(3)
	isPlayer := L.ToBool(4)
	posTable := L.ToTable(5)

	x, ok := checkedNumber(posTable, "x")
	if !ok {
		L.Push(lua.LBool(false))
		return 1
	}
	y, ok := checkedNumber(posTable, "y")
	if !ok {
		L.Push(lua.LBool(false))
		return 1
	}
	z, ok := checkedNumber(posTable, "z")
	if !ok {
		L.Push(lua.LBool(false))
		return 1
	}

	position := ship.Vector3{
		X: x,
		Y: y,
		Z: z,
	}

	err := e.simulator.SpawnShip(shipID, classID, name, isPlayer, position)
	if err != nil {
		log.Printf("Lua spawn_ship error: %v", err)
		L.Push(lua.LBool(false))
	} else {
		L.Push(lua.LBool(true))
	}
	return 1
}

func (e *Engine) luaRemoveShip(L *lua.LState) int {
	shipID := L.ToString(1)
	e.simulator.RemoveShip(shipID)
	return 0
}

func (e *Engine) luaSpawnObject(L *lua.LState) int {
	objectID := L.ToString(1)
	objectType := L.ToString(2)
	posTable := L.ToTable(3)

	x, ok := checkedNumber(posTable, "x")
	if !ok {
		return 0
	}
	y, ok := checkedNumber(posTable, "y")
	if !ok {
		return 0
	}
	z, ok := checkedNumber(posTable, "z")
	if !ok {
		return 0
	}

	position := ship.Vector3{
		X: x,
		Y: y,
		Z: z,
	}

	if err := e.simulator.SpawnObject(objectID, objectType, position); err != nil {
		log.Printf("Lua spawn_object error: %v", err)
		L.Push(lua.LBool(false))
	} else {
		L.Push(lua.LBool(true))
	}
	return 1
}

func (e *Engine) luaRemoveObject(L *lua.LState) int {
	objectID := L.ToString(1)
	e.simulator.RemoveObject(objectID)
	return 0
}

func (e *Engine) luaDamageShip(L *lua.LState) int {
	shipID := L.ToString(1)
	damage := L.ToNumber(2)
	location := L.ToString(3)

	ship := e.simulator.GetShip(shipID)
	if ship != nil {
		ship.TakeDamage(float64(damage), location)
	}

	return 0
}

// luaSetObjective adds an objective, or updates the description of an existing
// one with the same id.
func (e *Engine) luaSetObjective(L *lua.LState) int {
	objID := L.ToString(1)
	description := L.ToString(2)

	if e.active == nil {
		return 0
	}

	for i := range e.active.Objectives {
		if e.active.Objectives[i].ID == objID {
			e.active.Objectives[i].Description = description
			log.Printf("Objective updated: %s - %s", objID, description)
			e.emitEvent("objective_set", map[string]interface{}{"objective_id": objID})
			return 0
		}
	}

	e.active.Objectives = append(e.active.Objectives, Objective{
		ID:          objID,
		Description: description,
		Completed:   false,
	})
	log.Printf("Objective set: %s - %s", objID, description)
	e.emitEvent("objective_set", map[string]interface{}{"objective_id": objID})
	return 0
}

func (e *Engine) luaCompleteObjective(L *lua.LState) int {
	objID := L.ToString(1)

	if e.active != nil {
		for i := range e.active.Objectives {
			if e.active.Objectives[i].ID == objID {
				e.active.Objectives[i].Completed = true
				log.Printf("Objective completed: %s", objID)
				e.emitEvent("objective_complete", map[string]interface{}{"objective_id": objID})
				break
			}
		}
	}

	return 0
}

func (e *Engine) luaMissionWin(L *lua.LState) int {
	e.markMissionEnded("complete")
	log.Println("Mission completed successfully!")
	e.emitEvent("mission_win", map[string]interface{}{})
	return 0
}

func (e *Engine) luaMissionLose(L *lua.LState) int {
	reason := L.ToString(1)
	e.markMissionEnded("failed")
	log.Printf("Mission failed: %s", reason)
	e.emitEvent("mission_lose", map[string]interface{}{"reason": reason})
	return 0
}

// Completes all objectives, ends the mission and emits a win event. The GM
// restarts or stops it explicitly.
func (e *Engine) MissionWin() {
	if e.active != nil {
		for i := range e.active.Objectives {
			e.active.Objectives[i].Completed = true
		}
	}
	e.markMissionEnded("complete")
	log.Println("Mission completed successfully (GM)!")
	e.emitEvent("mission_win", map[string]interface{}{"source": "gm"})
}

// Emits a lose event for GM tooling and ends the mission.
func (e *Engine) MissionLose(reason string) {
	if reason == "" {
		reason = "Mission failed by GM"
	}
	e.markMissionEnded("failed")
	log.Printf("Mission failed (GM): %s", reason)
	e.emitEvent("mission_lose", map[string]interface{}{"reason": reason, "source": "gm"})
}

func (e *Engine) luaLog(L *lua.LState) int {
	message := L.ToString(1)
	log.Printf("Mission log: %s", message)
	return 0
}

func (e *Engine) goToLua(v interface{}) lua.LValue {
	switch val := v.(type) {
	case string:
		return lua.LString(val)
	case float64:
		return lua.LNumber(val)
	case int:
		return lua.LNumber(val)
	case bool:
		return lua.LBool(val)
	default:
		return lua.LNil
	}
}

func (e *Engine) GetActiveMission() *Mission {
	return e.active
}

// MissionStatus is "none" before any mission, "active" while it runs, and
// "failed" or "complete" once it has ended. Clients use it to show the
// offline state.
func (e *Engine) MissionStatus() string {
	if e.active == nil {
		return "none"
	}
	if e.active.Ended {
		return e.active.Outcome
	}
	return "active"
}

func (e *Engine) MissionActive() bool {
	return e.MissionStatus() == "active"
}

func (e *Engine) markMissionEnded(outcome string) {
	if e.active == nil {
		return
	}
	e.active.Ended = true
	e.active.Outcome = outcome
}

// GetActiveMissionID returns the active mission id, or "" when none runs.
func (e *Engine) GetActiveMissionID() string {
	if e.active == nil {
		return ""
	}
	return e.active.ID
}

// GetMissionIDs returns the loaded mission ids in sorted order.
func (e *Engine) GetMissionIDs() []string {
	ids := make([]string, 0, len(e.missions))
	for id := range e.missions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (e *Engine) GetMissions() map[string]*Mission {
	return e.missions
}

func (e *Engine) emitEvent(event string, data map[string]interface{}) {
	if data == nil {
		data = map[string]interface{}{}
	}
	if e.OnEvent != nil {
		e.OnEvent(event, data)
	}
}

func (e *Engine) readMissionTable(m *Mission) {
	if e.L == nil {
		return
	}
	tbl := e.L.GetGlobal("mission")
	mt, ok := tbl.(*lua.LTable)
	if !ok {
		return
	}
	if v := mt.RawGetString("name"); v != lua.LNil {
		if s, ok := v.(lua.LString); ok {
			m.Name = string(s)
		}
	}
	if m.Name == "" {
		m.Name = m.ID
	}
	if v := mt.RawGetString("description"); v != lua.LNil {
		if s, ok := v.(lua.LString); ok {
			m.Description = string(s)
		}
	}
}

func checkedNumber(tbl *lua.LTable, key string) (float64, bool) {
	v := tbl.RawGetString(key)
	n, ok := v.(lua.LNumber)
	if !ok {
		log.Printf("Mission: expected number for %q, got %s", key, v.Type().String())
		return 0, false
	}
	return float64(n), true
}
