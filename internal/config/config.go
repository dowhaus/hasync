// Package config loads and validates hasync configuration and env secrets.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/dowhaus/appconf"
	"github.com/dowhaus/sets"
	"go.yaml.in/yaml/v4"
)

const defaultTimeoutSeconds = 15

// Config holds the declarative Home Assistant reconciliation manifest.
type Config struct {
	URL             string              `json:"url,omitempty" yaml:"url,omitempty"`
	TimeoutSeconds  int                 `json:"timeout_seconds,omitempty" yaml:"timeout_seconds,omitempty"`
	Integrations    []IntegrationConfig `json:"integrations,omitempty" yaml:"integrations,omitempty"`
	Ignore          []IgnoreFlowConfig  `json:"ignore,omitempty" yaml:"ignore,omitempty"`
	ReportUnmanaged bool                `json:"report_unmanaged,omitempty" yaml:"report_unmanaged,omitempty"`
	Subentries      []SubentryConfig    `json:"subentries,omitempty" yaml:"subentries,omitempty"`
	Assist          *AssistConfig       `json:"assist,omitempty" yaml:"assist,omitempty"`
	Expose          *ExposeConfig       `json:"expose,omitempty" yaml:"expose,omitempty"`
	Aliases         map[string][]string `json:"aliases,omitempty" yaml:"aliases,omitempty"`
	Areas           map[string]string   `json:"areas,omitempty" yaml:"areas,omitempty"`
	Cleanup         *CleanupConfig      `json:"cleanup,omitempty" yaml:"cleanup,omitempty"`
}

// IgnoreFlowConfig ignores discovered Home Assistant config flows matching Domain and optional Title.
type IgnoreFlowConfig struct {
	Domain string `json:"domain" yaml:"domain"`
	Title  string `json:"title,omitempty" yaml:"title,omitempty"`
}

// IntegrationConfig ensures a Home Assistant config entry exists via Config Flow.
type IntegrationConfig struct {
	Domain      string                    `json:"domain" yaml:"domain"`
	Title       string                    `json:"title,omitempty" yaml:"title,omitempty"`
	Reconfigure bool                      `json:"reconfigure,omitempty" yaml:"reconfigure,omitempty"`
	Data        map[string]any            `json:"data,omitempty" yaml:"data,omitempty"`
	Steps       map[string]map[string]any `json:"steps,omitempty" yaml:"steps,omitempty"`
}

// SubentryConfig reconciles a Home Assistant config entry subentry via Reconfigure Flow.
type SubentryConfig struct {
	Domain     string         `json:"domain" yaml:"domain"`
	EntryTitle string         `json:"entry_title,omitempty" yaml:"entry_title,omitempty"`
	Type       string         `json:"type" yaml:"type"`
	Title      string         `json:"title" yaml:"title"`
	Data       map[string]any `json:"data" yaml:"data"`
}

// AssistConfig describes desired Assist pipelines and preferred pipeline.
type AssistConfig struct {
	PreferredPipeline string           `json:"preferred_pipeline,omitempty" yaml:"preferred_pipeline,omitempty"`
	Pipelines         []PipelineConfig `json:"pipelines,omitempty" yaml:"pipelines,omitempty"`
}

// PipelineConfig describes a single Home Assistant Assist pipeline.
type PipelineConfig struct {
	Name                 string  `json:"name" yaml:"name"`
	Language             string  `json:"language" yaml:"language"`
	ConversationEngine   string  `json:"conversation_engine" yaml:"conversation_engine"`
	ConversationLanguage string  `json:"conversation_language,omitempty" yaml:"conversation_language,omitempty"`
	STTEngine            *string `json:"stt_engine,omitempty" yaml:"stt_engine,omitempty"`
	STTLanguage          *string `json:"stt_language,omitempty" yaml:"stt_language,omitempty"`
	TTSEngine            *string `json:"tts_engine,omitempty" yaml:"tts_engine,omitempty"`
	TTSLanguage          *string `json:"tts_language,omitempty" yaml:"tts_language,omitempty"`
	TTSVoice             *string `json:"tts_voice,omitempty" yaml:"tts_voice,omitempty"`
	WakeWordEntity       *string `json:"wake_word_entity,omitempty" yaml:"wake_word_entity,omitempty"`
	WakeWordID           *string `json:"wake_word_id,omitempty" yaml:"wake_word_id,omitempty"`
	PreferLocalIntents   *bool   `json:"prefer_local_intents,omitempty" yaml:"prefer_local_intents,omitempty"`
}

