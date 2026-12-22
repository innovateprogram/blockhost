package stats

import (
	"context"
	"log"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/sensors"

	"blockhost/daemon/internal/store"
)

type Host struct {
	CPU       float64  `json:"cpu"`
	Cores     int      `json:"cores"`
	CPUModel  string   `json:"cpuModel"`
	MemUsed   uint64   `json:"memUsed"`
	MemTotal  uint64   `json:"memTotal"`
	DiskUsed  uint64   `json:"diskUsed"`
	DiskTotal uint64   `json:"diskTotal"`
	NetRx     float64  `json:"netRx"`
	NetTx     float64  `json:"netTx"`
	Temp      *float64 `json:"temp"`
	Uptime    uint64   `json:"uptime"`
	Hostname  string   `json:"hostname"`
	OS        string   `json:"os"`
	Kernel    string   `json:"kernel"`
}

type Sampler struct {
	dataDir string
	store   *store.Store
	servers func() []store.ServerSample

	mu  sync.RWMutex
	cur Host

	lastRx, lastTx uint64
	lastNet        time.Time
}

func NewSampler(dataDir string, st *store.Store, servers func() []store.ServerSample) *Sampler {
	s := &Sampler{dataDir: dataDir, store: st, servers: servers}
	s.cur.Cores = runtime.NumCPU()
	if info, err := cpu.Info(); err == nil && len(info) > 0 {
		s.cur.CPUModel = strings.TrimSpace(info[0].ModelName)
	}
	if hi, err := host.Info(); err == nil {
		s.cur.Hostname = hi.Hostname
		s.cur.OS = strings.TrimSpace(hi.Platform + " " + hi.PlatformVersion)
		s.cur.Kernel = hi.KernelVersion
	}
	cpu.Percent(0, false)
	s.sample()
	return s
}

func (s *Sampler) Current() Host {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cur
}

func TotalMemory() uint64 {
	if vm, err := mem.VirtualMemory(); err == nil {
		return vm.Total
	}
	return 0
}

func Usage(dir string) (memPct, diskPct float64, ok bool) {
	vm, err := mem.VirtualMemory()
	if err != nil || vm.Total == 0 {
		return 0, 0, false
	}
	du, err := disk.Usage(dir)
	if err != nil {
		return 0, 0, false
	}
	return float64(vm.Total-vm.Available) / float64(vm.Total) * 100, du.UsedPercent, true
}

func (s *Sampler) sample() {
	h := s.Current()
	if p, err := cpu.Percent(0, false); err == nil && len(p) > 0 {
		h.CPU = p[0]
	}
	if vm, err := mem.VirtualMemory(); err == nil {
		h.MemTotal = vm.Total
		h.MemUsed = vm.Total - vm.Available
	}
	if du, err := disk.Usage(s.dataDir); err == nil {
		h.DiskTotal = du.Total
		h.DiskUsed = du.Used
	}
	if counters, err := net.IOCounters(true); err == nil {
		var rx, tx uint64
		for _, c := range counters {
			if c.Name == "lo" {
				continue
			}
			rx += c.BytesRecv
			tx += c.BytesSent
		}
		now := time.Now()
		if !s.lastNet.IsZero() && rx >= s.lastRx && tx >= s.lastTx {
			dt := now.Sub(s.lastNet).Seconds()
			if dt > 0 {
				h.NetRx = float64(rx-s.lastRx) / dt
				h.NetTx = float64(tx-s.lastTx) / dt
			}
		}
		s.lastRx, s.lastTx, s.lastNet = rx, tx, now
	}
	h.Temp = cpuTemp()
	if up, err := host.Uptime(); err == nil {
		h.Uptime = up
	}
	s.mu.Lock()
	s.cur = h
	s.mu.Unlock()
}

func cpuTemp() *float64 {
	temps, err := sensors.TemperaturesWithContext(context.Background())
	if len(temps) == 0 && err != nil {
		return nil
	}
	var best, any float64
	for _, t := range temps {
		if t.Temperature <= 0 || t.Temperature > 150 {
			continue
		}
		k := strings.ToLower(t.SensorKey)
		if strings.Contains(k, "coretemp") || strings.Contains(k, "k10temp") || strings.Contains(k, "cpu") || strings.Contains(k, "package") || strings.Contains(k, "tctl") {
			if t.Temperature > best {
				best = t.Temperature
			}
		}
		if t.Temperature > any {
			any = t.Temperature
		}
	}
	if best > 0 {
		return &best
	}
	if any > 0 {
		return &any
	}
	return nil
}

func (s *Sampler) Run(ctx context.Context, active func() bool) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var last, lastRecord, lastPrune time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if time.Since(lastPrune) > time.Hour {
			lastPrune = time.Now()
			if err := s.store.Prune(time.Now().Add(-7 * 24 * time.Hour).Unix()); err != nil {
				log.Printf("prune stats: %v", err)
			}
		}
		if !active() {
			s.lastNet = time.Time{}
			continue
		}
		if time.Since(last) < 5*time.Second {
			continue
		}
		last = time.Now()
		s.sample()
		if time.Since(lastRecord) >= 10*time.Second {
			lastRecord = time.Now()
			s.record()
		}
	}
}

func (s *Sampler) record() {
	h := s.Current()
	now := time.Now().Unix()
	err := s.store.InsertHostSample(store.HostSample{
		TS: now, CPU: h.CPU, MemUsed: h.MemUsed, MemTotal: h.MemTotal,
		DiskUsed: h.DiskUsed, DiskTotal: h.DiskTotal, NetRx: h.NetRx, NetTx: h.NetTx, Temp: h.Temp,
	})
	if err != nil {
		log.Printf("record host stats: %v", err)
	}
	for _, v := range s.servers() {
		v.TS = now
		if err := s.store.InsertServerSample(v); err != nil {
			log.Printf("record server stats: %v", err)
		}
	}
}

type Activity struct {
	last  atomic.Int64
	conns atomic.Int32
}

func NewActivity() *Activity {
	a := &Activity{}
	a.Touch()
	return a
}

func (a *Activity) Touch() {
	a.last.Store(time.Now().UnixNano())
}

func (a *Activity) Open() func() {
	a.conns.Add(1)
	a.Touch()
	return func() {
		a.conns.Add(-1)
		a.Touch()
	}
}

func (a *Activity) Active() bool {
	return a.conns.Load() > 0 || time.Since(time.Unix(0, a.last.Load())) < 30*time.Second
}
