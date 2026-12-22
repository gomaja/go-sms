// SPDX-License-Identifier: MIT

package sms

import (
	"bytes"
	"encoding/binary"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gomaja/go-sms/encoding/tpdu"
	"github.com/stretchr/testify/require"
)

// The collector serializes Now and AfterFunc. Tests inspect the timer list
// between batches of calls, and may race a timer's delivery against Stop.
type manualClock struct {
	now    time.Time
	timers []*manualTimer
}

func (m *manualClock) Now() time.Time { return m.now }
func (m *manualClock) AfterFunc(d time.Duration, f func()) collectorTimer {
	timer := &manualTimer{due: m.now.Add(d), callback: f}
	m.timers = append(m.timers, timer)
	return timer
}

type manualTimer struct {
	due      time.Time
	callback func()
	claimed  atomic.Bool
}

func (m *manualTimer) Stop() bool { return !m.claimed.Swap(true) }

// claim separates the instant a timer fires from its callback getting the lock.
func (m *manualTimer) claim() func() {
	if m.claimed.Swap(true) {
		return nil
	}
	return m.callback
}

func (m *manualTimer) fire() {
	if f := m.claim(); f != nil {
		f()
	}
}

func timedCollector(options ...CollectorOption) (*Collector, *manualClock) {
	clock := &manualClock{now: time.Unix(100, 0).UTC()}
	c := NewCollector(options...)
	c.clock = clock
	return c, clock
}

func statsPart(ref, total, seq byte) *tpdu.TPDU {
	p := &tpdu.TPDU{OA: tpdu.Address{Addr: "private-number"}, UD: []byte("private-text")}
	p.SetUDH(tpdu.UserDataHeader{{ID: tpdu.IEIConcat8Bit, Data: []byte{ref, total, seq}}})
	return p
}

func collectPart(t *testing.T, c *Collector, ref, total, seq byte) []*tpdu.TPDU {
	t.Helper()
	out, err := c.Collect(statsPart(ref, total, seq))
	require.NoError(t, err)
	return out
}

func TestCollectorStats(t *testing.T) {
	var zero Collector
	require.Zero(t, testing.AllocsPerRun(100, func() { zero.Stats() }))
	require.Zero(t, zero.Stats())
	c, clock := timedCollector(WithReassemblyTimeout(time.Minute))
	defer c.Close()
	submitted, err := tpdu.NewSubmit()
	require.NoError(t, err)
	command, err := tpdu.NewCommand()
	require.NoError(t, err)
	for _, p := range []*tpdu.TPDU{nil, submitted, command} {
		_, err := c.Collect(p)
		require.Error(t, err)
	}
	out, err := c.Collect(&tpdu.TPDU{})
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, collectPart(t, c, 1, 1, 1), 1)
	start := clock.Now()
	for _, seq := range []byte{4, 2} {
		_, err := c.Collect(statsPart(231, 5, seq), WithOriginator("private-origin"))
		require.NoError(t, err)
		clock.now = clock.now.Add(time.Second)
	}
	_, err = c.Collect(statsPart(231, 5, 2), WithOriginator("private-origin"))
	require.ErrorIs(t, err, ErrDuplicateSegment)
	want := CollectorStats{ActivePipes: 1, HeldSegments: 2, PeakHeld: 2, SingleSegment: 2, Duplicates: 1, Rejected: 3}
	require.Equal(t, want, c.Stats())
	require.Zero(t, testing.AllocsPerRun(100, func() { c.Stats() }))
	pipes := c.Pipes()
	require.Len(t, pipes, 1)
	p := pipes[0]
	require.Equal(t, []int{1, 3, 5}, p.Missing())
	require.Nil(t, (Pipe{Total: 1, Received: 1, Segments: out}).Missing())
	require.Len(t, clock.timers, 1)
	require.Equal(t, start.Add(time.Minute), clock.timers[0].due)
	summary := p.Summary()
	require.Equal(t, PipeSummary{SmsType: tpdu.SmsDeliver, Total: 5, Received: 2, MissingCount: 3, CreatedAt: start, ExpiresAt: start.Add(time.Minute)}, summary)
	var log bytes.Buffer
	slog.New(slog.NewJSONHandler(&log, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return a
		},
	})).Info("snapshot", "counts", c.Stats(), "pipe", summary)
	for _, s := range []string{summary.String(), log.String()} {
		for _, value := range []string{"private-", "231", "originator", "address", "\"segments\""} {
			require.NotContains(t, s, value)
		}
		require.Contains(t, s, "missing_count")
		require.Contains(t, s, "1970-01-01T00:01:40Z")
	}
	require.Len(t, summary.LogValue().Group(), 7)
	require.Len(t, c.Stats().LogValue().Group(), 10)
	c.Close()
	c.Close()
	_, err = c.Collect(nil)
	require.ErrorIs(t, err, ErrClosed)
	want.ActivePipes, want.HeldSegments, want.ExpiredClosed, want.Rejected = 0, 0, 1, 4
	require.Equal(t, want, c.Stats())
}

