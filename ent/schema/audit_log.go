package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// AuditLog is an append-only record of account/auth events and mutating
// operations: who did what, to which record, from which IP and when.
//
// Rows are written by the audit middleware fallback and by explicit handlers
// for security-relevant actions. Secrets (passwords, session/API tokens,
// cookies, authorization headers, API keys) must never be stored; metadata is
// an allow-listed JSON object.
//
// Migration: ent auto-creates/updates the table on startup via
// client.Schema.Create. Removing this schema and regenerating drops the
// audit_logs table.
type AuditLog struct {
	ent.Schema
}

func (AuditLog) Fields() []ent.Field {
	return []ent.Field{
		field.Int("id"),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.String("actor_type").Default("anonymous"),
		field.String("actor_id").Default(""),
		field.String("actor_username").Default(""),
		field.String("actor_role").Default(""),
		field.String("auth_method").Default(""),
		field.String("ip").Default(""),
		field.String("user_agent").Default(""),
		field.String("action").Default(""),
		field.String("entity_type").Default(""),
		field.String("entity_id").Default(""),
		field.String("summary").Default(""),
		field.Text("metadata").Default("{}"),
		field.Enum("outcome").Values("success", "failure", "denied").Default("success"),
		field.Int("http_status").Default(0),
		field.String("http_method").Default(""),
		field.String("route").Default(""),
	}
}

func (AuditLog) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("created_at"),
		index.Fields("actor_id"),
		index.Fields("actor_username"),
		index.Fields("action"),
		index.Fields("entity_type", "entity_id"),
		index.Fields("ip"),
	}
}
