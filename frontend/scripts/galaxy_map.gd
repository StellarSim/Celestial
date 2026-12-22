extends Control
## Galaxy map display showing systems, links, the active system's objects and jump control.

@onready var map_canvas: Control = %GalaxyCanvas
@onready var active_system_label: Label = %ActiveSystemLabel
@onready var system_description_label: Label = %SystemDescription
@onready var objects_list: ItemList = %SystemObjects
@onready var destination_list: ItemList = %DestinationList
@onready var jump_button: Button = %JumpButton
@onready var transit_label: Label = %TransitStatus
@onready var feedback_label: Label = %Feedback
@onready var time_label: Label = %TimeLabel
@onready var connection_dot: ColorRect = %StatusDot
@onready var connection_text: Label = %StatusText
@onready var disconnect_overlay: ColorRect = $DisconnectOverlay
@onready var scanline_overlay: ColorRect = $ScanlineOverlay
@onready var alert_indicator: ColorRect = %AlertIndicator
@onready var map_mode_label: Label = %MapModeLabel
@onready var system_back_btn: Button = %SystemBackButton
@onready var zoom_label: Label = %ZoomLabel
@onready var zoom_in_btn: Button = %ZoomInButton
@onready var zoom_out_btn: Button = %ZoomOutButton

const CLICK_SLOP := 6.0
const MIN_ZOOM := 0.25
const MAX_ZOOM := 4.0

var _selected_destination: String = ""
var _destination_key: String = ""
var _object_key: String = ""
var _system_key: String = ""
var _system_points: Dictionary = {}

# Canvas navigation: galaxy and system views keep their own pan, and a click
# only counts when the pointer did not drag.
var _view_system_id: String = ""
var _galaxy_pan := Vector2.ZERO
var _system_pan := Vector2.ZERO
var _galaxy_zoom: float = 1.0
var _system_zoom: float = 1.0
var _dragging: bool = false
var _drag_start := Vector2.ZERO
var _drag_last := Vector2.ZERO


func _ready() -> void:
	_connect_signals()
	_setup_scanlines()
	map_canvas.draw.connect(_draw_galaxy)
	map_canvas.gui_input.connect(_on_map_input)
	_refresh()


func _input(event: InputEvent) -> void:
	if NavUtils.is_menu_exit(event, get_viewport()):
		NavUtils.exit_to_menu(get_tree())


func _process(_delta: float) -> void:
	time_label.text = NavUtils.format_clock(GameState.simulation_time)


func _connect_signals() -> void:
	NetworkClient.connected.connect(_on_connected)
	NetworkClient.disconnected.connect(_on_disconnected)
	NetworkClient.message_received.connect(_on_message_received)
	GameState.state_updated.connect(_on_state_updated)
	GameState.alert_level_changed.connect(_on_alert_changed)

	jump_button.pressed.connect(_on_jump_pressed)
	destination_list.item_selected.connect(_on_destination_selected)
	system_back_btn.pressed.connect(_close_system_view)
	zoom_in_btn.pressed.connect(func(): _zoom_at(1.25, map_canvas.size / 2.0))
	zoom_out_btn.pressed.connect(func(): _zoom_at(0.8, map_canvas.size / 2.0))


func _setup_scanlines() -> void:
	var mat := ShaderMaterial.new()
	mat.shader = preload("res://shaders/scanline_overlay.gdshader")
	mat.set_shader_parameter("scanline_opacity", 0.06)
	mat.set_shader_parameter("scanline_frequency", 220.0)
	mat.set_shader_parameter("vignette_intensity", 0.3)
	scanline_overlay.material = mat


func _on_connected() -> void:
	NavUtils.set_connection_state(disconnect_overlay, true, connection_dot, connection_text)


func _on_disconnected() -> void:
	NavUtils.set_connection_state(disconnect_overlay, false, connection_dot, connection_text)


func _on_state_updated() -> void:
	_refresh()


func _on_alert_changed(level: String) -> void:
	match level:
		"red":
			alert_indicator.color = Colors.ALERT_RED
		"yellow":
			alert_indicator.color = Colors.ALERT_YELLOW
		_:
			alert_indicator.color = Colors.ALERT_GREEN


func _on_message_received(data: Dictionary) -> void:
	var msg_type := str(data.get("type", ""))
	if msg_type == "error":
		_set_feedback(str(data.get("message", "Request rejected")), Colors.ALERT_RED)
	elif msg_type == "feedback":
		if str(data.get("status", "")) == "error":
			_set_feedback(str(data.get("message", "Request rejected")), Colors.ALERT_RED)
		elif str(data.get("status", "")) == "success" and str(data.get("action", "")) == "jump":
			_set_feedback("Jump initiated", Colors.STATUS_ONLINE)


