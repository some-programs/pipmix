package pipmix

import (
	"slices"
)

type binding struct {
	keys  []string
	help  string
	mouse string
	do    func(m *mixer) command
}

type section struct {
	title    string
	bindings []binding
}

func volumeKeys(o options) section {
	return section{"Volume", []binding{
		{[]string{"l", "right", "+", "="}, "Louder by " + percentText(o.step), "click or drag on a bar", func(m *mixer) command { return m.changeVolume(m.opts.step) }},
		{[]string{"h", "left", "-"}, "Quieter by " + percentText(o.step), "", func(m *mixer) command { return m.changeVolume(-m.opts.step) }},
		{[]string{"L", "shift+right"}, "Louder by " + percentText(o.fineStep), "", func(m *mixer) command { return m.changeVolume(m.opts.fineStep) }},
		{[]string{"H", "shift+left"}, "Quieter by " + percentText(o.fineStep), "", func(m *mixer) command { return m.changeVolume(-m.opts.fineStep) }},
		{[]string{"c", "u"}, "Set volume to 100%", "middle click on a bar", (*mixer).setVolume100},
		{[]string{"m"}, "Mute or unmute", "click 🔊, or right click", (*mixer).toggleMute},
		{[]string{"space"}, "Lock or unlock the channels", "", (*mixer).toggleLock},
	}}
}

var portKey = binding{[]string{"p"}, "Choose the port", "click the port", (*mixer).openRouteMenu}

func deviceKeys() section {
	return section{"Devices", []binding{
		portKey,
		{[]string{"D"}, "Make it the default", "", (*mixer).setDefault},
	}}
}

// defaultTabDeviceKeys are deviceKeys for the Default tab, where p also
// plays or pauses a stream.
func defaultTabDeviceKeys() section {
	return section{"Devices", []binding{
		{[]string{"p"}, "Choose the port", "click the port", (*mixer).portOrPlayPause},
		{[]string{"D"}, "Make it the default", "", (*mixer).setDefault},
	}}
}

func playbackKeys() section {
	return section{"Playback", []binding{
		{[]string{"s"}, "Solo stream (mute others)", "", (*mixer).toggleSolo},
		{[]string{"p"}, "Play or pause", "click " + symPlay + " or " + symPause, (*mixer).togglePlayPause},
	}}
}

func cardKeys() section {
	return section{"Cards", []binding{
		{[]string{"P"}, "Choose the profile", "click the profile line", (*mixer).openProfileMenu},
	}}
}

func eqKeys() section {
	return section{"Equalizer", []binding{
		{[]string{"h", "left"}, "Previous band", "click or drag curve", func(m *mixer) command { m.moveEQBand(-1); return nil }},
		{[]string{"l", "right"}, "Next band", "", func(m *mixer) command { m.moveEQBand(1); return nil }},
		{[]string{"H", "shift+left"}, "Jump left 3 bands", "", func(m *mixer) command { m.moveEQBand(-3); return nil }},
		{[]string{"L", "shift+right"}, "Jump right 3 bands", "", func(m *mixer) command { m.moveEQBand(3); return nil }},
		{[]string{"k", "up", "+", "="}, "Boost by 1 dB", "drag or wheel", func(m *mixer) command { return m.changeEQGain(eqStep) }},
		{[]string{"j", "down", "-"}, "Cut by 1 dB", "", func(m *mixer) command { return m.changeEQGain(-eqStep) }},
		{[]string{"K", "shift+up"}, "Boost by 0.5 dB", "", func(m *mixer) command { return m.changeEQGain(eqFineStep) }},
		{[]string{"J", "shift+down"}, "Cut by 0.5 dB", "", func(m *mixer) command { return m.changeEQGain(-eqFineStep) }},
		{[]string{"ctrl+k", "ctrl+up"}, "Shift all bands up 1 dB", "", func(m *mixer) command { return m.shiftAllEQ(eqStep) }},
		{[]string{"ctrl+j", "ctrl+down"}, "Shift all bands down 1 dB", "", func(m *mixer) command { return m.shiftAllEQ(-eqStep) }},
		{[]string{"0", "c", "u"}, "Flatten band to 0 dB", "middle click", (*mixer).flattenEQBand},
		{[]string{"r"}, "Reset all bands to 0 dB", "", (*mixer).resetEQ},
		{[]string{"g"}, "Toggle auto-gain", "", (*mixer).toggleEQAutoGain},
		{[]string{"p"}, "Load or delete preset", "", (*mixer).openEQPresetMenu},
		{[]string{"s"}, "Save current EQ as preset", "", (*mixer).openEQSavePrompt},
		{[]string{"o"}, "Choose EQ output device", "", (*mixer).openEQOutputMenu},
		{[]string{"i"}, "Install PipeWire EQ and restart", "", (*mixer).installEQAction},
		{[]string{"["}, "Previous equalizer", "", func(m *mixer) command { m.cycleEQNode(-1); return nil }},
		{[]string{"]"}, "Next equalizer", "", func(m *mixer) command { m.cycleEQNode(1); return nil }},
	}}
}

