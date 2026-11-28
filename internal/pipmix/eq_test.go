package pipmix

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"
)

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
