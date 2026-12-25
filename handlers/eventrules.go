package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"ledit/datasource"
	"ledit/ent"
	"ledit/ent/displayrule"
	"ledit/ent/generalsettings"
	"ledit/ent/wakealarm"
)

// ---------------------------------------------------------------------------
// Controller registry
// ---------------------------------------------------------------------------

var (
	controllersMu sync.Mutex
	controllers   = map[*FeedController]struct{}{}
)

func joinController(fc *FeedController) {
	controllersMu.Lock()
	defer controllersMu.Unlock()
	controllers[fc] = struct{}{}
}

func leaveController(fc *FeedController) {
	controllersMu.Lock()
	defer controllersMu.Unlock()
	delete(controllers, fc)
}

func pinAll(key, by string) {
	controllersMu.Lock()
	defer controllersMu.Unlock()
	for fc := range controllers {
		fc.Pin(key, by)
	}
}

func unpinAll() {
	controllersMu.Lock()
	defer controllersMu.Unlock()
	for fc := range controllers {
		fc.Unpin()
	}
}

func alarmAll(src *sourceWithName) {
	controllersMu.Lock()
	defer controllersMu.Unlock()
	for fc := range controllers {
		fc.SetAlarmSource(src)
	}
}

func sceneAll(src *sourceWithName) {
	controllersMu.Lock()
	defer controllersMu.Unlock()
	for fc := range controllers {
		fc.SetSceneSource(src)
	}
}

// ---------------------------------------------------------------------------
// Wake alarm pass (reuses the evaluator ticker; no new goroutine)
// ---------------------------------------------------------------------------

// AlarmSourceResolver resolves an alarm's wake source; overridable in tests.
var AlarmSourceResolver func(a *WakeAlarm) (*sourceWithName, bool)

func parseAlarmDays(s string) ([]int, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var days []int
	if err := json.Unmarshal([]byte(s), &days); err != nil {
		return nil, err
	}
	return days, nil
}

func loadAlarmDefs(ctx context.Context, client *ent.Client) []WakeAlarm {
	if client == nil {
		return nil
	}
	rows, err := client.WakeAlarm.Query().Where(wakealarm.EnabledEQ(true)).Order(ent.Asc(wakealarm.FieldID)).All(ctx)
	if err != nil {
		slog.Error("event evaluator: failed to load alarms", "error", err)
		return nil
	}
	out := make([]WakeAlarm, 0, len(rows))
	for _, r := range rows {
		days, derr := parseAlarmDays(r.Days)
		if derr != nil {
			slog.Warn("alarm days parse error, skipping", "alarm", r.Name, "error", derr)
			continue
		}
		out = append(out, WakeAlarm{
			ID:                    r.ID,
			Name:                  r.Name,
			Enabled:               r.Enabled,
			Days:                  days,
			Start:                 r.Start,
			End:                   r.End,
			WakeSourceType:        r.WakeSourceType,
			WakeSourceID:          r.WakeSourceID,
			BrightnessEnabled:     r.BrightnessEnabled,
			BrightnessStart:       r.BrightnessStart,
			BrightnessEnd:         r.BrightnessEnd,
			BrightnessRampSeconds: r.BrightnessRampSeconds,
		})
	}
	return out
}

// resolveAlarmSource resolves the wake source through the existing catalog. It
// returns false (feed keeps rotating) when the reference cannot be resolved.
func resolveAlarmSource(client *ent.Client, a *WakeAlarm) (*sourceWithName, bool) {
	if client == nil {
		return nil, false
	}
	ctx := context.Background()
	gs, err := client.GeneralSettings.Query().Where(generalsettings.ID(1)).
		WithGenericApis().WithHomeAssistant().WithWeather().WithSonarr().WithRadarr().WithF1().
		WithUntappd().WithCrypto().WithStocks().WithRssFeeds().WithCalendars().WithTextSlides().
		WithGoogleCalendars().WithNewsFeeds().WithMatrixLayouts().WithCountdowns().WithAiDigests().
		WithImages().WithVideos().WithTransits().WithUptimes().WithPiholes().WithGithubs().
		WithSports().WithSunmoons().WithJellyfins().WithQrcodes().WithNowPlayingSources().WithImmichs().WithQbittorrents().WithSabnzbd().WithOverseerrs().WithUptimeKumas().WithSpeedtests().WithAdguards().WithFrigates().WithZigbee2mqtts().WithTransmissions().WithProxmoxs().WithWastes().WithAirqualities().WithParcels().Only(ctx)
	if err != nil || gs == nil {
		slog.Warn("alarm wake source settings load failed", "alarm", a.Name, "error", err)
		return nil, false
	}
	aiCfg := datasource.AIConfig{}
	if ai, aerr := client.AISettings.Query().Only(ctx); aerr == nil && ai != nil {
		aiCfg = datasource.AIConfig{Provider: ai.Provider, Endpoint: ai.Endpoint, APIKey: ai.APIKey, Model: ai.Model}
	}
	key := fmt.Sprintf("%s:%d", a.WakeSourceType, a.WakeSourceID)
	src, name, rerr := buildSourceIndex(gs, aiCfg).Resolve(a.WakeSourceType, a.WakeSourceID)
	if rerr != nil {
		slog.Warn("alarm wake source not resolvable, skipping", "alarm", a.Name, "source", key, "error", rerr)
		return nil, false
	}
	return &sourceWithName{Name: name, Source: src, cacheKey: key}, true
}

