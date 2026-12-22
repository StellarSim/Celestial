extends Node3D
class_name SpaceObjectVisual
## Shared setup for authored space-object scenes. The server supplies the
## radius, colour and optional data; each scene supplies the meshes and any
## per-visual behaviour.

@export var base_radius: float = 1.0
@export var min_radius: float = 0.0
@export var spin_speed: float = 0.0
@export var spin_axis: Vector3 = Vector3.UP
@export var pulse_speed: float = 0.0
@export var pulse_amount: float = 0.0
@export var light_energy: float = 0.0
@export var light_range_multiplier: float = 0.0
@export var show_label: bool = true
@export var label_inside: bool = false

var object_data: Dictionary = {}
var object_radius: float = 1.0
var object_color: Color = Color.WHITE

var _spin_node: Node3D = null
var _pulse_node: Node3D = null
var _pulse_base_scale := Vector3.ONE
var _pulse_time := 0.0


func _ready() -> void:
	_spin_node = get_node_or_null("Spin") as Node3D
	_pulse_node = get_node_or_null("Pulse") as Node3D
	if _pulse_node != null:
		_pulse_base_scale = _pulse_node.scale
	set_process(spin_speed != 0.0 or pulse_speed != 0.0)


func setup(data: Dictionary, radius: float, color: Color) -> void:
	object_data = data
	object_radius = radius
	object_color = color

	var effective_radius := maxf(radius, min_radius)
	scale = Vector3.ONE * (effective_radius / maxf(base_radius, 0.001))

	_apply_tint()
	_apply_light()
	_apply_visual()


func _process(delta: float) -> void:
	if spin_speed != 0.0:
		var node := _spin_node if _spin_node != null else self
		node.rotate(spin_axis.normalized(), spin_speed * delta)

	if pulse_speed != 0.0 and _pulse_node != null:
		_pulse_time += delta
		var amount := 1.0 + sin(_pulse_time * pulse_speed) * pulse_amount
		_pulse_node.scale = _pulse_base_scale * amount


func get_label_offset(radius: float) -> float:
	if label_inside:
		return radius * 0.18
	return radius + maxf(radius * 0.18, 45.0)


func _apply_visual() -> void:
	pass


func _apply_tint() -> void:
	for node in find_children("*", "MeshInstance3D", true, false):
		var mesh := node as MeshInstance3D
		if mesh.has_meta("tint"):
			tint_mesh(mesh, object_color)

	for node in find_children("*", "OmniLight3D", true, false):
		var light := node as OmniLight3D
		if light.has_meta("tint"):
			light.light_color = object_color


func _apply_light() -> void:
	if light_energy <= 0.0 and light_range_multiplier <= 0.0:
		return
	var effective_radius := maxf(object_radius, min_radius)
	for node in find_children("*", "OmniLight3D", true, false):
		var light := node as OmniLight3D
		if light_energy > 0.0:
			light.light_energy = light_energy
		if light_range_multiplier > 0.0:
			light.omni_range = effective_radius * light_range_multiplier


func tint_mesh(mesh: MeshInstance3D, color: Color, keep_alpha: bool = true) -> void:
	var material := mesh.material_override
	if material == null:
		material = mesh.get_surface_override_material(0)
	if material == null and mesh.mesh != null and mesh.mesh.get_surface_count() > 0:
		material = mesh.get_active_material(0)
	if material == null:
		return

	var tinted := material.duplicate() as BaseMaterial3D
	if tinted == null:
		return

	var alpha := tinted.albedo_color.a if keep_alpha else color.a
	tinted.albedo_color = Color(color.r, color.g, color.b, alpha)
	if tinted.emission_enabled:
		tinted.emission = color

	if mesh.material_override != null:
		mesh.material_override = tinted
	else:
		mesh.set_surface_override_material(0, tinted)
