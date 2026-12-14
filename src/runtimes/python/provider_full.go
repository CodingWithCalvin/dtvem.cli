//go:build !shim

// This file holds the "full half" of the Python provider: methods that
// install, list, migrate, and otherwise touch the network or extract archives.
// Excluded from shim builds so the shim binary doesn't link net/http, sevenzip,
// klauspost/compress, brotli, lz4, xz, embedded manifests, etc.
package python

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"

	"github.com/CodingWithCalvin/dtvem.cli/src/internal/config"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/constants"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/download"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/manifest"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/pth"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/runtime"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/shim"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/ui"
)

// downloadAndExtract downloads and extracts the Python archive, checking it
// against expectedSHA256 unless that is empty.
func (p *Provider) downloadAndExtract(version, downloadURL, archiveName, expectedSHA256 string) (extractDir string, cleanup func(), err error) {
	ui.Progress("Downloading from %s", downloadURL)

	tempDir, err := config.CreateStagingDir("python", version)
	if err != nil {
		return "", nil, fmt.Errorf("failed to create temp directory: %w", err)
	}

	cleanupFunc := func() { _ = os.RemoveAll(tempDir) }

	archivePath := filepath.Join(tempDir, archiveName)
	if expectedSHA256 != "" {
		err = download.FileVerified(downloadURL, archivePath, expectedSHA256)
	} else {
		err = download.File(downloadURL, archivePath)
	}
	if err != nil {
		cleanupFunc()
		return "", nil, fmt.Errorf("failed to download: %w", err)
	}

	extractDir = filepath.Join(tempDir, "extracted")
	spinner := ui.NewSpinner("Extracting archive...")
	spinner.Start()

	var extractErr error
	if strings.HasSuffix(archiveName, ".zip") {
		extractErr = download.ExtractZip(archivePath, extractDir)
	} else if strings.HasSuffix(archiveName, ".tar.gz") {
		extractErr = download.ExtractTarGz(archivePath, extractDir)
	} else {
		extractErr = fmt.Errorf("unsupported archive format: %s", archiveName)
	}

	if extractErr != nil {
		spinner.Error("Extraction failed")
		cleanupFunc()
		return "", nil, fmt.Errorf("failed to extract: %w", extractErr)
	}

	spinner.Success("Extraction complete")
	return extractDir, cleanupFunc, nil
}

// determineSourceDir determines the source directory from extracted archive.
func determineSourceDir(extractDir string) string {
	// python-build-standalone: files are in python/ subdirectory (all platforms)
	pythonSubdir := filepath.Join(extractDir, "python")
	if _, err := os.Stat(pythonSubdir); err == nil {
		return pythonSubdir
	}

	// Fallback: use extractDir if python/ doesn't exist
	// (e.g., Windows embeddable packages from python.org have files in root)
	return extractDir
}

// installPipIfNeeded ensures pip is properly installed and accessible.
// On Windows, pip may be missing (python.org embeddable) or have broken
// executables (python-build-standalone with embedded build paths).
// Running ensurepip --default-pip --upgrade creates working pip executables.
func (p *Provider) installPipIfNeeded(version string) {
	if goruntime.GOOS == constants.OSWindows {
		pipSpinner := ui.NewSpinner("Configuring pip...")
		pipSpinner.Start()
		if err := p.installPip(version); err != nil {
			pipSpinner.Warning("Failed to configure pip")
			ui.Info("To install pip manually, run:")
			ui.Info("  python -m ensurepip --default-pip --upgrade")
		} else {
			pipSpinner.Success("pip configured successfully")
		}
	} else {
		// python-build-standalone includes pip on Unix
		ui.Success("pip included")
	}
}

// Install downloads and installs a specific version: its default build in
// the manifest, which is python-build-standalone's wherever it has one.
func (p *Provider) Install(version string) error {
	return p.install(version, "")
}

// InstallSigned downloads and installs python.org's build of a version,
// whose executables carry the Python Software Foundation's Authenticode
// signature. It fails with a *runtime.NoSignedBuildError when the manifest
// has no python.org build of the version for this platform.
func (p *Provider) InstallSigned(version string) error {
	if !p.SignedBuildsSupported() {
		return fmt.Errorf("signed Python builds are only offered on Windows")
	}
	return p.install(version, manifest.BuildPythonOrg)
}