func navigationKeys() section {
	page := func(f func(n int) int) func(m *mixer) command {
		return func(m *mixer) command {
			m.moveItems(f(m.pageItems()))
			return nil
		}
	}
	return section{"Navigation", []binding{
		{[]string{"k", "up", "ctrl+p"}, "Move up", "click", func(m *mixer) command { m.move(-1); return nil }},
		{[]string{"j", "down", "ctrl+n"}, "Move down", "", func(m *mixer) command { m.move(1); return nil }},
		{[]string{"ctrl+b", "pgup", "alt+v"}, "Page up", "", page(func(n int) int { return -n })},
		{[]string{"ctrl+f", "pgdown", "ctrl+v"}, "Page down", "", page(func(n int) int { return n })},
		{[]string{"ctrl+u"}, "Half page up", "", page(func(n int) int { return -max(n/2, 1) })},
		{[]string{"ctrl+d"}, "Half page down", "", page(func(n int) int { return max(n/2, 1) })},
		{[]string{"g", "home"}, "Go to top", "", func(m *mixer) command { m.moveItems(-1 << 30); return nil }},
		{[]string{"G", "end"}, "Go to bottom", "", func(m *mixer) command { m.moveItems(1 << 30); return nil }},
	}}
}

func (m *mixer) tabKeys() section {
	n := m.visibleTabCount()
	set := func(f func(tab) tab) func(m *mixer) command {
		return func(m *mixer) command {
			m.setTab(f(m.tab))
			return nil
		}
	}
	var bindings []binding
	for t := range n {
		key := string(rune('1' + t))
		mouse := ""
		if t == 0 {
			mouse = "click a tab"
		}
		bindings = append(bindings, binding{[]string{key}, tabNames[t], mouse, set(func(tab) tab { return t })})
	}
	bindings = append(bindings,
		binding{[]string{"tab", "t"}, "Next tab", "", set(func(t tab) tab { return (t + 1) % n })},
		binding{[]string{"shift+tab", "T"}, "Previous tab", "", set(func(t tab) tab { return (t + n - 1) % n })},
	)
	return section{"Tabs", bindings}
}

func (m *mixer) generalKeys() section {
	bindings := []binding{
		{[]string{"?"}, "Help for this tab", "", func(m *mixer) command {
			m.help, m.helpOff = true, 0
			return nil
		}},
		{[]string{"a"}, "Meters on or off", "", (*mixer).toggleMeters},
		{[]string{"A"}, "Meter always or only focused", "", (*mixer).toggleMeterAlways},
	}
	if m.opts.eq {
		bindings = append(bindings, binding{[]string{"b"}, "Toggle EQ bypass", "", (*mixer).toggleEQBypass})
	}
	return section{"General", bindings}
}

