package audio

import (
	"math"
	"math/cmplx"
)

// Bands are the equaliser's centre frequencies, in Hz.
var Bands = [10]float64{31, 62, 125, 250, 500, 1000, 2000, 4000, 8000, 16000}

// MaxGain is the most a band is raised or lowered, in dB.
const MaxGain = 12

// Curve is the gain of each band, in dB, from -MaxGain to MaxGain.
type Curve [len(Bands)]int

const (
	// bandQ makes each band one octave wide.
	bandQ = 1.41
	// peakPoints is how many frequencies, spaced evenly on a log scale from
	// 20 Hz to 20 kHz, the combined response is measured at for its highest
	// point; the band centres are measured too.
	peakPoints = 128
	// drainFrames is how long a curve switched to flat keeps running, as flat
	// filters, before the stage is skipped: long enough for the lowest band's
	// ringing to die away, so the hand-over can't click.
	drainFrames = OutputRate / 4
)

// biquad is one band's filter, its coefficients divided by a0.
type biquad struct{ b0, b1, b2, a1, a2 float64 }

// peaking is the RBJ cookbook's peaking filter at f Hz raising or lowering by
// db, at OutputRate.
func peaking(f, db float64) biquad {
	a := math.Pow(10, db/40)
	w := 2 * math.Pi * f / OutputRate
	alpha := math.Sin(w) / (2 * bandQ)
	cos := math.Cos(w)
	a0 := 1 + alpha/a
	return biquad{
		b0: (1 + alpha*a) / a0,
		b1: -2 * cos / a0,
		b2: (1 - alpha*a) / a0,
		a1: -2 * cos / a0,
		a2: (1 - alpha/a) / a0,
	}
}

// at is the filter's gain at f Hz, as a factor.
func (q biquad) at(f float64) float64 {
	z := cmplx.Rect(1, -2*math.Pi*f/OutputRate) // e^-jw
	num := complex(q.b0, 0) + complex(q.b1, 0)*z + complex(q.b2, 0)*z*z
	den := 1 + complex(q.a1, 0)*z + complex(q.a2, 0)*z*z
	return cmplx.Abs(num / den)
}

// EQ is a curve made ready for the engine: its filters, and the factor the
// signal is scaled by before them so that no boost takes a steady tone past
// full scale. Build one per change of curve and hand it to Engine.SetEQ; it is
// never changed after.
type EQ struct {
	curve Curve
	bands [len(Bands)]biquad
	pre   float64
}

// NewEQ makes c's filters. A flat curve gives nil, which the engine skips.
func NewEQ(c Curve) *EQ {
	if c == (Curve{}) {
		return nil
	}
	return makeEQ(c)
}

func makeEQ(c Curve) *EQ {
	q := &EQ{curve: c}
	for i, f := range Bands {
		q.bands[i] = peaking(f, float64(min(max(c[i], -MaxGain), MaxGain)))
	}
	q.pre = 1 / max(q.peak(), 1) // lowered by the highest point, never raised
	return q
}

// flatEQ runs while a curve switched to flat drains.
var flatEQ = makeEQ(Curve{})

// Curve is the curve q was made from.
func (q *EQ) Curve() Curve {
	if q == nil {
		return Curve{}
	}
	return q.curve
}

// Headroom is how far the signal is lowered before the filters, in dB: the
// highest point of the curve's combined response, or 0 for a curve that only
// cuts.
func (q *EQ) Headroom() float64 {
	if q == nil {
		return 0
	}
	return -20 * math.Log10(q.pre)
}

// peak is the highest point of the combined response, as a factor.
func (q *EQ) peak() float64 {
	gain := func(f float64) float64 {
		g := 1.0
		for _, b := range q.bands {
			g *= b.at(f)
		}
		return g
	}
	best := 0.0
	for i := range peakPoints {
		best = max(best, gain(20*math.Pow(1000, float64(i)/(peakPoints-1))))
	}
	for _, f := range Bands {
		best = max(best, gain(f))
	}
	return best
}

// eqStage runs an EQ over the engine's output, interleaved stereo at
// OutputRate. Its filters are Direct Form I, which takes new coefficients
// without a click, and keep their state from one chunk to the next, across
// gapless hand-overs and the replay after a pause; a new source or a seek
// starts them from silence.
type eqStage struct {
	on    *EQ                        // the curve running; nil when the stage is skipped
	state [len(Bands)][2]filterState // per band, per channel
	pre   float64                    // the pre-gain as last applied
	last  [2][2]float64              // per channel, the last two samples written
	drain int                        // frames left before a flat curve is skipped
}

