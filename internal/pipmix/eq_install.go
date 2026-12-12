package pipmix

import (
	"bytes"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/some-programs/pipmix/internal/pw"
)

//go:embed pipmix-eq.conf.tmpl
var pipmixEQTemplateSrc string

var pipmixEQTemplate = template.Must(template.New("pipmix-eq.conf").Funcs(template.FuncMap{
	"sub": func(a, b int) int { return a - b },
}).Parse(pipmixEQTemplateSrc))

type eqBandSpec struct {
	Name  string
	Label string
	Freq  float64
	Q     float64
	Gain  float64
}

type eqConfigData struct {
	Bands  []eqBandSpec
	Preamp float64
	Target string
}

var defaultEQBands = []eqBandSpec{
	{Name: "eq_band_1", Label: "bq_peaking", Freq: 25, Q: 1.2},
	{Name: "eq_band_2", Label: "bq_peaking", Freq: 40, Q: 1.2},
	{Name: "eq_band_3", Label: "bq_peaking", Freq: 63, Q: 1.2},
	{Name: "eq_band_4", Label: "bq_peaking", Freq: 100, Q: 1.2},
	{Name: "eq_band_5", Label: "bq_peaking", Freq: 160, Q: 1.2},
	{Name: "eq_band_6", Label: "bq_peaking", Freq: 250, Q: 1.2},
	{Name: "eq_band_7", Label: "bq_peaking", Freq: 400, Q: 1.2},
	{Name: "eq_band_8", Label: "bq_peaking", Freq: 630, Q: 1.2},
	{Name: "eq_band_9", Label: "bq_peaking", Freq: 1000, Q: 1.2},
	{Name: "eq_band_10", Label: "bq_peaking", Freq: 1600, Q: 1.2},
	{Name: "eq_band_11", Label: "bq_peaking", Freq: 2500, Q: 1.2},
	{Name: "eq_band_12", Label: "bq_peaking", Freq: 4000, Q: 1.2},
	{Name: "eq_band_13", Label: "bq_peaking", Freq: 6300, Q: 1.2},
	{Name: "eq_band_14", Label: "bq_peaking", Freq: 10000, Q: 1.0},
	{Name: "eq_band_15", Label: "bq_peaking", Freq: 16000, Q: 0.7},
}

func eqBandSpecs(bands []pw.EQBand, overrides map[string]float64) []eqBandSpec {
	specs := make([]eqBandSpec, len(bands))
	for i, b := range bands {
		gain := b.Gain
		if v, ok := overrides[b.Name]; ok {
			gain = v
		}
		q := b.Q
		if q <= 0 {
			q = 1.6
		}
		specs[i] = eqBandSpec{Name: b.Name, Label: "bq_peaking", Freq: b.Freq, Q: q, Gain: gain}
	}
	return specs
}

func renderEQConfig(cfg eqConfigData) ([]byte, error) {
	if cfg.Preamp <= 0 {
		cfg.Preamp = 1.0
	}
	var buf bytes.Buffer
	if err := pipmixEQTemplate.Execute(&buf, cfg); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type eqFlags struct {
	install   bool
	uninstall bool
}

func addEQFlags(fs *flag.FlagSet) *eqFlags {
	f := &eqFlags{}
	fs.BoolVar(&f.install, "eq.install", false, "install pipmix's 15-band PipeWire equalizer config, restart PipeWire, and exit")
	fs.BoolVar(&f.uninstall, "eq.uninstall", false, "remove pipmix's PipeWire equalizer config, restart PipeWire, and exit")
	return f
}

func (f *eqFlags) run(w io.Writer) (handled bool, err error) {
	if !f.install && !f.uninstall {
		return false, nil
	}
	if f.install && f.uninstall {
		return true, errors.New("-eq.install and -eq.uninstall: choose one")
	}
	report := func(action string, restarted bool) {
		if restarted {
			fmt.Fprintf(w, "%s and restarted PipeWire.\n", action)
		} else {
			fmt.Fprintf(w, "%s.\nRestart PipeWire to apply.\n", action)
		}
	}
	if f.install {
		path, restarted, err := installEQ()
		if err != nil {
			return true, err
		}
		report("Installed PipeWire equalizer to "+path, restarted)
		return true, nil
	}
	path, removed, restarted, err := uninstallEQ()
	if err != nil {
		return true, err
	}
	if !removed {
		fmt.Fprintf(w, "No pipmix equalizer config found at %s.\n", path)
		return true, nil
	}
	report("Removed "+path, restarted)
	return true, nil
}

// eqConfigPath returns the path to pipmix's PipeWire equalizer drop-in config.
var eqConfigPath = func() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "pipewire", "pipewire.conf.d", "pipmix-eq.conf"), nil
}

// restartPipeWire restarts the user's PipeWire service if systemctl is available.
// It returns restarted=false, err=nil on non-systemd systems.
var restartPipeWire = func() (bool, error) {
	systemctl, err := exec.LookPath("systemctl")
	if err != nil {
		return false, nil
	}
	out, err := exec.Command(systemctl, "--user", "restart", "pipewire").CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return false, fmt.Errorf("restart pipewire: %w: %s", err, msg)
		}
		return false, fmt.Errorf("restart pipewire: %w", err)
	}
	return true, nil
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pipmix-eq-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	ok = true
	return nil
}

func installEQ() (path string, restarted bool, err error) {
	path, err = eqConfigPath()
	if err != nil {
		return "", false, err
	}
	data, err := renderEQConfig(eqConfigData{Bands: defaultEQBands})
	if err != nil {
		return "", false, err
	}
	if err := writeFileAtomic(path, data); err != nil {
		return "", false, err
	}
	restarted, err = restartPipeWire()
	return path, restarted, err
}

func uninstallEQ() (path string, removed, restarted bool, err error) {
	path, err = eqConfigPath()
	if err != nil {
		return "", false, false, err
	}
	if err := os.Remove(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return path, false, false, nil
		}
		return path, false, false, err
	}
	restarted, err = restartPipeWire()
	return path, true, restarted, err
}

func displayEQConfigPath() string {
	path, err := eqConfigPath()
	if err != nil {
		return "~/.config/pipewire/pipewire.conf.d/pipmix-eq.conf"
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rel, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
			return "~/" + rel
		}
	}
	return path
}

// saveEQConfig re-renders pipmix-eq.conf atomically with cfg if the file
// already exists. It does not restart PipeWire.
func saveEQConfig(cfg eqConfigData) error {
	if len(cfg.Bands) == 0 {
		return nil
	}
	path, err := eqConfigPath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	data, err := renderEQConfig(cfg)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, data)
}
