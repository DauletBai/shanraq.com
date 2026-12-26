package resource

import (
	"context"
	"strconv"
	"strings"

	shnrq "shanraq.com"
	"shanraq.com/jethttp"
	"shanraq.com/validation"
)

// Operation describes the registered action, independent of client-supplied data.
type Operation string

const (
	List    Operation = "list"
	Get     Operation = "get"
	Create  Operation = "create"
	Replace Operation = "replace"
	Delete  Operation = "delete"
)

// Policy decides access for an authenticated subject. ID is zero for List and
// Create. Grant List only when the store is scoped to all rows the caller may see.
type Policy func(ctx context.Context, subject string, op Operation, id int64) bool

// ByPermission maps each operation to a required effective grant. Missing
// operations, mismatched subjects and listeners without ResolveBearer deny access.
func ByPermission(required map[Operation]string) Policy {
	rules := make(map[Operation]string, len(required))
	for op, permission := range required {
		if strings.TrimSpace(permission) != "" {
			rules[op] = permission
		}
	}
	return func(ctx context.Context, subject string, op Operation, _ int64) bool {
		return jethttp.Permitted(ctx, subject, rules[op])
	}
}

// ByRole looks up a subject's current role on every request. Unknown and empty
// roles have no permissions. Changes to grants require building a new policy.
func ByRole(resolve func(context.Context, string) string, grants map[string][]Operation) Policy {
	allowed := make(map[string]map[Operation]bool, len(grants))
	for role, ops := range grants {
		if role == "" {
			continue
		}
		allowed[role] = make(map[Operation]bool, len(ops))
		for _, op := range ops {
			allowed[role][op] = true
		}
	}
	return func(ctx context.Context, subject string, op Operation, _ int64) bool {
		return resolve != nil && strings.TrimSpace(subject) != "" && allowed[resolve(ctx, subject)][op]
	}
}

// Service binds a model decoder and application rules to a store. It is safe
// to share when the supplied functions and store are safe for concurrent use.
// The zero value denies access. Use Routes or Actions for every protected path.
type Service[T, I any] struct {
	db     Store[T, I]
	decode func(shnrq.Input) (I, shnrq.Reply)
	allow  Policy
	check  func(I) map[string]string
}

// NewService applies rules to creates and full replacements after decoding.
func NewService[T, I any](db Store[T, I], decode func(shnrq.Input) (I, shnrq.Reply), allow Policy, rules ...validation.Field[I]) Service[T, I] {
	return Service[T, I]{db, decode, allow, validation.Schema(rules...)}
}

// Actions checks authorization before decoding, validation or storage.
// The action's registered operation determines the permission, even on HEAD.
func (s Service[T, I]) Actions() shnrq.Resource {
	r := shnrq.CRUD(s.db, func(in shnrq.Input) (I, shnrq.Reply) {
		v, bad := s.decode(in)
		if bad.Status == 0 {
			if fields := s.check(v); len(fields) > 0 {
				return v, shnrq.Problem(422, "validation_failed", fields)
			}
		}
		return v, bad
	})
	guard := func(op Operation, next shnrq.Action) shnrq.Action {
		return func(ctx context.Context, in shnrq.Input) shnrq.Reply {
			if strings.TrimSpace(in.Subject) == "" {
				return shnrq.Problem(401, "unauthorized", nil)
			}
			id, valid := targetID(op, in.Param)
			if !valid {
				return shnrq.Problem(400, "invalid_item", nil)
			}
			if s.allow == nil || !s.allow(ctx, in.Subject, op, id) {
				return shnrq.Problem(403, "forbidden", nil)
			}
			return next(ctx, in)
		}
	}
	return shnrq.Resource{
		List:    guard(List, r.List),
		Get:     guard(Get, r.Get),
		Create:  guard(Create, r.Create),
		Replace: guard(Replace, r.Replace),
		Delete:  guard(Delete, r.Delete),
	}
}

// Routes registers all five guarded CRUD actions at base.
func (s Service[T, I]) Routes(base string) []shnrq.Endpoint { return s.Actions().Routes(base) }

func targetID(op Operation, param []byte) (int64, bool) {
	if op == List || op == Create {
		return 0, true
	}
	if len(param) == 0 || param[0] < '1' || param[0] > '9' {
		return 0, false
	}
	id, err := strconv.ParseInt(string(param), 10, 64)
	if err != nil {
		return 0, false
	}
	return id, true
}
