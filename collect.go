// SPDX-License-Identifier: MIT

package sms

import (
	"container/list"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/gomaja/go-sms/encoding/tpdu"
)

// Collector contains reassembly pipes that buffer concatenated TPDUs until a
// full set is available to be concatenated.
//
// Each reassembly is settled exactly once: either Collect returns its
// segments, complete, or they are passed to the expiry handler, if any, when
// the reassembly is abandoned. A Collector is safe for concurrent use by
// multiple goroutines.
//
// A Collector that is no longer needed should be closed, as each pending
// timer keeps it reachable until the timer fires, or Close stops it.
//
// The zero value is a Collector with the default settings, as NewCollector
// returns without options.
type Collector struct {
	mu     sync.Mutex // protects the reassembly state and statistics
	pipes  map[pipeKey]*pipe
	order  list.List // the pipes, in the order they were created
	held   int       // the number of segments in the pipes
	closed bool
	stats  CollectorStats
	clock  collectorClock

	// timeout and limit are 0 for their default, and negative for none.
	timeout time.Duration
	limit   int
	handler func([]*tpdu.TPDU, error)

	// settling counts the reassembly timers that may yet call the handler,
	// which Close waits for. It is a *sync.WaitGroup, held as a waitGroup so
	// that tests can check the deltas given to Add.
	settling waitGroup

	// done is closed once Close has settled every reassembly.
	done chan struct{}

	// lastID is the id of the last pipe created.
	lastID uint64
}

type collectorTimer interface {
	Stop() bool
}

type collectorClock interface {
	Now() time.Time
	AfterFunc(time.Duration, func()) collectorTimer
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }
func (realClock) AfterFunc(d time.Duration, f func()) collectorTimer {
	return time.AfterFunc(d, f)
}

// CollectorStats is a snapshot of current occupancy and lifetime counts.
// Expiry counts are numbers of pipes detached, even without a handler or
// while a handler is still running. Rejected excludes duplicates.
type CollectorStats struct {
	ActivePipes    int
	HeldSegments   int
	PeakHeld       int    // largest number of segments held at once
	Completed      uint64 // completed multipart messages
	SingleSegment  uint64
	ExpiredTimeout uint64
	ExpiredLimit   uint64
	ExpiredClosed  uint64
	Duplicates     uint64
	Rejected       uint64
}

// Stats returns the collector's counts without copying pipes or allocating.
func (c *Collector) Stats() CollectorStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.stats
	s.ActivePipes = len(c.pipes)
	s.HeldSegments = c.held
	return s
}

// LogValue groups the counts without identifying any message or party.
func (s CollectorStats) LogValue() slog.Value {
	return slog.GroupValue(
		slog.Int("active_pipes", s.ActivePipes),
		slog.Int("held_segments", s.HeldSegments),
		slog.Int("peak_held", s.PeakHeld),
		slog.Uint64("completed", s.Completed),
		slog.Uint64("single_segment", s.SingleSegment),
		slog.Uint64("expired_timeout", s.ExpiredTimeout),
		slog.Uint64("expired_limit", s.ExpiredLimit),
		slog.Uint64("expired_closed", s.ExpiredClosed),
		slog.Uint64("duplicates", s.Duplicates),
		slog.Uint64("rejected", s.Rejected),
	)
}

// waitGroup is the part of sync.WaitGroup that a Collector uses.
type waitGroup interface {
	Add(delta int)
	Done()
	Wait()
}

// CollectorOption alters the behaviour of a Collector.
type CollectorOption interface {
	ApplyCollectorOption(*Collector)
}

// DefaultReassemblyTimeout is the reassembly timeout of a Collector created
// without WithReassemblyTimeout.
//
// An SC delivers each segment as a separate short message, and retries one it
// could not deliver, so the last segment can follow the first by hours when
// the recipient is out of coverage between them. Memory is bounded by the
// reassembly limit, not the timeout, so the default is long enough for a
// segment retried later that day, and short enough that a reassembly missing
// a segment is reported within a day.
const DefaultReassemblyTimeout = 24 * time.Hour

