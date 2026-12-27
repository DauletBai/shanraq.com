package scaffold

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"shanraq.com/postgres"
	"shanraq.com/resource/admin"
)

// Blueprint is the portable, data-only input for Studio and shnrq compose.
type Blueprint struct {
	Version int         `json:"version"`
	Name    string      `json:"name"`
	Models  []ModelPlan `json:"models"`
}

type ModelPlan struct {
	Name     string          `json:"name"`
	Fields   []FormField     `json:"fields"`
	Workflow *admin.Workflow `json:"workflow,omitempty"`
}

type FormField struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Label string `json:"label,omitempty"`
	Min   string `json:"min,omitempty"`
	Max   string `json:"max,omitempty"`
}

// Keep integer limits as strings in JSON to preserve all 64 bits in the editor.
// Only canonical decimal integers may become Go literals.
func (f FormField) bounds() error {
	if f.Min == "" && f.Max == "" {
		return nil
	}
	kind := strings.TrimSuffix(f.Type, "?")
	if kind != "money" && kind != "string" && kind != "int64" {
		return errors.New("limits require text, money or integer fields")
	}
	var low int64
	for i, n := range []string{f.Min, f.Max} {
		if n == "" {
			continue
		}
		v, err := strconv.ParseInt(n, 10, 64)
		if err != nil || strconv.FormatInt(v, 10) != n || (kind == "string" && v < 0) {
			return errors.New("use integer limits and non-negative text lengths")
		}
		if i == 0 {
			low = v
		}
		if i == 1 && f.Min != "" && v < low {
			return errors.New("maximum must be at least the minimum")
		}
	}
	return nil
}

type boundField struct {
	FormField
	Go             string
	Text, Nullable bool
}

type businessForm struct {
	ModelPlan
	Path   string
	Bounds []boundField
	Text   bool
}

func (m ModelPlan) form(project string) businessForm {
	form := businessForm{ModelPlan: m, Path: "example.com/" + project + "/internal/" + m.Name}
	for _, f := range m.Fields {
		if f.Min == "" && f.Max == "" {
			continue
		}
		name := ""
		for _, part := range strings.Split(f.Name, "_") {
			name += strings.ToUpper(part[:1]) + part[1:]
		}
		text := strings.TrimSuffix(f.Type, "?") == "string"
		form.Bounds = append(form.Bounds, boundField{f, name, text, strings.HasSuffix(f.Type, "?")})
		form.Text = form.Text || text
	}
	return form
}

func (m ModelPlan) specs() []string {
	specs := make([]string, len(m.Fields))
	for i, f := range m.Fields {
		specs[i] = f.Name + ":" + f.Type
	}
	return specs
}

var projectSlug = regexp.MustCompile("^[a-z][a-z0-9-]{0,47}$")