// install installs the named build of a version, or its default build when
// build is empty.
func (p *Provider) install(version, build string) error {
	ui.Debug("Starting Python installation for version %s (build %q)", version, build)

	if err := config.EnsureDirectories(); err != nil {
		return fmt.Errorf("failed to create dtvem directories: %w", err)
	}

	if installed, _ := p.IsInstalled(version); installed {
		return p.alreadyInstalledError(version, build)
	}

	if build == "" {
		ui.Header("Installing Python v%s...", version)
	} else {
		ui.Header("Installing Python v%s (%s build)...", version, build)
	}

	m, err := manifest.DefaultSource().GetManifest("python")
	if err != nil {
		return fmt.Errorf("failed to get download URL: failed to load manifest: %w", err)
	}
	dl, err := selectDownload(m, version, manifest.CurrentPlatform(), build)
	if err != nil {
		if build == "" {
			return fmt.Errorf("failed to get download URL: %w", err)
		}
		return err
	}
	archiveName := filepath.Base(dl.URL)
	ui.Debug("Download URL: %s", dl.URL)
	ui.Debug("Archive name: %s", archiveName)

	// Only a build asked for by name is checked against the manifest's
	// checksum, so a default install downloads exactly as it always has.
	expectedSHA256 := ""
	if build != "" {
		expectedSHA256 = dl.SHA256
	}
	extractDir, cleanup, err := p.downloadAndExtract(version, dl.URL, archiveName, expectedSHA256)
	if err != nil {
		return err
	}
	defer cleanup()

	sourceDir := determineSourceDir(extractDir)
	ui.Debug("Source directory: %s", sourceDir)

	installPath := config.RuntimeVersionPath("python", version)
	ui.Debug("Install path: %s", installPath)

	if err := os.MkdirAll(filepath.Dir(installPath), 0755); err != nil {
		return fmt.Errorf("failed to create install directory: %w", err)
	}

	ui.Debug("Moving files from %s to %s", sourceDir, installPath)
	if err := os.Rename(sourceDir, installPath); err != nil {
		return fmt.Errorf("failed to move to install location: %w", err)
	}

	if err := writeBuildMarker(installPath, dl); err != nil {
		ui.Warning("Could not record which build Python %s came from: %v", version, err)
	}

	// Install/configure pip first (so executables exist before creating shims)
	p.installPipIfNeeded(version)

	shimSpinner := ui.NewSpinner("Creating shims...")
	shimSpinner.Start()
	shimFailures, err := p.createShims(version)
	if err != nil {
		shimSpinner.Error("Failed to create shims")
		return fmt.Errorf("failed to create shims: %w", err)
	}
	if len(shimFailures) > 0 {
		// The version is installed; a shim that could not be written
		// (on Windows, one that is running) is retried by reshim.
		shimSpinner.Warning("Some shims could not be created")
		shim.ReportCreateFailures(shimFailures)
	} else {
		shimSpinner.Success("Shims created")
	}

	ui.Success("Python v%s installed successfully", version)
	ui.Info("Location: %s", installPath)

	return nil
}

// createShims creates shims for Python executables and registers them in the
// shim-map cache so subsequent shim invocations resolve via O(1) lookup rather
// than falling back to the provider registry. The version is recorded in the
// cache so the shim can detect when an active runtime version is one that
// does not provide a given executable.
//
// The shim list is derived from disk (the same scan reshim uses), not from
// the provider's static Shims() declaration. That keeps install and reshim
// honest about which executables actually exist: on Windows the upstream
// python-build-standalone tarball ships only python.exe / pythonw.exe — no
// python3.exe, no pip.exe — so the static list would create phantom shims
// (python3, pip3) that error at invocation time. Pip executables only
// appear in Scripts/ after installPipIfNeeded succeeds, and scanning here
// ensures they're picked up when present and silently skipped when not.
//
// Shims that could not be written are returned rather than failing the
// install; see shim.Manager.CreateShimsForRuntime.
func (p *Provider) createShims(version string) ([]shim.ShimFailure, error) {
	manager, err := shim.NewManager()
	if err != nil {
		return nil, err
	}

	versionDir := config.RuntimeVersionPath("python", version)
	shimNames := shim.DiscoverShimsForVersion(versionDir)
	if len(shimNames) == 0 {
		return nil, fmt.Errorf("no executables found in %s", versionDir)
	}

	return manager.CreateShimsForRuntime("python", version, shimNames)
}

