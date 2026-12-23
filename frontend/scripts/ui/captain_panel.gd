extends StationPanel
## Captain's panel - ship overview, alerts, mission status, and command.

@onready var ship_name: Label = %ShipName
@onready var hull_bar: ProgressBar = %HullBar
@onready var shields_bar: ProgressBar = %ShieldsBar
@onready var power_bar: ProgressBar = %PowerBar
@onready var crew_value: Label = %CrewValue

@onready var green_alert_btn: Button = %GreenAlert
@onready var yellow_alert_btn: Button = %YellowAlert
@onready var red_alert_btn: Button = %RedAlert
@onready var current_alert: Label = %CurrentAlert

@onready var orders_list: ItemList = %OrdersList
@onready var add_order_btn: Button = %AddOrder
@onready var clear_orders_btn: Button = %ClearOrders

@onready var mission_name: Label = %MissionName
@onready var objective_list: ItemList = %ObjectiveList

@onready var comm_log: RichTextLabel = %CommLog
@onready var inbound_list: ItemList = %InboundList
@onready var hail_btn: Button = %HailBtn
@onready var broadcast_btn: Button = %BroadcastBtn

@onready var self_destruct_btn: Button = %SelfDestructBtn
@onready var abort_btn: Button = %AbortBtn


func _ready() -> void:
	super._ready()
	_setup_alert_styles()
	_connect_signals()


func _process(_delta: float) -> void:
	_update_display()


func _setup_alert_styles() -> void:
	# Style alert buttons with appropriate colors
	_style_button(green_alert_btn, Colors.ALERT_GREEN)
	_style_button(yellow_alert_btn, Colors.ALERT_YELLOW)
	_style_button(red_alert_btn, Colors.ALERT_RED)


func _style_button(btn: Button, color: Color) -> void:
	var style := StyleBoxFlat.new()
	style.bg_color = Color(color.r * 0.3, color.g * 0.3, color.b * 0.3, 0.8)
	style.border_color = color
	style.set_border_width_all(2)
	style.set_corner_radius_all(4)
	btn.add_theme_stylebox_override("normal", style)
	
	var pressed := StyleBoxFlat.new()
	pressed.bg_color = Color(color.r * 0.6, color.g * 0.6, color.b * 0.6, 0.9)
	pressed.border_color = color
	pressed.set_border_width_all(3)
	pressed.set_corner_radius_all(4)
	btn.add_theme_stylebox_override("pressed", pressed)


func _connect_signals() -> void:
	GameState.mission_event.connect(_on_mission_event)
	
	green_alert_btn.pressed.connect(func(): _set_alert("green"))
	yellow_alert_btn.pressed.connect(func(): _set_alert("yellow"))
	red_alert_btn.pressed.connect(func(): _set_alert("red"))
	
	add_order_btn.pressed.connect(_on_add_order)
	clear_orders_btn.pressed.connect(_on_clear_orders)
	
	hail_btn.pressed.connect(_on_hail)
	broadcast_btn.pressed.connect(_on_broadcast)
	
	self_destruct_btn.pressed.connect(_on_self_destruct)
	abort_btn.pressed.connect(_on_abort_self_destruct)


func _update_display() -> void:
	var ship := GameState.get_player_ship()
	if ship == null:
		return
	
	_update_ship_status(ship)
	_update_alert_status()
	_update_mission_status()
	_update_orders()
	_update_inbound()


func _update_ship_status(ship: GameState.ShipState) -> void:
	ship_name.text = ship.name
	
	# Hull and shield readings are absolute on the wire; show percentages.
	var hull_percent := (ship.hull_integrity / ship.max_hull * 100.0) if ship.max_hull > 0.0 else 0.0
	hull_bar.value = hull_percent
	hull_bar.modulate = Colors.get_health_color(hull_percent / 100.0)
	
	var shield_percent := (ship.shields / ship.max_shields * 100.0) if ship.max_shields > 0.0 else 0.0
	shields_bar.value = shield_percent
	shields_bar.modulate = Colors.get_shield_color(shield_percent / 100.0)
	
	# Power
	var power_percent := 0.0
	if ship.power_total > 0:
		power_percent = (ship.power_available / ship.power_total) * 100.0
	power_bar.value = power_percent
	power_bar.modulate = Colors.get_power_color(power_percent / 100.0)
	
	# Crew status (based on damage)
	var damage_total := 0.0
	var section_count := 0
	for section in ship.damage_sections:
		damage_total += 100.0 - ship.damage_sections[section].percent()
		section_count += 1
	
	var avg_damage: float = damage_total / max(section_count, 1)
	if avg_damage < 10:
		crew_value.text = "NOMINAL"
		crew_value.add_theme_color_override("font_color", Colors.STATUS_ONLINE)
	elif avg_damage < 30:
		crew_value.text = "MINOR CASUALTIES"
		crew_value.add_theme_color_override("font_color", Colors.ALERT_YELLOW)
	elif avg_damage < 60:
		crew_value.text = "MODERATE CASUALTIES"
		crew_value.add_theme_color_override("font_color", Colors.ALERT_ORANGE)
	else:
		crew_value.text = "HEAVY CASUALTIES"
		crew_value.add_theme_color_override("font_color", Colors.ALERT_RED)


