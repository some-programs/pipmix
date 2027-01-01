package pipmix

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/some-programs/pipmix/internal/pw"
	"github.com/some-programs/pipmix/internal/tui"
)

const (
	eqStep       = 1.0
	eqFineStep   = 0.5
	eqScale      = 24.0
	eqBarMinRows = 2*6 + 1  // 6 levels each side (+/-) + 0 dB center row
	eqBarMaxRows = 2*24 + 1 // 24 rows each side (+/-) + 0 dB center row
	eqSaveDelay  = 500 * time.Millisecond
	eqNodeName   = "effect_input.pipmix_eq"
)

type eqDrag struct {
	band    int
	gain    float64
	pending map[int]float64
	sentAt  time.Time
	dirty   bool
}

// eqNodes returns all PipeWire nodes that expose equalizer bands.
func (m *mixer) eqNodes() []*pw.Node {
	if !m.opts.eq {
		return nil
	}
	var nodes []*pw.Node
	for i := range m.snap.Nodes {
		if n := &m.snap.Nodes[i]; len(n.EQBands) > 0 {
			nodes = append(nodes, n)
		}
	}
	return nodes
}

// currentEQ returns the selected EQ node, or nil if none exists.
func (m *mixer) currentEQ() *pw.Node {
	nodes := m.eqNodes()
	if len(nodes) == 0 {
		return nil
	}
	for _, n := range nodes {
		if n.ID == m.eqNode {
			return n
		}
	}
	m.eqNode = nodes[0].ID
	return nodes[0]
}

func (m *mixer) clampEQBand(n *pw.Node) int {
	if n == nil || len(n.EQBands) == 0 {
		m.eqBand = 0
		return 0
	}
	m.eqBand = max(0, min(m.eqBand, len(n.EQBands)-1))
	return m.eqBand
}

func (m *mixer) eqLayout() (eqLayout, bool) {
	return m.eqLayoutFor(m.currentEQ())
}

func (m *mixer) eqLayoutFor(n *pw.Node) (eqLayout, bool) {
	if n == nil || len(n.EQBands) == 0 {
		return eqLayout{}, false
	}
	const axisW = 8
	plotW := m.width - contentX - axisW - 2
	if plotW < 16 {
		return eqLayout{}, false
	}
	// Always reserve tab bar (1) + status line (1) + header (1) + blank (1) +
	// value row (1) + freq row (1) = 6, so transient notices cannot resize or
	// toggle the curve.
	barRows := min(eqBarMaxRows, m.height-6)
	if barRows%2 == 0 {
		barRows--
	}
	if barRows < eqBarMinRows {
		barRows = 0
	}
	firstF := n.EQBands[0].Freq
	lastF := n.EQBands[len(n.EQBands)-1].Freq
	logAxis := len(n.EQBands) >= 2 && firstF > 0 && lastF > firstF
	var minLogF, maxLogF float64
	if logAxis {
		minLogF = math.Log10(firstF)
		maxLogF = math.Log10(lastF)
	}
	return eqLayout{
		node:    n,
		x0:      contentX + axisW,
		plotW:   plotW,
		barTop:  listTop + 3,
		barRows: barRows,
		scale:   eqScale,
		logAxis: logAxis,
		minLogF: minLogF,
		maxLogF: maxLogF,
	}, true
}

