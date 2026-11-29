package pipmix

import (
	"fmt"
	"math"
	"slices"
	"strings"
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
	band int
	gain float64
}

type eqLayout struct {
	node    *pw.Node
	x0      int // x where curve plot begins
	plotW   int // width of curve plot in terminal columns
	barTop  int // screen y of top curve row (+scale dB)
	barRows int // height of curve area in rows (odd, so 0 dB is exact center)
	scale   float64
	logAxis bool
	minLogF float64
	maxLogF float64
}

func (l eqLayout) zeroRow() int { return l.barTop + l.barRows/2 }

func (l eqLayout) freqAtSubX(px int) float64 {
	t := float64(px) / float64(max(l.plotW*2-1, 1))
	return math.Pow(10, l.minLogF+t*(l.maxLogF-l.minLogF))
}

func (l eqLayout) bandX(i int) int {
	bands := l.node.EQBands
	if len(bands) <= 1 || l.plotW <= 1 {
		return l.x0 + l.plotW/2
	}
	var t float64
	if l.logAxis && bands[i].Freq > 0 {
		t = (math.Log10(bands[i].Freq) - l.minLogF) / (l.maxLogF - l.minLogF)
	} else {
		t = float64(i) / float64(len(bands)-1)
	}
	t = max(0, min(t, 1))
	return l.x0 + int(math.Round(t*float64(l.plotW-1)))
}

func (l eqLayout) bandAtX(x int) int {
	bands := l.node.EQBands
	best, bestDist := 0, 1<<30
	for i := range bands {
		d := abs(l.bandX(i) - x)
		if d < bestDist {
			best, bestDist = i, d
		}
	}
	return best
}

func (l eqLayout) yForGain(gain float64) int {
	half := float64(l.barRows / 2)
	if half <= 0 {
		return l.zeroRow()
	}
	dy := int(math.Round((gain / l.scale) * half))
	dy = max(-int(half), min(dy, int(half)))
	return l.zeroRow() - dy
}

