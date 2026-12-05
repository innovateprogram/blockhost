package servers

import "sync"

const backlogSize = 2000

type Event struct {
	Type string `json:"t"`
	Data string `json:"d"`
}

type Console struct {
	mu    sync.Mutex
	lines []string
	start int
	subs  map[chan Event]struct{}
}

func newConsole() *Console {
	return &Console{subs: map[chan Event]struct{}{}}
}

func (c *Console) Line(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.lines) < backlogSize {
		c.lines = append(c.lines, s)
	} else {
		c.lines[c.start] = s
		c.start = (c.start + 1) % backlogSize
	}
	c.broadcast(Event{Type: "line", Data: s})
}

func (c *Console) Emit(e Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.broadcast(e)
}

func (c *Console) broadcast(e Event) {
	for ch := range c.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

func (c *Console) Watch() (chan Event, func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan Event, 512)
	c.subs[ch] = struct{}{}
	return ch, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if _, ok := c.subs[ch]; ok {
			delete(c.subs, ch)
			close(ch)
		}
	}
}

func (c *Console) Subscribe() ([]string, chan Event, func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	backlog := make([]string, 0, len(c.lines))
	backlog = append(backlog, c.lines[c.start:]...)
	backlog = append(backlog, c.lines[:c.start]...)
	ch := make(chan Event, 512)
	c.subs[ch] = struct{}{}
	return backlog, ch, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if _, ok := c.subs[ch]; ok {
			delete(c.subs, ch)
			close(ch)
		}
	}
}
