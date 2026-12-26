package resource

import (
	"context"
	"strings"

	shnrq "shanraq.com"
)

// AuditEvent describes a completed service action. It contains no request or
// response payload. TargetID is zero for collections and malformed item IDs.
// Status is the action result before any outer middleware or network errors.
type AuditEvent struct {
	RequestID string
	Subject   string
	Tenant    string
	Operation Operation
	TargetID  int64
	Status    int
}

// TenantServices routes each authenticated request to one protected service.
// Each entry must use its own store or a store scoped to its tenant on every
// operation. Sharing an unfiltered store does not isolate records.
type TenantServices[T, I any] struct {
	// Resolve looks up current membership from a trusted subject. Return an
	// empty name for nonmembers and an error for an unavailable directory.
	Resolve  func(ctx context.Context, subject string) (string, error)
	Services map[string]Service[T, I]
	// Audit is an optional synchronous observer. It must be concurrency safe
	// and must not panic. Use transactional storage for durable change logs.
	Audit func(AuditEvent)
}

// Routes registers the five protected operations at base.
func (t TenantServices[T, I]) Routes(base string) []shnrq.Endpoint {
	return t.Actions().Routes(base)
}

// Actions snapshots the service registry at startup. Membership and access
// policy are checked again for each request, including on reused connections.
func (t TenantServices[T, I]) Actions() shnrq.Resource {
	services := make(map[string]shnrq.Resource, len(t.Services))
	for name, svc := range t.Services {
		if strings.TrimSpace(name) != "" {
			services[name] = svc.Actions()
		}
	}
	resolve, audit := t.Resolve, t.Audit
	bind := func(op Operation, selectAction func(shnrq.Resource) shnrq.Action) shnrq.Action {
		return func(ctx context.Context, in shnrq.Input) (reply shnrq.Reply) {
			var tenant string
			if audit != nil {
				id, _ := targetID(op, in.Param)
				defer func() {
					status := reply.Status
					if status == 0 {
						// JetHTTP turns a panic during dispatch into a 500.
						status = 500
					}
					audit(AuditEvent{RequestID: in.ID, Subject: in.Subject, Tenant: tenant,
						Operation: op, TargetID: id, Status: status})
				}()
			}
			if strings.TrimSpace(in.Subject) == "" {
				return shnrq.Problem(401, "unauthorized", nil)
			}
			if resolve == nil {
				return shnrq.Problem(403, "forbidden", nil)
			}
			if ctx.Err() != nil {
				return shnrq.Problem(503, "unavailable", nil)
			}
			name, err := resolve(ctx, in.Subject)
			if err != nil || ctx.Err() != nil {
				return shnrq.Problem(503, "unavailable", nil)
			}
			r, ok := services[name]
			if !ok {
				return shnrq.Problem(403, "forbidden", nil)
			}
			tenant = name
			return selectAction(r)(ctx, in)
		}
	}
	return shnrq.Resource{
		List:    bind(List, func(r shnrq.Resource) shnrq.Action { return r.List }),
		Get:     bind(Get, func(r shnrq.Resource) shnrq.Action { return r.Get }),
		Create:  bind(Create, func(r shnrq.Resource) shnrq.Action { return r.Create }),
		Replace: bind(Replace, func(r shnrq.Resource) shnrq.Action { return r.Replace }),
		Delete:  bind(Delete, func(r shnrq.Resource) shnrq.Action { return r.Delete }),
	}
}
