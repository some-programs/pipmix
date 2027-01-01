package pipmix

import (
	"math"
	"strings"

	"github.com/some-programs/pipmix/internal/pw"
)

func (m *mixer) physicalSink(onlyDefault bool) *pw.Node {
	for i := range m.snap.Nodes {
		cand := &m.snap.Nodes[i]
		if cand.Class == pw.Sink && len(cand.EQBands) == 0 && (!onlyDefault || cand.Default) {
			return cand
		}
	}
	return nil
}

// toggleEQBypass toggles true 1:1 bypass by switching PipeWire's default sink
// between the EQ sink and the real physical output sink, handing off volume
// and mute so perceived loudness stays constant.
func (m *mixer) toggleEQBypass() command {
	eq := m.currentEQ()
	if eq == nil {
		return notify("No PipeWire equalizer found")
	}
	if eq.Class != pw.Sink {
		return notify("Bypass is only supported for equalizer sinks")
	}
	if eq.Default {
		target := m.eqTargetSink(eq)
		if target == nil {
			target = m.physicalSink(false)
		}
		if target == nil {
			return notify("No physical output device to bypass to")
		}
		m.copyVolume(eq, target)
		m.client.SetDefault(target.ID)
		return notify("Equalizer bypassed (direct to " + target.Title + ")")
	}
	// Enabling EQ: copy the current default physical sink's volume onto EQ
	// and bring the hardware sink to unity so perceived loudness stays constant.
	hw := m.physicalSink(true)
	cur := m.eqTargetSink(eq)
	if hw == nil {
		hw = cur
	}
	var saveCmd command
	if hw != nil {
		m.copyVolume(hw, eq)
		if stream := m.eqOutputStream(eq); stream != nil && (stream.Target != "" || cur != hw) {
			m.client.SetTarget(stream.ID, sinkTargetKey(hw))
			targetName := hw.Name
			saveCmd = m.saveEQNow(eq, &targetName, "Equalizer active")
		}
	}
	m.client.SetDefault(eq.ID)
	if hw != nil {
		m.setUnity(hw)
	}
	if saveCmd != nil {
		return saveCmd
	}
	return notify("Equalizer active")
}

func sinkTargetKey(s *pw.Node) string {
	if serial := s.Props["object.serial"]; serial != "" {
		return serial
	}
	return s.Name
}

func (m *mixer) copyVolume(src, dst *pw.Node) {
	if src == nil || dst == nil || len(src.Channels) == 0 {
		return
	}
	if len(src.Channels) == len(dst.Channels) {
		for i, c := range src.Channels {
			m.client.SetVolume(dst.ID, i, c.Volume, max(m.opts.limit, c.Volume))
		}
	} else {
		v := src.Channels[0].Volume
		m.client.SetVolume(dst.ID, -1, v, max(m.opts.limit, v))
	}
	m.client.SetMute(dst.ID, src.Mute)
}

func (m *mixer) setUnity(n *pw.Node) {
	if n == nil {
		return
	}
	m.client.SetVolume(n.ID, -1, 1.0, m.opts.limit)
	m.client.SetMute(n.ID, false)
}

// activeEQ returns the EQ sink that is currently PipeWire's default sink, or nil.
func (m *mixer) activeEQ() *pw.Node {
	if !m.opts.eq {
		return nil
	}
	for i := range m.snap.Nodes {
		if eq := &m.snap.Nodes[i]; len(eq.EQBands) > 0 && eq.Default && eq.Class == pw.Sink {
			return eq
		}
	}
	return nil
}

// eqProxyTarget returns the physical output sink that the active EQ is feeding,
// along with the active EQ sink itself, or (nil, nil) if no EQ is active.
func (m *mixer) eqProxyTarget() (eq, target *pw.Node) {
	eq = m.activeEQ()
	if eq == nil {
		return nil, nil
	}
	return eq, m.eqTargetSink(eq)
}

// volumeNodeID returns the PipeWire node ID whose volume/mute should be
// modified for item it: when the EQ is active and it is the EQ's physical
// target sink, volume/mute changes go to the EQ sink instead.
func (m *mixer) volumeNodeID(it item) uint32 {
	if eq, target := m.eqProxyTarget(); target != nil && it.id == target.ID {
		return eq.ID
	}
	return it.id
}

// switchEQTarget redirects eq's output stream to newSink (or Automatic when
// newSink is nil) and persists target.object in pipmix-eq.conf. When eq is
// active and switching to a different physical sink, unity gain moves to
// newSink and the previous target sink gets eq's volume back.
func (m *mixer) switchEQTarget(eq *pw.Node, streamID uint32, targetKey string, newSink *pw.Node, okMsg string) command {
	if eq.Default && newSink != nil {
		oldTarget := m.eqTargetSink(eq)
		if oldTarget == nil || oldTarget.ID != newSink.ID {
			m.setUnity(newSink)
			if oldTarget != nil {
				m.copyVolume(eq, oldTarget)
			}
		}
	}
	m.client.SetTarget(streamID, targetKey)
	targetName := ""
	if newSink != nil {
		targetName = newSink.Name
	}
	return m.saveEQNow(eq, &targetName, okMsg)
}

