extends SpaceObjectVisual
## Planet and moon visual. Atmosphere colour is authored per object in the
## system file, so the scene only decides whether a shell exists.

@onready var atmosphere: MeshInstance3D = $Atmosphere


func _apply_visual() -> void:
	var custom = object_data.get("data", {})
	if not (custom is Dictionary) or not custom.has("atmosphere"):
		atmosphere.visible = false
		return

	atmosphere.visible = true
	tint_mesh(atmosphere, Colors.from_hex(custom["atmosphere"], object_color))
