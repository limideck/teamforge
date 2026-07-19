package config

import (
	"os"
	"path/filepath"
	"sync"
)

var (
	stellaHomeOnce sync.Once
	stellaHomeVal  string
)

// TeamForgeHome returns the stella home directory.
// Priority: STELLA_HOME env -> ~/.stella
// The result is cached after the first call.
func TeamForgeHome() string {
	stellaHomeOnce.Do(func() {
		stellaHomeVal = resolveTeamForgeHome()
	})
	return stellaHomeVal
}

func resolveTeamForgeHome() string {
	if v := os.Getenv("STELLA_HOME"); v != "" {
		if filepath.IsAbs(v) {
			return v
		}
		if abs, err := filepath.Abs(v); err == nil {
			return abs
		}
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", ".stella")
	}
	return filepath.Join(home, ".stella")
}

// ResetTeamForgeHome clears the cached TeamForgeHome value (for testing).
func ResetTeamForgeHome() {
	stellaHomeOnce = sync.Once{}
	stellaHomeVal = ""
}

// CachePath returns the cache directory inside the stella home.
func CachePath() string {
	return filepath.Join(TeamForgeHome(), "cache")
}
