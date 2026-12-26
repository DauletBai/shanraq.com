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
  shnrq new [-local PATH] DIR [MODULE] --template web|api
  shnrq compose -check BLUEPRINT.json            Validate a business application plan
  shnrq compose [-local PATH] BLUEPRINT.json DIR  Create a PostgreSQL application
  shnrq doctor     Diagnose module, configuration, wiring and startup
  shnrq routes     List registered HTTP patterns without listening
  shnrq check      Run doctor, formatting checks, go vet and tests
  shnrq page SLUG  Create a public HTML page at /SLUG
  shnrq resource NAME FIELD:TYPE ...
  shnrq html NAME  Generate a typed text page from views/native/NAME.html
  shnrq json NAME  Regenerate the typed JSON response encoder
  shnrq notification NAME  Create localized email and inbox templates
  shnrq admin NAME [--postgres]   Generate a local preview or persistent HTTPS admin
  shnrq wire
  shnrq openapi    Print the generated resource API as OpenAPI 3.1 JSON
  shnrq evolve NAME FIELD:TYPE ...  Diff the complete schema and generate migrations
  shnrq migrate    Print transactional PostgreSQL migration SQL
  shnrq seed       Print transactional development seed SQL

Run project commands from the generated module root. Use only trusted projects.
Types: string, int64, bool, uuid, date, datetime, decimal, money, jsonb, enum(a,b), string[], int64[], bool[], ref(table), one(table), many(table). Append ? for nullable fields. Example: shnrq resource products name:string price_tiyn:int64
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
	case "doctor", "routes", "check":
		if len(args) != 1 {
			return errors.New(usage)
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return dev.Run(ctx, args[0])
	case "compose":
		return compose(args[1:])
	case "new":
		fs := flag.NewFlagSet("new", flag.ContinueOnError)
		local := fs.String("local", "", "framework checkout")
		kind := fs.String("template", "", "starter template (web by default or api)")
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
		if *kind != "" && *kind != "web" && *kind != "api" {
			return fmt.Errorf("unknown template %q, choose web or api", *kind)
		}
		if len(paths) == 1 && *kind != "" {
			paths = append(paths, "example.com/"+filepath.Base(filepath.Clean(paths[0])))
		}
		if len(paths) != 2 {
			return errors.New("usage: shnrq new [-local PATH] DIR MODULE\nExample: shnrq new shop example.com/shop or shnrq new shop --template web")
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
	case "html":
		if len(args) == 2 {
			return scaffold.HTML(args[1])
		}
	case "json":
		if len(args) == 2 {
			return scaffold.JSON(args[1])
		}
	case "openapi":
		if len(args) != 1 {
			return errors.New("usage: shnrq openapi")
		}
		data, err := scaffold.OpenAPI()
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(append(data, '\n'))
		return err
	case "admin":
		if len(args) == 3 && args[2] == "--postgres" {
			if err := scaffold.PostgresAdmin(args[1]); err != nil {
				return err
			}
			fmt.Printf("Generated cmd/admin_%s. Install github.com/jackc/pgx/v5/stdlib, apply migrations and bootstrap an owner. See docs/application.md.\n", args[1])
			return nil
		}
		if len(args) != 2 {
			return errors.New("usage: shnrq admin NAME [--postgres]")
		}
		if err := scaffold.Admin(args[1]); err != nil {
			return err
		}
		fmt.Printf("Run go run ./cmd/admin_%s for a temporary local preview.\n", args[1])
		return nil
	case "evolve":
		if len(args) >= 3 {
			return scaffold.Evolve(args[1], args[2:])
		}
		return errors.New("usage: shnrq evolve NAME FIELD:TYPE ...")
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