func (m *mixer) drawEQ(g *tui.Grid, h int) {
	if h <= 0 {
		return
	}
	n := m.currentEQ()
	if n == nil {
		m.drawNoEQ(g, h)
		return
	}
	nodes := m.eqNodes()
	band := m.clampEQBand(n)
	out := m.eqTargetSink(n)

	// Header row: node title + output target + active/bypassed state.
	p := g.Pen(contentX, listTop, m.width-2)
	p.Text(n.Title, boldStyle)
	if out != nil {
		p.Text("  →  ", dimStyle)
		p.Text(out.Title, plain)
	}
	if n.Default {
		p.Text("  [active]", defaultTagStyle)
	} else {
		p.Text("  [bypassed]", errorStyle)
	}
	if m.eqPreset != "" {
		label := "  · " + m.eqPreset
		if m.eqPresetDirty {
			label += "*"
		}
		p.Text(label, dimStyle)
	}
	if len(nodes) > 1 {
		p.Text(fmt.Sprintf("  (%d/%d)", slices.Index(nodes, n)+1, len(nodes)), dimStyle)
	}
	m.drawEQMeter(g, out)

	lay, ok := m.eqLayoutFor(n)
	if !ok {
		if h >= 3 {
			p := g.Pen(contentX, listTop+2, m.width-2)
			p.Text("Terminal too narrow for equalizer.", dimStyle)
		}
		return
	}

	// Focused band readout above the curve.
	sr := m.eqSampleRate()
	filters := buildEQBiquads(n.EQBands, sr)
	b := n.EQBands[band]
	focusGain := b.Gain
	if b.Freq > 0 && b.Freq < sr/2 {
		focusGain = evalEQResponseDB(filters, b.Freq)
	}
	valY := lay.barTop - 1
	if valY < listTop+h {
		p := g.Pen(lay.x0, valY, lay.x0+lay.plotW)
		p.Text(fmt.Sprintf("%s Hz", formatFreq(b)), focusTitleStyle)
		p.Text("  ", plain)
		p.Text(formatGain(focusGain)+" dB", focusStyle)
		p.Text(fmt.Sprintf("  (%d/%d)", band+1, len(n.EQBands)), dimStyle)
		if !n.HasEQPreamp {
			p.Text("   auto-gain off ("+eqNoPreampHint(n)+")", dimStyle)
		} else if !m.opts.eqAutoGain {
			p.Text("   auto-gain off", dimStyle)
		} else {
			var preampDB float64
			if n.EQPreamp > 0 {
				preampDB = 20 * math.Log10(n.EQPreamp)
			} else {
				preampDB = eqAutoPreampDB(n.EQBands, sr)
			}
			if preampDB < -0.05 {
				p.Text(fmt.Sprintf("   auto-gain %+.1f dB", preampDB), dimStyle)
			}
		}
	}

	if lay.barRows > 0 {
		zeroY := lay.zeroRow()

		// Y-axis labels.
		type axisLabel struct {
			y    int
			text string
		}
		axisLabels := []axisLabel{
			{lay.barTop, fmt.Sprintf("+%g dB", lay.scale)},
			{zeroY, "0 dB"},
			{lay.barTop + lay.barRows - 1, fmt.Sprintf("-%g dB", lay.scale)},
		}
		if lay.barRows >= 9 {
			half := lay.scale / 2
			axisLabels = append(axisLabels,
				axisLabel{lay.yForGain(half), fmt.Sprintf("+%g dB", half)},
				axisLabel{lay.yForGain(-half), fmt.Sprintf("-%g dB", half)},
			)
		}
		for _, al := range axisLabels {
			if al.y >= listTop && al.y < listTop+h {
				p := g.Pen(contentX, al.y, lay.x0-1)
				p.Text(fmt.Sprintf("%7s", al.text), dimStyle)
			}
		}

		drawEQCurve(g, lay, band, focusGain, !n.Default, listTop+h, filters)
	}

	// Frequency labels below the curve, spaced to avoid overlap.
	freqY := lay.barTop + lay.barRows
	if freqY < listTop+h {
		drawEQFreqAxis(g, lay, band, freqY)
	}
}

func drawEQFreqAxis(g *tui.Grid, lay eqLayout, band, y int) {
	bands := lay.node.EQBands
	if len(bands) == 0 {
		return
	}
	minX := lay.x0
	maxX := lay.x0 + lay.plotW

	labelSpan := func(i int) (label string, start, end int) {
		label = formatFreq(bands[i])
		start = lay.bandX(i) - len(label)/2
		start = max(minX, min(start, maxX-len(label)))
		return label, start, start + len(label)
	}
	drawTick := func(i int, label string, start, end int) {
		st := dimStyle
		if i == band {
			st = focusTitleStyle
		}
		p := g.Pen(start, y, end)
		p.Text(label, st)
	}

	lastIdx := len(bands) - 1
	lastLabel, lastStart, lastEnd := labelSpan(lastIdx)
	if len(bands) == 1 {
		drawTick(0, lastLabel, lastStart, lastEnd)
		return
	}

	prevEnd := minX - 2
	for i := range lastIdx {
		label, start, end := labelSpan(i)
		if start < prevEnd+2 || end+2 > lastStart {
			continue
		}
		drawTick(i, label, start, end)
		prevEnd = end
	}
	drawTick(lastIdx, lastLabel, lastStart, lastEnd)
}

