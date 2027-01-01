package pw

import (
	"testing"
	"time"
)

func TestEQBandsParsingAndPending(t *testing.T) {
	s := newSession(nil, nil, 1)
	n := &node{
		id:    42,
		proxy: 7,
		class: Sink,
		props: map[string]string{propNodeName: "effect_input.eq6", propNodeDescription: "Equalizer Sink"},
	}
	s.nodes[n.id] = n

	// Build a ParamProps POD containing channel volumes AND SPA_PROP_params.
	var propsB builder
	propsB.object(objectProps, paramProps, func() {
		propsB.prop(propChannelVolumes)
		propsB.floatArray([]float32{1.0, 1.0})
		propsB.prop(propParams)
		propsB.structure(func() {
			propsB.string("eq_band_2:Freq")
			propsB.float(2000)
			propsB.string("eq_band_2:Q")
			propsB.float(1.0)
			propsB.string("eq_band_2:Gain")
			propsB.float(-3.0)
			propsB.string("eq_band_1:Freq")
			propsB.float(100)
			propsB.string("eq_band_1:Q")
			propsB.float(0.7)
			propsB.string("eq_band_1:Gain")
			propsB.float(4.5)
		})
	})
	propsPod, _, err := readPod(propsB.buf)
	if err != nil {
		t.Fatal(err)
	}
	s.commitProps(n, []pod{propsPod})

	now := time.Now()
	view := s.nodeView(n, now)
	if len(view.EQBands) != 2 {
		t.Fatalf("got %d EQ bands, want 2: %+v", len(view.EQBands), view.EQBands)
	}
	// Bands must be sorted by frequency ascending (100 Hz before 2000 Hz).
	if view.EQBands[0].Name != "eq_band_1" || view.EQBands[0].Freq != 100 || view.EQBands[0].Gain != 4.5 || view.EQBands[0].Min != -24 || view.EQBands[0].Max != 24 {
		t.Errorf("band 0 = %+v", view.EQBands[0])
	}
	if view.EQBands[1].Name != "eq_band_2" || view.EQBands[1].Freq != 2000 || view.EQBands[1].Gain != -3.0 || view.EQBands[1].Min != -24 || view.EQBands[1].Max != 24 {
		t.Errorf("band 1 = %+v", view.EQBands[1])
	}
	if view.HasEQPreamp {
		t.Errorf("HasEQPreamp = true without %q, want false", EQPreampKey)
	}
	n.controlParams[EQPreampKey] = 0.5
	view = s.nodeView(n, now)
	if !view.HasEQPreamp || view.EQPreamp != 0.5 {
		t.Errorf("EQPreamp = (%v, %v), want (0.5, true)", view.EQPreamp, view.HasEQPreamp)
	}

	// Pending EQ values should override server values until pendingEQUntil expires.
	n.pendingEQ = map[string]float32{"eq_band_1:Gain": 6.0, EQPreampKey: 0.25}
	n.pendingEQUntil = now.Add(time.Second)
	view = s.nodeView(n, now)
	if view.EQBands[0].Gain != 6.0 || view.EQPreamp != 0.25 {
		t.Errorf("pending band 0 gain=%v preamp=%v, want 6.0 / 0.25", view.EQBands[0].Gain, view.EQPreamp)
	}
	view = s.nodeView(n, now.Add(2*time.Second))
	if view.EQBands[0].Gain != 4.5 || view.EQPreamp != 0.5 {
		t.Errorf("expired pending band 0 gain=%v preamp=%v, want 4.5 / 0.5", view.EQBands[0].Gain, view.EQPreamp)
	}

	// Single-band Gain without Freq (e.g., an amplifier plugin) must not be treated as an EQ.
	amp := &node{
		id:            43,
		class:         Sink,
		controlParams: map[string]float32{"amp:Gain": 3.0},
		controlOrder:  []string{"amp:Gain"},
	}
	if got := s.nodeView(amp, now).EQBands; len(got) != 0 {
		t.Errorf("single Gain without Freq classified as EQ: %+v", got)
	}

	// Mixed bands with and without Freq must sort with a valid strict weak ordering:
	// frequency-bearing bands ascending first, zero-frequency bands after in original order.
	mixed := &node{
		id:    44,
		class: Sink,
		controlParams: map[string]float32{
			"b_hi:Freq": 200, "b_hi:Gain": 1,
			"b_nofreq:Gain": 2,
			"b_lo:Freq":     100, "b_lo:Gain": 3,
		},
		controlOrder: []string{"b_hi:Gain", "b_nofreq:Gain", "b_lo:Gain"},
	}
	gotMixed := s.nodeView(mixed, now).EQBands
	if len(gotMixed) != 3 || gotMixed[0].Name != "b_lo" || gotMixed[1].Name != "b_hi" || gotMixed[2].Name != "b_nofreq" {
		t.Errorf("mixed Freq sort = %+v, want [b_lo, b_hi, b_nofreq]", gotMixed)
	}
}

func TestMetadataTargetObject(t *testing.T) {
	s := newSession(nil, nil, 1)
	n := &node{id: 55, class: Playback, props: map[string]string{propNodeName: "effect_output.pipmix_eq"}}
	s.nodes[n.id] = n

	sendMeta := func(subject uint32, key, val string) {
		var b builder
		b.structure(func() {
			b.int(int32(subject))
			b.string(key)
			b.string("")
			b.string(val)
		})
		p, _, err := readPod(b.buf)
		if err != nil {
			t.Fatal(err)
		}
		f, err := p.fields()
		if err != nil {
			t.Fatal(err)
		}
		if err := s.metadataEvent(s.meta, metadataEventProperty, f); err != nil {
			t.Fatal(err)
		}
	}

	sendMeta(55, keyTargetObject, "alsa_output.usb")
	if got := s.nodeView(n, time.Now()).Target; got != "alsa_output.usb" {
		t.Fatalf("Target = %q, want alsa_output.usb", got)
	}

	sendMeta(55, keyTargetObject, "")
	if got := s.nodeView(n, time.Now()).Target; got != "" {
		t.Fatalf("cleared Target = %q, want empty", got)
	}
}

func TestSettingsMetadataSampleRate(t *testing.T) {
	s := newSession(nil, nil, 1)
	s.settingsMeta = &proxy{id: 9, kind: kindMetadata}

	send := func(key, val string) {
		var b builder
		b.structure(func() {
			b.int(0)
			b.string(key)
			b.string("")
			b.string(val)
		})
		p, _, err := readPod(b.buf)
		if err != nil {
			t.Fatal(err)
		}
		f, err := p.fields()
		if err != nil {
			t.Fatal(err)
		}
		if err := s.metadataEvent(s.settingsMeta, metadataEventProperty, f); err != nil {
			t.Fatal(err)
		}
	}

	send(keyClockRate, "48000")
	if got := s.snapshot(time.Now()).SampleRate; got != 48000 {
		t.Fatalf("SampleRate = %d, want 48000", got)
	}
	send(keyClockForceRate, "96000")
	if got := s.snapshot(time.Now()).SampleRate; got != 96000 {
		t.Fatalf("forced SampleRate = %d, want 96000", got)
	}
	send(keyClockForceRate, "0")
	if got := s.snapshot(time.Now()).SampleRate; got != 48000 {
		t.Fatalf("unforced SampleRate = %d, want 48000", got)
	}
}
