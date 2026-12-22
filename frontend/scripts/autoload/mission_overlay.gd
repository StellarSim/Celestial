extends CanvasLayer
## Full-screen mission interlock: stations are dark with no mission, and stay
## dark after a failure once the failure banner has had its few seconds.

const OUTCOME_BANNER_SECONDS := 8.0

@onready var root: Control = $Root
@onready var backdrop: ColorRect = $Root/Backdrop
@onready var title: Label = %Title
@onready var subtitle: Label = %Subtitle
@onready var hint: Label = %Hint

var _last_status: String = ""
var _outcome_until: float = 0.0
var _outcome_reason: String = ""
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
	if _last_status in ["failed", "complete"]:
		_outcome_until = _now() + OUTCOME_BANNER_SECONDS
	else:
		_outcome_until = 0.0
	if _last_status == "active":
		_outcome_reason = ""


func _on_mission_event(event_name: String, data: Dictionary) -> void:
	if event_name in ["mission_lose", "mission_win"]:
		_outcome_reason = str(data.get("reason", ""))


func _current_mode() -> String:
	if NetworkClient.state != NetworkClient.ConnectionState.REGISTERED:
		return "hidden"
	if GameState.client_role == "gm":
		return "hidden"
	match GameState.mission_status:
		"failed":
			return "failed" if _now() < _outcome_until else "offline"
		"complete":
			return "complete" if _now() < _outcome_until else "offline"
		"none":
			return "offline"
		_:
			return "hidden"


func _render(mode: String) -> void:
	root.visible = mode != "hidden"
	if mode == "hidden":
		return
	match mode:
		"failed":
			backdrop.color = Color(0.06, 0.01, 0.015, 0.94)
			title.text = "MISSION FAILED"
			title.add_theme_color_override("font_color", Colors.ALERT_RED)
			subtitle.text = _outcome_reason if not _outcome_reason.is_empty() else "The mission is over."
			hint.text = "AWAITING COMMAND AUTHORIZATION"
		"complete":
			backdrop.color = Color(0.01, 0.035, 0.02, 0.94)
			title.text = "MISSION COMPLETE"
			title.add_theme_color_override("font_color", Colors.STATUS_ONLINE)
			subtitle.text = _outcome_reason if not _outcome_reason.is_empty() else "All objectives resolved."
			hint.text = "AWAITING COMMAND AUTHORIZATION"
		_:
			backdrop.color = Color(0.01, 0.02, 0.03, 0.92)
			title.text = "SYSTEM OFFLINE"
			title.add_theme_color_override("font_color", Colors.ALERT_YELLOW)
			if GameState.mission_status == "failed":
				subtitle.text = _outcome_reason if not _outcome_reason.is_empty() else "Previous mission failed."
				hint.text = "AWAITING COMMAND AUTHORIZATION"
			elif GameState.mission_status == "complete":
				subtitle.text = _outcome_reason if not _outcome_reason.is_empty() else "Previous mission complete."
				hint.text = "AWAITING COMMAND AUTHORIZATION"
			else:
				subtitle.text = "No mission in progress."
				hint.text = "AWAITING MISSION ASSIGNMENT"


func _now() -> float:
	return Time.get_ticks_msec() / 1000.0
