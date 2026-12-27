package pipmix

import (
	"bytes"
	"flag"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/some-programs/pipmix/internal/pulse"
	"github.com/some-programs/pipmix/internal/pw"
	"github.com/some-programs/pipmix/internal/tui"
)

func eqSnapshot() *pw.Snapshot {
	return &pw.Snapshot{
		Connected: true,
		Nodes: []pw.Node{
			{
				ID:      10,
				Class:   pw.Sink,
				Name:    eqNodeName,
				Title:   "Equalizer Sink",
				Default: true,
				Props:   map[string]string{"node.link-group": "fc-1"},
				Channels: []pw.Channel{
					{Name: "FL", Volume: 0.65},
					{Name: "FR", Volume: 0.65},
				},
				EQBands: []pw.EQBand{
					{Name: "eq_band_1", GainKey: "eq_band_1:Gain", Freq: 40, Q: 0.707, Gain: 3.0, Min: -24, Max: 24},
					{Name: "eq_band_2", GainKey: "eq_band_2:Gain", Freq: 80, Q: 1.1, Gain: 0.0, Min: -24, Max: 24},
					{Name: "eq_band_3", GainKey: "eq_band_3:Gain", Freq: 200, Q: 1.1, Gain: -4.5, Min: -24, Max: 24},
				},
			},
			{
				ID:    11,
				Class: pw.Playback,
				Name:  "effect_output.pipmix_eq",
				Props: map[string]string{"node.link-group": "fc-1"},
				To:    []uint32{20},
			},
			{
				ID:       20,
				Class:    pw.Sink,
				Name:     "alsa_output.headphones",
				Title:    "Headphones",
				Props:    map[string]string{"object.serial": "200"},
				Channels: []pw.Channel{{Name: "FL", Volume: 1.0}, {Name: "FR", Volume: 1.0}},
			},
			{
				ID:    21,
				Class: pw.Sink,
				Name:  "alsa_output.speakers",
				Title: "Speakers",
				Props: map[string]string{"object.serial": "201"},
			},
		},
	}
}

func stubEQInstall(t *testing.T) (confPath string, restarts *int) {
	t.Helper()
	confPath = filepath.Join(t.TempDir(), "pipewire", "pipewire.conf.d", "pipmix-eq.conf")
	origPath, origRestart := eqConfigPath, restartPipeWire
	t.Cleanup(func() {
		eqConfigPath = origPath
		restartPipeWire = origRestart
	})
	eqConfigPath = func() (string, error) { return confPath, nil }
	n := 0
	restartPipeWire = func() (bool, error) {
		n++
		return true, nil
	}
	return confPath, &n
}

func TestEQInstallUninstall(t *testing.T) {
	confPath, restarts := stubEQInstall(t)
	runFlags := func(args ...string) (bool, error) {
		fs := flag.NewFlagSet("pipmix", flag.ContinueOnError)
		ef := addEQFlags(fs)
		if err := fs.Parse(args); err != nil {
			t.Fatal(err)
		}
		return ef.run(&bytes.Buffer{})
	}

	if handled, err := runFlags("-eq.install", "-eq.uninstall"); !handled || err == nil {
		t.Fatalf("both flags: handled=%v err=%v; want error", handled, err)
	}
	if handled, err := runFlags("-eq.install"); !handled || err != nil {
		t.Fatalf("-eq.install: handled=%v err=%v", handled, err)
	}
	if _, err := os.Stat(confPath); err != nil {
		t.Fatalf("config not written: %v", err)
	}
	if handled, err := runFlags("-eq.uninstall"); !handled || err != nil {
		t.Fatalf("-eq.uninstall: handled=%v err=%v", handled, err)
	}
	if _, err := os.Stat(confPath); !os.IsNotExist(err) {
		t.Fatalf("config still exists after uninstall: %v", err)
	}
	if *restarts != 2 {
		t.Errorf("restarts = %d, want 2", *restarts)
	}

	// Locked eqFlags ignores env/config overrides.
	t.Setenv("PIPMIX_EQ_INSTALL", "not-a-bool")
	fs := flag.NewFlagSet("pipmix", flag.ContinueOnError)
	ef := addEQFlags(fs)
	addFlags(fs)
	ef.lock()
	if err := parseFlags(fs, nil); err != nil {
		t.Errorf("locked eqFlags failed on env var: %v", err)
	}
}

