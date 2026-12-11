// Package shim manages shim executables that intercept runtime commands
package shim

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"

	"github.com/CodingWithCalvin/dtvem.cli/src/internal/config"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/constants"
	runtimepkg "github.com/CodingWithCalvin/dtvem.cli/src/internal/runtime"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/ui"
)

// Manager handles shim creation and management
type Manager struct {
	shimSource string // Path to the shim executable
}

// NewManager creates a new shim manager
func NewManager() (*Manager, error) {
	// Find the shim executable
	// It should be in the same directory as the dtvem executable
	// Or we'll build it on demand
	shimSource, err := findShimExecutable()
	if err != nil {
		return nil, fmt.Errorf("could not find shim executable: %w", err)
	}

	return &Manager{
		shimSource: shimSource,
	}, nil
}

// findShimExecutable locates the shim executable
func findShimExecutable() (string, error) {
	// Get the directory where dtvem is installed
	execPath, err := os.Executable()
	if err != nil {
		return "", err
	}

	execDir := filepath.Dir(execPath)

	// Look for dtvem-shim or dtvem-shim.exe in the same directory
	shimName := "dtvem-shim"
	if runtime.GOOS == constants.OSWindows {
		shimName = "dtvem-shim.exe"
	}

	shimPath := filepath.Join(execDir, shimName)

	// Check if it exists
	if _, err := os.Stat(shimPath); err == nil {
		return shimPath, nil
	}

	// If not found, we'll need to build it
	// For now, return an error
	return "", fmt.Errorf("shim executable not found at %s", shimPath)
}

// CreateShim creates a shim for the given executable name
func (m *Manager) CreateShim(shimName string) error {
	shimPath := config.ShimPath(shimName)

	// Copy the shim executable to the new location
	if err := copyFile(m.shimSource, shimPath); err != nil {
		return fmt.Errorf("failed to create shim %s: %w", shimName, err)
	}

	// Make it executable on Unix systems
	if runtime.GOOS != "windows" {
		if err := os.Chmod(shimPath, 0755); err != nil {
			return fmt.Errorf("failed to make shim executable: %w", err)
		}
	}

	// On Windows, create a companion .cmd wrapper
	if runtime.GOOS == constants.OSWindows {
		if err := createCmdWrapper(shimName); err != nil {
			return fmt.Errorf("failed to create .cmd wrapper for %s: %w", shimName, err)
		}
	}

	return nil
}

// createCmdWrapper writes a .cmd file that forwards to the .exe shim
func createCmdWrapper(shimName string) error {
	// shimName is the base name (e.g., "python"), ShimPath adds .exe on Windows
	// Build the .cmd path by replacing .exe with .cmd in the shim path
	exePath := config.ShimPath(shimName)
	cmdPath := exePath[:len(exePath)-len(constants.ExtExe)] + constants.ExtCmd

	content := fmt.Sprintf("@echo off\r\n\"%%~dp0%s%s\" %%*\r\n", shimName, constants.ExtExe)
	return os.WriteFile(cmdPath, []byte(content), 0644)
}

// CreateShims creates a shim for each name and returns the ones that could
// not be written, in the order given, or nil when every shim was created.
//
// Each shim is created on its own. A failure is collected and the rest
// still get created: on Windows a shim that is running cannot be
// replaced, and stopping at the first one used to leave every shim after
// it uncreated.
func (m *Manager) CreateShims(shimNames []string) []ShimFailure {
	var failures []ShimFailure
	for _, shimName := range shimNames {
		if err := m.CreateShim(shimName); err != nil {
			failures = append(failures, ShimFailure{Name: shimName, Err: err})
		}
	}
	return failures
}

