package cmd

import "github.com/dowhaus/apprun"

const (
	defaultConfigPath = "/config/gofig/hasync.yaml"
	defaultEnvFile    = "/config/gofig/secrets/hass.env"
)

// RootCmd registers persistent flags, summary output, and subcommands.
func RootCmd(c *apprun.Cmd) func() error {
	c.RegisterPersistentString("env-file", "", defaultEnvFile, "path to env file with HASS_URL and HASS_TOKEN")
	c.RegisterPersistentBool("diff", "d", false, "show setting diffs")
	c.RegisterPersistentBool("apply", "", false, "apply changes (alias for -u/--update)")
	c.RegisterPersistentBool("prune", "", false, "remove dead restored: true entities matching cleanup rules when -u/--apply is set")
	c.RegisterPersistentBool("strict", "", false, "fail if credentials or configured entities are missing")

	c.AddSubCommand("sync", "reconcile Home Assistant settings against config (use -u/--apply to write)", syncCmd)
	c.AddSummary("hasync")

	return syncCmd(c)
}
