extends StationPanel
## First Officer panel - crew management, status overview, and captain's log.
## Every reading here comes from server state; the panel never simulates crew
## or teams locally.

@onready var total_crew: Label = %TotalValue
@onready var active_crew: Label = %ActiveValue
@onready var injured_crew: Label = %InjuredValue
@onready var casualties: Label = %CasualtiesValue
@onready var department_list: ItemList = %DepartmentList

@onready var team_list: VBoxContainer = %TeamList

@onready var overall_status: Label = %OverallStatus
@onready var hull_value: Label = %HullValue
@onready var shields_value: Label = %ShieldsValue
@onready var power_value: Label = %PowerValue
@onready var ammo_value: Label = %AmmoValue

@onready var damage_list: ItemList = %DamageList
@onready var log_text: RichTextLabel = %LogText
@onready var add_entry_btn: Button = %AddEntry


func _ready() -> void:
	super._ready()
	_setup_repair_teams()
	_connect_signals()


func _process(_delta: float) -> void:
	_update_display()


func _setup_repair_teams() -> void:
	for i in range(team_list.get_child_count()):
		var team_row := team_list.get_child(i) as HBoxContainer
		var deploy_btn := team_row.get_child(2) as Button
		deploy_btn.pressed.connect(_on_deploy_team.bind(i))


func _connect_signals() -> void:
	add_entry_btn.pressed.connect(_on_add_log_entry)


func _update_display() -> void:
	var ship := GameState.get_player_ship()
	if ship == null:
		return

	_update_crew_status(ship)
	_update_departments(ship)
	_update_repair_teams()
	_update_ship_status(ship)
	_update_damage_report(ship)
	_update_log()


func _update_crew_status(ship: GameState.ShipState) -> void:
	var total := ship.crew.size()
	var active := 0
	var injured := 0
	var dead := 0

	for role in ship.crew:
		var member: GameState.CrewMemberState = ship.crew[role]
		if member.health <= 0.0:
			dead += 1
		elif member.health < 100.0 or not member.available:
			injured += 1
		else:
			active += 1

	total_crew.text = str(total)
	active_crew.text = str(active)
	injured_crew.text = str(injured)
	injured_crew.add_theme_color_override("font_color", Colors.ALERT_YELLOW if injured > 0 else Colors.TEXT_NORMAL)
	casualties.text = str(dead)
	casualties.add_theme_color_override("font_color", Colors.ALERT_RED if dead > 0 else Colors.TEXT_NORMAL)


func _update_departments(ship: GameState.ShipState) -> void:
	department_list.clear()
	for role in ship.crew:
		var member: GameState.CrewMemberState = ship.crew[role]
		var status := "OK" if member.available else "INJURED"
		if member.health <= 0.0:
			status = "CASUALTY"
		var idx := department_list.add_item("%s: %.0f%% (%s)" % [str(role).capitalize(), member.health, status])
		department_list.set_item_custom_fg_color(idx, Colors.get_health_color(member.health / 100.0))


func _update_repair_teams() -> void:
	for i in range(team_list.get_child_count()):
		var row := team_list.get_child(i) as HBoxContainer
		var name_label := row.get_child(0) as Label
		var status_label := row.get_child(1) as Label
		var deploy_btn := row.get_child(2) as Button

		if i >= GameState.repair_teams.size():
			status_label.text = "NO DATA"
			status_label.add_theme_color_override("font_color", Colors.STATUS_OFFLINE)
			deploy_btn.disabled = true
			continue

		var team: Dictionary = GameState.repair_teams[i]
		var status := str(team.get("status", "standing_by"))
		var location := str(team.get("location", ""))
		name_label.text = str(team.get("name", "Team %d" % (i + 1)))
		deploy_btn.disabled = false

		if status == "deployed":
			status_label.text = ("DEPLOYED: %s" % location.to_upper()) if not location.is_empty() else "DEPLOYED"
			status_label.add_theme_color_override("font_color", Colors.ALERT_YELLOW)
			deploy_btn.text = "RECALL"
		else:
			status_label.text = "STANDING BY"
			status_label.add_theme_color_override("font_color", Colors.STATUS_ONLINE)
			deploy_btn.text = "DEPLOY"


