extends Node
## Headless smoke test: loads every scene against a spec-shaped state_update.
##
## Run: godot --headless --path frontend res://tools/smoke_test.tscn
## Exits 0 on pass, 1 on failure. Engine script errors do not stop GDScript, so
## tools/run_smoke_test.sh also greps the output for them.

const SCENES := [
	"res://scenes/main.tscn",
	"res://scenes/station.tscn",
	"res://scenes/viewscreen.tscn",
	"res://scenes/rear_display.tscn",
	"res://scenes/galaxy_map.tscn",
	"res://scenes/gm_interface.tscn",
	"res://scenes/ui/captain_panel.tscn",
	"res://scenes/ui/comms_panel.tscn",
	"res://scenes/ui/engineer_panel.tscn",
	"res://scenes/ui/first_officer_panel.tscn",
	"res://scenes/ui/flight_panel.tscn",
	"res://scenes/ui/operations_panel.tscn",
	"res://scenes/ui/relay_panel.tscn",
	"res://scenes/ui/weapons_panel.tscn",
	"res://scenes/ui/mission_overlay.tscn",
]

# Role each scene runs as, so role-gated code paths are exercised too.
const SCENE_ROLES := {
	"res://scenes/station.tscn": "engineer",
	"res://scenes/viewscreen.tscn": "viewscreen",
	"res://scenes/rear_display.tscn": "rear_display",
	"res://scenes/galaxy_map.tscn": "galaxy_map",
	"res://scenes/gm_interface.tscn": "gm",
	"res://scenes/ui/captain_panel.tscn": "captain",
	"res://scenes/ui/comms_panel.tscn": "communications",
	"res://scenes/ui/engineer_panel.tscn": "engineer",
	"res://scenes/ui/first_officer_panel.tscn": "first_officer",
	"res://scenes/ui/flight_panel.tscn": "flight",
	"res://scenes/ui/operations_panel.tscn": "operations",
	"res://scenes/ui/relay_panel.tscn": "relay",
	"res://scenes/ui/weapons_panel.tscn": "weapons",
}

var _failures: PackedStringArray = []


func _ready() -> void:
	# Keep the test deterministic even when a real server is running: the
	# harness feeds its own spec state, not the live broadcast.
	NetworkClient.disconnect_from_server()
	await get_tree().process_frame

	GameState.client_role = "engineer"
	GameState.apply_state_update(_spec_state())
	await get_tree().process_frame

	for path in SCENES:
		await _check_scene(path)

	if _failures.is_empty():
		print("SMOKE TEST PASS: %d scenes" % SCENES.size())
		get_tree().quit(0)
	else:
		print("SMOKE TEST FAIL: %d problem(s)" % _failures.size())
		for failure in _failures:
			print("  - ", failure)
		get_tree().quit(1)


func _check_scene(path: String) -> void:
	GameState.client_role = SCENE_ROLES.get(path, GameState.client_role)
	if not ResourceLoader.exists(path):
		_failures.append("%s: missing" % path)
		return
	var packed := load(path) as PackedScene
	if packed == null:
		_failures.append("%s: failed to load" % path)
		return

	var instance := packed.instantiate()
	if instance == null:
		_failures.append("%s: failed to instantiate" % path)
		return

	add_child(instance)
	# Two frames: one for _ready, one for the first _process pass.
	await get_tree().process_frame
	await get_tree().process_frame

	if path == "res://scenes/ui/engineer_panel.tscn":
		_check_engineer(instance)

	instance.queue_free()
	await get_tree().process_frame


# Selecting a damaged section must arm the repair and fire controls.
func _check_engineer(instance: Node) -> void:
	var bow := instance.get_node_or_null("%BowSection") as Button
	var repair := instance.get_node_or_null("%RepairBtn") as Button
	var extinguish := instance.get_node_or_null("%ExtinguishBtn") as Button
	if bow == null or repair == null or extinguish == null:
		_failures.append("engineer: missing section or repair controls")
		return
	bow.emit_signal("pressed")
	if repair.disabled:
		_failures.append("engineer: repair stays disabled after selecting a damaged section")
	if extinguish.disabled:
		_failures.append("engineer: extinguish stays disabled with a fire in the section")


