package servers

import "regexp"

const (
	EventCrashed      = "crashed"
	EventStarted      = "started"
	EventStopped      = "stopped"
	EventJoined       = "joined"
	EventBackupFailed = "backup-failed"
)

var (
	ansiRe = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")
	joinRe = regexp.MustCompile(`^\[[^<>]*\]: ([.*\w]{1,32}) joined the game\s*$`)
)

func joinedPlayer(line string) string {
	m := joinRe.FindStringSubmatch(ansiRe.ReplaceAllString(line, ""))
	if m == nil {
		return ""
	}
	return m[1]
}

func (in *Instance) emit(kind, detail string) {
	if in.m != nil && in.m.OnEvent != nil {
		in.m.OnEvent(kind, in.cfg.ID, in.cfg.Name, detail)
	}
}

func (m *Manager) backupFailed(in *Instance, err error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.emit(EventBackupFailed, err.Error())
}
