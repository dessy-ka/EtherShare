package network

import (
	"context"
	"log/slog"
	"net"
	"sync"
	"time"
)

// Monitor watches Ethernet interfaces for link state and link-local address changes.
type Monitor struct {
	enumerator AdapterEnumerator
	logger     *slog.Logger
	interval   time.Duration

	mu       sync.Mutex
	running  bool
	cancel   context.CancelFunc
	lastSnap map[uint32]EthernetAdapter
}

// NewMonitor creates a new interface state monitor.
func NewMonitor(enumerator AdapterEnumerator, logger *slog.Logger) *Monitor {
	if logger == nil {
		logger = slog.Default()
	}
	return &Monitor{
		enumerator: enumerator,
		logger:     logger.With("component", "network.monitor"),
		interval:   2 * time.Second,
		lastSnap:   make(map[uint32]EthernetAdapter),
	}
}

// Start begins polling interface state and emits InterfaceEvents on changes.
func (m *Monitor) Start(ctx context.Context) <-chan InterfaceEvent {
	events := make(chan InterfaceEvent, 16)

	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		close(events)
		return events
	}
	m.running = true
	monCtx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.mu.Unlock()

	go func() {
		defer close(events)
		ticker := time.NewTicker(m.interval)
		defer ticker.Stop()

		// Capture initial snapshot
		if initial, err := m.enumerator.Enumerate(); err == nil {
			m.mu.Lock()
			for _, a := range initial {
				m.lastSnap[a.InterfaceIndex] = a
			}
			m.mu.Unlock()
		}

		for {
			select {
			case <-monCtx.Done():
				return
			case <-ticker.C:
				m.pollOnce(events)
			}
		}
	}()

	return events
}

// Stop halts the interface monitor.
func (m *Monitor) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.running = false
}

func (m *Monitor) pollOnce(events chan<- InterfaceEvent) {
	current, err := m.enumerator.Enumerate()
	if err != nil {
		m.logger.Warn("interface poll failed", "error", err)
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	currMap := make(map[uint32]EthernetAdapter, len(current))
	for _, a := range current {
		currMap[a.InterfaceIndex] = a
		prev, existed := m.lastSnap[a.InterfaceIndex]
		if !existed {
			if a.MediaConnected {
				copyA := a
				events <- InterfaceEvent{
					Type:           EventConnected,
					InterfaceIndex: a.InterfaceIndex,
					Adapter:        &copyA,
					Timestamp:      time.Now(),
				}
			}
			continue
		}

		if !prev.MediaConnected && a.MediaConnected {
			copyA := a
			events <- InterfaceEvent{
				Type:           EventConnected,
				InterfaceIndex: a.InterfaceIndex,
				Adapter:        &copyA,
				Timestamp:      time.Now(),
			}
		} else if prev.MediaConnected && !a.MediaConnected {
			copyA := a
			events <- InterfaceEvent{
				Type:           EventDisconnected,
				InterfaceIndex: a.InterfaceIndex,
				Adapter:        &copyA,
				Timestamp:      time.Now(),
			}
		} else if !ipEqual(prev.IPv6LinkLocal, a.IPv6LinkLocal) || !ipEqual(prev.IPv4LinkLocal, a.IPv4LinkLocal) {
			copyA := a
			events <- InterfaceEvent{
				Type:           EventAddressChanged,
				InterfaceIndex: a.InterfaceIndex,
				Adapter:        &copyA,
				Timestamp:      time.Now(),
			}
		}
	}

	for idx, prev := range m.lastSnap {
		if _, exists := currMap[idx]; !exists && prev.MediaConnected {
			copyPrev := prev
			events <- InterfaceEvent{
				Type:           EventDisconnected,
				InterfaceIndex: idx,
				Adapter:        &copyPrev,
				Timestamp:      time.Now(),
			}
		}
	}

	m.lastSnap = currMap
}

func ipEqual(a, b net.IP) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Equal(b)
}
