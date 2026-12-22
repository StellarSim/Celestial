extends Node3D
class_name SpaceObject3D
## Authored universe object. The server owns identity, placement and colour;
## the visual scene named by the object's `visual` field owns the meshes.

const VISUAL_DIR := "res://scenes/3d/space_objects/"
const FALLBACK_VISUAL := "generic"

static var _visual_cache: Dictionary = {}

@onready var visual_root: Node3D = $Visual
@onready var label: Label3D = $Label

var object_id: String = ""
var object_data: Dictionary = {}
var visual: SpaceObjectVisual = null


func setup(data: Dictionary) -> void:
	object_data = data
	object_id = str(data.get("id", ""))

	var radius := maxf(float(data.get("radius", 20.0)), 1.0)
	var color := _custom_tint(data, Colors.from_hex(data.get("color", "")))
	var visual_name := str(data.get("visual", FALLBACK_VISUAL))

	visual = _instantiate_visual(visual_name)
	if visual == null:
		return

	visual_root.add_child(visual)
	visual.setup(data, radius, color)

	label.visible = false
	var object_name := str(data.get("name", ""))
	if visual.show_label and not object_name.is_empty():
		label.text = object_name
		label.position = Vector3(0.0, visual.get_label_offset(radius), 0.0)
		label.visible = true


func _instantiate_visual(visual_name: String) -> SpaceObjectVisual:
	var scene := _load_visual(_visual_path(visual_name))
	if scene == null:
		return null

	var instance := scene.instantiate()
	if instance is SpaceObjectVisual:
		return instance

	instance.queue_free()
	return null


func _load_visual(path: String) -> PackedScene:
	if _visual_cache.has(path):
		return _visual_cache[path] as PackedScene

	var scene: PackedScene = null
	if ResourceLoader.exists(path):
		scene = load(path) as PackedScene

	if scene == null:
		var fallback_path := VISUAL_DIR + FALLBACK_VISUAL + ".tscn"
		if ResourceLoader.exists(fallback_path):
			scene = load(fallback_path) as PackedScene

	_visual_cache[path] = scene
	return scene


func _visual_path(visual_name: String) -> String:
	if visual_name.is_empty() or not visual_name.is_valid_identifier():
		return VISUAL_DIR + FALLBACK_VISUAL + ".tscn"
	return VISUAL_DIR + visual_name + ".tscn"


func _custom_tint(data: Dictionary, fallback: Color) -> Color:
	var custom = data.get("data", {})
	if custom is Dictionary and custom.has("tint"):
		return Colors.from_hex(custom["tint"], fallback)
	return fallback