// CreateShimsForRuntime creates shim files for the given names and registers
// them in the shim map under the given runtime name and version.
//
// This is the preferred path for install-time shim creation (e.g., from a
// runtime provider's post-install hook). Bare CreateShims only writes the
// shim binaries to disk — it does not update the shim-map cache, which means
// subsequent shim invocations have to fall back to the provider registry
// lookup instead of the O(1) cache hit. Calling CreateShimsForRuntime keeps
// the shim files and the cache in sync from the moment they are created.
//
// The version is recorded in each shim's ShimEntry.Versions so the shim can
// detect at invocation time when the active runtime version is not one
// that provides the executable, and surface a clear error rather than
// silently running the runtime binary.
//
// Every shim is attempted, as in CreateShims, and the ones that could not
// be written are returned rather than treated as fatal: the runtime
// version is already installed by the time its shims are created, and on
// Windows a shim that is running cannot be replaced.
//
// Every name is registered in the shim map, including one whose file
// could not be written. A shim that could not be replaced because it is
// running still exists on disk, and every shim is a copy of the same
// dtvem-shim binary, so it serves the new version as soon as the cache
// says the new version provides it. Left out of the cache, that shim
// would report that the new version does not provide the executable. A
// name with no file on disk shows up as drift in doctor's shim-map check,
// which points at reshim, as after a rehash.
//
// The error is non-nil when no shim could be written at all, which points
// at the shims directory or the shim source rather than at one busy shim,
// or when the shim map could not be updated. The failures are returned in
// either case.
func (m *Manager) CreateShimsForRuntime(runtimeName, version string, shimNames []string) ([]ShimFailure, error) {
	failures := m.CreateShims(shimNames)

	entries := make(ShimMap, len(shimNames))
	for _, name := range shimNames {
		entries[name] = ShimEntry{
			Runtime:  runtimeName,
			Versions: []string{version},
		}
	}

	var errs []error
	if len(shimNames) > 0 && len(failures) == len(shimNames) {
		errs = append(errs, joinShimFailures(failures))
	}
	if err := MergeShimMap(entries); err != nil {
		errs = append(errs, err)
	}

	return failures, errors.Join(errs...)
}

// RemoveShim removes a shim
func (m *Manager) RemoveShim(shimName string) error {
	shimPath := config.ShimPath(shimName)

	if err := os.Remove(shimPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to remove shim %s: %w", shimName, err)
	}

	// On Windows, also remove the companion .cmd wrapper
	if runtime.GOOS == constants.OSWindows {
		cmdPath := shimPath[:len(shimPath)-len(constants.ExtExe)] + constants.ExtCmd
		if err := os.Remove(cmdPath); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("failed to remove .cmd wrapper for %s: %w", shimName, err)
		}
	}

	return nil
}

// ListShims returns all existing shims
func (m *Manager) ListShims() ([]string, error) {
	paths := config.DefaultPaths()
	shimsDir := paths.Shims

	entries, err := os.ReadDir(shimsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, err
	}

	shims := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			name := entry.Name()
			if runtime.GOOS == constants.OSWindows {
				ext := filepath.Ext(name)
				// Skip .cmd/.bat wrappers — only list .exe shims
				if ext == constants.ExtCmd || ext == constants.ExtBat {
					continue
				}
				name = name[:len(name)-len(ext)]
			}
			shims = append(shims, name)
		}
	}

	return shims, nil
}

// RehashResult contains the results of a reshim operation
type RehashResult struct {
	// ShimsByRuntime maps runtime names to the names of the shims created
	// for them, sorted alphabetically. A shim in CreateFailures is not
	// listed.
	ShimsByRuntime map[string][]string
	// TotalShims is the total number of shims created
	TotalShims int
	// CreateFailures lists the shims that could not be written, sorted by
	// name. These are reported rather than fatal — see RehashWithCallback.
	CreateFailures []ShimFailure
	// RemovedShims lists the orphan shim files deleted during the rehash,
	// sorted alphabetically. An orphan is a shim binary in shims/ whose
	// name no installed runtime version provides any more.
	RemovedShims []string
	// PruneFailures lists orphan shims that could not be deleted. These
	// are reported rather than fatal — see pruneOrphanShims.
	PruneFailures []ShimFailure
}

// CreateError returns an error that joins the error of every shim in
// CreateFailures, or nil when every shim was created. It is for callers
// that report a rehash as a single outcome.
func (r *RehashResult) CreateError() error {
	return joinShimFailures(r.CreateFailures)
}