func (l eqLayout) gainAtY(y int) float64 {
	half := float64(l.barRows / 2)
	if half <= 0 {
		return 0
	}
	dy := float64(l.zeroRow() - y)
	g := (dy / half) * l.scale
	g = max(-l.scale, min(g, l.scale))
	return math.Round(g*2) / 2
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
	n := m.currentEQ()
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
	idx := slices.Index(nodes, n)
	band := m.clampEQBand(n)

	// Header row: node title + output target + active/bypassed state.
	p := g.Pen(contentX, listTop, m.width-2)
	p.Text(n.Title, boldStyle)
	if out := m.eqTargetSink(n); out != nil {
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
		p.Text(fmt.Sprintf("  (%d/%d)", idx+1, len(nodes)), dimStyle)
	}
	m.drawEQMeter(g)

	lay, ok := m.eqLayout()
	if !ok {
		if h >= 3 {
			p := g.Pen(contentX, listTop+2, m.width-2)
			p.Text("Terminal too narrow for equalizer.", dimStyle)
		}
		return
	}

	// Focused band readout above the curve.
	valY := lay.barTop - 1
	if valY < listTop+h {
		b := n.EQBands[band]
		targets := eqBandTargets(n.EQBands, m.eqSampleRate())
		p := g.Pen(lay.x0, valY, lay.x0+lay.plotW)
		p.Text(fmt.Sprintf("%s Hz", formatFreq(b)), focusTitleStyle)
		p.Text("  ", plain)
		p.Text(formatGain(targets[band])+" dB", focusStyle)
		p.Text(fmt.Sprintf("  (%d/%d)", band+1, len(n.EQBands)), dimStyle)
		if !n.HasEQPreamp {
			if n.Name == eqNodeName {
				p.Text("   auto-gain off (pipmix -eq.install)", dimStyle)
			} else {
				p.Text("   auto-gain off (no eq_preamp)", dimStyle)
			}
		} else if !m.opts.eqAutoGain {
			p.Text("   auto-gain off", dimStyle)
		} else if preamp := eqAutoPreampDB(n.EQBands, m.eqSampleRate()); preamp < 0 {
			p.Text(fmt.Sprintf("   auto-gain %+.1f dB", preamp), dimStyle)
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

		drawEQCurve(g, lay, band, !n.Default, listTop+h, m.eqSampleRate())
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
// the row below the EQ header.
func (m *mixer) drawEQMeter(g *tui.Grid) {
	if !m.showMeters() || m.listHeight() < 2 {
		return
	}
	target := m.eqMeterNode()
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
	v := max(level, peak)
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

func (m *mixer) toggleEQAutoGain() command {
	n := m.currentEQ()
	if n == nil || len(n.EQBands) == 0 {
		return notify("No PipeWire equalizer found")
	}
	if !n.HasEQPreamp {
		if n.Name == eqNodeName {
			return notify("Auto-gain requires eq_preamp (run pipmix -eq.install)")
		}
		return notify("Auto-gain requires an eq_preamp node")
	}
	m.opts.eqAutoGain = !m.opts.eqAutoGain
	preamp := m.eqPreampLinear(n.EQBands)
	m.client.SetEQGains(n.ID, map[string]float64{pw.EQPreampKey: preamp})
	msg := "Auto-gain off"
	if m.opts.eqAutoGain {
		msg = "Auto-gain on"
	}
	if n.Name != eqNodeName {
		return notify(msg)
	}
	cfg := eqConfigData{Bands: eqBandSpecs(n.EQBands, nil), Preamp: preamp, Target: m.eqPinnedTargetName(n)}
	m.cancelEQSave()
	return func() message {
		if err := saveEQConfig(cfg); err != nil {
			return noticeMsg{text: "Save EQ: " + err.Error(), err: true}
		}
		return noticeMsg{text: msg}
	}
}

// sendEQGains updates n.EQBands to newGains and sends changed band gains along
// with the auto-compensated preamp to PipeWire.
func (m *mixer) sendEQGains(n *pw.Node, newGains []float64) {
	sr := m.eqSampleRate()
	oldPreamp := eqAutoPreampDB(n.EQBands, sr)
	byKey := make(map[string]float64, len(n.EQBands)+1)
	for i, b := range n.EQBands {
		if math.Abs(newGains[i]-b.Gain) >= 0.01 {
			byKey[b.GainKey] = newGains[i]
		}
		n.EQBands[i].Gain = newGains[i]
	}
	if m.opts.eqAutoGain && n.HasEQPreamp {
		if newPreamp := eqAutoPreampDB(n.EQBands, sr); math.Abs(newPreamp-oldPreamp) >= 0.01 {
			byKey[pw.EQPreampKey] = eqAutoPreampLinear(n.EQBands, sr)
		}
	}
	if len(byKey) > 0 {
		m.client.SetEQGains(n.ID, byKey)
	}
}

func (m *mixer) setEQTargets(n *pw.Node, targets []float64) command {
	if n == nil || len(n.EQBands) == 0 {
		return nil
	}
	fitted := fitEQGains(n.EQBands, targets, m.eqSampleRate())
	byName := make(map[string]float64, len(n.EQBands))
	for i, b := range n.EQBands {
		byName[b.Name] = fitted[i]
	}
	m.sendEQGains(n, fitted)
	if m.eqPreset != "" {
		m.eqPresetDirty = true
	}
	return m.scheduleEQSave(n, byName)
}

func (m *mixer) changeEQGain(delta float64) command {
	n := m.currentEQ()
	if n == nil || len(n.EQBands) == 0 {
		return notify("No PipeWire equalizer found")
	}
	idx := m.clampEQBand(n)
	targets := eqBandTargets(n.EQBands, m.eqSampleRate())
	targets[idx] = math.Round((targets[idx]+delta)*10) / 10
	targets[idx] = max(-eqScale, min(targets[idx], eqScale))
	return m.setEQTargets(n, targets)
}

func (m *mixer) shiftAllEQ(delta float64) command {
	n := m.currentEQ()
	if n == nil || len(n.EQBands) == 0 {
		return notify("No PipeWire equalizer found")
	}
	targets := eqBandTargets(n.EQBands, m.eqSampleRate())
	for i := range targets {
		targets[i] = max(-eqScale, min(math.Round((targets[i]+delta)*10)/10, eqScale))
	}
	return m.setEQTargets(n, targets)
}

func (m *mixer) setEQBandGain(idx int, gain float64) command {
	n := m.currentEQ()
	if n == nil || idx < 0 || idx >= len(n.EQBands) {
		return nil
	}
	targets := eqBandTargets(n.EQBands, m.eqSampleRate())
	targets[idx] = max(-eqScale, min(gain, eqScale))
	return m.setEQTargets(n, targets)
}

func (m *mixer) flattenEQBand() command {
	n := m.currentEQ()
	if n == nil || len(n.EQBands) == 0 {
		return notify("No PipeWire equalizer found")
	}
	return m.setEQBandGain(m.clampEQBand(n), 0)
}

func (m *mixer) applyEQGains(n *pw.Node, gainsByName map[string]float64, okMsg string) command {
	newGains := make([]float64, len(n.EQBands))
	byName := make(map[string]float64, len(n.EQBands))
	for i, b := range n.EQBands {
		g := max(b.Min, min(gainsByName[b.Name], b.Max))
		newGains[i] = g
		byName[b.Name] = g
	}
	m.sendEQGains(n, newGains)
	preamp := m.eqPreampLinear(n.EQBands)
	if n.Name != eqNodeName {
		return notify(okMsg)
	}
	cfg := eqConfigData{Bands: eqBandSpecs(n.EQBands, byName), Preamp: preamp, Target: m.eqPinnedTargetName(n)}
	m.cancelEQSave()
	return func() message {
		if err := saveEQConfig(cfg); err != nil {
			return noticeMsg{text: "Save EQ: " + err.Error(), err: true}
		}
		return noticeMsg{text: okMsg}
	}
}

func (m *mixer) resetEQ() command {
	n := m.currentEQ()
	if n == nil || len(n.EQBands) == 0 {
		return notify("No PipeWire equalizer found")
	}
	if m.eqPreset != "" {
		m.eqPresetDirty = true
	}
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

func (m *mixer) cancelEQSave() {
	m.eqPendingSave = nil
	m.eqSaveSeq++
}

func (m *mixer) scheduleEQSave(n *pw.Node, overrides map[string]float64) command {
	if n == nil || n.Name != eqNodeName {
		return nil
	}
	var cfg eqConfigData
	if m.eqPendingSave != nil && len(m.eqPendingSave.Bands) == len(n.EQBands) {
		cfg = *m.eqPendingSave
		bands := make([]eqBandSpec, len(cfg.Bands))
		copy(bands, cfg.Bands)
		for i := range bands {
			if v, ok := overrides[bands[i].Name]; ok {
				bands[i].Gain = v
			}
		}
		cfg.Bands = bands
		cfg.Preamp = m.eqPreampLinear(n.EQBands)
		cfg.Target = m.eqPinnedTargetName(n)
	} else {
		cfg = eqConfigData{Bands: eqBandSpecs(n.EQBands, overrides), Preamp: m.eqPreampLinear(n.EQBands), Target: m.eqPinnedTargetName(n)}
	}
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
	_ = saveEQConfig(cfg)
}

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
	if eq == nil || (eq.Class != pw.Sink && eq.Class != pw.Source) {
		return notify("No PipeWire equalizer found")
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
	// first so perceived loudness stays constant when the hardware sink goes to 100%.
	hw := m.physicalSink(true)
	if hw == nil {
		hw = m.eqTargetSink(eq)
	}
	if hw != nil {
		m.copyVolume(hw, eq)
		m.setUnity(hw)
		if stream := m.eqOutputStream(eq); stream != nil {
			m.client.SetTarget(stream.ID, sinkTargetKey(hw))
		}
	}
	m.client.SetDefault(eq.ID)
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
	for _, eq := range m.eqNodes() {
		if eq.Default && eq.Class == pw.Sink {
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
// newSink is nil), moving unity gain to newSink, restoring the previous
// target sink's volume to eq's current volume, and persisting target.object
// in pipmix-eq.conf.
func (m *mixer) switchEQTarget(eq *pw.Node, streamID uint32, targetKey string, newSink *pw.Node) {
	oldTarget := m.eqTargetSink(eq)
	if newSink != nil && (oldTarget == nil || oldTarget.ID != newSink.ID) {
		m.setUnity(newSink)
		if oldTarget != nil {
			m.copyVolume(eq, oldTarget)
		}
	}
	m.client.SetTarget(streamID, targetKey)
	if eq != nil && eq.Name == eqNodeName {
		targetName := ""
		if newSink != nil {
			targetName = newSink.Name
		}
		m.cancelEQSave()
		_ = saveEQConfig(eqConfigData{Bands: eqBandSpecs(eq.EQBands, nil), Preamp: m.eqPreampLinear(eq.EQBands), Target: targetName})
	}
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
// playback stream, both of which are hidden from normal mixer tabs.
func (m *mixer) isEQInternal(n *pw.Node) bool {
	if !m.opts.eq || n == nil {
		return false
	}
	if len(n.EQBands) > 0 {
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

func (m *mixer) setEQBandGains(updates map[int]float64) command {
	n := m.currentEQ()
	if n == nil || len(updates) == 0 {
		return nil
	}
	targets := eqBandTargets(n.EQBands, m.eqSampleRate())
	changed := false
	for idx, gain := range updates {
		if idx < 0 || idx >= len(targets) {
			continue
		}
		targets[idx] = max(-eqScale, min(gain, eqScale))
		changed = true
	}
	if !changed {
		return nil
	}
	return m.setEQTargets(n, targets)
}

func (m *mixer) eqMouse(ev tui.MouseEvent) command {
	if ev.Kind == tui.MouseRelease {
		m.eqDrag = nil
		return nil
	}
	lay, ok := m.eqLayout()
	if !ok {
		return nil
	}
	inX := ev.X >= lay.x0 && ev.X < lay.x0+lay.plotW
	inY := lay.barRows > 0 && ev.Y >= lay.barTop && ev.Y < lay.barTop+lay.barRows
	if !inX && !(ev.Kind == tui.MouseMotion && m.eqDrag != nil) {
		return nil
	}
	x := max(lay.x0, min(ev.X, lay.x0+lay.plotW-1))
	band := lay.bandAtX(x)
	switch ev.Kind {
	case tui.MouseClick:
		m.eqBand = band
		switch ev.Button {
		case tui.MouseLeft:
			if inY {
				g := lay.gainAtY(ev.Y)
				m.eqDrag = &eqDrag{band: band, gain: g}
				return m.setEQBandGain(band, g)
			}
		case tui.MouseMiddle:
			return m.setEQBandGain(band, 0)
		}
	case tui.MouseMotion:
		if (ev.Button == tui.MouseLeft || (m.eqDrag != nil && ev.Button == tui.MouseNone)) && (inY || m.eqDrag != nil) {
			y := max(lay.barTop, min(ev.Y, lay.barTop+lay.barRows-1))
			g := lay.gainAtY(y)
			m.eqBand = band
			if m.eqDrag == nil {
				m.eqDrag = &eqDrag{band: band, gain: g}
				return m.setEQBandGain(band, g)
			}
			fromB, fromG := m.eqDrag.band, m.eqDrag.gain
			m.eqDrag.band, m.eqDrag.gain = band, g
			updates := make(map[int]float64, abs(band-fromB)+1)
			if band == fromB {
				updates[band] = g
			} else {
				step := 1
				if band < fromB {
					step = -1
				}
				span := float64(abs(band - fromB))
				for i := fromB; ; i += step {
					t := float64(abs(i-fromB)) / span
					v := math.Round((fromG+t*(g-fromG))*2) / 2
					updates[i] = v
					if i == band {
						break
					}
				}
			}
			return m.setEQBandGains(updates)
		}
	case tui.MouseWheel:
		m.eqBand = band
		if ev.Button == tui.MouseWheelUp {
			return m.changeEQGain(eqStep)
		}
		return m.changeEQGain(-eqStep)
	}
	return nil
}