// DefaultReassemblyLimit is the reassembly limit of a Collector created
// without WithReassemblyLimit.
//
// A segment held takes about 550 octets, with 140 of UD, and a reassembly
// about 2.5 KiB more, mostly for its index of up to 255 segments, so the
// default bounds the memory of a Collector to about 12 MiB, even when a flood
// of first segments starts a reassembly with each, while it holds some 2000
// messages of 3 segments awaiting their last.
const DefaultReassemblyLimit = 4096

type reassemblyTimeoutOption time.Duration

func (o reassemblyTimeoutOption) ApplyCollectorOption(c *Collector) {
	c.timeout = time.Duration(o)
	if c.timeout <= 0 {
		c.timeout = -1
	}
}

// WithReassemblyTimeout limits the time allowed to collect all the segments
// of a concatenated message to d, counted from the collection of its first
// segment. Later segments do not extend it.
//
// Once d has passed, the reassembly is abandoned: its segments are passed to
// the expiry handler, with ErrReassemblyTimeout, and discarded, and a segment
// of the message collected later starts a new reassembly.
//
// A duration of zero or less disables the timeout. Without this option the
// timeout is DefaultReassemblyTimeout.
func WithReassemblyTimeout(d time.Duration) CollectorOption {
	return reassemblyTimeoutOption(d)
}

type reassemblyLimitOption int

func (o reassemblyLimitOption) ApplyCollectorOption(c *Collector) {
	c.limit = int(o)
	if c.limit <= 0 {
		c.limit = -1
	}
}

// WithReassemblyLimit limits to n the number of segments the Collector holds
// in the reassemblies it has not completed, which bounds its memory.
//
// When a segment would take the number beyond n, the oldest reassemblies, by
// their first segment, are abandoned until it does not: their segments are
// passed to the expiry handler, with ErrReassemblyLimit, and discarded. That
// may include the reassembly of the segment itself, which then starts a new
// one. A segment that completes a reassembly is not held, so it abandons
// none. As a concatenated message has up to 255 segments, a limit below 254
// prevents the reassembly of the longest.
//
// A limit of zero or less removes the limit. Without this option the limit
// is DefaultReassemblyLimit.
func WithReassemblyLimit(n int) CollectorOption {
	return reassemblyLimitOption(n)
}

type expiryHandlerOption func([]*tpdu.TPDU, error)

func (o expiryHandlerOption) ApplyCollectorOption(c *Collector) {
	c.handler = o
}

// WithExpiryHandler specifies a function to be passed the segments of each
// reassembly the Collector abandons, with the reason:
//
//   - ErrReassemblyTimeout, when the reassembly timeout has passed.
//   - ErrReassemblyLimit, when the reassembly limit is reached.
//   - ErrClosed, when the Collector is closed.
//
// The segments are in place, each at the index of its sequence number less 1,
// with nil for each segment that was not collected, so their number is the
// total of the concatenated message. Decode returns ErrMissingSegment for
// them, and IsCompleteMessage returns false. They belong to the handler.
//
// The handler is called from the goroutine that calls Collect or Close, or
// from one of the Collector's own, and may be called concurrently. It may call
// Collect, Pipes and Stats, but must not call Close, which waits for it to return.
//
// The handler should not panic. If it does in a call from Collect or Close,
// the panic reaches their caller, and the reassemblies that call was yet to
// pass to the handler are discarded, but the Collector is left consistent:
// Close does not wait for the call, and every later Close returns. A panic in
// a call from one of the Collector's own goroutines, for a timeout, is not
// recovered, so ends the program, as any unrecovered panic does.
//
// Without a handler the segments are discarded.
func WithExpiryHandler(h func(segments []*tpdu.TPDU, reason error)) CollectorOption {
	return expiryHandlerOption(h)
}

// NewCollector creates a Collector.
//
// Without options, a Collector abandons a reassembly once
// DefaultReassemblyTimeout has passed since its first segment, and holds at
// most DefaultReassemblyLimit segments, so its memory is bounded whatever it
// is given to collect. It has no expiry handler.
func NewCollector(options ...CollectorOption) *Collector {
	c := Collector{}
	for _, o := range options {
		o.ApplyCollectorOption(&c)
	}
	c.init()
	return &c
}