// ShimFailure records a shim file that could not be created or deleted.
type ShimFailure struct {
	// Name is the bare shim name (no .exe / .cmd suffix).
	Name string
	// Err is the error returned by the attempt.
	Err error
}

// joinShimFailures returns an error that joins the error of every
// failure, or nil when there are none.
func joinShimFailures(failures []ShimFailure) error {
	errs := make([]error, 0, len(failures))
	for _, failure := range failures {
		errs = append(errs, failure.Err)
	}
	return errors.Join(errs...)
}

// ReportCreateFailures warns about each shim that could not be written,
// and says how to retry. A shim that is running can't be replaced on
// Windows, so the usual remedy is to run reshim once it has exited.
func ReportCreateFailures(failures []ShimFailure) {
	if len(failures) == 0 {
		return
	}
	for _, failure := range failures {
		ui.Warning("%v", failure.Err)
	}
	ui.Info("Run 'dtvem reshim' once nothing is using these shims")
}

// RuntimeShimInfo contains shim information for a single runtime
type RuntimeShimInfo struct {
	RuntimeName string
	Shims       []string
}

// RehashCallback is called before processing each runtime
// runtimeName is the internal name, displayName is the user-friendly name
type RehashCallback func(runtimeName, displayName string)

// RehashWithCallback regenerates all shims, calling the callback before each runtime
func (m *Manager) RehashWithCallback(callback RehashCallback) (*RehashResult, error) {
	paths := config.DefaultPaths()
	versionsDir := paths.Versions

	// Read all runtime directories
	entries, err := os.ReadDir(versionsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("no versions directory found - no runtimes installed yet")
		}
		return nil, fmt.Errorf("failed to read versions directory: %w", err)
	}

	// Collect shim-to-runtime mappings (shim name -> runtime name)
	shimMap := make(ShimMap)

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		runtimeName := entry.Name()

		// Check if this runtime has any versions installed
		runtimeVersionsDir := filepath.Join(versionsDir, runtimeName)
		versionEntries, err := os.ReadDir(runtimeVersionsDir)
		if err != nil {
			continue
		}

		// Skip if no versions installed
		hasVersions := false
		for _, ve := range versionEntries {
			if ve.IsDir() {
				hasVersions = true
				break
			}
		}
		if !hasVersions {
			continue
		}

		// Get display name from provider
		displayName := runtimeName
		if provider, err := runtimepkg.Get(runtimeName); err == nil {
			displayName = provider.DisplayName()
		}

		// Call the callback before processing this runtime
		if callback != nil {
			callback(runtimeName, displayName)
		}

		// For each installed version, scan for executables and record which
		// versions provide each shim so the runtime version check at
		// shim-invocation time can give an informed error.
		recordShim := func(shimName, version string) {
			entry := shimMap[shimName]
			entry.Runtime = runtimeName
			entry.Versions = appendUnique(entry.Versions, version)
			shimMap[shimName] = entry
		}

		for _, versionEntry := range versionEntries {
			if !versionEntry.IsDir() {
				continue
			}

			version := versionEntry.Name()
			versionDir := filepath.Join(runtimeVersionsDir, version)

			// Anything found on disk is recorded as a shim provided by
			// this version. We deliberately do NOT pre-populate the
			// provider's declared core shims (e.g. python3, pip3)
			// without checking the filesystem: an embeddable Windows
			// install may ship only python.exe, and asserting that
			// 3.8.9 "provides pip" when it doesn't would corrupt the
			// version-coverage data the shim uses to give users an
			// informed error.
			for _, exec := range DiscoverShimsForVersion(versionDir) {
				recordShim(exec, version)
			}
		}
	}

	if len(shimMap) == 0 {
		return nil, fmt.Errorf("no runtimes installed - nothing to reshim")
	}

	// Save the shim map cache. It lists every shim the scan found, even
	// one that fails to be written below: the cache records which runtime
	// owns each name, and a shim that could not be replaced usually still
	// exists on disk. One that does not exist shows up as drift in
	// doctor's shim-map check, which points at reshim again.
	if err := SaveShimMap(shimMap); err != nil {
		return nil, fmt.Errorf("failed to save shim map cache: %w", err)
	}

	shimsByRuntime, createFailures := m.createMappedShims(shimMap)

	// Delete shim files the scan above did not produce. This is only
	// reached when the scan found at least one executable: the
	// len(shimMap) == 0 check above returns early, so an empty scan —
	// which is the signal that something is wrong rather than that
	// everything was uninstalled — never wipes the shims directory.
	removed, pruneFailures := m.pruneOrphanShims(shimMap)

	return &RehashResult{
		ShimsByRuntime: shimsByRuntime,
		TotalShims:     len(shimMap) - len(createFailures),
		CreateFailures: createFailures,
		RemovedShims:   removed,
		PruneFailures:  pruneFailures,
	}, nil
}

