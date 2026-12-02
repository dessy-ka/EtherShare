package network

import (
	"context"
	"log/slog"
	"sync"
)

// Manager coordinates Ethernet adapter enumeration, selection, and link monitoring.
type Manager struct {
	enumerator AdapterEnumerator
	monitor    *Monitor
	logger     *slog.Logger

	mu              sync.RWMutex
	allAdapters     []EthernetAdapter
	selectedAdapter *EthernetAdapter
	preferredIndex  uint32 // 0 = automatic
	handlers        []func(InterfaceEvent)
}

// NewManager creates a new network Manager with the platform AdapterEnumerator.
func NewManager(enumerator AdapterEnumerator, logger *slog.Logger) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	return &Manager{
		enumerator: enumerator,
		monitor:    NewMonitor(enumerator, logger),
		logger:     logger.With("component", "network.manager"),
	}
}

// Initialize enumerates adapters, selects the best Ethernet interface, and starts link monitoring.
func (m *Manager) Initialize(ctx context.Context) error {
	if err := m.RefreshAdapters(); err != nil {
		m.logger.Warn("initial adapter selection did not find ready Ethernet", "error", err)
	}

	events := m.monitor.Start(ctx)
	go func() {
		for ev := range events {
			m.logger.Info("interface event",
				"type", ev.Type,
				"if_index", ev.InterfaceIndex,
			)
			_ = m.RefreshAdapters()

			m.mu.RLock()
			handlers := append([]func(InterfaceEvent){}, m.handlers...)
			m.mu.RUnlock()
			for _, h := range handlers {
				h(ev)
			}
		}
	}()

	return nil
}

// RefreshAdapters re-enumerates adapters and updates the selected adapter.
func (m *Manager) RefreshAdapters() error {
	adapters, err := m.enumerator.Enumerate()
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.allAdapters = adapters

	// If user selected a specific adapter, try to keep it if still present and eligible.
	if m.preferredIndex != 0 {
		for _, a := range adapters {
			if a.InterfaceIndex == m.preferredIndex {
				copyA := a
				m.selectedAdapter = &copyA
				return nil
			}
		}
	}

	best, err := m.enumerator.SelectBest(adapters)
	if err != nil {
		m.selectedAdapter = nil
		return err
	}
	m.selectedAdapter = best
	return nil
}

// SetPreferredAdapter sets a manual adapter index (0 = automatic).
func (m *Manager) SetPreferredAdapter(ifIndex uint32) error {
	m.mu.Lock()
	m.preferredIndex = ifIndex
	m.mu.Unlock()
	return m.RefreshAdapters()
}

// GetSelectedAdapter returns a copy of the currently selected adapter, or nil.
func (m *Manager) GetSelectedAdapter() *EthernetAdapter {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.selectedAdapter == nil {
		return nil
	}
	copyA := *m.selectedAdapter
	return &copyA
}

// GetStatus returns the full NetworkStatus snapshot.
func (m *Manager) GetStatus() NetworkStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()

	adaptersCopy := make([]EthernetAdapter, len(m.allAdapters))
	copy(adaptersCopy, m.allAdapters)

	status := NetworkStatus{
		AllAdapters: adaptersCopy,
	}

	if m.selectedAdapter == nil {
		if len(adaptersCopy) == 0 {
			status.Status = StateNoAdapter
			status.ErrorMessage = "No physical Ethernet adapter detected"
		} else {
			status.Status = StateNoCable
			status.ErrorMessage = "Ethernet cable disconnected or adapter unavailable"
		}
		return status
	}

	sel := *m.selectedAdapter
	status.SelectedAdapter = &sel
	status.HasIPv6LinkLocal = IsIPv6LinkLocal(sel.IPv6LinkLocal)
	status.HasIPv4LinkLocal = IsIPv4LinkLocal(sel.IPv4LinkLocal)

	if !sel.MediaConnected {
		status.Status = StateNoCable
		status.ErrorMessage = "Ethernet cable disconnected"
	} else if !status.HasIPv6LinkLocal && !status.HasIPv4LinkLocal {
		status.Status = StateNoAddress
		status.ErrorMessage = "No usable link-local IPv6 or IPv4 address on selected adapter"
	} else {
		status.Status = StateReady
	}
	return status
}

// OnInterfaceEvent registers a callback for interface state changes.
func (m *Manager) OnInterfaceEvent(handler func(InterfaceEvent)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.handlers = append(m.handlers, handler)
}

// Stop stops background interface monitoring.
func (m *Manager) Stop() {
	m.monitor.Stop()
}