// init initialises the state of the Collector, if it is not yet, including
// the default timeout and limit, if none was given.
func (c *Collector) init() {
	if c.pipes != nil {
		return
	}
	if c.clock == nil {
		c.clock = realClock{}
	}
	c.pipes = make(map[pipeKey]*pipe)
	c.done = make(chan struct{})
	c.settling = new(sync.WaitGroup)
	if c.timeout == 0 {
		c.timeout = DefaultReassemblyTimeout
	}
	if c.limit == 0 {
		c.limit = DefaultReassemblyLimit
	}
}

// Close shuts down the Collector.
//
// Each partial reassembly, one for which Collect has not yet returned the
// segments, is passed to the expiry handler with ErrClosed, in the order the
// reassemblies were started, or discarded without a handler. Close returns
// once that is done, and once any call of the handler for a timeout has
// returned, so no handler runs after Close returns. Collect then returns
// ErrClosed, and Pipes returns none.
//
// Close may be called more than once, and from several goroutines. Each call
// returns once the first has.
func (c *Collector) Close() {
	c.mu.Lock()
	c.init()
	if c.closed {
		c.mu.Unlock()
		<-c.done
		return
	}
	c.closed = true
	pipes := c.orderedPipes()
	for _, p := range pipes {
		c.remove(p)
		c.stats.ExpiredClosed++
	}
	c.mu.Unlock()
	// Deferred, so that a panic in the handler does not leave the other
	// calls of Close waiting for ever.
	defer close(c.done)
	c.settling.Wait()
	for _, p := range pipes {
		c.settle(p, ErrClosed)
	}
}

// Pipe describes a reassembly pipe, which holds the segments of a
// concatenated message collected so far.
type Pipe struct {
	// SmsType is the type of the segments, tpdu.SmsSubmit or tpdu.SmsDeliver.
	SmsType tpdu.SmsType

	// Originator is the originator given to Collect with WithOriginator, if
	// any.
	Originator string

	// Address is the TP-OA of an SMS-DELIVER, or the TP-DA of an SMS-SUBMIT.
	Address tpdu.Address

	// Ref is the reference number of the concatenated message, which is a
	// 16-bit one if Ref16Bit is set, and an 8-bit one otherwise.
	Ref      int
	Ref16Bit bool

	// Total is the number of segments of the concatenated message.
	Total int

	// CreatedAt is when the first segment arrived. ExpiresAt is the fixed
	// deadline, or zero when reassembly timeouts are disabled.
	CreatedAt time.Time
	ExpiresAt time.Time
	// Received is the number of segments present at snapshot time.
	Received int

	// Segments holds the segments collected so far, each at the index of its
	// sequence number less 1, and nil for each segment still missing, so its
	// length is the Total.
	Segments []*tpdu.TPDU
}

// Missing returns the missing one-based sequence numbers in order, or nil
// if all segments have arrived.
func (p Pipe) Missing() []int {
	var missing []int
	for i, segment := range p.Segments {
		if segment == nil {
			missing = append(missing, i+1)
		}
	}
	return missing
}

// PipeSummary contains only reassembly metadata safe for logging.
type PipeSummary struct {
	SmsType      tpdu.SmsType
	Ref16Bit     bool
	Total        int
	Received     int
	MissingCount int
	CreatedAt    time.Time
	ExpiresAt    time.Time
}

// Summary omits addresses, reference numbers and segment data.
func (p Pipe) Summary() PipeSummary {
	return PipeSummary{
		SmsType: p.SmsType, Ref16Bit: p.Ref16Bit, Total: p.Total,
		Received: p.Received, MissingCount: p.Total - p.Received,
		CreatedAt: p.CreatedAt, ExpiresAt: p.ExpiresAt,
	}
}

// String formats the redacted metadata on one line.
func (s PipeSummary) String() string {
	return fmt.Sprintf("%s ref_16_bit=%t total=%d received=%d missing_count=%d created_at=%s expires_at=%s",
		s.SmsType, s.Ref16Bit, s.Total, s.Received, s.MissingCount,
		s.CreatedAt.Format(time.RFC3339Nano), s.ExpiresAt.Format(time.RFC3339Nano))
}

