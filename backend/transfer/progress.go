package transfer

import (
	"sync"
	"time"
)

type sample struct {
	at    time.Time
	bytes int64
}

// ProgressTracker computes sliding-window throughput, ETA, and completion percentage.
type ProgressTracker struct {
	mu      sync.Mutex
	window  time.Duration
	samples []sample
}

// NewProgressTracker creates a ProgressTracker with a 5-second sliding window.
func NewProgressTracker() *ProgressTracker {
	return &ProgressTracker{
		window: 5 * time.Second,
	}
}

// Update records deltaBytes transferred at the current time.
func (p *ProgressTracker) Update(deltaBytes int64) {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()

	p.samples = append(p.samples, sample{at: now, bytes: deltaBytes})
	cutoff := now.Add(-p.window)
	trimIdx := 0
	for trimIdx < len(p.samples) && p.samples[trimIdx].at.Before(cutoff) {
		trimIdx++
	}
	if trimIdx > 0 {
		p.samples = p.samples[trimIdx:]
	}
}

// GetSpeed returns the current transfer speed in bytes per second.
func (p *ProgressTracker) GetSpeed() float64 {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()

	cutoff := now.Add(-p.window)
	var total int64
	var earliest time.Time
	for _, s := range p.samples {
		if s.at.Before(cutoff) {
			continue
		}
		if earliest.IsZero() || s.at.Before(earliest) {
			earliest = s.at
		}
		total += s.bytes
	}
	if total == 0 || earliest.IsZero() {
		return 0
	}
	elapsed := now.Sub(earliest).Seconds()
	if elapsed < 0.1 {
		elapsed = 0.1
	}
	return float64(total) / elapsed
}

// GetETA estimates remaining seconds from totalBytes and transferredBytes.
func (p *ProgressTracker) GetETA(totalBytes, transferredBytes int64) int64 {
	if transferredBytes >= totalBytes || totalBytes <= 0 {
		return 0
	}
	speed := p.GetSpeed()
	if speed <= 0 {
		return 0
	}
	remaining := float64(totalBytes - transferredBytes)
	return int64(remaining / speed)
}

// GetPercentage computes completion percentage clamped to [0, 100].
func (p *ProgressTracker) GetPercentage(totalBytes, transferredBytes int64) float64 {
	if totalBytes <= 0 {
		return 100
	}
	pct := (float64(transferredBytes) / float64(totalBytes)) * 100
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}
