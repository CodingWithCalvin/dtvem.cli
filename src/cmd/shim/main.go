// Package main implements the shim executable that intercepts runtime commands
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/CodingWithCalvin/dtvem.cli/src/internal/config"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/constants"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/path"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/runtime"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/shim"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/ui"
	versionpkg "github.com/CodingWithCalvin/dtvem.cli/src/internal/version"

	// Import runtime providers to register them
	_ "github.com/CodingWithCalvin/dtvem.cli/src/runtimes/node"
	_ "github.com/CodingWithCalvin/dtvem.cli/src/runtimes/python"
	_ "github.com/CodingWithCalvin/dtvem.cli/src/runtimes/ruby"
)

func main() {
	// Check for DTVEM_VERBOSE environment variable
	ui.CheckVerboseEnv()

	if err := runShim(); err != nil {
		fmt.Fprintf(os.Stderr, "dtvem shim error: %v\n", err)
		os.Exit(1)
	}
}

// fallbackEnvVar names the environment variable a shim sets before handing
// off to an executable found on PATH. Its value is the path being launched,
// which lets a shim tell that it was itself the target of that hand-off.
const fallbackEnvVar = "DTVEM_SHIM_FALLBACK"

func runShim() error {
	// Get the name of this shim (e.g., "python", "node", "npm")
	shimName := getShimName()
	ui.Debug("Shim invoked: %s", shimName)
	ui.Debug("Arguments: %v", os.Args[1:])

	// Stop if a shim's PATH fallback launched this shim. Running on would
	// fail to resolve the same way and fall back again, one process per
	// hop, without end.
	if target := os.Getenv(fallbackEnvVar); target != "" {
		if self := selfPath(); path.SameFile(target, self) {
			return fallbackLoopError(shimName, self)
		}
	}

	// Take out the shim's own flags (--dtvem-version-override,
	// --dtvem-version), which the command must not see.
	args, versionOverride, err := parseOverride(os.Args[1:])
	if err != nil {
		return err
	}

	// Determine which runtime this shim belongs to
	runtimeName, known := mapShimToRuntime(shimName)
	if !known {
		ui.Debug("No runtime claims shim: %s", shimName)
		return handleUnknownShim(shimName, args)
	}
	ui.Debug("Mapped to runtime: %s", runtimeName)

	// Get the runtime provider (using ShimProvider interface for minimal dependencies)
	provider, err := runtime.GetShimProvider(runtimeName)
	if err != nil {
		ui.Debug("Provider lookup failed: %v", err)
		return fmt.Errorf("runtime provider not found: %w", err)
	}

	// Resolve which version to use
	resolution, err := resolveVersion(shimName, args, runtimeName, provider.DisplayName(), versionOverride)
	if errors.Is(err, config.ErrNoVersion) {
		ui.Debug("Version resolution failed: %v", err)
		// No dtvem version configured - try to fallback to system PATH
		return handleNoConfiguredVersion(shimName, args, runtimeName, provider)
	}
	if err != nil {
		return err
	}
	version := resolution.Version
	ui.Debug("Resolved version: %s (from %s)", version, resolution.Source)

	// Check if the version is installed. This comes before the check below:
	// a version that is not installed provides nothing, and saying only
	// that it lacks the command hid that it is missing altogether.
	installed, err := provider.IsInstalled(version)
	if err != nil {
		return fmt.Errorf("could not check if %s %s is installed: %w", runtimeName, version, err)
	}
	if !installed {
		ui.Debug("Version %s is not installed", version)
		return notInstalledError(shimName, args, runtimeName, provider.DisplayName(), resolution)
	}

	// If this is a secondary executable (e.g. uv mapped to python) and the
	// shim-map cache knows which versions provide it, verify the active
	// version is one of them. This catches the case where reshim created
	// the shim because *some* installed runtime version provides it, but
	// the currently-active version does not.
	if shimName != runtimeName {
		if entry, ok := shim.Lookup(shimName); ok && len(entry.Versions) > 0 {
			if !versionProvides(entry.Versions, version) {
				ui.Debug("Active version %s not in providing-versions list %v", version, entry.Versions)
				return notAvailableInVersionError(shimName, args, runtimeName, provider.DisplayName(), resolution, entry.Versions)
			}
		}
	}

	// Get the path to the actual executable
	baseExecPath, err := provider.ExecutablePath(version)
	if err != nil {
		return fmt.Errorf("could not find %s %s executable: %w", runtimeName, version, err)
	}
	ui.Debug("Base executable path: %s", baseExecPath)

	// If the shim name differs from the base runtime name, find the
	// secondary executable in the runtime install (e.g. pip, uv, npm).
	execPath := baseExecPath
	if shimName != runtimeName {
		resolved, err := shim.FindSecondaryExecutable(baseExecPath, shimName)
		if err != nil {
			ui.Debug("Secondary executable lookup failed: %v", err)
			return secondaryExecutableError(shimName, provider.DisplayName(), version)
		}
		execPath = resolved
	}
	ui.Debug("Final executable path: %s", execPath)

	// Get provider-specific environment variables (e.g., LD_LIBRARY_PATH for Ruby)
	providerEnv, err := provider.GetEnvironment(version)
	if err != nil {
		ui.Debug("Failed to get provider environment: %v", err)
		providerEnv = map[string]string{}
	}
	for k, v := range providerEnv {
		ui.Debug("Provider env: %s=%s", k, v)
	}
	env := mergeEnvironment(os.Environ(), providerEnv)

	// The command may start other commands of this runtime (npm runs node),
	// each through its own shim, which would resolve the working
	// directory's version again and fail the same way. Putting this
	// install first on PATH makes them run from it instead.
	if versionOverride.active() {
		dirs := shim.ExecutableDirs(baseExecPath)
		ui.Debug("Prepending to PATH for the override: %v", dirs)
		env = prependPath(env, dirs, goruntime.GOOS)
	}

	// Check if this command should trigger a reshim after execution
	needsReshim := provider.ShouldReshimAfter(shimName, args)

	// Execute the actual binary
	if needsReshim {
		// Need to run code after execution, so use exec.Command
		exitCode := executeCommandWithWait(execPath, args, env)

		// If command succeeded, prompt for reshim
		if exitCode == 0 {
			promptReshim()
		}

		os.Exit(exitCode)
	} else {
		// Normal execution - use syscall.Exec on Unix for efficiency
		if err := executeCommand(execPath, args, env); err != nil {
			return fmt.Errorf("failed to execute %s: %w", execPath, err)
		}
	}

	return nil
}

