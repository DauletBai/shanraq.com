package jethttp

import (
	template "shanraq.com/jettmpl/layout"

	"shanraq.com/internal/jethttp/tcp"
)

// HTML renders a trusted template with contextual escaping for GET and HEAD.
// Pages are limited to 64 KiB and sent with a restrictive content policy.
// Never convert user input to trusted template.HTML or edit the rendered Body.
func HTML(t *template.Template, data any) Reply { return tcp.HTML(t, data) }