// eqMeterNode returns the PipeWire node whose output level is shown on the
// EQ tab: the target hardware sink when routed, otherwise the EQ node itself.
func (m *mixer) eqMeterNode() *pw.Node {
	eq := m.currentEQ()
	if eq == nil {
		return nil
	}
	if out := m.eqTargetSink(eq); out != nil {
		return out
	}
	return eq
}

// drawEQMeter draws the live post-EQ output meter and dBFS / CLIP readout on
// the row below the EQ header. If target is nil, it resolves [mixer.eqMeterNode].
func (m *mixer) drawEQMeter(g *tui.Grid, target *pw.Node) {
	if !m.showMeters() || m.listHeight() < 2 {
		return
	}
	if target == nil {
		target = m.eqMeterNode()
	}
	if target == nil {
		return
	}
	const (
		axisW    = 8
		readoutW = 15 // "  CLIP +12.3 dB"
	)
	barStart := contentX + axisW
	rightEdge := m.width - 2
	barW := rightEdge - barStart - readoutW
	if barW < 8 {
		return
	}
	y := listTop + 1
	lp := g.Pen(contentX, y, barStart-1)
	lp.Text(fmt.Sprintf("%7s", "Output"), dimStyle)

	it := item{id: target.ID, node: target}
	level := m.level(it, -1)
	peak := m.peak(it, -1)
	mp := g.Pen(barStart, y, barStart+barW)
	drawMeterBar(&mp, level, peak, barW, m.opts.limit, m.showMeters())

	rp := g.Pen(barStart+barW, y, rightEdge)
	v := max(level, m.rawPeak(it, -1))
	switch {
	case isClipping(v):
		db := 60 * math.Log10(v)
		rp.Text(fmt.Sprintf("  CLIP %+5.1f dB", db), clipStyle)
	case v > 0.001:
		db := 60 * math.Log10(v)
		rp.Text(fmt.Sprintf("%12.1f dB", db), dimStyle)
	default:
		rp.Pad(plain)
	}
	rp.Pad(plain)
}

func (m *mixer) drawNoEQ(g *tui.Grid, h int) {
	lines := []span{
		{"No PipeWire equalizer found.", boldStyle},
		{"", plain},
		{"Press i to install a 15-band PipeWire equalizer and restart PipeWire.", plain},
		{"Config: " + displayEQConfigPath(), dimStyle},
		{"", plain},
		{"CLI flags: pipmix -eq.install / pipmix -eq.uninstall", dimStyle},
	}
	for i, l := range lines {
		if y := listTop + 1 + i; y < listTop+h {
			p := g.Pen(contentX, y, m.width-2)
			p.Text(l.text, l.style)
		}
	}
}

func formatGain(db float64) string {
	if math.Abs(db) < 0.05 {
		return "0.0"
	}
	return fmt.Sprintf("%+.1f", db)
}

func formatFreq(b pw.EQBand) string {
	switch {
	case b.Freq <= 0:
		return b.Name
	case b.Freq >= 1000:
		k := b.Freq / 1000
		if math.Abs(k-math.Round(k)) < 0.05 {
			return fmt.Sprintf("%.0fk", k)
		}
		return fmt.Sprintf("%.1fk", k)
	default:
		return fmt.Sprintf("%.0f", b.Freq)
	}
}

func (m *mixer) moveEQBand(delta int) {
	n := m.currentEQ()
	if n == nil || len(n.EQBands) == 0 {
		return
	}
	m.eqBand = max(0, min(m.eqBand+delta, len(n.EQBands)-1))
}

