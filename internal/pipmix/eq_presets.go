package pipmix

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/pelletier/go-toml/v2"

	"github.com/some-programs/pipmix/internal/tui"
)

var errInvalidPresetName = errors.New("invalid preset name")

type eqPrompt struct {
	runes  []rune
	pos    int    // cursor index in runes
	rename string // non-empty when renaming an existing preset
}

type eqPromptBox struct {
	title, before, cursor, after string
	inner, x, y, w, h            int
}

func newEQPrompt(initial, rename string) *eqPrompt {
	r := []rune(initial)
	return &eqPrompt{runes: r, pos: len(r), rename: rename}
}

// eqPresetsDir returns the directory storing pipmix's saved EQ preset files.
var eqPresetsDir = func() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "pipmix", "eq-presets"), nil
}

func eqPresetFile(name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return "", errInvalidPresetName
	}
	dir, err := eqPresetsDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name+".toml"), nil
}

func listEQPresets() ([]string, error) {
	dir, err := eqPresetsDir()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if name, ok := strings.CutSuffix(e.Name(), ".toml"); ok && name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

func loadEQPreset(name string) (map[string]float64, error) {
	path, err := eqPresetFile(name)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var gains map[string]float64
	if err := toml.Unmarshal(data, &gains); err != nil {
		return nil, err
	}
	if gains == nil {
		gains = make(map[string]float64)
	}
	return gains, nil
}

func saveEQPreset(name string, gains map[string]float64) error {
	path, err := eqPresetFile(name)
	if err != nil {
		return err
	}
	data, err := toml.Marshal(gains)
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
	names, err := listEQPresets()
	if err != nil {
		return notifyErr("Presets", err)
	}
	mn := &menu{kind: menuEQPreset, target: n.ID, title: "EQ Presets (r: rename, d: delete)"}
	mn.items = append(mn.items, menuItem{label: "Flat (reset)", target: "", active: m.eqPreset == "" && isEQFlat(n.EQBands)})
	for _, name := range names {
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
		return m.resetEQ()
	}
	n := m.currentEQ()
	if n == nil || len(n.EQBands) == 0 {
		return nil
	}
	saved, err := loadEQPreset(name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return notify("Preset not found: " + name)
		}
		return notifyErr("Load preset", err)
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
	path, err := eqPresetFile(name)
	if err != nil {
		return notifyErr("Delete preset", err)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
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
	case "left":
		p.pos = max(0, p.pos-1)
	case "right":
		p.pos = min(len(p.runes), p.pos+1)
	case "home":
		p.pos = 0
	case "end":
		p.pos = len(p.runes)
	case "backspace":
		if p.pos > 0 {
			p.runes = slices.Delete(p.runes, p.pos-1, p.pos)
			p.pos--
		}
	case "delete":
		if p.pos < len(p.runes) {
			p.runes = slices.Delete(p.runes, p.pos, p.pos+1)
		}
	case "ctrl+u":
		p.runes = p.runes[p.pos:]
		p.pos = 0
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
	oldPath, err := eqPresetFile(oldName)
	if err != nil {
		return notifyErr("Rename preset", err)
	}
	newPath, err := eqPresetFile(newName)
	if err != nil {
		return notifyErr("Rename preset", err)
	}
	if _, err := os.Stat(newPath); err == nil {
		return notify("Preset already exists: " + newName)
	} else if !errors.Is(err, os.ErrNotExist) {
		return notifyErr("Rename preset", err)
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return notify("Preset not found: " + oldName)
		}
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
	gains := make(map[string]float64, len(n.EQBands))
	for _, b := range n.EQBands {
		gains[b.Name] = b.Gain
	}
	if err := saveEQPreset(name, gains); err != nil {
		return notifyErr("Save preset", err)
	}
	m.eqPreset = name
	m.eqPresetDirty = false
	return notify("Saved preset " + name)
}

func (m *mixer) eqPromptLayout() eqPromptBox {
	p := m.eqPrompt
	b := eqPromptBox{
		title:  "Save EQ preset (Enter: save, Esc: cancel)",
		before: string(p.runes[:p.pos]),
		cursor: " ",
	}
	if p.rename != "" {
		b.title = "Rename EQ preset (Enter: rename, Esc: cancel)"
	}
	if p.pos < len(p.runes) {
		b.cursor = string(p.runes[p.pos])
		b.after = string(p.runes[p.pos+1:])
	}
	inputW := 2 + ansi.StringWidth(b.before) + ansi.StringWidth(b.cursor) + ansi.StringWidth(b.after)
	b.inner = max(ansi.StringWidth(b.title), inputW, 32)
	b.inner = max(min(b.inner, m.width-4), 1)
	// Keep the cursor visible when the input is wider than the modal.
	if avail := b.inner - 2 - ansi.StringWidth(b.cursor); avail >= 0 && ansi.StringWidth(b.before) > avail {
		r := p.runes[:p.pos]
		start, cwTotal := len(r), 0
		for start > 0 {
			cw := ansi.StringWidth(string(r[start-1]))
			if cwTotal+cw > avail {
				break
			}
			cwTotal += cw
			start--
		}
		b.before = string(r[start:])
	}
	b.w, b.h = b.inner+4, 4
	b.x = max((m.width-b.w)/2, 0)
	b.y = listTop + max(m.listHeight()-b.h, 0)/2
	return b
}

func (m *mixer) drawEQPrompt(g *tui.Grid) {
	if m.eqPrompt == nil {
		return
	}
	b := m.eqPromptLayout()
	drawModalFrame(g, b.x, b.y, b.w, b.h, b.title)
	pen := g.Pen(b.x, b.y+2, b.x+b.w)
	pen.Text("│ ", plain)
	in := g.Pen(b.x+2, b.y+2, b.x+2+b.inner)
	in.Text("> ", dimStyle)
	in.Text(b.before, focusStyle)
	in.Text(b.cursor, menuCursorStyle)
	in.Text(b.after, focusStyle)
	in.Pad(plain)
	pen.Join(in)
	pen.Text(" │", plain)
}