// ---------------------------------------------------------------------------
// Engine lifecycle
// ---------------------------------------------------------------------------

var (
	engineMu     sync.Mutex
	engineCancel context.CancelFunc
	engineClient *ent.Client

	// RuleTargetResolver is overridable in tests.
	RuleTargetResolver func(sourceType string, sourceID int) (datasource.Datasource, bool)

	nonCapableLogged = map[string]bool{}
	nonCapableMu     sync.Mutex

	// stateFetchLogged dedups fetch-failure logs to once per distinct target
	// until a fetch succeeds again (outage window), mirroring nonCapableLogged.
	stateFetchLogged = map[string]bool{}
	stateFetchMu     sync.Mutex
)

// resolveStatePath scopes a source state map to a dotted sub-path. An empty
// path returns the whole map (legacy behavior). A scalar leaf is wrapped as
// {"value": leaf} so a condition path of "value" can address it. An
// unresolvable path yields an empty map, making the condition evaluate false.
func resolveStatePath(state map[string]any, path string) map[string]any {
	if path == "" {
		return state
	}
	v, ok := datasource.DotPath(state, path)
	if !ok {
		return map[string]any{}
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{"value": v}
}

func logStateFetchOnce(cacheKey, rule string, err error) {
	stateFetchMu.Lock()
	first := !stateFetchLogged[cacheKey]
	stateFetchLogged[cacheKey] = true
	stateFetchMu.Unlock()
	if first {
		slog.Warn("event rule state fetch failed, evaluating empty state", "rule", rule, "cacheKey", cacheKey, "error", err)
	}
}

func clearStateFetchLogged(cacheKey string) {
	stateFetchMu.Lock()
	delete(stateFetchLogged, cacheKey)
	stateFetchMu.Unlock()
}

func StartEventRuleEngine(srv *Server) {
	engineMu.Lock()
	defer engineMu.Unlock()
	if engineCancel != nil {
		return
	}
	if srv == nil || srv.DB == nil {
		return
	}
	client := srv.DB
	engineClient = client
	ctx, cancel := context.WithCancel(context.Background())
	engineCancel = cancel
	// default resolver: builtin trio
	if RuleTargetResolver == nil {
		RuleTargetResolver = func(sourceType string, sourceID int) (datasource.Datasource, bool) {
			switch sourceType {
			case "systemstats":
				return &datasource.SystemStatsDS{}, true
			case "analog-clock":
				return &datasource.AnalogClockDS{}, true
			case "matrix-rain":
				return &datasource.MatrixRainDS{}, true
			default:
				return nil, false
			}
		}
	}
	if AlarmSourceResolver == nil {
		AlarmSourceResolver = func(a *WakeAlarm) (*sourceWithName, bool) {
			return resolveAlarmSource(client, a)
		}
	}
	if SceneSourceResolver == nil {
		SceneSourceResolver = func(s *Scene) (*sourceWithName, bool) {
			return resolveSceneSource(client, s)
		}
	}
	go runEvaluator(ctx, srv, client)
	slog.Info("event rule engine started")
}

func StopEventRuleEngine() {
	engineMu.Lock()
	defer engineMu.Unlock()
	if engineCancel != nil {
		engineCancel()
		engineCancel = nil
		engineClient = nil
		slog.Info("event rule engine stopped")
	}
}

// Helpers for tests
func ResetNonCapableLogged() {
	nonCapableMu.Lock()
	defer nonCapableMu.Unlock()
	nonCapableLogged = map[string]bool{}
	stateFetchMu.Lock()
	defer stateFetchMu.Unlock()
	stateFetchLogged = map[string]bool{}
	resetTriggerLogged()
}

type ruleState struct {
	rule          *ent.DisplayRule
	nextCheck     time.Time
	cooldownUntil time.Time
	pinned        bool

	// Trigger timers. conditionSince is the first tick the composed condition
	// held true; the sequence fields track the ordered-step state machine.
	conditionSince time.Time
	triggerSig     string
	seqArmed       bool
	held           bool
	seqStep        int
	stepSince      time.Time
	armedAt        time.Time
}

func jitter(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	// ±10%
	delta := float64(d) * 0.1
	j := (rand.Float64()*2 - 1) * delta
	return d + time.Duration(j)
}

func resolveTarget(sourceType string, sourceID int, client *ent.Client) (datasource.Datasource, bool) {
	// Try custom resolver first (test seam)
	if RuleTargetResolver != nil {
		if ds, ok := RuleTargetResolver(sourceType, sourceID); ok {
			return ds, true
		}
	}
	// Try DB-backed catalog via GeneralSettings edges
	if client != nil {
		ctx := context.Background()
		gs, err := client.GeneralSettings.Query().Where(generalsettings.ID(1)).
			WithGenericApis().WithHomeAssistant().WithWeather().WithSonarr().WithRadarr().WithF1().WithUntappd().WithCrypto().WithStocks().WithRssFeeds().WithCalendars().WithTextSlides().WithGoogleCalendars().WithNewsFeeds().WithMatrixLayouts().WithCountdowns().WithAiDigests().WithSports().WithImmichs().WithQbittorrents().WithSabnzbd().WithOverseerrs().WithUptimeKumas().WithSpeedtests().WithAdguards().WithFrigates().WithZigbee2mqtts().WithTransmissions().WithProxmoxs().WithWastes().WithAirqualities().WithParcels().
			Only(ctx)
		if err == nil && gs != nil {
			aiCfg := datasource.AIConfig{}
			if ai, err := client.AISettings.Query().Only(ctx); err == nil && ai != nil {
				aiCfg = datasource.AIConfig{Provider: ai.Provider, Endpoint: ai.Endpoint, APIKey: ai.APIKey, Model: ai.Model}
			}
			idx := buildSourceIndex(gs, aiCfg)
			if ds, _, err := idx.Resolve(sourceType, sourceID); err == nil {
				return ds, true
			}
		}
		// Also check builtin trio directly if resolver didn't cover
		switch sourceType {
		case "systemstats":
			return &datasource.SystemStatsDS{}, true
		case "analog-clock":
			return &datasource.AnalogClockDS{}, true
		case "matrix-rain":
			return &datasource.MatrixRainDS{}, true
		}
	}
	return nil, false
}

func runEvaluator(ctx context.Context, srv *Server, client *ent.Client) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("event rule evaluator panic recovered", "panic", r)
			// restart after short delay if context not cancelled
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
				go runEvaluator(ctx, srv, client)
			}
		}
	}()

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	reloadTicker := time.NewTicker(30 * time.Second)
	defer reloadTicker.Stop()

	states := map[int]*ruleState{}

	loadRules := func() {
		rules, err := client.DisplayRule.Query().Where(displayrule.EnabledEQ(true)).All(ctx)
		if err != nil {
			slog.Error("event evaluator: failed to load rules", "error", err)
			return
		}
		syncRuleStates(states, rules, time.Now())
	}
	loadRules()

	loadAlarms := func() {
		globalAlarmManager.SetAlarms(loadAlarmDefs(ctx, client))
	}
	loadAlarms()

	loadScenes := func() {
		globalSceneManager.SetScenes(loadSceneDefs(ctx, client))
	}
	loadScenes()

	for {
		select {
		case <-ctx.Done():
			return
		case <-reloadTicker.C:
			loadRules()
			loadAlarms()
			loadScenes()
		case <-ticker.C:
			now := time.Now()
			evaluateScenesTick(ctx, client, now)
			if globalAlarmManager.Evaluate(now, AlarmSourceResolver) {
				alarmAll(globalAlarmManager.Source())
			}
			for _, rs := range states {
				if now.Before(rs.nextCheck) {
					continue
				}
				// schedule next check
				interval := time.Duration(rs.rule.CheckIntervalSeconds) * time.Second
				if interval < 5*time.Second {
					interval = 5 * time.Second
				}
				rs.nextCheck = now.Add(jitter(interval))

				// cooldown suppression: if cooldown active, skip
				if now.Before(rs.cooldownUntil) {
					continue
				}

				ds, ok := resolveTarget(rs.rule.SourceType, rs.rule.SourceID, client)
				if !ok {
					cacheKey := fmt.Sprintf("%s:%d", rs.rule.SourceType, rs.rule.SourceID)
					nonCapableMu.Lock()
					already := nonCapableLogged[cacheKey]
					if !already {
						nonCapableLogged[cacheKey] = true
						slog.Warn("event rule target not resolvable, skipping", "rule", rs.rule.Name, "cacheKey", cacheKey)
					}
					nonCapableMu.Unlock()
					continue
				}
				sp, ok := ds.(datasource.StateProvider)
				if !ok {
					cacheKey := fmt.Sprintf("%s:%d", rs.rule.SourceType, rs.rule.SourceID)
					nonCapableMu.Lock()
					already := nonCapableLogged[cacheKey]
					if !already {
						nonCapableLogged[cacheKey] = true
						slog.Warn("event rule target not StateProvider, skipping", "rule", rs.rule.Name, "cacheKey", cacheKey)
					}
					nonCapableMu.Unlock()
					continue
				}
				sig := triggerSignature(rs.rule)
				if _, _, _, err := parseRuleTrigger(rs.rule); err != nil {
					logTriggerParseOnce(sig, rs.rule.Name, err)
					continue
				}
				clearTriggerLogged(sig)
				cacheKey := fmt.Sprintf("%s:%d", rs.rule.SourceType, rs.rule.SourceID)
				fetchCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				state, ferr := sp.CurrentState(fetchCtx)
				cancel()
				if ferr != nil {
					logStateFetchOnce(cacheKey, rs.rule.Name, ferr)
					// D5: a fetch failure evaluates as empty state (condition
					// false) so cooldown/min-hold still governs un-pinning.
					state = map[string]any{}
				} else {
					clearStateFetchLogged(cacheKey)
				}
				state = resolveStatePath(state, rs.rule.StatePath)
				fire, release := advanceTrigger(rs, now, state)
				applyTriggerOutcome(ctx, srv, rs, cacheKey, now, fire, release)
			}
		}
	}
}