func TestEQRoutingAndProxy(t *testing.T) {
	m := newMixer(pw.NewClient(nil), nil, nil, quitKeys(), defaultOptions())
	m.snap = eqSnapshot()
	m.setSize(90, 24)
	m.handleKey("7")

	if view := ansi.Strip(m.view()); !strings.Contains(view, "Headphones") || !strings.Contains(view, "+2.8") {
		t.Errorf("EQ view missing target or band value:\n%s", view)
	}

	// Normal tabs hide EQ sink & paired stream; Headphones proxies EQ's volume.
	defaultItems := m.items(tabDefault)
	if len(defaultItems) != 1 || defaultItems[0].id != 20 || !defaultItems[0].node.Default {
		t.Fatalf("Default tab items = %+v, want only Headphones (default)", defaultItems)
	}
	if defaultItems[0].node.Channels[0].Volume != 0.65 || m.volumeNodeID(defaultItems[0]) != 10 {
		t.Errorf("volume proxy mismatch: vol=%v nodeID=%d", defaultItems[0].node.Channels[0].Volume, m.volumeNodeID(defaultItems[0]))
	}
	if outputItems := m.items(tabOutputs); len(outputItems) != 2 || outputItems[0].id != 20 || outputItems[1].id != 21 {
		t.Fatalf("Output Devices items = %+v, want [Headphones, Speakers]", outputItems)
	}
	if pbItems := m.items(tabPlayback); len(pbItems) != 0 {
		t.Fatalf("Playback items = %+v, want none", pbItems)
	}

	// Unlinked active EQ with Automatic routing stays visible so its volume remains controllable.
	m2 := newMixer(pw.NewClient(nil), nil, nil, quitKeys(), defaultOptions())
	snap2 := eqSnapshot()
	snap2.Nodes[1].To = nil
	snap2.Nodes[1].Target = ""
	m2.snap = snap2
	if items := m2.items(tabDefault); len(items) == 0 || items[0].id != 10 {
		t.Fatalf("unlinked active EQ hidden from Default tab: %+v", items)
	}

	// Proxying onto a non-stereo sink keeps the physical sink's channel count for metering.
	m3 := newMixer(pw.NewClient(nil), nil, pulse.NewMeter(nil, 0), quitKeys(), defaultOptions())
	snap3 := eqSnapshot()
	snap3.Nodes[2].Channels = []pw.Channel{{Name: "MONO", Volume: 1.0}}
	m3.snap = snap3
	m3.setSize(90, 24)
	if targets := m3.meterTargets(); len(targets[20].Channels) != 1 || targets[20].Channels[0] != "MONO" {
		t.Fatalf("proxied mono sink meter channels = %v, want [MONO]", targets[20].Channels)
	}

	// Compact height skips curve without panicking and keeps values visible.
	m.setSize(90, 6)
	if view := ansi.Strip(m.view()); !strings.Contains(view, "+2.8") || strings.Contains(view, "●") {
		t.Errorf("compact EQ view should show values without curve:\n%s", view)
	}

	// Curve requires at least 6 levels on each side (+/-) plus 0 dB center (13 rows),
	// and transient status notices must not toggle or resize it.
	m.setSize(90, 18)
	if lay, ok := m.eqLayout(); !ok || lay.barRows != 0 {
		t.Fatalf("height 18: layout=(%+v, %v), want barRows=0", lay, ok)
	}
	if view := ansi.Strip(m.view()); strings.Contains(view, "●") || !strings.Contains(view, "200") {
		t.Errorf("height 18 should hide curve and keep freq labels:\n%s", view)
	}

	m.setSize(90, 19)
	if lay, ok := m.eqLayout(); !ok || lay.barRows != 13 {
		t.Fatalf("height 19: layout=(%+v, %v), want barRows=13", lay, ok)
	}
	m.notice = "Equalizer active"
	if lay, ok := m.eqLayout(); !ok || lay.barRows != 13 {
		t.Fatalf("height 19 with notice: layout=(%+v, %v), want barRows=13", lay, ok)
	}
	if view := ansi.Strip(m.view()); !strings.Contains(view, "●") || !strings.Contains(view, "200") || !strings.Contains(view, "Equalizer active") {
		t.Errorf("height 19 with notice should keep curve, freq labels, and notice:\n%s", view)
	}
}

