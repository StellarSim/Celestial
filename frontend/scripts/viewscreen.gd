extends Node3D
## Main viewscreen renderer displaying the 3D space view from the player ship.
## Handles ship rendering, projectiles, effects, and camera management.

const SHIP_SCENE := preload("res://scenes/3d/ship_instance.tscn")
const TORPEDO_SCENE := preload("res://scenes/3d/torpedo.tscn")
const EXPLOSION_SCENE := preload("res://scenes/3d/explosion.tscn")
const STAR_POINTS_SHADER := preload("res://shaders/star_points.gdshader")
const SPACE_OBJECT_SCENE := preload("res://scenes/3d/space_object.tscn")

@onready var camera: Camera3D = $PlayerCamera
@onready var camera_shake: Node3D = %CameraShake
@onready var ships_container: Node3D = $Ships
@onready var objects_container: Node3D = $Objects
@onready var projectiles_container: Node3D = $Projectiles
@onready var effects_container: Node3D = $Effects
@onready var starfield: Node3D = $Starfield
@onready var sun_light: DirectionalLight3D = $SunLight

# HUD elements
@onready var ship_name_label: Label = %ShipName
@onready var ship_class_label: Label = %ShipClass
@onready var system_name_label: Label = %SystemName
@onready var alert_status: Label = %AlertStatus
@onready var heading_label: Label = %Heading
@onready var speed_label: Label = %Speed
@onready var fore_shield: ProgressBar = %ForeFacing
@onready var aft_shield: ProgressBar = %AftFacing
@onready var port_shield: ProgressBar = %PortFacing
@onready var starboard_shield: ProgressBar = %StarboardFacing
@onready var hull_value: Label = %HullValue
@onready var shield_status: Label = %ShieldStatus
@onready var debug_overlay: PanelContainer = %DebugOverlay
@onready var disconnect_overlay: ColorRect = %DisconnectOverlay
@onready var alert_overlay: ColorRect = %AlertOverlay
@onready var damage_vignette: ColorRect = %VignetteEffect

# Ship visual instances keyed by ship_id
var _ship_instances: Dictionary = {}
# Projectile visual instances keyed by projectile_id
var _projectile_instances: Dictionary = {}
# Authored system object visuals keyed by object_id
var _object_instances: Dictionary = {}
var _lighting_system_id: String = ""

# One material per star layer, so each can be given the current viewport size.
var _star_materials: Array[ShaderMaterial] = []

# Distance covered since connect, driving the nebula drift.
var _travel := Vector3.ZERO
@onready var _nebula_material: ShaderMaterial = $WorldEnvironment.environment.sky.sky_material

# Camera shake
var _shake_trauma: float = 0.0
var _shake_decay: float = 2.0
var _shake_max_offset := Vector3(0.3, 0.2, 0.1)
var _shake_max_rotation := Vector3(0.02, 0.02, 0.01)

# Alert flash
var _alert_tween: Tween = null


func _ready() -> void:
	_connect_signals()
	_create_starfield()
	_preload_effects()
	_sync_ship_visuals()
	_sync_space_objects()
	_apply_system_lighting()


func _process(delta: float) -> void:
	_update_camera(delta)
	_update_ship_visuals(delta)
	_update_projectile_visuals(delta)
	_update_hud()
	_process_shake(delta)

	if debug_overlay.visible:
		_update_debug_info()


func _input(event: InputEvent) -> void:
	if event.is_action_pressed("debug_toggle"):
		debug_overlay.visible = not debug_overlay.visible
	if NavUtils.is_menu_exit(event, get_viewport()):
		NavUtils.exit_to_menu(get_tree())


func _connect_signals() -> void:
	NetworkClient.connected.connect(_on_connected)
	NetworkClient.disconnected.connect(_on_disconnected)
	GameState.ship_added.connect(_on_ship_added)
	GameState.ship_removed.connect(_on_ship_removed)
	GameState.projectile_added.connect(_on_projectile_added)
	GameState.projectile_removed.connect(_on_projectile_removed)
	GameState.alert_level_changed.connect(_on_alert_changed)
	GameState.state_updated.connect(_on_state_updated)