// EvaluateRulesOnce is exported for tests: runs one evaluation cycle synchronously.
func EvaluateRulesOnce(client *ent.Client, states map[int]*ruleState) {
	if states == nil {
		return
	}
	var srv *Server
	if client != nil {
		srv = &Server{DB: client, Ctx: context.Background()}
	}
	now := time.Now()
	for _, rs := range states {
		if now.Before(rs.cooldownUntil) {
			continue
		}
		ds, ok := resolveTarget(rs.rule.SourceType, rs.rule.SourceID, client)
		if !ok {
			cacheKey := fmt.Sprintf("%s:%d", rs.rule.SourceType, rs.rule.SourceID)
			nonCapableMu.Lock()
			if !nonCapableLogged[cacheKey] {
				nonCapableLogged[cacheKey] = true
				slog.Warn("event rule target not resolvable, skipping", "rule", rs.rule.Name, "cacheKey", cacheKey)
			}
			nonCapableMu.Unlock()
			continue
		}
		sp, ok := ds.(datasource.StateProvider)
		if !ok {
			cacheKey := fmt.Sprintf("%s:%d", rs.rule.SourceType, rs.rule.SourceID)
			nonCapableMu.Lock()
			if !nonCapableLogged[cacheKey] {
				nonCapableLogged[cacheKey] = true
				slog.Warn("event rule target not StateProvider, skipping", "rule", rs.rule.Name, "cacheKey", cacheKey)
			}
			nonCapableMu.Unlock()
			continue
		}
		sig := triggerSignature(rs.rule)
		if _, _, _, err := parseRuleTrigger(rs.rule); err != nil {
			logTriggerParseOnce(sig, rs.rule.Name, err)
			continue
		}
		clearTriggerLogged(sig)
		cacheKey := fmt.Sprintf("%s:%d", rs.rule.SourceType, rs.rule.SourceID)
		fetchCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		state, ferr := sp.CurrentState(fetchCtx)
		cancel()
		if ferr != nil {
			logStateFetchOnce(cacheKey, rs.rule.Name, ferr)
			state = map[string]any{}
		} else {
			clearStateFetchLogged(cacheKey)
		}
		state = resolveStatePath(state, rs.rule.StatePath)
		fire, release := advanceTrigger(rs, now, state)
		applyTriggerOutcome(context.Background(), srv, rs, cacheKey, now, fire, release)
	}
}

