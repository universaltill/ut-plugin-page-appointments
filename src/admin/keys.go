package admin

// View ids (the manifest entries' "view" values).
const (
	ViewResources = "appointments.resources"
	ViewServices  = "appointments.services"
	ViewHours     = "appointments.hours"
	ViewTimeOff   = "appointments.timeoff"
	ViewSettings  = "appointments.settings"
	// ViewTypes is appointment types and protected times (ut-docs#8342).
	ViewTypes = "appointments.types"
)

// Actions.
const (
	ActSaveResource  = "save_resource"
	ActSaveService   = "save_service"
	ActShowResource  = "show_resource"
	ActShowHours     = "show_hours"
	ActAddHours      = "add_hours"
	ActClearHours    = "clear_hours"
	ActAddTimeOff    = "add_time_off"
	ActRemoveTimeOff = "remove_time_off"
	ActSaveSettings  = "save_settings"
	ActSaveType      = "save_type"
	ActAddBlock      = "add_block"
	ActRemoveBlock   = "remove_block"
	// Breaks and rotating weeks (Hours page).
	ActAddBreak     = "add_break"
	ActClearBreaks  = "clear_breaks"
	ActStartRota    = "start_rota"
	ActAddRotaHours = "add_rota_hours"
	ActClearRotaDay = "clear_rota_day"
	ActStopRota     = "stop_rota"
)

// KeyOverrideReasonHint is the hint under the conflict-override reason field
// (appointment-v1 section 1, binding): "Do not write client or health
// details". The calendar slice uses it; it lives here with the other keys.
const KeyOverrideReasonHint = "appointments.override.reason_hint"

const (
	kTitleResources = "appointments.admin.resources.title"
	kTitleServices  = "appointments.admin.services.title"
	kTitleHours     = "appointments.admin.hours.title"
	kTitleTimeOff   = "appointments.admin.timeoff.title"
	kTitleSettings  = "appointments.admin.settings.title"
	kTitleTypes     = "appointments.admin.types.title"
)