func _on_state_updated() -> void:
	_sync_ship_visuals()
	_sync_space_objects()
	_apply_system_lighting()


func _sync_ship_visuals() -> void:
	for ship_id in GameState.ships:
		if not _ship_instances.has(str(ship_id)):
			_on_ship_added(str(ship_id))
	for ship_id in _ship_instances.keys():
		if not GameState.ships.has(str(ship_id)):
			_on_ship_removed(str(ship_id))


func _sync_space_objects() -> void:
	var seen: Dictionary = {}
	for obj in GameState.space_objects:
		if not (obj is Dictionary):
			continue
		var obj_id := str(obj.get("id", ""))
		if obj_id.is_empty():
			continue
		seen[obj_id] = true

		if _object_instances.has(obj_id):
			var existing: Node3D = _object_instances[obj_id]
			existing.global_position = _object_position(obj)
			continue

		var instance = SPACE_OBJECT_SCENE.instantiate()
		objects_container.add_child(instance)
		instance.setup(obj)
		instance.global_position = _object_position(obj)
		_object_instances[obj_id] = instance

	# System changes replace the authored object set. Mission objects arrive the
	# same way, so one diff covers both.
	for obj_id in _object_instances.keys():
		if not seen.has(obj_id):
			var instance: Node3D = _object_instances[obj_id]
			instance.queue_free()
			_object_instances.erase(obj_id)


func _object_position(obj: Dictionary) -> Vector3:
	var pos = obj.get("position", {})
	if pos is Dictionary:
		return Vector3(
			float(pos.get("x", 0.0)),
			float(pos.get("y", 0.0)),
			float(pos.get("z", 0.0))
		)
	return Vector3.ZERO


func _apply_system_lighting() -> void:
	var system := GameState.active_system
	if system.is_empty():
		system_name_label.text = "UNKNOWN SYSTEM"
		_lighting_system_id = ""
		return

	var system_id := str(system.get("id", ""))
	if system_id == _lighting_system_id:
		return
	_lighting_system_id = system_id

	var system_name := str(system.get("name", ""))
	if system_name.is_empty():
		system_name_label.text = "UNKNOWN SYSTEM"
	else:
		system_name_label.text = system_name.to_upper() + " SYSTEM"

	var star = system.get("star", {})
	if not (star is Dictionary):
		return

	sun_light.light_color = Colors.from_hex(star.get("color", ""), sun_light.light_color)
	sun_light.light_energy = clampf(float(star.get("light_energy", 1.2)), 0.35, 3.0)

	var pos = star.get("position", {})
	if pos is Dictionary:
		var star_pos := Vector3(
			float(pos.get("x", 0.0)),
			float(pos.get("y", 0.0)),
			float(pos.get("z", 0.0))
		)
		if star_pos.length_squared() > 1.0:
			sun_light.global_position = star_pos
			var up := Vector3.UP
			if absf(star_pos.normalized().dot(up)) > 0.99:
				up = Vector3.RIGHT
			sun_light.look_at(Vector3.ZERO, up)


func _create_starfield() -> void:
	# Layered starfield: dim fill plus sparse brighter stars, with warm/cool
	# tint variety. The scale ranges are on-screen pixel radii, not world sizes,
	# so a star stays a couple of pixels across no matter how far out it sits.
	# Stars are static points. Speed is carried by the field of view instead.
	_add_star_layer(1200, 0.8, 1.4, Color(1.0, 0.95, 0.88), 0.9)
	_add_star_layer(500, 1.0, 1.8, Color(0.75, 0.85, 1.0), 1.1)
	_add_star_layer(250, 1.4, 2.4, Color.WHITE, 1.6)
	_add_star_layer(60, 2.0, 3.5, Color(0.92, 0.96, 1.0), 2.6)


