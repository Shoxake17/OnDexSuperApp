package shaddiy

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"sync"
)

// ErrStopped — egasi sinovni to'xtatdi.
var ErrStopped = errors.New("sinov egasi tomonidan to'xtatildi")

// Control — pauza / davom / to'xtatish. Manbalar: kompyuter klaviaturasi
// (p, q) va telefonning OVOZ tugmalari (pastga — pauza/davom, tepaga
// ikki marta — to'xtatish).
type Control struct {
	mu      sync.Mutex
	paused  bool
	stopped bool
	wake    chan struct{}
	OnState func(state string)
	upCount int
}

func NewControl() *Control { return &Control{wake: make(chan struct{}, 1)} }

// Toggle — pauza <-> davom.
func (c *Control) Toggle() {
	c.mu.Lock()
	c.paused = !c.paused
	p := c.paused
	c.mu.Unlock()
	c.notify(map[bool]string{true: "pauza", false: "davom"}[p])
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// Stop — sinovni tugatish.
func (c *Control) Stop() {
	c.mu.Lock()
	c.stopped = true
	c.mu.Unlock()
	c.notify("to'xtatildi")
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Control) notify(s string) {
	if c.OnState != nil {
		c.OnState(s)
	}
}

// Wait — pauzada bo'lsa davom ettirilguncha kutadi; to'xtatilgan bo'lsa xato.
func (c *Control) Wait(ctx context.Context) error {
	if c == nil {
		return ctx.Err()
	}
	for {
		c.mu.Lock()
		stopped, paused := c.stopped, c.paused
		c.mu.Unlock()
		if stopped {
			return ErrStopped
		}
		if !paused {
			return ctx.Err()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.wake:
		}
	}
}

// Keyboard — kompyuterdan: "p" + Enter — pauza/davom, "q" + Enter — to'xtatish.
func (c *Control) Keyboard(r io.Reader) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		switch strings.ToLower(strings.TrimSpace(sc.Text())) {
		case "p", "":
			c.Toggle()
		case "q":
			c.Stop()
			return
		}
	}
}

// PhoneKeys — telefonning ovoz tugmalari (`adb shell getevent -lq`).
func (c *Control) PhoneKeys(ctx context.Context, adbBin, serial string) {
	args := []string{"shell", "getevent", "-lq"}
	if serial != "" {
		args = append([]string{"-s", serial}, args...)
	}
	cmd := exec.CommandContext(ctx, adbBin, args...) //nolint:gosec // adb yo'li operator sozlamasidan
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return
	}
	defer func() { _ = cmd.Wait() }()
	c.scanKeys(out)
}

func (c *Control) scanKeys(r io.Reader) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		if !strings.Contains(line, " DOWN") {
			continue
		}
		switch {
		case strings.Contains(line, "KEY_VOLUMEDOWN"):
			c.upCount = 0
			c.Toggle()
		case strings.Contains(line, "KEY_VOLUMEUP"):
			c.upCount++
			if c.upCount >= 2 {
				c.Stop()
				return
			}
		}
	}
}