// LogValue groups the redacted metadata for structured logging.
func (s PipeSummary) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("type", s.SmsType.String()),
		slog.Bool("ref_16_bit", s.Ref16Bit),
		slog.Int("total", s.Total),
		slog.Int("received", s.Received),
		slog.Int("missing_count", s.MissingCount),
		slog.Time("created_at", s.CreatedAt),
		slog.Time("expires_at", s.ExpiresAt),
	)
}

// Pipes returns a snapshot of the reassembly pipes, in the order in which
// they were created.
//
// This is intended for diagnostics. The snapshot is a copy, including of the
// TPDUs, so later calls of Collect do not change it, and changing it does not
// change the reassembly.
func (c *Collector) Pipes() []Pipe {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.init()
	out := make([]Pipe, len(c.pipes))
	i := 0
	for e := c.order.Front(); e != nil; e = e.Next() {
		p := e.Value.(*pipe)
		out[i] = Pipe{
			SmsType:    p.key.st,
			Originator: p.key.originator,
			Address:    p.key.addr,
			Ref:        p.key.ref,
			Ref16Bit:   p.key.ref16,
			Total:      p.key.total,
			CreatedAt:  p.createdAt,
			ExpiresAt:  p.expiresAt,
			Received:   p.frags,
			Segments:   cloneSegments(p.segments),
		}
		i++
	}
	return out
}

// orderedPipes returns the pipes in the order in which they were created.
func (c *Collector) orderedPipes() []*pipe {
	pipes := make([]*pipe, 0, len(c.pipes))
	for e := c.order.Front(); e != nil; e = e.Next() {
		pipes = append(pipes, e.Value.(*pipe))
	}
	return pipes
}

// cloneSegments returns a copy of the segments of a pipe, including of each
// TPDU, and nil for each missing segment.
func cloneSegments(segments []*tpdu.TPDU) []*tpdu.TPDU {
	out := make([]*tpdu.TPDU, len(segments))
	for i, s := range segments {
		if s != nil {
			c := s.Clone()
			out[i] = &c
		}
	}
	return out
}

// CollectConfig contains the configuration options for Collect.
type CollectConfig struct {
	originator string
}

// CollectOption defines options for Collect.
type CollectOption interface {
	ApplyCollectOption(*CollectConfig)
}

// WithOriginator identifies the originating SME of the TPDU passed to
// Collect, for an SMS-SUBMIT, which does not carry it.
//
// It is the address given by the layer that carried the TPDU, such as the
// SM-RP-OA of the MAP MO-ForwardSM operation, or any other string that
// identifies the originator to the application. Collect compares originators
// as strings, so they must be given in the same form for every segment.
func WithOriginator(originator string) CollectOption {
	return originatorOption(originator)
}

type originatorOption string

func (o originatorOption) ApplyCollectOption(cfg *CollectConfig) {
	cfg.originator = string(o)
}