func _add_star_layer(count: int, scale_min: float, scale_max: float, tint: Color, emission_energy: float) -> void:
	var star_mesh := QuadMesh.new()
	star_mesh.size = Vector2.ONE

	var star_material := ShaderMaterial.new()
	star_material.shader = STAR_POINTS_SHADER
	star_material.set_shader_parameter("tint", tint)
	star_material.set_shader_parameter("energy", emission_energy)
	star_mesh.material = star_material
	_star_materials.append(star_material)

	# Order matters: assigning the mesh resets the instance buffer, so the
	# formats and the count have to be set after it.
	var multi_mesh := MultiMesh.new()
	multi_mesh.mesh = star_mesh
	multi_mesh.transform_format = MultiMesh.TRANSFORM_3D
	multi_mesh.instance_count = count

	for i in multi_mesh.instance_count:
		var distance := randf_range(5000.0, 30000.0)
		var theta := randf() * TAU
		var phi := acos(2.0 * randf() - 1.0)

		var pos := Vector3(
			distance * sin(phi) * cos(theta),
			distance * sin(phi) * sin(theta),
			distance * cos(phi)
		)

		# The shader reads this scale as a pixel radius, so it is stored as the
		# instance's basis length and not as a world size.
		var radius := randf_range(scale_min, scale_max)
		var transform := Transform3D().scaled(Vector3(radius, radius, radius))
		transform.origin = pos
		multi_mesh.set_instance_transform(i, transform)

	var multi_mesh_instance := MultiMeshInstance3D.new()
	multi_mesh_instance.multimesh = multi_mesh
	multi_mesh_instance.cast_shadow = GeometryInstance3D.SHADOW_CASTING_SETTING_OFF
	starfield.add_child(multi_mesh_instance)


func _preload_effects() -> void:
	# Warm the explosion scene so impacts do not hitch mid-firefight.
	if ResourceLoader.exists("res://scenes/3d/explosion.tscn"):
		load("res://scenes/3d/explosion.tscn")


func _update_camera(delta: float) -> void:
	var player_ship := GameState.get_player_ship()
	if player_ship == null:
		return

	var t := GameState.get_interpolation_factor()
	var target_pos := player_ship.get_interpolated_position(t, GameState.get_extrapolation_ahead())
	var target_rot := player_ship.get_interpolated_rotation(t)

	# First person: the camera is rigidly bolted to the ship, which is never
	# rendered. Taking the basis straight from the ship rotation keeps the view
	# banked with the hull; look_at against world up instead snapped the camera
	# upside down every time the nose passed vertical.
	# Position and rotation are applied together with no extra smoothing. The
	# ship transform is already interpolated, so lagging the position behind it
	# only made the world slide past a camera that was fighting to catch up.
	camera.global_position = target_pos
	camera.global_basis = Basis(target_rot)

	# The star field keeps the viewport size so its pixel sizing stays correct at
	# any window size.
	var viewport_size := Vector2(get_viewport().get_visible_rect().size)
	for material in _star_materials:
		material.set_shader_parameter("viewport_px", viewport_size)

	# The star shell is centred on the viewer rather than left at the world
	# origin. At full throttle the ship covers the 30km shell in about a minute,
	# and a static starfield would then run out and leave an empty sky.
	starfield.global_position = camera.global_position

	# Advance the nebula by distance actually covered, so the backdrop moves
	# with the ship instead of drifting on a timer that ignores speed.
	_travel += player_ship.velocity.to_vector3() * delta
	_nebula_material.set_shader_parameter("travel", _travel)


func _update_ship_visuals(_delta: float) -> void:
	var t := GameState.get_interpolation_factor()
	var ahead := GameState.get_extrapolation_ahead()

	for ship_id in _ship_instances:
		var instance: Node3D = _ship_instances[ship_id]
		var ship := GameState.get_ship(ship_id)

		if ship == null:
			continue

		# Interpolate position and rotation. The node is placed directly rather
		# than letting ShipInstance smooth toward the snapshot itself, since
		# two smoothers on one transform pull the ship behind the camera.
		instance.global_position = ship.get_interpolated_position(t, ahead)
		instance.quaternion = ship.get_interpolated_rotation(t)

		# Update visual state (damage, engine glow, etc.)
		if instance.has_method("update_from_state"):
			instance.update_from_state(ship)


