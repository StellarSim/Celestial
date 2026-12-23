extends StationPanel
## Engineer station: the power circuit board, damage control, cargo and teams.
## Every number is server state; this panel only sends actions.

const TIER_RANK := {"critical": 0, "essential": 1, "major": 2, "minor": 3, "incidental": 4}
const LOAD_AMOUNT := 25.0
const TIER_TITLES := ["SHIP SYSTEMS", "EQUIPMENT GROUPS", "ROOM CIRCUITS"]

@onready var generation_value: Label = %GenerationValue
@onready var consumption_value: Label = %ConsumptionValue
@onready var available_value: Label = %AvailableValue
@onready var brownout_value: Label = %BrownoutValue
@onready var coolant_value: Label = %CoolantValue
@onready var reactor_heat_value: Label = %ReactorHeatValue
@onready var brownout_bar: ProgressBar = %BrownoutBar

@onready var circuit_board: VBoxContainer = %CircuitBoard

@onready var section_buttons: Dictionary = {
	"forward": %BowSection,
	"aft": %SternSection,
	"port": %PortSection,
	"starboard": %StarboardSection,
	"dorsal": %DorsalSection,
	"ventral": %VentralSection,
}
@onready var repair_btn: Button = %RepairBtn
@onready var seal_breach_btn: Button = %SealBreachBtn
@onready var extinguish_btn: Button = %ExtinguishBtn
@onready var repair_reason: Label = %RepairReason
@onready var damage_log: ItemList = %LogList

@onready var stores_label: Label = %StoresLabel
@onready var cargo_hint: Label = %CargoHint
@onready var load_buttons: Dictionary = {
	"coolant": %LoadCoolant,
	"spare_parts": %LoadSpares,
	"munitions": %LoadMunitions,
	"provisions": %LoadProvisions,
}
@onready var team_rows: VBoxContainer = %TeamRows

var _selected_section: String = ""
var _circuit_rows: Dictionary = {}
var _board_signature: String = ""
var _team_controls: Array[Dictionary] = []


func _ready() -> void:
	super._ready()
	_build_team_rows()
	_connect_signals()


func _process(_delta: float) -> void:
	_update_display()


func _connect_signals() -> void:
	for section in section_buttons:
		var button: Button = section_buttons[section]
		# Toggle so the selected section reads as selected.
		button.toggle_mode = true
		button.pressed.connect(_select_section.bind(section))

	repair_btn.pressed.connect(_on_repair_pressed)
	seal_breach_btn.pressed.connect(_on_seal_breach_pressed)
	extinguish_btn.pressed.connect(_on_extinguish_pressed)

	for resource in load_buttons:
		load_buttons[resource].pressed.connect(_on_load_pressed.bind(resource))

	NetworkClient.action_feedback.connect(_on_action_feedback)


# The engine's answer for a control lands in the local damage log as well as
# the station bottom bar, so the Engineer sees it next to the button.
func _on_action_feedback(action: String, ok: bool, message: String) -> void:
	if not action in ["repair", "extinguish", "seal_breach", "restart", "deploy_team", "recall_team", "load"]:
		return
	if ok:
		_add_log_entry("%s: OK" % action.to_upper())
	else:
		_add_log_entry("%s: %s" % [action.to_upper(), message.to_upper()])


func _update_display() -> void:
	var ship := GameState.get_player_ship()
	if ship == null:
		return

	_update_summary(ship)
	_update_circuits(ship)
	# Start on the worst section so the repair controls are usable at once.
	if _selected_section.is_empty() and not ship.damage_sections.is_empty():
		_select_section(_worst_section())
	_update_damage_sections(ship)
	_update_repair_buttons(ship)
	_update_cargo(ship)
	_update_teams()


# ---------------------------------------------------------------------------
# Summary
# ---------------------------------------------------------------------------

func _reactor_temperature(ship: GameState.ShipState) -> float:
	if ship.power_circuits.has("reactor"):
		return float(ship.power_circuits["reactor"].get("temperature", 0.0))
	return 0.0


