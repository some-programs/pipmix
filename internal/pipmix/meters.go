package pipmix

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/some-programs/pipmix/internal/pulse"
	"github.com/some-programs/pipmix/internal/pw"
)

const (
	fadeIn  = 90 * time.Millisecond
	settled = 0.002
)

type smoothing struct {
	name            string
	attack, release time.Duration
}

var smoothings = []smoothing{
	{"fastest", 3 * time.Millisecond, 25 * time.Millisecond},
	{"faster", 5 * time.Millisecond, 50 * time.Millisecond},
	{"normal", 10 * time.Millisecond, 100 * time.Millisecond},
	{"slower", 15 * time.Millisecond, 200 * time.Millisecond},
	{"slowest", 30 * time.Millisecond, 300 * time.Millisecond},
}

const defaultSmoothing = 2

type meterMode int

const (
	modeAveragePeak meterMode = iota
	modeAverage
	modePeak
)

type meterMsg struct{}

// waitMeter waits for the next meter snapshot, unless a wait is already
// pending.
func (m *mixer) waitMeter() command {
	if m.meter == nil || m.meterWaiting {
		return nil
	}
	m.meterWaiting = true
	return m.nextMeter()
}

func (m *mixer) nextMeter() command {
	if m.meter == nil {
		return nil
	}
	updated := m.meter.Updated()
	return func() message {
		<-updated
		return meterMsg{}
	}
}

// metersOff reports whether no meter is drawn now: -meter.enable is false,
// the meters are toggled off, the help shows, or the terminal isn't focused
// and the meters only run while it is. Hide rules with when = "silent" still
// listen to the levels of the nodes they match.
func (m *mixer) metersOff() bool {
	return m.metersDisabled() || m.help || m.blurred && m.opts.meters != metersAlways || m.metersHidden
}

// metersDisabled reports whether the mixer never draws meters, because
// -meter.enable is false.
func (m *mixer) metersDisabled() bool { return m.opts.meters == metersOff }

// meterTargets returns the visible nodes that can be metered.
func (m *mixer) meterTargets() map[uint32]pulse.Target {
	if m.metersOff() {
		return nil
	}
	return m.meterTargetsItems(m.items(m.tab))
}

func (m *mixer) meterTargetsItems(items []item) map[uint32]pulse.Target {
	if m.metersOff() {
		return nil
	}
	if m.tab == tabEQ {
		if target := m.eqMeterNode(); target != nil {
			if t, ok := meterTarget(m.snap, target); ok {
				return map[uint32]pulse.Target{target.ID: t}
			}
		}
		return nil
	}
	h := m.listHeight()
	total := 0
	for _, it := range items {
		total += m.itemHeight(it)
	}
	off := min(m.offset[m.tab], max(total-h, 0))
	targets := make(map[uint32]pulse.Target)
	_, eqTarget := m.eqProxyTarget()
	y := 0
	for _, it := range items {
		top := y
		y += m.itemHeight(it)
		if y <= off || top >= off+h {
			continue
		}
		// Use the unproxied physical sink when building the meter target so its
		// channel count matches meterNode even when proxying a stereo EQ sink.
		n := it.node
		if eqTarget != nil && it.id == eqTarget.ID {
			n = eqTarget
		}
		if !meterable(n) {
			continue
		}
		if t, ok := meterTarget(m.snap, n); ok {
			targets[it.id] = t
		}
	}
	return targets
}

// meterable reports whether n is worth metering now. Streams that aren't
// active have no levels to show, and their meters can hold up PipeWire
// starting other meters, so they get none.
func meterable(n *pw.Node) bool {
	if n == nil {
		return false
	}
	switch n.Class {
	case pw.Playback, pw.Recording:
		return n.Active
	}
	return true
}

