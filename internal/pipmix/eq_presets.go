package pipmix

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/pelletier/go-toml/v2"

	"github.com/some-programs/pipmix/internal/tui"
)

type eqPresets map[string]map[string]float64

type eqPresetsFile struct {
	Presets eqPresets `toml:"presets"`
}

type eqPrompt struct {
	runes  []rune
	pos    int    // cursor index in runes
	rename string // non-empty when renaming an existing preset
}

func newEQPrompt(initial, rename string) *eqPrompt {
	r := []rune(initial)
	return &eqPrompt{runes: r, pos: len(r), rename: rename}
}

// eqPresetsPath returns the path to pipmix's saved EQ presets file.
var eqPresetsPath = func() (string, error) {
	dir, err := stateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "pipmix", "eq-presets.toml"), nil
}

func loadEQPresets() (eqPresets, error) {
	path, err := eqPresetsPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return make(eqPresets), nil
		}
		return nil, err
	}
	var f eqPresetsFile
	if err := toml.Unmarshal(data, &f); err != nil {
		return nil, err
	}
	if f.Presets == nil {
		f.Presets = make(eqPresets)
	}
	return f.Presets, nil
}

func saveEQPresets(presets eqPresets) error {
	path, err := eqPresetsPath()
	if err != nil {
		return err
	}
	data, err := toml.Marshal(eqPresetsFile{Presets: presets})
	if err != nil {
		return err
	}
	return writeFileAtomic(path, data)
}

func (m *mixer) openEQPresetMenu() command {
	n := m.currentEQ()
	if n == nil || len(n.EQBands) == 0 {
		return notify("No PipeWire equalizer found")
	}
	presets, err := loadEQPresets()
	if err != nil {
		return notifyErr("Presets", err)
	}
	mn := &menu{kind: menuEQPreset, target: n.ID, title: "EQ Presets (r: rename, d: delete)"}
	mn.items = append(mn.items, menuItem{label: "Flat (reset)", target: "", active: m.eqPreset == ""})
	for _, name := range slices.Sorted(maps.Keys(presets)) {
		active := name == m.eqPreset && !m.eqPresetDirty
		if name == m.eqPreset {
			mn.cursor = len(mn.items)
		}
		mn.items = append(mn.items, menuItem{label: name, target: name, active: active})
	}
	m.menu = mn
	return nil
}

func (m *mixer) applyEQPreset(name string) command {
	if name == "" {
		m.eqPreset = ""
		m.eqPresetDirty = false
		return m.resetEQ()
	}
	n := m.currentEQ()
	if n == nil || len(n.EQBands) == 0 {
		return nil
	}
	presets, err := loadEQPresets()
	if err != nil {
		return notifyErr("Load preset", err)
	}
	saved, ok := presets[name]
	if !ok {
		return notify("Preset not found: " + name)
	}
	m.eqPreset = name
	m.eqPresetDirty = false
	return m.applyEQGains(n, saved, "Loaded preset "+name)
}

func (m *mixer) deleteMenuPreset() command {
	mn := m.menu
	if mn == nil || mn.kind != menuEQPreset || len(mn.items) == 0 {
		return nil
	}
	name := mn.items[mn.cursor].target
	if name == "" {
		return notify("Flat (reset) cannot be deleted")
	}
	presets, err := loadEQPresets()
	if err != nil {
		return notifyErr("Delete preset", err)
	}
	delete(presets, name)
	if err := saveEQPresets(presets); err != nil {
		return notifyErr("Delete preset", err)
	}
	if m.eqPreset == name {
		m.eqPreset = ""
		m.eqPresetDirty = false
	}
	mn.items = slices.Delete(mn.items, mn.cursor, mn.cursor+1)
	if len(mn.items) == 0 {
		m.menu = nil
	} else {
		mn.cursor = min(mn.cursor, len(mn.items)-1)
	}
	return notify("Deleted preset " + name)
}

func (m *mixer) openEQSavePrompt() command {
	n := m.currentEQ()
	if n == nil || len(n.EQBands) == 0 {
		return notify("No PipeWire equalizer found")
	}
	m.eqPrompt = newEQPrompt(m.eqPreset, "")
	return nil
}

func (m *mixer) openEQRenamePrompt() command {
	mn := m.menu
	if mn == nil || mn.kind != menuEQPreset || len(mn.items) == 0 {
		return nil
	}
	name := mn.items[mn.cursor].target
	if name == "" {
		return notify("Flat (reset) cannot be renamed")
	}
	m.menu = nil
	m.eqPrompt = newEQPrompt(name, name)
	return nil
}