func isEQPair(eq, stream *pw.Node) bool {
	if stream.ID == eq.ID || stream.Class != pw.Playback {
		return false
	}
	if group := eq.Props["node.link-group"]; group != "" && stream.Props["node.link-group"] == group {
		return true
	}
	suffix, ok := strings.CutPrefix(eq.Name, "effect_input.")
	return ok && stream.Name == "effect_output."+suffix
}

// isEQInternal reports whether n is an EQ sink or its paired effect_output
// playback stream, both of which are hidden from normal mixer tabs. An active
// EQ sink with no known target sink stays visible so its volume remains
// controllable.
func (m *mixer) isEQInternal(n *pw.Node) bool {
	if !m.opts.eq || n == nil {
		return false
	}
	if len(n.EQBands) > 0 {
		if n.Default && n.Class == pw.Sink && m.eqTargetSink(n) == nil {
			return false
		}
		return true
	}
	if n.Class != pw.Playback {
		return false
	}
	for i := range m.snap.Nodes {
		if eq := &m.snap.Nodes[i]; len(eq.EQBands) > 0 && isEQPair(eq, n) {
			return true
		}
	}
	return false
}

// isEffectiveDefaultSink reports whether sink n should be treated as the
// default output: either it is the default sink itself, or the default sink is
// an active EQ sink that outputs to n.
func (m *mixer) isEffectiveDefaultSink(n *pw.Node) bool {
	if n == nil || n.Class != pw.Sink {
		return false
	}
	if n.Default {
		return true
	}
	_, target := m.eqProxyTarget()
	return target != nil && target.ID == n.ID
}

// eqOutputStream returns the playback stream paired with filter-chain EQ node n.
func (m *mixer) eqOutputStream(n *pw.Node) *pw.Node {
	if n == nil {
		return nil
	}
	for i := range m.snap.Nodes {
		if cand := &m.snap.Nodes[i]; isEQPair(n, cand) {
			return cand
		}
	}
	return nil
}

// needsUnity reports whether n is muted or has a channel that is not at 100%.
func needsUnity(n *pw.Node) bool {
	if n.Mute {
		return true
	}
	for _, c := range n.Channels {
		if math.Abs(c.Volume-1.0) > 0.001 {
			return true
		}
	}
	return false
}

// resetEQOutputVolumes sets the output stream of every equalizer to 100% and
// unmuted. pipmix hides these streams, so the user cannot see or correct their
// volume, and WirePlumber saves and restores whatever volume they last had.
// The volume of an equalizer is controlled on its sink instead.
func (m *mixer) resetEQOutputVolumes() {
	if !m.opts.eq || m.client == nil || m.snap == nil {
		return
	}
	for i := range m.snap.Nodes {
		eq := &m.snap.Nodes[i]
		if len(eq.EQBands) == 0 {
			continue
		}
		stream := m.eqOutputStream(eq)
		if stream == nil || !needsUnity(stream) {
			continue
		}
		m.client.SetVolume(stream.ID, -1, 1.0, 1.0)
		m.client.SetMute(stream.ID, false)
	}
}

func (m *mixer) findSinkByTarget(target string) *pw.Node {
	if target == "" {
		return nil
	}
	for i := range m.snap.Nodes {
		cand := &m.snap.Nodes[i]
		if cand.Class == pw.Sink && (cand.Name == target || cand.Props["object.serial"] == target) {
			return cand
		}
	}
	return nil
}

// eqTargetSink returns the output sink that EQ node n is currently feeding,
// checking live links first and falling back to pinned target.object metadata.
func (m *mixer) eqTargetSink(n *pw.Node) *pw.Node {
	stream := m.eqOutputStream(n)
	if stream == nil {
		return nil
	}
	for _, id := range stream.To {
		if dst := snapNode(m.snap, id); dst != nil && dst.Class == pw.Sink {
			return dst
		}
	}
	return m.findSinkByTarget(stream.Target)
}

func (m *mixer) openEQOutputMenu() command {
	n := m.currentEQ()
	if n == nil {
		return notify("No PipeWire equalizer found")
	}
	stream := m.eqOutputStream(n)
	if stream == nil {
		return notify(n.Title + " has no output stream to route")
	}
	var sinks []*pw.Node
	for i := range m.snap.Nodes {
		cand := &m.snap.Nodes[i]
		if cand.Class == pw.Sink && cand.ID != n.ID {
			sinks = append(sinks, cand)
		}
	}
	if len(sinks) == 0 {
		return notify("No other output devices available")
	}
	cur := m.eqTargetSink(n)
	mn := &menu{kind: menuEQOutput, target: stream.ID, title: "Output of " + n.Title}
	autoActive := stream.Target == ""
	mn.items = append(mn.items, menuItem{label: "Automatic", target: "", active: autoActive})
	for _, s := range sinks {
		active := cur != nil && cur.ID == s.ID && !autoActive
		if active {
			mn.cursor = len(mn.items)
		}
		label := s.Title
		if cur != nil && cur.ID == s.ID && autoActive {
			label += " (current)"
		}
		mn.items = append(mn.items, menuItem{label: label, target: sinkTargetKey(s), active: active})
	}
	m.menu = mn
	return nil
}