// resolveVersion returns the version the shim runs: the one the command
// line asks for (see parseOverride), else the one config.Resolve finds. It
// reports a version it cannot resolve. An error wrapping
// config.ErrNoVersion means no version is configured, and is not reported.
func resolveVersion(shimName string, args []string, runtimeName, displayName string, o override) (config.Resolution, error) {
	if o.active() {
		return resolveOverride(runtimeName, displayName, o)
	}

	res, err := config.Resolve(runtimeName)
	if err == nil || errors.Is(err, config.ErrNoVersion) {
		return res, err
	}

	// A version file could not be read or asks for something dtvem cannot
	// use. Running another version in its place would hide that the
	// project's pin is not being honored, so the user is told how to pick
	// one instead.
	ui.Error("%v", err)
	var fileErr *config.VersionFileError
	if errors.As(err, &fileErr) {
		printHints(switchHints(commandLine(shimName, args), runtimeName, displayName,
			config.Resolution{Source: fileErr.Path}, config.InstalledVersions(runtimeName),
			globalVersion(runtimeName), "an installed version"), false)
	}
	return res, fmt.Errorf("could not resolve the %s version", displayName)
}

// notInstalledError reports that the version res selects is not installed:
// what set it, how to install it, and how to run the command with an
// installed version instead.
func notInstalledError(shimName string, args []string, runtimeName, displayName string, res config.Resolution) error {
	ui.Error("%s %s is not installed", displayName, res.Version)
	ui.Info("Set by: %s", sourceLabel(res.Source))
	ui.Info("To install it, run: dtvem install %s %s", runtimeName, res.Version)
	printHints(switchHints(commandLine(shimName, args), runtimeName, displayName, res,
		config.InstalledVersions(runtimeName), globalVersion(runtimeName), "an installed version"), true)
	return fmt.Errorf("version not installed")
}