// installPip ensures pip is properly installed with working executables.
// This handles two scenarios:
//  1. python.org embeddable packages: pip is not included, needs ensurepip
//  2. python-build-standalone: pip module is pre-installed but no console
//     scripts exist in Scripts/, so we must force-reinstall the bundled
//     wheel to materialize pip.exe / pip3.exe / pip3.X.exe.
//
// The two-step order matters: ensurepip first guarantees the pip module
// is importable, then the force-reinstall guarantees the .exe scripts
// exist. Either step alone is insufficient for python-build-standalone
// on Windows.
func (p *Provider) installPip(version string) error {
	pythonPath, err := p.ExecutablePath(version)
	if err != nil {
		return fmt.Errorf("could not find python executable: %w", err)
	}

	installPath := config.RuntimeVersionPath("python", version)

	// python.org embeddable packages ship a ._pth file that runs Python in
	// isolated mode: no script directory on sys.path, PYTHONPATH ignored,
	// site-packages off. Turning it off makes the install behave like a
	// regular one. Full builds have no ._pth file.
	if disabled, err := pth.Disable(installPath); err != nil {
		ui.Warning("Could not disable the ._pth file in %s: %v", installPath, err)
		ui.Info("Python %s will run in isolated mode until it is renamed to <name>._pth.disabled", version)
	} else if len(disabled) > 0 {
		ui.Debug("Disabled %v so Python %s runs as a regular install", disabled, version)
	}

	// Step 1: ensurepip bootstraps the pip module on distributions that
	// ship without one (python.org embeddable). It's a no-op on python-
	// build-standalone because pip is already in site-packages with a
	// matching version — pip's "already satisfied" short-circuit
	// silently skips the install AND the .exe entry-point generation,
	// which is why a separate force-reinstall step is needed below.
	cmd := exec.Command(pythonPath, "-m", "ensurepip", "--default-pip", "--upgrade")
	cmd.Dir = installPath
	output, err := cmd.CombinedOutput()
	if err != nil {
		ui.Debug("ensurepip failed: %v\nOutput: %s", err, string(output))
		return p.installPipWithGetPip(version, pythonPath, installPath)
	}

	// Step 2: Force-reinstall pip from the bundled wheel so the .exe
	// entry-point scripts land in Scripts/. ensurepip doesn't expose a
	// --force flag, so we bypass it and feed the wheel directly to pip
	// with --force-reinstall. Offline (--no-index) and self-contained
	// (--no-deps), so no network access and no surprise upgrades.
	//
	// Best-effort: if the bundled wheel isn't where we expect (some
	// minimal distributions strip ensurepip's _bundled/ directory),
	// fall through with whatever ensurepip produced. The user-facing
	// installPipIfNeeded warns anyway when the eventual Scripts/ scan
	// turns up nothing.
	if err := p.materializePipScripts(pythonPath, installPath); err != nil {
		ui.Debug("force-reinstall of bundled pip wheel failed: %v", err)
	}

	return nil
}

// materializePipScripts force-reinstalls pip from the bundled wheel that
// ships under Lib/ensurepip/_bundled. This is the step that actually
// creates Scripts/pip.exe, Scripts/pip3.exe, and Scripts/pip3.X.exe.
//
// Why this is necessary: ensurepip --upgrade internally runs
// `pip install --upgrade --no-index --find-links <tmpdir>` against the
// bundled wheel. When the installed pip version equals the bundled
// version (the default state of every python-build-standalone Windows
// install), pip prints "Requirement already satisfied" and skips —
// including skipping the entry-point .exe script generation, even
// though that's what the caller actually wanted. ensurepip exposes no
// --force flag, so we have to feed the wheel directly to pip with
// --force-reinstall to bypass the short-circuit.
//
// Returns an error only if the bundled wheel can't be found or the pip
// invocation itself failed; the caller treats this as best-effort.
func (p *Provider) materializePipScripts(pythonPath, installPath string) error {
	bundledDir := filepath.Join(installPath, "Lib", "ensurepip", "_bundled")
	wheel, err := findBundledPipWheel(bundledDir)
	if err != nil {
		return err
	}

	cmd := exec.Command(pythonPath, "-m", "pip", "install",
		"--no-index", "--no-deps", "--force-reinstall", wheel)
	cmd.Dir = installPath
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("pip install --force-reinstall %s: %w\nOutput: %s",
			wheel, err, string(output))
	}
	return nil
}