func _update_projectile_visuals(_delta: float) -> void:
	var t := GameState.get_interpolation_factor()
	var ahead := GameState.get_extrapolation_ahead()

	# Beams free themselves when they fade, so the dictionary can hold a
	# stale instance between that and the server retiring the projectile.
	for proj_id in _projectile_instances.keys():
		var raw = _projectile_instances[proj_id]
		if not is_instance_valid(raw):
			_projectile_instances.erase(proj_id)
			continue
		var instance: Node3D = raw
		if instance is BeamEffect3D:
			continue  # Beams are static origin-to-target shots that fade themselves.
		var proj: GameState.ProjectileState = GameState.projectiles.get(proj_id)

		if proj == null:
			continue

		instance.global_position = proj.get_interpolated_position(t, ahead)

		# Orient projectile in direction of travel
		var velocity: Vector3 = proj.velocity.to_vector3()
		if velocity.length_squared() > 0.1:
			instance.look_at(instance.global_position + velocity.normalized(), Vector3.UP)


func _update_hud() -> void:
	var ship := GameState.get_player_ship()
	if ship == null:
		return

	# Ship info
	ship_name_label.text = ship.name.to_upper() if not ship.name.is_empty() else "USS UNKNOWN"
	ship_class_label.text = ship.ship_class.replace("_", " ").capitalize()

	# Velocity and heading
	var velocity: Vector3 = ship.velocity.to_vector3()
	var speed := velocity.length()
	speed_label.text = "SPD: %.0f m/s" % speed

	var rotation := ship.rotation.to_quaternion()
	var heading := NavUtils.heading_deg(rotation)
	heading_label.text = "HDG: %03d°" % int(heading)

	# Shields
	var max_per_facing := 250.0
	if ship.max_shields > 0:
		max_per_facing = ship.max_shields / 4.0
	var fore_val: float = ship.shield_facings.get("fore", 0.0)
	var aft_val: float = ship.shield_facings.get("aft", 0.0)
	var port_val: float = ship.shield_facings.get("port", 0.0)
	var starboard_val: float = ship.shield_facings.get("starboard", 0.0)
	fore_shield.value = (fore_val / max_per_facing) * 100.0
	aft_shield.value = (aft_val / max_per_facing) * 100.0
	port_shield.value = (port_val / max_per_facing) * 100.0
	starboard_shield.value = (starboard_val / max_per_facing) * 100.0

	# Shield status
	if ship.shields_enabled:
		var shield_percent := 0.0
		if ship.max_shields > 0:
			shield_percent = ship.shields / ship.max_shields
		shield_status.text = "ONLINE"
		shield_status.add_theme_color_override("font_color", Colors.get_shield_color(shield_percent))
	else:
		shield_status.text = "OFFLINE"
		shield_status.add_theme_color_override("font_color", Colors.STATUS_OFFLINE)

	# Hull
	var hull_percent := 0.0
	if ship.max_hull > 0:
		hull_percent = (ship.hull_integrity / ship.max_hull) * 100.0
	hull_value.text = "%d%%" % int(hull_percent)
	hull_value.add_theme_color_override("font_color", Colors.get_health_color(hull_percent / 100.0))

	# Damage vignette based on hull
	if hull_percent < 50:
		damage_vignette.visible = true
		damage_vignette.color.a = (50.0 - hull_percent) / 100.0
	else:
		damage_vignette.visible = false


