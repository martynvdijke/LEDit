package handlers

import (
	"encoding/json"
	"testing"
)

func TestBuildFCMMessageAndroidChannel(t *testing.T) {
	msg := buildFCMMessage("device-token", FCMNotification{
		Title: "Recovery complete",
		Body:  "Backup finished",
		URL:   "ledit://alerts",
		Data:  map[string]string{"priority": "3"},
	})

	if msg.Android == nil {
		t.Fatal("expected android config")
	}
	if msg.Android.Priority != "high" {
		t.Fatalf("android.priority = %q, want high", msg.Android.Priority)
	}
	if msg.Android.Notification == nil {
		t.Fatal("expected android.notification")
	}
	if msg.Android.Notification.ChannelID != "ledit_alerts" {
		t.Fatalf("android.notification.channel_id = %q, want ledit_alerts", msg.Android.Notification.ChannelID)
	}
	if msg.Android.Notification.Tag != "" {
		t.Fatalf("android.notification.tag = %q, want empty", msg.Android.Notification.Tag)
	}

	raw, err := json.Marshal(fcmRequest{Message: msg})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded struct {
		Message struct {
			Android struct {
				Priority     string `json:"priority"`
				Notification struct {
					ChannelID string `json:"channel_id"`
				} `json:"notification"`
			} `json:"android"`
		} `json:"message"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.Message.Android.Notification.ChannelID != "ledit_alerts" {
		t.Fatalf("json android.notification.channel_id = %q, want ledit_alerts", decoded.Message.Android.Notification.ChannelID)
	}
}

func TestBuildFCMMessageTagPreservesChannel(t *testing.T) {
	msg := buildFCMMessage("device-token", FCMNotification{Title: "Alert", Tag: "disk"})
	if msg.Android == nil || msg.Android.Notification == nil {
		t.Fatal("expected android.notification")
	}
	if msg.Android.Notification.ChannelID != "ledit_alerts" {
		t.Fatalf("channel_id = %q, want ledit_alerts", msg.Android.Notification.ChannelID)
	}
	if msg.Android.Notification.Tag != "disk" {
		t.Fatalf("tag = %q, want disk", msg.Android.Notification.Tag)
	}
}
