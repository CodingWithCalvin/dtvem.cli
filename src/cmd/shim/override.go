package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/CodingWithCalvin/dtvem.cli/src/internal/config"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/constants"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/ui"
)

// The flags a shim reads from the command it runs, and takes out before
// running it, so one command can run with another version than the one the
// working directory sets, such as `npm run start --dtvem-version-override`.
const (
	// globalOverrideFlag runs the command with the runtime's global version.
	globalOverrideFlag = "--dtvem-version-override"
	// versionFlag runs the command with the version given after it, as
	// --dtvem-version=20.11.0 or --dtvem-version 20.11.0.
	versionFlag = "--dtvem-version"
	// flagPrefix starts every flag a shim reads.
	flagPrefix = "--dtvem-"
)

// override is the version a command line asks for in place of the one the
// working directory or the global config sets.
type override struct {
	global  bool   // globalOverrideFlag was given
	version string // the value of versionFlag; "" when it was not given
}

// active reports whether the command line asks for a version.
func (o override) active() bool {
	return o.global || o.version != ""
}

// parseOverride takes a shim's own flags out of args. It returns the other
// arguments, in order, and the version the flags ask for. Any other
// argument that starts with flagPrefix is an error, so a mistyped flag is
// not handed to the command.
func parseOverride(args []string) ([]string, override, error) {
	var o override
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case !strings.HasPrefix(arg, flagPrefix):
			rest = append(rest, arg)
		case arg == globalOverrideFlag:
			o.global = true
		case arg == versionFlag:
			if i+1 == len(args) {
				return nil, override{}, missingVersionError()
			}
			i++
			o.version = args[i]
		case strings.HasPrefix(arg, versionFlag+"="):
			o.version = strings.TrimPrefix(arg, versionFlag+"=")
			if o.version == "" {
				return nil, override{}, missingVersionError()
			}
		default:
			return nil, override{}, fmt.Errorf("unknown dtvem flag %s (a shim accepts %s and %s=<version>)", arg, globalOverrideFlag, versionFlag)
		}
	}

	if o.global && o.version != "" {
		return nil, override{}, fmt.Errorf("use either %s or %s, not both", globalOverrideFlag, versionFlag)
	}
	return rest, o, nil
}

func missingVersionError() error {
	return fmt.Errorf("%s needs a version, as in %s=20.11.0", versionFlag, versionFlag)
}

// resolveOverride returns the version o asks for. The global version comes
// with the global config as its Source; a version given with versionFlag
// has versionFlag as its Source. It reports a version it cannot resolve.
func resolveOverride(runtimeName, displayName string, o override) (config.Resolution, error) {
	if o.global {
		global, err := config.GlobalVersion(runtimeName)
		if err != nil {
			return config.Resolution{}, fmt.Errorf("could not read the global %s version: %w", displayName, err)
		}
		if global == "" {
			ui.Error("%s runs the global %s version, but none is set", globalOverrideFlag, displayName)
			ui.Info("Set one with: dtvem global %s <version>", runtimeName)
			ui.Info("Or name a version instead: %s=<version>", versionFlag)
			return config.Resolution{}, fmt.Errorf("no global %s version", displayName)
		}
		return config.Resolution{Version: global, Source: config.GlobalConfigPath()}, nil
	}

	version, err := config.ResolveSpec(runtimeName, versionFlag, o.version)
	if err != nil {
		ui.Error("%v", err)
		return config.Resolution{}, fmt.Errorf("could not resolve the %s version", displayName)
	}
	return config.Resolution{Version: version, Source: versionFlag}, nil
}

// sourceLabel describes where a version was set, for a "Set by:" line.
func sourceLabel(source string) string {
	if source == config.GlobalConfigPath() {
		return source + " (the global version)"
	}
	return source
}

// switchHints returns ways to run commandLine with another version when the
// one res selects cannot be used. Each starts with a verb in lower case;
// printHints prints them. candidates are the installed versions that would
// work, highest first; global is the global version, "" when none is set;
// kind says what the candidates are, as in "an installed version". The
// global version is suggested when it is a candidate, else the highest.
func switchHints(commandLine, runtimeName, displayName string, res config.Resolution, candidates []string, global, kind string) []string {
	if len(candidates) == 0 {
		return nil
	}
	useGlobal := global != "" && slices.Contains(candidates, global)
	pick := candidates[0]
	if useGlobal {
		pick = global
	}

	switch {
	case res.Source == versionFlag:
		return []string{fmt.Sprintf("pass %s instead: %s %s=%s", kind, commandLine, versionFlag, pick)}
	case res.Source == config.GlobalConfigPath():
		return []string{fmt.Sprintf("switch the global version to %s: dtvem global %s %s", kind, runtimeName, pick)}
	}

	var hints []string
	if filepath.Base(res.Source) == config.VenvConfigFile {
		hints = append(hints, fmt.Sprintf("recreate %s with %s, such as %s %s", filepath.Dir(res.Source), kind, displayName, pick))
	} else {
		hints = append(hints, fmt.Sprintf("change %s to %s, such as %s", res.Source, kind, pick))
	}
	if useGlobal {
		hints = append(hints, fmt.Sprintf("run it with your global version, %s %s: %s %s", displayName, pick, commandLine, globalOverrideFlag))
	} else {
		hints = append(hints, fmt.Sprintf("run it with %s %s: %s %s=%s", displayName, pick, commandLine, versionFlag, pick))
	}
	return hints
}

// printHints prints hints from switchHints, one per line. When they follow
// another suggestion each is offered as an alternative ("Or ..."); else
// the first is a sentence of its own.
func printHints(hints []string, afterAnother bool) {
	for i, hint := range hints {
		if afterAnother || i > 0 {
			hint = "Or " + hint
		} else {
			hint = strings.ToUpper(hint[:1]) + hint[1:]
		}
		ui.Info("%s", hint)
	}
}

// globalVersion returns the runtime's global version, or "" when none is
// set or the global config cannot be read.
func globalVersion(runtimeName string) string {
	version, err := config.GlobalVersion(runtimeName)
	if err != nil {
		return ""
	}
	return version
}

// commandLine returns the command a shim was run as, for the user to copy:
// its name and arguments, with an argument that is empty or holds a space
// or a quote put in double quotes.
func commandLine(shimName string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, shimName)
	for _, arg := range args {
		if arg == "" || strings.ContainsAny(arg, " \t\"'") {
			arg = `"` + strings.ReplaceAll(arg, `"`, `\"`) + `"`
		}
		parts = append(parts, arg)
	}
	return strings.Join(parts, " ")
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
