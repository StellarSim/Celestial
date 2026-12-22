extends SpaceObjectVisual
## Populates the belt's MultiMesh from the object's radius. Rock placement is
## seeded from the object id so a system reload produces the same belt.

@onready var rocks: MultiMeshInstance3D = $Rocks


func _apply_visual() -> void:
	var multimesh := rocks.multimesh
	if multimesh == null:
		return

	_tint_rocks(multimesh)

	var rng := RandomNumberGenerator.new()
	rng.seed = hash(str(object_data.get("id", "")))

	for i in multimesh.instance_count:
		var angle := rng.randf_range(0.0, TAU)
		var distance := rng.randf_range(0.62, 1.08)
		var height := rng.randf_range(-1.0, 1.0) * 0.035
		var position := Vector3(cos(angle) * distance, height, sin(angle) * distance)

		var size := rng.randf_range(0.006, 0.022)
		var basis := Basis().rotated(
			Vector3(rng.randf(), rng.randf(), rng.randf()).normalized(),
			rng.randf_range(0.0, TAU)
		)
		basis = basis.scaled(Vector3(size, size * rng.randf_range(0.6, 1.1), size))
		multimesh.set_instance_transform(i, Transform3D(basis, position))


func _tint_rocks(multimesh: MultiMesh) -> void:
	var mesh := multimesh.mesh
	if mesh == null:
		return

	var material := mesh.surface_get_material(0) as BaseMaterial3D
	if material == null:
		return

	var tinted := material.duplicate() as BaseMaterial3D
	tinted.albedo_color = Color(object_color.r, object_color.g, object_color.b, tinted.albedo_color.a)
	rocks.material_override = tinted
