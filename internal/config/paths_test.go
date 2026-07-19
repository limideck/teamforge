package config

import (
	"strings"
	"testing"
)

func TestTeamForgeHome(t *testing.T) {
	t.Setenv("STELLA_HOME", "")
	ResetTeamForgeHome()
	dir := TeamForgeHome()
	if !strings.HasSuffix(dir, ".stella") {
		t.Errorf("TeamForgeHome() = %q, want suffix .stella", dir)
	}
}

func TestTeamForgeHomeEnv(t *testing.T) {
	t.Setenv("STELLA_HOME", "/custom/stella")
	ResetTeamForgeHome()
	dir := TeamForgeHome()
	if dir != "/custom/stella" {
		t.Errorf("TeamForgeHome() = %q, want %q", dir, "/custom/stella")
	}
}

func TestCachePath(t *testing.T) {
	t.Setenv("STELLA_HOME", "/test/stella")
	ResetTeamForgeHome()
	p := CachePath()
	if p != "/test/stella/cache" {
		t.Errorf("CachePath() = %q, want %q", p, "/test/stella/cache")
	}
}
