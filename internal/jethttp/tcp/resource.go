package tcp

// Resource groups conventional JSON actions. Only populated actions are
// registered. A collection GET lists items and an item GET reads one item.
// Each GET also accepts HEAD, so read actions should have no side effects.
type Resource struct {
	List, Create                Action
	Get, Replace, Patch, Delete Action
}

// Routes expands a resource at a literal collection path such as /books.
// NewAPI validates the result and rejects collisions with other routes.
func (r Resource) Routes(collection string) []Endpoint {
	item := collection + "/{id}"
	if collection == "/" {
		item = "/{id}"
	}
	var out []Endpoint
	for _, ep := range [...]Endpoint{
		{"GET", collection, r.List},
		{"POST", collection, r.Create},
		{"GET", item, r.Get},
		{"PUT", item, r.Replace},
		{"PATCH", item, r.Patch},
		{"DELETE", item, r.Delete},
	} {
		if ep.Handle != nil {
			out = append(out, ep)
		}
	}
	return out
}