// handleNoConfiguredVersion handles the case when no dtvem version is configured
// It attempts to fallback to system PATH or prompts for installation
func handleNoConfiguredVersion(shimName string, args []string, runtimeName string, provider runtime.ShimProvider) error {
	// Try to find the executable deeper in PATH (system installation)
	systemPath := path.LookPathExcludingSelf(shimName, selfPath())

	if systemPath != "" {
		// Found system installation - use it
		ui.Info("No dtvem version configured for %s", provider.DisplayName())
		ui.Info("Using system installation: %s", systemPath)
		ui.Info("To manage with dtvem, run: dtvem install %s <version>", runtimeName)
		ui.Info("Or see available versions: dtvem list-all %s", runtimeName)
		fmt.Fprintln(os.Stderr) // Empty line for spacing

		// Execute the system version (no provider env needed for system installations)
		if err := executeFallback(systemPath, args); err != nil {
			return fmt.Errorf("failed to execute system %s: %w", shimName, err)
		}
		return nil
	}

	// No system installation found either - prompt for installation
	ui.Warning("No dtvem version configured for %s", provider.DisplayName())
	ui.Warning("No system installation found in PATH")
	ui.Info("")
	ui.Info("To install with dtvem:")
	ui.Info("  1. See available versions: dtvem list-all %s", runtimeName)
	ui.Info("  2. Install a version: dtvem install %s <version>", runtimeName)
	ui.Info("  3. Set it globally: dtvem global %s <version>", runtimeName)
	ui.Info("")
	ui.Info("Or configure a local version in your project:")
	ui.Info("  dtvem local %s <version>", runtimeName)

	return fmt.Errorf("no version configured")
}

// getShimName returns the name of this shim binary based on os.Args[0].
func getShimName() string {
	return shimNameFromPath(os.Args[0])
}