func _update_summary(ship: GameState.ShipState) -> void:
	generation_value.text = "%.0f MW" % ship.power_generation
	consumption_value.text = "%.0f MW" % ship.power_consumption
	available_value.text = "%.0f MW" % ship.power_available
	brownout_value.text = "%d%%" % int(round(ship.power_brownout * 100.0))
	coolant_value.text = "%.0f" % ship.coolant_reserve

	var reactor_temp := _reactor_temperature(ship)
	reactor_heat_value.text = "%.0f" % reactor_temp

	var ratio := 0.0
	if ship.power_generation > 0.0:
		ratio = clampf(ship.power_available / ship.power_generation, 0.0, 1.0)
	available_value.add_theme_color_override("font_color", Colors.get_power_color(ratio))

	brownout_bar.value = ship.power_brownout * 100.0
	brownout_bar.modulate = Colors.get_power_color(ship.power_brownout)

	var heat_color := Colors.STATUS_ONLINE
	if reactor_temp >= ship.thermal_shutdown:
		heat_color = Colors.ALERT_RED
	elif reactor_temp >= ship.thermal_restart:
		heat_color = Colors.ALERT_ORANGE
	reactor_heat_value.add_theme_color_override("font_color", heat_color)

	consumption_value.add_theme_color_override(
		"font_color",
		Colors.ALERT_RED if ship.power_consumption > ship.power_generation else Colors.STATUS_ONLINE
	)


# ---------------------------------------------------------------------------
# Circuit board
# ---------------------------------------------------------------------------

func _circuit_signature(ship: GameState.ShipState) -> String:
	var ids: Array = ship.power_circuits.keys()
	ids.sort()
	var parts := PackedStringArray()
	for id in ids:
		var circuit: Dictionary = ship.power_circuits[id]
		parts.append("%s:%s:%s" % [id, circuit.get("kind", ""), circuit.get("is_room", false)])

	var masters: Array = ship.power_breakers.keys()
	masters.sort()
	var master_parts := PackedStringArray()
	for id in masters:
		master_parts.append(str(id))
	parts.append("masters:" + ",".join(master_parts))
	return "|".join(parts)


func _update_circuits(ship: GameState.ShipState) -> void:
	var signature := _circuit_signature(ship)
	if signature != _board_signature:
		_board_signature = signature
		_rebuild_board(ship)

	for id in _circuit_rows:
		_refresh_circuit_row(id, ship.power_circuits.get(id, {}), ship)


func _circuits_by_group(ship: GameState.ShipState) -> Dictionary:
	var groups := {"SHIP SYSTEMS": [], "EQUIPMENT GROUPS": [], "ROOM CIRCUITS": []}
	var ids: Array = ship.power_circuits.keys()
	# The server sends the master breaker names; the class may have no device
	# circuit of that name, but the switch must still exist.
	var masters: Array = ship.power_breakers.keys()
	for id in masters:
		if not ids.has(id):
			ids.append(id)

	for id in ids:
		var circuit: Dictionary = ship.power_circuits.get(id, {})
		var group := "EQUIPMENT GROUPS"
		if id in masters:
			group = "SHIP SYSTEMS"
		elif bool(circuit.get("is_room", false)):
			group = "ROOM CIRCUITS"
		groups[group].append(id)

	for group in groups:
		groups[group].sort_custom(func(a, b):
			var ra: int = TIER_RANK.get(str(ship.power_circuits.get(a, {}).get("tier", "")), 9)
			var rb: int = TIER_RANK.get(str(ship.power_circuits.get(b, {}).get("tier", "")), 9)
			if ra != rb:
				return ra < rb
			return a < b
		)
	return groups


func _rebuild_board(ship: GameState.ShipState) -> void:
	for child in circuit_board.get_children():
		circuit_board.remove_child(child)
		child.queue_free()
	_circuit_rows.clear()

	var groups := _circuits_by_group(ship)
	for title in TIER_TITLES:
		var ids: Array = groups[title]
		if ids.is_empty():
			continue
		var header := Label.new()
		header.text = title
		header.add_theme_color_override("font_color", Colors.PRIMARY)
		header.add_theme_font_size_override("font_size", 14)
		circuit_board.add_child(header)
		for id in ids:
			_add_circuit_row(id, ship.power_circuits.get(id, {}))


func _circuit_label(id: String) -> String:
	return id.replace("_", " ").to_upper()