func _spec_state() -> Dictionary:
	return {
		"type": "state_update",
		"time": 1234.5,
		"paused": false,
		"alert_level": "red",
		"mission": {
			"id": "smoke",
			"name": "Smoke Test",
			"objectives": [
				{"id": "load", "description": "Load every scene", "complete": false},
				{"id": "feed", "description": "Feed a spec state", "complete": true},
			],
		},
		"ships": [_spec_ship("player_1", true, "USS Endeavour"), _spec_ship("raider_1", false, "Raider")],
		"projectiles": [{
			"id": "proj_1", "type": "torpedo",
			"position": {"x": 0, "y": 0, "z": 100},
			"velocity": {"x": 0, "y": 0, "z": 50},
			"owner_id": "player_1", "target_id": "raider_1",
		}],
		"objects": [{
			"id": "station_1", "type": "station", "name": "Starbase 1",
			"category": "station", "visual": "station", "system_id": "sol",
			"color": "#88aaff", "radius": 200,
			"position": {"x": 200, "y": 0, "z": 0},
			"data": {},
		}],
		"universe": {"active_system": "sol", "systems": [], "links": []},
		"system": {
			"id": "sol", "name": "Sol",
			"star": {"id": "sol_star", "name": "Sol", "class": "star_g", "visual": "star",
				"color": "#fff3d6", "radius": 1000, "position": {"x": 0, "y": 0, "z": 0}, "light_energy": 1.4},
		},
		"transit": null,
		"snapshots": [],
		"snapshot_count": 0,
		"missions": ["smoke"],
		"active_mission": "smoke",
		"mission_status": "active",
		"orders": ["Hold the line"],
		"waypoints": [{"id": "wp_1", "name": "Alpha", "x": 1000, "y": 0, "z": 0}],
		"repair_teams": [
			{"name": "Alpha Team", "status": "deployed", "location": "forward"},
			{"name": "Beta Team", "status": "standing_by", "location": ""},
			{"name": "Gamma Team", "status": "standing_by", "location": ""},
		],
		"probes": 3,
		"communications_log": ["TX IDENTIFY @ 500.0 MHz"],
		"inbound_comms": [{
			"id": "comm_1", "from": "aurora", "kind": "distress", "priority": 3,
			"body": "We are losing pressure.", "frequency": 121.5,
			"arrived": 1200.0, "expires": 1320.0,
			"options": [
				{"id": "hail", "label": "HAIL"},
				{"id": "request_dock", "label": "REQUEST DOCK"},
			],
			"answered": false,
		}],
		"docking_clearance": ["station_1"],
		"log_entries": ["XO watch entry"],
		"autopilot": false,
		"ship_classes": [{"id": "player_cruiser", "name": "Player Cruiser"}],
		"object_classes": [{"id": "station", "name": "Station", "category": "station", "visual": "station"}],
		"factions": [
			{"id": "player", "name": "Player", "color": "#44aaff", "friendly_to": [], "hostile_to": ["hostile"]},
			{"id": "hostile", "name": "Hostile", "color": "#ff4444", "friendly_to": [], "hostile_to": ["player"]},
		],
	}


