package main

import (
	"github.com/dowhaus/apprun"
	"github.com/dowhaus/hasync/internal/cmd"
)

func main() {
	myApp := apprun.NewCLI(
		cmd.RootCmd,
		"hasync",
		"Declaratively reconcile Home Assistant .storage settings via live WebSocket/REST API",
		apprun.WithAutoDotEnv(true),
		apprun.WithSummaryMailer(apprun.NewSMTPMailerFromConfig(
			"hasync",
			"/config/gofig/secrets",
			"/config/gofig",
			"/etc/gofig/secrets",
			"/etc/gofig",
		)),
	)
	myApp.Run()
}
