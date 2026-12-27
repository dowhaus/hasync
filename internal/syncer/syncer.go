// Package syncer plans and applies Home Assistant settings from Config.
package syncer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/dowhaus/apprun"
	"github.com/dowhaus/hasync/internal/config"
	"github.com/dowhaus/hasync/internal/ha"
	"github.com/dowhaus/sets"
)

// Syncer plans and applies Home Assistant configuration changes.
type Syncer struct {
	client  ha.Client
	cfg     *config.Config
	update  bool
	diff    bool
	prune   bool
	strict  bool
	out     io.Writer
	summary *apprun.Summary
}

// Option configures New.
type Option func(*Syncer)

// WithUpdate enables write mode (dry-run by default).
func WithUpdate(update bool) Option { return func(s *Syncer) { s.update = update } }

// WithDiff enables verbose diff output.
func WithDiff(diff bool) Option { return func(s *Syncer) { s.diff = diff } }

// WithPrune enables opt-in removal of dead restored: true entities.
func WithPrune(prune bool) Option { return func(s *Syncer) { s.prune = prune } }

// WithStrict fails the run if any configured entity is missing from HA.
func WithStrict(strict bool) Option { return func(s *Syncer) { s.strict = strict } }

// WithOutput overrides the output writer for diff lines.
func WithOutput(w io.Writer) Option {
	return func(s *Syncer) {
		if w != nil {
			s.out = w
		}
	}
}

// WithSummary attaches an apprun.Summary for counters and run lines.
func WithSummary(sum *apprun.Summary) Option {
	return func(s *Syncer) { s.summary = sum }
}