func TestEQDisabled(t *testing.T) {
	o := defaultOptions()
	o.eq = false
	m := newMixer(pw.NewClient(nil), nil, nil, quitKeys(), o)
	m.snap = eqSnapshot()
	m.setSize(90, 24)

	firstLine, _, _ := strings.Cut(ansi.Strip(m.view()), "\n")
	if strings.Contains(firstLine, "EQ") {
		t.Errorf("tab bar still shows EQ: %q", firstLine)
	}
	m.handleKey("7")
	if m.tab != tabDefault {
		t.Fatalf("key 7: tab = %d, want tabDefault", m.tab)
	}
	m.handleKey("6")
	m.handleKey("tab")
	if m.tab != tabDefault {
		t.Fatalf("tab wrap from Cards: tab = %d, want tabDefault", m.tab)
	}
	if items := m.items(tabDefault); len(items) == 0 || items[0].id != 10 {
		t.Fatalf("Default tab with eq disabled = %+v, want EQ sink listed normally", items)
	}
}

func TestEQSaveConfig(t *testing.T) {
	confPath, _ := stubEQInstall(t)
	if _, _, err := installEQ(); err != nil {
		t.Fatal(err)
	}

	m := newMixer(pw.NewClient(nil), nil, nil, quitKeys(), defaultOptions())
	m.snap = eqSnapshot()
	m.setSize(80, 24)
	m.handleKey("7")

	before := eqBandTargets(m.currentEQ().EQBands, m.eqSampleRate())
	m.handleKey("k") // boost eq_band_1 target by +1.0 dB
	m.flushEQSave()

	after := eqBandTargets(m.currentEQ().EQBands, m.eqSampleRate())
	if math.Abs((after[0]-before[0])-1.0) > 0.15 {
		t.Fatalf("band 1 target after k = %.2f (was %.2f), want +1.0 dB", after[0], before[0])
	}
	data, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `name = eq_band_1 `) || !strings.Contains(string(data), `name = eq_preamp `) {
		t.Errorf("EQ config not persisted:\n%s", data)
	}

	// Selecting Speakers via the output menu persists target.object by node.name.
	m.handleKey("o")
	m.handleKey("j") // Headphones
	m.handleKey("j") // Speakers
	if cmd := m.handleKey("enter"); cmd != nil {
		cmd()
	}
	data, err = os.ReadFile(confPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `target.object = "alsa_output.speakers"`) {
		t.Errorf("target.object not persisted in config:\n%s", data)
	}

	// Reinstalling preserves existing band gains, preamp, and pinned target.object.
	if _, _, err := installEQ(); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(confPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `target.object = "alsa_output.speakers"`) || !strings.Contains(string(data), `name = eq_preamp label = mixer`) {
		t.Errorf("reinstall lost target.object or eq_preamp:\n%s", data)
	}

	// Reinstalling preserves unity preamp (e.g. when auto-gain was disabled).
	unityCfg := strings.Replace(string(data), `"Gain 1" = `, `"Gain 1" = 1.0000 # `, 1)
	if err := os.WriteFile(confPath, []byte(unityCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := installEQ(); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(confPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"Gain 1" = 1.0000`) {
		t.Errorf("reinstall clobbered existing eq_preamp:\n%s", data)
	}
}

func TestNeedsUnity(t *testing.T) {
	ch := func(vols ...float64) []pw.Channel {
		out := make([]pw.Channel, len(vols))
		for i, v := range vols {
			out[i].Volume = v
		}
		return out
	}
	tests := []struct {
		name string
		node pw.Node
		want bool
	}{
		{"unity", pw.Node{Channels: ch(1, 1)}, false},
		{"rounding noise", pw.Node{Channels: ch(1.0004, 0.9996)}, false},
		{"quiet", pw.Node{Channels: ch(0.31, 0.31)}, true},
		{"one channel off", pw.Node{Channels: ch(1, 0.5)}, true},
		{"loud", pw.Node{Channels: ch(1.2, 1.2)}, true},
		{"muted", pw.Node{Channels: ch(1, 1), Mute: true}, true},
	}
	for _, tt := range tests {
		if got := needsUnity(&tt.node); got != tt.want {
			t.Errorf("%s: needsUnity = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestEQStreamLabels(t *testing.T) {
	m := newMixer(pw.NewClient(nil), nil, nil, quitKeys(), defaultOptions())
	snap := eqSnapshot()
	snap.Nodes = append(snap.Nodes, pw.Node{
		ID:       30,
		Class:    pw.Playback,
		Title:    "mpd",
		Active:   true,
		To:       []uint32{10},
		Channels: []pw.Channel{{Name: "FL", Volume: 1.5}, {Name: "FR", Volume: 1.5}},
	})
	m.snap = snap
	m.setSize(90, 24)

	if got := m.playbackOutputs(); got != 1 {
		t.Fatalf("playbackOutputs with single stream via EQ = %d, want 1", got)
	}
	if view := ansi.Strip(m.view()); strings.Contains(view, "Equalizer Sink") {
		t.Errorf("Default tab leaked hidden Equalizer Sink label:\n%s", view)
	}

	snap.Nodes = append(snap.Nodes, pw.Node{
		ID:       31,
		Class:    pw.Playback,
		Title:    "browser",
		Active:   true,
		To:       []uint32{21},
		Channels: []pw.Channel{{Name: "FL", Volume: 1.0}, {Name: "FR", Volume: 1.0}},
	})
	if got := m.playbackOutputs(); got != 2 {
		t.Fatalf("playbackOutputs with EQ + Speakers = %d, want 2", got)
	}
	view := ansi.Strip(m.view())
	if strings.Contains(view, "Equalizer Sink") {
		t.Errorf("view leaked Equalizer Sink instead of target sink:\n%s", view)
	}
	if !strings.Contains(view, "Headphones") || !strings.Contains(view, "Speakers") {
		t.Errorf("view missing mapped target sink labels:\n%s", view)
	}
}

func TestEQPresets(t *testing.T) {
	stubEQInstall(t)
	origPresets := eqPresetsDir
	t.Cleanup(func() { eqPresetsDir = origPresets })
	presetsDir := filepath.Join(t.TempDir(), "eq-presets")
	eqPresetsDir = func() (string, error) { return presetsDir, nil }

	m := newMixer(pw.NewClient(nil), nil, nil, quitKeys(), defaultOptions())
	m.snap = eqSnapshot()
	m.setSize(90, 24)
	m.handleKey("7")

	// Save a preset via the inline prompt.
	m.handleKey("s")
	for _, k := range []string{"W", "a", "r", "m", "x", "backspace", "enter"} {
		m.handleKey(k)
	}
	if m.eqPreset != "Warm" || m.eqPresetDirty {
		t.Fatalf("after save: preset=%q dirty=%v, want Warm/false", m.eqPreset, m.eqPresetDirty)
	}
	if _, err := os.Stat(filepath.Join(presetsDir, "Warm.toml")); err != nil {
		t.Fatalf("Warm.toml not created: %v", err)
	}

	// Path-traversal preset names are rejected.
	m.handleKey("s")
	for _, k := range []string{"ctrl+u", ".", ".", "/", "b", "a", "d", "enter"} {
		if cmd := m.handleKey(k); cmd != nil {
			if msg, ok := cmd().(noticeMsg); !ok || !msg.err {
				t.Fatalf("invalid preset name notice = %#v, want error", msg)
			}
		}
	}

	// Tweaking marks dirty; loading from preset menu clears dirty.
	m.handleKey("k")
	if !m.eqPresetDirty {
		t.Fatal("expected eqPresetDirty after band adjustment")
	}
	m.handleKey("p")
	if m.menu == nil || m.menu.kind != menuEQPreset || len(m.menu.items) != 2 || m.menu.items[0].target != "" {
		t.Fatalf("preset menu = %+v", m.menu)
	}
	if cmd := m.handleKey("enter"); cmd != nil {
		cmd()
	}
	if m.eqPreset != "Warm" || m.eqPresetDirty {
		t.Fatalf("after load: preset=%q dirty=%v", m.eqPreset, m.eqPresetDirty)
	}

	// Rename preset via cursor keys (Warm -> Bass).
	m.handleKey("p")
	m.handleKey("r")
	for _, k := range []string{"ctrl+u", "B", "a", "s", "s", "enter"} {
		m.handleKey(k)
	}
	if m.eqPreset != "Bass" {
		t.Fatalf("after rename: preset=%q, want Bass", m.eqPreset)
	}

	// Renaming onto an existing preset name is rejected instead of overwriting.
	m.handleKey("s")
	for _, k := range []string{"ctrl+u", "F", "l", "a", "t", "2", "enter"} {
		m.handleKey(k)
	}
	m.handleKey("p")
	// Move cursor to "Bass" (index 1, before "Flat2" at index 2).
	m.menu.cursor = 1
	m.handleKey("r")
	for _, k := range []string{"ctrl+u", "F", "l", "a", "t", "2", "enter"} {
		if cmd := m.handleKey(k); cmd != nil {
			if msg, ok := cmd().(noticeMsg); !ok || !strings.Contains(msg.text, "already exists") {
				t.Fatalf("rename collision notice = %#v, want already exists", msg)
			}
		}
	}
	if presets, err := listEQPresets(); err != nil || len(presets) != 2 {
		t.Fatalf("presets after rejected rename = %v, %v; want 2", presets, err)
	}
	if _, err := os.Stat(filepath.Join(presetsDir, "Bass.toml")); err != nil {
		t.Fatalf("Bass.toml missing after rename: %v", err)
	}
	if _, err := os.Stat(filepath.Join(presetsDir, "Warm.toml")); !os.IsNotExist(err) {
		t.Fatalf("Warm.toml still exists after rename: %v", err)
	}
	// Reset clears active preset name.
	if cmd := m.handleKey("r"); cmd != nil {
		cmd()
	}
	if m.eqPreset != "" || m.eqPresetDirty {
		t.Fatalf("after reset: preset=%q dirty=%v, want empty/false", m.eqPreset, m.eqPresetDirty)
	}

	// Delete presets leaves only Flat (reset) and empties storage.
	m.handleKey("p")
	m.menu.cursor = 1
	m.handleKey("d")
	m.handleKey("d")
	if m.menu == nil || len(m.menu.items) != 1 || m.eqPreset != "" {
		t.Fatalf("after delete: menu=%+v preset=%q, want only Flat/empty", m.menu, m.eqPreset)
	}
	if presets, err := listEQPresets(); err != nil || len(presets) != 0 {
		t.Fatalf("presets after delete = %v, %v; want empty", presets, err)
	}
	m.menu = nil

	// Flat (reset) is marked active only when bands are actually flat.
	m.handleKey("p")
	if m.menu == nil || !m.menu.items[0].active {
		t.Errorf("Flat (reset) not marked active when bands are flat: %+v", m.menu)
	}
	m.menu = nil
	m.handleKey("k")
	m.handleKey("p")
	if m.menu == nil || m.menu.items[0].active {
		t.Errorf("Flat (reset) marked active when bands are non-flat: %+v", m.menu)
	}
	m.menu = nil

	// Clicking inside the EQ prompt keeps it open; clicking outside closes it.
	m.handleKey("s")
	b := m.eqPromptLayout()
	m.handleMouse(tui.MouseEvent{Kind: tui.MouseClick, Button: tui.MouseLeft, X: b.x + 1, Y: b.y + 1})
	if m.eqPrompt == nil {
		t.Errorf("click inside eqPrompt closed it")
	}
	m.handleMouse(tui.MouseEvent{Kind: tui.MouseClick, Button: tui.MouseLeft, X: max(b.x-1, 0), Y: b.y + b.h + 1})
	if m.eqPrompt != nil {
		t.Errorf("click outside eqPrompt did not close it")
	}
}

func TestEQMeterAndClip(t *testing.T) {
	m := newMixer(pw.NewClient(nil), nil, pulse.NewMeter(nil, 0), quitKeys(), defaultOptions())
	m.snap = eqSnapshot()
	m.setSize(90, 24)
	m.handleKey("7")

	targets := m.meterTargets()
	if _, ok := targets[20]; !ok || len(targets) != 1 {
		t.Fatalf("EQ tab meter targets = %v, want only target sink 20", targets)
	}

	// Simulate post-EQ clipping (linear peak 2.0 => +6.0 dB).
	now := time.Now()
	m.setLevels(&pulse.Snapshot{
		Averages: map[uint32][]float64{20: {1.5, 1.5}},
		Peaks:    map[uint32][]float64{20: {2.0, 2.0}},
	}, now)
	m.setLevels(&pulse.Snapshot{
		Averages: map[uint32][]float64{20: {1.5, 1.5}},
		Peaks:    map[uint32][]float64{20: {2.0, 2.0}},
	}, now.Add(fadeIn))

	view := ansi.Strip(m.view())
	if !strings.Contains(view, "Output") || !strings.Contains(view, "CLIP  +6.0 dB") {
		t.Errorf("EQ tab missing Output meter or CLIP readout:\n%s", view)
	}

	// CLIP still triggers in average-only meter mode.
	m.meterMode = modeAverage
	view = ansi.Strip(m.view())
	if !strings.Contains(view, "CLIP  +6.0 dB") {
		t.Errorf("EQ tab missing CLIP readout in modeAverage:\n%s", view)
	}

	// drawMeters must not overwrite the help screen on tabEQ.
	m.handleKey("?")
	g := tui.NewGrid(90, 24)
	m.draw(g)
	beforeHelp := ansi.Strip(g.String())
	m.drawMeters(g)
	if afterHelp := ansi.Strip(g.String()); beforeHelp != afterHelp {
		t.Errorf("drawMeters mutated help screen on tabEQ")
	}
}

func TestEQShiftAll(t *testing.T) {
	confPath, _ := stubEQInstall(t)
	if _, _, err := installEQ(); err != nil {
		t.Fatal(err)
	}
	m := newMixer(pw.NewClient(nil), nil, nil, quitKeys(), defaultOptions())
	m.snap = eqSnapshot() // gains: +3.0, 0.0, -4.5
	m.setSize(90, 24)
	m.handleKey("7")

	before := eqBandTargets(m.currentEQ().EQBands, m.eqSampleRate())

	// Shift all bands down 1 dB with ctrl+down.
	m.handleKey("ctrl+down")
	m.flushEQSave()
	after := eqBandTargets(m.currentEQ().EQBands, m.eqSampleRate())
	for i := range before {
		if math.Abs((after[i]-before[i])+1.0) > 0.15 {
			t.Errorf("band %d target after ctrl+down = %.2f (was %.2f), want -1.0 dB", i+1, after[i], before[i])
		}
	}
	if _, err := os.ReadFile(confPath); err != nil {
		t.Fatal(err)
	}
}

func TestEQ15BandCurveAndDraw(t *testing.T) {
	if len(defaultEQBands) != 15 {
		t.Fatalf("len(defaultEQBands) = %d, want 15", len(defaultEQBands))
	}
	confPath, _ := stubEQInstall(t)
	if _, _, err := installEQ(); err != nil {
		t.Fatal(err)
	}
	bands := make([]pw.EQBand, len(defaultEQBands))
	for i, b := range defaultEQBands {
		bands[i] = pw.EQBand{
			Name:    b.Name,
			GainKey: b.Name + ":Gain",
			Freq:    b.Freq,
			Q:       b.Q,
			Gain:    0,
			Min:     -24,
			Max:     24,
		}
	}
	m := newMixer(pw.NewClient(nil), nil, nil, quitKeys(), defaultOptions())
	snap := eqSnapshot()
	snap.Nodes[0].EQBands = bands
	snap.Nodes[0].HasEQPreamp = true
	m.snap = snap
	m.setSize(80, 24)
	m.handleKey("7")

	// H/L jump 3 bands at a time.
	m.handleKey("L")
	if m.eqBand != 3 {
		t.Fatalf("after L: eqBand = %d, want 3", m.eqBand)
	}
	m.handleKey("H")
	if m.eqBand != 0 {
		t.Fatalf("after H: eqBand = %d, want 0", m.eqBand)
	}

	lay, ok := m.eqLayout()
	if !ok || lay.barRows == 0 {
		t.Fatalf("15-band layout at 80x24 = (%+v, %v), want active curve", lay, ok)
	}

	// Freehand mouse drag from band 0 (+6 dB) to band 4 (+6 dB) fits curve at +6 dB across bands 0..4.
	yPlus6 := lay.yForGain(6.0)
	m.handleMouse(tui.MouseEvent{Kind: tui.MouseClick, Button: tui.MouseLeft, X: lay.bandX(0), Y: yPlus6})
	m.handleMouse(tui.MouseEvent{Kind: tui.MouseMotion, Button: tui.MouseLeft, X: lay.bandX(4), Y: yPlus6})
	m.handleMouse(tui.MouseEvent{Kind: tui.MouseRelease, Button: tui.MouseLeft, X: lay.bandX(4), Y: yPlus6})
	m.flushEQSave()

	targets := eqBandTargets(m.currentEQ().EQBands, m.eqSampleRate())
	for i := 0; i <= 4; i++ {
		if math.Abs(targets[i]-6.0) > 0.25 {
			t.Errorf("freehand drag band %d curve = %.2f dB, want ~6.0 dB", i+1, targets[i])
		}
	}

	data, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `name = eq_preamp label = mixer`) {
		t.Errorf("saved config missing eq_preamp node:\n%s", data)
	}
	if strings.Contains(string(data), `"Gain 1" = 1.0000`) {
		t.Errorf("saved config did not attenuate eq_preamp for +6 dB boost:\n%s", data)
	}

	// Drawing a flat +6 dB line across all 15 bands produces a smooth flat response.
	flat := make([]float64, len(bands))
	for i := range flat {
		flat[i] = 6.0
	}
	m.setEQTargets(m.currentEQ(), flat)
	lo, hi := eqCurveRange(m.currentEQ().EQBands, m.eqSampleRate())
	if lo < 5.5 || hi > 6.5 {
		t.Errorf("flat +6 dB curve range = [%.2f, %.2f] dB, want within [5.5, 6.5]", lo, hi)
	}

	// Curve renders cleanly at 80x24 with Braille glyphs, auto-gain readout, and endpoint freq labels.
	bands[8].Gain = 6.0 // 1 kHz
	view := ansi.Strip(m.view())
	hasBraille := false
	for _, r := range view {
		if r >= 0x2800 && r <= 0x28FF {
			hasBraille = true
			break
		}
	}
	if !hasBraille || !strings.Contains(view, "25") || !strings.Contains(view, "16k") || !strings.Contains(view, "auto-gain -") {
		t.Errorf("15-band curve view missing Braille curve, auto-gain, or frequency axis:\n%s", view)
	}

	// Pressing g toggles auto-gain off, saves unity preamp, and shows "auto-gain off".
	if cmd := m.handleKey("g"); cmd == nil {
		t.Fatal("g returned nil command")
	} else if msg, ok := cmd().(noticeMsg); !ok || msg.err || msg.text != "Auto-gain off" {
		t.Fatalf("g off notice = %#v, want Auto-gain off", msg)
	}
	view = ansi.Strip(m.view())
	if !strings.Contains(view, "auto-gain off") || strings.Contains(view, "auto-gain -") {
		t.Errorf("view after g off missing auto-gain off:\n%s", view)
	}
	data, err = os.ReadFile(confPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"Gain 1" = 1.0000`) {
		t.Errorf("saved config with auto-gain off did not reset eq_preamp to 1.0000:\n%s", data)
	}

	// Pressing g again re-enables auto-gain and restores attenuation.
	if cmd := m.handleKey("g"); cmd == nil {
		t.Fatal("second g returned nil command")
	} else if msg, ok := cmd().(noticeMsg); !ok || msg.err || msg.text != "Auto-gain on" {
		t.Fatalf("g on notice = %#v, want Auto-gain on", msg)
	}
	view = ansi.Strip(m.view())
	if !strings.Contains(view, "auto-gain -") {
		t.Errorf("view after g on missing auto-gain attenuation:\n%s", view)
	}
	data, err = os.ReadFile(confPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"Gain 1" = 1.0000`) {
		t.Errorf("saved config with auto-gain on did not attenuate eq_preamp:\n%s", data)
	}

	// Without eq_preamp on pipmix's EQ node, show the reinstall hint instead of auto-gain.
	m.snap.Nodes[0].HasEQPreamp = false
	view = ansi.Strip(m.view())
	if !strings.Contains(view, "auto-gain off (pipmix -eq.install)") || strings.Contains(view, "auto-gain -") {
		t.Errorf("missing pipmix auto-gain off hint:\n%s", view)
	}
	if cmd := m.handleKey("g"); cmd == nil {
		t.Fatal("g without preamp returned nil command")
	} else if msg, ok := cmd().(noticeMsg); !ok || !strings.Contains(msg.text, "pipmix -eq.install") {
		t.Fatalf("g without preamp notice = %#v, want reinstall hint", msg)
	}

	// On a non-pipmix EQ node without eq_preamp, show the generic no-preamp hint.
	m.snap.Nodes[0].Name = "effect_input.custom_eq"
	view = ansi.Strip(m.view())
	if !strings.Contains(view, "auto-gain off (no eq_preamp)") {
		t.Errorf("missing generic auto-gain off hint:\n%s", view)
	}

	// With auto-gain off, sendEQGains resets a stale attenuated preamp back to 1.0.
	o := defaultOptions()
	o.eqAutoGain = false
	m2 := newMixer(pw.NewClient(nil), nil, nil, quitKeys(), o)
	snap2 := eqSnapshot()
	snap2.Nodes[0].HasEQPreamp = true
	snap2.Nodes[0].EQPreamp = 0.5
	m2.snap = snap2
	m2.handleKey("7")
	m2.handleKey("k")
	if m2.snap.Nodes[0].EQPreamp != 1.0 {
		t.Errorf("EQPreamp with auto-gain off = %v, want 1.0", m2.snap.Nodes[0].EQPreamp)
	}
}
