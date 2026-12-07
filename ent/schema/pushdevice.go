package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// PushDevice is one Android client registered for FCM alerts.
//
// A token is unique: re-registering the same device refreshes its metadata
// instead of creating a second row. Disabled marks a token FCM reported as gone
// (UNREGISTERED); it is kept so the row can be revived by a fresh registration
// without losing the history.
//
// Migration: ent auto-creates/updates the table on startup via
// client.Schema.Create. Removing this schema and regenerating drops the
// pushdevices table; no other data references it.
type PushDevice struct {
	ent.Schema
}

func (PushDevice) Fields() []ent.Field {
	return []ent.Field{
		field.Int("id"),
		field.String("token").Unique(),
		field.String("platform").Default("android"),
		field.String("device_name").Default("").Optional(),
		field.String("app_version").Default("").Optional(),
		// Owner is the user whose session or API token registered the device;
		// 0 when authentication was disabled on the instance.
		field.Int("owner_id").Default(0),
		field.Bool("disabled").Default(false),
		field.Time("created_at"),
		field.Time("updated_at"),
	}
}

func (PushDevice) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("owner_id"),
	}
}
