package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBrandDefaultsAndLimits(t *testing.T) {
	if brandFrom("") != DefaultBrand || brandFrom("   ") != DefaultBrand {
		t.Fatal("blank brand should use default")
	}
	if brandFrom("  Acme Ops ") != "Acme Ops" {
		t.Fatal("brand should be trimmed")
	}
	if n := len([]rune(brandFrom(strings.Repeat("é", 200)))); n != maxBrandLen {
		t.Fatalf("brand length %d", n)
	}
}

func TestDotEnvDoesNotOverrideRealEnvironment(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".env"), []byte("JOBRUNR_BRAND=From File\nJOBRUNR_TEST_ONLY=file\n"), 0o600)
	wd, _ := os.Getwd()
	os.Chdir(dir)
	t.Cleanup(func() { os.Chdir(wd) })

	t.Setenv("JOBRUNR_BRAND", "From Env")
	os.Unsetenv("JOBRUNR_TEST_ONLY")
	t.Cleanup(func() { os.Unsetenv("JOBRUNR_TEST_ONLY") })

	LoadDotEnv()
	if Brand() != "From Env" {
		t.Fatalf("real env must win, got %q", Brand())
	}
	if os.Getenv("JOBRUNR_TEST_ONLY") != "file" {
		t.Fatal(".env value should be loaded when unset")
	}
}

func TestMissingDotEnvIsFine(t *testing.T) {
	wd, _ := os.Getwd()
	os.Chdir(t.TempDir())
	t.Cleanup(func() { os.Chdir(wd) })
	LoadDotEnv() // must not panic or exit
}

func TestPort(t *testing.T) {
	t.Setenv("JOBRUNR_PORT", "")
	if Port() != DefaultPort {
		t.Fatal("default port")
	}
	t.Setenv("JOBRUNR_PORT", "9000")
	if Port() != "9000" {
		t.Fatal("custom port")
	}
	for _, bad := range []string{"abc", "0", "70000", "-1"} {
		t.Setenv("JOBRUNR_PORT", bad)
		if Port() != DefaultPort {
			t.Fatalf("%q should fall back", bad)
		}
	}
}
