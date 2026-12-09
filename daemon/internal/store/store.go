package store

import (
	"database/sql"
	"encoding/json"
	"os"
	"time"

	_ "modernc.org/sqlite"
)

type Server struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Type         string    `json:"type"`
	Version      string    `json:"version"`
	RAMMB        int       `json:"ramMB"`
	Port         int       `json:"port"`
	RconPort     int       `json:"rconPort"`
	RconPassword string    `json:"rconPassword"`
	JavaMajor    int       `json:"javaMajor"`
	Installed    bool      `json:"installed"`
	CreatedAt    time.Time `json:"createdAt"`

	BackupEnabled       bool `json:"backupEnabled"`
	BackupIntervalHours int  `json:"backupIntervalHours"`
	BackupKeep          int  `json:"backupKeep"`

	Public      bool `json:"public"`
	Crossplay   bool `json:"crossplay"`
	BedrockPort int  `json:"bedrockPort,omitempty"`
}

type HostSample struct {
	TS        int64    `json:"ts"`
	CPU       float64  `json:"cpu"`
	MemUsed   uint64   `json:"memUsed"`
	MemTotal  uint64   `json:"memTotal"`
	DiskUsed  uint64   `json:"diskUsed"`
	DiskTotal uint64   `json:"diskTotal"`
	NetRx     float64  `json:"netRx"`
	NetTx     float64  `json:"netTx"`
	Temp      *float64 `json:"temp"`
}

type ServerSample struct {
	TS       int64    `json:"ts"`
	ServerID string   `json:"-"`
	CPU      float64  `json:"cpu"`
	Mem      uint64   `json:"mem"`
	Players  int      `json:"players"`
	TPS      *float64 `json:"tps"`
}

type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS servers (id TEXT PRIMARY KEY, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS host_stats (
	ts INTEGER NOT NULL, cpu REAL, mem_used INTEGER, mem_total INTEGER,
	disk_used INTEGER, disk_total INTEGER, net_rx REAL, net_tx REAL, temp REAL
);
CREATE INDEX IF NOT EXISTS host_stats_ts ON host_stats(ts);
CREATE TABLE IF NOT EXISTS server_stats (
	ts INTEGER NOT NULL, server_id TEXT NOT NULL, cpu REAL, mem INTEGER, players INTEGER, tps REAL
);
CREATE INDEX IF NOT EXISTS server_stats_idx ON server_stats(server_id, ts);
CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS tokens (
	id TEXT PRIMARY KEY, hash TEXT NOT NULL UNIQUE, kind TEXT NOT NULL, name TEXT NOT NULL,
	created INTEGER NOT NULL, last_used INTEGER NOT NULL, expires INTEGER NOT NULL
);
`

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		os.Chmod(path+suffix, 0o600)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) Servers() ([]Server, error) {
	rows, err := s.db.Query(`SELECT data FROM servers`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Server
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var srv Server
		if err := json.Unmarshal([]byte(data), &srv); err != nil {
			return nil, err
		}
		out = append(out, srv)
	}
	return out, rows.Err()
}

func (s *Store) SaveServer(srv Server) error {
	data, err := json.Marshal(srv)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO servers(id, data) VALUES(?, ?) ON CONFLICT(id) DO UPDATE SET data = excluded.data`, srv.ID, string(data))
	return err
}

func (s *Store) DeleteServer(id string) error {
	if _, err := s.db.Exec(`DELETE FROM servers WHERE id = ?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM server_stats WHERE server_id = ?`, id)
	return err
}

func (s *Store) InsertHostSample(h HostSample) error {
	var temp any
	if h.Temp != nil {
		temp = *h.Temp
	}
	_, err := s.db.Exec(`INSERT INTO host_stats(ts, cpu, mem_used, mem_total, disk_used, disk_total, net_rx, net_tx, temp) VALUES(?,?,?,?,?,?,?,?,?)`,
		h.TS, h.CPU, h.MemUsed, h.MemTotal, h.DiskUsed, h.DiskTotal, h.NetRx, h.NetTx, temp)
	return err
}

func (s *Store) InsertServerSample(v ServerSample) error {
	var tps any
	if v.TPS != nil {
		tps = *v.TPS
	}
	_, err := s.db.Exec(`INSERT INTO server_stats(ts, server_id, cpu, mem, players, tps) VALUES(?,?,?,?,?,?)`,
		v.TS, v.ServerID, v.CPU, v.Mem, v.Players, tps)
	return err
}

