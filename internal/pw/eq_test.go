package pw

import (
	"testing"
	"time"
)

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
		if err := s.metadataEvent(metadataEventProperty, f); err != nil {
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