func _set_feedback(text: String, color: Color) -> void:
	feedback_label.text = text
	feedback_label.add_theme_color_override("font_color", color)


func _refresh() -> void:
	if not _view_system_id.is_empty() and _system_entry(_view_system_id).is_empty():
		_close_system_view()
	var system_id := _active_system_id()
	var system_info := _system_entry(system_id)
	var system_key := "%s|%s|%s" % [
		system_id,
		str(system_info.get("name", "")),
		str(system_info.get("description", "")),
	]
	if system_key != _system_key:
		_system_key = system_key
		active_system_label.text = str(system_info.get("name", "UNKNOWN")).to_upper()
		system_description_label.text = str(system_info.get("description", ""))

	_update_objects(system_id)
	_update_destinations(system_id)
	_update_transit_status()
	map_canvas.queue_redraw()


func _active_system_id() -> String:
	var id := str(GameState.universe.get("active_system", ""))
	if id.is_empty() and not GameState.active_system.is_empty():
		id = str(GameState.active_system.get("id", ""))
	return id


func _system_entries() -> Array:
	var systems = GameState.universe.get("systems", [])
	if systems is Array:
		return systems
	return []


func _system_entry(id: String) -> Dictionary:
	for entry in _system_entries():
		if entry is Dictionary and str(entry.get("id", "")) == id:
			return entry
	return {}


func _system_name(id: String) -> String:
	var entry := _system_entry(id)
	var display_name := str(entry.get("name", ""))
	return display_name if not display_name.is_empty() else id


func _routes_from(system_id: String) -> Array:
	var routes: Array = []
	var links = GameState.universe.get("links", [])
	if not links is Array:
		return routes
	for link in links:
		if link is Dictionary and str(link.get("from", "")) == system_id:
			var to := str(link.get("to", ""))
			if not to.is_empty() and to != system_id:
				routes.append(link)
	return routes


func _update_objects(system_id: String) -> void:
	var entries: Array = []
	var ids: Array[String] = []
	for obj in GameState.space_objects:
		if not (obj is Dictionary):
			continue
		var obj_system := str(obj.get("system_id", ""))
		if not obj_system.is_empty() and obj_system != system_id:
			continue
		entries.append(obj)
		ids.append(str(obj.get("id", "")))
	var key := system_id + ":" + ",".join(ids)
	if key == _object_key:
		return
	_object_key = key
	objects_list.clear()
	for obj in entries:
		var obj_name := str(obj.get("name", obj.get("id", "Unknown")))
		var category := str(obj.get("category", ""))
		objects_list.add_item("%s  [%s]" % [obj_name, category] if not category.is_empty() else obj_name)


func _update_destinations(system_id: String) -> void:
	var dest_ids: Array[String] = []
	for link in _routes_from(system_id):
		var to := str(link.get("to", ""))
		if not dest_ids.has(to):
			dest_ids.append(to)

	var key_parts: Array[String] = [system_id]
	key_parts.append_array(dest_ids)
	var key := "|".join(key_parts)
	if key != _destination_key:
		_destination_key = key
		destination_list.clear()
		for id in dest_ids:
			var idx := destination_list.item_count
			destination_list.add_item(_system_name(id))
			destination_list.set_item_metadata(idx, id)
		if not dest_ids.has(_selected_destination):
			_selected_destination = ""
		if _selected_destination.is_empty() and not dest_ids.is_empty():
			_selected_destination = dest_ids[0]
	_sync_destination_selection()
	_update_jump_button()


func _sync_destination_selection() -> void:
	var found := false
	for i in destination_list.item_count:
		if str(destination_list.get_item_metadata(i)) == _selected_destination:
			destination_list.select(i)
			found = true
			break
	if not found:
		destination_list.deselect_all()


func _update_jump_button() -> void:
	jump_button.disabled = _selected_destination.is_empty() or GameState.is_in_transit()


func _update_transit_status() -> void:
	if GameState.is_in_transit():
		var from_id := str(GameState.transit.get("origin", ""))
		var to_id := str(GameState.transit.get("destination", ""))
		transit_label.text = "IN TRANSIT  %s -> %s" % [_system_name(from_id), _system_name(to_id)]
		transit_label.add_theme_color_override("font_color", Colors.ALERT_YELLOW)
	else:
		transit_label.text = "READY"
		transit_label.add_theme_color_override("font_color", Colors.STATUS_ONLINE)