func (s *Store) HostHistory(since int64, step int64) ([]HostSample, error) {
	rows, err := s.db.Query(`SELECT (ts / ?) * ? AS b, AVG(cpu), AVG(mem_used), MAX(mem_total), AVG(disk_used), MAX(disk_total), AVG(net_rx), AVG(net_tx), AVG(temp)
		FROM host_stats WHERE ts >= ? GROUP BY b ORDER BY b`, step, step, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HostSample{}
	for rows.Next() {
		var h HostSample
		var memUsed, diskUsed float64
		var temp sql.NullFloat64
		if err := rows.Scan(&h.TS, &h.CPU, &memUsed, &h.MemTotal, &diskUsed, &h.DiskTotal, &h.NetRx, &h.NetTx, &temp); err != nil {
			return nil, err
		}
		h.MemUsed = uint64(memUsed)
		h.DiskUsed = uint64(diskUsed)
		if temp.Valid {
			t := temp.Float64
			h.Temp = &t
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) ServerHistory(id string, since int64, step int64) ([]ServerSample, error) {
	rows, err := s.db.Query(`SELECT (ts / ?) * ? AS b, AVG(cpu), AVG(mem), MAX(players), AVG(tps)
		FROM server_stats WHERE server_id = ? AND ts >= ? GROUP BY b ORDER BY b`, step, step, id, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ServerSample{}
	for rows.Next() {
		var v ServerSample
		var mem float64
		var tps sql.NullFloat64
		if err := rows.Scan(&v.TS, &v.CPU, &mem, &v.Players, &tps); err != nil {
			return nil, err
		}
		v.Mem = uint64(mem)
		if tps.Valid {
			t := tps.Float64
			v.TPS = &t
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) Prune(before int64) error {
	if _, err := s.db.Exec(`DELETE FROM host_stats WHERE ts < ?`, before); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM server_stats WHERE ts < ?`, before)
	return err
}

func (s *Store) Setting(key string) (string, bool, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	return v, err == nil, err
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

func (s *Store) DeleteSetting(key string) error {
	_, err := s.db.Exec(`DELETE FROM settings WHERE key = ?`, key)
	return err
}

type Token struct {
	ID       string `json:"id"`
	Hash     string `json:"-"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Created  int64  `json:"created"`
	LastUsed int64  `json:"lastUsed"`
	Expires  int64  `json:"expires"`
}

func (s *Store) InsertToken(t Token) error {
	_, err := s.db.Exec(`INSERT INTO tokens(id, hash, kind, name, created, last_used, expires) VALUES(?,?,?,?,?,?,?)`,
		t.ID, t.Hash, t.Kind, t.Name, t.Created, t.LastUsed, t.Expires)
	return err
}

func (s *Store) TokenByHash(hash string) (Token, bool, error) {
	var t Token
	err := s.db.QueryRow(`SELECT id, hash, kind, name, created, last_used, expires FROM tokens WHERE hash = ?`, hash).
		Scan(&t.ID, &t.Hash, &t.Kind, &t.Name, &t.Created, &t.LastUsed, &t.Expires)
	if err == sql.ErrNoRows {
		return t, false, nil
	}
	return t, err == nil, err
}

func (s *Store) TouchToken(id string, lastUsed, expires int64) error {
	_, err := s.db.Exec(`UPDATE tokens SET last_used = ?, expires = ? WHERE id = ?`, lastUsed, expires, id)
	return err
}

func (s *Store) Tokens(kind string) ([]Token, error) {
	rows, err := s.db.Query(`SELECT id, hash, kind, name, created, last_used, expires FROM tokens WHERE kind = ? ORDER BY created`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		var t Token
		if err := rows.Scan(&t.ID, &t.Hash, &t.Kind, &t.Name, &t.Created, &t.LastUsed, &t.Expires); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) DeleteToken(id string) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM tokens WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) DeleteTokens(kind string) error {
	_, err := s.db.Exec(`DELETE FROM tokens WHERE kind = ?`, kind)
	return err
}

func (s *Store) PruneTokens(now int64) error {
	_, err := s.db.Exec(`DELETE FROM tokens WHERE expires > 0 AND expires < ?`, now)
	return err
}