// ---------------------------------------------------------------------------
// CRUD handlers
// ---------------------------------------------------------------------------

// eventRuleRow is the list-page projection of a rule. The readable trigger
// summary is rendered server-side so grouped and sequence triggers show up
// without any client-side JSON handling; legacy leaf rules keep the historic
// "path operator value" text.
type eventRuleRow struct {
	ID                   int
	Name                 string
	Enabled              bool
	SourceType           string
	SourceID             int
	Condition            string
	ConditionSummary     string
	CheckIntervalSeconds int
	CooldownSeconds      int
}

func (s *Server) AdminEventRuleList(c *gin.Context) {
	rows, err := s.DB.DisplayRule.Query().Order(ent.Asc(displayrule.FieldID)).All(s.Ctx)
	if err != nil {
		rows = []*ent.DisplayRule{}
	}
	view := make([]eventRuleRow, 0, len(rows))
	for _, r := range rows {
		view = append(view, eventRuleRow{
			ID:                   r.ID,
			Name:                 r.Name,
			Enabled:              r.Enabled,
			SourceType:           r.SourceType,
			SourceID:             r.SourceID,
			Condition:            r.Condition,
			ConditionSummary:     datasource.FormatTriggerSummary(r.TriggerKind, r.Condition, r.Sequence, r.CheckIntervalSeconds),
			CheckIntervalSeconds: r.CheckIntervalSeconds,
			CooldownSeconds:      r.CooldownSeconds,
		})
	}
	s.renderPage(c, http.StatusOK, "eventrules.html", gin.H{"eventrules": view})
}

// eventRuleFormVars supplies flat prepopulation strings for
// eventrule_form.html so ent rows and error-replay maps render identically
// (templates never branch on the obj type).
func eventRuleFormVars(name, srcType, srcID, condition, statePath, interval, cooldown, forSeconds, triggerKind, sequence string, enabled bool) gin.H {
	e := ""
	if enabled {
		e = "on"
	}
	if triggerKind == "" {
		triggerKind = triggerKindCondition
	}
	return gin.H{
		"fName":         name,
		"fEnabled":      e,
		"fSrcType":      srcType,
		"fSrcID":        srcID,
		"fCondition":    condition,
		"fStatePath":    statePath,
		"fInterval":     interval,
		"fCooldown":     cooldown,
		"fForSeconds":   forSeconds,
		"fTriggerKind":  triggerKind,
		"fSequence":     sequence,
		"fThenKind":     "none",
		"fThenScene":    "",
		"fThenTitle":    "",
		"fThenMsg":      "",
		"fThenTTL":      "",
		"fThenEvent":    "",
		"fThenPayload":  "",
		"fThenDevice":   "",
		"fThenLevel":    "",
		"fThenSrcType":  "",
		"fThenSrcID":    "",
		"fThenPlaylist": "",
		"fThenTopic":    "",
		"fThenRetain":   "",
		"fThenURL":      "",
		"fThenMethod":   "",
		"fThenSecret":   "",
	}
}

