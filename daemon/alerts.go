package main

import (
	"blockhost/daemon/internal/notify"
	"blockhost/daemon/internal/servers"
)

func serverAlerts(nt *notify.Service) func(kind, id, name, detail string) {
	return func(kind, id, name, detail string) {
		a := notify.Alert{Server: id}
		switch kind {
		case servers.EventCrashed:
			a.Kind, a.Title, a.Text = notify.Crash, name+" crashed", detail
		case servers.EventStarted:
			a.Kind, a.Title, a.Text = notify.State, name+" is running", "Players can join now."
		case servers.EventStopped:
			a.Kind, a.Title, a.Text = notify.State, name+" stopped", "The server was shut down."
		case servers.EventBackupFailed:
			a.Kind, a.Title, a.Text = notify.Backup, "Backup of "+name+" failed", detail
		case servers.EventJoined:
			a.Kind, a.Title, a.Text = notify.Join, detail+" joined "+name, "They are playing now."
		default:
			return
		}
		nt.Send(a)
	}
}
