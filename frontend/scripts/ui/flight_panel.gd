extends StationPanel
## Flight control station - throttle, steering, and navigation.

@onready var throttle_slider: VSlider = %ThrottleSlider
@onready var throttle_value_label: Label = %ThrottleValue
@onready var throttle_mode_label: Label = %ThrottleMode
@onready var speed_value: Label = %SpeedValue

@onready var full_reverse_btn: Button = %FullReverse
@onready var half_reverse_btn: Button = %HalfReverse
@onready var all_stop_btn: Button = %AllStop
@onready var half_forward_btn: Button = %HalfForward
@onready var full_forward_btn: Button = %FullForward

@onready var compass: Control = %Compass
@onready var heading_value: Label = %HeadingValue
@onready var target_heading_value: Label = %TargetValue

@onready var hard_port_btn: Button = %HardPort
@onready var port_btn: Button = %Port
@onready var steady_btn: Button = %SteadyOn
@onready var starboard_btn: Button = %Starboard
@onready var hard_starboard_btn: Button = %HardStarboard

@onready var attitude: Control = %Attitude
@onready var nose_up_btn: Button = %NoseUp
@onready var nose_down_btn: Button = %NoseDown
@onready var roll_port_btn: Button = %RollPort
@onready var roll_stbd_btn: Button = %RollStbd
@onready var level_btn: Button = %Level

@onready var pos_value: Label = %PosValue
@onready var vel_value: Label = %VelValue
@onready var bearing_value: Label = %BearingValue

@onready var helm_power_bar: ProgressBar = %HelmPowerBar
@onready var helm_power_value: Label = %HelmPowerValue
@onready var helm_power_status: Label = %HelmPowerStatus

@onready var waypoint_list: ItemList = %WaypointList
@onready var navigate_btn: Button = %NavigateTo
@onready var clear_nav_btn: Button = %ClearNav

@onready var autopilot_status: Label = %StatusValue
@onready var autopilot_engage_btn: Button = %EngageBtn
@onready var autopilot_mode: OptionButton = %ModeSelect

@onready var docking_status: Label = %DockingStatus
@onready var docking_target: Label = %DockingTarget
@onready var docking_clearance: Label = %DockingClearance
@onready var dock_btn: Button = %DockBtn
@onready var release_btn: Button = %ReleaseBtn

var _current_throttle: float = 0.0
var _target_heading: float = -1.0
# Last demand set by the on-screen attitude buttons, in pitch/yaw/roll.
var _button_pitch: float = 0.0
var _button_yaw: float = 0.0
var _button_roll: float = 0.0
var _sent_demand := Vector3(INF, INF, INF)


func _ready() -> void:
	super._ready()
	_setup_controls()
	_connect_signals()


func _process(_delta: float) -> void:
	_update_display()
	compass.queue_redraw()
	attitude.queue_redraw()
	_poll_joypad(_delta)


func _setup_controls() -> void:
	# Autopilot modes
	autopilot_mode.add_item("HEADING HOLD", 0)
	autopilot_mode.add_item("WAYPOINT NAV", 1)
	autopilot_mode.add_item("INTERCEPT", 2)
	autopilot_mode.add_item("FORMATION", 3)