// createMappedShims writes a shim file for every name in shimMap and
// returns the names created, grouped by the runtime that owns them, along
// with the shims that could not be written.
//
// Each shim is created on its own, as in CreateShims, so one that cannot
// be written (on Windows, one that is running) does not stop the rest,
// for any runtime. Names are created in sorted order so the outcome does
// not depend on map iteration order.
func (m *Manager) createMappedShims(shimMap ShimMap) (byRuntime map[string][]string, failures []ShimFailure) {
	names := make([]string, 0, len(shimMap))
	for name := range shimMap {
		names = append(names, name)
	}
	sort.Strings(names)

	failures = m.CreateShims(names)
	failed := make(map[string]bool, len(failures))
	for _, failure := range failures {
		failed[failure.Name] = true
	}

	byRuntime = make(map[string][]string)
	for _, name := range names {
		if failed[name] {
			continue
		}
		runtimeName := shimMap[name].Runtime
		byRuntime[runtimeName] = append(byRuntime[runtimeName], name)
	}

	return byRuntime, failures
}

// protectedShimNames are files that can legitimately live in the shims
// directory without being runtime shims, and so must never be pruned.
// Installs prior to 0.4 placed dtvem-shim itself in shims/ rather than
// bin/; deleting it would break every remaining shim on the machine.
var protectedShimNames = map[string]bool{
	"dtvem":      true,
	"dtvem-shim": true,
}

// pruneOrphanShims deletes shim files whose names are absent from the
// freshly-scanned shim map, returning the names removed and any that
// could not be.
//
// Reshim rebuilds the shim-map cache from the executables found in the
// installed runtime versions, but it used to only ever *add* shim files.
// A shim whose backing executable disappeared — a pip- or npm-installed
// tool that was later uninstalled, a runtime version that was removed,
// or a phantom shim created by an older dtvem that trusted the provider's
// static Shims() list over what shipped on disk — stayed in shims/
// forever. That left two user-visible failures: `dtvem doctor` reporting
// cache/disk drift that `dtvem reshim` could never resolve, and dead
// shims sitting early on PATH shadowing perfectly good system tools.
//
// Removal failures are collected rather than returned as an error. On
// Windows a shim that is currently executing cannot be deleted, and
// failing an entire reshim over one locked file would be a worse outcome
// than reporting it; doctor's shim-map check re-reports whatever drift
// remains.
func (m *Manager) pruneOrphanShims(keep ShimMap) (removed []string, failures []ShimFailure) {
	existing, err := m.ListShims()
	if err != nil {
		// The shims directory is unreadable. Rehash has already
		// recreated the shims it knows about, so leave the rest alone
		// rather than guessing at what is safe to delete.
		return nil, nil
	}

	for _, name := range existing {
		if _, wanted := keep[name]; wanted || protectedShimNames[name] {
			continue
		}

		// Only delete a file that is actually a shim binary, so an
		// unrelated file dropped into shims/ survives. On Windows that
		// means an .exe at the shim path: ListShims derives bare names
		// by trimming a trailing extension, so notes.txt surfaces as
		// "notes" and no notes.exe exists. On Unix, require the
		// executable bit — the same test findExecutables uses to decide
		// what is shimmable in the first place.
		info, statErr := os.Stat(config.ShimPath(name))
		if statErr != nil || info.IsDir() {
			continue
		}
		if runtime.GOOS != constants.OSWindows && info.Mode()&0111 == 0 {
			continue
		}

		if err := m.RemoveShim(name); err != nil {
			failures = append(failures, ShimFailure{Name: name, Err: err})
			continue
		}
		removed = append(removed, name)
	}

	sort.Strings(removed)
	return removed, failures
}