// meterTarget returns what to meter for node n of snapshot s. A recording
// stream is metered at the node it records from, as its own levels can't be
// read.
func meterTarget(s *pw.Snapshot, n *pw.Node) (pulse.Target, bool) {
	if n == nil || len(n.Channels) == 0 {
		return pulse.Target{}, false
	}
	var names []string
	for _, c := range n.Channels {
		names = append(names, c.Name)
	}
	if n.Class == pw.Recording && !n.JACK {
		if len(n.From) != 1 {
			return pulse.Target{}, false
		}
		from := snapNode(s, n.From[0])
		if from == nil || from.Class == pw.Recording {
			return pulse.Target{}, false
		}
		t, ok := meterTarget(s, from)
		t.Channels = names
		return t, ok
	}
	t := pulse.Target{Name: n.Name, Channels: names}
	switch {
	case n.JACK && n.Class == pw.Playback:
		t.Kind, t.Serial, t.Name = pulse.JACK, n.ID, ""
	case n.JACK:
		return pulse.Target{}, false
	case n.Class == pw.Sink:
		t.Kind = pulse.Sink
	case n.Class == pw.Source:
		t.Kind = pulse.Source
	case n.Class == pw.Playback:
		serial, err := strconv.ParseUint(n.Props["object.serial"], 10, 32)
		if err != nil {
			return pulse.Target{}, false
		}
		t.Kind, t.Serial, t.Name = pulse.Stream, uint32(serial), ""
	default:
		return pulse.Target{}, false
	}
	return t, true
}

func (m *mixer) watchMeters() {
	if m.meter == nil {
		return
	}
	if m.metersOff() {
		m.watchMetersItems(nil)
		return
	}
	m.watchMetersItems(m.items(m.tab))
}

func (m *mixer) watchMetersItems(items []item) {
	if m.meter == nil {
		return
	}
	targets, unshown := m.silentTargets(m.meterTargetsItems(items))
	m.unshown = unshown
	if maps.EqualFunc(targets, m.watched, pulse.Target.Equal) {
		return
	}
	m.watched = targets
	m.meter.Watch(targets)
}

var emptyMeterSnap pulse.Snapshot

func (m *mixer) meterSnapshot() *pulse.Snapshot {
	if m.meter != nil {
		return m.meter.Snapshot()
	}
	return &emptyMeterSnap
}

func (m *mixer) startMetering() command {
	if m.ticking {
		return nil
	}
	if !m.readLevels() {
		return m.waitMeter()
	}
	m.ticking = true
	return nil
}

// tickMetering moves the meters on. The event loop calls it every frame
// while m.ticking is set.
func (m *mixer) tickMetering() command {
	if !m.readLevels() {
		m.ticking = false
		return m.waitMeter()
	}
	return nil
}

// readLevels passes the latest levels to the hide rules and, if the meters
// show, updates them, reporting whether any is still moving. If the meters
// don't show, only hide rules listen: nothing moves, and the levels shown go.
func (m *mixer) readLevels() (moving bool) {
	snap, now := m.meterSnapshot(), time.Now()
	m.hear(snap, now)
	if m.metersOff() {
		m.clearLevels()
		return false
	}
	return m.setLevels(snap, now)
}

// clearLevels forgets the levels shown, so the meters show none, and asks
// for a redraw if there were any.
func (m *mixer) clearLevels() {
	if len(m.fill) == 0 && len(m.dot) == 0 {
		return
	}
	m.fill, m.fillStart, m.dot, m.dotHold = nil, nil, nil, nil
	m.redraw = true
}

// setLevels updates the fill and peak positions at now and reports whether
// any meter is still moving.
func (m *mixer) setLevels(snap *pulse.Snapshot, now time.Time) (moving bool) {
	dt := now.Sub(m.levelsAt).Seconds()
	m.levelsAt = now
	source := snap.Averages
	if m.meterMode == modePeak {
		source = snap.Peaks
	}
	sm := smoothings[m.smoothing]
	attack := 1 - math.Exp(-dt/sm.attack.Seconds())
	release := 1 - math.Exp(-dt/sm.release.Seconds())
	var buf [32]float64

	if m.fill == nil || snap != m.levelsSnap || m.snap != m.levelsPWSnap || m.meterMode != m.levelsMode {
		shown := func(id uint32) bool { return m.meterNode(id, source[id]) != nil }
		m.fill, m.fillStart = prune(m.fill, shown), prune(m.fillStart, shown)
		shown = func(id uint32) bool { return m.meterNode(id, snap.Peaks[id]) != nil }
		m.dot, m.dotHold = prune(m.dot, shown), prune(m.dotHold, shown)
		m.levelsSnap, m.levelsPWSnap, m.levelsMode = snap, m.snap, m.meterMode
	}
	for id, raw := range source {
		n := m.meterNode(id, raw)
		if n == nil {
			continue
		}
		start, ok := m.fillStart[id]
		if !ok {
			start = now
			m.fillStart[id] = start
		}
		if now.Sub(start) < fadeIn {
			moving = true
		}
		target, v := scale(n, raw, buf[:0]), m.fill[id]
		if len(v) != len(target) {
			m.fill[id] = slices.Clone(target)
			continue
		}
		for ch, t := range target {
			k := release
			if t > v[ch] {
				k = attack
			}
			v[ch] += k * (t - v[ch])
			if math.Abs(t-v[ch]) < settled {
				v[ch] = t
			} else {
				moving = true
			}
		}
	}

	for id, raw := range snap.Peaks {
		n := m.meterNode(id, raw)
		if n == nil {
			continue
		}
		target, v, hold := scale(n, raw, buf[:0]), m.dot[id], m.dotHold[id]
		if len(v) != len(target) || len(hold) != len(target) {
			// Zero rises to the target and holds it.
			v, hold = make([]float64, len(target)), make([]time.Time, len(target))
			m.dot[id], m.dotHold[id] = v, hold
		}
		for ch, t := range target {
			switch {
			case t >= v[ch]:
				v[ch], hold[ch] = t, now.Add(m.opts.peakHold)
			case now.Before(hold[ch]):
				// Hold the peak.
			default:
				v[ch] = max(t, v[ch]-m.opts.limit*dt)
			}
			if v[ch] > t {
				moving = true
			}
		}
	}
	return moving
}

