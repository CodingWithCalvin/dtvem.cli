package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/CodingWithCalvin/dtvem.cli/src/internal/config"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/constants"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/shim"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/ui"
)

// override is the version a command line asks for, with
// shim.GlobalOverrideFlag or shim.VersionFlag, in place of the one the
// working directory or the global config sets.
type override struct {
	global  bool   // shim.GlobalOverrideFlag was given
	version string // the value of shim.VersionFlag; "" when it was not given
}

// active reports whether the command line asks for a version.
func (o override) active() bool {
	return o.global || o.version != ""
}

// parseOverride takes a shim's own flags out of args. It returns the other
// arguments, in order, and the version the flags ask for. Any other
// argument that starts with shim.FlagPrefix is an error, so a mistyped flag
// is not handed to the command.
func parseOverride(args []string) ([]string, override, error) {
	var o override
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case !strings.HasPrefix(arg, shim.FlagPrefix):
			rest = append(rest, arg)
		case arg == shim.GlobalOverrideFlag:
			o.global = true
		case arg == shim.VersionFlag:
			if i+1 == len(args) {
				return nil, override{}, missingVersionError()
			}
			i++
			o.version = args[i]
		case strings.HasPrefix(arg, shim.VersionFlag+"="):
			o.version = strings.TrimPrefix(arg, shim.VersionFlag+"=")
			if o.version == "" {
				return nil, override{}, missingVersionError()
			}
		default:
			return nil, override{}, fmt.Errorf("unknown dtvem flag %s (a shim accepts %s and %s=<version>)", arg, shim.GlobalOverrideFlag, shim.VersionFlag)
		}
	}

	if o.global && o.version != "" {
		return nil, override{}, fmt.Errorf("use either %s or %s, not both", shim.GlobalOverrideFlag, shim.VersionFlag)
	}
	return rest, o, nil
}

func missingVersionError() error {
	return fmt.Errorf("%s needs a version, as in %s=20.11.0", shim.VersionFlag, shim.VersionFlag)
}

// resolveOverride returns the version o asks for. The global version comes
// with the global config as its Source; a version given with
// shim.VersionFlag has shim.VersionFlag as its Source. It reports a
// version it cannot resolve.
func resolveOverride(runtimeName, displayName string, o override) (config.Resolution, error) {
	if o.global {
		global, err := config.GlobalVersion(runtimeName)
		if err != nil {
			return config.Resolution{}, fmt.Errorf("could not read the global %s version: %w", displayName, err)
		}
		if global == "" {
			ui.Error("%s runs the global %s version, but none is set", shim.GlobalOverrideFlag, displayName)
			ui.Info("Set one with: dtvem global %s <version>", runtimeName)
			ui.Info("Or name a version instead: %s=<version>", shim.VersionFlag)
			return config.Resolution{}, fmt.Errorf("no global %s version", displayName)
		}
		return config.Resolution{Version: global, Source: config.GlobalConfigPath()}, nil
	}

	version, err := config.ResolveSpec(runtimeName, shim.VersionFlag, o.version)
	if err != nil {
		ui.Error("%v", err)
		return config.Resolution{}, fmt.Errorf("could not resolve the %s version", displayName)
	}
	return config.Resolution{Version: version, Source: shim.VersionFlag}, nil
}

// prependPath returns env with dirs put at the front of its PATH, in order,
// adding PATH if env has none. On Windows the variable's name is matched
// without regard to case, as Windows does ("Path").
func prependPath(env, dirs []string, goos string) []string {
	if len(dirs) == 0 {
		return env
	}
	prefix := strings.Join(dirs, string(os.PathListSeparator))

	out := make([]string, 0, len(env)+1)
	found := false
	for _, kv := range env {
		key, value, ok := strings.Cut(kv, "=")
		isPath := ok && (key == "PATH" || (goos == constants.OSWindows && strings.EqualFold(key, "PATH")))
		if !isPath {
			out = append(out, kv)
			continue
		}
		found = true
		if value == "" {
			out = append(out, key+"="+prefix)
		} else {
			out = append(out, key+"="+prefix+string(os.PathListSeparator)+value)
		}
	}
	if !found {
		out = append(out, "PATH="+prefix)
	}
	return out
}
