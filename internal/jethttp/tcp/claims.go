package tcp

import (
	"context"
	"slices"
)

// Claims contains the verified subject and effective grants for one request.
// Returned slices must remain immutable. The server never stores the token.
type Claims struct {
	Subject            string
	Roles, Permissions []string
}

type claimsKey struct{}

// CurrentClaims returns an independent copy, safe for application code to edit.
func CurrentClaims(ctx context.Context) (Claims, bool) {
	c, ok := ctx.Value(claimsKey{}).(Claims)
	c.Roles = slices.Clone(c.Roles)
	c.Permissions = slices.Clone(c.Permissions)
	return c, ok
}

// Permitted checks a verified subject without copying its grants.
func Permitted(ctx context.Context, subject, permission string) bool {
	c, ok := ctx.Value(claimsKey{}).(Claims)
	return ok && subject != "" && subject == c.Subject && permission != "" && slices.Contains(c.Permissions, permission)
}