func _connect_signals() -> void:
	
	# Throttle controls
	throttle_slider.value_changed.connect(_on_throttle_changed)
	full_reverse_btn.pressed.connect(func(): _set_throttle(-100))
	half_reverse_btn.pressed.connect(func(): _set_throttle(-50))
	all_stop_btn.pressed.connect(func(): _set_throttle(0))
	half_forward_btn.pressed.connect(func(): _set_throttle(50))
	full_forward_btn.pressed.connect(func(): _set_throttle(100))
	
	# Steering controls
	hard_port_btn.pressed.connect(func(): _set_button_yaw(-2.0))
	port_btn.pressed.connect(func(): _set_button_yaw(-1.0))
	steady_btn.pressed.connect(func(): _set_button_yaw(0.0))
	starboard_btn.pressed.connect(func(): _set_button_yaw(1.0))
	hard_starboard_btn.pressed.connect(func(): _set_button_yaw(2.0))
	nose_up_btn.pressed.connect(func(): _set_button_pitch(1.0))
	nose_down_btn.pressed.connect(func(): _set_button_pitch(-1.0))
	roll_port_btn.pressed.connect(func(): _set_button_roll(-1.0))
	roll_stbd_btn.pressed.connect(func(): _set_button_roll(1.0))
	level_btn.pressed.connect(_level_demand)
	compass.draw.connect(_draw_compass)
	attitude.draw.connect(_draw_attitude)
	
	# Waypoint controls
	navigate_btn.pressed.connect(_on_navigate_pressed)
	clear_nav_btn.pressed.connect(_on_clear_nav_pressed)
	
	# Autopilot
	autopilot_engage_btn.toggled.connect(_on_autopilot_toggled)

	# Docking
	dock_btn.pressed.connect(_on_dock_pressed)
	release_btn.pressed.connect(_on_release_pressed)


func _update_display() -> void:
	var ship := GameState.get_player_ship()
	if ship == null:
		return
	
	_update_throttle_display(ship)
	_update_helm_power(ship)
	_update_nav_display(ship)
	_update_waypoints()
	_update_docking(ship)


func _update_throttle_display(ship: GameState.ShipState) -> void:
	var velocity := ship.velocity.to_vector3()
	var speed := velocity.length()
	
	speed_value.text = "%.0f m/s" % speed
	throttle_value_label.text = "%+.0f%%" % _current_throttle
	
	# Update throttle mode label
	if _current_throttle > 75:
		throttle_mode_label.text = "FULL AHEAD"
	elif _current_throttle > 25:
		throttle_mode_label.text = "HALF AHEAD"
	elif _current_throttle > 0:
		throttle_mode_label.text = "SLOW AHEAD"
	elif _current_throttle == 0:
		throttle_mode_label.text = "ALL STOP"
	elif _current_throttle > -25:
		throttle_mode_label.text = "SLOW ASTERN"
	elif _current_throttle > -75:
		throttle_mode_label.text = "HALF ASTERN"
	else:
		throttle_mode_label.text = "FULL ASTERN"


func _update_nav_display(ship: GameState.ShipState) -> void:
	var pos := ship.position.to_vector3()
	var vel := ship.velocity.to_vector3()
	
	pos_value.text = "X: %.0f  Y: %.0f  Z: %.0f" % [pos.x, pos.y, pos.z]
	vel_value.text = "%.0f m/s" % vel.length()
	
	# Calculate heading from rotation
	var heading := NavUtils.heading_deg(ship.rotation.to_quaternion())
	heading_value.text = "%03.0f°" % heading
	
	if _target_heading >= 0:
		target_heading_value.text = "%03.0f°" % _target_heading
	else:
		target_heading_value.text = "---°"
	
	bearing_value.text = "%03.0f°" % heading


func _update_waypoints() -> void:
	# Update waypoint list from mission objectives
	var waypoints: Array = GameState.get_mission_waypoints()
	
	waypoint_list.clear()
	for wp in waypoints:
		if wp is not Dictionary:
			continue
		var dist := _calculate_distance_to_waypoint(wp)
		var label := str(wp.get("name", wp.get("id", "Waypoint")))
		waypoint_list.add_item("%s (%.0f km)" % [label, dist / 1000])
	
	navigate_btn.disabled = waypoint_list.get_selected_items().is_empty()


func _calculate_distance_to_waypoint(waypoint: Dictionary) -> float:
	return NavUtils.waypoint_distance(waypoint)