// meterNode returns the node that raw levels for id belong to, or nil if
// they are not shown.
func (m *mixer) meterNode(id uint32, raw []float64) *pw.Node {
	if m.unshown[id] {
		return nil
	}
	for i := range m.snap.Nodes {
		if n := &m.snap.Nodes[i]; n.ID == id && len(n.Channels) > 0 {
			if len(raw) != len(n.Channels) {
				return nil
			}
			return n
		}
	}
	return nil
}

// snapNode returns node id of s, or nil. JACK clients, listed twice under
// one ID, are left out.
func snapNode(s *pw.Snapshot, id uint32) *pw.Node {
	for i := range s.Nodes {
		if n := &s.Nodes[i]; n.ID == id && !n.JACK {
			return n
		}
	}
	return nil
}

// scale appends raw levels of n to dst on the cubic volume scale, applying
// the volume and mute state of outputs and recording streams, whose levels
// are measured before them.
func scale(n *pw.Node, raw, dst []float64) []float64 {
	for ch, l := range raw {
		v := math.Cbrt(l)
		if n.Class == pw.Sink || n.Class == pw.Recording && !n.JACK {
			v *= n.Channels[ch].Volume
		}
		if n.Mute {
			v = 0
		}
		dst = append(dst, v)
	}
	return dst
}

// prune deletes the entries of levels whose id is not kept, making levels
// if it is nil.
func prune[V any](levels map[uint32]V, keep func(id uint32) bool) map[uint32]V {
	if levels == nil {
		return make(map[uint32]V)
	}
	maps.DeleteFunc(levels, func(id uint32, _ V) bool { return !keep(id) })
	return levels
}

func (m *mixer) level(it item, ch int) float64 {
	return m.fade(it.id) * channelLevel(m.fill[it.id], ch)
}

func (m *mixer) fade(id uint32) float64 {
	start, ok := m.fillStart[id]
	if !ok {
		return 1
	}
	p := min(m.levelsAt.Sub(start).Seconds()/fadeIn.Seconds(), 1)
	return p * p * (3 - 2*p)
}

func (m *mixer) peak(it item, ch int) float64 {
	if m.meterMode != modeAveragePeak {
		return 0
	}
	return m.rawPeak(it, ch)
}

func (m *mixer) rawPeak(it item, ch int) float64 {
	return m.fade(it.id) * channelLevel(m.dot[it.id], ch)
}

func channelLevel(levels []float64, ch int) float64 {
	if ch < 0 {
		v := 0.0
		for _, l := range levels {
			v = max(v, l)
		}
		return v
	}
	if ch < len(levels) {
		return levels[ch]
	}
	return 0
}

func (m *mixer) toggleMeterAlways() command {
	switch m.opts.meters {
	case metersOff:
		return notify("Meters are off (-meter.enable=false)")
	case metersAlways:
		m.opts.meters = metersFocused
		return notify("Meters only while the terminal is focused")
	}
	m.opts.meters = metersAlways
	return notify("Meters always, focused or not")
}

func (m *mixer) toggleMeters() command {
	if m.meter == nil || m.metersDisabled() {
		return notify("Meters are off (-meter.enable=false)")
	}
	m.metersHidden = !m.metersHidden
	if m.metersHidden {
		return notify("Meters off")
	}
	return notify("Meters on")
}

func (m *mixer) showMeters() bool {
	return !m.metersHidden && m.meter != nil && !m.metersDisabled()
}