// findBundledPipWheel returns the path to the pip wheel that ships
// alongside ensurepip (Lib/ensurepip/_bundled/pip-*.whl). The directory
// is part of the CPython stdlib distribution and is present on every
// build the upstream project produces, including python-build-standalone
// and the official Windows installers, but minimal redistributions
// (e.g., python.org embeddable) may strip it.
//
// Returns an error when the directory is missing or contains no
// pip-*.whl entry so callers can fall back cleanly.
func findBundledPipWheel(bundledDir string) (string, error) {
	matches, err := filepath.Glob(filepath.Join(bundledDir, "pip-*.whl"))
	if err != nil {
		return "", fmt.Errorf("glob bundled pip wheel: %w", err)
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("no bundled pip wheel found in %s", bundledDir)
	}
	return matches[0], nil
}

// installPipWithGetPip is a fallback method that downloads and runs get-pip.py.
// Used when ensurepip fails (e.g., ensurepip module missing or corrupted).
func (p *Provider) installPipWithGetPip(version, pythonPath, installPath string) error {
	ui.Debug("Falling back to get-pip.py")

	getPipURL := p.getPipURL(version)
	getPipPath := filepath.Join(installPath, "get-pip.py")
	if err := download.File(getPipURL, getPipPath); err != nil {
		return fmt.Errorf("failed to download get-pip.py: %w", err)
	}
	defer func() { _ = os.Remove(getPipPath) }()

	cmd := exec.Command(pythonPath, getPipPath)
	cmd.Dir = installPath
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed to run get-pip.py: %w\nOutput: %s", err, string(output))
	}

	return nil
}

// getPipURL returns the appropriate get-pip.py URL for the given Python version.
// Older Python versions (3.9 and below) require version-specific URLs since the
// main get-pip.py no longer supports end-of-life Python versions.
func (p *Provider) getPipURL(version string) string {
	parts := strings.Split(version, ".")
	if len(parts) >= 2 && parts[0] == "3" {
		// The main get-pip.py requires Python 3.10+; older versions
		// have their own under /pip/3.x/.
		minor, err := strconv.Atoi(parts[1])
		if err == nil && minor <= 9 {
			return fmt.Sprintf("https://bootstrap.pypa.io/pip/%s.%s/get-pip.py", parts[0], parts[1])
		}
	}
	return "https://bootstrap.pypa.io/get-pip.py"
}

// Uninstall removes an installed version.
func (p *Provider) Uninstall(version string) error {
	// TODO: Implement Python uninstallation
	return fmt.Errorf("not yet implemented")
}

// ListInstalled returns all installed Python versions.
func (p *Provider) ListInstalled() ([]runtime.InstalledVersion, error) {
	paths := config.DefaultPaths()
	pythonVersionsDir := filepath.Join(paths.Versions, "python")

	if _, err := os.Stat(pythonVersionsDir); os.IsNotExist(err) {
		return []runtime.InstalledVersion{}, nil
	}

	entries, err := os.ReadDir(pythonVersionsDir)
	if err != nil {
		return nil, fmt.Errorf("failed to read versions directory: %w", err)
	}

	versions := make([]runtime.InstalledVersion, 0)
	for _, entry := range entries {
		if entry.IsDir() {
			versions = append(versions, runtime.InstalledVersion{
				Version:     runtime.NewVersion(entry.Name()),
				InstallPath: filepath.Join(pythonVersionsDir, entry.Name()),
				IsGlobal:    false, // TODO: Check if this is the global version
			})
		}
	}

	return versions, nil
}

