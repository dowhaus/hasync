package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dowhaus/appconf"
	"github.com/dowhaus/hasync/internal/config"
)

func TestLoadFromAppConfOrFile(t *testing.T) {
	t.Parallel()

	if _, err := config.LoadFromAppConfOrFile(nil, ""); err == nil {
		t.Fatal("expected error for nil appconf")
	}
	if _, err := config.FromAppConf(nil); err == nil {
		t.Fatal("expected error for nil appconf in FromAppConf")
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "hasync.yaml")
	yamlBody := `
url: https://ha.example.com
timeout_seconds: 20
assist:
  preferred_pipeline: Jarvis
  pipelines:
    - name: Jarvis
      language: en
      conversation_engine: conversation.jarvis
      prefer_local_intents: true
expose:
  entities:
    light.kitchen: true
aliases:
  light.kitchen:
    - Kitchen Light
cleanup:
  restored:
    platforms: [esphome]
    patterns: ["assist_satellite.*"]
`
	if err := os.WriteFile(cfgPath, []byte(yamlBody), 0o600); err != nil {
		t.Fatal(err)
	}

	appCfg := appconf.New()
	cfg, err := config.LoadFromAppConfOrFile(appCfg, cfgPath)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.URL != "https://ha.example.com" || cfg.TimeoutSeconds != 20 {
		t.Fatalf("unexpected url/timeout: %+v", cfg)
	}
	if cfg.Expose == nil || len(cfg.Expose.Assistants) != 1 || cfg.Expose.Assistants[0] != "conversation" {
		t.Fatalf("expected default assistant conversation, got %+v", cfg.Expose)
	}

	// Bad fallback file
	badPath := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(badPath, []byte(":\n  - [unclosed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.LoadFromAppConfOrFile(appconf.New(), badPath); err == nil {
		t.Fatal("expected error on invalid YAML")
	}

	// Already populated keys skip fallback
	popCfg := appconf.New()
	popCfg.Set("assist", map[string]any{
		"pipelines": []map[string]any{
			{"name": "P1", "language": "en", "conversation_engine": "conversation.home_assistant"},
		},
	}, appconf.SourceFile)
	cfg2, err := config.LoadFromAppConfOrFile(popCfg, badPath)
	if err != nil {
		t.Fatalf("expected fallback to be skipped when keys exist: %v", err)
	}
	if cfg2.TimeoutSeconds != 15 {
		t.Fatalf("expected default timeout 15, got %d", cfg2.TimeoutSeconds)
	}

	// Explicit --config path takes precedence
	flagCfg := appconf.New()
	flagCfg.Set("config", cfgPath, appconf.SourceFlag)
	cfg3, err := config.LoadFromAppConfOrFile(flagCfg, badPath)
	if err != nil {
		t.Fatalf("expected --config path to succeed: %v", err)
	}
	if cfg3.URL != "https://ha.example.com" {
		t.Fatalf("unexpected url: %q", cfg3.URL)
	}

	// Missing file in LoadFile
	if _, err := config.LoadFile(filepath.Join(dir, "does-not-exist.yaml")); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestFromAppConfErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		setup func(*appconf.Config)
	}{
		{
			name:  "bad assist type",
			setup: func(c *appconf.Config) { c.Set("assist", "not-an-object", appconf.SourceFile) },
		},
		{
			name:  "bad expose type",
			setup: func(c *appconf.Config) { c.Set("expose", "not-an-object", appconf.SourceFile) },
		},
		{
			name:  "bad aliases type",
			setup: func(c *appconf.Config) { c.Set("aliases", "not-a-map", appconf.SourceFile) },
		},
		{
			name:  "bad areas type",
			setup: func(c *appconf.Config) { c.Set("areas", "not-a-map", appconf.SourceFile) },
		},
		{
			name:  "bad cleanup type",
			setup: func(c *appconf.Config) { c.Set("cleanup", "not-an-object", appconf.SourceFile) },
		},
		{
			name:  "unmarshalable value",
			setup: func(c *appconf.Config) { c.Set("assist", make(chan int), appconf.SourceFile) },
		},
		{
			name:  "negative timeout",
			setup: func(c *appconf.Config) { c.Set("timeout_seconds", -1, appconf.SourceFile) },
		},
		{
			name: "missing pipeline name",
			setup: func(c *appconf.Config) {
				c.Set("assist", map[string]any{
					"pipelines": []map[string]any{{"language": "en", "conversation_engine": "c"}},
				}, appconf.SourceFile)
			},
		},
		{
			name: "duplicate pipeline name",
			setup: func(c *appconf.Config) {
				c.Set("assist", map[string]any{
					"pipelines": []map[string]any{
						{"name": "dup", "language": "en", "conversation_engine": "c"},
						{"name": "dup", "language": "en", "conversation_engine": "c"},
					},
				}, appconf.SourceFile)
			},
		},
		{
			name: "missing pipeline language",
			setup: func(c *appconf.Config) {
				c.Set("assist", map[string]any{
					"pipelines": []map[string]any{{"name": "p1", "conversation_engine": "c"}},
				}, appconf.SourceFile)
			},
		},
		{
			name: "missing conversation_engine",
			setup: func(c *appconf.Config) {
				c.Set("assist", map[string]any{
					"pipelines": []map[string]any{{"name": "p1", "language": "en"}},
				}, appconf.SourceFile)
			},
		},
		{
			name:  "empty alias entity_id",
			setup: func(c *appconf.Config) { c.Set("aliases", map[string]any{" ": []string{"a"}}, appconf.SourceFile) },
		},
		{
			name: "empty expose entity_id",
			setup: func(c *appconf.Config) {
				c.Set("expose", map[string]any{"entities": map[string]any{"": true}}, appconf.SourceFile)
			},
		},
		{
			name: "invalid cleanup pattern",
			setup: func(c *appconf.Config) {
				c.Set("cleanup", map[string]any{"restored": map[string]any{"patterns": []string{"["}}}, appconf.SourceFile)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := appconf.New()
			tc.setup(c)
			if _, err := config.FromAppConf(c); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestLoadEnvFileAndLookupEnv(t *testing.T) {
	t.Parallel()

	env, ok, err := config.LoadEnvFile("")
	if err != nil || ok || env != nil {
		t.Fatalf("expected (nil, false, nil), got (%v, %v, %v)", env, ok, err)
	}

	dir := t.TempDir()
	env, ok, err = config.LoadEnvFile(filepath.Join(dir, "missing.env"))
	if err != nil || ok || env != nil {
		t.Fatalf("expected (nil, false, nil) for missing file, got (%v, %v, %v)", env, ok, err)
	}

	if _, _, err := config.LoadEnvFile(dir); err == nil {
		t.Fatal("expected error reading directory as env file")
	}

	envPath := filepath.Join(dir, "hass.env")
	content := `
# comment
invalid_line_without_equals
export HASS_URL="https://ha.local"
HASS_TOKEN='secret-token'
=ignored
`
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	env, ok, err = config.LoadEnvFile(envPath)
	if err != nil || !ok {
		t.Fatalf("unexpected error: ok=%v err=%v", ok, err)
	}
	if env["HASS_URL"] != "https://ha.local" || env["HASS_TOKEN"] != "secret-token" {
		t.Fatalf("unexpected env map: %+v", env)
	}

	got := config.LookupEnv("HASS_URL", env, func(k string) string {
		if k == "HASS_URL" {
			return "https://override.local"
		}
		return ""
	})
	if got != "https://override.local" {
		t.Fatalf("expected env override, got %q", got)
	}
	if got := config.LookupEnv("HASS_TOKEN", env, nil); got != "secret-token" {
		t.Fatalf("expected fallback from map, got %q", got)
	}
}

func TestIntegrationsAndSubentriesConfigValidation(t *testing.T) {
	t.Parallel()

	appCfg := appconf.New()
	appCfg.Set("integrations", []map[string]any{
		{"domain": "wyoming", "title": "192.168.70.4:10300", "data": map[string]any{"host": "192.168.70.4", "port": 10300}},
	}, appconf.SourceFile)
	appCfg.Set("subentries", []map[string]any{
		{"domain": "litellm", "type": "conversation", "title": "jarvis", "data": map[string]any{"model": "jarvis"}},
	}, appconf.SourceFile)
	cfg, err := config.FromAppConf(appCfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfg.Integrations) != 1 || len(cfg.Subentries) != 1 {
		t.Fatalf("unexpected integrations/subentries: %+v", cfg)
	}

	errCases := []struct {
		name  string
		setup func(*appconf.Config)
	}{
		{
			name:  "bad integrations type",
			setup: func(c *appconf.Config) { c.Set("integrations", "bad", appconf.SourceFile) },
		},
		{
			name:  "bad subentries type",
			setup: func(c *appconf.Config) { c.Set("subentries", "bad", appconf.SourceFile) },
		},
		{
			name:  "integration missing domain",
			setup: func(c *appconf.Config) { c.Set("integrations", []map[string]any{{"title": "x"}}, appconf.SourceFile) },
		},
		{
			name: "subentry missing domain",
			setup: func(c *appconf.Config) {
				c.Set("subentries", []map[string]any{{"type": "c", "title": "t", "data": map[string]any{"a": 1}}}, appconf.SourceFile)
			},
		},
		{
			name: "subentry missing type",
			setup: func(c *appconf.Config) {
				c.Set("subentries", []map[string]any{{"domain": "d", "title": "t", "data": map[string]any{"a": 1}}}, appconf.SourceFile)
			},
		},
		{
			name: "subentry missing title",
			setup: func(c *appconf.Config) {
				c.Set("subentries", []map[string]any{{"domain": "d", "type": "c", "data": map[string]any{"a": 1}}}, appconf.SourceFile)
			},
		},
		{
			name: "subentry missing data",
			setup: func(c *appconf.Config) {
				c.Set("subentries", []map[string]any{{"domain": "d", "type": "c", "title": "t"}}, appconf.SourceFile)
			},
		},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := appconf.New()
			tc.setup(c)
			if _, err := config.FromAppConf(c); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}
