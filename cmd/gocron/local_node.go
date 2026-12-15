package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/modules/setting"
	"github.com/urfave/cli"
)

// This is an on-host operator command, not a Web/API authentication bypass.
func localNodeProvisionCommand() cli.Command {
	return cli.Command{Name: "provision-local-node", Usage: "issue the Compose node identity to stdout (contains a secret)", Action: func(_ *cli.Context) error {
		app.InitEnv(AppVersion)
		if !app.Installed.Load() {
			return errors.New("GoCron must be installed first")
		}
		s, err := setting.Read(app.AppConfig)
		if err != nil {
			return errors.New("cannot read installation settings")
		}
		app.Setting = s
		models.Db = models.CreateDb()
		defer models.Db.Close()
		host := models.Host{Name: "node"}
		found, err := models.Db.Get(&host)
		if err != nil {
			return errors.New("cannot read local node record")
		}
		if found {
			// The node's persistent rotation state overrides bootstrap credentials.
			// Never replace an existing identity during installation or recovery.
			return errors.New("local node already registered; restore the original node identity and rotation state")
		}
		host.Alias, host.Port = "Local Compose node", 5921
		key, err := host.CreateWithNodeKey(s.NodeKeyStorageSecret)
		if err != nil {
			return errors.New("cannot issue local node identity")
		}
		_, err = fmt.Fprintf(os.Stdout, "%d %s\n", host.Id, key)
		return err
	}}
}