func (m *mixer) handleEQPromptKey(key string) command {
	p := m.eqPrompt
	switch key {
	case "esc", "ctrl+c":
		m.eqPrompt = nil
		return nil
	case "enter":
		name := strings.TrimSpace(string(p.runes))
		oldName := p.rename
		m.eqPrompt = nil
		if name == "" {
			return nil
		}
		if oldName != "" {
			return m.renameEQPreset(oldName, name)
		}
		return m.saveCurrentEQPreset(name)
	case "left", "ctrl+b":
		p.pos = max(0, p.pos-1)
	case "right", "ctrl+f":
		p.pos = min(len(p.runes), p.pos+1)
	case "home", "ctrl+a":
		p.pos = 0
	case "end", "ctrl+e":
		p.pos = len(p.runes)
	case "backspace", "ctrl+h":
		if p.pos > 0 {
			p.runes = slices.Delete(p.runes, p.pos-1, p.pos)
			p.pos--
		}
	case "delete", "ctrl+d":
		if p.pos < len(p.runes) {
			p.runes = slices.Delete(p.runes, p.pos, p.pos+1)
		}
	case "ctrl+u":
		p.runes = p.runes[p.pos:]
		p.pos = 0
	case "ctrl+k":
		p.runes = p.runes[:p.pos]
	default:
		if key == "space" {
			key = " "
		}
		if r, size := utf8.DecodeRuneInString(key); size == len(key) && r != utf8.RuneError {
			p.runes = slices.Insert(p.runes, p.pos, r)
			p.pos++
		}
	}
	return nil
}

func (m *mixer) renameEQPreset(oldName, newName string) command {
	if oldName == newName {
		return nil
	}
	presets, err := loadEQPresets()
	if err != nil {
		return notifyErr("Rename preset", err)
	}
	gains, ok := presets[oldName]
	if !ok {
		return notify("Preset not found: " + oldName)
	}
	delete(presets, oldName)
	presets[newName] = gains
	if err := saveEQPresets(presets); err != nil {
		return notifyErr("Rename preset", err)
	}
	if m.eqPreset == oldName {
		m.eqPreset = newName
	}
	return notify("Renamed preset " + oldName + " to " + newName)
}

func (m *mixer) saveCurrentEQPreset(name string) command {
	n := m.currentEQ()
	if n == nil || len(n.EQBands) == 0 {
		return notify("No PipeWire equalizer found")
	}
	presets, err := loadEQPresets()
	if err != nil {
		return notifyErr("Save preset", err)
	}
	gains := make(map[string]float64, len(n.EQBands))
	for _, b := range n.EQBands {
		gains[b.Name] = b.Gain
	}
	presets[name] = gains
	if err := saveEQPresets(presets); err != nil {
		return notifyErr("Save preset", err)
	}
	m.eqPreset = name
	m.eqPresetDirty = false
	return notify("Saved preset " + name)
}

func (m *mixer) drawEQPrompt(g *tui.Grid) {
	p := m.eqPrompt
	if p == nil {
		return
	}
	title := "Save EQ preset (Enter: save, Esc: cancel)"
	if p.rename != "" {
		title = "Rename EQ preset (Enter: rename, Esc: cancel)"
	}
	before := string(p.runes[:p.pos])
	cursor := " "
	after := ""
	if p.pos < len(p.runes) {
		cursor = string(p.runes[p.pos])
		after = string(p.runes[p.pos+1:])
	}
	inputW := 2 + ansi.StringWidth(before) + ansi.StringWidth(cursor) + ansi.StringWidth(after)
	inner := max(ansi.StringWidth(title), inputW, 32)
	inner = max(min(inner, m.width-4), 1)
	w, h := inner+4, 4
	x := max((m.width-w)/2, 0)
	y := listTop + max(m.listHeight()-h, 0)/2

	drawModalFrame(g, x, y, w, h, title)
	pen := g.Pen(x, y+2, x+w)
	pen.Text("│ ", plain)
	in := g.Pen(x+2, y+2, x+2+inner)
	in.Text("> ", dimStyle)
	in.Text(before, focusStyle)
	in.Text(cursor, menuCursorStyle)
	in.Text(after, focusStyle)
	in.Pad(plain)
	pen.Join(in)
	pen.Text(" │", plain)
}
