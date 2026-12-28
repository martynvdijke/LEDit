package handlers

import (
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"ledit/ent"
)

type FeedController struct {
	mu     sync.Mutex
	Paused bool
	Skip   bool
	// Prev requests a step backwards; consumed symmetrically to Skip.
	Prev        bool
	CurrentName string
	NextName    string
	PinnedKey   string
	PinnedBy    string
	AlarmSource *sourceWithName
	SceneSource *sourceWithName
	// DeviceID is the device this controller drives (0 for the global feed);
	// pause/resume events carry it so HA per-device state can be republished.
	DeviceID int
	// brightnessHint is an ephemeral manual level (0-100) set by actuation
	// commands; nil means no hint. Guarded by mu.
	brightnessHint *int
	// rotationKeys is the set of cache keys this controller can currently
	// render; used to reject off-rotation content selections.
	rotationKeys map[string]bool
	// reloadRequested asks the live feed to re-resolve its sources at the
	// next rotation boundary (e.g. after a playlist switch); guarded by mu.
	reloadRequested bool
	// currentCacheKey is the cache key (type:id) of the slot currently on
	// screen. The frame snapshot endpoint reads it to re-render the current
	// slot when no live connection has buffered a frame. Guarded by mu.
	currentCacheKey string
}

var GlobalFeed = &FeedController{}

var (
	deviceFeedMu sync.RWMutex
	deviceFeeds  = map[int]*FeedController{}
)

func registerDeviceFeed(deviceID int, fc *FeedController) {
	deviceFeedMu.Lock()
	defer deviceFeedMu.Unlock()
	deviceFeeds[deviceID] = fc
}
func unregisterDeviceFeed(deviceID int) {
	deviceFeedMu.Lock()
	defer deviceFeedMu.Unlock()
	delete(deviceFeeds, deviceID)
}

// unregisterDeviceFeedIf removes deviceID only if it still maps to fc,
// so a restarted runner cannot evict its replacement.
func unregisterDeviceFeedIf(deviceID int, fc *FeedController) {
	deviceFeedMu.Lock()
	if cur, ok := deviceFeeds[deviceID]; ok && cur == fc {
		delete(deviceFeeds, deviceID)
	}
	deviceFeedMu.Unlock()
}
func getDeviceFeed(deviceID int) (*FeedController, bool) {
	deviceFeedMu.RLock()
	defer deviceFeedMu.RUnlock()
	fc, ok := deviceFeeds[deviceID]
	return fc, ok
}

func (fc *FeedController) IsPaused() bool {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return fc.Paused
}

func (fc *FeedController) ShouldSkip() bool {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if fc.Skip {
		fc.Skip = false
		return true
	}
	return false
}

// ShouldPrev consumes a pending previous request, mirroring ShouldSkip.
func (fc *FeedController) ShouldPrev() bool {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if fc.Prev {
		fc.Prev = false
		return true
	}
	return false
}

// RequestReload asks the live feed to re-resolve its sources at the next
// rotation boundary; ConsumeReload clears the flag.
func (fc *FeedController) RequestReload() {
	fc.mu.Lock()
	fc.reloadRequested = true
	fc.mu.Unlock()
}

func (fc *FeedController) ConsumeReload() bool {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if fc.reloadRequested {
		fc.reloadRequested = false
		return true
	}
	return false
}

func (fc *FeedController) Pause() {
	fc.mu.Lock()
	fc.Paused = true
	fc.mu.Unlock()
	// D6: a manual pause reclaims the wall from ambient automation.
	SuppressActiveScene()
	GlobalBus.Emit(Event{Type: EventFeedPaused, Timestamp: time.Now(), Data: map[string]any{"device_id": fc.DeviceID}})
}

func (fc *FeedController) Resume() {
	fc.mu.Lock()
	fc.Paused = false
	fc.mu.Unlock()
	GlobalBus.Emit(Event{Type: EventFeedResumed, Timestamp: time.Now(), Data: map[string]any{"device_id": fc.DeviceID}})
}

