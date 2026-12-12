package cmd

import (
	"fmt"
	"sort"
	"strings"

	"github.com/CodingWithCalvin/dtvem.cli/src/internal/config"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/runtime"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/shim"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/tui"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/ui"
	"github.com/spf13/cobra"
)

var reshimCmd = &cobra.Command{
	Use:   "reshim",
	Short: "Regenerate shim binaries",
	Long: `Regenerate shim binaries for all installed runtime versions.

This command scans all installed runtimes and creates shims for their executables.
It also removes orphan shims — leftover shims whose executable is no longer
provided by any installed version, such as a pip or npm package that has since
been uninstalled.

Run this command after installing new versions or if shims become corrupted.

Example:
  dtvem reshim`,
	Run: func(cmd *cobra.Command, args []string) {
		// Ensure directories exist
		if err := config.EnsureDirectories(); err != nil {
			ui.Error("Failed to create directories: %v", err)
			return
		}

		// Create shim manager
		manager, err := shim.NewManager()
		if err != nil {
			ui.Error("%v", err)
			ui.Info("Note: Make sure dtvem-shim executable is built and available")
			return
		}

		// Collect display names as we process
		displayNames := make(map[string]string)

		// Regenerate shims with per-runtime progress. The callback runs
		// while installed versions are scanned; every shim is written
		// after the scan, so the message must not claim more than that.
		result, err := manager.RehashWithCallback(func(runtimeName, displayName string) {
			displayNames[runtimeName] = displayName
			ui.Info("Scanning %s...", displayName)
		})

		if err != nil {
			fmt.Println()
			ui.Error("%v", err)
			return
		}

		fmt.Println()

		// Every shim can fail to be written (all of them running, say);
		// an empty table and "Created 0 shims" would read as success.
		if result.TotalShims > 0 {
			printCreatedShims(result)
		}

		reportShimCreateFailures(result.CreateFailures)

		if len(result.RemovedShims) > 0 {
			ui.Info("Removed %d orphan shim(s): %s",
				len(result.RemovedShims), strings.Join(result.RemovedShims, ", "))
		}

		// A shim that is running right now can't be deleted on Windows.
		// Name each one so the user knows what to retry rather than
		// seeing doctor keep reporting drift with no explanation.
		for _, failure := range result.PruneFailures {
			ui.Warning("Could not remove orphan shim '%s': %v", failure.Name, failure.Err)
		}
	},
}

// printCreatedShims shows the shims a rehash created as a table, one row
// per runtime, followed by a summary line.
func printCreatedShims(result *shim.RehashResult) {
	table := tui.NewTable("Runtime", "Shims")
	table.SetTitle("Shims Created")

	// Sort runtime names for consistent output
	runtimeNames := make([]string, 0, len(result.ShimsByRuntime))
	for name := range result.ShimsByRuntime {
		runtimeNames = append(runtimeNames, name)
	}
	sort.Strings(runtimeNames)

	for _, runtimeName := range runtimeNames {
		shims := result.ShimsByRuntime[runtimeName]
		sort.Strings(shims)

		// Get display name from provider
		displayName := runtimeName
		if provider, err := runtime.Get(runtimeName); err == nil {
			displayName = provider.DisplayName()
		} else if len(displayName) > 0 {
			// Capitalize first letter as fallback
			displayName = strings.ToUpper(displayName[:1]) + displayName[1:]
		}

		// Format shims list (truncate if too long)
		shimList := strings.Join(shims, ", ")
		if len(shimList) > 60 {
			shimList = shimList[:57] + "..."
		}

		table.AddRow(displayName, shimList)
	}

	fmt.Println(table.Render())
	fmt.Println()
	ui.Success("Created %d shims for %d runtime(s)", result.TotalShims, len(result.ShimsByRuntime))
}

// reportShimCreateFailures names each shim a rehash could not write, and
// how to retry. A shim that is running can't be replaced on Windows, so
// the usual remedy is to run reshim again once it has exited.
func reportShimCreateFailures(failures []shim.ShimFailure) {
	if len(failures) == 0 {
		return
	}
	for _, failure := range failures {
		ui.Warning("%v", failure.Err)
	}
	ui.Info("Run 'dtvem reshim' once nothing is using these shims")
}

func init() {
	rootCmd.AddCommand(reshimCmd)
}