type filterState struct{ x1, x2, y1, y2 float64 }

// process runs want over buf, in place; nil is flat.
func (s *eqStage) process(buf []float32, want *EQ) {
	// The pre-gain moves to the new curve's across the chunk, not at once. When
	// it has to come down, it does so first, under the old filters, and the new
	// ones start on the next chunk: switched at once, they would boost before
	// the gain had fallen, and clip.
	target := -1.0
	// Flat filters with no drain are a curve still waiting for its gain to come
	// down: flat wanted before it started, they drain as a curve would.
	if want == nil && s.on != nil && (s.on != flatEQ || s.drain == 0) {
		s.on, s.drain = flatEQ, drainFrames // its pre-gain is 1: only a rise
	} else if want != nil && want != s.on {
		if s.on == nil {
			s.start()
			s.on = flatEQ
		}
		s.drain = 0
		if want.pre >= s.pre {
			s.on = want
		} else {
			target = want.pre
		}
	}
	n := len(buf) / 2
	if s.on == nil || n == 0 {
		s.keep(buf)
		return
	}
	if target < 0 {
		target = s.on.pre
	}
	// Each frame goes through the bands in turn, both channels side by side:
	// the CPU overlaps the two, and the bands of neighbouring frames.
	g, step := s.pre, (target-s.pre)/float64(n)
	for i := 0; i < 2*n; i += 2 {
		g += step
		l, r := float64(buf[i])*g, float64(buf[i+1])*g
		for b := range s.on.bands {
			q, sl, sr := &s.on.bands[b], &s.state[b][0], &s.state[b][1]
			yl := q.b0*l + q.b1*sl.x1 + q.b2*sl.x2 - q.a1*sl.y1 - q.a2*sl.y2
			yr := q.b0*r + q.b1*sr.x1 + q.b2*sr.x2 - q.a1*sr.y1 - q.a2*sr.y2
			sl.x2, sl.x1, sl.y2, sl.y1 = sl.x1, l, sl.y1, yl
			sr.x2, sr.x1, sr.y2, sr.y1 = sr.x1, r, sr.y1, yr
			l, r = yl, yr
		}
		buf[i], buf[i+1] = float32(l), float32(r)
	}
	s.pre = target
	if s.drain > 0 {
		if s.drain -= n; s.drain <= 0 {
			s.on, s.drain = nil, 0
		}
	}
	s.flush()
	s.keep(buf)
}

// flush sets state too small to hear to zero. After long digital silence the
// filters' state decays into subnormal numbers, which the CPU computes with
// far slower than normal ones.
func (s *eqStage) flush() {
	const tiny = 1e-20
	z := func(v *float64) {
		if math.Abs(*v) < tiny {
			*v = 0
		}
	}
	for b := range s.state {
		for ch := range s.state[b] {
			f := &s.state[b][ch]
			z(&f.x1)
			z(&f.x2)
			z(&f.y1)
			z(&f.y2)
		}
	}
}

// reset forgets the audio the stage has seen, for a new track or position: the
// filters start from silence, so the old sound can't ring on into the new. They
// start on want, the curve wanted now (nil skips the stage), and a drain is
// dropped. From silence the pre-gain needn't ramp: starting it at 1 would run
// the first chunk up to the full headroom too hot.
func (s *eqStage) reset(want *EQ) {
	s.state = [len(Bands)][2]filterState{}
	s.last = [2][2]float64{}
	s.on, s.drain, s.pre = want, 0, 1
	if want != nil {
		s.pre = want.pre
	}
}

// start sets every filter as though it had been running flat, from the last
// samples seen, so a curve switched on starts without a jump.
func (s *eqStage) start() {
	s.pre = 1
	for b := range s.state {
		for ch := range 2 {
			x1, x2 := s.last[ch][0], s.last[ch][1]
			s.state[b][ch] = filterState{x1: x1, x2: x2, y1: x1, y2: x2}
		}
	}
}

// keep remembers the last two samples of each channel, for start. Once a flat
// curve has drained, what it wrote is what it was given.
func (s *eqStage) keep(buf []float32) {
	n := len(buf) / 2
	if n >= 2 {
		for ch := range 2 {
			s.last[ch] = [2]float64{float64(buf[2*(n-1)+ch]), float64(buf[2*(n-2)+ch])}
		}
	} else if n == 1 {
		for ch := range 2 {
			s.last[ch] = [2]float64{float64(buf[ch]), s.last[ch][0]}
		}
	}
}
