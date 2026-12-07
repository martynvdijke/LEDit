package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
)

type AlertSettings struct {
	ent.Schema
}

func (AlertSettings) Fields() []ent.Field {
	return []ent.Field{
		field.Bool("gotify_enabled").Default(false),
		field.String("gotify_url").Default("").Optional(),
		field.String("gotify_token").Default("").Optional(),
		field.Bool("email_enabled").Default(false),
		field.String("recipient_email").Default("").Optional(),
		field.Int("failure_threshold").Default(3),
		field.Int("cooldown_minutes").Default(15),
		field.Int("stale_multiplier").Default(3),
		field.Bool("notify_recovery").Default(true),

		// Push (FCM). The Firebase client options are served to the Android app
		// at runtime, so a build never needs a google-services.json. The
		// service-account values are only used server-side to mint OAuth2
		// access tokens for FCM HTTP v1.
		field.Bool("push_enabled").Default(false),
		field.String("firebase_project_id").Default("").Optional(),
		field.String("firebase_api_key").Default("").Optional(),
		field.String("firebase_app_id").Default("").Optional(),
		field.String("firebase_sender_id").Default("").Optional(),
		field.String("fcm_client_email").Default("").Optional(),
		field.String("fcm_private_key").Default("").Optional(),
	}
}