func (m *mixer) cycleEQNode(delta int) {
	n := m.currentEQ()
	nodes := m.eqNodes()
	if len(nodes) < 2 {
		return
	}
	idx := slices.Index(nodes, n)
	next := (idx + delta + len(nodes)) % len(nodes)
	m.eqNode = nodes[next].ID
	m.clampEQBand(nodes[next])
}

func (m *mixer) eqSampleRate() float64 {
	if m.snap != nil && m.snap.SampleRate > 0 {
		return float64(m.snap.SampleRate)
	}
	return eqDefaultSampleRate
}

func (m *mixer) eqPreampLinear(bands []pw.EQBand) float64 {
	if !m.opts.eqAutoGain {
		return 1.0
	}
	return eqAutoPreampLinear(bands, m.eqSampleRate())
}

func eqNoPreampHint(n *pw.Node) string {
	if n != nil && n.Name == eqNodeName {
		return "pipmix -eq.install"
	}
	return "no eq_preamp"
}

func (m *mixer) toggleEQAutoGain() command {
	n := m.currentEQ()
	if n == nil || len(n.EQBands) == 0 {
		return notify("No PipeWire equalizer found")
	}
	if !n.HasEQPreamp {
		return notify("Auto-gain requires eq_preamp (" + eqNoPreampHint(n) + ")")
	}
	m.opts.eqAutoGain = !m.opts.eqAutoGain
	preamp := m.eqPreampLinear(n.EQBands)
	n.EQPreamp = preamp
	m.client.SetEQGains(n.ID, map[string]float64{pw.EQPreampKey: preamp})
	msg := "Auto-gain off"
	if m.opts.eqAutoGain {
		msg = "Auto-gain on"
	}
	return m.saveEQNow(n, nil, msg)
}

// sendEQGains updates n.EQBands to newGains and sends changed band gains along
// with the desired preamp (auto-compensated or unity) to PipeWire.
func (m *mixer) sendEQGains(n *pw.Node, newGains []float64) {
	byKey := make(map[string]float64, len(n.EQBands)+1)
	for i, b := range n.EQBands {
		if math.Abs(newGains[i]-b.Gain) >= 0.01 {
			byKey[b.GainKey] = newGains[i]
		}
		n.EQBands[i].Gain = newGains[i]
	}
	if n.HasEQPreamp {
		desired := m.eqPreampLinear(n.EQBands)
		if n.EQPreamp <= 0 || math.Abs(desired-n.EQPreamp) >= 0.0005 {
			byKey[pw.EQPreampKey] = desired
			n.EQPreamp = desired
		}
	}
	if len(byKey) > 0 {
		m.client.SetEQGains(n.ID, byKey)
	}
}

func isEQFlat(bands []pw.EQBand) bool {
	for _, b := range bands {
		if math.Abs(b.Gain) >= 0.05 {
			return false
		}
	}
	return true
}

func (m *mixer) setEQTargets(n *pw.Node, targets []float64) {
	if n == nil || len(n.EQBands) == 0 {
		return
	}
	m.sendEQGains(n, fitEQGains(n.EQBands, targets, m.eqSampleRate()))
	if m.eqPreset != "" {
		m.eqPresetDirty = true
	}
}

func (m *mixer) editEQTargets(missingMsg string, edit func(n *pw.Node, targets []float64) bool) command {
	n := m.currentEQ()
	if n == nil || len(n.EQBands) == 0 {
		if missingMsg != "" {
			return notify(missingMsg)
		}
		return nil
	}
	targets := eqBandTargets(n.EQBands, m.eqSampleRate())
	if !edit(n, targets) {
		return nil
	}
	m.setEQTargets(n, targets)
	return m.scheduleEQSave(n)
}

func clampEQTarget(v float64) float64 {
	return max(-eqScale, min(math.Round(v*10)/10, eqScale))
}