func _on_destination_selected(index: int) -> void:
	_selected_destination = str(destination_list.get_item_metadata(index))
	_update_jump_button()
	map_canvas.queue_redraw()


func _select_destination(id: String) -> void:
	if id == _active_system_id():
		return
	for i in destination_list.item_count:
		if str(destination_list.get_item_metadata(i)) != id:
			continue
		_selected_destination = id
		_sync_destination_selection()
		_update_jump_button()
		map_canvas.queue_redraw()
		return


func _on_jump_pressed() -> void:
	if _selected_destination.is_empty() or GameState.is_in_transit():
		return
	_set_feedback("Jump requested: %s" % _system_name(_selected_destination), Colors.TEXT_SECONDARY)
	NetworkClient.send_action("navigation", "jump", {"system_id": _selected_destination})


func _on_map_input(event: InputEvent) -> void:
	if event is InputEventMouseButton:
		var mouse := event as InputEventMouseButton
		if mouse.pressed and (mouse.button_index == MOUSE_BUTTON_WHEEL_UP or mouse.button_index == MOUSE_BUTTON_WHEEL_DOWN):
			_zoom_at(1.15 if mouse.button_index == MOUSE_BUTTON_WHEEL_UP else 1.0 / 1.15, mouse.position)
			return
		if mouse.button_index == MOUSE_BUTTON_RIGHT and mouse.pressed and not _view_system_id.is_empty():
			_close_system_view()
			return
		if mouse.button_index != MOUSE_BUTTON_LEFT:
			return
		if mouse.pressed:
			_dragging = true
			_drag_start = mouse.position
			_drag_last = mouse.position
		else:
			_dragging = false
			if mouse.position.distance_to(_drag_start) <= CLICK_SLOP:
				_on_map_click(mouse.position)
	elif event is InputEventMouseMotion and _dragging:
		var motion := event as InputEventMouseMotion
		var delta := motion.position - _drag_last
		_drag_last = motion.position
		if _view_system_id.is_empty():
			_galaxy_pan += delta
		else:
			_system_pan += delta
		map_canvas.queue_redraw()


func _on_map_click(pos: Vector2) -> void:
	if not _view_system_id.is_empty():
		return
	var best_id := ""
	var best_distance := 40.0
	for id in _system_points:
		var point: Vector2 = _system_points[id]
		var distance := point.distance_to(pos)
		if distance < best_distance:
			best_distance = distance
			best_id = str(id)
	if best_id.is_empty():
		return
	_select_destination(best_id)
	_open_system_view(best_id)


func _open_system_view(system_id: String) -> void:
	_view_system_id = system_id
	_system_pan = Vector2.ZERO
	_system_zoom = 1.0
	system_back_btn.visible = true
	map_mode_label.text = "SYSTEM VIEW: %s  |  DRAG TO PAN  |  SCROLL TO ZOOM  |  RIGHT-CLICK TO RETURN" % _system_name(system_id).to_upper()
	_update_zoom_label()
	map_canvas.queue_redraw()


func _close_system_view() -> void:
	_view_system_id = ""
	_system_pan = Vector2.ZERO
	system_back_btn.visible = false
	map_mode_label.text = "GALAXY VIEW  |  DRAG TO PAN  |  SCROLL TO ZOOM  |  CLICK A SYSTEM"
	_update_zoom_label()
	map_canvas.queue_redraw()


# Zooms the active view around the cursor, keeping the point under it fixed.
func _zoom_at(factor: float, cursor: Vector2) -> void:
	var current := _galaxy_zoom if _view_system_id.is_empty() else _system_zoom
	var next := clampf(current * factor, MIN_ZOOM, MAX_ZOOM)
	factor = next / current
	var anchor := (cursor - map_canvas.size / 2.0) * (1.0 - factor)
	if _view_system_id.is_empty():
		_galaxy_zoom = next
		_galaxy_pan = _galaxy_pan * factor + anchor
	else:
		_system_zoom = next
		_system_pan = _system_pan * factor + anchor
	zoom_label.text = "%.2fx" % next
	map_canvas.queue_redraw()


func _update_zoom_label() -> void:
	zoom_label.text = "%.2fx" % (_galaxy_zoom if _view_system_id.is_empty() else _system_zoom)