// ExposeConfig describes desired conversation exposure per entity_id.
type ExposeConfig struct {
	Assistants []string        `json:"assistants,omitempty" yaml:"assistants,omitempty"`
	Entities   map[string]bool `json:"entities,omitempty" yaml:"entities,omitempty"` //nolint:nosetmap // boolean expose state per entity_id, not a set
}

// CleanupConfig describes opt-in cleanup rules for dead entities.
type CleanupConfig struct {
	Restored *RestoredCleanupConfig `json:"restored,omitempty" yaml:"restored,omitempty"`
}

// RestoredCleanupConfig selects restored: true entities for removal.
type RestoredCleanupConfig struct {
	Platforms []string `json:"platforms,omitempty" yaml:"platforms,omitempty"`
	Patterns  []string `json:"patterns,omitempty" yaml:"patterns,omitempty"`
}

// LoadFromAppConfOrFile loads the YAML manifest from --config (if set) or
// fallbackPath when no manifest keys are already populated in appCfg.
func LoadFromAppConfOrFile(appCfg *appconf.Config, fallbackPath string) (*Config, error) {
	if appCfg == nil {
		return nil, errors.New("appconf config is required")
	}
	if cfgPath := strings.TrimSpace(appCfg.GetString("config")); cfgPath != "" {
		return LoadFile(cfgPath)
	}
	if fallbackPath != "" && !hasManifestKeys(appCfg) {
		if _, err := os.Stat(fallbackPath); err == nil {
			return LoadFile(fallbackPath)
		}
	}
	return FromAppConf(appCfg)
}

// LoadFile reads and validates a YAML manifest from path.
func LoadFile(path string) (*Config, error) {
	data, err := os.ReadFile(path) //nolint:gosec // path is a user-configured manifest file
	if err != nil {
		return nil, fmt.Errorf("reading config file: %w", err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parsing config file: %w", err)
	}
	return finalizeConfig(&cfg)
}

func hasManifestKeys(appCfg *appconf.Config) bool {
	for _, key := range []string{"integrations", "ignore", "report_unmanaged", "subentries", "assist", "expose", "aliases", "areas", "cleanup"} {
		if raw, ok := appCfg.Get(key); ok && raw != nil {
			return true
		}
	}
	return false
}

// FromAppConf extracts and validates Config from an appconf.Config instance.
func FromAppConf(appCfg *appconf.Config) (*Config, error) {
	if appCfg == nil {
		return nil, errors.New("appconf config is required")
	}
	cfg := Config{
		URL:             strings.TrimSpace(appCfg.GetString("url")),
		TimeoutSeconds:  appCfg.GetInt("timeout_seconds"),
		ReportUnmanaged: appCfg.GetBool("report_unmanaged"),
	}
	if err := decodeField(appCfg, "integrations", &cfg.Integrations); err != nil {
		return nil, fmt.Errorf("parsing integrations: %w", err)
	}
	if err := decodeField(appCfg, "ignore", &cfg.Ignore); err != nil {
		return nil, fmt.Errorf("parsing ignore: %w", err)
	}
	if err := decodeField(appCfg, "subentries", &cfg.Subentries); err != nil {
		return nil, fmt.Errorf("parsing subentries: %w", err)
	}
	if err := decodeField(appCfg, "assist", &cfg.Assist); err != nil {
		return nil, fmt.Errorf("parsing assist: %w", err)
	}
	if err := decodeField(appCfg, "expose", &cfg.Expose); err != nil {
		return nil, fmt.Errorf("parsing expose: %w", err)
	}
	if err := decodeField(appCfg, "aliases", &cfg.Aliases); err != nil {
		return nil, fmt.Errorf("parsing aliases: %w", err)
	}
	if err := decodeField(appCfg, "areas", &cfg.Areas); err != nil {
		return nil, fmt.Errorf("parsing areas: %w", err)
	}
	if err := decodeField(appCfg, "cleanup", &cfg.Cleanup); err != nil {
		return nil, fmt.Errorf("parsing cleanup: %w", err)
	}
	return finalizeConfig(&cfg)
}

func finalizeConfig(cfg *Config) (*Config, error) {
	cfg.URL = strings.TrimSpace(cfg.URL)
	if cfg.TimeoutSeconds == 0 {
		cfg.TimeoutSeconds = defaultTimeoutSeconds
	}
	if cfg.Expose != nil && len(cfg.Expose.Assistants) == 0 {
		cfg.Expose.Assistants = []string{"conversation"}
	}
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}
	return cfg, nil
}