func (m *mixer) changeEQGain(delta float64) command {
	return m.editEQTargets("No PipeWire equalizer found", func(n *pw.Node, targets []float64) bool {
		idx := m.clampEQBand(n)
		targets[idx] = clampEQTarget(targets[idx] + delta)
		return true
	})
}

func (m *mixer) shiftAllEQ(delta float64) command {
	return m.editEQTargets("No PipeWire equalizer found", func(_ *pw.Node, targets []float64) bool {
		for i := range targets {
			targets[i] = clampEQTarget(targets[i] + delta)
		}
		return true
	})
}

func (m *mixer) flattenEQBand() command {
	return m.editEQTargets("No PipeWire equalizer found", func(n *pw.Node, targets []float64) bool {
		targets[m.clampEQBand(n)] = 0
		return true
	})
}

func (m *mixer) applyEQGains(n *pw.Node, gainsByName map[string]float64, okMsg string) command {
	newGains := make([]float64, len(n.EQBands))
	for i, b := range n.EQBands {
		newGains[i] = max(b.Min, min(gainsByName[b.Name], b.Max))
	}
	m.sendEQGains(n, newGains)
	return m.saveEQNow(n, nil, okMsg)
}

func (m *mixer) resetEQ() command {
	n := m.currentEQ()
	if n == nil || len(n.EQBands) == 0 {
		return notify("No PipeWire equalizer found")
	}
	m.eqPreset = ""
	m.eqPresetDirty = false
	return m.applyEQGains(n, nil, "Equalizer flattened")
}

// eqPinnedTargetName returns the stable node.name of eq's pinned output sink,
// or "" if eq is using automatic routing.
func (m *mixer) eqPinnedTargetName(eq *pw.Node) string {
	stream := m.eqOutputStream(eq)
	if stream == nil || stream.Target == "" {
		return ""
	}
	if dst := m.eqTargetSink(eq); dst != nil && dst.Name != "" {
		return dst.Name
	}
	return stream.Target
}

func (m *mixer) eqConfig(n *pw.Node, targetOverride *string) eqConfigData {
	target := m.eqPinnedTargetName(n)
	if targetOverride != nil {
		target = *targetOverride
	}
	return eqConfigData{
		Bands:  eqBandSpecs(n.EQBands),
		Preamp: m.eqPreampLinear(n.EQBands),
		Target: target,
	}
}

func (m *mixer) saveEQNow(n *pw.Node, targetOverride *string, okMsg string) command {
	if n != nil && n.Name == eqNodeName {
		m.eqPendingSave = nil
		m.eqSaveSeq++
		if err := saveEQConfig(m.eqConfig(n, targetOverride)); err != nil {
			return notifyErr("Save EQ", err)
		}
	}
	if okMsg != "" {
		return notify(okMsg)
	}
	return nil
}

func (m *mixer) scheduleEQSave(n *pw.Node) command {
	if n == nil || n.Name != eqNodeName {
		return nil
	}
	cfg := m.eqConfig(n, nil)
	m.eqPendingSave = &cfg
	m.eqSaveSeq++
	return after(eqSaveDelay, eqSaveMsg(m.eqSaveSeq))
}

func (m *mixer) flushEQSave() {
	if m.eqPendingSave == nil {
		return
	}
	cfg := *m.eqPendingSave
	m.eqPendingSave = nil
	m.eqSaveSeq++
	_ = saveEQConfig(cfg)
}

func (m *mixer) installEQAction() command {
	if len(m.eqNodes()) > 0 {
		return notify("PipeWire equalizer is already active")
	}
	return func() message {
		path, restarted, err := installEQ()
		if err != nil {
			return noticeMsg{text: "Install EQ: " + err.Error(), err: true}
		}
		if restarted {
			return noticeMsg{text: "Installed equalizer and restarted PipeWire"}
		}
		return noticeMsg{text: "Installed " + path + "; restart PipeWire to activate"}
	}
}

