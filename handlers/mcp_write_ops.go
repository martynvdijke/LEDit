package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"ledit/datasource"
	"ledit/ent/generalsettings"
	"ledit/ent/guestphoto"
	"ledit/ent/incident"
)

func (h *MCPHandler) toolFeedNext(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct{}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	GlobalFeed.Next()
	return map[string]any{"status": "ok", "feed": GlobalFeed.Status()}, nil
}

func (h *MCPHandler) toolFeedPause(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct{}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	GlobalFeed.Pause()
	return map[string]any{"status": "ok", "paused": true}, nil
}

func (h *MCPHandler) toolFeedResume(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct{}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	GlobalFeed.Resume()
	return map[string]any{"status": "ok", "paused": false}, nil
}

func (h *MCPHandler) toolSetFeedPriority(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Title   string `json:"title"`
		Message string `json:"message"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	args.Title = strings.TrimSpace(args.Title)
	args.Message = strings.TrimSpace(args.Message)
	if args.Message == "" {
		return nil, fmt.Errorf("message is required")
	}
	if len([]rune(args.Title)) > 200 || len([]rune(args.Message)) > 500 {
		return nil, fmt.Errorf("title must be <= 200 and message <= 500 characters")
	}
	s := h.server(ctx)
	entry := s.AddNotification(args.Title, args.Message)
	return map[string]any{"status": "ok", "notification_id": entry.ID}, nil
}

func (h *MCPHandler) toolDismissFeedAlarm(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct{}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	DismissActiveAlarm()
	return map[string]any{"status": "ok"}, nil
}

func (h *MCPHandler) toolResolveIncident(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	s := h.server(ctx)
	row, err := s.DB.Incident.Query().Where(incident.IDEQ(args.ID)).Only(s.Ctx)
	if err != nil {
		return nil, fmt.Errorf("incident %d not found", args.ID)
	}
	if !row.Active {
		return map[string]any{"status": "ok", "id": args.ID, "already_resolved": true}, nil
	}
	now := time.Now()
	if _, err := s.DB.Incident.Update().Where(incident.IDEQ(args.ID), incident.ActiveEQ(true)).SetActive(false).SetResolvedAt(now).Save(s.Ctx); err != nil {
		return nil, fmt.Errorf("failed to resolve incident")
	}
	reloadIncidents(s.DB)
	emitMessageResolved(resolvedIncidentMessage(row, now))
	return map[string]any{"status": "ok", "id": args.ID, "resolved": true}, nil
}

func (h *MCPHandler) toolResolveAllIncidents(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct{}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	s := h.server(ctx)
	active, err := s.DB.Incident.Query().Where(incident.ActiveEQ(true)).All(s.Ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query incidents")
	}
	now := time.Now()
	if len(active) > 0 {
		if _, err := s.DB.Incident.Update().Where(incident.ActiveEQ(true)).SetActive(false).SetResolvedAt(now).Save(s.Ctx); err != nil {
			return nil, fmt.Errorf("failed to resolve incidents")
		}
	}
	reloadIncidents(s.DB)
	for _, inc := range active {
		emitMessageResolved(resolvedIncidentMessage(inc, now))
	}
	return map[string]any{"status": "ok", "resolved_count": len(active)}, nil
}

func (h *MCPHandler) toolPreviewScene(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	s := h.server(ctx)
	row, err := s.DB.Scene.Get(s.Ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("scene %d not found", args.ID)
	}
	sc, perr := sceneFromEnt(row)
	if perr != nil {
		return nil, fmt.Errorf("scene %d invalid: %v", args.ID, perr)
	}
	if sc.Actions.SourceType == "" && sc.Actions.PlaylistID == nil {
		return nil, fmt.Errorf("scene has no previewable source or playlist action")
	}
	resolve := func(sc *Scene) (*sourceWithName, bool) { return resolveSceneSource(s.DB, sc) }
	if !PreviewScene(sc, resolve, 15*time.Second) {
		return nil, fmt.Errorf("scene action could not be resolved")
	}
	sceneAll(globalSceneManager.ActiveSource())
	return map[string]any{"status": "ok", "preview_seconds": 15}, nil
}

func (h *MCPHandler) toolSetDeviceBrightness(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		DeviceID int  `json:"device_id"`
		Level    *int `json:"level"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.DeviceID <= 0 {
		return nil, fmt.Errorf("device_id must be a positive integer")
	}
	if args.Level == nil {
		return nil, fmt.Errorf("level is required")
	}
	if *args.Level < 0 || *args.Level > 100 {
		return nil, fmt.Errorf("level must be between 0 and 100")
	}
	s := h.server(ctx)
	if _, err := s.DB.DeviceSettings.Get(s.Ctx, args.DeviceID); err != nil {
		return nil, fmt.Errorf("device %d not found", args.DeviceID)
	}
	s.ApplyDeviceBrightness(args.DeviceID, *args.Level, "mcp")
	return map[string]any{"status": "ok", "device_id": args.DeviceID, "brightness": *args.Level}, nil
}

