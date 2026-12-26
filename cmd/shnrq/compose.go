package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"shanraq.com/internal/scaffold"
)

func compose(args []string) error {
	fs := flag.NewFlagSet("compose", flag.ContinueOnError)
	check := fs.Bool("check", false, "check a blueprint without writing files")
	local := fs.String("local", "", "framework checkout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if (*check && fs.NArg() != 1) || (!*check && fs.NArg() != 2) {
		return errors.New("usage: shnrq compose [-local PATH] BLUEPRINT.json DIR or shnrq compose -check BLUEPRINT.json")
	}
	file, err := os.Open(fs.Arg(0))
	if err != nil {
		return err
	}
	defer file.Close()
	const limit = 128 << 10
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return err
	}
	if len(raw) > limit {
		return errors.New("blueprint exceeds 128 KiB")
	}
	b, err := scaffold.ReadBlueprint(raw)
	if err != nil {
		return err
	}
	if *check {
		fmt.Println("Blueprint valid.")
		return nil
	}
	dest, err := filepath.Abs(fs.Arg(1))
	if err != nil {
		return err
	}
	if _, err = os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		return errors.New("choose a new project directory")
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dest), ".compose-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	app := filepath.Join(tmp, "app")
	if err = scaffold.New(app, "example.com/"+b.Name, *local, installedVersion(), "api"); err != nil {
		return err
	}
	if err = populate(app, b, raw); err != nil {
		return err
	}
	if err = os.Mkdir(dest, 0700); err != nil {
		return err
	}
	if err = os.CopyFS(dest, os.DirFS(app)); err != nil {
		return fmt.Errorf("incomplete copy in %s: %w", dest, err)
	}
	fmt.Println("Generated a private PostgreSQL application. Read BUSINESS.md and inspect review.sql before running it.")
	return nil
}

// Project commands operate on the current module. Change it only inside this
// single-command CLI, and restore it before copying the completed project.
func populate(app string, b scaffold.Blueprint, raw []byte) (err error) {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	if err = os.Chdir(app); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.Chdir(cwd)) }()
	return b.Populate(raw)
}
