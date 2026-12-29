package app

import (
	"sync"
	"time"
)

// scheduler 是单 goroutine + 定时器的自动更换调度器：
// 每次到点调用 trigger（非阻塞地发起一次取图或跳过）；间隔变化时重置计时；Stop 后停止计时。
type scheduler struct {
	after   func(time.Duration) <-chan time.Time
	trigger func()

	mu       sync.Mutex
	interval time.Duration
	running  bool
	stopCh   chan struct{}
	kickCh   chan struct{}
}

func newScheduler(after func(time.Duration) <-chan time.Time, trigger func()) *scheduler {
	if after == nil {
		after = time.After
	}
	return &scheduler{after: after, trigger: trigger}
}

// Start 以间隔 d 启动（或更新）计时；d <= 0 等价于 Stop。
func (s *scheduler) Start(d time.Duration) {
	s.mu.Lock()
	if d <= 0 {
		s.stopLocked()
		s.mu.Unlock()
		return
	}
	s.interval = d
	if s.running {
		s.mu.Unlock()
		s.kick()
		return
	}
	s.running = true
	s.stopCh = make(chan struct{})
	s.kickCh = make(chan struct{}, 1)
	stopCh, kickCh := s.stopCh, s.kickCh
	s.mu.Unlock()
	go s.loop(stopCh, kickCh)
}

// Stop 停止计时（幂等）。
func (s *scheduler) Stop() {
	s.mu.Lock()
	s.stopLocked()
	s.mu.Unlock()
}

func (s *scheduler) stopLocked() {
	if !s.running {
		return
	}
	s.running = false
	close(s.stopCh)
	s.stopCh = nil
	s.kickCh = nil
}

func (s *scheduler) kick() {
	s.mu.Lock()
	kick := s.kickCh
	s.mu.Unlock()
	if kick == nil {
		return
	}
	select {
	case kick <- struct{}{}:
	default:
	}
}

func (s *scheduler) loop(stopCh, kickCh <-chan struct{}) {
	for {
		s.mu.Lock()
		if !s.running || s.stopCh != stopCh {
			s.mu.Unlock()
			return
		}
		d := s.interval
		after := s.after
		s.mu.Unlock()

		timer := after(d)
		select {
		case <-stopCh:
			return
		case <-kickCh:
			// 间隔或开关变化：以新间隔重新计时。
			continue
		case <-timer:
			s.trigger()
		}
	}
}