// Collect adds a TPDU to the collection.
//
// If the TPDU is not a segment of a concatenated message, or is the last
// missing segment of one, then the segments of the message are returned, in
// order. Otherwise the TPDU is kept until the other segments are collected,
// and no segment is returned.
//
// Only SMS-SUBMIT and SMS-DELIVER TPDUs are collected, as those are the types
// that 3GPP TS 23.040 Section 9.2.3.24.1 concatenates. Any other type is
// rejected with a tpdu.ErrUnsupportedSmsType, and nothing is stored.
//
// Section 9.2.3.24.1 says that the reference number of a concatenated message
// "together with the originating address and Service Centre address allows
// the receiving entity to discriminate between concatenated short messages
// sent from different originating SMEs and/or SCs". So segments are only
// reassembled together if they have the same originating address, reference
// number, reference size (8 or 16 bits) and total number of segments:
//
//   - The originating address of an SMS-DELIVER is its TP-OA.
//   - That of an SMS-SUBMIT is not in the TPDU, so it must be given with
//     WithOriginator, and ErrMissingOriginator is returned without it,
//     whether the TPDU is a segment or not. The TP-DA, which the Section
//     requires to be the same in every segment, must also be the same.
//
// An originator given for an SMS-DELIVER must also be the same, so it can
// carry the Service Centre address, which the Section recommends "should not
// be checked by the MS unless the application specifically requires such a
// check", or any other context the application needs to keep apart.
//
// Application ports, including their addressing scheme, must also agree
// (TS 23.040 §§9.2.3.24.3 and 9.2.3.24.4). Reserved ports are ignored.
//
// A segment that duplicates one already collected, by its sequence number, is
// rejected with ErrDuplicateSegment, and the first one is kept.
//
// ErrMissingSegment is returned for a nil TPDU, and ErrClosed once the
// Collector is closed.
//
// A segment that the Collector holds may make it abandon reassemblies to keep
// within its reassembly limit, which Collect passes to the expiry handler
// before it returns.
//
// Collect copies the TPDU, so the caller may change or reuse it once Collect
// returns. The TPDUs returned are not used by the Collector, and belong to
// the caller.
func (c *Collector) Collect(pdu *tpdu.TPDU, options ...CollectOption) ([]*tpdu.TPDU, error) {
	var cfg CollectConfig
	if len(options) != 0 {
		cfg = collectOptionsFor(options)
	}
	segments, abandoned, err := c.collect(pdu, cfg)
	// Each abandoned reassembly is marked done even if the handler panics,
	// so that Close does not wait for it for ever.
	// Add with a zero delta can panic if it races the last Done while Close
	// waits (https://github.com/golang/go/issues/82140), so it is only
	// called for abandoned reassemblies.
	if n := len(abandoned); n > 0 {
		defer c.settling.Add(-n)
	}
	for _, p := range abandoned {
		c.settle(p, ErrReassemblyLimit)
	}
	return segments, err
}

// Keep the common case without options off the heap.
func collectOptionsFor(options []CollectOption) CollectConfig {
	var cfg CollectConfig
	for _, option := range options {
		option.ApplyCollectOption(&cfg)
	}
	return cfg
}

// collect returns completed segments and any abandoned reassemblies that
// the caller must settle outside the lock and then mark as done.
func (c *Collector) collect(pdu *tpdu.TPDU, cfg CollectConfig) ([]*tpdu.TPDU, []*pipe, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.init()
	if c.closed {
		c.stats.Rejected++
		return nil, nil, ErrClosed
	}
	if pdu == nil {
		c.stats.Rejected++
		return nil, nil, ErrMissingSegment
	}
	st := pdu.SmsType()
	switch st {
	case tpdu.SmsSubmit:
		if cfg.originator == "" {
			c.stats.Rejected++
			return nil, nil, ErrMissingOriginator
		}
	case tpdu.SmsDeliver:
	default:
		c.stats.Rejected++
		return nil, nil, tpdu.ErrUnsupportedSmsType(st)
	}
	// ConcatInfo ignores an IE whose total is 0 or whose sequence number is 0
	// or greater than the total, as 3GPP TS 23.040 Sections 9.2.3.24.1 and
	// 9.2.3.24.8 require, so the TPDU is then on its own, and the sequence
	// number always indexes the segments of the reassembly, whose key
	// includes the total.
	ci, ok := pdu.ConcatInfo()
	if !ok || ci.Total < 2 {
		// short circuit single segment - no need for a pipe
		c.stats.SingleSegment++
		t := pdu.Clone()
		return []*tpdu.TPDU{&t}, nil, nil
	}
	key := newPipeKey(pdu, cfg.originator, ci)
	p := c.pipes[key]
	if p != nil && p.segments[ci.Seqno-1] != nil {
		c.stats.Duplicates++
		return nil, nil, ErrDuplicateSegment
	}
	t := pdu.Clone()
	if p != nil {
		if p.frags+1 == ci.Total {
			// The reassembly is complete, so it is removed before its timer
			// can abandon it. A timer that has fired, but is waiting for the
			// lock, finds it removed and leaves it.
			c.remove(p)
			c.stats.Completed++
			p.segments[ci.Seqno-1] = &t
			return p.segments, nil, nil
		}
	}
	// The segment is to be held, so the oldest reassemblies make room for it.
	var abandoned []*pipe
	for c.limit > 0 && c.held >= c.limit {
		oldest := c.order.Front().Value.(*pipe)
		c.remove(oldest)
		c.stats.ExpiredLimit++
		abandoned = append(abandoned, oldest)
		if oldest == p {
			p = nil
		}
	}
	if n := len(abandoned); n > 0 {
		c.settling.Add(n)
	}
	if p == nil {
		p = &pipe{key: key, createdAt: c.clock.Now(), segments: make([]*tpdu.TPDU, ci.Total)}
		c.pipes[key] = p
		p.elem = c.order.PushBack(p)
		if c.timeout > 0 {
			c.settling.Add(1)
			// The timer is given the key and id of the pipe, not the pipe,
			// as a stopped timer may stay in the runtime for a while, and
			// must not keep an abandoned reassembly with it.
			c.lastID++
			p.id = c.lastID
			key, id := p.key, p.id
			p.expiresAt = p.createdAt.Add(c.timeout)
			p.timer = c.clock.AfterFunc(c.timeout, func() { c.expire(key, id) })
		}
	}
	p.segments[ci.Seqno-1] = &t
	p.frags++
	c.held++
	c.stats.PeakHeld = max(c.held, c.stats.PeakHeld)
	return nil, abandoned, nil
}