// ListAvailable returns all available Python versions.
func (p *Provider) ListAvailable() ([]runtime.AvailableVersion, error) {
	m, err := manifest.DefaultSource().GetManifest("python")
	if err != nil {
		return nil, fmt.Errorf("failed to load manifest: %w", err)
	}

	platform := manifest.CurrentPlatform()
	versionStrings := m.ListAvailableVersions(platform)

	versions := make([]runtime.AvailableVersion, 0, len(versionStrings))
	for _, v := range versionStrings {
		versions = append(versions, runtime.AvailableVersion{
			Version: runtime.NewVersion(v),
		})
	}

	runtime.SortVersionsDesc(versions)

	return versions, nil
}

// GlobalVersion returns the globally configured version.
func (p *Provider) GlobalVersion() (string, error) {
	return config.GlobalVersion("python")
}

// SetGlobalVersion sets the global default version.
func (p *Provider) SetGlobalVersion(version string) error {
	return config.SetGlobalVersion("python", version)
}

// LocalVersion returns the locally configured version.
func (p *Provider) LocalVersion() (string, error) {
	version, err := config.ResolveVersion("python")
	if err != nil {
		return "", err
	}
	return version, nil
}

// SetLocalVersion sets the local version for current directory.
func (p *Provider) SetLocalVersion(version string) error {
	return config.SetLocalVersion("python", version)
}

// CurrentVersion returns the currently active version.
func (p *Provider) CurrentVersion() (string, error) {
	return config.ResolveVersion("python")
}

// DetectInstalled scans the system for existing Python installations.
// Detection is handled by migration providers in src/migrations/; this
// method returns empty to avoid duplicate code.
func (p *Provider) DetectInstalled() ([]runtime.DetectedVersion, error) {
	return []runtime.DetectedVersion{}, nil
}

// GlobalPackages detects globally installed pip packages.
func (p *Provider) GlobalPackages(installPath string) ([]string, error) {
	pipPath := findPipInInstall(installPath)
	if pipPath == "" {
		return nil, fmt.Errorf("pip not found in installation")
	}

	cmd := exec.Command(pipPath, "list", "--format=json")
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to list pip packages: %w", err)
	}

	var packages []struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}

	if err := json.Unmarshal(output, &packages); err != nil {
		return nil, fmt.Errorf("failed to parse pip list output: %w", err)
	}

	packageNames := make([]string, 0, len(packages))
	for _, pkg := range packages {
		name := strings.ToLower(pkg.Name)
		if name != pipName && name != "setuptools" && name != "wheel" {
			packageNames = append(packageNames, pkg.Name)
		}
	}

	return packageNames, nil
}

// InstallGlobalPackages reinstalls global packages to a specific version.
func (p *Provider) InstallGlobalPackages(version string, packages []string) error {
	if len(packages) == 0 {
		return nil
	}

	execPath, err := p.ExecutablePath(version)
	if err != nil {
		return err
	}

	installDir := filepath.Dir(execPath)
	pipPath := findPipInInstall(installDir)
	if pipPath == "" {
		return fmt.Errorf("pip not found in installation")
	}

	args := append([]string{"install"}, packages...)
	cmd := exec.Command(pipPath, args...)

	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("pip install failed: %w\n%s", err, string(output))
	}

	return nil
}

// ManualPackageInstallCommand returns the command for manually installing packages.
func (p *Provider) ManualPackageInstallCommand(packages []string) string {
	if len(packages) == 0 {
		return ""
	}
	return fmt.Sprintf("pip install %s", strings.Join(packages, " "))
}

// findPipInInstall finds the pip executable in an installation directory.
func findPipInInstall(installDir string) string {
	searchPaths := []string{
		installDir,
		filepath.Join(installDir, "bin"),
		filepath.Join(installDir, "Scripts"),
		filepath.Join(installDir, "..", "Scripts"),
	}

	if goruntime.GOOS == constants.OSWindows {
		for _, searchPath := range searchPaths {
			exePath := filepath.Join(searchPath, "pip.exe")
			if _, err := os.Stat(exePath); err == nil {
				return exePath
			}
		}
	} else {
		for _, searchPath := range searchPaths {
			execPath := filepath.Join(searchPath, "pip")
			if _, err := os.Stat(execPath); err == nil {
				return execPath
			}
		}
	}

	return ""
}
