extends CanvasLayer
## Full-screen mission interlock: stations are dark with no mission, and stay
## dark after a failure once the failure banner has had its few seconds.

const FAILURE_BANNER_SECONDS := 4.0

@onready var root: Control = $Root
@onready var backdrop: ColorRect = $Root/Backdrop
@onready var title: Label = %Title
@onready var subtitle: Label = %Subtitle
@onready var hint: Label = %Hint

var _last_status: String = ""
var _failure_until: float = 0.0
var _failure_reason: String = ""
var _mode: String = ""


func _ready() -> void:
	GameState.mission_event.connect(_on_mission_event)
	root.visible = false


func _process(_delta: float) -> void:
	_track_status()
	var mode := _current_mode()
	if mode != _mode:
		_mode = mode
		_render(mode)


func _track_status() -> void:
	if GameState.mission_status == _last_status:
		return
	_last_status = GameState.mission_status
	if _last_status == "failed":
		_failure_until = _now() + FAILURE_BANNER_SECONDS
	else:
		_failure_until = 0.0
	if _last_status == "active":
		_failure_reason = ""


func _on_mission_event(event_name: String, data: Dictionary) -> void:
	if event_name == "mission_lose":
		_failure_reason = str(data.get("reason", ""))


func _current_mode() -> String:
	if NetworkClient.state != NetworkClient.ConnectionState.REGISTERED:
		return "hidden"
	if GameState.client_role == "gm":
		return "hidden"
	match GameState.mission_status:
		"failed":
			return "failed" if _now() < _failure_until else "offline"
		"none":
			return "offline"
		_:
			return "hidden"


func _render(mode: String) -> void:
	root.visible = mode != "hidden"
	if mode == "hidden":
		return
	if mode == "failed":
		backdrop.color = Color(0.06, 0.01, 0.015, 0.94)
		title.text = "MISSION FAILED"
		title.add_theme_color_override("font_color", Colors.ALERT_RED)
		subtitle.text = _failure_reason if not _failure_reason.is_empty() else "The mission is over."
		hint.text = "AWAITING COMMAND AUTHORIZATION"
	else:
		backdrop.color = Color(0.01, 0.02, 0.03, 0.92)
		title.text = "SYSTEM OFFLINE"
		title.add_theme_color_override("font_color", Colors.ALERT_YELLOW)
		if GameState.mission_status == "failed":
			subtitle.text = _failure_reason if not _failure_reason.is_empty() else "Previous mission failed."
			hint.text = "AWAITING COMMAND AUTHORIZATION"
		else:
			subtitle.text = "No mission in progress."
			hint.text = "AWAITING MISSION ASSIGNMENT"


func _now() -> float:
	return Time.get_ticks_msec() / 1000.0