func (h *MCPHandler) toolSelectDeviceContent(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		DeviceID int    `json:"device_id"`
		Target   string `json:"target"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.DeviceID <= 0 {
		return nil, fmt.Errorf("device_id must be a positive integer")
	}
	args.Target = strings.TrimSpace(args.Target)
	if args.Target == "" {
		return nil, fmt.Errorf("target is required")
	}
	s := h.server(ctx)
	if _, err := s.DB.DeviceSettings.Get(s.Ctx, args.DeviceID); err != nil {
		return nil, fmt.Errorf("device %d not found", args.DeviceID)
	}
	if err := s.ApplyDeviceSelect(args.DeviceID, args.Target); err != nil {
		return nil, err
	}
	return map[string]any{"status": "ok", "device_id": args.DeviceID, "target": args.Target}, nil
}

func (h *MCPHandler) toolSendDeviceMessage(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		DeviceID   int    `json:"device_id"`
		Text       string `json:"text"`
		TTLSeconds int    `json:"ttl_seconds"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.DeviceID <= 0 {
		return nil, fmt.Errorf("device_id must be a positive integer")
	}
	args.Text = strings.TrimSpace(args.Text)
	if args.Text == "" {
		return nil, fmt.Errorf("text is required")
	}
	if args.TTLSeconds < 0 || args.TTLSeconds > 3600 {
		return nil, fmt.Errorf("ttl_seconds must be between 0 and 3600")
	}
	s := h.server(ctx)
	if _, err := s.DB.DeviceSettings.Get(s.Ctx, args.DeviceID); err != nil {
		return nil, fmt.Errorf("device %d not found", args.DeviceID)
	}
	if err := s.ApplyDeviceMessageTTL(args.DeviceID, args.Text, args.TTLSeconds); err != nil {
		return nil, err
	}
	return map[string]any{"status": "ok", "device_id": args.DeviceID}, nil
}

func (h *MCPHandler) toolSimulateEventRule(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	s := h.server(ctx)
	rule, err := s.DB.DisplayRule.Get(s.Ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("event rule %d not found", args.ID)
	}
	return s.simulateDisplayRule(rule), nil
}

func (h *MCPHandler) toolExecuteControl(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		SourceType string            `json:"source_type"`
		SourceID   int               `json:"source_id"`
		Action     string            `json:"action"`
		Params     map[string]string `json:"params"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	args.SourceType = strings.TrimSpace(args.SourceType)
	args.Action = strings.TrimSpace(args.Action)
	if args.SourceType == "" || args.Action == "" {
		return nil, fmt.Errorf("source_type and action are required")
	}
	if args.SourceID < 0 {
		return nil, fmt.Errorf("source_id must be >= 0")
	}
	allowed := datasource.ControlActions(args.SourceType)
	ok := false
	for _, a := range allowed {
		if a == args.Action {
			ok = true
			break
		}
	}
	if !ok {
		return nil, fmt.Errorf("unknown action %q for source type %q", args.Action, args.SourceType)
	}
	s := h.server(ctx)
	settings, err := s.loadSettingsWithAllCtx(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to load settings")
	}
	idx := buildSourceIndex(settings, s.aiConfig(ctx))
	ds, _, err := idx.Resolve(args.SourceType, args.SourceID)
	if err != nil || ds == nil {
		return nil, fmt.Errorf("source %s:%d not found", args.SourceType, args.SourceID)
	}
	act, ok := ds.(datasource.Actuator)
	if !ok {
		return nil, fmt.Errorf("source %s:%d is not actuatable", args.SourceType, args.SourceID)
	}
	actCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := act.Actuate(actCtx, args.Action, args.Params); err != nil {
		return nil, fmt.Errorf("control action failed: %v", err)
	}
	return map[string]any{"status": "ok", "action": args.Action}, nil
}

func (h *MCPHandler) toolApproveGuestPhoto(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	s := h.server(ctx)
	gp, err := s.DB.GuestPhoto.Get(s.Ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("guest photo %d not found", args.ID)
	}
	if gp.Status == guestphoto.StatusApproved {
		return map[string]any{"status": "approved", "id": args.ID, "already_approved": true}, nil
	}
	if _, err := s.DB.GuestPhoto.UpdateOneID(args.ID).SetStatus(guestphoto.StatusApproved).Save(s.Ctx); err != nil {
		return nil, fmt.Errorf("failed to approve guest photo")
	}
	img, err := s.DB.Image.Create().SetPath(gp.Path).Save(s.Ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to add approved photo to image library")
	}
	if settings, err := s.DB.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(s.Ctx); err == nil {
		if err := s.DB.GeneralSettings.UpdateOne(settings).AddImages(img).Exec(s.Ctx); err != nil {
			return nil, fmt.Errorf("failed to attach approved photo")
		}
	} else {
		return nil, fmt.Errorf("general settings missing")
	}
	return map[string]any{"status": "approved", "id": args.ID, "image_id": img.ID}, nil
}

func (h *MCPHandler) toolRejectGuestPhoto(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	s := h.server(ctx)
	gp, err := s.DB.GuestPhoto.Get(s.Ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("guest photo %d not found", args.ID)
	}
	if gp.Status == guestphoto.StatusRejected {
		return map[string]any{"status": "rejected", "id": args.ID, "already_rejected": true}, nil
	}
	if _, err := s.DB.GuestPhoto.UpdateOneID(args.ID).SetStatus(guestphoto.StatusRejected).Save(s.Ctx); err != nil {
		return nil, fmt.Errorf("failed to reject guest photo")
	}
	if gp.Path != "" {
		_ = os.Remove(gp.Path)
	}
	return map[string]any{"status": "rejected", "id": args.ID}, nil
}