func (m *mixer) eqDragTo(ev tui.MouseEvent) {
	lay, ok := m.eqLayout()
	if !ok || lay.barRows == 0 {
		return
	}
	inX := ev.X >= lay.x0 && ev.X < lay.x0+lay.plotW
	inY := ev.Y >= lay.barTop && ev.Y < lay.barTop+lay.barRows
	if !inX && m.eqDrag == nil {
		return
	}
	if !(ev.Button == tui.MouseLeft || (m.eqDrag != nil && ev.Button == tui.MouseNone)) || (!inY && m.eqDrag == nil) {
		return
	}
	x := max(lay.x0, min(ev.X, lay.x0+lay.plotW-1))
	y := max(lay.barTop, min(ev.Y, lay.barTop+lay.barRows-1))
	band, g := lay.bandAtX(x), lay.gainAtY(y)
	m.eqBand = band

	d := m.eqDrag
	if d == nil {
		d = &eqDrag{band: band, gain: g, pending: map[int]float64{band: g}}
		m.eqDrag = d
	} else {
		fromB, fromG := d.band, d.gain
		if band == fromB && g == fromG {
			return
		}
		d.band, d.gain = band, g
		if d.pending == nil {
			d.pending = make(map[int]float64, abs(band-fromB)+1)
		}
		if band == fromB {
			d.pending[band] = g
		} else {
			step := 1
			if band < fromB {
				step = -1
			}
			span := float64(abs(band - fromB))
			for i := fromB; ; i += step {
				t := float64(abs(i-fromB)) / span
				d.pending[i] = math.Round((fromG+t*(g-fromG))*2) / 2
				if i == band {
					break
				}
			}
		}
	}
	m.flushEQDrag(false)
}

func (m *mixer) flushEQDrag(force bool) {
	d := m.eqDrag
	if d == nil || len(d.pending) == 0 {
		return
	}
	now := time.Now()
	if !force && now.Sub(d.sentAt) < m.dragInterval() {
		return
	}
	n := m.currentEQ()
	if n == nil || len(n.EQBands) == 0 {
		clear(d.pending)
		return
	}
	targets := eqBandTargets(n.EQBands, m.eqSampleRate())
	for idx, gain := range d.pending {
		if idx >= 0 && idx < len(targets) {
			targets[idx] = max(-eqScale, min(gain, eqScale))
		}
	}
	clear(d.pending)
	d.sentAt = now
	d.dirty = true
	m.setEQTargets(n, targets)
	m.redraw = true
}

func (m *mixer) eqMouse(ev tui.MouseEvent) command {
	if ev.Kind == tui.MouseRelease {
		if m.eqDrag != nil {
			m.flushEQDrag(true)
			dirty := m.eqDrag.dirty
			m.eqDrag = nil
			if dirty {
				return m.scheduleEQSave(m.currentEQ())
			}
		}
		return nil
	}
	if ev.Kind == tui.MouseMotion {
		m.eqDragTo(ev)
		return nil
	}
	lay, ok := m.eqLayout()
	if !ok {
		return nil
	}
	inX := ev.X >= lay.x0 && ev.X < lay.x0+lay.plotW
	inY := lay.barRows > 0 && ev.Y >= lay.barTop && ev.Y < lay.barTop+lay.barRows
	if !inX {
		return nil
	}
	band := lay.bandAtX(ev.X)
	switch ev.Kind {
	case tui.MouseClick:
		m.eqBand = band
		switch ev.Button {
		case tui.MouseLeft:
			if inY {
				g := lay.gainAtY(ev.Y)
				m.eqDrag = &eqDrag{band: band, gain: g, sentAt: time.Now(), dirty: true}
				return m.editEQTargets("", func(_ *pw.Node, targets []float64) bool {
					targets[band] = max(-eqScale, min(g, eqScale))
					return true
				})
			}
		case tui.MouseMiddle:
			if inY {
				return m.editEQTargets("", func(_ *pw.Node, targets []float64) bool {
					targets[band] = 0
					return true
				})
			}
		}
	case tui.MouseWheel:
		if !inY {
			return nil
		}
		m.eqBand = band
		if ev.Button == tui.MouseWheelUp {
			return m.changeEQGain(eqStep)
		}
		return m.changeEQGain(-eqStep)
	}
	return nil
}