func eventRuleFormVarsWithThen(base gin.H, thenRaw string) gin.H {
	ta, err := ParseThenAction(thenRaw)
	if err != nil {
		return base
	}
	base["fThenKind"] = ta.Kind
	if ta.Kind == "none" || ta.Kind == "" {
		base["fThenKind"] = "none"
	}
	if ta.SceneID != 0 {
		base["fThenScene"] = strconv.Itoa(ta.SceneID)
	}
	base["fThenTitle"] = ta.Title
	base["fThenMsg"] = ta.Message
	if ta.TTLSeconds != 0 {
		base["fThenTTL"] = strconv.Itoa(ta.TTLSeconds)
	}
	base["fThenEvent"] = ta.Event
	if ta.Payload != "" {
		base["fThenPayload"] = ta.Payload
	}
	if ta.DeviceID != 0 {
		base["fThenDevice"] = strconv.Itoa(ta.DeviceID)
	}
	if ta.Level != nil {
		base["fThenLevel"] = strconv.Itoa(*ta.Level)
	}
	base["fThenSrcType"] = ta.SourceType
	if ta.SourceID != 0 {
		base["fThenSrcID"] = strconv.Itoa(ta.SourceID)
	}
	if ta.PlaylistID != 0 {
		base["fThenPlaylist"] = strconv.Itoa(ta.PlaylistID)
	}
	base["fThenTopic"] = ta.Topic
	if ta.Retain {
		base["fThenRetain"] = "on"
	}
	base["fThenURL"] = ta.URL
	base["fThenMethod"] = ta.Method
	base["fThenSecret"] = ta.Secret
	return base
}

