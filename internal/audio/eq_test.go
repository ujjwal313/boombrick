package audio

import (
	"math"
	"testing"
	"time"
)

// sine fills n frames of a sine at f Hz and amplitude a, both channels, from
// frame start.
func sine(f, a float64, start, n int) []float32 {
	buf := make([]float32, 2*n)
	for i := range n {
		v := float32(a * math.Sin(2*math.Pi*f*float64(start+i)/OutputRate))
		buf[2*i], buf[2*i+1] = v, v
	}
	return buf
}

// loudest is the largest absolute sample in buf.
func loudest(buf []float32) float64 {
	m := 0.0
	for _, v := range buf {
		m = max(m, math.Abs(float64(v)))
	}
	return m
}

// steepest is the largest change from one frame to the next, left channel.
func steepest(buf []float32) float64 {
	m := 0.0
	for i := 2; i < len(buf); i += 2 {
		m = max(m, math.Abs(float64(buf[i]-buf[i-2])))
	}
	return m
}

// run passes a sine through s in chunks of 1024 frames, the curve want for
// each chunk in turn, and returns what came out.
func run(s *eqStage, f, a float64, want ...*EQ) []float32 {
	var out []float32
	for c, q := range want {
		buf := sine(f, a, c*chunk, chunk)
		s.process(buf, q)
		out = append(out, buf...)
	}
	return out
}

func repeat(q *EQ, n int) []*EQ {
	qs := make([]*EQ, n)
	for i := range qs {
		qs[i] = q
	}
	return qs
}

func db(f float64) float64 { return 20 * math.Log10(f) }

func TestABandRaisesItsCentre(t *testing.T) {
	for _, f := range Bands {
		if got := db(peaking(f, 6).at(f)); math.Abs(got-6) > 0.01 {
			t.Errorf("%g Hz at +6 dB: %.3f dB at its centre", f, got)
		}
		if got := db(peaking(f, 0).at(f * 3)); math.Abs(got) > 1e-9 {
			t.Errorf("%g Hz at 0 dB: %.3f dB", f, got)
		}
	}
	// Two octaves away a band has fallen to well under half its gain in dB.
	if got := db(peaking(1000, 12).at(4000)); got > 3 {
		t.Errorf("1 kHz at +12 dB gives %.2f dB two octaves up", got)
	}
}

func TestAFlatCurveIsSkipped(t *testing.T) {
	if q := NewEQ(Curve{}); q != nil {
		t.Fatal("a flat curve made filters")
	}
	var s eqStage
	buf := sine(1000, 0.5, 0, chunk)
	want := append([]float32(nil), buf...)
	s.process(buf, nil)
	for i := range buf {
		if buf[i] != want[i] {
			t.Fatalf("flat changed sample %d: %v, want %v", i, buf[i], want[i])
		}
	}
}

func TestHeadroomIsTheCurvesHighestPoint(t *testing.T) {
	one := NewEQ(Curve{5: 6}) // +6 dB at 1 kHz alone
	if got := one.Headroom(); math.Abs(got-6) > 0.05 {
		t.Errorf("+6 at 1 kHz: headroom %.3f dB, want 6", got)
	}
	// Neighbours overlap: two bands at +6 rise above 6 between them.
	two := NewEQ(Curve{4: 6, 5: 6})
	if got := two.Headroom(); got <= 6.5 {
		t.Errorf("+6 at 500 Hz and 1 kHz: headroom %.3f dB, want more than 6.5", got)
	}
	if got := NewEQ(Curve{-6, -6, -6, -6, -6, -6, -6, -6, -6, -6}).Headroom(); got != 0 {
		t.Errorf("a curve that only cuts: headroom %.3f dB, want 0", got)
	}
	if got := NewEQ(Curve{3: 40}).Curve()[3]; got != 40 {
		t.Errorf("Curve gave %d, want the curve as given", got)
	}
	if got := NewEQ(Curve{3: 40}).Headroom(); got > MaxGain+0.1 {
		t.Errorf("a band past the limit: headroom %.2f dB, want at most %d", got, MaxGain)
	}
}

// A boost is heard as a boost against the rest of the spectrum, while the
// loudest it can make anything stays at the level that went in.
func TestABoostedBandAgainstTheRest(t *testing.T) {
	q := NewEQ(Curve{5: 6})
	in := func(f float64) float64 {
		var s eqStage
		out := run(&s, f, 0.25, repeat(q, 20)...)
		return loudest(out[len(out)/2:]) // settled
	}
	// 12 kHz, four samples a cycle, is sampled at its peaks.
	centre, far := in(1000), in(12000)
	if got := db(centre / far); math.Abs(got-6) > 0.2 {
		t.Errorf("1 kHz against 12 kHz: %.2f dB, want 6", got)
	}
	if math.Abs(centre-0.25) > 0.005 {
		t.Errorf("1 kHz came out at %.4f, want the 0.25 that went in", centre)
	}
}