func _draw_compass() -> void:
	var ship := GameState.get_player_ship()
	if ship == null:
		return
	
	var center := compass.size / 2
	var radius: float = min(center.x, center.y) - 10
	
	# Draw compass ring
	compass.draw_arc(center, radius, 0, TAU, 64, Colors.PRIMARY, 2.0)
	
	# Draw cardinal directions
	var cardinals: Array[String] = ["N", "E", "S", "W"]
	var font := ThemeDB.fallback_font
	var font_size := 14
	for i in range(4):
		var angle := i * PI / 2 - PI / 2
		var pos := center + Vector2(cos(angle), sin(angle)) * (radius - 24)
		var text_size := font.get_string_size(cardinals[i], HORIZONTAL_ALIGNMENT_LEFT, -1, font_size)
		compass.draw_string(font, pos - text_size / 2, cardinals[i], HORIZONTAL_ALIGNMENT_LEFT, -1, font_size, Colors.PRIMARY)
	
	# Draw tick marks
	for i in range(36):
		var angle := deg_to_rad(i * 10) - PI / 2
		var inner_r: float = radius - 8 if i % 9 == 0 else radius - 4
		var outer: Vector2 = center + Vector2(cos(angle), sin(angle)) * radius
		var inner: Vector2 = center + Vector2(cos(angle), sin(angle)) * inner_r
		compass.draw_line(inner, outer, Colors.PRIMARY, 1.0)
	
	# Draw heading indicator (ship)
	var heading_rad := NavUtils.heading_rad(ship.rotation.to_quaternion())
	var indicator_points := PackedVector2Array([
		center + Vector2(0, -radius * 0.6).rotated(heading_rad),
		center + Vector2(-10, 10).rotated(heading_rad),
		center + Vector2(10, 10).rotated(heading_rad)
	])
	compass.draw_colored_polygon(indicator_points, Colors.PRIMARY)
	
	# Draw target heading indicator
	if _target_heading >= 0:
		var target_rad := deg_to_rad(_target_heading) - PI / 2
		var target_pos: Vector2 = center + Vector2(cos(target_rad), sin(target_rad)) * (radius - 15)
		compass.draw_circle(target_pos, 5, Colors.ALERT_YELLOW)


# Maneuvering authority is the average brownout allocation of the
# maneuvering thruster circuits. At zero the ship cannot turn, so the flight
# station has to say so rather than leave the stick looking broken.
func _maneuver_authority(ship: GameState.ShipState) -> float:
	var total := 0.0
	var count := 0
	for id in ship.power_circuits:
		if not str(id).begins_with("maneuvering"):
			continue
		var circuit = ship.power_circuits[id]
		if circuit is Dictionary:
			total += clampf(float(circuit.get("derate", 0.0)), 0.0, 1.0)
			count += 1
	if count == 0:
		return 1.0
	return total / count


func _update_helm_power(ship: GameState.ShipState) -> void:
	var authority := _maneuver_authority(ship)
	var percent := int(round(authority * 100.0))
	helm_power_bar.value = authority * 100.0
	helm_power_value.text = "%d%%" % percent

	var color := Colors.STATUS_ONLINE
	var status := "MANEUVERING NOMINAL"
	if authority <= 0.0:
		color = Colors.ALERT_RED
		status = "NO HELM POWER - TURN UNAVAILABLE"
	elif authority < 1.0:
		color = Colors.ALERT_YELLOW
		status = "REACTOR SHORT - HELM DEGRADED"
	helm_power_value.add_theme_color_override("font_color", color)
	helm_power_status.add_theme_color_override("font_color", color)
	helm_power_status.text = status


func _set_throttle(value: float) -> void:
	_current_throttle = value
	throttle_slider.set_value_no_signal(value)
	NetworkClient.send_action("flight", "set_throttle", {"throttle": value / 100.0})


func _on_throttle_changed(value: float) -> void:
	_current_throttle = value
	NetworkClient.send_action("flight", "set_throttle", {"throttle": value / 100.0})


func _set_button_pitch(value: float) -> void:
	_button_pitch = value
	_send_demand(Vector3(_button_pitch, _button_yaw, _button_roll))


