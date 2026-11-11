package main

import (
	"context"
	"errors"
	"log"

	"github.com/egoist/mygo"

	"phroura/internal/app"
	"phroura/internal/devupdate"
	"phroura/internal/fsx"
	"phroura/internal/version"
)

// devUpdates is the dev channel (ADR-0036): mygo's updater, reading the
// builds that scripts/publish-dev.sh published on the server the window is
// connected to. mygo checks each build's signature against the public key
// built in, and never installs an older one.
type devUpdates struct{}

// newDevUpdates is the dev channel of builds of scripts/publish-dev.sh that
// can replace themselves where they are; nil otherwise, and blocked for a
// build of the channel that cannot.
func newDevUpdates() (updates app.Updates, blocked bool) {
	if version.Channel != "dev" {
		return nil, false
	}
	if !mygo.Updater.Enabled() {
		// mygo makes the new build next to the install directory: its
		// parent must be writable, as %LOCALAPPDATA%\Programs is.
		log.Print("dev channel: this build cannot update itself where it is installed")
		return nil, true
	}
	return devUpdates{}, false
}

func (devUpdates) Check(ctx context.Context, files *fsx.Client) (app.UpdateCheck, error) {
	if files == nil {
		return app.UpdateCheck{}, fsx.ErrClosed
	}
	// The source stays with the update Check returns, so that it installs
	// over this connection whatever a later check sets.
	mygo.Updater.SetSource(devupdate.New(files))
	up, err := mygo.Updater.Check(ctx)
	switch {
	case errors.Is(err, devupdate.ErrNoUpdates):
		return app.UpdateCheck{Unpublished: true}, nil
	case err != nil:
		return app.UpdateCheck{}, err
	case up == nil:
		return app.UpdateCheck{}, nil
	}
	return app.UpdateCheck{Offer: &app.UpdateOffer{Version: up.Version, Notes: up.Notes, Install: up.Install}}, nil
}

func (devUpdates) Relaunch() { mygo.App.Relaunch() }