func TestBoostsDontClip(t *testing.T) {
	for name, c := range map[string]Curve{
		"bass":    {6, 5, 4, 2, 0, 0, 0, 0, 0, 0},
		"all up":  {12, 12, 12, 12, 12, 12, 12, 12, 12, 12},
		"zig-zag": {12, -12, 12, -12, 12, -12, 12, -12, 12, -12},
	} {
		q := NewEQ(c)
		for _, f := range append(Bands[:], 40, 90, 700, 3000, 11000) {
			var s eqStage
			out := run(&s, f, 1, repeat(q, 30)...)
			if got := loudest(out[len(out)/2:]); got > 1.001 {
				t.Errorf("%s, a full-scale sine at %g Hz came out at %.4f", name, f, got)
			}
		}
	}
}

// Switching a curve on, to another and off again changes the sound without a
// jump: no step between frames beyond what the louder sine has anyway.
func TestSwitchingDoesntClick(t *testing.T) {
	bass := NewEQ(Curve{6, 5, 4, 2, 0, 0, 0, 0, 0, 0})
	treble := NewEQ(Curve{0, 0, 0, 0, 0, 0, 2, 4, 5, 6})
	var s eqStage
	seq := append(repeat(nil, 4), repeat(bass, 8)...)
	seq = append(seq, repeat(treble, 8)...)
	seq = append(seq, repeat(nil, 30)...)
	seq = append(seq, repeat(bass, 4)...)
	// Bass back to flat is the drain's case: the lowest band is still ringing.
	seq = append(seq, repeat(nil, 30)...)
	out := run(&s, 100, 0.5, seq...)
	// A 100 Hz sine at 0.5 moves at most 0.0065 a frame; doubled by a boost,
	// still well under a click.
	if got := steepest(out); got > 0.02 {
		t.Errorf("largest step between frames %.4f, want under 0.02", got)
	}
	if s.on != nil {
		t.Fatal("the last drain didn't end")
	}
}

// both is a full-scale sum of a 50 Hz and a 9 kHz sine, peaking at 1, for n
// frames from frame start.
func both(start, n int) []float32 {
	a, b := sine(50, 0.5, start, n), sine(9000, 0.5, start, n)
	for i := range a {
		a[i] += b[i]
	}
	return a
}

// A curve that needs more headroom than the last must not boost before the
// gain has come down, and a seek must not start the first chunk too hot.
func TestSwitchingNeverClips(t *testing.T) {
	bass := NewEQ(Curve{6, 5, 4, 2, 0, 0, 0, 0, 0, 0})
	rock := NewEQ(Curve{4, 3, 2, 0, -1, -1, 1, 2, 3, 4})
	treble := NewEQ(Curve{0, 0, 0, 0, 0, 0, 2, 4, 5, 6})
	loud := NewEQ(Curve{5, 4, 2, 0, -1, -1, 0, 2, 4, 5})
	// feed runs both through s from chunk c on, one want per chunk, and
	// returns the loudest sample out.
	feed := func(s *eqStage, c int, want ...*EQ) float64 {
		top := 0.0
		for i, q := range want {
			buf := both((c+i)*chunk, chunk)
			s.process(buf, q)
			top = max(top, loudest(buf))
		}
		return top
	}
	const limit = 1.02 // float32 and the filters' ripple, not a clip

	var s eqStage
	seq := []*EQ{nil, bass, treble, loud, nil, loud, bass}
	if got := feed(&s, 0, seq...); got > limit {
		t.Errorf("presets in turn: loudest %.3f, want at most %.2f", got, limit)
	} else {
		t.Logf("presets in turn: loudest %.3f", got)
	}

	s = eqStage{}
	feed(&s, 0, repeat(bass, 10)...)
	if got := feed(&s, 10, repeat(nil, drainFrames/chunk+4)...); got > limit {
		t.Errorf("bass to flat: loudest %.3f, want at most %.2f", got, limit)
	} else {
		t.Logf("bass to flat: loudest %.3f", got)
	}
	if s.on != nil {
		t.Error("the drain didn't end")
	}

	for name, q := range map[string]*EQ{"bass": bass, "rock": rock, "loudness": loud} {
		s = eqStage{}
		feed(&s, 0, repeat(q, 10)...)
		s.reset(q)
		if got := feed(&s, 10, repeat(q, 4)...); got > limit {
			t.Errorf("seek under %s: loudest %.3f, want at most %.2f", name, got, limit)
		} else {
			t.Logf("seek under %s: loudest %.3f", name, got)
		}
	}
}

func TestAFlatCurveDrainsThenIsSkipped(t *testing.T) {
	var s eqStage
	run(&s, 100, 0.5, repeat(NewEQ(Curve{9, 9}), 4)...)
	run(&s, 100, 0.5, nil)
	if s.on != flatEQ {
		t.Fatal("switched to flat, the filters stopped at once")
	}
	run(&s, 100, 0.5, repeat(nil, drainFrames/chunk+1)...)
	if s.on != nil {
		t.Fatal("after draining the stage still runs")
	}
}

