package pw

import (
	"math"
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

	// Build a PropInfo POD with a custom gain range for eq_band_1.
	var infoB builder
	infoB.object(objectParamPropInfo, paramPropInfo, func() {
		infoB.prop(propInfoName)
		infoB.string("eq_band_1:Gain")
		infoB.prop(propInfoType)
		start := infoB.begin(typeChoice)
		infoB.u32(2) // SPA_CHOICE_Range
		infoB.u32(0)
		infoB.header(4, typeFloat)
		infoB.u32(math.Float32bits(0))
		infoB.u32(math.Float32bits(-18))
		infoB.u32(math.Float32bits(18))
		infoB.pad()
		infoB.end(start)
	})
	infoPod, _, err := readPod(infoB.buf)
	if err != nil {
		t.Fatal(err)
	}
	s.commitPropInfo(n, []pod{infoPod})

	now := time.Now()
	view := s.nodeView(n, now)
	if len(view.EQBands) != 2 {
		t.Fatalf("got %d EQ bands, want 2: %+v", len(view.EQBands), view.EQBands)
	}
	// Bands must be sorted by frequency ascending (100 Hz before 2000 Hz).
	if view.EQBands[0].Name != "eq_band_1" || view.EQBands[0].Freq != 100 || view.EQBands[0].Gain != 4.5 || view.EQBands[0].Min != -18 || view.EQBands[0].Max != 18 {
		t.Errorf("band 0 = %+v", view.EQBands[0])
	}
	if view.EQBands[1].Name != "eq_band_2" || view.EQBands[1].Freq != 2000 || view.EQBands[1].Gain != -3.0 || view.EQBands[1].Min != -24 || view.EQBands[1].Max != 24 {
		t.Errorf("band 1 = %+v", view.EQBands[1])
	}
	if view.HasEQPreamp {
		t.Errorf("HasEQPreamp = true without %q, want false", EQPreampKey)
	}
	n.controlParams[EQPreampKey] = 0.5
	if !s.nodeView(n, now).HasEQPreamp {
		t.Errorf("HasEQPreamp = false with %q, want true", EQPreampKey)
	}

	// Pending EQ values should override server values until pendingEQUntil expires.
	n.pendingEQ = map[string]float32{"eq_band_1:Gain": 6.0}
	n.pendingEQUntil = now.Add(time.Second)
	view = s.nodeView(n, now)
	if view.EQBands[0].Gain != 6.0 {
		t.Errorf("pending band 0 gain = %v, want 6.0", view.EQBands[0].Gain)
	}
	view = s.nodeView(n, now.Add(2*time.Second))
	if view.EQBands[0].Gain != 4.5 {
		t.Errorf("expired pending band 0 gain = %v, want 4.5", view.EQBands[0].Gain)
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