func _process_shake(delta: float) -> void:
	_shake_trauma = maxf(0.0, _shake_trauma - _shake_decay * delta)

	if _shake_trauma > 0:
		var shake := _shake_trauma * _shake_trauma  # Quadratic falloff

		camera_shake.position = Vector3(
			randf_range(-1, 1) * _shake_max_offset.x * shake,
			randf_range(-1, 1) * _shake_max_offset.y * shake,
			randf_range(-1, 1) * _shake_max_offset.z * shake
		)

		camera_shake.rotation = Vector3(
			randf_range(-1, 1) * _shake_max_rotation.x * shake,
			randf_range(-1, 1) * _shake_max_rotation.y * shake,
			randf_range(-1, 1) * _shake_max_rotation.z * shake
		)
	else:
		camera_shake.position = Vector3.ZERO
		camera_shake.rotation = Vector3.ZERO


func add_shake(amount: float) -> void:
	_shake_trauma = minf(1.0, _shake_trauma + amount)


func _on_connected() -> void:
	NavUtils.set_connection_state(disconnect_overlay, true)


func _on_disconnected() -> void:
	NavUtils.set_connection_state(disconnect_overlay, false)


func _on_ship_added(ship_id: String) -> void:
	if _ship_instances.has(ship_id):
		return

	var ship := GameState.get_ship(ship_id)
	if ship == null:
		return

	# Don't render player ship (we're looking from it)
	if ship.is_player:
		return

	var instance: Node3D
	if ResourceLoader.exists("res://scenes/3d/ship_instance.tscn"):
		instance = SHIP_SCENE.instantiate()
	else:
		# Fallback to simple mesh
		instance = _create_placeholder_ship(ship)

	ships_container.add_child(instance)
	instance.global_position = ship.position.to_vector3()
	_ship_instances[ship_id] = instance


func _on_ship_removed(ship_id: String) -> void:
	if not _ship_instances.has(ship_id):
		return

	var instance: Node3D = _ship_instances[ship_id]
	instance.queue_free()
	_ship_instances.erase(ship_id)


func _on_projectile_added(projectile_id: String) -> void:
	if _projectile_instances.has(projectile_id):
		return

	var proj = GameState.projectiles.get(projectile_id)
	if proj == null:
		return

	if proj.type == "phaser":
		_spawn_beam(projectile_id, proj)
		return

	var instance: Node3D
	if ResourceLoader.exists("res://scenes/3d/torpedo.tscn"):
		instance = TORPEDO_SCENE.instantiate()
	else:
		instance = _create_placeholder_projectile(proj)

	projectiles_container.add_child(instance)
	instance.global_position = proj.position.to_vector3()
	_projectile_instances[projectile_id] = instance


## Renders a phaser shot as a beam plus an impact flash. The beam fades and
## frees itself; when the server projectile expires there is nothing to detonate.
func _spawn_beam(projectile_id: String, proj) -> void:
	var origin: Vector3 = proj.position.to_vector3()
	var target_pos: Vector3 = origin + proj.velocity.to_vector3().normalized() * 500.0
	var target = GameState.get_ship(proj.target_id)
	if target != null:
		target_pos = target.position.to_vector3()

	var beam := BeamEffect3D.create_beam(origin, target_pos)
	effects_container.add_child(beam)
	_projectile_instances[projectile_id] = beam
	_spawn_explosion(target_pos)


func _on_projectile_removed(projectile_id: String) -> void:
	if not _projectile_instances.has(projectile_id):
		return

	var raw = _projectile_instances[projectile_id]
	_projectile_instances.erase(projectile_id)

	if not is_instance_valid(raw):
		return

	var instance: Node3D = raw
	if instance is BeamEffect3D:
		# The beam already flashed its impact and fades itself out.
		return

	# Spawn explosion at projectile location
	_spawn_explosion(instance.global_position)
	instance.queue_free()


