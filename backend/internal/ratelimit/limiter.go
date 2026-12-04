// Package ratelimit 提供按主机的请求节流，避免对公开数据源造成压力。
package ratelimit

import (
	"context"
	"math/rand/v2"
	"sync"
	"time"
)

// Limiter 保证同一主机两次请求之间有最小间隔，并支持临时冷却。
type Limiter struct {
	mu       sync.Mutex
	next     map[string]time.Time
	min      map[string]time.Duration
	fallback time.Duration
	jitter   float64
}

// New 创建限速器；perHost 覆盖默认值。
func New(fallback time.Duration, perHost map[string]time.Duration) *Limiter {
	min := make(map[string]time.Duration, len(perHost))
	for host, d := range perHost {
		min[host] = d
	}
	return &Limiter{next: map[string]time.Time{}, min: min, fallback: fallback, jitter: 0.25}
}

// Wait 阻塞到可以请求该主机为止。
func (l *Limiter) Wait(ctx context.Context, host string) error {
	for {
		l.mu.Lock()
		now := time.Now()
		at, ok := l.next[host]
		if !ok || !at.After(now) {
			interval := l.min[host]
			if interval <= 0 {
				interval = l.fallback
			}
			delay := time.Duration(float64(interval) * (1 + (rand.Float64()*2-1)*l.jitter))
			if delay < 0 {
				delay = interval
			}
			l.next[host] = now.Add(delay)
			l.mu.Unlock()
			return nil
		}
		l.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(at.Sub(now)):
		}
	}
}

// Cooldown 让主机在一段时间内不再被请求（例如收到 429/403）。
func (l *Limiter) Cooldown(host string, d time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	at := time.Now().Add(d)
	if at.After(l.next[host]) {
		l.next[host] = at
	}
}

// SetMin 调整某主机的请求最小间隔。
func (l *Limiter) SetMin(host string, d time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.min[host] = d
}