func TestCollectorTimerOrder(t *testing.T) {
	t.Run("before completion", func(t *testing.T) {
		c, clock := timedCollector()
		defer c.Close()
		collectPart(t, c, 1, 2, 1)
		clock.timers[0].fire()
		require.Nil(t, collectPart(t, c, 1, 2, 2))
		require.Equal(t, []int{1}, c.Pipes()[0].Missing())
		require.Equal(t, CollectorStats{ActivePipes: 1, HeldSegments: 1, PeakHeld: 1, ExpiredTimeout: 1}, c.Stats())
	})
	t.Run("after completion", func(t *testing.T) {
		c, clock := timedCollector()
		defer c.Close()
		collectPart(t, c, 1, 2, 1)
		require.Len(t, collectPart(t, c, 1, 2, 2), 2)
		require.Nil(t, clock.timers[0].claim())
		require.Equal(t, CollectorStats{PeakHeld: 1, Completed: 1}, c.Stats())
	})
	t.Run("delayed past key reuse", func(t *testing.T) {
		c, clock := timedCollector()
		collectPart(t, c, 1, 2, 1)
		delayed := clock.timers[0].claim()
		require.NotNil(t, delayed)
		require.Len(t, collectPart(t, c, 1, 2, 2), 2)
		collectPart(t, c, 1, 2, 1)
		delayed()
		require.Equal(t, CollectorStats{ActivePipes: 1, HeldSegments: 1, PeakHeld: 1, Completed: 1}, c.Stats())
		clock.timers[1].fire()
		c.Close()
		require.Equal(t, CollectorStats{PeakHeld: 1, Completed: 1, ExpiredTimeout: 1}, c.Stats())
	})
	t.Run("limit wins while timeout is pending", func(t *testing.T) {
		c, clock := timedCollector(WithReassemblyLimit(1))
		collectPart(t, c, 1, 3, 1)
		delayed := clock.timers[0].claim()
		require.NotNil(t, delayed)
		clock.now = clock.timers[0].due
		collectPart(t, c, 1, 3, 2) // self-eviction, new timer for the same key
		delayed()
		require.Equal(t, []int{1, 3}, c.Pipes()[0].Missing())
		require.Equal(t, clock.now, c.Pipes()[0].CreatedAt)
		clock.timers[1].fire() // timeout wins before the next insertion
		collectPart(t, c, 2, 3, 1)
		c.Close()
		require.Equal(t, CollectorStats{PeakHeld: 1, ExpiredClosed: 1, ExpiredLimit: 1, ExpiredTimeout: 1}, c.Stats())
	})
	t.Run("disabled", func(t *testing.T) {
		c, clock := timedCollector(WithReassemblyTimeout(0))
		defer c.Close()
		collectPart(t, c, 1, 2, 1)
		p := c.Pipes()[0]
		require.True(t, p.ExpiresAt.IsZero())
		require.Equal(t, clock.now, p.CreatedAt)
		require.Empty(t, clock.timers)
	})
}

func TestCollectorStatsDuringHandler(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	c, clock := timedCollector(WithExpiryHandler(func(_ []*tpdu.TPDU, _ error) {
		close(entered)
		<-release
	}))
	collectPart(t, c, 1, 2, 1)
	c.mu.Lock()
	started := make(chan struct{})
	go func() {
		close(started)
		clock.timers[0].fire()
	}()
	<-started
	c.mu.Unlock()
	<-entered
	got := c.Stats()
	close(release)
	c.Close()
	require.Equal(t, CollectorStats{PeakHeld: 1, ExpiredTimeout: 1}, got)
}

func TestCollectorStatsHandlerPanic(t *testing.T) {
	c, _ := timedCollector(WithReassemblyLimit(2), WithExpiryHandler(func(_ []*tpdu.TPDU, reason error) { panic(reason) }))
	collectPart(t, c, 1, 2, 1)
	collectPart(t, c, 2, 2, 1)
	require.PanicsWithValue(t, ErrReassemblyLimit, func() { collectPart(t, c, 3, 2, 1) })
	require.Equal(t, CollectorStats{ActivePipes: 2, HeldSegments: 2, PeakHeld: 2, ExpiredLimit: 1}, c.Stats())
	require.PanicsWithValue(t, ErrClosed, c.Close)
	c.Close()
	require.Equal(t, CollectorStats{PeakHeld: 2, ExpiredLimit: 1, ExpiredClosed: 2}, c.Stats())
}

// Check between batches, since Stats and Pipes are separate snapshots.
func checkOccupancy(t *testing.T, c *Collector) {
	t.Helper()
	s, pipes := c.Stats(), c.Pipes()
	require.Equal(t, s.ActivePipes, len(pipes))
	held := 0
	for _, p := range pipes {
		var missing []int
		for i, part := range p.Segments {
			if part == nil {
				missing = append(missing, i+1)
			}
		}
		require.Equal(t, missing, p.Missing())
		require.Equal(t, len(missing), p.Summary().MissingCount)
		require.Equal(t, p.Total-len(missing), p.Received)
		held += p.Received
	}
	require.Equal(t, held, s.HeldSegments)
	require.LessOrEqual(t, s.ActivePipes, held)
	require.GreaterOrEqual(t, s.PeakHeld, held)
}

