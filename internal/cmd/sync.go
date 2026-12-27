package cmd

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/dowhaus/apprun"
	"github.com/dowhaus/hasync/internal/config"
	"github.com/dowhaus/hasync/internal/ha"
	"github.com/dowhaus/hasync/internal/syncer"
)

func syncCmd(c *apprun.Cmd) func() error {
	return func() error {
		envFile := c.GetString("env-file")
		envMap, _, err := config.LoadEnvFile(envFile)
		if err != nil {
			return fmt.Errorf("load env file %s: %w", envFile, err)
		}

		cfg, err := config.LoadFromAppConfOrFile(c.Config(), defaultConfigPath)
		if err != nil {
			return err
		}
		if err := config.ExpandConfigEnv(cfg, envMap, os.Getenv); err != nil {
			return err
		}

		hassURL := config.LookupEnv("HASS_URL", envMap, os.Getenv)
		if hassURL == "" {
			hassURL = cfg.URL
		}
		hassToken := config.LookupEnv("HASS_TOKEN", envMap, os.Getenv)

		if hassURL == "" || hassToken == "" {
			if c.GetBool("strict") {
				return fmt.Errorf("missing HASS_URL or HASS_TOKEN (checked environment and %s)", envFile)
			}
			c.Logger().Warn("HASS_URL or HASS_TOKEN not set; skipping sync", "env_file", envFile)
			if sum := c.Summary(); sum != nil {
				sum.AddLinef("skipped: missing HASS_URL/HASS_TOKEN (%s)", envFile)
				sum.SetShouldEmail(func(apprun.SummarySnapshot) bool { return false })
			}
			return nil
		}

		client, err := ha.NewClient(hassURL, hassToken, ha.WithHTTPClient(&http.Client{
			Timeout: time.Duration(cfg.TimeoutSeconds) * time.Second,
		}))
		if err != nil {
			return err
		}
		defer func() {
			if cerr := client.Close(); cerr != nil {
				slog.Debug("closing home assistant client", "err", cerr)
			}
		}()

		sum := c.Summary()
		if sum != nil {
			sum.SetShouldEmail(changesOrErrorsOnly)
		}

		update := c.GetBool("update") || c.GetBool("apply")
		s, err := syncer.New(
			client,
			cfg,
			syncer.WithUpdate(update),
			syncer.WithDiff(c.GetBool("diff") || c.GetBool("verbose")),
			syncer.WithPrune(c.GetBool("prune")),
			syncer.WithStrict(c.GetBool("strict")),
			syncer.WithOutput(c.Stdout()),
			syncer.WithSummary(sum),
		)
		if err != nil {
			return err
		}

		return s.Run(c.Context())
	}
}

func changesOrErrorsOnly(snap apprun.SummarySnapshot) bool {
	if strings.Contains(snap.Status, "failed") || snap.Error != "" || len(snap.Errors) > 0 {
		return true
	}
	return snap.Counters["drift"] > 0 ||
		snap.Counters["created"] > 0 ||
		snap.Counters["updated"] > 0 ||
		snap.Counters["deleted"] > 0
}