func _set_button_yaw(value: float) -> void:
	_button_yaw = value
	_send_demand(Vector3(_button_pitch, _button_yaw, _button_roll))


func _set_button_roll(value: float) -> void:
	_button_roll = value
	_send_demand(Vector3(_button_pitch, _button_yaw, _button_roll))


func _level_demand() -> void:
	_button_pitch = 0.0
	_button_yaw = 0.0
	_button_roll = 0.0
	_send_demand(Vector3.ZERO)



# One combined demand for all three axes. The stick overrides an axis only
# while that axis is actually deflected, so buttons and stick no longer
# cancel each other by sending zeros every frame.
func _send_demand(demand: Vector3) -> void:
	if demand.is_equal_approx(_sent_demand):
		return
	_sent_demand = demand
	NetworkClient.send_action("flight", "set_turn", {
		"pitch": clampf(demand.x, -2.0, 2.0),
		"yaw": clampf(demand.y, -2.0, 2.0),
		"roll": clampf(demand.z, -2.0, 2.0),
	})


func _poll_joypad(_delta: float) -> void:
	if GameState.client_role != "flight":
		return
	if GameState.mission_status != "active":
		return
	if JoyInput.button_pressed(JoyInput.BTN_ALL_STOP):
		_set_throttle(0)
		return
	var axes := JoyInput.flight_axes()
	var demand := Vector3(_button_pitch, _button_yaw, _button_roll)
	if axes["active"]:
		if float(axes["pitch"]) != 0.0:
			demand.x = float(axes["pitch"])
		if float(axes["yaw"]) != 0.0:
			demand.y = float(axes["yaw"])
		if float(axes["roll"]) != 0.0:
			demand.z = float(axes["roll"])
		# The throttle axis keeps its value when released: it is a lever, not
		# a spring, so letting go to turn does not cut the drive.
		var throttle: float = clampf(float(axes["throttle"]), -1.0, 1.0)
		if not is_zero_approx(throttle) and not is_equal_approx(throttle, _current_throttle / 100.0):
			_set_throttle_no_send(throttle * 100.0)
			NetworkClient.send_action("flight", "set_throttle", {"throttle": throttle})
	_send_demand(demand)


func _draw_attitude() -> void:
	var ship := GameState.get_player_ship()
	if ship == null:
		return

	var rotation := ship.rotation.to_quaternion()
	var forward := rotation * Vector3.FORWARD
	var up := rotation * Vector3.UP
	var right := rotation * Vector3.RIGHT
	var pitch := asin(clampf(forward.y, -1.0, 1.0))
	var bank := atan2(right.y, up.y)

	var center := attitude.size / 2.0
	var radius := minf(center.x, center.y) - 4.0
	if radius <= 12.0:
		return

	attitude.draw_circle(center, radius, Color(0.02, 0.05, 0.08, 1.0))
	attitude.draw_arc(center, radius, 0, TAU, 64, Colors.PRIMARY, 1.5)

	var px_per_rad := radius / (PI * 0.5)
	var sky := Vector2(sin(bank), -cos(bank))
	var line_dir := Vector2(cos(bank), sin(bank))
	var font := ThemeDB.fallback_font

	for mark in range(-90, 91, 10):
		var mark_rad := deg_to_rad(float(mark))
		var offset := (mark_rad - pitch) * px_per_rad
		if absf(offset) >= radius - 2.0:
			continue
		var half := sqrt(radius * radius - offset * offset) - 5.0
		if half <= 4.0:
			continue
		var point := center + sky * offset
		var color := Colors.PRIMARY if mark == 0 else Color(0.45, 0.6, 0.7, 0.8)
		var width := 2.5 if mark == 0 else 1.0
		attitude.draw_line(point - line_dir * half, point + line_dir * half, color, width)
		if mark != 0 and half > 24.0:
			var label := "%+d" % mark
			attitude.draw_string(font, point + line_dir * (half + 3.0), label, HORIZONTAL_ALIGNMENT_LEFT, -1, 10, color)

	for deg in [-60, -45, -30, -20, -10, 0, 10, 20, 30, 45, 60]:
		var angle := deg_to_rad(float(deg)) - PI * 0.5
		var outer := center + Vector2(cos(angle), sin(angle)) * radius
		var inner := center + Vector2(cos(angle), sin(angle)) * (radius - (8.0 if deg == 0 else 5.0))
		attitude.draw_line(inner, outer, Colors.PRIMARY, 1.0)

	var pointer_angle := -bank - PI * 0.5
	var pointer_tip := center + Vector2(cos(pointer_angle), sin(pointer_angle)) * (radius - 11.0)
	attitude.draw_colored_polygon(PackedVector2Array([
		pointer_tip,
		center + Vector2(cos(pointer_angle + 0.09), sin(pointer_angle + 0.09)) * radius,
		center + Vector2(cos(pointer_angle - 0.09), sin(pointer_angle - 0.09)) * radius,
	]), Colors.ALERT_YELLOW)

	var reticle := Colors.ALERT_YELLOW
	attitude.draw_line(center - Vector2(32, 0), center - Vector2(12, 0), reticle, 2.0)
	attitude.draw_line(center + Vector2(12, 0), center + Vector2(32, 0), reticle, 2.0)
	attitude.draw_circle(center, 2.5, reticle)
	attitude.draw_line(center + Vector2(0, 7), center + Vector2(0, 15), reticle, 2.0)