func _system_xy(entry: Dictionary) -> Vector2:
	var pos = entry.get("position", {})
	if pos is Dictionary:
		return Vector2(float(pos.get("x", 0.0)), float(pos.get("z", 0.0)))
	return Vector2.ZERO


func _draw_galaxy() -> void:
	if not _view_system_id.is_empty():
		_draw_system_view()
		return

	_system_points.clear()
	var size := map_canvas.size
	if size.x <= 0.0 or size.y <= 0.0:
		return
	var font := ThemeDB.fallback_font
	var systems := _system_entries()
	if systems.is_empty():
		map_canvas.draw_string(font, Vector2(24, 40), "NO GALAXY DATA", HORIZONTAL_ALIGNMENT_LEFT, -1, 18, Colors.TEXT_MUTED)
		return

	var min_x := INF
	var max_x := -INF
	var min_z := INF
	var max_z := -INF
	for entry in systems:
		if not (entry is Dictionary):
			continue
		var p := _system_xy(entry)
		min_x = min(min_x, p.x)
		max_x = max(max_x, p.x)
		min_z = min(min_z, p.y)
		max_z = max(max_z, p.y)
	if min_x == INF:
		return

	var span := Vector2(max_x - min_x, max_z - min_z)
	var pad := 90.0
	var usable := Vector2(max(size.x - pad * 2.0, 1.0), max(size.y - pad * 2.0, 1.0))
	var safe_span := Vector2(max(span.x, 0.001), max(span.y, 0.001))
	var fit_scale: float = minf(usable.x / safe_span.x, usable.y / safe_span.y)
	if span.x < 0.001 and span.y < 0.001:
		fit_scale = 1.0
	var scale := fit_scale * _galaxy_zoom
	var mid := Vector2((min_x + max_x) / 2.0, (min_z + max_z) / 2.0)
	var center := size / 2.0
	for entry in systems:
		if not (entry is Dictionary):
			continue
		var id := str(entry.get("id", ""))
		_system_points[id] = center + (_system_xy(entry) - mid) * scale + _galaxy_pan

	var active_id := _active_system_id()
	var links = GameState.universe.get("links", [])
	if links is Array:
		for link in links:
			if not (link is Dictionary):
				continue
			var from_id := str(link.get("from", ""))
			var to_id := str(link.get("to", ""))
			if not _system_points.has(from_id) or not _system_points.has(to_id):
				continue
			var highlighted := from_id == active_id and to_id == _selected_destination
			var color := Colors.ACCENT if highlighted else Colors.PRIMARY_DARK
			map_canvas.draw_line(_system_points[from_id], _system_points[to_id], color, 3.0 if highlighted else 1.5)

	for entry in systems:
		if not (entry is Dictionary):
			continue
		var id := str(entry.get("id", ""))
		if not _system_points.has(id):
			continue
		var point: Vector2 = _system_points[id]
		var is_active := id == active_id
		var is_selected := id == _selected_destination
		var radius := 14.0 if is_active else 10.0
		if is_selected:
			map_canvas.draw_arc(point, radius + 6.0, 0, TAU, 32, Colors.ACCENT, 2.0)
		map_canvas.draw_circle(point, radius, Colors.TEXT_HIGHLIGHT if is_active else Colors.SECONDARY)
		map_canvas.draw_arc(point, radius, 0, TAU, 32, Colors.PRIMARY, 2.0)
		if is_active:
			map_canvas.draw_arc(point, radius + 12.0, 0, TAU, 32, Colors.PRIMARY_LIGHT, 1.0)
		var label := _system_name(id).to_upper()
		var label_size := font.get_string_size(label, HORIZONTAL_ALIGNMENT_LEFT, -1, 16)
		map_canvas.draw_string(font, point + Vector2(-label_size.x / 2.0, radius + 26.0), label, HORIZONTAL_ALIGNMENT_LEFT, -1, 16, Colors.TEXT_PRIMARY)
		if is_active:
			var tag := "ACTIVE"
			var tag_size := font.get_string_size(tag, HORIZONTAL_ALIGNMENT_LEFT, -1, 12)
			map_canvas.draw_string(font, point + Vector2(-tag_size.x / 2.0, -radius - 10.0), tag, HORIZONTAL_ALIGNMENT_LEFT, -1, 12, Colors.TEXT_HIGHLIGHT)