func _update_alert_status() -> void:
	var alert := GameState.alert_level
	
	match alert:
		"normal":
			current_alert.text = "CONDITION GREEN"
			current_alert.add_theme_color_override("font_color", Colors.ALERT_GREEN)
		"yellow":
			current_alert.text = "CONDITION YELLOW"
			current_alert.add_theme_color_override("font_color", Colors.ALERT_YELLOW)
		"red":
			current_alert.text = "CONDITION RED"
			current_alert.add_theme_color_override("font_color", Colors.ALERT_RED)
		_:
			return
	
	green_alert_btn.button_pressed = alert == "normal"
	yellow_alert_btn.button_pressed = alert == "yellow"
	red_alert_btn.button_pressed = alert == "red"
	
	# The self destruct countdown is owned by the server.
	var ship := GameState.get_player_ship()
	var remaining := ship.self_destruct_remaining if ship else 0.0
	if remaining > 0.0:
		self_destruct_btn.text = "SELF DESTRUCT: %.0f" % remaining
		self_destruct_btn.disabled = true
		abort_btn.disabled = false
	else:
		self_destruct_btn.text = "SELF DESTRUCT"
		self_destruct_btn.disabled = false
		abort_btn.disabled = true


func _update_mission_status() -> void:
	mission_name.text = "Current Mission: %s" % GameState.get_mission_name()
	
	var objectives := GameState.get_mission_objectives()
	objective_list.clear()
	
	for obj in objectives:
		var prefix := "[DONE] " if obj.get("complete", false) else "[TODO] "
		var idx := objective_list.add_item(prefix + obj.get("description", "Unknown objective"))

		if obj.get("complete", false):
			objective_list.set_item_custom_fg_color(idx, Colors.ALERT_GREEN)
		elif obj.get("failed", false):
			objective_list.set_item_custom_fg_color(idx, Colors.ALERT_RED)


func _set_alert(level: String) -> void:
	NetworkClient.send_action("alert", "set_level", {"level": level})
	_add_comm_log("CAPTAIN", "Set ship to %s alert" % level.to_upper())


func _update_orders() -> void:
	orders_list.clear()
	for order in GameState.orders:
		orders_list.add_item(str(order))


# The inbound queue is server state; the Captain reads it, Comms answers it.
func _update_inbound() -> void:
	inbound_list.clear()
	for comm in GameState.inbound_comms:
		var priority := int(comm.get("priority", 0))
		var answered := bool(comm.get("answered", false))
		var label := "[P%d] %s - %s" % [
			priority,
			str(comm.get("from", "UNKNOWN")),
			str(comm.get("kind", "hail")).to_upper()
		]
		if answered:
			label += " (ANSWERED)"
		else:
			var remaining := maxf(float(comm.get("expires", 0.0)) - GameState.simulation_time, 0.0)
			label += " - %.0fs" % remaining
			var replies := PackedStringArray()
			for opt in comm.get("options", []):
				replies.append(str(opt.get("label", opt.get("id", ""))))
			if replies.size() > 0:
				label += " [%s]" % ", ".join(replies)
		var idx := inbound_list.add_item(label)
		inbound_list.set_item_custom_fg_color(idx, Colors.get_priority_color(priority, answered))


func _on_add_order() -> void:
	var order := "Standing Order %d" % (GameState.orders.size() + 1)
	NetworkClient.send_action("command", "issue_order", {"order": order})


func _on_clear_orders() -> void:
	NetworkClient.send_action("command", "clear_orders", {})


func _on_hail() -> void:
	var ship := GameState.get_player_ship()
	if ship == null or ship.target_id.is_empty():
		_add_comm_log("COMMS", "No target selected to hail.")
		return
	NetworkClient.send_action("comms", "hail", {"target_id": ship.target_id})
	_add_comm_log("COMMS", "Hailing %s..." % ship.target_id)


func _on_broadcast() -> void:
	NetworkClient.send_action("comms", "broadcast", {})
	_add_comm_log("COMMS", "Broadcasting on all frequencies...")


func _on_self_destruct() -> void:
	NetworkClient.send_action("self_destruct", "arm", {})
	_add_comm_log("COMPUTER", "[color=red]SELF DESTRUCT SEQUENCE ARMED[/color]")


func _on_abort_self_destruct() -> void:
	NetworkClient.send_action("self_destruct", "abort", {})
	_add_comm_log("COMPUTER", "[color=green]Self destruct sequence aborted[/color]")


func _add_comm_log(source: String, message: String) -> void:
	var time_str := Time.get_time_string_from_system()
	comm_log.append_text("[%s] [b]%s:[/b] %s\n" % [time_str, source, message])



func _on_mission_event(event_name: String, data: Dictionary) -> void:
	var event_type := event_name
	if data.has("type"):
		event_type = str(data.get("type", event_name))
	var message := str(data.get("message", data.get("reason", data.get("objective_id", ""))))

	match event_type:
		"objective_complete":
			_add_comm_log("MISSION", "[color=green]Objective completed: %s[/color]" % message)
		"objective_failed":
			_add_comm_log("MISSION", "[color=red]Objective failed: %s[/color]" % message)
		"mission_win":
			_add_comm_log("MISSION", "[color=green]MISSION COMPLETE: %s[/color]" % ("Victory" if message.is_empty() else message))
		"mission_lose":
			_add_comm_log("MISSION", "[color=red]MISSION FAILED: %s[/color]" % ("Defeat" if message.is_empty() else message))
		"message":
			_add_comm_log("MISSION", message)
		"incoming_comm":
			_add_comm_log(str(data.get("from", data.get("source", "UNKNOWN"))), str(data.get("body", message)))