func _on_alert_changed(level: String) -> void:
	if _alert_tween:
		_alert_tween.kill()

	match level:
		"red":
			alert_status.text = "RED ALERT"
			alert_status.add_theme_color_override("font_color", Colors.ALERT_RED)
			_start_alert_flash(Colors.ALERT_RED)
		"yellow":
			alert_status.text = "YELLOW ALERT"
			alert_status.add_theme_color_override("font_color", Colors.ALERT_YELLOW)
			_start_alert_flash(Colors.ALERT_YELLOW)
		_:
			alert_status.text = "CONDITION GREEN"
			alert_status.add_theme_color_override("font_color", Colors.ALERT_GREEN)
			alert_overlay.visible = false


func _start_alert_flash(color: Color) -> void:
	if _alert_tween:
		_alert_tween.kill()
	_alert_tween = NavUtils.start_alert_flash(self, alert_overlay, color, 0.12, 0.4)


func _create_placeholder_ship(ship) -> Node3D:
	var node := Node3D.new()

	# Simple box mesh for now
	var mesh_instance := MeshInstance3D.new()
	var box := BoxMesh.new()

	# Scale based on ship class
	var dims := Vector3(15, 6, 40)
	match ship.ship_class:
		"enemy_dreadnought":
			dims = Vector3(30, 10, 80)
		"player_cruiser":
			dims = Vector3(20, 8, 50)
		"enemy_frigate":
			dims = Vector3(12, 5, 30)
	box.size = dims

	var material := StandardMaterial3D.new()
	material.albedo_color = Color(0.4, 0.45, 0.5)
	material.metallic = 0.7
	material.roughness = 0.4
	box.material = material

	mesh_instance.mesh = box
	node.add_child(mesh_instance)

	# Add engine glow
	var engine_light := OmniLight3D.new()
	engine_light.light_color = Colors.ENGINE_GLOW
	engine_light.light_energy = 2.0
	engine_light.omni_range = 15.0
	engine_light.position = Vector3(0, 0, box.size.z / 2 + 2)
	node.add_child(engine_light)

	return node


func _create_placeholder_projectile(proj) -> Node3D:
	var node := Node3D.new()

	var mesh_instance := MeshInstance3D.new()
	var sphere := SphereMesh.new()
	sphere.radius = 1.5
	sphere.height = 3.0

	var material := StandardMaterial3D.new()
	material.albedo_color = Colors.TORPEDO
	material.emission_enabled = true
	material.emission = Colors.TORPEDO
	material.emission_energy_multiplier = 3.0
	sphere.material = material

	mesh_instance.mesh = sphere
	node.add_child(mesh_instance)

	# Add light
	var light := OmniLight3D.new()
	light.light_color = Colors.TORPEDO
	light.light_energy = 2.0
	light.omni_range = 10.0
	node.add_child(light)

	return node


func _spawn_explosion(position: Vector3) -> void:
	if ResourceLoader.exists("res://scenes/3d/explosion.tscn"):
		var explosion := EXPLOSION_SCENE.instantiate()
		effects_container.add_child(explosion)
		explosion.global_position = position
	else:
		# Simple flash effect
		var light := OmniLight3D.new()
		light.light_color = Colors.EXPLOSION_CORE
		light.light_energy = 10.0
		light.omni_range = 50.0
		light.global_position = position
		effects_container.add_child(light)

		# Fade out and remove
		var tween := create_tween()
		tween.tween_property(light, "light_energy", 0.0, 0.5)
		tween.tween_callback(light.queue_free)

	# Add screen shake for nearby explosions
	var player_ship := GameState.get_player_ship()
	if player_ship:
		var distance := position.distance_to(player_ship.position.to_vector3())
		if distance < 500:
			add_shake(clampf(1.0 - distance / 500.0, 0.1, 0.6))


func _update_debug_info() -> void:
	%FPSLabel.text = "FPS: %d" % Engine.get_frames_per_second()
	%ShipsLabel.text = "Ships: %d  Objects: %d" % [_ship_instances.size(), _object_instances.size()]
	%ProjectilesLabel.text = "Projectiles: %d" % _projectile_instances.size()
	%CameraLabel.text = "Cam: %.0f, %.0f, %.0f" % [camera.global_position.x, camera.global_position.y, camera.global_position.z]