// expire abandons the reassembly with the key and id once its timeout has
// passed, unless it has been completed or abandoned already.
func (c *Collector) expire(key pipeKey, id uint64) {
	defer c.settling.Done()
	c.mu.Lock()
	p := c.pipes[key]
	if p == nil || p.id != id {
		c.mu.Unlock()
		return
	}
	c.unlink(p)
	c.stats.ExpiredTimeout++
	c.mu.Unlock()
	c.settle(p, ErrReassemblyTimeout)
}

// unlink removes a pipe from the Collector.
func (c *Collector) unlink(p *pipe) {
	delete(c.pipes, p.key)
	c.order.Remove(p.elem)
	c.held -= p.frags
}

// remove removes a pipe from the Collector, and stops its timer.
func (c *Collector) remove(p *pipe) {
	c.unlink(p)
	c.stopTimer(p)
}

// stopTimer stops the timer of the pipe, if it has one that has not yet
// fired, so that it will not call expire.
func (c *Collector) stopTimer(p *pipe) {
	if p.timer != nil && p.timer.Stop() {
		c.settling.Done()
	}
}

// settle passes the segments of an abandoned reassembly to the handler.
func (c *Collector) settle(p *pipe, reason error) {
	if c.handler != nil {
		c.handler(p.segments, reason)
	}
}

// pipeKey identifies the reassembly of a concatenated message.
type pipeKey struct {
	st         tpdu.SmsType
	originator string
	// addr is the TP-OA of an SMS-DELIVER, or the TP-DA of an SMS-SUBMIT.
	addr  tpdu.Address
	ports tpdu.PortAddress
	ref16 bool
	ref   int
	total int
}

// newPipeKey returns the key of the reassembly of an SMS-SUBMIT or
// SMS-DELIVER.
func newPipeKey(t *tpdu.TPDU, originator string, ci tpdu.ConcatInfo) pipeKey {
	st := t.SmsType()
	addr := t.OA
	if st == tpdu.SmsSubmit {
		addr = t.DA
	}
	ports, _ := t.UDH.PortAddress()
	return pipeKey{st, originator, addr, ports, ci.Ref16Bit, ci.Ref, ci.Total}
}

// pipe is a buffer that contains the individual TPDUs in a concatenation set
// until the complete set is available or the reassembly is abandoned.
type pipe struct {
	id        uint64 // unique within the Collector
	key       pipeKey
	elem      *list.Element // in the order of the Collector
	timer     collectorTimer
	createdAt time.Time
	expiresAt time.Time
	segments  []*tpdu.TPDU
	frags     int
}