func decodeField(appCfg *appconf.Config, key string, dst any) error {
	raw, ok := appCfg.Get(key)
	if !ok || raw == nil {
		return nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

func (c *Config) validate() error {
	if c.TimeoutSeconds < 1 {
		return fmt.Errorf("timeout_seconds must be positive, got %d", c.TimeoutSeconds)
	}
	for i, ic := range c.Integrations {
		if strings.TrimSpace(ic.Domain) == "" {
			return fmt.Errorf("integrations[%d]: domain is required", i)
		}
		for stepID := range ic.Steps {
			if strings.TrimSpace(stepID) == "" {
				return fmt.Errorf("integrations[%d].steps: empty step_id is not allowed", i)
			}
		}
	}
	for i, ig := range c.Ignore {
		if strings.TrimSpace(ig.Domain) == "" {
			return fmt.Errorf("ignore[%d]: domain is required", i)
		}
	}
	for i, sc := range c.Subentries {
		if strings.TrimSpace(sc.Domain) == "" {
			return fmt.Errorf("subentries[%d]: domain is required", i)
		}
		if strings.TrimSpace(sc.Type) == "" {
			return fmt.Errorf("subentries[%d]: type is required", i)
		}
		if strings.TrimSpace(sc.Title) == "" {
			return fmt.Errorf("subentries[%d]: title is required", i)
		}
		if len(sc.Data) == 0 {
			return fmt.Errorf("subentries[%d]: data is required", i)
		}
	}
	if c.Assist != nil {
		seen := sets.New[string]()
		for i, p := range c.Assist.Pipelines {
			if strings.TrimSpace(p.Name) == "" {
				return fmt.Errorf("assist.pipelines[%d]: name is required", i)
			}
			if seen.Contains(p.Name) {
				return fmt.Errorf("assist.pipelines[%d]: duplicate pipeline name %q", i, p.Name)
			}
			seen.Add(p.Name)
			if strings.TrimSpace(p.Language) == "" {
				return fmt.Errorf("assist.pipelines[%d] (%s): language is required", i, p.Name)
			}
			if strings.TrimSpace(p.ConversationEngine) == "" {
				return fmt.Errorf("assist.pipelines[%d] (%s): conversation_engine is required", i, p.Name)
			}
		}
	}
	for entityID := range c.Aliases {
		if strings.TrimSpace(entityID) == "" {
			return errors.New("aliases: empty entity_id is not allowed")
		}
	}
	if c.Expose != nil {
		for entityID := range c.Expose.Entities {
			if strings.TrimSpace(entityID) == "" {
				return errors.New("expose.entities: empty entity_id is not allowed")
			}
		}
	}
	if c.Cleanup != nil && c.Cleanup.Restored != nil {
		for _, pat := range c.Cleanup.Restored.Patterns {
			if _, err := path.Match(pat, "sensor.example"); err != nil {
				return fmt.Errorf("cleanup.restored.patterns: invalid pattern %q: %w", pat, err)
			}
		}
	}
	return nil
}

// LoadEnvFile parses KEY=VALUE lines from path.
// A missing file returns (nil, false, nil) so callers can check process env.
func LoadEnvFile(path string) (map[string]string, bool, error) {
	if strings.TrimSpace(path) == "" {
		return nil, false, nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // path is a user-configured env file
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	env := make(map[string]string)
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		if k != "" {
			env[k] = v
		}
	}
	return env, true, nil
}

// LookupEnv returns key from getenv first, falling back to envMap.
func LookupEnv(key string, envMap map[string]string, getenv func(string) string) string {
	if getenv != nil {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
	}
	return strings.TrimSpace(envMap[key])
}

// ExpandConfigEnv expands ${VAR} and $VAR references inside integration titles,
// data maps, step maps, ignore titles, and subentry titles/data using getenv
// and envMap. Returns an error if any referenced variable is unset or empty.
func ExpandConfigEnv(cfg *Config, envMap map[string]string, getenv func(string) string) error {
	if cfg == nil {
		return nil
	}
	for i := range cfg.Integrations {
		title, err := expandString(cfg.Integrations[i].Title, envMap, getenv, fmt.Sprintf("integrations[%d].title", i))
		if err != nil {
			return err
		}
		cfg.Integrations[i].Title = title
		if err := expandMap(cfg.Integrations[i].Data, envMap, getenv, fmt.Sprintf("integrations[%d].data", i)); err != nil {
			return err
		}
		for stepID, stepData := range cfg.Integrations[i].Steps {
			if err := expandMap(stepData, envMap, getenv, fmt.Sprintf("integrations[%d].steps.%s", i, stepID)); err != nil {
				return err
			}
		}
	}
	for i := range cfg.Ignore {
		title, err := expandString(cfg.Ignore[i].Title, envMap, getenv, fmt.Sprintf("ignore[%d].title", i))
		if err != nil {
			return err
		}
		cfg.Ignore[i].Title = title
	}
	for i := range cfg.Subentries {
		entryTitle, err := expandString(cfg.Subentries[i].EntryTitle, envMap, getenv, fmt.Sprintf("subentries[%d].entry_title", i))
		if err != nil {
			return err
		}
		cfg.Subentries[i].EntryTitle = entryTitle
		title, err := expandString(cfg.Subentries[i].Title, envMap, getenv, fmt.Sprintf("subentries[%d].title", i))
		if err != nil {
			return err
		}
		cfg.Subentries[i].Title = title
		if err := expandMap(cfg.Subentries[i].Data, envMap, getenv, fmt.Sprintf("subentries[%d].data", i)); err != nil {
			return err
		}
	}
	return nil
}

func expandString(s string, envMap map[string]string, getenv func(string) string, path string) (string, error) {
	var missing string
	out := os.Expand(s, func(name string) string {
		val := LookupEnv(name, envMap, getenv)
		if val == "" && missing == "" {
			missing = name
		}
		return val
	})
	if missing != "" {
		return "", fmt.Errorf("%s: environment variable %q is not set", path, missing)
	}
	return out, nil
}

func expandMap(m map[string]any, envMap map[string]string, getenv func(string) string, prefix string) error {
	for k, v := range m {
		expanded, err := expandValue(v, envMap, getenv, prefix+"."+k)
		if err != nil {
			return err
		}
		m[k] = expanded
	}
	return nil
}

func expandValue(v any, envMap map[string]string, getenv func(string) string, path string) (any, error) {
	switch t := v.(type) {
	case string:
		var missing string
		out := os.Expand(t, func(name string) string {
			val := LookupEnv(name, envMap, getenv)
			if val == "" && missing == "" {
				missing = name
			}
			return val
		})
		if missing != "" {
			return nil, fmt.Errorf("%s: environment variable %q is not set", path, missing)
		}
		return out, nil
	case map[string]any:
		if err := expandMap(t, envMap, getenv, path); err != nil {
			return nil, err
		}
		return t, nil
	case []any:
		for i, item := range t {
			expanded, err := expandValue(item, envMap, getenv, fmt.Sprintf("%s[%d]", path, i))
			if err != nil {
				return nil, err
			}
			t[i] = expanded
		}
		return t, nil
	default:
		return v, nil
	}
}
