extends SpaceObjectVisual
## Builds a loose cloud from the authored billboard quad. Each nebula keeps a
## stable layout and tint variation because the seed comes from the object id.

@onready var clouds: Node3D = $Clouds
@onready var cloud_template: MeshInstance3D = $Clouds/Cloud


func _apply_visual() -> void:
	cloud_template.visible = false

	var rng := RandomNumberGenerator.new()
	rng.seed = hash(str(object_data.get("id", "")))

	for i in 4:
		var cloud := cloud_template.duplicate() as MeshInstance3D
		cloud.visible = true

		var tint := object_color.lerp(Color(0.42, 0.58, 1.0), rng.randf_range(0.0, 0.35))
		var material := cloud.get_active_material(0).duplicate() as BaseMaterial3D
		material.albedo_color = Color(tint.r, tint.g, tint.b, rng.randf_range(0.10, 0.18))
		cloud.material_override = material

		var size := rng.randf_range(1.0, 1.6)
		cloud.scale = Vector3(size, size, 1.0)
		cloud.position = Vector3(
			rng.randf_range(-0.25, 0.25),
			rng.randf_range(-0.2, 0.2),
			rng.randf_range(-0.25, 0.25)
		)
		clouds.add_child(cloud)
