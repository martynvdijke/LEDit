package handlers

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"ledit/ent"
	"ledit/ent/auditlog"
)

// AdminAuditPage renders the admin audit trail viewer.
func (s *Server) AdminAuditPage(c *gin.Context) {
	s.renderPage(c, http.StatusOK, "audit.html", gin.H{})
}

// AdminAuditAPI lists audit rows newest-first with filters. It is mounted
// inside the admin group, so the existing session/bearer admin middleware
// protects it. Audit data is never exposed unauthenticated.
func (s *Server) AdminAuditAPI(c *gin.Context) {
	q := s.DB.AuditLog.Query()

	if v := strings.TrimSpace(c.Query("actor")); v != "" {
		q = q.Where(auditlog.Or(
			auditlog.ActorUsernameContainsFold(v),
			auditlog.ActorIDEQ(v),
		))
	}
	if v := strings.TrimSpace(c.Query("action")); v != "" {
		if strings.HasSuffix(v, "*") {
			q = q.Where(auditlog.ActionHasPrefix(strings.TrimSuffix(v, "*")))
		} else {
			q = q.Where(auditlog.ActionEQ(v))
		}
	}
	if v := strings.TrimSpace(c.Query("entity_type")); v != "" {
		q = q.Where(auditlog.EntityTypeEQ(v))
	}
	if v := strings.TrimSpace(c.Query("entity_id")); v != "" {
		q = q.Where(auditlog.EntityIDEQ(v))
	}
	if v := strings.TrimSpace(c.Query("ip")); v != "" {
		q = q.Where(auditlog.IPEQ(v))
	}
	if v := strings.TrimSpace(c.Query("outcome")); v != "" {
		q = q.Where(auditlog.OutcomeEQ(auditlog.Outcome(v)))
	} else if v := strings.TrimSpace(c.Query("status")); v != "" {
		// Accept outcome names; numeric HTTP status filters http_status.
		switch v {
		case "success", "failure", "denied":
			q = q.Where(auditlog.OutcomeEQ(auditlog.Outcome(v)))
		default:
			if n, err := strconv.Atoi(v); err == nil {
				q = q.Where(auditlog.HTTPStatusEQ(n))
			}
		}
	}
	if v := strings.TrimSpace(c.Query("from")); v != "" {
		t, ok := parseAuditTime(v, false)
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid from timestamp"})
			return
		}
		q = q.Where(auditlog.CreatedAtGTE(t))
	}
	if v := strings.TrimSpace(c.Query("to")); v != "" {
		t, ok := parseAuditTime(v, true)
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid to timestamp"})
			return
		}
		q = q.Where(auditlog.CreatedAtLTE(t))
	}

	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if limit < 1 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if offset < 0 {
		offset = 0
	}

	total, err := q.Clone().Count(s.Ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to query audit log"})
		return
	}
	rows, err := q.
		Order(ent.Desc(auditlog.FieldCreatedAt), ent.Desc(auditlog.FieldID)).
		Limit(limit).
		Offset(offset).
		All(s.Ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to query audit log"})
		return
	}
	items := make([]auditLogView, 0, len(rows))
	for _, r := range rows {
		items = append(items, auditViewFromEnt(r))
	}
	c.JSON(http.StatusOK, auditListResponse{
		Items:   items,
		Total:   total,
		Limit:   limit,
		Offset:  offset,
		HasMore: offset+len(items) < total,
	})
}

// parseAuditTime parses RFC3339 or a bare YYYY-MM-DD date. For dates, from is
// inclusive at 00:00:00 UTC and to is inclusive through 23:59:59.999999999.
func parseAuditTime(raw string, endOfDay bool) (time.Time, bool) {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		if endOfDay {
			return t.Add(24*time.Hour - time.Nanosecond), true
		}
		return t, true
	}
	return time.Time{}, false
}