// Two presses inside a chunk: a boosting curve wanted for one chunk only waits
// behind flat filters for its gain, and those must drain, not run on.
func TestACurveWantedForOneChunkStillDrains(t *testing.T) {
	var s eqStage
	run(&s, 100, 0.5, nil, NewEQ(Curve{6, 5, 4, 2}))
	run(&s, 100, 0.5, repeat(nil, drainFrames/chunk+1)...)
	if s.on != nil {
		t.Fatal("flat wanted again, the stage still runs")
	}
}

func TestTheEngineRunsTheCurve(t *testing.T) {
	out := &tape{}
	e := NewEngine(out, nil)
	defer e.Close()
	e.Play(&level{n: 10 * OutputRate, v: 0.5})
	eventually(t, "playback", func() bool { return len(out.samples()) > 0 })
	// A peaking filter passes a steady level as it is, so what reaches the
	// output is the level lowered by the curve's headroom.
	q := NewEQ(Curve{6, 5, 4, 2, 0, 0, 0, 0, 0, 0})
	e.SetEQ(q)
	want := pcm16(float32(0.5 * q.pre))
	eventually(t, "the curve", func() bool {
		pcm := out.samples()
		return len(pcm) > 0 && math.Abs(float64(pcm[len(pcm)-2]-want)) <= 2
	})
	e.SetEQ(nil)
	eventually(t, "flat again", func() bool {
		pcm := out.samples()
		return len(pcm) > 0 && pcm[len(pcm)-2] == full
	})
}

// BenchmarkEQ runs a curve over one chunk of output per op; %core is the share
// of one core the stage takes to keep up.
func BenchmarkEQ(b *testing.B) {
	q := NewEQ(Curve{4, 3, 2, 0, -1, -1, 1, 2, 3, 4})
	buf := sine(440, 0.5, 0, chunk)
	var s eqStage
	b.ResetTimer()
	start := time.Now()
	for range b.N {
		s.process(buf, q)
	}
	perChunk := time.Since(start) / time.Duration(b.N)
	b.ReportMetric(100*perChunk.Seconds()*OutputRate/chunk, "%core")
}

// music is two low sines, 45 and 90 Hz, as a stand-in for bass-heavy input.
func music(start, n int) []float32 {
	a, b := sine(45, 0.4, start, n), sine(90, 0.4, start, n)
	for i := range a {
		a[i] += b[i]
	}
	return a
}

func TestResetStopsTheOldSoundRingingOn(t *testing.T) {
	q := NewEQ(Curve{6, 12, 4, 2, 0, 0, 0, 0, 0, 0})
	var s eqStage
	for c := range 20 {
		s.process(music(c*chunk, chunk), q)
	}
	s.reset(q)
	for c := range 8 {
		buf := make([]float32, 2*chunk)
		s.process(buf, q)
		if got := loudest(buf); got != 0 {
			t.Fatalf("chunk %d after reset: loudest %g, want silence", c, got)
		}
	}
	// A drain in progress is ended, too: the curve wanted starts afresh.
	for c := range 20 {
		s.process(music(c*chunk, chunk), q)
	}
	s.process(make([]float32, 2*chunk), nil)
	if s.on != flatEQ || s.drain == 0 {
		t.Fatalf("switched to flat: on %p, drain %d; want a drain under way", s.on, s.drain)
	}
	s.reset(q)
	if s.on != q || s.drain != 0 {
		t.Fatalf("after the reset: on %p, drain %d; want the curve, no drain", s.on, s.drain)
	}
}

// A curve chosen while nothing played, as at launch or after a hand-over,
// starts at its own pre-gain with the next source, not ramping down from full
// level through its first chunk.
func TestACurveStartsAtItsOwnGainAfterAReset(t *testing.T) {
	q := NewEQ(Curve{6, 5, 4, 2})
	var s eqStage
	s.reset(q)
	buf := sine(1000, 0.5, 0, chunk) // Bass barely touches 1 kHz
	s.process(buf, q)
	if got, want := loudest(buf), 0.5*q.pre; got > 1.3*want {
		t.Fatalf("first chunk after a reset: loudest %.3f, want about %.3f", got, want)
	}
}

func TestLongSilenceLeavesNoSubnormalState(t *testing.T) {
	q := NewEQ(Curve{6, 12, 4, 2, 0, 0, 0, 0, 0, 0})
	var s eqStage
	for c := range 20 {
		s.process(music(c*chunk, chunk), q)
	}
	silence := make([]float32, 2*chunk)
	for range 15 * OutputRate / chunk {
		s.process(silence, q)
	}
	for b := range s.state {
		for ch, f := range s.state[b] {
			if f != (filterState{}) {
				t.Fatalf("band %d channel %d still holds %+v after silence", b, ch, f)
			}
		}
	}
}