func _add_circuit_row(id: String, circuit: Dictionary) -> void:
	var row := HBoxContainer.new()
	row.add_theme_constant_override("separation", 6)

	var name_label := Label.new()
	name_label.text = _circuit_label(id)
	name_label.custom_minimum_size.x = 150
	name_label.clip_text = true
	row.add_child(name_label)

	var toggle := Button.new()
	toggle.toggle_mode = true
	toggle.text = "ON"
	toggle.custom_minimum_size.x = 52
	toggle.toggled.connect(_on_breaker_toggled.bind(id))
	row.add_child(toggle)

	var refs := {"toggle": toggle}

	if str(circuit.get("kind", "rocker")) == "card":
		var pwr := HSlider.new()
		pwr.min_value = 0.0
		pwr.max_value = 100.0
		pwr.step = 5.0
		pwr.custom_minimum_size.x = 90
		pwr.size_flags_horizontal = Control.SIZE_EXPAND_FILL
		pwr.value_changed.connect(_on_power_level_changed.bind(id))
		row.add_child(pwr)
		refs["pwr"] = pwr

		var pwr_label := Label.new()
		pwr_label.custom_minimum_size.x = 44
		pwr_label.horizontal_alignment = HORIZONTAL_ALIGNMENT_RIGHT
		row.add_child(pwr_label)
		refs["pwr_label"] = pwr_label

		var ovr := CheckButton.new()
		ovr.text = "OVR"
		ovr.toggled.connect(_on_overclock_toggled.bind(id))
		row.add_child(ovr)
		refs["ovr"] = ovr

		var clnt := HSlider.new()
		clnt.min_value = 0.0
		clnt.max_value = 100.0
		clnt.step = 5.0
		clnt.custom_minimum_size.x = 90
		clnt.size_flags_horizontal = Control.SIZE_EXPAND_FILL
		clnt.value_changed.connect(_on_coolant_changed.bind(id))
		row.add_child(clnt)
		refs["clnt"] = clnt

		var clnt_label := Label.new()
		clnt_label.custom_minimum_size.x = 44
		clnt_label.horizontal_alignment = HORIZONTAL_ALIGNMENT_RIGHT
		row.add_child(clnt_label)
		refs["clnt_label"] = clnt_label

		var heat := ProgressBar.new()
		heat.max_value = 100.0
		heat.show_percentage = false
		heat.custom_minimum_size.x = 90
		heat.size_flags_horizontal = Control.SIZE_EXPAND_FILL
		row.add_child(heat)
		refs["heat"] = heat

		var temp_label := Label.new()
		temp_label.custom_minimum_size.x = 44
		temp_label.horizontal_alignment = HORIZONTAL_ALIGNMENT_RIGHT
		row.add_child(temp_label)
		refs["temp_label"] = temp_label

		var restart := Button.new()
		restart.text = "RESTART"
		restart.visible = false
		restart.pressed.connect(_on_restart_pressed.bind(id))
		row.add_child(restart)
		refs["restart"] = restart

	circuit_board.add_child(row)
	_circuit_rows[id] = refs


func _refresh_circuit_row(id: String, circuit: Dictionary, ship: GameState.ShipState) -> void:
	var row: Dictionary = _circuit_rows[id]
	var enabled := bool(circuit.get("enabled", ship.power_breakers.get(id, true)))
	var toggle: Button = row.toggle
	toggle.set_pressed_no_signal(enabled)
	toggle.text = "ON" if enabled else "OFF"
	toggle.add_theme_color_override("font_color", Colors.STATUS_ONLINE if enabled else Colors.STATUS_OFFLINE)

	if not row.has("pwr"):
		return

	var pwr := float(circuit.get("power_level", 100.0))
	var overclock := bool(circuit.get("overclock", false))
	var pwr_slider: HSlider = row.pwr
	pwr_slider.max_value = 100.0 * (ship.overclock_cap if overclock else 1.0)
	pwr_slider.set_value_no_signal(pwr)
	row.pwr_label.text = "%.0f%%" % pwr
	row.ovr.set_pressed_no_signal(overclock)

	var clnt := float(circuit.get("coolant_flow", 0.0))
	row.clnt.set_value_no_signal(clnt)
	row.clnt_label.text = "%.0f%%" % clnt

	var temperature := float(circuit.get("temperature", 0.0))
	var locked := bool(circuit.get("locked_out", false))
	var heat: ProgressBar = row.heat
	heat.max_value = maxf(ship.thermal_shutdown, 1.0)
	heat.value = temperature
	var heat_color := Colors.STATUS_ONLINE
	if temperature >= ship.thermal_shutdown:
		heat_color = Colors.ALERT_RED
	elif temperature >= ship.thermal_restart:
		heat_color = Colors.ALERT_ORANGE
	heat.modulate = heat_color
	row.temp_label.text = "%.0f" % temperature
	row.temp_label.add_theme_color_override("font_color", heat_color)

	var restart: Button = row.restart
	restart.visible = locked
	restart.tooltip_text = ""
	if locked and temperature > ship.thermal_restart:
		restart.tooltip_text = "Restart is rejected above %.0f heat" % ship.thermal_restart