func TestCollectorStatsConcurrent(t *testing.T) {
	const rounds, workers = 24, 16
	var mu sync.Mutex
	var accepted, settled [rounds * workers]int
	reasons := map[error]uint64{}
	record := func(parts []*tpdu.TPDU, reason error) {
		mu.Lock()
		defer mu.Unlock()
		reasons[reason]++
		for _, p := range parts {
			if p != nil {
				settled[binary.BigEndian.Uint16(p.UD)]++
			}
		}
	}
	c, clock := timedCollector(WithReassemblyLimit(8), WithExpiryHandler(record))
	for round := 0; round < rounds; round++ {
		var wg sync.WaitGroup
		start := make(chan struct{})
		race := func(f func()) {
			wg.Add(1)
			go func() { defer wg.Done(); <-start; f() }()
		}
		for _, timer := range clock.timers {
			if !timer.claimed.Load() {
				race(timer.fire)
			}
		}
		if round == rounds-1 {
			race(c.Close)
			race(c.Close)
		}
		for w := 0; w < workers; w++ {
			id := round*workers + w
			race(func() {
				p := statsPart(byte(w%10), 3, byte((round+w/10)%3+1))
				p.UD = binary.BigEndian.AppendUint16(nil, uint16(id))
				parts, err := c.Collect(p)
				switch err {
				case nil:
					accepted[id]++
					if parts != nil {
						record(parts, nil)
					}
				case ErrClosed, ErrDuplicateSegment:
				default:
					t.Errorf("Collect: %v", err)
				}
				s := c.Stats()
				if s.ActivePipes > s.HeldSegments || s.PeakHeld < s.HeldSegments || s.PeakHeld > 8 {
					t.Errorf("inconsistent occupancy: %+v", s)
				}
				c.Pipes()
			})
		}
		close(start)
		wg.Wait()
		checkOccupancy(t, c)
	}
	require.Equal(t, accepted, settled)
	s := c.Stats()
	require.Zero(t, s.HeldSegments)
	require.Equal(t, reasons[nil], s.Completed)
	require.Equal(t, reasons[ErrClosed], s.ExpiredClosed)
	require.Equal(t, reasons[ErrReassemblyLimit], s.ExpiredLimit)
	require.Equal(t, reasons[ErrReassemblyTimeout], s.ExpiredTimeout)
	total := s.Rejected + s.Duplicates
	for _, n := range accepted {
		total += uint64(n)
	}
	require.Equal(t, uint64(rounds*workers), total)
}

func FuzzCollectorStateMachine(f *testing.F) {
	f.Add([]byte{0, 0, 1, 2, 3, 4, 5, 6, 7, 0})
	f.Add([]byte{0, 8, 16, 24, 32, 1, 2, 3, 9, 10, 7})
	f.Fuzz(func(t *testing.T, ops []byte) {
		accepted, settled := 0, 0
		reasons := map[error]uint64{}
		c, clock := timedCollector(WithReassemblyLimit(4), WithExpiryHandler(func(parts []*tpdu.TPDU, err error) {
			reasons[err]++
			for _, p := range parts {
				if p != nil {
					settled++
				}
			}
		}))
		var completed, duplicates, rejected uint64
		for _, op := range ops[:min(len(ops), 256)] {
			switch op % 8 {
			case 0, 1, 2, 3:
				p := statsPart(op/8, 3, 1+op%8%3)
				parts, err := c.Collect(p)
				switch err {
				case nil:
					accepted++
					if parts != nil {
						require.True(t, IsCompleteMessage(parts))
						completed++
						settled += len(parts)
					}
				case ErrDuplicateSegment:
					duplicates++
				case ErrClosed:
					rejected++
				default:
					t.Fatal(err)
				}
			case 4:
				if n := len(clock.timers); n > 0 {
					clock.timers[int(op/8)%n].fire()
				}
			case 5:
				c.Stats()
			case 6:
				c.Pipes()
			case 7:
				c.Close()
			}
			checkOccupancy(t, c)
			s := c.Stats()
			require.Equal(t, accepted, settled+s.HeldSegments)
			require.LessOrEqual(t, s.PeakHeld, 4)
		}
		c.Close()
		require.Equal(t, accepted, settled)
		s := c.Stats()
		require.Equal(t, CollectorStats{PeakHeld: s.PeakHeld, Completed: completed, Duplicates: duplicates, Rejected: rejected,
			ExpiredTimeout: reasons[ErrReassemblyTimeout], ExpiredLimit: reasons[ErrReassemblyLimit], ExpiredClosed: reasons[ErrClosed]}, s)
	})
}