// Rehash regenerates all shims by scanning installed versions (no progress callback)
func (m *Manager) Rehash() (*RehashResult, error) {
	return m.RehashWithCallback(nil)
}

// appendUnique appends a string to a slice only if it's not already present
func appendUnique(slice []string, s string) []string {
	for _, existing := range slice {
		if existing == s {
			return slice
		}
	}
	return append(slice, s)
}

// copyFile copies a file from src to dst
func copyFile(src, dst string) error {
	// Open source file
	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = srcFile.Close() }()

	// Create destination file
	dstFile, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer func() { _ = dstFile.Close() }()

	// Copy contents
	if _, err := io.Copy(dstFile, srcFile); err != nil {
		return err
	}

	// Sync to ensure write is complete
	return dstFile.Sync()
}

// RuntimeShims returns the list of shim names for a given runtime
// For example, Python would return ["python", "python3", "pip", "pip3"]
// This queries the runtime provider for its shims, eliminating the need
// for a central hardcoded mapping.
func RuntimeShims(runtimeName string) []string {
	// Get provider from registry
	provider, err := runtimepkg.Get(runtimeName)
	if err != nil {
		// If provider not found, default to just the runtime name
		return []string{runtimeName}
	}

	// Return the provider's shims
	return provider.Shims()
}

// DiscoverShimsForVersion scans an installed runtime version's directory tree
// and returns the executable base names that should be shimmed.
//
// versionDir is the absolute path to a single version's install directory
// (e.g., ~/.dtvem/versions/python/3.14.2). The same directories `Rehash`
// walks are scanned here: `bin/` always, plus the root and `Scripts/` on
// Windows. Missing directories are not an error — they just contribute no
// names — so callers can use this on any layout without pre-checking.
//
// The intersection-with-provider-declarations is deliberately omitted:
// reshim registers every executable it finds (pip-installed tools, npm-
// installed binaries, version-suffixed names like pip3.14), and install
// should match that policy so reshim doesn't surprise the user by adding
// or removing shims that the install command didn't.
//
// Returns names sorted alphabetically so callers get stable output across
// runs (filesystem iteration order is not guaranteed).
func DiscoverShimsForVersion(versionDir string) []string {
	seen := make(map[string]struct{})
	scan := func(dir string) {
		execs, err := findExecutables(dir)
		if err != nil {
			return
		}
		for _, e := range execs {
			seen[e] = struct{}{}
		}
	}

	scan(filepath.Join(versionDir, "bin"))

	if runtime.GOOS == constants.OSWindows {
		scan(versionDir)
		scan(filepath.Join(versionDir, "Scripts"))
	}

	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// findExecutables scans a directory for executable files and returns their base names
func findExecutables(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	executables := make([]string, 0)

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		name := entry.Name()

		// On Windows, check for executable extensions
		if runtime.GOOS == constants.OSWindows {
			ext := filepath.Ext(name)
			if ext == constants.ExtExe || ext == constants.ExtCmd || ext == constants.ExtBat {
				// Remove extension for shim name
				baseName := name[:len(name)-len(ext)]
				executables = append(executables, baseName)
			}
		} else {
			// On Unix, check if file has executable bit
			info, err := entry.Info()
			if err != nil {
				continue
			}

			// Check if executable by owner, group, or others
			mode := info.Mode()
			if mode&0111 != 0 {
				executables = append(executables, name)
			}
		}
	}

	return executables, nil
}