func (fc *FeedController) Next() {
	fc.mu.Lock()
	cur := fc.CurrentName
	fc.Skip = true
	fc.PinnedKey = ""
	fc.PinnedBy = ""
	fc.AlarmSource = nil
	fc.SceneSource = nil
	fc.mu.Unlock()
	DismissActiveAlarm()
	// D6: a manual skip reclaims the wall from ambient automation until the
	// scene's next rising edge.
	SuppressActiveScene()
	// attribute skip
	if cur != "" {
		RecordSkip("", 0, cur)
	} else {
		RecordSkip("", 0, "")
	}
	triggerSkipRecompute()
}

// Previous requests a step backwards; symmetric to Next but without skip
// attribution.
func (fc *FeedController) Previous() {
	fc.mu.Lock()
	fc.Prev = true
	fc.PinnedKey = ""
	fc.PinnedBy = ""
	fc.AlarmSource = nil
	fc.SceneSource = nil
	fc.mu.Unlock()
	DismissActiveAlarm()
	// A manual step reclaims the wall from ambient automation.
	SuppressActiveScene()
}

// SetAlarmSource publishes the active wake source to this controller; nil
// clears it (alarm ended or dismissed).
func (fc *FeedController) SetAlarmSource(s *sourceWithName) {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	fc.AlarmSource = s
}

// GetAlarmSource returns the active wake source, or nil for normal rotation.
func (fc *FeedController) GetAlarmSource() *sourceWithName {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return fc.AlarmSource
}

// SetSceneSource publishes the active scene-tier source to this controller;
// nil clears it (scene ended, preempted, or suppressed).
func (fc *FeedController) SetSceneSource(s *sourceWithName) {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	fc.SceneSource = s
}

// GetSceneSource returns the active scene-tier source, or nil.
func (fc *FeedController) GetSceneSource() *sourceWithName {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return fc.SceneSource
}

// DismissAlarm releases the wake screen and suppresses the current occurrence.
func (fc *FeedController) DismissAlarm() {
	fc.mu.Lock()
	fc.AlarmSource = nil
	fc.mu.Unlock()
	DismissActiveAlarm()
}

func (fc *FeedController) Pin(key, by string) {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	fc.PinnedKey = key
	fc.PinnedBy = by
}

func (fc *FeedController) Unpin() {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	fc.PinnedKey = ""
	fc.PinnedBy = ""
}

func (fc *FeedController) IsPinned() (string, string, bool) {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if fc.PinnedKey == "" {
		return "", "", false
	}
	return fc.PinnedKey, fc.PinnedBy, true
}

// SetBrightnessHint stores an ephemeral manual brightness level for this
// controller. The level wins over schedule/sensor resolved values until the
// process restarts or the hint is cleared.
func (fc *FeedController) SetBrightnessHint(level int) {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	fc.brightnessHint = &level
}

// BrightnessHint returns the ephemeral brightness hint when set.
func (fc *FeedController) BrightnessHint() (int, bool) {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if fc.brightnessHint == nil {
		return 0, false
	}
	return *fc.brightnessHint, true
}

// ClearBrightnessHint removes any ephemeral brightness hint.
func (fc *FeedController) ClearBrightnessHint() {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	fc.brightnessHint = nil
}

// SetRotationKeys records the cache keys this connection can render.
func (fc *FeedController) SetRotationKeys(keys []string) {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	m := make(map[string]bool, len(keys))
	for _, k := range keys {
		if k != "" {
			m[k] = true
		}
	}
	fc.rotationKeys = m
}

// HasRotationKey reports whether key is part of this controller's rotation.
func (fc *FeedController) HasRotationKey(key string) bool {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return fc.rotationKeys[key]
}

