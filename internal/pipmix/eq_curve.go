package pipmix

import (
	"math"

	"github.com/some-programs/pipmix/internal/pw"
	"github.com/some-programs/pipmix/internal/tui"
)

const eqDefaultSampleRate = 48000.0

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

func eqRate(sampleRate float64) float64 {
	if sampleRate > 0 {
		return sampleRate
	}
	return eqDefaultSampleRate
}

// eqAutoPreampDB returns the flat preamp attenuation in dB (<= 0) needed so
// the summed EQ frequency response never exceeds 0 dB.
func eqAutoPreampDB(bands []pw.EQBand, sampleRate float64) float64 {
	_, peak := eqCurveRange(bands, sampleRate)
	if peak <= 0.05 {
		return 0
	}
	return -math.Round(peak*10) / 10
}

func eqAutoPreampLinear(bands []pw.EQBand, sampleRate float64) float64 {
	db := eqAutoPreampDB(bands, sampleRate)
	if db >= 0 {
		return 1.0
	}
	return math.Pow(10, db/20)
}

type biquad struct {
	b0, b1, b2 float64
	a0, a1, a2 float64
	fs         float64
}

func (q biquad) magDB(freq float64) float64 {
	w := 2 * math.Pi * freq / q.fs
	cw, sw := math.Cos(w), math.Sin(w)
	c2w, s2w := math.Cos(2*w), math.Sin(2*w)
	numRe := q.b0 + q.b1*cw + q.b2*c2w
	numIm := -q.b1*sw - q.b2*s2w
	denRe := q.a0 + q.a1*cw + q.a2*c2w
	denIm := -q.a1*sw - q.a2*s2w
	den := denRe*denRe + denIm*denIm
	if den <= 0 {
		return 0
	}
	num := numRe*numRe + numIm*numIm
	if num <= 1e-24 {
		return -240
	}
	return 10 * math.Log10(num/den)
}

// buildEQBiquads returns active (non-zero gain) peaking biquad filters
// matching PipeWire's builtin bq_peaking formula.
func buildEQBiquads(bands []pw.EQBand, sampleRate float64) []biquad {
	fs := eqRate(sampleRate)
	var out []biquad
	for _, b := range bands {
		if math.Abs(b.Gain) < 1e-4 || b.Freq <= 0 || b.Freq >= fs/2 {
			continue
		}
		q := b.Q
		if q <= 0 {
			q = 1.6
		}
		A := math.Pow(10, b.Gain/40)
		w0 := 2 * math.Pi * b.Freq / fs
		cosw, sinw := math.Cos(w0), math.Sin(w0)
		alpha := sinw / (2 * q)

		out = append(out, biquad{
			b0: 1 + alpha*A,
			b1: -2 * cosw,
			b2: 1 - alpha*A,
			a0: 1 + alpha/A,
			a1: -2 * cosw,
			a2: 1 - alpha/A,
			fs: fs,
		})
	}
	return out
}

func evalEQResponseDB(filters []biquad, freq float64) float64 {
	var db float64
	for _, f := range filters {
		db += f.magDB(freq)
	}
	return db
}

// eqCurveRange returns the minimum and maximum dB values of the summed EQ
// frequency response across the band range.
func eqCurveRange(bands []pw.EQBand, sampleRate float64) (minDB, maxDB float64) {
	if len(bands) == 0 {
		return 0, 0
	}
	firstF := bands[0].Freq
	lastF := bands[len(bands)-1].Freq
	if len(bands) < 2 || firstF <= 0 || lastF <= firstF {
		minDB, maxDB = bands[0].Gain, bands[0].Gain
		for _, b := range bands[1:] {
			minDB = min(minDB, b.Gain)
			maxDB = max(maxDB, b.Gain)
		}
		return minDB, maxDB
	}
	filters := buildEQBiquads(bands, sampleRate)
	minLog, maxLog := math.Log10(firstF), math.Log10(lastF)
	const samples = 128
	minDB, maxDB = math.Inf(1), math.Inf(-1)
	for i := range samples {
		t := float64(i) / float64(samples-1)
		f := math.Pow(10, minLog+t*(maxLog-minLog))
		db := evalEQResponseDB(filters, f)
		minDB = min(minDB, db)
		maxDB = max(maxDB, db)
	}
	return minDB, maxDB
}

// eqBandTargets returns the effective summed response (in dB) at each band's
// frequency, falling back to raw Gain when frequency metadata is absent.
func eqBandTargets(bands []pw.EQBand, sampleRate float64) []float64 {
	fs := eqRate(sampleRate)
	filters := buildEQBiquads(bands, fs)
	targets := make([]float64, len(bands))
	for i, b := range bands {
		if b.Freq > 0 && b.Freq < fs/2 {
			targets[i] = evalEQResponseDB(filters, b.Freq)
		} else {
			targets[i] = b.Gain
		}
	}
	return targets
}