// shimNameFromPath derives the shim name from an invocation path.
//
// On Windows, the filename's .exe extension is stripped case-insensitively.
// This matters because Windows command resolution via PATHEXT can surface
// uppercase extensions (e.g., Python's shutil.which returns "mmdc.EXE"
// when PATHEXT contains ".EXE"). A case-sensitive TrimSuffix would leave
// the uppercase extension attached, breaking every downstream lookup in
// the shim-map cache and the provider registry.
func shimNameFromPath(shimPath string) string {
	// Split on both separators so Windows-style paths resolve correctly even
	// when this runs on a host where filepath.Base ignores backslashes.
	if i := strings.LastIndexAny(shimPath, `/\`); i >= 0 {
		shimPath = shimPath[i+1:]
	}

	// Strip .exe / .EXE / any mixed case on Windows-style paths.
	if ext := filepath.Ext(shimPath); strings.EqualFold(ext, constants.ExtExe) {
		shimPath = shimPath[:len(shimPath)-len(ext)]
	}

	return shimPath
}

// mapShimToRuntime maps a shim name to the runtime that owns it.
// For example: python3 -> python, pip -> python, npm -> node, tsc -> node.
// First checks the shim map cache (generated by reshim), then falls back
// to querying registered providers.
//
// The boolean reports whether any runtime actually claims the name. An
// unclaimed shim is a stale file — a package executable that was shimmed
// and later uninstalled — and callers must not fall back to treating the
// shim name as a runtime name: that produced the baffling
// "runtime provider not found: runtime provider 'ruff' not found" that
// users saw when invoking such a shim.
func mapShimToRuntime(shimName string) (string, bool) {
	// First, try the shim map cache for O(1) lookup
	// This handles both core shims and dynamically installed packages (tsc, eslint, black, etc.)
	// A cache entry with no runtime recorded is treated as a miss so the
	// provider scan below still gets a chance to claim the shim.
	if runtimeName, ok := shim.LookupRuntime(shimName); ok && runtimeName != "" {
		return runtimeName, true
	}

	// Fall back to provider-based lookup if cache is missing or doesn't have the shim
	// Get all registered providers (using ShimProvider interface)
	providers := runtime.GetAllShimProviders()

	// Check each provider's shims for an exact match first
	for _, provider := range providers {
		for _, s := range provider.Shims() {
			if s == shimName {
				return provider.Name(), true
			}
		}
	}

	// Check for prefix match (e.g., python3 -> python)
	for _, provider := range providers {
		for _, s := range provider.Shims() {
			if strings.HasPrefix(shimName, s) {
				return provider.Name(), true
			}
		}
	}

	return "", false
}

// handleUnknownShim handles a shim binary that no runtime claims.
//
// This happens when a shim outlives the executable it was created for —
// a pip- or npm-installed tool that was later uninstalled, or a runtime
// version that was removed — and `dtvem reshim` has not run since. (As of
// the orphan-pruning change in reshim, running it clears these out; the
// window is between the uninstall and the next reshim.)
//
// Handing off to the real command deeper in PATH keeps the user working:
// the stale shim sits ahead of the system install and would otherwise
// shadow it. The warning goes to stderr so stdout stays clean for
// piping, and it names the fix so the state is visible rather than
// silently permanent.
func handleUnknownShim(shimName string, args []string) error {
	systemPath := path.LookPathExcludingSelf(shimName, selfPath())
	if systemPath == "" {
		ui.Error("'%s' is not managed by dtvem and was not found in PATH", shimName)
		ui.Info("This is a leftover dtvem shim. Run 'dtvem reshim' to remove it.")
		return fmt.Errorf("no runtime provides %s", shimName)
	}

	ui.Warning("'%s' is a leftover dtvem shim; running %s instead", shimName, systemPath)
	ui.Info("Run 'dtvem reshim' to remove it.")
	fmt.Fprintln(os.Stderr) // Empty line for spacing

	if err := executeFallback(systemPath, args); err != nil {
		return fmt.Errorf("failed to execute %s: %w", systemPath, err)
	}
	return nil
}

// selfPath returns the path of the running shim executable with symlinks
// resolved, or "" if it cannot be determined.
func selfPath() string {
	self, err := os.Executable()
	if err != nil {
		ui.Debug("Could not determine shim path: %v", err)
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		return resolved
	}
	return self
}

// executeFallback runs an executable found on PATH in place of a dtvem
// version. It records the target in fallbackEnvVar first, so that if the
// target turns out to be a dtvem shim after all, that shim recognizes it
// was launched as its own fallback and stops instead of looping.
//
// The marker names a file rather than a shim name on purpose: a real
// executable reached this way may legitimately start the same command
// again (node running a script that spawns node), and that shim must not
// mistake itself for the loop.
func executeFallback(systemPath string, args []string) error {
	if err := os.Setenv(fallbackEnvVar, systemPath); err != nil {
		return fmt.Errorf("could not set %s: %w", fallbackEnvVar, err)
	}
	return executeCommand(systemPath, args, os.Environ())
}

// fallbackLoopError reports that a shim was launched by another shim's PATH
// fallback, and explains the usual cause.
func fallbackLoopError(shimName, self string) error {
	ui.Error("Refusing to run '%s': it was launched as a dtvem shim's PATH fallback (%s)", shimName, self)
	ui.Info("dtvem could not resolve '%s' in this environment and found another dtvem shim further down PATH.", shimName)
	ui.Info("This usually means HOME/USERPROFILE or DTVEM_ROOT points somewhere other than the dtvem install whose shims are on PATH.")
	ui.Info("Set DTVEM_ROOT to that install, or put a real '%s' ahead of the dtvem shims on PATH.", shimName)
	return fmt.Errorf("%s shim was launched as its own PATH fallback", shimName)
}

// secondaryExecutableError formats a user-facing error explaining that a
// secondary executable shim (e.g., uv, pip) exists but the binary cannot
// be located in the active runtime version. This is the catch-all when
// the shim-map cache has no version coverage data (e.g., legacy cache,
// or the shim entered the cache without a recorded version).
func secondaryExecutableError(shimName, displayName, version string) error {
	ui.Error("'%s' is not available in %s %s", shimName, displayName, version)
	ui.Info("This shim exists because another installed %s version provides it.", displayName)
	ui.Info("Install '%s' for the active version, or switch to a version that has it.", shimName)
	return fmt.Errorf("%s not available in %s %s", shimName, displayName, version)
}

// notAvailableInVersionError formats a richer error using the providing-
// versions data recorded in the shim-map cache. Unlike
// secondaryExecutableError, this can tell the user *which* installed
// versions actually provide the executable, and how to switch to one given
// what set the active version: switching the global version does nothing
// while a project file pins another.
func notAvailableInVersionError(shimName string, args []string, runtimeName, displayName string, res config.Resolution, providingVersions []string) error {
	ui.Error("'%s' is not available in %s %s", shimName, displayName, res.Version)
	ui.Info("Set by: %s", sourceLabel(res.Source))

	candidates := slices.Clone(providingVersions)
	slices.SortFunc(candidates, func(a, b string) int { return versionpkg.Compare(b, a) })

	// "Available in: Python 3.10.0, Python 3.9.9"
	labeled := make([]string, len(candidates))
	for i, v := range candidates {
		labeled[i] = fmt.Sprintf("%s %s", displayName, v)
	}
	ui.Info("Available in: %s", strings.Join(labeled, ", "))
	ui.Info("To use it with %s %s, install the package that provides it", displayName, res.Version)
	printHints(switchHints(commandLine(shimName, args), runtimeName, displayName, res,
		candidates, globalVersion(runtimeName), "a version that has it"), true)

	return fmt.Errorf("%s not available in %s %s", shimName, displayName, res.Version)
}

// versionProvides reports whether version is in the providing-versions list.
func versionProvides(providingVersions []string, version string) bool {
	for _, v := range providingVersions {
		if v == version {
			return true
		}
	}
	return false
}

// executeCommand executes a command with the given arguments and environment
func executeCommand(execPath string, args []string, env []string) error {
	// Build full args (executable name + arguments)
	fullArgs := append([]string{execPath}, args...)

	// On Unix systems, use Exec to replace the current process
	// On Windows, Exec is not available, so we use StartProcess
	if err := syscall.Exec(execPath, fullArgs, env); err != nil {
		// If Exec fails (e.g., on Windows), fall back to starting a new process
		cmd := &exec.Cmd{
			Path:   execPath,
			Args:   fullArgs,
			Env:    env,
			Stdin:  os.Stdin,
			Stdout: os.Stdout,
			Stderr: os.Stderr,
		}
		if err := cmd.Run(); err != nil {
			// Check if this is an exit error (command ran but returned non-zero)
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				// Command executed successfully but returned non-zero exit code
				// This is not a shim error - propagate the exit code
				os.Exit(exitErr.ExitCode())
			}
			// Other errors (couldn't start, etc.) are actual failures
			return err
		}
	}

	return nil
}

// executeCommandWithWait executes a command and waits for it to complete, returning the exit code
func executeCommandWithWait(execPath string, args []string, env []string) int {
	// Build full args (executable name + arguments)
	fullArgs := append([]string{execPath}, args...)

	// Use exec.Command to run the command and wait for completion
	cmd := &exec.Cmd{
		Path:   execPath,
		Args:   fullArgs,
		Env:    env,
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
	}

	if err := cmd.Run(); err != nil {
		// Check if this is an exit error
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode()
		}
		// Other errors (couldn't start, etc.) return 1
		return 1
	}

	return 0
}

// mergeEnvironment merges provider environment variables into the base environment.
// Provider variables are prepended to existing values (for PATH-like variables) or set directly.
func mergeEnvironment(baseEnv []string, providerEnv map[string]string) []string {
	if len(providerEnv) == 0 {
		return baseEnv
	}

	// Build a map of existing environment variables for easy lookup
	envMap := make(map[string]string)
	for _, e := range baseEnv {
		if idx := strings.Index(e, "="); idx != -1 {
			key := e[:idx]
			value := e[idx+1:]
			envMap[key] = value
		}
	}

	// Apply provider environment variables
	// For PATH-like variables (LD_LIBRARY_PATH, DYLD_LIBRARY_PATH), prepend the new value
	for key, value := range providerEnv {
		if existing, ok := envMap[key]; ok && existing != "" {
			// Prepend new value to existing (for PATH-like variables)
			envMap[key] = value + string(filepath.ListSeparator) + existing
		} else {
			envMap[key] = value
		}
	}

	// Convert back to slice format
	result := make([]string, 0, len(envMap))
	for key, value := range envMap {
		result = append(result, key+"="+value)
	}

	return result
}

// promptReshim prompts the user to run reshim after installing global packages
func promptReshim() {
	fmt.Fprintln(os.Stderr) // Empty line for spacing
	ui.Info("Global packages were installed/removed")
	fmt.Fprintf(os.Stderr, "Run 'dtvem reshim' to update shims? [Y/n]: ")

	var response string
	_, _ = fmt.Scanln(&response)
	response = strings.ToLower(strings.TrimSpace(response))

	// Default to "yes" if empty response
	if response == "" || response == constants.ResponseY || response == constants.ResponseYes {
		// Run reshim
		if err := runReshim(); err != nil {
			ui.Error("Failed to run reshim: %v", err)
			ui.Info("Please run manually: dtvem reshim")
		} else {
			ui.Success("Shims updated successfully")
		}
	} else {
		ui.Info("Remember to run 'dtvem reshim' when you want to use the new executables")
	}
}

// runReshim executes the reshim operation
func runReshim() error {
	// Find dtvem executable
	dtvemPath, err := findDtvemExecutable()
	if err != nil {
		return err
	}

	// Run: dtvem reshim
	cmd := exec.Command(dtvemPath, "reshim")
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return cmd.Run()
}

// findDtvemExecutable locates the dtvem executable
func findDtvemExecutable() (string, error) {
	// Get the directory where this shim is located
	shimPath, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("could not determine shim path: %w", err)
	}

	shimDir := filepath.Dir(shimPath)

	// dtvem should be in ~/.dtvem/bin
	// The shim is also in ~/.dtvem/bin (or ~/.dtvem/shims in older versions)
	// Look for dtvem in the bin directory
	dtvemName := "dtvem"
	if os.PathSeparator == '\\' {
		dtvemName = "dtvem.exe"
	}

	// Try same directory first
	dtvemPath := filepath.Join(shimDir, dtvemName)
	if _, err := os.Stat(dtvemPath); err == nil {
		return dtvemPath, nil
	}

	// Try ~/.dtvem/bin
	paths := config.DefaultPaths()
	binDir := filepath.Join(paths.Root, "bin")
	dtvemPath = filepath.Join(binDir, dtvemName)
	if _, err := os.Stat(dtvemPath); err == nil {
		return dtvemPath, nil
	}

	// Last resort: search PATH
	dtvemPath, err = exec.LookPath("dtvem")
	if err == nil {
		return dtvemPath, nil
	}

	return "", fmt.Errorf("could not find dtvem executable")
}