// RotationKeys returns a sorted snapshot of the cache keys this controller can
// currently render; used to build the HA select option list.
func (fc *FeedController) RotationKeys() []string {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	keys := make([]string, 0, len(fc.rotationKeys))
	for k := range fc.rotationKeys {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (fc *FeedController) SetCurrent(name, next string) {
	fc.mu.Lock()
	prev := fc.CurrentName
	fc.CurrentName = name
	fc.NextName = next
	fc.mu.Unlock()
	if prev != "" && prev != name {
		GlobalBus.Emit(Event{Type: EventSourceChanged, Timestamp: time.Now(), Data: map[string]string{"from": prev, "to": name}})
	}
	return
}

// SetCurrentCacheKey records the cache key of the slot currently on screen so
// the frame snapshot endpoint can re-render it when nothing is buffered.
func (fc *FeedController) SetCurrentCacheKey(key string) {
	fc.mu.Lock()
	fc.currentCacheKey = key
	fc.mu.Unlock()
}

// CurrentCacheKey returns the cache key of the slot currently on screen, or ""
// when no slot has been selected yet.
func (fc *FeedController) CurrentCacheKey() string {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return fc.currentCacheKey
}

func (fc *FeedController) Status() map[string]any {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	m := map[string]any{
		"paused":  fc.Paused,
		"current": fc.CurrentName,
		"next":    fc.NextName,
	}
	if fc.PinnedKey != "" {
		m["pinned_by"] = fc.PinnedBy
		m["pinned_key"] = fc.PinnedKey
	}
	if a, src, ok := ActiveAlarm(); ok {
		m["alarm_active"] = true
		m["alarm_name"] = a.Name
		if src != nil {
			m["alarm_source"] = src.Name
		}
	}
	return m
}

// API handlers

func (s *Server) APIFeedStatus(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Vary", "Cookie, Authorization")
	c.JSON(http.StatusOK, GlobalFeed.Status())
}

func (s *Server) APIFeedNext(c *gin.Context) {
	GlobalFeed.Next()
	s.recordAudit(c, auditEvent{Action: "feed.next", EntityType: "feed", Outcome: "success", Summary: "advanced the live feed to the next item"})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func (s *Server) APIFeedPause(c *gin.Context) {
	GlobalFeed.Pause()
	s.recordAudit(c, auditEvent{Action: "feed.pause", EntityType: "feed", Outcome: "success", Summary: "paused the live feed"})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func (s *Server) APIFeedResume(c *gin.Context) {
	GlobalFeed.Resume()
	s.recordAudit(c, auditEvent{Action: "feed.resume", EntityType: "feed", Outcome: "success", Summary: "resumed the live feed"})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// APIFeedAlarmDismiss releases an active wake alarm for the current occurrence.
func (s *Server) APIFeedAlarmDismiss(c *gin.Context) {
	DismissActiveAlarm()
	s.recordAudit(c, auditEvent{Action: "feed.alarm.dismiss", EntityType: "feed", Outcome: "success", Summary: "dismissed the active wake alarm"})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func (s *Server) APIFeedPriority(c *gin.Context) {
	var req priorityMsg
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	s.AddNotification(req.Title, req.Message)
	s.recordAudit(c, auditEvent{Action: "feed.priority", EntityType: "feed", Outcome: "success", Summary: "sent a priority feed message"})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func (s *Server) APIWebhookNotify(c *gin.Context) {
	var req priorityMsg
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	s.AddNotification(req.Title, req.Message)
	s.recordAudit(c, auditEvent{ActorType: "system", ActorUsername: "webhook", AuthMethod: "webhook", Action: "webhook.notify", EntityType: "webhook", Outcome: "success", Summary: "webhook sent a notification"})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func (s *Server) APINotificationHistory(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Vary", "Cookie, Authorization")
	history := s.GetNotificationHistory()
	filtered := filterNotifications(history, c.Query("kind"), c.Query("priority_min"), c.Query("unread_for"))
	c.JSON(http.StatusOK, filtered)
}

func (s *Server) AdminNotifications(c *gin.Context) {
	kind := c.Query("kind")
	prioMin := c.Query("priority_min")
	unreadFor := c.Query("unread_for")
	history := s.GetNotificationHistory()
	filtered := filterNotifications(history, kind, prioMin, unreadFor)
	s.renderPage(c, http.StatusOK, "notifications.html", gin.H{
		"notifications": filtered,
		"filter_kind":   kind,
		"filter_prio":   prioMin,
		"filter_unread": unreadFor,
	})
}

func filterNotifications(in []notifEntry, kind, prioMinRaw, unreadForRaw string) []notifEntry {
	var prioMin *int
	if prioMinRaw != "" {
		if v, err := strconv.Atoi(prioMinRaw); err == nil {
			prioMin = &v
		}
	}
	var unreadFor *int
	if unreadForRaw != "" {
		if v, err := strconv.Atoi(unreadForRaw); err == nil && v > 0 {
			unreadFor = &v
		}
	}
	// kind filter: only "notification" makes sense for notif history; unknown ignored
	if kind != "" && kind != "notification" && kind != "incident" {
		kind = ""
	}
	// if no filter return as is
	if prioMin == nil && unreadFor == nil && kind == "" {
		return in
	}
	// build unread set if needed (one DB query for all states of this device)
	unreadHidden := map[string]bool{}
	if unreadFor != nil {
		for _, st := range DeviceMessageStates(*unreadFor) {
			if st.Status == "read" || st.Status == "dismissed" {
				unreadHidden[st.MessageID] = true
			}
		}
	}
	var out []notifEntry
	for _, n := range in {
		if kind == "incident" {
			// notifications list has no incidents; filter yields none
			continue
		}
		if prioMin != nil && n.Priority < *prioMin {
			continue
		}
		if unreadFor != nil {
			id := "notif:" + strconv.Itoa(n.ID)
			if unreadHidden[id] {
				continue
			}
		}
		out = append(out, n)
	}
	return out
}

type priorityMsg struct {
	Title   string `json:"title"`
	Message string `json:"message"`
}

var (
	priorityMu   sync.Mutex
	notifHistory []notifEntry
	notifID      int
)

type notifEntry struct {
	ID        int       `json:"id"`
	Title     string    `json:"title"`
	Message   string    `json:"message"`
	Time      string    `json:"time"`
	ExpiresAt time.Time `json:"expires_at,omitempty"`
	// Color is an in-memory hint reserved for future theme support; DB persistence stays Title/Message-only.
	Color string `json:"color,omitempty"`
	// CreatedAt backs the unified Message read model; json:"-" keeps the
	// existing notification API shape byte-identical.
	CreatedAt time.Time `json:"-"`
	// Priority is an internal 0-3 inbound severity hint; json:"-" for the same
	// byte-identical-shape reason as CreatedAt.
	Priority int `json:"-"`
	// Media optionally attaches an image; json:"-" likewise.
	Media *MessageMedia `json:"-"`
	// Target optionally scopes a notification to one device id (0 = all
	// devices); json:"-" keeps the existing notification API shape unchanged.
	Target int `json:"-"`
}

// NotifOption configures AddNotification.
type notifConfig struct {
	ttl          time.Duration
	color        string
	expiresAt    time.Time
	priority     int
	media        *MessageMedia
	targetDevice int
}

// NotifOption is an exported functional option for AddNotification.
type NotifOption func(*notifConfig)

// WithTTL sets the notification TTL. Zero or negative means no expiry.
func WithTTL(d time.Duration) NotifOption {
	return func(c *notifConfig) { c.ttl = d }
}

// withColor is an internal option to store a color hint.
func withColor(color string) NotifOption {
	return func(c *notifConfig) { c.color = color }
}

// withExpiresAt is an internal option for testing expiry.
func withExpiresAt(t time.Time) NotifOption {
	return func(c *notifConfig) { c.expiresAt = t }
}

// WithPriority sets the 0-3 severity hint carried by the unified Message read
// model. Persistence stays Title/Message-only.
func WithPriority(p int) NotifOption {
	return func(c *notifConfig) { c.priority = p }
}

// WithMedia attaches an image to the notification for display surfaces.
func WithMedia(m *MessageMedia) NotifOption {
	return func(c *notifConfig) { c.media = m }
}

// withTargetDevice scopes a notification to a single device feed (0 = all
// devices). Internal: targeted messages are created by the actuation helpers.
func withTargetDevice(id int) NotifOption {
	return func(c *notifConfig) { c.targetDevice = id }
}

// addToMemoryQueue stores a notification in the in-memory queue (for live feed display).
func addToMemoryQueue(title, message string) {
	addToMemoryQueueWithOptions(title, message)
}

func addToMemoryQueueWithOptions(title, message string, opts ...NotifOption) notifEntry {
	cfg := &notifConfig{}
	for _, o := range opts {
		o(cfg)
	}
	var exp time.Time
	if !cfg.expiresAt.IsZero() {
		exp = cfg.expiresAt
	} else if cfg.ttl > 0 {
		exp = time.Now().Add(cfg.ttl)
	}
	priorityMu.Lock()
	defer priorityMu.Unlock()
	notifID++
	now := time.Now()
	t := now.Format("15:04:05")
	entry := notifEntry{
		ID:        notifID,
		Title:     title,
		Message:   message,
		Time:      t,
		ExpiresAt: exp,
		Color:     cfg.color,
		CreatedAt: now,
		Priority:  cfg.priority,
		Media:     cfg.media,
		Target:    cfg.targetDevice,
	}
	notifHistory = append(notifHistory, entry)
	// Keep last 50
	if len(notifHistory) > 50 {
		notifHistory = notifHistory[len(notifHistory)-50:]
	}
	return entry
}

// getMemoryQueue returns a copy of the in-memory notification queue.
func getMemoryQueue() []notifEntry {
	priorityMu.Lock()
	defer priorityMu.Unlock()
	out := make([]notifEntry, len(notifHistory))
	copy(out, notifHistory)
	return out
}

// CurrentNotifSeq returns the current notification sequence number.
func CurrentNotifSeq() int {
	priorityMu.Lock()
	defer priorityMu.Unlock()
	return notifID
}

// NotificationsAfter returns in-memory notifications with an ID greater than
// cursor, in ascending order. Used to broadcast each notification to every
// connection exactly once. Expired entries are pruned on read.
func NotificationsAfter(cursor int) []notifEntry {
	priorityMu.Lock()
	defer priorityMu.Unlock()
	now := time.Now()
	// Prune expired entries.
	kept := notifHistory[:0]
	for _, n := range notifHistory {
		if !n.ExpiresAt.IsZero() && n.ExpiresAt.Before(now) {
			continue
		}
		kept = append(kept, n)
	}
	notifHistory = kept
	var out []notifEntry
	for _, n := range notifHistory {
		if n.ID > cursor {
			out = append(out, n)
		}
	}
	return out
}

// AddNotification persists a notification to DB and adds to the in-memory queue.
// Variadic opts keep existing call sites compiling unchanged. TTL via WithTTL.
func (s *Server) AddNotification(title, message string, opts ...NotifOption) notifEntry {
	if s.DB != nil {
		s.DB.Notification.Create().SetTitle(title).SetMessage(message).SetCreatedAt(time.Now()).SaveX(s.Ctx)
	}
	entry := addToMemoryQueueWithOptions(title, message, opts...)
	GlobalBus.Emit(Event{Type: EventNotificationFired, Timestamp: time.Now(), Data: map[string]any{"title": title, "message": message}})
	emitMessageFired(NotificationToMessage(entry))
	return entry
}

// GetNotificationHistory returns merged DB + in-memory notification history (up to 50).
func (s *Server) GetNotificationHistory() []notifEntry {
	memQueue := getMemoryQueue()

	// Also load from DB
	dbNotifs, err := s.DB.Notification.Query().Order(ent.Desc("created_at")).Limit(50).All(s.Ctx)
	if err != nil || len(dbNotifs) == 0 {
		return memQueue
	}

	// Merge DB entries not already in memory
	existing := map[int]bool{}
	for _, n := range memQueue {
		existing[n.ID] = true
	}
	var merged []notifEntry
	for _, dn := range dbNotifs {
		if !existing[dn.ID] {
			merged = append(merged, notifEntry{
				ID:      dn.ID,
				Title:   dn.Title,
				Message: dn.Message,
				Time:    dn.CreatedAt.Format("15:04:05"),
			})
		}
	}
	merged = append(merged, memQueue...)
	if len(merged) > 50 {
		merged = merged[:50]
	}
	return merged
}