// fitEQGains solves for PipeWire biquad band gains whose summed frequency
// response passes through targets at each band's center frequency.
func fitEQGains(bands []pw.EQBand, targets []float64, sampleRate float64) []float64 {
	fs := eqRate(sampleRate)
	n := len(bands)
	out := make([]float64, n)
	if n == 0 {
		return out
	}
	hasFreqs := true
	for _, b := range bands {
		if b.Freq <= 0 || b.Freq >= fs/2 {
			hasFreqs = false
			break
		}
	}
	if !hasFreqs {
		for i, b := range bands {
			out[i] = max(b.Min, min(math.Round(targets[i]*10)/10, b.Max))
		}
		return out
	}

	work := make([]pw.EQBand, n)
	copy(work, bands)
	for i := range work {
		work[i].Gain = max(work[i].Min, min(targets[i], work[i].Max))
	}
	for range 25 {
		filters := buildEQBiquads(work, fs)
		maxErr := 0.0
		for i := range work {
			err := targets[i] - evalEQResponseDB(filters, work[i].Freq)
			if a := math.Abs(err); a > maxErr {
				maxErr = a
			}
			work[i].Gain = max(work[i].Min, min(work[i].Gain+0.45*err, work[i].Max))
		}
		if maxErr < 0.01 {
			break
		}
	}
	for i, b := range work {
		g := math.Round(b.Gain*10) / 10
		if math.Abs(g) < 0.05 {
			g = 0
		}
		out[i] = max(b.Min, min(g, b.Max))
	}
	return out
}

var brailleBits = [4][2]byte{
	{0x01, 0x08},
	{0x02, 0x10},
	{0x04, 0x20},
	{0x40, 0x80},
}

type brailleCanvas struct {
	w, h  int
	cells []byte
}

func newBrailleCanvas(w, h int) brailleCanvas {
	return brailleCanvas{w: w, h: h, cells: make([]byte, w*h)}
}

func (c *brailleCanvas) set(px, py int) {
	if px < 0 || py < 0 || px >= c.w*2 || py >= c.h*4 {
		return
	}
	cx, cy := px/2, py/4
	c.cells[cy*c.w+cx] |= brailleBits[py%4][px%2]
}

func (c *brailleCanvas) runeAt(cx, cy int) rune {
	b := c.cells[cy*c.w+cx]
	if b == 0 {
		return 0
	}
	return rune(0x2800) + rune(b)
}

// drawEQCurve plots the summed biquad frequency response using Braille
// characters, a 0 dB reference line, and a highlighted marker on the focused band.
func drawEQCurve(g *tui.Grid, lay eqLayout, band int, focusGain float64, bypassed bool, maxY int, filters []biquad) {
	bands := lay.node.EQBands

	canvas := newBrailleCanvas(lay.plotW, lay.barRows)
	subW := lay.plotW * 2
	subH := lay.barRows * 4
	centerSubY := float64(lay.barRows/2)*4 + 1.5
	spanSubY := float64(lay.barRows/2) * 4

	prevPy := -1
	for px := range subW {
		var db float64
		if lay.logAxis {
			db = evalEQResponseDB(filters, lay.freqAtSubX(px))
		} else {
			db = interpBandGain(bands, float64(px)/float64(max(subW-1, 1)))
		}
		norm := max(-1.0, min(db/lay.scale, 1.0))
		py := int(math.Round(centerSubY - norm*spanSubY))
		py = max(0, min(py, subH-1))

		if prevPy < 0 {
			canvas.set(px, py)
		} else {
			lo, hi := min(prevPy, py), max(prevPy, py)
			for y := lo; y <= hi; y++ {
				canvas.set(px, y)
			}
		}
		prevPy = py
	}

	zeroY := lay.zeroRow()
	focusX := lay.bandX(band)
	focusY := lay.yForGain(focusGain)

	for r := range lay.barRows {
		y := lay.barTop + r
		if y >= maxY {
			break
		}
		p := g.Pen(lay.x0, y, lay.x0+lay.plotW)
		for cx := range lay.plotW {
			x := lay.x0 + cx
			if x == focusX && y == focusY {
				p.Text("●", focusStyle)
				continue
			}
			if ch := canvas.runeAt(cx, r); ch != 0 {
				st := barFullStyle
				if bypassed {
					st = dimStyle
				} else if x == focusX {
					st = focusStyle
				}
				p.Text(string(ch), st)
				continue
			}
			switch {
			case x == focusX && y == zeroY:
				p.Text("┼", focusStyle)
			case x == focusX:
				p.Text("┆", dimStyle)
			case y == zeroY:
				p.Text("─", dimStyle)
			default:
				p.Text(" ", plain)
			}
		}
	}
}

func interpBandGain(bands []pw.EQBand, t float64) float64 {
	if len(bands) == 0 {
		return 0
	}
	if len(bands) == 1 {
		return bands[0].Gain
	}
	pos := max(0.0, min(t, 1.0)) * float64(len(bands)-1)
	i := int(pos)
	if i >= len(bands)-1 {
		return bands[len(bands)-1].Gain
	}
	frac := pos - float64(i)
	return bands[i].Gain*(1-frac) + bands[i+1].Gain*frac
}