// New constructs a Syncer for client and cfg.
func New(client ha.Client, cfg *config.Config, opts ...Option) (*Syncer, error) {
	if client == nil {
		return nil, errors.New("home assistant client is required")
	}
	if cfg == nil {
		return nil, errors.New("config is required")
	}
	s := &Syncer{
		client: client,
		cfg:    cfg,
		out:    io.Discard,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s, nil
}

// Run reconciles integrations, discovered flow ignores, subentries, Assist
// pipelines, conversation exposures, entity aliases, areas, and (when prune is
// enabled) dead restored entities.
func (s *Syncer) Run(ctx context.Context) error {
	if len(s.cfg.Integrations) > 0 {
		if err := s.reconcileIntegrations(ctx); err != nil {
			return err
		}
	}
	if len(s.cfg.Ignore) > 0 || s.cfg.ReportUnmanaged {
		if err := s.reconcileDiscovery(ctx); err != nil {
			return err
		}
	}
	if len(s.cfg.Subentries) > 0 {
		if err := s.reconcileSubentries(ctx); err != nil {
			return err
		}
	}
	if s.cfg.Assist != nil {
		if err := s.reconcileAssist(ctx); err != nil {
			return err
		}
	}

	needsEntities := (s.cfg.Expose != nil && len(s.cfg.Expose.Entities) > 0) ||
		len(s.cfg.Aliases) > 0 ||
		len(s.cfg.Areas) > 0 ||
		(s.prune && s.cfg.Cleanup != nil && s.cfg.Cleanup.Restored != nil)
	if !needsEntities {
		return nil
	}

	entities, err := s.client.ListEntities(ctx)
	if err != nil {
		return fmt.Errorf("listing entity registry: %w", err)
	}
	byID := make(map[string]ha.EntityEntry, len(entities))
	for _, e := range entities {
		byID[e.EntityID] = e
	}

	if s.cfg.Expose != nil && len(s.cfg.Expose.Entities) > 0 {
		if err := s.reconcileExpose(ctx, byID); err != nil {
			return err
		}
	}
	if len(s.cfg.Aliases) > 0 {
		if err := s.reconcileAliases(ctx, byID); err != nil {
			return err
		}
	}
	if len(s.cfg.Areas) > 0 {
		if err := s.reconcileAreas(ctx, byID); err != nil {
			return err
		}
	}
	if s.prune && s.cfg.Cleanup != nil && s.cfg.Cleanup.Restored != nil {
		if err := s.reconcileCleanup(ctx, byID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Syncer) reconcileAssist(ctx context.Context) error {
	list, err := s.client.ListPipelines(ctx)
	if err != nil {
		return fmt.Errorf("listing assist pipelines: %w", err)
	}

	byName := make(map[string]ha.Pipeline, len(list.Pipelines))
	byID := make(map[string]ha.Pipeline, len(list.Pipelines))
	for _, p := range list.Pipelines {
		byName[p.Name] = p
		byID[p.ID] = p
	}

	for _, want := range s.cfg.Assist.Pipelines {
		input := toPipelineInput(want)
		live, exists := byName[want.Name]
		if !exists {
			s.incCounter("drift", 1)
			s.printf("+ pipeline %q (language=%s, conversation_engine=%s)\n", want.Name, input.Language, input.ConversationEngine)
			if s.update {
				created, err := s.client.CreatePipeline(ctx, input)
				if err != nil {
					return fmt.Errorf("creating pipeline %q: %w", want.Name, err)
				}
				byName[created.Name] = *created
				byID[created.ID] = *created
				s.incCounter("created", 1)
				s.addSummaryLine("created pipeline %q (language=%s, conversation_engine=%s)", want.Name, input.Language, input.ConversationEngine)
				slog.Info("created assist pipeline", "name", want.Name, "id", created.ID)
			} else {
				s.addSummaryLine("drift pipeline %q (missing)", want.Name)
				slog.Info("would create assist pipeline", "name", want.Name)
			}
			continue
		}

		diffs := diffPipeline(live, input)
		if len(diffs) == 0 {
			slog.Debug("assist pipeline in sync", "name", want.Name, "id", live.ID)
			continue
		}
		s.incCounter("drift", 1)
		s.printf("~ pipeline %q (%s):\n", want.Name, live.ID)
		for _, d := range diffs {
			s.printf("    %s\n", d)
		}
		if s.update {
			updated, err := s.client.UpdatePipeline(ctx, live.ID, input)
			if err != nil {
				return fmt.Errorf("updating pipeline %q: %w", want.Name, err)
			}
			byName[updated.Name] = *updated
			byID[updated.ID] = *updated
			s.incCounter("updated", 1)
			s.addSummaryLine("updated pipeline %q (%s)", want.Name, strings.Join(diffs, "; "))
			slog.Info("updated assist pipeline", "name", want.Name, "id", live.ID, "changes", len(diffs))
		} else {
			s.addSummaryLine("drift pipeline %q (%s)", want.Name, strings.Join(diffs, "; "))
			slog.Info("would update assist pipeline", "name", want.Name, "id", live.ID, "changes", len(diffs))
		}
	}

	if pref := s.cfg.Assist.PreferredPipeline; pref != "" {
		return s.reconcilePreferredPipeline(ctx, list.PreferredPipeline, pref, byName, byID)
	}
	return nil
}

func (s *Syncer) reconcilePreferredPipeline(ctx context.Context, currentID, want string, byName, byID map[string]ha.Pipeline) error {
	var targetID string
	if p, ok := byName[want]; ok {
		targetID = p.ID
	} else if p, ok := byID[want]; ok {
		targetID = p.ID
	}

	if targetID == "" {
		// In dry-run, the preferred pipeline might be one we would create.
		for _, p := range s.cfg.Assist.Pipelines {
			if p.Name == want && !s.update {
				s.incCounter("drift", 1)
				s.printf("~ preferred_pipeline: %q -> %q (pending creation)\n", currentID, want)
				s.addSummaryLine("drift preferred_pipeline (%q -> %q, pending creation)", currentID, want)
				slog.Info("would set preferred assist pipeline", "name", want)
				return nil
			}
		}
		return fmt.Errorf("preferred_pipeline %q not found in live or configured pipelines", want)
	}

	if currentID == targetID {
		slog.Debug("preferred assist pipeline in sync", "id", targetID)
		return nil
	}

	currentLabel := currentID
	if p, ok := byID[currentID]; ok {
		currentLabel = p.Name
	}
	s.incCounter("drift", 1)
	s.printf("~ preferred_pipeline: %q -> %q\n", currentLabel, want)
	if s.update {
		if err := s.client.SetPreferredPipeline(ctx, targetID); err != nil {
			return fmt.Errorf("setting preferred pipeline %q: %w", want, err)
		}
		s.incCounter("updated", 1)
		s.addSummaryLine("updated preferred_pipeline (%q -> %q)", currentLabel, want)
		slog.Info("set preferred assist pipeline", "name", want, "id", targetID)
	} else {
		s.addSummaryLine("drift preferred_pipeline (%q -> %q)", currentLabel, want)
		slog.Info("would set preferred assist pipeline", "name", want, "id", targetID)
	}
	return nil
}

func (s *Syncer) reconcileExpose(ctx context.Context, byID map[string]ha.EntityEntry) error {
	entityIDs := make([]string, 0, len(s.cfg.Expose.Entities))
	for id := range s.cfg.Expose.Entities {
		entityIDs = append(entityIDs, id)
	}
	slices.Sort(entityIDs)

	var toExpose, toUnexpose []string
	for _, id := range entityIDs {
		want := s.cfg.Expose.Entities[id]
		entry, ok := byID[id]
		if !ok {
			if err := s.missingEntity(id, "expose"); err != nil {
				return err
			}
			continue
		}
		curStr := "<unset>"
		inSync := false
		if entry.Options != nil && entry.Options.Conversation != nil && entry.Options.Conversation.ShouldExpose != nil {
			cur := *entry.Options.Conversation.ShouldExpose
			curStr = strconv.FormatBool(cur)
			inSync = cur == want
		}
		if inSync {
			slog.Debug("entity exposure in sync", "entity_id", id, "should_expose", want)
			continue
		}
		s.incCounter("drift", 1)
		s.printf("~ expose %s: %s -> %t\n", id, curStr, want)
		if s.update {
			s.addSummaryLine("updated expose %s (%s -> %t)", id, curStr, want)
		} else {
			s.addSummaryLine("drift expose %s (%s -> %t)", id, curStr, want)
		}
		if want {
			toExpose = append(toExpose, id)
		} else {
			toUnexpose = append(toUnexpose, id)
		}
	}

	if err := s.applyExposeBatch(ctx, toExpose, true); err != nil {
		return err
	}
	return s.applyExposeBatch(ctx, toUnexpose, false)
}

func (s *Syncer) applyExposeBatch(ctx context.Context, entityIDs []string, shouldExpose bool) error {
	if len(entityIDs) == 0 {
		return nil
	}
	if !s.update {
		slog.Info("would update entity exposures", "should_expose", shouldExpose, "count", len(entityIDs))
		return nil
	}
	if err := s.client.ExposeEntities(ctx, s.cfg.Expose.Assistants, entityIDs, shouldExpose); err != nil {
		return fmt.Errorf("exposing entities (should_expose=%t): %w", shouldExpose, err)
	}
	s.incCounter("updated", len(entityIDs))
	slog.Info("updated entity exposures", "should_expose", shouldExpose, "count", len(entityIDs))
	return nil
}

func (s *Syncer) reconcileAliases(ctx context.Context, byID map[string]ha.EntityEntry) error {
	entityIDs := make([]string, 0, len(s.cfg.Aliases))
	for id := range s.cfg.Aliases {
		entityIDs = append(entityIDs, id)
	}
	slices.Sort(entityIDs)

	for _, id := range entityIDs {
		if _, ok := byID[id]; !ok {
			if err := s.missingEntity(id, "aliases"); err != nil {
				return err
			}
			continue
		}
		// config/entity_registry/list omits aliases; fetch the full entry.
		entry, err := s.client.GetEntity(ctx, id)
		if err != nil {
			return fmt.Errorf("getting entity %s: %w", id, err)
		}
		cur := normalizeAliases(entry.Aliases)
		want := normalizeAliases(s.cfg.Aliases[id])
		if slices.Equal(cur, want) {
			slog.Debug("entity aliases in sync", "entity_id", id, "aliases", want)
			continue
		}
		s.incCounter("drift", 1)
		s.printf("~ aliases %s: %v -> %v\n", id, cur, want)
		if s.update {
			if err := s.client.UpdateEntityAliases(ctx, id, want); err != nil {
				return fmt.Errorf("updating aliases for %s: %w", id, err)
			}
			s.incCounter("updated", 1)
			s.addSummaryLine("updated aliases %s (%v -> %v)", id, cur, want)
			slog.Info("updated entity aliases", "entity_id", id, "aliases", want)
		} else {
			s.addSummaryLine("drift aliases %s (%v -> %v)", id, cur, want)
			slog.Info("would update entity aliases", "entity_id", id, "aliases", want)
		}
	}
	return nil
}

func (s *Syncer) reconcileAreas(ctx context.Context, byID map[string]ha.EntityEntry) error {
	devices, err := s.client.ListDevices(ctx)
	if err != nil {
		return fmt.Errorf("listing device registry: %w", err)
	}
	deviceAreas := make(map[string]string, len(devices))
	for _, d := range devices {
		if d.AreaID != nil {
			deviceAreas[d.ID] = strings.TrimSpace(*d.AreaID)
		}
	}

	entityIDs := make([]string, 0, len(s.cfg.Areas))
	for id := range s.cfg.Areas {
		entityIDs = append(entityIDs, id)
	}
	slices.Sort(entityIDs)

	for _, id := range entityIDs {
		entry, ok := byID[id]
		if !ok {
			if err := s.missingEntity(id, "areas"); err != nil {
				return err
			}
			continue
		}
		cur := effectiveArea(entry, deviceAreas)
		want := strings.TrimSpace(s.cfg.Areas[id])
		if cur == want {
			slog.Debug("entity area in sync", "entity_id", id, "area_id", want)
			continue
		}
		s.incCounter("drift", 1)
		s.printf("~ area %s: %q -> %q\n", id, cur, want)
		if s.update {
			if err := s.applyArea(ctx, id, entry.DeviceID, want); err != nil {
				return fmt.Errorf("updating area for %s: %w", id, err)
			}
			s.incCounter("updated", 1)
			s.addSummaryLine("updated area %s (%q -> %q)", id, cur, want)
			slog.Info("updated entity area", "entity_id", id, "area_id", want)
		} else {
			s.addSummaryLine("drift area %s (%q -> %q)", id, cur, want)
			slog.Info("would update entity area", "entity_id", id, "area_id", want)
		}
	}
	return nil
}

func (s *Syncer) applyArea(ctx context.Context, entityID string, deviceID *string, want string) error {
	var areaPtr *string
	if want != "" {
		areaPtr = &want
	}
	err := s.client.UpdateEntityArea(ctx, entityID, areaPtr)
	if err == nil {
		return nil
	}
	if deviceID != nil && *deviceID != "" {
		slog.Debug("entity area update failed, falling back to device area", "entity_id", entityID, "device_id", *deviceID, "err", err)
		return s.client.UpdateDeviceArea(ctx, *deviceID, areaPtr)
	}
	return err
}

func effectiveArea(entry ha.EntityEntry, deviceAreas map[string]string) string {
	if entry.AreaID != nil && strings.TrimSpace(*entry.AreaID) != "" {
		return strings.TrimSpace(*entry.AreaID)
	}
	if entry.DeviceID != nil {
		return deviceAreas[*entry.DeviceID]
	}
	return ""
}

func (s *Syncer) reconcileCleanup(ctx context.Context, byID map[string]ha.EntityEntry) error {
	states, err := s.client.ListStates(ctx)
	if err != nil {
		return fmt.Errorf("listing states for cleanup: %w", err)
	}

	platforms := sets.New[string]()
	for _, p := range s.cfg.Cleanup.Restored.Platforms {
		platforms.Add(p)
	}
	patterns := s.cfg.Cleanup.Restored.Patterns

	var targets []ha.EntityEntry
	for _, st := range states {
		if !st.Attributes.Restored {
			continue
		}
		entry, ok := byID[st.EntityID]
		if !ok {
			continue
		}
		if matchesCleanup(entry, platforms, patterns) {
			targets = append(targets, entry)
		}
	}
	slices.SortFunc(targets, func(a, b ha.EntityEntry) int {
		return strings.Compare(a.EntityID, b.EntityID)
	})

	for _, entry := range targets {
		s.incCounter("drift", 1)
		s.printf("- remove restored entity %s (platform=%s)\n", entry.EntityID, entry.Platform)
		if s.update {
			if err := s.client.RemoveEntity(ctx, entry.EntityID); err != nil {
				return fmt.Errorf("removing restored entity %s: %w", entry.EntityID, err)
			}
			s.incCounter("deleted", 1)
			s.addSummaryLine("deleted restored entity %s (platform=%s)", entry.EntityID, entry.Platform)
			slog.Info("removed restored entity", "entity_id", entry.EntityID, "platform", entry.Platform)
		} else {
			s.addSummaryLine("drift restored entity %s (platform=%s)", entry.EntityID, entry.Platform)
			slog.Info("would remove restored entity", "entity_id", entry.EntityID, "platform", entry.Platform)
		}
	}
	return nil
}

func matchesCleanup(entry ha.EntityEntry, platforms sets.Set[string], patterns []string) bool {
	if platforms.Contains(entry.Platform) {
		return true
	}
	for _, pat := range patterns {
		matched, err := path.Match(pat, entry.EntityID)
		if err == nil && matched {
			return true
		}
	}
	return false
}

func (s *Syncer) missingEntity(entityID, section string) error {
	if s.strict {
		return fmt.Errorf("%s: entity %q not found in entity registry", section, entityID)
	}
	slog.Warn("entity not found in registry; skipping", "section", section, "entity_id", entityID)
	s.incCounter("warnings", 1)
	if s.summary != nil {
		s.summary.AddLinef("warning: %s entity %s not found", section, entityID)
	}
	return nil
}

func (s *Syncer) printf(format string, args ...any) {
	if _, err := fmt.Fprintf(s.out, format, args...); err != nil {
		slog.Debug("writing diff output", "err", err)
	}
}

func (s *Syncer) incCounter(name string, delta int) {
	if s.summary != nil {
		s.summary.AddCounter(name, int64(delta))
	}
}

func (s *Syncer) addSummaryLine(format string, args ...any) {
	if s.summary != nil {
		s.summary.AddLinef(format, args...)
	}
}

func toPipelineInput(p config.PipelineConfig) ha.PipelineInput {
	convLang := p.ConversationLanguage
	if convLang == "" {
		convLang = p.Language
	}
	preferLocal := false
	if p.PreferLocalIntents != nil {
		preferLocal = *p.PreferLocalIntents
	}
	return ha.PipelineInput{
		Name:                 p.Name,
		Language:             p.Language,
		ConversationEngine:   p.ConversationEngine,
		ConversationLanguage: convLang,
		STTEngine:            p.STTEngine,
		STTLanguage:          p.STTLanguage,
		TTSEngine:            p.TTSEngine,
		TTSLanguage:          p.TTSLanguage,
		TTSVoice:             p.TTSVoice,
		WakeWordEntity:       p.WakeWordEntity,
		WakeWordID:           p.WakeWordID,
		PreferLocalIntents:   preferLocal,
	}
}

func diffPipeline(live ha.Pipeline, want ha.PipelineInput) []string {
	var diffs []string
	if live.Language != want.Language {
		diffs = append(diffs, fmt.Sprintf("language: %q -> %q", live.Language, want.Language))
	}
	if live.ConversationEngine != want.ConversationEngine {
		diffs = append(diffs, fmt.Sprintf("conversation_engine: %q -> %q", live.ConversationEngine, want.ConversationEngine))
	}
	if live.ConversationLanguage != want.ConversationLanguage {
		diffs = append(diffs, fmt.Sprintf("conversation_language: %q -> %q", live.ConversationLanguage, want.ConversationLanguage))
	}
	diffs = appendPtrDiff(diffs, "stt_engine", live.STTEngine, want.STTEngine)
	diffs = appendPtrDiff(diffs, "stt_language", live.STTLanguage, want.STTLanguage)
	diffs = appendPtrDiff(diffs, "tts_engine", live.TTSEngine, want.TTSEngine)
	diffs = appendPtrDiff(diffs, "tts_language", live.TTSLanguage, want.TTSLanguage)
	diffs = appendPtrDiff(diffs, "tts_voice", live.TTSVoice, want.TTSVoice)
	diffs = appendPtrDiff(diffs, "wake_word_entity", live.WakeWordEntity, want.WakeWordEntity)
	diffs = appendPtrDiff(diffs, "wake_word_id", live.WakeWordID, want.WakeWordID)
	if live.PreferLocalIntents != want.PreferLocalIntents {
		diffs = append(diffs, fmt.Sprintf("prefer_local_intents: %t -> %t", live.PreferLocalIntents, want.PreferLocalIntents))
	}
	return diffs
}

func appendPtrDiff(diffs []string, field string, live, want *string) []string {
	if ptrEqual(live, want) {
		return diffs
	}
	return append(diffs, fmt.Sprintf("%s: %s -> %s", field, formatPtr(live), formatPtr(want)))
}

func ptrEqual(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func formatPtr(p *string) string {
	if p == nil {
		return "<null>"
	}
	return fmt.Sprintf("%q", *p)
}

func normalizeAliases(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := sets.New[string]()
	out := make([]string, 0, len(in))
	for _, a := range in {
		a = strings.TrimSpace(a)
		if a == "" || seen.Contains(a) {
			continue
		}
		seen.Add(a)
		out = append(out, a)
	}
	slices.Sort(out)
	return out
}

const maxConfigFlowSteps = 10

func (s *Syncer) reconcileIntegrations(ctx context.Context) error {
	for _, ic := range s.cfg.Integrations {
		entries, err := s.client.ListConfigEntries(ctx, ic.Domain)
		if err != nil {
			return fmt.Errorf("listing config entries for %s: %w", ic.Domain, err)
		}
		label := ic.Domain
		if ic.Title != "" {
			label = fmt.Sprintf("%s (%s)", ic.Domain, ic.Title)
		}
		if entry, exists := findConfigEntry(entries, ic.Title); exists {
			if !ic.Reconfigure {
				slog.Debug("integration already configured", "domain", ic.Domain, "title", ic.Title)
				continue
			}
			if err := s.reconfigureIntegration(ctx, ic, entry, label); err != nil {
				return err
			}
			continue
		}

		s.incCounter("drift", 1)
		s.printf("+ integration %s\n", label)
		if !s.update {
			s.addSummaryLine("drift integration %s (missing)", label)
			slog.Info("would add integration", "domain", ic.Domain, "title", ic.Title)
			continue
		}

		if err := s.runCreateFlow(ctx, ic); err != nil {
			return err
		}
		s.incCounter("created", 1)
		s.addSummaryLine("created integration %s", label)
		slog.Info("added integration", "domain", ic.Domain, "title", ic.Title)
	}
	return nil
}

func (s *Syncer) runCreateFlow(ctx context.Context, ic config.IntegrationConfig) error {
	flow, err := s.client.StartConfigFlow(ctx, ic.Domain)
	if err != nil {
		return fmt.Errorf("starting config flow for %s: %w", ic.Domain, err)
	}
	if len(ic.Steps) == 0 {
		return s.submitSingleConfigFlow(ctx, ic.Domain, flow.FlowID, ic.Data)
	}
	return s.runMultiStepConfigFlow(ctx, ic, flow)
}

func (s *Syncer) submitSingleConfigFlow(ctx context.Context, domain, flowID string, data map[string]any) error {
	res, err := s.client.SubmitConfigFlow(ctx, flowID, data)
	if err != nil {
		s.abortConfigFlowBestEffort(ctx, flowID)
		return fmt.Errorf("submitting config flow for %s: %w", domain, err)
	}
	if len(res.Errors) > 0 || res.Type != "create_entry" {
		if res.FlowID != "" && res.Type != "create_entry" {
			s.abortConfigFlowBestEffort(ctx, res.FlowID)
		}
		return fmt.Errorf("config flow for %s did not create entry (type=%q, reason=%q, errors=%v)", domain, res.Type, res.Reason, res.Errors)
	}
	return nil
}

func (s *Syncer) runMultiStepConfigFlow(ctx context.Context, ic config.IntegrationConfig, res *ha.FlowResponse) error {
	flowID := res.FlowID
	for range maxConfigFlowSteps {
		if len(res.Errors) > 0 {
			s.abortConfigFlowBestEffort(ctx, flowID)
			return fmt.Errorf("config flow for %s step %q returned errors: %v", ic.Domain, res.StepID, res.Errors)
		}
		switch res.Type {
		case "create_entry":
			return nil
		case "external_done":
			next, err := s.client.GetConfigFlow(ctx, flowID)
			if err != nil {
				s.abortConfigFlowBestEffort(ctx, flowID)
				return fmt.Errorf("continuing config flow for %s at step %q: %w", ic.Domain, res.StepID, err)
			}
			res = next
		case "form", "menu", "external":
			data, ok := ic.Steps[res.StepID]
			if !ok {
				s.abortConfigFlowBestEffort(ctx, flowID)
				return fmt.Errorf("config flow for %s reached unconfigured step %q (type=%q)", ic.Domain, res.StepID, res.Type)
			}
			if data == nil {
				data = map[string]any{}
			}
			next, err := s.client.SubmitConfigFlow(ctx, flowID, data)
			if err != nil {
				s.abortConfigFlowBestEffort(ctx, flowID)
				return fmt.Errorf("submitting config flow for %s step %q: %w", ic.Domain, res.StepID, err)
			}
			res = next
		default:
			if res.Type != "abort" {
				s.abortConfigFlowBestEffort(ctx, flowID)
			}
			return fmt.Errorf("config flow for %s did not create entry (step=%q, type=%q, reason=%q)", ic.Domain, res.StepID, res.Type, res.Reason)
		}
	}
	s.abortConfigFlowBestEffort(ctx, flowID)
	return fmt.Errorf("config flow for %s exceeded %d steps (last step=%q, type=%q)", ic.Domain, maxConfigFlowSteps, res.StepID, res.Type)
}

func (s *Syncer) reconfigureIntegration(ctx context.Context, ic config.IntegrationConfig, entry ha.ConfigEntry, label string) error {
	if entry.DisabledBy != nil && *entry.DisabledBy != "" {
		return fmt.Errorf("integration %s (%s) is disabled by %q in Home Assistant; enable or remove it before reconfiguring", label, entry.EntryID, *entry.DisabledBy)
	}
	flow, err := s.client.StartReconfigureFlow(ctx, ic.Domain, entry.EntryID)
	if err != nil {
		return fmt.Errorf("starting reconfigure flow for %s (%s): %w", ic.Domain, entry.EntryID, err)
	}
	changedKeys, submitData := diffSubentrySchema(flow.DataSchema, ic.Data)
	// Fields like host/api_token often omit default/suggested_value in HA
	// reconfigure schemas. When the entry is already loaded, only treat
	// fields with known live values as drifted so secret/blank fields stay
	// idempotent across runs.
	if entry.State == "loaded" {
		changedKeys = filterKnownDrift(flow.DataSchema, changedKeys)
	}
	if len(changedKeys) == 0 {
		s.abortConfigFlowBestEffort(ctx, flow.FlowID)
		slog.Debug("integration up to date", "domain", ic.Domain, "title", ic.Title)
		return nil
	}

	s.incCounter("drift", 1)
	s.printf("~ integration %s: %s\n", label, strings.Join(changedKeys, ", "))
	if !s.update {
		s.abortConfigFlowBestEffort(ctx, flow.FlowID)
		s.addSummaryLine("drift integration %s (%s)", label, strings.Join(changedKeys, ", "))
		slog.Info("would reconfigure integration", "domain", ic.Domain, "title", ic.Title, "keys", changedKeys)
		return nil
	}

	res, err := s.client.SubmitConfigFlow(ctx, flow.FlowID, submitData)
	if err != nil {
		s.abortConfigFlowBestEffort(ctx, flow.FlowID)
		return fmt.Errorf("submitting reconfigure flow for %s: %w", ic.Domain, err)
	}
	if len(res.Errors) > 0 || res.Type != "abort" || res.Reason != "reconfigure_successful" {
		if res.FlowID != "" && res.Type != "abort" {
			s.abortConfigFlowBestEffort(ctx, res.FlowID)
		}
		return fmt.Errorf("reconfigure flow for %s did not succeed (type=%q, reason=%q, errors=%v)", ic.Domain, res.Type, res.Reason, res.Errors)
	}
	s.incCounter("updated", 1)
	s.addSummaryLine("updated integration %s (%s)", label, strings.Join(changedKeys, ", "))
	slog.Info("reconfigured integration", "domain", ic.Domain, "title", ic.Title, "keys", changedKeys)
	return nil
}

func filterKnownDrift(schema []ha.FlowField, changed []string) []string {
	known := sets.New[string]()
	for _, f := range schema {
		if (f.Description != nil && f.Description.SuggestedValue != nil) || f.Default != nil {
			known.Add(f.Name)
		}
	}
	var out []string
	for _, k := range changed {
		if known.Contains(k) {
			out = append(out, k)
		}
	}
	return out
}

func (s *Syncer) abortConfigFlowBestEffort(ctx context.Context, flowID string) {
	if err := s.client.AbortConfigFlow(ctx, flowID); err != nil {
		slog.Debug("aborting config flow", "flow_id", flowID, "err", err)
	}
}

func (s *Syncer) reconcileDiscovery(ctx context.Context) error {
	flows, err := s.client.ListConfigFlowProgress(ctx)
	if err != nil {
		return fmt.Errorf("listing discovered config flows: %w", err)
	}
	for _, flow := range flows {
		title := flow.Title()
		label := formatEntryLabel(flow.Handler, title)
		if matchesIgnoreRule(s.cfg.Ignore, flow.Handler, title) {
			s.incCounter("drift", 1)
			s.printf("x ignore discovery %s\n", label)
			if s.update {
				if err := s.client.IgnoreConfigFlow(ctx, flow.FlowID, title); err != nil {
					return fmt.Errorf("ignoring discovered flow %s (%s): %w", label, flow.FlowID, err)
				}
				s.incCounter("ignored", 1)
				s.addSummaryLine("ignored discovery %s", label)
				slog.Info("ignored discovered flow", "domain", flow.Handler, "title", title, "flow_id", flow.FlowID)
			} else {
				s.addSummaryLine("drift discovery %s (should ignore)", label)
				slog.Info("would ignore discovered flow", "domain", flow.Handler, "title", title, "flow_id", flow.FlowID)
			}
			continue
		}
		if s.cfg.ReportUnmanaged {
			s.incCounter("discovered", 1)
			s.printf("? discovered %s (source=%s)\n", label, flow.Context.Source)
			s.addSummaryLine("discovered %s (source=%s)", label, flow.Context.Source)
		}
	}

	if !s.cfg.ReportUnmanaged {
		return nil
	}
	entries, err := s.client.ListConfigEntries(ctx, "")
	if err != nil {
		return fmt.Errorf("listing config entries for unmanaged report: %w", err)
	}
	for _, entry := range entries {
		if entry.Source == "system" || entry.Source == "ignore" {
			continue
		}
		if isManagedIntegration(s.cfg.Integrations, entry) || matchesIgnoreRule(s.cfg.Ignore, entry.Domain, entry.Title) {
			continue
		}
		label := formatEntryLabel(entry.Domain, entry.Title)
		s.incCounter("unmanaged", 1)
		s.printf("? unmanaged integration %s (source=%s, state=%s)\n", label, entry.Source, entry.State)
		s.addSummaryLine("unmanaged integration %s (source=%s, state=%s)", label, entry.Source, entry.State)
	}
	return nil
}

func formatEntryLabel(domain, title string) string {
	if title == "" {
		return domain
	}
	return fmt.Sprintf("%s (%s)", domain, title)
}

func matchesIgnoreRule(rules []config.IgnoreFlowConfig, domain, title string) bool {
	for _, r := range rules {
		if r.Domain != domain {
			continue
		}
		if r.Title == "" || r.Title == title {
			return true
		}
	}
	return false
}

func isManagedIntegration(integrations []config.IntegrationConfig, entry ha.ConfigEntry) bool {
	for _, ic := range integrations {
		if ic.Domain != entry.Domain {
			continue
		}
		if ic.Title == "" || ic.Title == entry.Title {
			return true
		}
	}
	return false
}

func (s *Syncer) reconcileSubentries(ctx context.Context) error {
	for _, sc := range s.cfg.Subentries {
		entries, err := s.client.ListConfigEntries(ctx, sc.Domain)
		if err != nil {
			return fmt.Errorf("listing config entries for %s: %w", sc.Domain, err)
		}
		entry, ok := findConfigEntry(entries, sc.EntryTitle)
		if !ok {
			return fmt.Errorf("subentry %s/%s: config entry %q not found", sc.Domain, sc.Title, sc.EntryTitle)
		}
		subs, err := s.client.ListSubentries(ctx, entry.EntryID)
		if err != nil {
			return fmt.Errorf("listing subentries for %s (%s): %w", sc.Domain, entry.EntryID, err)
		}
		sub, ok := findSubentry(subs, sc.Type, sc.Title)
		if !ok {
			return fmt.Errorf("subentry %s/%s (%s): not found", sc.Domain, sc.Title, sc.Type)
		}

		flow, err := s.client.StartSubentryFlow(ctx, entry.EntryID, sc.Type, sub.SubentryID)
		if err != nil {
			return fmt.Errorf("starting subentry flow for %s/%s: %w", sc.Domain, sc.Title, err)
		}

		changedKeys, submitData := diffSubentrySchema(flow.DataSchema, sc.Data)
		if len(changedKeys) == 0 {
			s.abortSubentryFlowBestEffort(ctx, flow.FlowID)
			slog.Debug("subentry up to date", "domain", sc.Domain, "title", sc.Title)
			continue
		}

		s.incCounter("drift", 1)
		s.printf("~ subentry %s/%s: %s\n", sc.Domain, sc.Title, strings.Join(changedKeys, ", "))
		if !s.update {
			s.abortSubentryFlowBestEffort(ctx, flow.FlowID)
			s.addSummaryLine("drift subentry %s/%s (%s)", sc.Domain, sc.Title, strings.Join(changedKeys, ", "))
			slog.Info("would update subentry", "domain", sc.Domain, "title", sc.Title, "keys", changedKeys)
			continue
		}

		res, err := s.client.SubmitSubentryFlow(ctx, flow.FlowID, submitData)
		if err != nil {
			s.abortSubentryFlowBestEffort(ctx, flow.FlowID)
			return fmt.Errorf("submitting subentry flow for %s/%s: %w", sc.Domain, sc.Title, err)
		}
		if len(res.Errors) > 0 {
			if res.FlowID != "" {
				s.abortSubentryFlowBestEffort(ctx, res.FlowID)
			}
			return fmt.Errorf("subentry flow for %s/%s returned errors: %v", sc.Domain, sc.Title, res.Errors)
		}
		s.incCounter("updated", 1)
		s.addSummaryLine("updated subentry %s/%s (%s)", sc.Domain, sc.Title, strings.Join(changedKeys, ", "))
		slog.Info("updated subentry", "domain", sc.Domain, "title", sc.Title, "keys", changedKeys)
	}
	return nil
}

func (s *Syncer) abortSubentryFlowBestEffort(ctx context.Context, flowID string) {
	if err := s.client.AbortSubentryFlow(ctx, flowID); err != nil {
		slog.Debug("aborting subentry flow", "flow_id", flowID, "err", err)
	}
}

func findConfigEntry(entries []ha.ConfigEntry, title string) (ha.ConfigEntry, bool) {
	if title == "" {
		if len(entries) == 0 {
			return ha.ConfigEntry{}, false
		}
		return entries[0], true
	}
	for _, e := range entries {
		if e.Title == title {
			return e, true
		}
	}
	return ha.ConfigEntry{}, false
}

func findSubentry(subs []ha.Subentry, subType, title string) (ha.Subentry, bool) {
	for _, s := range subs {
		if s.SubentryType == subType && s.Title == title {
			return s, true
		}
	}
	return ha.Subentry{}, false
}

func diffSubentrySchema(schema []ha.FlowField, desired map[string]any) ([]string, map[string]any) {
	current := make(map[string]any, len(schema))
	for _, f := range schema {
		if f.Description != nil && f.Description.SuggestedValue != nil {
			current[f.Name] = f.Description.SuggestedValue
		} else if f.Default != nil {
			current[f.Name] = f.Default
		}
	}
	submitData := maps.Clone(current)
	var changed []string
	keys := slices.Sorted(maps.Keys(desired))
	for _, k := range keys {
		want := desired[k]
		submitData[k] = want
		if !jsonValuesEqual(current[k], want) {
			changed = append(changed, k)
		}
	}
	return changed, submitData
}

func jsonValuesEqual(a, b any) bool {
	aj, errA := json.Marshal(a)
	bj, errB := json.Marshal(b)
	if errA != nil || errB != nil {
		return false
	}
	return bytes.Equal(aj, bj)
}