func _update_ship_status(ship: GameState.ShipState) -> void:
	var hull: float = (ship.hull_integrity / ship.max_hull * 100.0) if ship.max_hull > 0.0 else 0.0
	var shields: float = (ship.shields / ship.max_shields * 100.0) if ship.max_shields > 0.0 else 0.0
	var power_percent: float = (ship.power_available / ship.power_total * 100.0) if ship.power_total > 0 else 0.0

	if hull < 25 or power_percent < 20:
		overall_status.text = "CRITICAL"
		overall_status.add_theme_color_override("font_color", Colors.ALERT_RED)
	elif hull < 50 or power_percent < 50 or shields < 30:
		overall_status.text = "DAMAGED"
		overall_status.add_theme_color_override("font_color", Colors.ALERT_ORANGE)
	elif hull < 75 or shields < 60:
		overall_status.text = "DEGRADED"
		overall_status.add_theme_color_override("font_color", Colors.ALERT_YELLOW)
	else:
		overall_status.text = "OPERATIONAL"
		overall_status.add_theme_color_override("font_color", Colors.STATUS_ONLINE)

	hull_value.text = "%.0f%%" % hull
	hull_value.add_theme_color_override("font_color", Colors.get_health_color(hull / 100.0))

	shields_value.text = "%.0f%%" % shields
	shields_value.add_theme_color_override("font_color", Colors.get_shield_color(shields / 100.0))

	power_value.text = "%.0f%%" % power_percent
	power_value.add_theme_color_override("font_color", Colors.get_power_color(power_percent / 100.0))

	var torpedo_count := 0
	for bay in ship.weapons.torpedo_bays:
		torpedo_count += int(bay.ammo)

	if torpedo_count > 15:
		ammo_value.text = "FULL"
		ammo_value.add_theme_color_override("font_color", Colors.STATUS_ONLINE)
	elif torpedo_count > 5:
		ammo_value.text = "LOW (%d)" % torpedo_count
		ammo_value.add_theme_color_override("font_color", Colors.ALERT_YELLOW)
	else:
		ammo_value.text = "CRITICAL (%d)" % torpedo_count
		ammo_value.add_theme_color_override("font_color", Colors.ALERT_RED)


func _update_damage_report(ship: GameState.ShipState) -> void:
	damage_list.clear()

	for section_name in ship.damage_sections:
		var section = ship.damage_sections[section_name]

		if section.percent() < 100.0:
			var idx := damage_list.add_item("%s: %.0f%% integrity" % [section_name.capitalize(), section.percent()])
			damage_list.set_item_custom_fg_color(idx, Colors.get_health_color(section.percent() / 100.0))

		if section.fires > 0:
			var idx := damage_list.add_item("  FIRE: %d fire(s) in %s" % [section.fires, section_name.capitalize()])
			damage_list.set_item_custom_fg_color(idx, Colors.ALERT_RED)

		if section.breaches > 0:
			var idx := damage_list.add_item("  BREACH: %d breach(es) in %s" % [section.breaches, section_name.capitalize()])
			damage_list.set_item_custom_fg_color(idx, Colors.ALERT_ORANGE)

	if damage_list.item_count == 0:
		damage_list.add_item("No damage to report")


func _update_log() -> void:
	var lines := PackedStringArray()
	for entry in GameState.log_entries:
		lines.append(str(entry))
	log_text.text = "\n\n".join(lines)


func _on_deploy_team(team_idx: int) -> void:
	if team_idx >= GameState.repair_teams.size():
		return

	var team: Dictionary = GameState.repair_teams[team_idx]
	if str(team.get("status", "")) == "deployed":
		NetworkClient.send_action("crew", "recall_team", {"team": team_idx})
		return

	var ship := GameState.get_player_ship()
	if ship == null:
		return

	# Send the team where the damage is worst; the server owns the result.
	var worst_section := ""
	var worst_health := INF
	for section_name in ship.damage_sections:
		var section = ship.damage_sections[section_name]
		if section.health < worst_health:
			worst_health = section.health
			worst_section = section_name

	if worst_section.is_empty():
		return
	NetworkClient.send_action("crew", "deploy_team", {
		"team": team_idx,
		"section": worst_section
	})


func _on_add_log_entry() -> void:
	NetworkClient.send_action("log", "add_entry", {
		"text": "XO watch entry %s" % Time.get_time_string_from_system()
	})
