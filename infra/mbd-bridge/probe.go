package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// probeEnv isolates the outside world so the probe is testable: detection has
// to be exercised without a real OpenModelica install on the test machine.
type probeEnv struct {
	GOOS     string
	Getenv   func(string) string
	LookPath func(string) (string, error)
	Glob     func(string) ([]string, error)
	Stat     func(string) error
}

func systemProbeEnv() probeEnv {
	return probeEnv{
		GOOS:     runtime.GOOS,
		Getenv:   os.Getenv,
		LookPath: exec.LookPath,
		Glob:     filepath.Glob,
		Stat: func(p string) error {
			info, err := os.Stat(p)
			if err != nil {
				return err
			}
			if info.IsDir() {
				return fmt.Errorf("%s is a directory", p)
			}
			return nil
		},
	}
}

// probe looks for an OpenModelica installation, in order:
// OPENMODELICAHOME, platform default locations, then `omc` on PATH.
func (e probeEnv) probe() (Config, error) {
	for _, candidate := range e.candidates() {
		cfg, err := e.validate(candidate)
		if err == nil {
			cfg.applyDefaults()
			return cfg, nil
		}
	}
	return Config{}, fmt.Errorf(
		"looked in OPENMODELICAHOME, platform default directories and PATH; none contained bin/%s",
		exeName("omc"))
}

func (e probeEnv) candidates() []string {
	var out []string
	if home := strings.TrimSpace(e.Getenv("OPENMODELICAHOME")); home != "" {
		out = append(out, home)
	}

	switch e.GOOS {
	case "windows":
		for _, env := range []string{"ProgramFiles", "ProgramW6432", "LOCALAPPDATA"} {
			base := strings.TrimSpace(e.Getenv(env))
			if base == "" {
				continue
			}
			matches, _ := e.Glob(filepath.Join(base, "OpenModelica*"))
			sort.Sort(sort.Reverse(sort.StringSlice(matches)))
			out = append(out, matches...)
		}
	case "darwin":
		out = append(out, "/opt/openmodelica", "/Applications/OpenModelica")
	default:
		out = append(out, "/opt/openmodelica", "/usr/local/openmodelica", "/usr")
	}

	if omc, err := e.LookPath("omc"); err == nil {
		// <home>/bin/omc -> <home>
		out = append(out, filepath.Dir(filepath.Dir(omc)))
	}
	return dedupe(out)
}

// validate accepts only a directory that actually contains the tools we need.
func (e probeEnv) validate(home string) (Config, error) {
	if strings.TrimSpace(home) == "" {
		return Config{}, fmt.Errorf("empty candidate")
	}
	omc := filepath.Join(home, "bin", exeName("omc"))
	if err := e.Stat(omc); err != nil {
		return Config{}, fmt.Errorf("%s: %w", omc, err)
	}
	return Config{InstallPath: home, OmcExe: omc}, nil
}

func exeName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}

func dedupe(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, v := range values {
		key := v
		if runtime.GOOS == "windows" {
			key = strings.ToLower(v)
		}
		if v == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, v)
	}
	return out
}