func _draw_system_view() -> void:
	var size := map_canvas.size
	if size.x <= 0.0 or size.y <= 0.0:
		return
	var font := ThemeDB.fallback_font
	var system_info := _system_entry(_view_system_id)
	var star = system_info.get("star", {})
	var objects = system_info.get("objects", [])
	if not (star is Dictionary) or not (objects is Array) or (star as Dictionary).is_empty():
		map_canvas.draw_string(font, Vector2(24, 40), "NO SYSTEM DATA", HORIZONTAL_ALIGNMENT_LEFT, -1, 18, Colors.TEXT_MUTED)
		return

	var bodies: Array[Dictionary] = [_body_from(star)]
	for raw in objects:
		if raw is Dictionary:
			bodies.append(_body_from(raw))

	var min_point := Vector2(INF, INF)
	var max_point := Vector2(-INF, -INF)
	for body in bodies:
		var point: Vector2 = body["point"]
		min_point = Vector2(min(min_point.x, point.x), min(min_point.y, point.y))
		max_point = Vector2(max(max_point.x, point.x), max(max_point.y, point.y))

	var span := max_point - min_point
	var pad := 80.0
	var usable := Vector2(maxf(size.x - pad * 2.0, 1.0), maxf(size.y - pad * 2.0, 1.0))
	var scale := minf(usable.x / maxf(span.x, 1.0), usable.y / maxf(span.y, 1.0)) * _system_zoom
	var mid := (min_point + max_point) / 2.0
	var center := size / 2.0 + _system_pan

	var drawn: Array[Dictionary] = []
	for body in bodies:
		var point: Vector2 = center + (body["point"] - mid) * scale
		var radius: float = clampf(float(body["radius"]) * scale, 3.0, 18.0)
		drawn.append({
			"id": str(body["id"]),
			"screen": point,
			"radius": radius,
			"color": body["color"],
			"name": str(body["name"]),
			"parent": str(body["parent"]),
			"orbit": body["orbit"],
		})

	# Orbits first, so the bodies sit on top of their rings. The top-down
	# projection of an inclined orbit is a circle of radius r * cos(i).
	var star_screen: Vector2 = drawn[0]["screen"]
	var screen_by_id: Dictionary = {}
	for entry in drawn:
		screen_by_id[str(entry["id"])] = entry["screen"]

	for entry in drawn:
		var orbit = entry["orbit"]
		if not (orbit is Dictionary):
			continue
		var parent_id := str(entry["parent"])
		var parent_point: Vector2 = star_screen
		if not parent_id.is_empty() and screen_by_id.has(parent_id):
			parent_point = screen_by_id[parent_id]
		var inclination := deg_to_rad(float(orbit.get("inclination", 0.0)))
		var ring_radius: float = float(orbit.get("radius", 0.0)) * absf(cos(inclination)) * scale
		if ring_radius < 4.0:
			continue
		var ring_color: Color = entry["color"]
		ring_color.a = 0.18
		map_canvas.draw_arc(parent_point, ring_radius, 0, TAU, 96, ring_color, 1.0)

	for entry in drawn:
		var point: Vector2 = entry["screen"]
		var radius: float = entry["radius"]
		map_canvas.draw_circle(point, radius, entry["color"])
		map_canvas.draw_arc(point, radius, 0, TAU, 32, Colors.PRIMARY, 1.0)
		var label: String = str(entry["name"])
		if not label.is_empty():
			map_canvas.draw_string(font, point + Vector2(radius + 6.0, 4.0), label, HORIZONTAL_ALIGNMENT_LEFT, -1, 12, Colors.TEXT_SECONDARY)

	map_canvas.draw_string(font, Vector2(16, size.y - 16), "TOP-DOWN  |  1 px = %.0f m" % (1.0 / scale), HORIZONTAL_ALIGNMENT_LEFT, -1, 12, Colors.TEXT_MUTED)


func _body_from(raw: Dictionary) -> Dictionary:
	var point := Vector2.ZERO
	var pos = raw.get("position", {})
	if pos is Dictionary:
		point = Vector2(float(pos.get("x", 0.0)), float(pos.get("z", 0.0)))

	var color: Color = Colors.SECONDARY
	var data = raw.get("data", {})
	if data is Dictionary and data.has("tint"):
		color = Colors.from_hex(str(data["tint"]), color)
	else:
		color = Colors.from_hex(str(raw.get("color", "")), color)

	return {
		"id": str(raw.get("id", "")),
		"point": point,
		"radius": float(raw.get("radius", 100.0)),
		"color": color,
		"name": str(raw.get("name", raw.get("id", ""))),
		"parent": str(raw.get("parent", "")),
		"orbit": raw.get("orbit", {}),
	}