func (m *mixer) menuKeys() section {
	bindings := []binding{
		{[]string{"k", "up", "ctrl+p"}, "Move up", "wheel", func(m *mixer) command { m.moveMenu(-1); return nil }},
		{[]string{"j", "down", "ctrl+n"}, "Move down", "", func(m *mixer) command { m.moveMenu(1); return nil }},
		{[]string{"g", "home"}, "Go to top", "", func(m *mixer) command { m.moveMenu(-len(m.menu.items)); return nil }},
		{[]string{"G", "end"}, "Go to bottom", "", func(m *mixer) command { m.moveMenu(len(m.menu.items)); return nil }},
		{[]string{"enter", "space"}, "Choose", "click", (*mixer).choose},
		{[]string{"esc", "q"}, "Close", "click outside", func(m *mixer) command { m.menu = nil; return nil }},
	}
	if m.menu != nil && m.menu.kind == menuEQPreset {
		bindings = append(bindings,
			binding{[]string{"r"}, "Rename preset", "", (*mixer).openEQRenamePrompt},
			binding{[]string{"d", "backspace", "delete"}, "Delete preset", "", (*mixer).deleteMenuPreset},
		)
	}
	return section{"Menu", bindings}
}

func helpScreenKeys() section {
	return section{"Help", []binding{
		{[]string{"?", "q", "esc"}, "Close help", "", func(m *mixer) command { m.help = false; return nil }},
		{[]string{"k", "up", "ctrl+p"}, "Scroll up", "wheel", func(m *mixer) command { m.scrollHelp(-1); return nil }},
		{[]string{"j", "down", "ctrl+n"}, "Scroll down", "", func(m *mixer) command { m.scrollHelp(1); return nil }},
		{[]string{"ctrl+b", "pgup", "alt+v"}, "Page up", "", func(m *mixer) command { m.scrollHelp(-m.listHeight()); return nil }},
		{[]string{"ctrl+f", "pgdown", "ctrl+v"}, "Page down", "", func(m *mixer) command { m.scrollHelp(m.listHeight()); return nil }},
		{[]string{"g", "home"}, "Go to top", "", func(m *mixer) command { m.scrollHelp(-1 << 30); return nil }},
		{[]string{"G", "end"}, "Go to bottom", "", func(m *mixer) command { m.scrollHelp(1 << 30); return nil }},
	}}
}

// tabSections returns the keybinding sections for the current tab.
func (m *mixer) tabSections() []section {
	var own []section
	switch m.tab {
	case tabDefault:
		own = []section{volumeKeys(m.opts), defaultTabDeviceKeys(), playbackKeys()}
	case tabPlayback:
		own = []section{volumeKeys(m.opts), playbackKeys()}
	case tabOutputs, tabInputs:
		own = []section{volumeKeys(m.opts), deviceKeys()}
	case tabCards:
		own = []section{cardKeys()}
	case tabEQ:
		own = []section{eqKeys()}
	default:
		own = []section{volumeKeys(m.opts)}
	}
	general := m.generalKeys()
	general.bindings = append(general.bindings, m.quitKeys.bindings...)
	var sections []section
	if m.tab == tabEQ {
		sections = append(own, m.tabKeys(), general)
	} else {
		sections = append(own, navigationKeys(), m.tabKeys(), general)
	}
	if !m.opts.mouse {
		for _, s := range sections {
			for i := range s.bindings {
				s.bindings[i].mouse = ""
			}
		}
	}
	return sections
}

// sections returns the active keybinding sections.
func (m *mixer) sections() []section {
	switch {
	case m.menu != nil:
		return []section{m.menuKeys(), m.quitKeys}
	case m.help:
		return []section{helpScreenKeys(), m.tabKeys(), m.quitKeys}
	}
	return m.tabSections()
}

func (m *mixer) handleKey(key string) command {
	if m.eqPrompt != nil {
		return m.handleEQPromptKey(key)
	}
	for _, s := range m.sections() {
		for _, b := range s.bindings {
			if slices.Contains(b.keys, key) {
				return b.do(m)
			}
		}
	}
	return nil
}

func (m *mixer) moveMenu(delta int) {
	m.menu.cursor = max(0, min(m.menu.cursor+delta, len(m.menu.items)-1))
}