func marshalThenAction(ta ThenAction) string {
	if strings.TrimSpace(ta.Kind) == "" || ta.Kind == "none" {
		return "{}"
	}
	b, err := json.Marshal(ta)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// thenActionFromForm reads every then-action field from the submitted form.
// Unknown/blank fields stay zero so validation can reject only what the chosen
// kind actually requires.
func thenActionFromForm(c *gin.Context) ThenAction {
	kind := strings.TrimSpace(c.PostForm("then_kind"))
	if kind == "" {
		kind = "none"
	}
	ta := ThenAction{
		Kind:       kind,
		Title:      c.PostForm("then_title"),
		Message:    c.PostForm("then_message"),
		Event:      c.PostForm("then_event"),
		Payload:    c.PostForm("then_payload"),
		SourceType: strings.TrimSpace(c.PostForm("then_source_type")),
		Topic:      strings.TrimSpace(c.PostForm("then_topic")),
		URL:        strings.TrimSpace(c.PostForm("then_url")),
		Method:     strings.ToUpper(strings.TrimSpace(c.PostForm("then_method"))),
		Secret:     c.PostForm("then_secret"),
		Retain:     c.PostForm("then_retain") == "on",
	}
	if v, _ := strconv.Atoi(c.PostForm("then_scene_id")); v != 0 {
		ta.SceneID = v
	}
	if v, _ := strconv.Atoi(c.PostForm("then_ttl_seconds")); v != 0 {
		ta.TTLSeconds = v
	}
	if v, _ := strconv.Atoi(c.PostForm("then_device_id")); v != 0 {
		ta.DeviceID = v
	}
	if v, _ := strconv.Atoi(c.PostForm("then_source_id")); v != 0 {
		ta.SourceID = v
	}
	if v, _ := strconv.Atoi(c.PostForm("then_playlist_id")); v != 0 {
		ta.PlaylistID = v
	}
	if raw := strings.TrimSpace(c.PostForm("then_level")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil {
			ta.Level = &v
		}
	}
	if ta.Kind == "http" && ta.Method == "" {
		ta.Method = http.MethodPost
	}
	return ta
}

// thenReplayVars returns the raw posted then-action fields for redisplaying the
// form after a validation failure.
func thenReplayVars(c *gin.Context) gin.H {
	kind := strings.TrimSpace(c.PostForm("then_kind"))
	if kind == "" {
		kind = "none"
	}
	retain := ""
	if c.PostForm("then_retain") == "on" {
		retain = "on"
	}
	return gin.H{
		"fThenKind":     kind,
		"fThenScene":    c.PostForm("then_scene_id"),
		"fThenTitle":    c.PostForm("then_title"),
		"fThenMsg":      c.PostForm("then_message"),
		"fThenTTL":      c.PostForm("then_ttl_seconds"),
		"fThenEvent":    c.PostForm("then_event"),
		"fThenPayload":  c.PostForm("then_payload"),
		"fThenDevice":   c.PostForm("then_device_id"),
		"fThenLevel":    c.PostForm("then_level"),
		"fThenSrcType":  c.PostForm("then_source_type"),
		"fThenSrcID":    c.PostForm("then_source_id"),
		"fThenPlaylist": c.PostForm("then_playlist_id"),
		"fThenTopic":    c.PostForm("then_topic"),
		"fThenRetain":   retain,
		"fThenURL":      c.PostForm("then_url"),
		"fThenMethod":   c.PostForm("then_method"),
		"fThenSecret":   c.PostForm("then_secret"),
	}
}

func (s *Server) AdminEventRuleNew(c *gin.Context) {
	opts := s.bindingOptions(c)
	vars := eventRuleFormVars("", "", "", "{}", "", "30", "0", "0", triggerKindCondition, "", true)
	vars["options"] = opts
	vars["options_json"] = bindingOptionsJSON(opts)
	s.renderPage(c, http.StatusOK, "eventrule_form.html", vars)
}

// APIEventRuleSimulate is read-only: it evaluates the rule against live state
// without pinning, unpinning, or executing any then action. If the target is
// not resolvable it returns 200 with matched:false and an error field; this
// documents that a missing source is a rule-configuration problem, not a
// transport error, so the UI can surface it inline on the 200 path.
func (s *Server) APIEventRuleSimulate(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	rule, err := s.DB.DisplayRule.Get(s.Ctx, id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	c.JSON(http.StatusOK, s.simulateDisplayRule(rule))
}

// simulateDisplayRule produces the instantaneous simulation snapshot shared by
// the REST endpoint and the MCP write tool.
func (s *Server) simulateDisplayRule(rule *ent.DisplayRule) map[string]any {
	kind := normalizeTriggerKind(rule.TriggerKind)
	// Resolve target (do not use pin/unpin)
	ds, ok := resolveTarget(rule.SourceType, rule.SourceID, s.DB)
	response := map[string]any{
		"rule_id":      rule.ID,
		"name":         rule.Name,
		"enabled":      rule.Enabled,
		"source_type":  rule.SourceType,
		"source_id":    rule.SourceID,
		"state_path":   rule.StatePath,
		"condition":    rule.Condition,
		"trigger_kind": kind,
		"for_seconds":  rule.ForSeconds,
		"sequence":     rule.Sequence,
		// Sustained conditions and sequences depend on holds this endpoint has
		// not observed, so matched/would are instantaneous snapshots only and
		// the response says so rather than claiming a fire verdict.
		"history_dependent": kind == triggerKindSequence || rule.ForSeconds > 0,
	}
	// Parse then for response
	ta, _ := ParseThenAction(rule.ThenActions)
	response["then"] = ta

	if !ok || ds == nil {
		response["matched"] = false
		response["would"] = false
		response["error"] = "target not resolvable"
		response["state"] = map[string]any{}
		return response
	}
	sp, ok := ds.(datasource.StateProvider)
	if !ok {
		response["matched"] = false
		response["would"] = false
		response["error"] = "target not resolvable"
		response["state"] = map[string]any{}
		return response
	}
	fetchCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	state, ferr := sp.CurrentState(fetchCtx)
	cancel()
	if ferr != nil {
		state = map[string]any{}
	}
	// Keep original state for response
	origState := state
	scoped := resolveStatePath(state, rule.StatePath)
	response["state"] = origState
	if origState == nil {
		response["state"] = map[string]any{}
	}
	if kind == triggerKindSequence {
		seq, serr := datasource.ParseSequence(rule.Sequence, rule.CheckIntervalSeconds)
		if serr != nil {
			response["matched"] = false
			response["would"] = false
			response["error"] = serr.Error()
			return response
		}
		steps := simulateSequenceSteps(seq, scoped)
		response["steps"] = steps
		// Report the completing (final) step's instantaneous match. Whether the
		// sequence would actually fire depends on each step's hold and on the
		// window, so this is a snapshot, not a verdict.
		final := false
		if len(steps) > 0 {
			final = steps[len(steps)-1].Matched
		}
		response["matched"] = final
		response["would"] = final
		return response
	}
	node, nerr := datasource.ParseConditionNode(rule.Condition)
	if nerr != nil {
		response["matched"] = false
		response["would"] = false
		response["error"] = nerr.Error()
		return response
	}
	leaves := make([]simulateNode, 0, 4)
	collectConditionLeaves(node, scoped, &leaves)
	matched := datasource.EvaluateNode(scoped, node)
	response["nodes"] = leaves
	response["matched"] = matched
	response["would"] = matched
	return response
}

// parseHoldSeconds reads the hold duration from the form. The builder submits
// seconds (its unit select converts minutes to seconds before posting), and a
// missing or malformed value reads as 0, which means "fire on the first
// matching check".
func parseHoldSeconds(raw string) int {
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || v < 0 {
		return 0
	}
	return v
}

func validateStatePath(p string) string {
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, ".") || strings.HasSuffix(p, ".") || strings.Contains(p, "..") {
		return "state_path must be a dotted path (e.g. weather.temp)"
	}
	for _, r := range p {
		ok := r == '.' || r == '_' || r == '-' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !ok {
			return "state_path contains invalid characters"
		}
	}
	return ""
}

func validateEventRule(s *Server, c *gin.Context, name, sourceType string, sourceID int, condition, statePath string, checkInterval, cooldown, forSeconds int, triggerKind, sequence string) string {
	if name == "" {
		return "name is required"
	}
	if msg := validateStatePath(statePath); msg != "" {
		return msg
	}
	// validate target exists in catalog
	opts := s.bindingOptions(c)
	found := false
	if list, ok := opts[sourceType]; ok {
		for _, o := range list {
			if o.ID == sourceID {
				found = true
				break
			}
		}
	}
	if !found {
		return fmt.Sprintf("target %s:%d not found", sourceType, sourceID)
	}
	if checkInterval < 5 {
		return "check_interval_seconds must be >= 5"
	}
	if cooldown < 0 {
		return "cooldown_seconds must be >= 0"
	}
	if !validTriggerKind(triggerKind) {
		return fmt.Sprintf("invalid trigger_kind %q: must be %q or %q", triggerKind, triggerKindCondition, triggerKindSequence)
	}
	if normalizeTriggerKind(triggerKind) == triggerKindSequence {
		if forSeconds != 0 {
			return "for_seconds must be 0 for sequence triggers; set each step's hold instead"
		}
		if strings.TrimSpace(sequence) == "" {
			return "invalid sequence: a sequence trigger requires an ordered list of steps"
		}
		if _, err := datasource.ParseSequence(sequence, checkInterval); err != nil {
			return "invalid sequence: " + err.Error()
		}
		return ""
	}
	if strings.TrimSpace(sequence) != "" {
		return "sequence must be empty unless trigger_kind is sequence"
	}
	if _, err := datasource.ParseConditionNode(condition); err != nil {
		return "invalid condition: " + err.Error()
	}
	if err := datasource.ValidateHoldSeconds(forSeconds, checkInterval); err != nil {
		return "invalid for_seconds: " + err.Error()
	}
	return ""
}

func (s *Server) AdminEventRuleCreate(c *gin.Context) {
	name := c.PostForm("name")
	sourceType := c.PostForm("source_type")
	sourceID, _ := strconv.Atoi(c.PostForm("source_id"))
	condition := c.PostForm("condition")
	if condition == "" {
		condition = "{}"
	}
	statePath := strings.TrimSpace(c.PostForm("state_path"))
	checkInterval, _ := strconv.Atoi(c.PostForm("check_interval_seconds"))
	if c.PostForm("check_interval_seconds") == "" {
		checkInterval = 30
	}
	cooldown, _ := strconv.Atoi(c.PostForm("cooldown_seconds"))
	forSeconds := parseHoldSeconds(c.PostForm("for_seconds"))
	triggerKind := strings.TrimSpace(c.PostForm("trigger_kind"))
	if triggerKind == "" {
		triggerKind = triggerKindCondition
	}
	sequence := strings.TrimSpace(c.PostForm("sequence"))
	enabled := c.PostForm("enabled") == "on"
	ta := thenActionFromForm(c)
	thenJSON := marshalThenAction(ta)
	replay := func(msg string) {
		SetFlash(c, "danger", msg)
		opts := s.bindingOptions(c)
		vars := eventRuleFormVars(name, sourceType, strconv.Itoa(sourceID), condition, statePath, strconv.Itoa(checkInterval), strconv.Itoa(cooldown), strconv.Itoa(forSeconds), triggerKind, sequence, enabled)
		for k, v := range thenReplayVars(c) {
			vars[k] = v
		}
		vars["obj"] = map[string]string{"name": name, "source_type": sourceType, "source_id": strconv.Itoa(sourceID), "condition": condition, "state_path": statePath, "check_interval_seconds": strconv.Itoa(checkInterval), "cooldown_seconds": strconv.Itoa(cooldown), "for_seconds": strconv.Itoa(forSeconds), "trigger_kind": triggerKind, "sequence": sequence}
		vars["error"] = msg
		vars["options"] = opts
		vars["options_json"] = bindingOptionsJSON(opts)
		s.renderPage(c, http.StatusOK, "eventrule_form.html", vars)
	}
	if msg := validateThenAction(ta); msg != "" {
		replay(msg)
		return
	}

	if msg := validateEventRule(s, c, name, sourceType, sourceID, condition, statePath, checkInterval, cooldown, forSeconds, triggerKind, sequence); msg != "" {
		replay(msg)
		return
	}
	obj, err := s.DB.DisplayRule.Create().SetName(name).SetEnabled(enabled).SetSourceType(sourceType).SetSourceID(sourceID).SetCondition(condition).SetStatePath(statePath).SetCheckIntervalSeconds(checkInterval).SetCooldownSeconds(cooldown).SetForSeconds(forSeconds).SetTriggerKind(normalizeTriggerKind(triggerKind)).SetSequence(sequence).SetThenActions(thenJSON).Save(s.Ctx)
	if err != nil {
		replay("Failed to create: " + err.Error())
		return
	}
	if gs, err := s.DB.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(s.Ctx); err == nil && gs != nil {
		s.DB.GeneralSettings.UpdateOne(gs).AddDisplayrules(obj).Exec(s.Ctx)
	}
	SetFlash(c, "success", "Event rule created")
	c.Redirect(http.StatusFound, "/admin/eventrules")
}

func (s *Server) AdminEventRuleEdit(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	obj, err := s.DB.DisplayRule.Get(s.Ctx, id)
	if err != nil {
		SetFlash(c, "danger", "Event rule not found")
		c.Redirect(http.StatusFound, "/admin/eventrules")
		return
	}
	opts := s.bindingOptions(c)
	vars := eventRuleFormVars(obj.Name, obj.SourceType, strconv.Itoa(obj.SourceID), obj.Condition, obj.StatePath, strconv.Itoa(obj.CheckIntervalSeconds), strconv.Itoa(obj.CooldownSeconds), strconv.Itoa(obj.ForSeconds), obj.TriggerKind, obj.Sequence, obj.Enabled)
	vars = eventRuleFormVarsWithThen(vars, obj.ThenActions)
	vars["obj"] = obj
	vars["edit"] = true
	vars["id"] = id
	vars["options"] = opts
	vars["options_json"] = bindingOptionsJSON(opts)
	s.renderPage(c, http.StatusOK, "eventrule_form.html", vars)
}

func (s *Server) AdminEventRuleUpdate(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	name := c.PostForm("name")
	sourceType := c.PostForm("source_type")
	sourceID, _ := strconv.Atoi(c.PostForm("source_id"))
	condition := c.PostForm("condition")
	if condition == "" {
		condition = "{}"
	}
	statePath := strings.TrimSpace(c.PostForm("state_path"))
	checkInterval, _ := strconv.Atoi(c.PostForm("check_interval_seconds"))
	if c.PostForm("check_interval_seconds") == "" {
		checkInterval = 30
	}
	cooldown, _ := strconv.Atoi(c.PostForm("cooldown_seconds"))
	forSeconds := parseHoldSeconds(c.PostForm("for_seconds"))
	triggerKind := strings.TrimSpace(c.PostForm("trigger_kind"))
	if triggerKind == "" {
		triggerKind = triggerKindCondition
	}
	sequence := strings.TrimSpace(c.PostForm("sequence"))
	enabled := c.PostForm("enabled") == "on"
	ta := thenActionFromForm(c)
	thenJSON := marshalThenAction(ta)
	replay := func(msg string) {
		SetFlash(c, "danger", msg)
		opts := s.bindingOptions(c)
		vars := eventRuleFormVars(name, sourceType, strconv.Itoa(sourceID), condition, statePath, strconv.Itoa(checkInterval), strconv.Itoa(cooldown), strconv.Itoa(forSeconds), triggerKind, sequence, enabled)
		for k, v := range thenReplayVars(c) {
			vars[k] = v
		}
		vars["obj"] = map[string]string{"name": name, "source_type": sourceType, "source_id": strconv.Itoa(sourceID), "condition": condition, "state_path": statePath, "check_interval_seconds": strconv.Itoa(checkInterval), "cooldown_seconds": strconv.Itoa(cooldown), "for_seconds": strconv.Itoa(forSeconds), "trigger_kind": triggerKind, "sequence": sequence}
		vars["edit"] = true
		vars["id"] = id
		vars["error"] = msg
		vars["options"] = opts
		vars["options_json"] = bindingOptionsJSON(opts)
		s.renderPage(c, http.StatusOK, "eventrule_form.html", vars)
	}
	if msg := validateThenAction(ta); msg != "" {
		replay(msg)
		return
	}

	if msg := validateEventRule(s, c, name, sourceType, sourceID, condition, statePath, checkInterval, cooldown, forSeconds, triggerKind, sequence); msg != "" {
		replay(msg)
		return
	}
	if err := s.DB.DisplayRule.UpdateOneID(id).SetName(name).SetEnabled(enabled).SetSourceType(sourceType).SetSourceID(sourceID).SetCondition(condition).SetStatePath(statePath).SetCheckIntervalSeconds(checkInterval).SetCooldownSeconds(cooldown).SetForSeconds(forSeconds).SetTriggerKind(normalizeTriggerKind(triggerKind)).SetSequence(sequence).SetThenActions(thenJSON).Exec(s.Ctx); err != nil {
		replay("Failed to update: " + err.Error())
		return
	}
	SetFlash(c, "success", "Event rule updated")
	c.Redirect(http.StatusFound, "/admin/eventrules")
}

func (s *Server) AdminEventRuleDelete(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	if err := s.DB.DisplayRule.DeleteOneID(id).Exec(s.Ctx); err != nil {
		SetFlash(c, "danger", "Failed to delete: "+err.Error())
		c.Redirect(http.StatusFound, "/admin/eventrules")
		return
	}
	SetFlash(c, "success", "Event rule deleted")
	c.Redirect(http.StatusFound, "/admin/eventrules")
}

// Ensure imports used
var _ = json.Marshal
var _ = template.JS("")