func _spec_ship(id: String, is_player: bool, display_name: String) -> Dictionary:
	return {
		"id": id,
		"name": display_name,
		"faction": "player" if is_player else "hostile",
		"is_player": is_player,
		"class": "player_cruiser",
		"position": {"x": 0, "y": 0, "z": 0},
		"velocity": {"x": 0, "y": 0, "z": 0},
		"rotation": {"x": 0, "y": 0, "z": 0, "w": 1},
		"hull_integrity": 900.0, "max_hull": 1000.0,
		"shields": 400.0, "max_shields": 500.0, "shields_enabled": true,
		"shield_facings": {"fore": 250.0, "aft": 250.0, "port": 250.0, "starboard": 250.0},
		"shield_frequency": 50.0,
		"power_available": 150.0, "power_total": 600.0,
		"power_generation": 500.0, "power_consumption": 350.0,
		"power_breakers": {
			"reactor": true, "engines": true, "shields": true, "weapons": true,
			"sensors": true, "comms": true, "life_support": true, "navigation": true,
		},
		"station_online": {
			"engineer": true, "flight": true, "weapons": true, "captain": true,
			"communications": true, "operations": true, "relay": true, "first_officer": true,
		},
		"power_circuits": {
			"main_engine_1": _spec_circuit(150.0),
			"maneuvering_thrust_port": _spec_circuit(30.0),
			"maneuvering_thrust_starboard": _spec_circuit(30.0),
			"phaser_array_1": _spec_circuit(50.0),
			"torpedo_bay_1": _spec_circuit(20.0),
			"sensors": _spec_circuit(30.0),
			"comms": _spec_circuit(20.0),
			"shields_forward": _spec_circuit(25.0),
			"station_engineer": _spec_circuit(12.0, true),
		},
		"power_brownout": 0.9, "power_nominal": 600.0,
		"overclock_cap": 1.5, "thermal_shutdown": 100.0, "thermal_restart": 60.0,
		"battery_charge": 80.0, "battery_capacity": 200.0,
		"reactor_health": 100.0,
		"coolant_reserve": 500.0, "coolant_pump_capacity": 12.0,
		"stores": {"capacity": 1000, "coolant": 500, "spare_parts": 60, "munitions": 60, "provisions": 40},
		"engines": [{
			"engine_id": "main_engine_1", "kind": "main", "health": 100.0, "enabled": true,
			"thrust": {"x": 0, "y": 0, "z": 50},
		}],
		"weapons": {
			"torpedo_bays": [{
				"bay_id": 1, "id": "torpedo_bay_1", "armed": false, "loaded": true,
				"ammo": 10, "max_ammo": 20, "cooldown": 0.0, "target_id": "raider_1", "range": 5000.0,
			}],
			"phaser_arrays": [{
				"array_id": "phaser_array_1", "id": "phaser_array_1",
				"facing": {"x": 0, "y": 0, "z": 1}, "health": 100.0, "cooldown": 0.0,
				"power_level": 100.0, "enabled": true, "range": 2000.0, "cooldown_time": 2.0,
			}],
		},
		"damage_sections": {
			"forward": _spec_section(90.0, 1, 0),
			"aft": _spec_section(100.0, 0, 0),
			"port": _spec_section(100.0, 0, 1),
			"starboard": _spec_section(100.0, 0, 0),
			"dorsal": _spec_section(80.0, 0, 0),
			"ventral": _spec_section(100.0, 0, 0),
		},
		"life_support": {"oxygen_level": 95.0, "temperature": 21.0, "gravity": 1.0, "enabled": true},
		"crew": {
			"engineer": {"health": 100.0, "stress": 0.0, "available": true},
			"flight": {"health": 80.0, "stress": 0.2, "available": true},
			"weapons": {"health": 0.0, "stress": 1.0, "available": false},
			"captain": {"health": 100.0, "stress": 0.1, "available": true},
			"comms": {"health": 100.0, "stress": 0.0, "available": true},
			"operations": {"health": 100.0, "stress": 0.0, "available": true},
			"relay": {"health": 100.0, "stress": 0.0, "available": true},
			"first_officer": {"health": 100.0, "stress": 0.0, "available": true},
		},
		"sensors": {
			"health": 100.0, "enabled": true,
			"scan_active": true, "scan_target": "raider_1", "scan_progress": 0.5, "mode": "active",
		},
		"communications": {
			"health": 100.0, "enabled": true,
			"hailing": false, "hail_target": "", "frequency": 500.0,
		},
		"transporter": {"active": false, "emergency": false},
		"self_destruct_remaining": 0.0,
		"docked": false,
		"docking_target": "",
		"target_id": "raider_1",
		"alert_level": "red",
	}


func _spec_circuit(base_draw: float, is_room: bool = false) -> Dictionary:
	return {
		"enabled": true, "kind": "device" if not is_room else "room", "tier": 1,
		"power_level": 100.0, "overclock": false, "coolant_flow": 0.0,
		"temperature": 20.0, "locked_out": false, "load": base_draw,
		"derate": 1.0, "base_draw": base_draw, "is_room": is_room,
	}


func _spec_section(health: float, fires: int, breaches: int) -> Dictionary:
	return {"health": health, "max_health": 100.0, "fires": fires, "breaches": breaches, "crew_trapped": 0}