func _set_throttle_no_send(value: float) -> void:
	_current_throttle = value
	if not throttle_slider.has_focus():
		throttle_slider.set_value_no_signal(value)


func _on_navigate_pressed() -> void:
	var selected := waypoint_list.get_selected_items()
	if selected.is_empty():
		return

	var waypoints: Array = GameState.get_mission_waypoints()
	if selected[0] < waypoints.size():
		var wp = waypoints[selected[0]]
		NetworkClient.send_action("navigation", "set_waypoint", {
			"name": wp.get("name", wp.get("id", "Waypoint")),
			"waypoint_id": wp.get("id", ""),
			"x": wp.get("x", 0),
			"y": wp.get("y", 0),
			"z": wp.get("z", 0)
		})


func _on_clear_nav_pressed() -> void:
	_target_heading = -1.0
	NetworkClient.send_action("navigation", "clear_waypoint", {})


func _update_docking(ship: GameState.ShipState) -> void:
	dock_btn.disabled = ship.docked
	release_btn.disabled = not ship.docked

	var cleared := PackedStringArray()
	for id in GameState.docking_clearance:
		cleared.append(str(id))
	docking_clearance.text = "CLEARANCE: " + (", ".join(cleared) if cleared.size() > 0 else "NONE")

	if ship.docked:
		docking_status.text = "DOCKED"
		docking_status.add_theme_color_override("font_color", Colors.STATUS_ONLINE)
		docking_target.text = ship.docking_target if not ship.docking_target.is_empty() else "---"
	else:
		docking_status.text = "UNDOCKED"
		docking_status.add_theme_color_override("font_color", Colors.STATUS_OFFLINE)
		docking_target.text = "---"


func _on_dock_pressed() -> void:
	NetworkClient.send_action("docking", "dock", {})


func _on_release_pressed() -> void:
	NetworkClient.send_action("docking", "release", {})


func _on_autopilot_toggled(enabled: bool) -> void:
	var verb := "engage" if enabled else "disengage"
	NetworkClient.send_action("navigation", verb, {"mode": autopilot_mode.selected})
	
	if enabled:
		autopilot_status.text = "ENGAGED"
		autopilot_status.add_theme_color_override("font_color", Colors.STATUS_ONLINE)
	else:
		autopilot_status.text = "DISENGAGED"
		autopilot_status.add_theme_color_override("font_color", Colors.STATUS_OFFLINE)
