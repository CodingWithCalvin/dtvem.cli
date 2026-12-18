package shim

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/CodingWithCalvin/dtvem.cli/src/internal/config"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/ui"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/version"
)

// The flags a shim reads from the command it runs, and takes out before
// running it, so one command can run with another version than the one the
// working directory sets, such as `npm run start --dtvem-version-override`.
const (
	// GlobalOverrideFlag runs the command with the runtime's global version.
	GlobalOverrideFlag = "--dtvem-version-override"
	// VersionFlag runs the command with the version given after it, as
	// --dtvem-version=20.11.0 or --dtvem-version 20.11.0. A Resolution a
	// shim makes from it has VersionFlag as its Source.
	VersionFlag = "--dtvem-version"
	// FlagPrefix starts every flag a shim reads.
	FlagPrefix = "--dtvem-"
)

// The functions below report a version that cannot be used, for the shim
// and for `dtvem which`. Each names what set the version and suggests ways
// to run commandLine, the command as the user would type it, with one that
// can be used instead.

// ReportNotInstalled reports that the version res selects is not installed:
// what set it, how to install it, and how to run commandLine with an
// installed version instead.
func ReportNotInstalled(commandLine, runtimeName, displayName string, res config.Resolution) {
	ui.Error("%s %s is not installed", displayName, res.Version)
	ui.Info("Set by: %s", sourceLabel(res.Source))
	ui.Info("To install it, run: dtvem install %s %s", runtimeName, res.Version)
	printHints(switchHints(commandLine, runtimeName, displayName, res,
		config.InstalledVersions(runtimeName), globalVersion(runtimeName), "an installed version"), true)
}

// ReportNotAvailable reports that commandName, a secondary executable such
// as npm or tsc, is not in the installed version res selects, which of the
// providingVersions have it, and how to switch to one given what set the
// active version: switching the global version does nothing while a
// project file pins another.
func ReportNotAvailable(commandName, commandLine, runtimeName, displayName string, res config.Resolution, providingVersions []string) {
	ui.Error("'%s' is not available in %s %s", commandName, displayName, res.Version)
	ui.Info("Set by: %s", sourceLabel(res.Source))

	candidates := slices.Clone(providingVersions)
	slices.SortFunc(candidates, func(a, b string) int { return version.Compare(b, a) })

	// "Available in: Python 3.10.0, Python 3.9.9"
	labeled := make([]string, len(candidates))
	for i, v := range candidates {
		labeled[i] = fmt.Sprintf("%s %s", displayName, v)
	}
	ui.Info("Available in: %s", strings.Join(labeled, ", "))
	ui.Info("To use it with %s %s, install the package that provides it", displayName, res.Version)
	printHints(switchHints(commandLine, runtimeName, displayName, res,
		candidates, globalVersion(runtimeName), "a version that has it"), true)
}

// ReportResolveError reports an error from config.Resolve other than
// config.ErrNoVersion. When a version file asks for something dtvem cannot
// use, it adds how to run commandLine with an installed version instead.
func ReportResolveError(commandLine, runtimeName, displayName string, err error) {
	ui.Error("%v", err)
	var fileErr *config.VersionFileError
	if errors.As(err, &fileErr) {
		printHints(switchHints(commandLine, runtimeName, displayName,
			config.Resolution{Source: fileErr.Path}, config.InstalledVersions(runtimeName),
			globalVersion(runtimeName), "an installed version"), false)
	}
}

// CommandLine returns a command as the user would type it, to copy into a
// suggestion: its name and arguments, with an argument that is empty or
// holds a space or a quote put in double quotes.
func CommandLine(name string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, name)
	for _, arg := range args {
		if arg == "" || strings.ContainsAny(arg, " \t\"'") {
			arg = `"` + strings.ReplaceAll(arg, `"`, `\"`) + `"`
		}
		parts = append(parts, arg)
	}
	return strings.Join(parts, " ")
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
	case res.Source == VersionFlag:
		return []string{fmt.Sprintf("pass %s instead: %s %s=%s", kind, commandLine, VersionFlag, pick)}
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
		hints = append(hints, fmt.Sprintf("run it with your global version, %s %s: %s %s", displayName, pick, commandLine, GlobalOverrideFlag))
	} else {
		hints = append(hints, fmt.Sprintf("run it with %s %s: %s %s=%s", displayName, pick, commandLine, VersionFlag, pick))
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
	v, err := config.GlobalVersion(runtimeName)
	if err != nil {
		return ""
	}
	return v
}