// ReadBlueprint validates the complete graph before creating a directory.
// The model order is stable among independent branches.
func ReadBlueprint(raw []byte) (Blueprint, error) {
	var b Blueprint
	if err := json.Unmarshal(raw, &b, json.RejectUnknownMembers(true)); err != nil {
		return Blueprint{}, fmt.Errorf("invalid blueprint: %w", err)
	}
	if b.Version != 1 || !projectSlug.MatchString(b.Name) || len(b.Models) < 1 || len(b.Models) > 12 {
		return Blueprint{}, errors.New("expected blueprint v1, a lowercase project slug and 1–12 models")
	}
	// Missing or null approval must never silently turn a review into a direct change.
	var policy struct {
		Models []struct {
			Workflow struct {
				Rules []struct {
					Approval *bool `json:"approval"`
				} `json:"rules"`
			} `json:"workflow"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &policy); err != nil {
		return Blueprint{}, err
	}
	for i, m := range policy.Models {
		for _, r := range m.Workflow.Rules {
			if r.Approval == nil {
				return Blueprint{}, fmt.Errorf("%s: set approval to true or false on every transition", b.Models[i].Name)
			}
		}
	}
	tables := map[string]bool{}
	deps := map[string][]string{}
	byName := map[string]ModelPlan{}
	for _, m := range b.Models {
		if tables[m.Name] {
			return Blueprint{}, fmt.Errorf("duplicate table %q", m.Name)
		}
		tables[m.Name] = true
		byName[m.Name] = m
		for _, f := range m.Fields {
			if err := f.bounds(); err != nil {
				return Blueprint{}, fmt.Errorf("%s.%s: %w", m.Name, f.Name, err)
			}
			if !identifier.MatchString(f.Name) || len(f.Label) > 160 || strings.IndexFunc(f.Label, unicode.IsControl) >= 0 {
				return Blueprint{}, fmt.Errorf("%s: invalid field name or label %q", m.Name, f.Name)
			}
		}
		s, err := parse(m.Name, m.specs())
		if err != nil {
			return Blueprint{}, fmt.Errorf("%s: %w", m.Name, err)
		}
		var fields, links []admin.Field
		for _, f := range s.Fields {
			if f.Target != "" {
				deps[m.Name] = append(deps[m.Name], f.Target)
			}
			fields = append(fields, admin.Field{Name: f.Name, Kind: f.Kind, Nullable: f.Nullable, Target: f.Target, Options: f.Options})
		}
		for _, f := range s.Links {
			if tables[f.Table] {
				return Blueprint{}, fmt.Errorf("duplicate table %q", f.Table)
			}
			tables[f.Table] = true
			deps[m.Name] = append(deps[m.Name], f.Target)
			links = append(links, admin.Field{Name: f.Name, Kind: f.Kind, Target: f.Target})
		}
		if w := m.Workflow; w != nil {
			if w.OnApplied != "" || w.CustomerField != "" || w.Reference != "" {
				return Blueprint{}, errors.New("configure tasks, business keys and customer directories in trusted application code")
			}
			if err := admin.CheckWorkflow(fields, links, *w); err != nil {
				return Blueprint{}, fmt.Errorf("%s: %w", m.Name, err)
			}
		}
	}
	var ordered []ModelPlan
	state := map[string]int{}
	var visit func(string) error
	visit = func(name string) error {
		if state[name] == 2 {
			return nil
		}
		if state[name] == 1 {
			return fmt.Errorf("circular relationship through %q", name)
		}
		m, ok := byName[name]
		if !ok {
			return fmt.Errorf("missing related model %q", name)
		}
		state[name] = 1
		for _, dep := range deps[name] {
			if err := visit(dep); err != nil {
				return err
			}
		}
		state[name] = 2
		ordered = append(ordered, m)
		return nil
	}
	for _, m := range b.Models {
		if err := visit(m.Name); err != nil {
			return Blueprint{}, err
		}
	}
	b.Models = ordered
	return b, nil
}

// Populate runs only in a fresh staging module created by the CLI.
func (b Blueprint) Populate(raw []byte) error {
	for _, m := range b.Models {
		if err := Resource(m.Name, m.specs()); err != nil {
			return err
		}
		dir := filepath.Join("internal", m.Name)
		spec, err := manifest(dir, m.Name)
		if err != nil {
			return err
		}
		spec.Desk = true
		fields, err := render("admin_fields.go", spec)
		if err != nil {
			return err
		}
		desk := filepath.Join(dir, "desk")
		if err := os.Mkdir(desk, 0755); err != nil {
			return err
		}
		source, err := render("business.go", m.form(b.Name))
		if err != nil {
			return err
		}
		if err = writeNew(map[string][]byte{filepath.Join(desk, "business.go"): source, filepath.Join(desk, "fields_gen.go"): fields}); err != nil {
			return err
		}
	}
	if err := CheckWire(); err != nil {
		return err
	}
	tests, err := render("workspace_test.go", b)
	if err != nil {
		return err
	}
	entry, err := render("workspace.go", b)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Join("cmd", "workspace"), 0755); err != nil {
		return err
	}
	sql, err := postgres.Script(os.DirFS("."), "migrations")
	if err != nil {
		return err
	}
	plan, err := render("cloud.json", b)
	if err != nil {
		return err
	}
	guide, err := render("BUSINESS.md", b)
	if err != nil {
		return err
	}
	if _, err = goOutput(".", "mod", "edit", "-require=github.com/jackc/pgx/v5@v5.13.0"); err != nil {
		return err
	}
	return writeNew(map[string][]byte{
		"cmd/workspace/main.go":      entry,
		"cmd/workspace/main_test.go": tests,
		"blueprint.json":             raw, "review.sql": []byte(sql),
		"cloud.plan.json": plan, "BUSINESS.md": guide,
	})
}
