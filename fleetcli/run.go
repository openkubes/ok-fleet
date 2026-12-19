// Package fleetcli provides the shared standalone fleet command.
package fleetcli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/config"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/resource"
	"github.com/openkubes/ok-fleet/internal/tui"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Run executes the fleet command using ordinary terminal streams and a caller
// owned lifetime. It requires no OpenKubes Runtime initialization.
func Run(ctx context.Context, args []string, input io.Reader, output io.Writer, productName string) error {
	if productName == "" {
		productName = "OK Fleet"
	}
	var paths fleet.Inputs
	flags := flag.NewFlagSet("fleet", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	configPath := flags.String("config", "", "Fleet configuration file")
	flags.Func("kubeconfig", "Approved kubeconfig file, repeatable", func(s string) error {
		if s == "" {
			return errors.New("empty path")
		}
		paths.Files = append(paths.Files, s)
		return nil
	})
	flags.Func("directory", "Approved directory of kubeconfigs, repeatable", func(s string) error {
		if s == "" {
			return errors.New("empty path")
		}
		paths.Directories = append(paths.Directories, s)
		return nil
	})
	flags.Func("alias", "Alias in the form NAME=FILE#CONTEXT, repeatable", func(s string) error {
		name, spec, ok := strings.Cut(s, "=")
		file, key, scoped := strings.Cut(spec, "#")
		if !ok || !scoped || name == "" || file == "" || key == "" {
			return errors.New("invalid alias")
		}
		paths.Aliases = append(paths.Aliases, fleet.Alias{Name: name, File: file, Context: key})
		return nil
	})
	flags.Func("allow-crd", "Allow one served custom resource in the form GROUP/VERSION/RESOURCE@SCOPE", func(s string) error {
		if len(paths.Custom) >= 8 {
			return errors.New("custom resource allowlist exceeds eight entries")
		}
		key, err := resource.ParseCustomKey(s)
		if err == nil {
			paths.Custom = append(paths.Custom, key)
		}
		return err
	})
	var gpuNamespaces []string
	flags.Func("gpu-metrics-namespace", "Namespace trusted for GPU exporters, repeatable", func(s string) error {
		if len(gpuNamespaces) >= 8 || len(validation.IsDNS1123Label(s)) != 0 {
			return errors.New("invalid GPU metrics namespace")
		}
		gpuNamespaces = append(gpuNamespaces, s)
		return nil
	})
	nearLimit := flags.Int64("near-limit", 90, "Near-limit filter percentage")
	warn := flags.Int64("utilization-warn", 70, "Utilization warning percentage")
	critical := flags.Int64("utilization-critical", 90, "Utilization critical percentage")
	ascii := flags.Bool("ascii", false, "Use ASCII for utilization bars and the signet")
	noBranding := flags.Bool("no-branding", false, "Hide the OpenKubes signet")
	logTail := flags.Int("log-tail", 100, "Initial Pod log tail length")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(output, productName+" · One Terminal. Any Cluster.")
		fmt.Fprintln(output, "  --config FILE              Fleet configuration (default ~/.config/ok2/config.yaml)")
		fmt.Fprintln(output, "  config COMMAND             init, add, list, remove or validate")
		fmt.Fprintln(output, "  --kubeconfig FILE          Add a configured kubeconfig file (repeatable, in precedence order)")
		fmt.Fprintln(output, "  --directory DIR            Scan the immediate entries of an approved directory")
		fmt.Fprintln(output, "  --alias NAME=FILE#CONTEXT   Label an exact file and context")
		fmt.Fprintln(output, "  --allow-crd GROUP/VERSION/RESOURCE@SCOPE   Allow a served custom resource")
		fmt.Fprintln(output, "  --near-limit PERCENT       Set the near-limit filter threshold (default 90)")
		fmt.Fprintln(output, "  --utilization-warn PERCENT      Mark warning utilization (default 70)")
		fmt.Fprintln(output, "  --utilization-critical PERCENT  Mark critical utilization (default 90)")
		fmt.Fprintln(output, "  --ascii                         Use ASCII for utilization bars and the signet")
		fmt.Fprintln(output, "  --no-branding                   Hide the OpenKubes signet")
		fmt.Fprintln(output, "  --log-tail LINES                Initial Pod log tail length (default 100)")
		fmt.Fprintln(output, "  --gpu-metrics-namespace NS      Trust GPU exporters (DCGM, HAMi monitor) in NS (repeatable)")
		return nil
	}
	if err != nil || *logTail < 1 || *logTail > kube.MaxLogTail || *nearLimit < 1 || *nearLimit > 10000 ||
		*warn < 1 || *critical <= *warn || *critical > 10000 {
		return errors.New("Invalid options. Use --help for the supported flags.")
	}
	home, _ := os.UserHomeDir()
	store, err := config.NewStore(*configPath, home)
	if err != nil {
		return err
	}
	if flags.NArg() > 0 {
		if flags.Arg(0) == "config" {
			return runConfig(ctx, store, flags.Args()[1:], output)
		}
		return errors.New("Unknown command. Use --help for the supported options.")
	}
	preferShell := len(paths.Files) != 0
	if len(paths.Files)+len(paths.Directories) == 0 {
		paths.Files = defaultSources()
		preferShell = os.Getenv("KUBECONFIG") != ""
	}
	model := tui.New(ctx, app.NewWithConfig(paths, store, *configPath != "", preferShell), headerBrand(productName))
	model.SetNearLimit(*nearLimit)
	model.SetGPUMetricsNamespaces(gpuNamespaces)
	model.SetLogTail(*logTail)
	model.SetUtilizationThresholds(*warn, *critical)
	model.SetASCII(*ascii || asciiLocale())
	model.SetBranding(!*noBranding)
	defer model.Close()
	program := tea.NewProgram(model, tea.WithContext(ctx), tea.WithInput(input), tea.WithOutput(output), tea.WithoutSignalHandler())
	if _, err := program.Run(); err != nil && ctx.Err() == nil {
		return errors.New("Could not run the terminal interface.")
	}
	return nil
}

func defaultSources() []string {
	if paths := os.Getenv("KUBECONFIG"); paths != "" {
		return slices.DeleteFunc(filepath.SplitList(paths), func(path string) bool { return path == "" })
	}
	if home, err := os.UserHomeDir(); err == nil {
		return []string{filepath.Join(home, ".kube", "config")}
	}
	return nil
}

func asciiLocale() bool {
	for _, key := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if locale := os.Getenv(key); locale != "" {
			return locale == "C" || locale == "POSIX"
		}
	}
	return false
}

// headerBrand is the global TUI header brand. Only the header carries the
// organisation name; the product name, CLI help line and tagline stay as given.
func headerBrand(productName string) string { return "OpenKubes " + productName }