func _on_breaker_toggled(enabled: bool, id: String) -> void:
	NetworkClient.send_action("power", "toggle_breaker", {"breaker": id, "enabled": enabled})


func _on_power_level_changed(level: float, id: String) -> void:
	NetworkClient.send_action("power", "set_level", {"breaker": id, "level": level})


func _on_overclock_toggled(enabled: bool, id: String) -> void:
	NetworkClient.send_action("power", "set_overclock", {"breaker": id, "enabled": enabled})


func _on_coolant_changed(flow: float, id: String) -> void:
	NetworkClient.send_action("power", "set_coolant", {"breaker": id, "flow": flow})


func _on_restart_pressed(id: String) -> void:
	NetworkClient.send_action("power", "restart", {"breaker": id})


# ---------------------------------------------------------------------------
# Damage control
# ---------------------------------------------------------------------------

func _update_damage_sections(ship: GameState.ShipState) -> void:
	for section in section_buttons:
		_update_section_button(section_buttons[section], section.to_upper(), ship.damage_sections.get(section))


func _update_section_button(button: Button, name: String, section) -> void:
	var percent := 0.0
	var fires := 0
	var breaches := 0
	if section != null:
		percent = section.percent()
		fires = section.fires
		breaches = section.breaches

	var status_text := "%s\n%.0f%%" % [name, percent]
	if fires > 0:
		status_text += "\nFIRE %d" % fires
	if breaches > 0:
		status_text += "\nBREACH %d" % breaches
	button.text = status_text

	var color := Colors.get_damage_section_color(percent / 100.0)
	var style := StyleBoxFlat.new()
	style.bg_color = Color(color.r * 0.3, color.g * 0.3, color.b * 0.3, 0.8)
	style.border_color = color
	style.set_border_width_all(2)
	style.set_corner_radius_all(4)
	button.add_theme_stylebox_override("normal", style)

	var pressed := StyleBoxFlat.new()
	pressed.bg_color = Color(color.r * 0.55, color.g * 0.55, color.b * 0.55, 0.95)
	pressed.border_color = Color.WHITE
	pressed.set_border_width_all(3)
	pressed.set_corner_radius_all(4)
	button.add_theme_stylebox_override("pressed", pressed)


func _spare_parts(ship: GameState.ShipState) -> float:
	return float(ship.stores.get("spare_parts", 0.0))


func _update_repair_buttons(ship: GameState.ShipState) -> void:
	repair_btn.disabled = true
	seal_breach_btn.disabled = true
	extinguish_btn.disabled = true
	repair_reason.text = ""

	if _selected_section.is_empty() or not ship.damage_sections.has(_selected_section):
		repair_reason.text = "SELECT A SECTION"
		repair_reason.add_theme_color_override("font_color", Colors.ALERT_YELLOW)
		return

	var section = ship.damage_sections[_selected_section]
	var parts := _spare_parts(ship)
	var label := _selected_section.to_upper()

	if parts <= 0.0:
		repair_reason.text = "%s: NO SPARE PARTS - DOCK TO RESUPPLY" % label
		repair_reason.add_theme_color_override("font_color", Colors.ALERT_RED)
	elif section.percent() >= 100.0:
		repair_reason.text = "%s: INTACT" % label
		repair_reason.add_theme_color_override("font_color", Colors.STATUS_ONLINE)
	else:
		repair_btn.disabled = false
		repair_reason.text = "%s: %.0f%% - %.0f SPARES" % [label, section.percent(), parts]
		repair_reason.add_theme_color_override("font_color", Colors.ALERT_YELLOW)

	seal_breach_btn.disabled = section.breaches <= 0
	extinguish_btn.disabled = section.fires <= 0


func _select_section(section: String) -> void:
	_selected_section = section
	for id in section_buttons:
		section_buttons[id].button_pressed = id == section
	var ship := GameState.get_player_ship()
	if ship != null:
		_update_repair_buttons(ship)


func _on_repair_pressed() -> void:
	if _selected_section.is_empty():
		return
	NetworkClient.send_action("damage", "repair", {"section": _selected_section})
	_add_log_entry("Initiating repairs on %s section" % _selected_section.to_upper())


