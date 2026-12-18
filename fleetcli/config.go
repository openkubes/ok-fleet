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

	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/config"
	"github.com/openkubes/ok-fleet/internal/fleet"
)

const configUsage = `Usage
  ok2 [--config FILE] config init
  ok2 [--config FILE] config add [--context NAME] [--auto-connect] [--active] NAME KUBECONFIG
  ok2 [--config FILE] config list
  ok2 [--config FILE] config remove NAME
  ok2 [--config FILE] config validate
`

func runConfig(ctx context.Context, store config.Store, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprint(out, configUsage)
		return nil
	}
	var err error
	switch args[0] {
	case "init":
		if len(args) != 1 {
			return errors.New("Usage: ok2 config init")
		}
		err = store.Init(config.Config{Version: config.Version})
		if err == nil {
			fmt.Fprintln(out, "Created", store.Path)
		}
	case "add":
		err = addCluster(store, args[1:], out)
	case "list", "validate":
		if len(args) != 1 {
			return fmt.Errorf("Usage: ok2 config %s", args[0])
		}
		if args[0] == "list" {
			err = listClusters(store, out)
		} else {
			err = validateClusters(ctx, store, out)
		}
	case "remove":
		if len(args) != 2 {
			return errors.New("Usage: ok2 config remove NAME")
		}
		err = removeCluster(store, args[1], out)
	default:
		return errors.New("Unknown config command. Use ok2 config --help")
	}
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("Fleet configuration is missing at %s. Run config init first", store.Path)
	}
	return err
}

func addCluster(store config.Store, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("config add", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	contextName := flags.String("context", "", "Context from this kubeconfig")
	auto := flags.Bool("auto-connect", false, "Connect this target on startup")
	active := flags.Bool("active", false, "Set this as the default active cluster")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(out, configUsage)
		return nil
	}
	if err != nil || flags.NArg() != 2 {
		return errors.New("Usage: ok2 config add [--context NAME] [--auto-connect] [--active] NAME KUBECONFIG")
	}
	path := flags.Arg(1)
	if strings.TrimSpace(path) == "" {
		return errors.New("kubeconfig path is empty")
	}
	if strings.HasPrefix(path, "~/") {
		path, err = store.Resolve(path)
	} else if !strings.Contains(path, "://") && !strings.HasPrefix(path, "~") {
		path, err = filepath.Abs(path)
	}
	if err != nil {
		return errors.New("could not resolve the kubeconfig path")
	}
	entry := config.Cluster{Name: flags.Arg(0), Kubeconfig: path, Context: *contextName, AutoConnect: *auto}
	err = store.Update(func(c *config.Config) error {
		c.Clusters = append(c.Clusters, entry)
		if *active {
			c.Active = entry.Name
		}
		return nil
	})
	if err == nil {
		fmt.Fprintln(out, "Added", entry.Name)
	}
	return err
}

func removeCluster(store config.Store, name string, out io.Writer) error {
	err := store.Update(func(c *config.Config) error {
		i := slices.IndexFunc(c.Clusters, func(cluster config.Cluster) bool { return cluster.Name == name })
		if i < 0 {
			return errors.New("No configured cluster by that name")
		}
		c.Clusters = slices.Delete(c.Clusters, i, i+1)
		if c.Active == name {
			c.Active = ""
		}
		return nil
	})
	if err == nil {
		fmt.Fprintln(out, "Removed", name)
	}
	return err
}

func listClusters(store config.Store, out io.Writer) error {
	c, err := store.Load()
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "Fleet file", store.Path)
	if c.Active != "" {
		fmt.Fprintln(out, "Default active", c.Active)
	}
	if len(c.Clusters) == 0 {
		fmt.Fprintln(out, "No configured clusters.")
	}
	for _, cluster := range c.Clusters {
		contextName := cluster.Context
		if contextName == "" {
			contextName = "(file current-context)"
		}
		fmt.Fprintf(out, "%s\t%s\t%s\tauto-connect=%t\n", cluster.Name, cluster.Kubeconfig, contextName, cluster.AutoConnect)
	}
	return nil
}

func validateClusters(ctx context.Context, store config.Store, out io.Writer) error {
	if _, err := store.Load(); err != nil {
		return err
	}
	catalog, err := app.NewWithConfig(fleet.Inputs{}, store, true, false).Discover(ctx)
	if err != nil {
		return err
	}
	invalid := 0
	targets := catalog.ConfiguredTargets()
	for _, target := range targets {
		problem := target.Problem
		if problem == "" {
			session, err := catalog.OpenSession(ctx, target.Entry)
			if err != nil {
				problem = err.Error()
			} else {
				session.Close()
			}
		}
		if problem != "" {
			invalid++
			fmt.Fprintf(out, "%s  ·  %s\n", target.Name, problem)
		} else {
			fmt.Fprintf(out, "%s  ·  context %s  ·  valid\n", target.Name, target.Entry.ID.Context)
		}
	}
	if invalid != 0 {
		return fmt.Errorf("%d of %d configured targets could not be validated", invalid, len(targets))
	}
	fmt.Fprintf(out, "Valid fleet configuration  ·  %d targets\n", len(targets))
	return nil
}
