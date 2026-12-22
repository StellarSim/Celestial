extends SpaceObjectVisual
## Scatters authored wreckage chunks with a stable layout per object.

@onready var chunks: Node3D = $Chunks
@onready var chunk_template: MeshInstance3D = $Chunks/Chunk


func _apply_visual() -> void:
	chunk_template.visible = false

	var rng := RandomNumberGenerator.new()
	rng.seed = hash(str(object_data.get("id", "")))

	for i in 7:
		var chunk := chunk_template.duplicate() as MeshInstance3D
		chunk.visible = true

		chunk.position = Vector3(
			rng.randf_range(-1.0, 1.0) * 2.0,
			rng.randf_range(-1.0, 1.0),
			rng.randf_range(-1.0, 1.0) * 2.0
		)
		chunk.rotation = Vector3(
			rng.randf_range(0.0, TAU),
			rng.randf_range(0.0, TAU),
			rng.randf_range(0.0, TAU)
		)

		var size := rng.randf_range(0.5, 1.5)
		chunk.scale = Vector3(size, size * rng.randf_range(0.6, 1.0), size * rng.randf_range(0.8, 1.2))

		var material := chunk.get_active_material(0).duplicate() as BaseMaterial3D
		var tint := object_color.darkened(rng.randf_range(0.0, 0.35))
		material.albedo_color = Color(tint.r, tint.g, tint.b, material.albedo_color.a)
		chunk.material_override = material

		chunks.add_child(chunk)