func _on_seal_breach_pressed() -> void:
	if _selected_section.is_empty():
		return
	NetworkClient.send_action("damage", "seal_breach", {"section": _selected_section})
	_add_log_entry("Sealing breach in %s section" % _selected_section.to_upper())


func _on_extinguish_pressed() -> void:
	if _selected_section.is_empty():
		return
	NetworkClient.send_action("damage", "extinguish", {"section": _selected_section})
	_add_log_entry("Extinguishing fire in %s section" % _selected_section.to_upper())


func _add_log_entry(message: String) -> void:
	var time_str := Time.get_time_string_from_system()
	damage_log.add_item("[%s] %s" % [time_str, message])
	if damage_log.item_count > 0:
		damage_log.ensure_current_is_visible()
	while damage_log.item_count > 50:
		damage_log.remove_item(0)


# ---------------------------------------------------------------------------
# Cargo and repair teams
# ---------------------------------------------------------------------------

func _update_cargo(ship: GameState.ShipState) -> void:
	var stores: Dictionary = ship.stores
	var capacity := float(stores.get("capacity", 0.0))
	var coolant := float(stores.get("coolant", 0.0))
	var spares := float(stores.get("spare_parts", 0.0))
	var munitions := float(stores.get("munitions", 0.0))
	var provisions := float(stores.get("provisions", 0.0))
	var used := coolant + spares + munitions + provisions

	stores_label.text = "POOL %.0f/%.0f   CLNT %.0f   SPR %.0f   MUN %.0f   PROV %.0f" % [
		used, capacity, coolant, spares, munitions, provisions
	]

	cargo_hint.text = "" if ship.docked else "DOCK TO RESUPPLY"
	for resource in load_buttons:
		load_buttons[resource].disabled = not ship.docked


func _on_load_pressed(resource: String) -> void:
	NetworkClient.send_action("cargo", "load", {"resource": resource, "amount": LOAD_AMOUNT})


func _build_team_rows() -> void:
	for i in range(3):
		var row := HBoxContainer.new()
		row.add_theme_constant_override("separation", 6)

		var name_label := Label.new()
		name_label.custom_minimum_size.x = 110
		row.add_child(name_label)

		var status_label := Label.new()
		status_label.size_flags_horizontal = Control.SIZE_EXPAND_FILL
		row.add_child(status_label)

		var button := Button.new()
		button.text = "DEPLOY"
		button.pressed.connect(_on_team_pressed.bind(i))
		row.add_child(button)

		team_rows.add_child(row)
		_team_controls.append({"name": name_label, "status": status_label, "button": button})


func _update_teams() -> void:
	for i in range(_team_controls.size()):
		var row: Dictionary = _team_controls[i]
		if i >= GameState.repair_teams.size():
			row.name.text = "Team %d" % (i + 1)
			row.status.text = "NO DATA"
			row.status.add_theme_color_override("font_color", Colors.STATUS_OFFLINE)
			row.button.disabled = true
			continue

		var team: Dictionary = GameState.repair_teams[i]
		var status := str(team.get("status", "standing_by"))
		var location := str(team.get("location", ""))
		row.name.text = str(team.get("name", "Team %d" % (i + 1)))
		row.button.disabled = false

		if status == "deployed":
			row.status.text = ("DEPLOYED: %s" % location.to_upper()) if not location.is_empty() else "DEPLOYED"
			row.status.add_theme_color_override("font_color", Colors.ALERT_YELLOW)
			row.button.text = "RECALL"
		else:
			row.status.text = "STANDING BY"
			row.status.add_theme_color_override("font_color", Colors.STATUS_ONLINE)
			row.button.text = "DEPLOY"


func _on_team_pressed(index: int) -> void:
	if index >= GameState.repair_teams.size():
		return
	var team: Dictionary = GameState.repair_teams[index]
	if str(team.get("status", "")) == "deployed":
		NetworkClient.send_action("repair", "recall_team", {"team": index})
		return

	var section := _selected_section
	if section.is_empty():
		section = _worst_section()
	if section.is_empty():
		return
	NetworkClient.send_action("repair", "deploy_team", {"team": index, "section": section})


func _worst_section() -> String:
	var ship := GameState.get_player_ship()
	if ship == null:
		return ""
	var worst := ""
	var worst_health := INF
	for section in ship.damage_sections:
		var health: float = ship.damage_sections[section].percent()
		if health < worst_health:
			worst_health = health
			worst = section
	return worst
