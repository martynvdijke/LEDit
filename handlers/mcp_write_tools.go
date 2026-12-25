package handlers

func mcpStr(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}
func mcpInt(desc string, min, max int) map[string]any {
	m := map[string]any{"type": "integer", "description": desc}
	if min != 0 || max != 0 {
		m["minimum"] = min
		m["maximum"] = max
	}
	return m
}
func mcpBool(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}
func mcpObj(desc string) map[string]any {
	return map[string]any{"type": "object", "description": desc}
}
func mcpArr(desc string) map[string]any {
	return map[string]any{"type": "array", "description": desc, "items": map[string]any{}}
}
func mcpID() map[string]any { return mcpInt("Record ID.", 1, 0) }

func mcpWriteTool(name, desc string, props map[string]any, required ...string) map[string]any {
	return map[string]any{"name": name, "description": desc, "inputSchema": mcpInputSchema(props, required...)}
}

func mcpWriteToolDefinitions() []map[string]any {
	return []map[string]any{
		// Operational tools
		mcpWriteTool("feed_next", "Advance the shared feed to the next source.", map[string]any{}),
		mcpWriteTool("feed_pause", "Pause the shared feed rotation.", map[string]any{}),
		mcpWriteTool("feed_resume", "Resume the shared feed rotation.", map[string]any{}),
		mcpWriteTool("set_feed_priority", "Publish a priority feed notification/message.", map[string]any{
			"title": mcpStr("Notification title."), "message": mcpStr("Notification message."),
		}, "title", "message"),
		mcpWriteTool("dismiss_feed_alarm", "Dismiss the active wake alarm for the current occurrence.", map[string]any{}),
		mcpWriteTool("resolve_incident", "Resolve one active incident by ID.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("resolve_all_incidents", "Resolve every active incident.", map[string]any{}),
		mcpWriteTool("preview_scene", "Transiently preview a scene's actions for 15 seconds.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("set_device_brightness", "Set a device's manual brightness override (0-100).", map[string]any{
			"device_id": mcpID(), "level": mcpInt("Brightness 0-100.", 0, 100),
		}, "device_id", "level"),
		mcpWriteTool("select_device_content", "Select a device's content using the shared grammar (playlist:<id>, scene:<id>, source:<type>:<id>).", map[string]any{
			"device_id": mcpID(), "target": mcpStr("Selection target."),
		}, "device_id", "target"),
		mcpWriteTool("send_device_message", "Send an immediate priority message to one device.", map[string]any{
			"device_id": mcpID(), "text": mcpStr("Message text (max 255 chars)."), "ttl_seconds": mcpInt("Optional TTL in seconds (0 = default).", 0, 3600),
		}, "device_id", "text"),
		mcpWriteTool("simulate_eventrule", "Simulate an event rule and return the instantaneous evaluation snapshot.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("execute_control", "Execute a configured datasource control action.", map[string]any{
			"source_type": mcpStr("Configured source type (e.g. homeassistant)."), "source_id": mcpInt("Source ID (0 for builtins).", 0, 0),
			"action": mcpStr("Action name from the control catalog."), "params": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
		}, "source_type", "action"),
		mcpWriteTool("approve_guest_photo", "Approve a pending guest photo and add it to the image library.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("reject_guest_photo", "Reject a guest photo and remove its stored file.", map[string]any{"id": mcpID()}, "id"),

		// Playlists
		mcpWriteTool("get_playlist", "Get one playlist.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_playlist", "Create a playlist.", map[string]any{
			"name": mcpStr("Playlist name."), "enabled": mcpBool("Enabled state (default true)."),
			"items": mcpArr("Playlist items array."), "schedule_windows": mcpArr("Schedule windows array."),
		}, "name"),
		mcpWriteTool("update_playlist", "Update a playlist (provided fields replace values).", map[string]any{
			"id": mcpID(), "name": mcpStr("Playlist name."), "enabled": mcpBool("Enabled state."),
			"items": mcpArr("Playlist items array."), "schedule_windows": mcpArr("Schedule windows array."),
		}, "id"),
		mcpWriteTool("delete_playlist", "Delete a playlist.", map[string]any{"id": mcpID()}, "id"),

		// Scenes
		mcpWriteTool("get_scene", "Get one ambient scene.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_scene", "Create an ambient scene.", map[string]any{
			"name": mcpStr("Scene name."), "enabled": mcpBool("Enabled state."), "priority": mcpInt("Priority.", 0, 0),
			"ttl_seconds": mcpInt("TTL 0-86400.", 0, 86400), "triggers": mcpArr("Trigger groups array."), "actions": mcpObj("Scene actions object."),
		}, "name"),
		mcpWriteTool("update_scene", "Update an ambient scene.", map[string]any{
			"id": mcpID(), "name": mcpStr("Scene name."), "enabled": mcpBool("Enabled state."), "priority": mcpInt("Priority.", 0, 0),
			"ttl_seconds": mcpInt("TTL 0-86400.", 0, 86400), "triggers": mcpArr("Trigger groups array."), "actions": mcpObj("Scene actions object."),
		}, "id"),
		mcpWriteTool("delete_scene", "Delete an ambient scene.", map[string]any{"id": mcpID()}, "id"),

		// Wake alarms
		mcpWriteTool("list_alarms", "List wake alarms.", map[string]any{"limit": mcpLimitSchema()}),
		mcpWriteTool("get_alarm", "Get one wake alarm.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_alarm", "Create a wake alarm.", map[string]any{
			"name": mcpStr("Alarm name."), "enabled": mcpBool("Enabled state."), "days": mcpArr("Weekday integers 0-6 (0=Sunday)."),
			"start": mcpStr("Start HH:MM."), "end": mcpStr("End HH:MM."), "wake_source_type": mcpStr("Wake source type."),
			"wake_source_id": mcpInt("Wake source ID.", 0, 0), "brightness_enabled": mcpBool("Enable brightness ramp."),
			"brightness_start": mcpInt("Start brightness 0-100.", 0, 100), "brightness_end": mcpInt("End brightness 0-100.", 0, 100),
			"brightness_ramp_seconds": mcpInt("Ramp seconds 0-3600.", 0, 3600),
		}, "name", "days", "start", "end", "wake_source_type", "wake_source_id"),
		mcpWriteTool("update_alarm", "Update a wake alarm.", map[string]any{
			"id": mcpID(), "name": mcpStr("Alarm name."), "enabled": mcpBool("Enabled state."), "days": mcpArr("Weekday integers 0-6."),
			"start": mcpStr("Start HH:MM."), "end": mcpStr("End HH:MM."), "wake_source_type": mcpStr("Wake source type."),
			"wake_source_id": mcpInt("Wake source ID.", 0, 0), "brightness_enabled": mcpBool("Enable brightness ramp."),
			"brightness_start": mcpInt("Start brightness 0-100.", 0, 100), "brightness_end": mcpInt("End brightness 0-100.", 0, 100),
			"brightness_ramp_seconds": mcpInt("Ramp seconds 0-3600.", 0, 3600),
		}, "id"),
		mcpWriteTool("delete_alarm", "Delete a wake alarm.", map[string]any{"id": mcpID()}, "id"),

		// Schedules
		mcpWriteTool("get_schedule", "Get one schedule.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_schedule", "Create a schedule.", map[string]any{
			"name": mcpStr("Schedule name."), "time_range": mcpStr("Time range like 08:00-12:00."), "enabled": mcpBool("Enabled state."),
		}, "name"),
		mcpWriteTool("update_schedule", "Update a schedule.", map[string]any{
			"id": mcpID(), "name": mcpStr("Schedule name."), "time_range": mcpStr("Time range."), "enabled": mcpBool("Enabled state."),
		}, "id"),
		mcpWriteTool("delete_schedule", "Delete a schedule.", map[string]any{"id": mcpID()}, "id"),

		// Event rules
		mcpWriteTool("list_event_rules", "List event rules.", map[string]any{"limit": mcpLimitSchema()}),
		mcpWriteTool("get_event_rule", "Get one event rule.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_event_rule", "Create an event rule.", map[string]any{
			"name": mcpStr("Rule name."), "enabled": mcpBool("Enabled state."), "source_type": mcpStr("Target source type."),
			"source_id": mcpInt("Target source ID.", 0, 0), "condition": mcpObj("Condition JSON object."), "state_path": mcpStr("Optional state path."),
			"check_interval_seconds": mcpInt("Check interval >= 5.", 5, 0), "cooldown_seconds": mcpInt("Cooldown >= 0.", 0, 0),
			"for_seconds": mcpInt("Hold seconds.", 0, 0), "trigger_kind": mcpStr("condition or sequence."), "sequence": mcpStr("Sequence JSON string."),
			"then_actions": mcpObj("Then action JSON object."),
		}, "name", "source_type", "source_id"),
		mcpWriteTool("update_event_rule", "Update an event rule.", map[string]any{
			"id": mcpID(), "name": mcpStr("Rule name."), "enabled": mcpBool("Enabled state."), "source_type": mcpStr("Target source type."),
			"source_id": mcpInt("Target source ID.", 0, 0), "condition": mcpObj("Condition JSON object."), "state_path": mcpStr("Optional state path."),
			"check_interval_seconds": mcpInt("Check interval >= 5.", 5, 0), "cooldown_seconds": mcpInt("Cooldown >= 0.", 0, 0),
			"for_seconds": mcpInt("Hold seconds.", 0, 0), "trigger_kind": mcpStr("condition or sequence."), "sequence": mcpStr("Sequence JSON string."),
			"then_actions": mcpObj("Then action JSON object."),
		}, "id"),
		mcpWriteTool("delete_event_rule", "Delete an event rule.", map[string]any{"id": mcpID()}, "id"),

		// Devices (secret-free operational settings only)
		mcpWriteTool("get_device", "Get one device's non-secret settings.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_device", "Create a device's non-secret settings (credentials and provisioning are excluded).", map[string]any{
			"name": mcpStr("Device name."), "width": mcpInt("Width px 1-512.", 1, 512), "height": mcpInt("Height px 1-512.", 1, 512),
			"panel_cols": mcpInt("Chained panels.", 1, 64), "panel_gap": mcpInt("Panel gap px.", 0, 256),
			"enabled": mcpBool("Enabled state."), "refresh_interval": mcpInt("Refresh seconds.", 1, 86400),
			"group_id": mcpInt("Optional group ID.", 1, 0), "content_mode": mcpStr("global, playlist or scheduled."),
			"playlist_id": mcpInt("Optional playlist ID.", 1, 0), "fallback_playlist_id": mcpInt("Optional fallback playlist ID.", 1, 0),
			"scheduled_playlist_ids": mcpArr("Scheduled candidate playlist IDs."),
			"brightness_enabled":     mcpBool("Enable brightness schedules."), "brightness_schedules": mcpArr("Brightness windows."),
			"brightness_sensor_config": mcpObj("Optional sensor config."),
			"overlay_enabled":          mcpBool("Enable overlay."), "overlay_position": mcpStr("top or bottom."), "overlay_height": mcpInt("Overlay height.", 1, 512),
			"overlay_text": mcpStr("Overlay text."), "overlay_speed_px": mcpInt("Overlay speed.", 0, 0),
			"overlay_bg": mcpStr("Overlay background hex."), "overlay_fg": mcpStr("Overlay foreground hex."),
		}, "name"),
		mcpWriteTool("update_device", "Update a device's non-secret settings.", map[string]any{
			"id": mcpID(), "name": mcpStr("Device name."), "width": mcpInt("Width px 1-512.", 1, 512), "height": mcpInt("Height px 1-512.", 1, 512),
			"panel_cols": mcpInt("Chained panels.", 1, 64), "panel_gap": mcpInt("Panel gap px.", 0, 256),
			"enabled": mcpBool("Enabled state."), "refresh_interval": mcpInt("Refresh seconds.", 1, 86400),
			"group_id": mcpInt("Optional group ID (0 clears group).", 0, 0), "content_mode": mcpStr("global, playlist or scheduled."),
			"playlist_id": mcpInt("Optional playlist ID (0 clears).", 0, 0), "fallback_playlist_id": mcpInt("Optional fallback playlist ID (0 clears).", 0, 0),
			"scheduled_playlist_ids": mcpArr("Scheduled candidate playlist IDs."),
			"brightness_enabled":     mcpBool("Enable brightness schedules."), "brightness_schedules": mcpArr("Brightness windows."),
			"overlay_enabled": mcpBool("Enable overlay."), "overlay_position": mcpStr("top or bottom."), "overlay_height": mcpInt("Overlay height.", 1, 512),
			"overlay_text": mcpStr("Overlay text."), "overlay_speed_px": mcpInt("Overlay speed.", 0, 0),
			"overlay_bg": mcpStr("Overlay background hex."), "overlay_fg": mcpStr("Overlay foreground hex."),
		}, "id"),
		mcpWriteTool("delete_device", "Delete a device and stop its transports.", map[string]any{"id": mcpID()}, "id"),

		// Device groups
		mcpWriteTool("get_device_group", "Get one device group.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_device_group", "Create a device group.", map[string]any{
			"name": mcpStr("Group name (1-64 chars)."), "description": mcpStr("Description."), "content_mode": mcpStr("global, playlist or scheduled."),
			"playlist_id": mcpInt("Optional playlist ID.", 1, 0), "fallback_playlist_id": mcpInt("Optional fallback playlist ID.", 1, 0),
			"scheduled_playlist_ids": mcpArr("Scheduled candidate playlist IDs."),
			"brightness_enabled":     mcpBool("Enable brightness schedules."), "brightness_schedules": mcpArr("Brightness windows."),
			"overlay_enabled": mcpBool("Enable overlay."), "overlay_position": mcpStr("top or bottom."), "overlay_height": mcpInt("Overlay height.", 1, 512),
			"overlay_text": mcpStr("Overlay text."), "overlay_speed_px": mcpInt("Overlay speed.", 0, 0),
			"overlay_bg": mcpStr("Overlay background hex."), "overlay_fg": mcpStr("Overlay foreground hex."),
		}, "name"),
		mcpWriteTool("update_device_group", "Update a device group.", map[string]any{
			"id": mcpID(), "name": mcpStr("Group name."), "description": mcpStr("Description."), "content_mode": mcpStr("global, playlist or scheduled."),
			"playlist_id": mcpInt("Optional playlist ID (0 clears).", 0, 0), "fallback_playlist_id": mcpInt("Optional fallback playlist ID (0 clears).", 0, 0),
			"scheduled_playlist_ids": mcpArr("Scheduled candidate playlist IDs."),
			"brightness_enabled":     mcpBool("Enable brightness schedules."), "brightness_schedules": mcpArr("Brightness windows."),
			"overlay_enabled": mcpBool("Enable overlay."), "overlay_position": mcpStr("top or bottom."), "overlay_height": mcpInt("Overlay height.", 1, 512),
			"overlay_text": mcpStr("Overlay text."), "overlay_speed_px": mcpInt("Overlay speed.", 0, 0),
			"overlay_bg": mcpStr("Overlay background hex."), "overlay_fg": mcpStr("Overlay foreground hex."),
		}, "id"),
		mcpWriteTool("delete_device_group", "Delete a device group (member devices keep existing but lose the group link).", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("add_device_group_member", "Add a device to a device group.", map[string]any{"group_id": mcpID(), "device_id": mcpID()}, "group_id", "device_id"),
		mcpWriteTool("remove_device_group_member", "Remove a device from a device group.", map[string]any{"group_id": mcpID(), "device_id": mcpID()}, "group_id", "device_id"),
		mcpWriteTool("control_device_group_feed", "Pause, resume, advance or send a priority message to devices in a group.", map[string]any{
			"group_id": mcpID(), "action": map[string]any{"type": "string", "enum": []string{"pause", "resume", "next", "priority"}, "description": "Group feed action."},
			"title": mcpStr("Priority title (for priority action)."), "message": mcpStr("Priority message (for priority action)."),
		}, "group_id", "action"),

		// Text slides
		mcpWriteTool("list_text_slides", "List text slides.", map[string]any{"limit": mcpLimitSchema()}),
		mcpWriteTool("get_text_slide", "Get one text slide.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_text_slide", "Create a text slide.", map[string]any{
			"content": mcpStr("Slide text content."), "color": mcpStr("Foreground hex color."), "bg_color": mcpStr("Background hex color."), "font_size": mcpInt("Font size.", 1, 512),
		}, "content"),
		mcpWriteTool("update_text_slide", "Update a text slide.", map[string]any{
			"id": mcpID(), "content": mcpStr("Slide text content."), "color": mcpStr("Foreground hex color."), "bg_color": mcpStr("Background hex color."), "font_size": mcpInt("Font size.", 1, 512),
		}, "id"),
		mcpWriteTool("delete_text_slide", "Delete a text slide.", map[string]any{"id": mcpID()}, "id"),

		// Countdowns
		mcpWriteTool("list_countdowns", "List countdowns.", map[string]any{"limit": mcpLimitSchema()}),
		mcpWriteTool("get_countdown", "Get one countdown.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_countdown", "Create a countdown.", map[string]any{
			"name": mcpStr("Countdown name."), "target_time": mcpStr("Target instant (RFC3339 or YYYY-MM-DDTHH:MM with timezone)."),
			"label": mcpStr("Optional label (max 64)."), "enabled": mcpBool("Enabled state."),
			"granularity": mcpStr("seconds, minutes, hours or days."), "direction": mcpStr("down or up."),
			"completion": mcpStr("now, message or hide."), "completion_message": mcpStr("Message when completion=message (max 32)."),
			"timezone": mcpStr("Optional IANA timezone."),
		}, "name", "target_time"),
		mcpWriteTool("update_countdown", "Update a countdown.", map[string]any{
			"id": mcpID(), "name": mcpStr("Countdown name."), "target_time": mcpStr("Target instant (RFC3339 or YYYY-MM-DDTHH:MM with timezone)."),
			"label": mcpStr("Optional label (max 64)."), "enabled": mcpBool("Enabled state."),
			"granularity": mcpStr("seconds, minutes, hours or days."), "direction": mcpStr("down or up."),
			"completion": mcpStr("now, message or hide."), "completion_message": mcpStr("Message when completion=message."),
			"timezone": mcpStr("Optional IANA timezone."),
		}, "id"),
		mcpWriteTool("delete_countdown", "Delete a countdown.", map[string]any{"id": mcpID()}, "id"),

		// AI digests
		mcpWriteTool("list_ai_digests", "List AI digests.", map[string]any{"limit": mcpLimitSchema()}),
		mcpWriteTool("get_ai_digest", "Get one AI digest.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_ai_digest", "Create an AI digest definition.", map[string]any{
			"name": mcpStr("Digest name."), "prompt": mcpStr("Optional prompt."), "sources": mcpArr("Feed names (RSS/news) to summarize."),
			"ttl_minutes": mcpInt("Cache TTL minutes (>= 1, default 30).", 1, 0), "enabled": mcpBool("Enabled state."),
		}, "name"),
		mcpWriteTool("update_ai_digest", "Update an AI digest definition.", map[string]any{
			"id": mcpID(), "name": mcpStr("Digest name."), "prompt": mcpStr("Optional prompt."), "sources": mcpArr("Feed names to summarize."),
			"ttl_minutes": mcpInt("Cache TTL minutes (>= 1).", 1, 0), "enabled": mcpBool("Enabled state."),
		}, "id"),
		mcpWriteTool("delete_ai_digest", "Delete an AI digest definition.", map[string]any{"id": mcpID()}, "id"),

		// QR codes
		mcpWriteTool("list_qrcodes", "List QR codes (Wi-Fi passwords are never returned).", map[string]any{"limit": mcpLimitSchema()}),
		mcpWriteTool("get_qrcode", "Get one QR code (Wi-Fi password redacted).", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_qrcode", "Create a QR code.", map[string]any{
			"content": mcpStr("QR content (1-512 chars)."), "mode": mcpStr("text, url or wifi."), "wifi_ssid": mcpStr("Wi-Fi SSID."),
			"wifi_password": mcpStr("Wi-Fi password (write-only, never returned)."), "wifi_auth": mcpStr("WPA, WEP or nopass."),
			"caption": mcpStr("Caption (max 64)."), "error_correction": mcpStr("L, M, Q or H."), "quiet_zone": mcpInt("Quiet zone 0-8.", 0, 8),
		}, "content"),
		mcpWriteTool("update_qrcode", "Update a QR code.", map[string]any{
			"id": mcpID(), "content": mcpStr("QR content."), "mode": mcpStr("text, url or wifi."), "wifi_ssid": mcpStr("Wi-Fi SSID."),
			"wifi_password": mcpStr("Wi-Fi password (write-only)."), "wifi_auth": mcpStr("WPA, WEP or nopass."),
			"caption": mcpStr("Caption."), "error_correction": mcpStr("L, M, Q or H."), "quiet_zone": mcpInt("Quiet zone 0-8.", 0, 8),
		}, "id"),
		mcpWriteTool("delete_qrcode", "Delete a QR code.", map[string]any{"id": mcpID()}, "id"),

		// Now playing sources
		mcpWriteTool("list_now_playing_sources", "List now-playing sources (tokens never returned).", map[string]any{"limit": mcpLimitSchema()}),
		mcpWriteTool("get_now_playing_source", "Get one now-playing source (token redacted).", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_now_playing_source", "Create a now-playing source.", map[string]any{
			"name": mcpStr("Source name (1-64 chars)."), "provider": mcpStr("spotify, plex or jellyfin."), "url": mcpStr("Provider URL (required except spotify)."),
			"token": mcpStr("Write-only API token (never returned)."), "username": mcpStr("Username (max 64)."), "show_album_art": mcpBool("Show album art."),
		}, "name", "provider"),
		mcpWriteTool("update_now_playing_source", "Update a now-playing source.", map[string]any{
			"id": mcpID(), "name": mcpStr("Source name."), "provider": mcpStr("spotify, plex or jellyfin."), "url": mcpStr("Provider URL."),
			"token": mcpStr("Write-only API token (empty keeps existing; never returned)."), "username": mcpStr("Username."), "show_album_art": mcpBool("Show album art."),
		}, "id"),
		mcpWriteTool("delete_now_playing_source", "Delete a now-playing source.", map[string]any{"id": mcpID()}, "id"),

		// Greetings
		mcpWriteTool("list_greetings", "List greeting rules.", map[string]any{"limit": mcpLimitSchema()}),
		mcpWriteTool("get_greeting", "Get one greeting rule.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_greeting", "Create a greeting rule.", map[string]any{
			"name": mcpStr("Rule name."), "entity_path": mcpStr("Presence entity path."), "match_value": mcpStr("Match value (default home)."),
			"match_operator": mcpStr("Match operator (default eq)."), "message_template": mcpStr("Message template."),
			"ttl_seconds": mcpInt("TTL 5-300.", 5, 300), "cooldown_minutes": mcpInt("Cooldown 1-1440.", 1, 1440),
			"quiet_hours_start": mcpStr("Quiet hours start HH:MM."), "quiet_hours_end": mcpStr("Quiet hours end HH:MM."), "enabled": mcpBool("Enabled state."),
		}, "name", "entity_path", "message_template"),
		mcpWriteTool("update_greeting", "Update a greeting rule.", map[string]any{
			"id": mcpID(), "name": mcpStr("Rule name."), "entity_path": mcpStr("Presence entity path."), "match_value": mcpStr("Match value."),
			"match_operator": mcpStr("Match operator."), "message_template": mcpStr("Message template."),
			"ttl_seconds": mcpInt("TTL 5-300.", 5, 300), "cooldown_minutes": mcpInt("Cooldown 1-1440.", 1, 1440),
			"quiet_hours_start": mcpStr("Quiet hours start HH:MM."), "quiet_hours_end": mcpStr("Quiet hours end HH:MM."), "enabled": mcpBool("Enabled state."),
		}, "id"),
		mcpWriteTool("delete_greeting", "Delete a greeting rule.", map[string]any{"id": mcpID()}, "id"),

		// Input bindings
		mcpWriteTool("list_input_bindings", "List input bindings.", map[string]any{"limit": mcpLimitSchema()}),
		mcpWriteTool("get_input_binding", "Get one input binding.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_input_binding", "Create an input binding.", map[string]any{
			"device_id": mcpInt("Optional device ID (omit for all devices).", 1, 0), "source": mcpStr("Input source."), "event": mcpStr("Input event."),
			"match": mcpStr("Match expression."), "action": mcpObj("Action object."), "enabled": mcpBool("Enabled state."), "order": mcpInt("Order.", 0, 0),
		}, "action"),
		mcpWriteTool("update_input_binding", "Update an input binding.", map[string]any{
			"id": mcpID(), "device_id": mcpInt("Optional device ID (0 clears to all devices).", 0, 0), "source": mcpStr("Input source."),
			"event": mcpStr("Input event."), "match": mcpStr("Match expression."), "action": mcpObj("Action object."),
			"enabled": mcpBool("Enabled state."), "order": mcpInt("Order.", 0, 0),
		}, "id"),
		mcpWriteTool("delete_input_binding", "Delete an input binding.", map[string]any{"id": mcpID()}, "id"),

		// Themes
		mcpWriteTool("list_themes", "List themes.", map[string]any{"limit": mcpLimitSchema()}),
		mcpWriteTool("get_theme", "Get one theme.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_theme", "Create a theme.", map[string]any{
			"name": mcpStr("Theme name."), "bg_color": mcpStr("Background hex."), "accent_color": mcpStr("Accent hex."),
			"text_color": mcpStr("Text hex."), "title": mcpStr("Title."), "font_size": map[string]any{"type": "number", "minimum": 8, "maximum": 100},
			"font_name": mcpStr("Bundled font name."), "is_default": mcpBool("Set as default."),
		}, "name"),
		mcpWriteTool("update_theme", "Update a non-built-in theme.", map[string]any{
			"id": mcpID(), "name": mcpStr("Theme name."), "bg_color": mcpStr("Background hex."), "accent_color": mcpStr("Accent hex."),
			"text_color": mcpStr("Text hex."), "title": mcpStr("Title."), "font_size": map[string]any{"type": "number", "minimum": 8, "maximum": 100},
			"font_name": mcpStr("Bundled font name."),
		}, "id"),
		mcpWriteTool("delete_theme", "Delete a non-built-in, non-default theme.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("set_default_theme", "Set the global default theme.", map[string]any{"id": mcpID()}, "id"),

		// Effects
		mcpWriteTool("list_effects", "List effect presets.", map[string]any{"limit": mcpLimitSchema()}),
		mcpWriteTool("get_effect", "Get one effect preset.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_effect", "Create an effect preset.", map[string]any{
			"name": mcpStr("Preset name (max 64)."), "effect": mcpStr("Registry effect name."),
			"params": mcpObj("Optional effect params (speed,intensity,density,direction,seed)."),
		}, "name", "effect"),
		mcpWriteTool("update_effect", "Update a non-built-in effect preset.", map[string]any{
			"id": mcpID(), "name": mcpStr("Preset name."), "effect": mcpStr("Registry effect name."), "params": mcpObj("Optional effect params."),
		}, "id"),
		mcpWriteTool("delete_effect", "Delete a non-built-in effect preset.", map[string]any{"id": mcpID()}, "id"),

		// Compositions
		mcpWriteTool("list_compositions", "List compositions.", map[string]any{"limit": mcpLimitSchema()}),
		mcpWriteTool("get_composition", "Get one composition.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_composition", "Create a composition.", map[string]any{
			"name": mcpStr("Composition name."), "enabled": mcpBool("Enabled state."), "mode": mcpStr("grid or absolute."),
			"rows": mcpInt("Grid rows 1-8.", 1, 8), "cols": mcpInt("Grid cols 1-8.", 1, 8), "gap": mcpInt("Gap.", 0, 64), "padding": mcpInt("Padding.", 0, 64),
			"background": mcpStr("Background hex."), "regions": mcpArr("Regions array."), "ttl_seconds": mcpInt("TTL seconds.", 0, 86400),
		}, "name"),
		mcpWriteTool("update_composition", "Update a composition.", map[string]any{
			"id": mcpID(), "name": mcpStr("Composition name."), "enabled": mcpBool("Enabled state."), "mode": mcpStr("grid or absolute."),
			"rows": mcpInt("Grid rows 1-8.", 1, 8), "cols": mcpInt("Grid cols 1-8.", 1, 8), "gap": mcpInt("Gap.", 0, 64), "padding": mcpInt("Padding.", 0, 64),
			"background": mcpStr("Background hex."), "regions": mcpArr("Regions array."), "ttl_seconds": mcpInt("TTL seconds.", 0, 86400),
		}, "id"),
		mcpWriteTool("delete_composition", "Delete a composition.", map[string]any{"id": mcpID()}, "id"),

		// Layouts (absolute composition editor rows)
		mcpWriteTool("list_layouts", "List layouts (absolute-mode compositions).", map[string]any{"limit": mcpLimitSchema()}),
		mcpWriteTool("get_layout", "Get one layout.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_layout", "Create a layout.", map[string]any{
			"name": mcpStr("Layout name."), "enabled": mcpBool("Enabled state."), "rows": mcpInt("Rows 1-8.", 1, 8), "cols": mcpInt("Cols 1-8.", 1, 8),
			"gap": mcpInt("Gap.", 0, 64), "padding": mcpInt("Padding.", 0, 64), "background": mcpStr("Background hex."),
			"regions": mcpArr("Absolute regions array."), "ttl_seconds": mcpInt("TTL seconds.", 0, 86400),
			"canvas_w": mcpInt("Optional canvas width for bounds check.", 1, 0), "canvas_h": mcpInt("Optional canvas height.", 1, 0),
		}, "name"),
		mcpWriteTool("update_layout", "Update a layout.", map[string]any{
			"id": mcpID(), "name": mcpStr("Layout name."), "enabled": mcpBool("Enabled state."), "rows": mcpInt("Rows 1-8.", 1, 8), "cols": mcpInt("Cols 1-8.", 1, 8),
			"gap": mcpInt("Gap.", 0, 64), "padding": mcpInt("Padding.", 0, 64), "background": mcpStr("Background hex."),
			"regions": mcpArr("Absolute regions array."), "ttl_seconds": mcpInt("TTL seconds.", 0, 86400),
			"canvas_w": mcpInt("Optional canvas width for bounds check.", 1, 0), "canvas_h": mcpInt("Optional canvas height.", 1, 0),
		}, "id"),
		mcpWriteTool("delete_layout", "Delete a layout.", map[string]any{"id": mcpID()}, "id"),

		// Matrix layouts
		mcpWriteTool("list_matrix_layouts", "List matrix layouts.", map[string]any{"limit": mcpLimitSchema()}),
		mcpWriteTool("get_matrix_layout", "Get one matrix layout.", map[string]any{"id": mcpID()}, "id"),
		mcpWriteTool("create_matrix_layout", "Create a matrix layout.", map[string]any{
			"name": mcpStr("Layout name."), "rows": mcpInt("Rows 1-8.", 1, 8), "cols": mcpInt("Cols 1-8.", 1, 8),
			"gap": mcpInt("Gap.", 0, 0), "background": mcpStr("Background hex."), "enabled": mcpBool("Enabled state."), "bindings": mcpArr("Bindings array."),
		}, "name"),
		mcpWriteTool("update_matrix_layout", "Update a matrix layout.", map[string]any{
			"id": mcpID(), "name": mcpStr("Layout name."), "rows": mcpInt("Rows 1-8.", 1, 8), "cols": mcpInt("Cols 1-8.", 1, 8),
			"gap": mcpInt("Gap.", 0, 0), "background": mcpStr("Background hex."), "enabled": mcpBool("Enabled state."), "bindings": mcpArr("Bindings array."),
		}, "id"),
		mcpWriteTool("delete_matrix_layout", "Delete a matrix layout.", map[string]any{"id": mcpID()}, "id"),
	}
}
