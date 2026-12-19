// Command shnrq creates and develops Go web applications.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"shanraq.com/internal/dev"
	"shanraq.com/internal/scaffold"
	"shanraq.com/postgres"
)

const usage = `Shanraq.com — Web Framework

  shnrq version [-json]  Print the CLI version, revision and build platform
  shnrq new [-local /path/to/shanraq.com] DIR MODULE
  shnrq new [-local PATH] DIR [MODULE] --template ecommerce
  shnrq dev [-addr 127.0.0.1:8080]  Rebuild and refresh the browser on save
  shnrq doctor     Diagnose module, configuration, wiring and startup
  shnrq routes     List registered HTTP patterns without listening
  shnrq openapi    Print the versioned OpenAPI document as JSON
  shnrq check      Run doctor, formatting checks, go vet and tests
  shnrq ready [flags] URL  Wait for a running application to pass both probes
  shnrq rollout [flags] URL  Switch releases and roll back on failed verification
  shnrq supervise [flags] BINARY  Route to healthy replicas of one release and recover failed processes
  shnrq failover [flags] ORIGIN ORIGIN ...  Route one release across independent application hosts
  shnrq page SLUG  Create a public HTML page at /SLUG
  shnrq resource NAME FIELD:TYPE ...
  shnrq json NAME  Regenerate the typed JSON response encoder
  shnrq notification NAME  Create localized email and inbox templates
  shnrq wire
  shnrq migrate    Print transactional PostgreSQL migration SQL
  shnrq seed       Print transactional development seed SQL

Run project commands from the generated module root. Use only trusted projects.
Types: string, int64, bool. Example: shnrq resource products name:string price_tiyn:int64
A tiyn is the minor unit of the Kazakhstani tenge (100 tiyn = 1 KZT).
`

func run(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(usage)
		return nil
	}
	switch args[0] {
	case "version", "--version":
		if len(args) == 1 || len(args) == 2 && args[1] == "-json" {
			return printVersion(os.Stdout, len(args) == 2)
		}
	case "ready", "rollout", "supervise", "failover":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if args[0] == "failover" {
			return runFailover(ctx, args[1:], os.Stdout)
		}
		if args[0] == "supervise" {
			return runSupervise(ctx, args[1:], os.Stdout)
		}
		if args[0] == "rollout" {
			return runRollout(ctx, args[1:], os.Stdout)
		}
		return runReady(ctx, args[1:], os.Stdout)
	case "dev", "doctor", "routes", "openapi", "check":
		var addr string
		if args[0] == "dev" {
			fs := flag.NewFlagSet("dev", flag.ContinueOnError)
			fs.StringVar(&addr, "addr", "", "local listen address (defaults to HTTP_ADDR)")
			if err := fs.Parse(args[1:]); err != nil {
				return err
			}
			if fs.NArg() != 0 {
				return errors.New(usage)
			}
		} else if len(args) != 1 {
			return errors.New(usage)
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return dev.Run(ctx, args[0], addr)
	case "new":
		fs := flag.NewFlagSet("new", flag.ContinueOnError)
		local := fs.String("local", "", "framework checkout")
		kind := fs.String("template", "", "starter template (ecommerce)")
		// Allow template flags before or after the project path.
		var paths []string
		for rest := args[1:]; len(rest) > 0; {
			if err := fs.Parse(rest); err != nil {
				return err
			}
			if fs.NArg() == 0 {
				break
			}
			paths = append(paths, fs.Arg(0))
			rest = fs.Args()[1:]
		}
		if *kind != "" && *kind != "ecommerce" {
			return fmt.Errorf("unknown template %q, choose ecommerce", *kind)
		}
		if len(paths) == 1 && *kind == "ecommerce" {
			paths = append(paths, "example.com/"+filepath.Base(filepath.Clean(paths[0])))
		}
		if len(paths) != 2 {
			return errors.New("usage: shnrq new [-local PATH] DIR MODULE\nExample: shnrq new shop example.com/shop or shnrq new shop --template ecommerce")
		}
		return scaffold.New(paths[0], paths[1], *local, installedVersion(), *kind)
	case "page":
		if len(args) == 2 {
			return scaffold.Page(args[1])
		}
	case "notification":
		if len(args) == 2 {
			return scaffold.Notification(args[1])
		}
	case "json":
		if len(args) == 2 {
			return scaffold.JSON(args[1])
		}
	case "resource":
		if len(args) >= 3 {
			return scaffold.Resource(args[1], args[2:])
		}
		return errors.New("usage: shnrq resource NAME FIELD:TYPE ...\nExample: shnrq resource products name:string price_tiyn:int64 active:bool")
	case "migrate", "seed":
		if len(args) == 1 {
			dir := "migrations"
			if args[0] == "seed" {
				dir = "seeds"
			}
			script, err := postgres.Script(os.DirFS("."), dir)
			if err != nil {
				return err
			}
			_, err = fmt.Print(script)
			return err
		}
	case "wire":
		if len(args) == 1 {
			return scaffold.Wire()
		}
	}
	return errors.New(usage)
}

func main() {
	if err := run(os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
