package auth

import (
	"net/http"
	"strings"
)

type rule struct {
	method string // "" = any
	prefix string // path prefix; ending in "/" matches the subtree
	exact  bool
	suffix string // optional required path suffix
	role   Role
	public bool
}

// Rules are checked in order; the first match wins. Anything that matches no
// rule needs an administrator, so a forgotten route fails closed.
var rules = []rule{
	{prefix: "/static/", public: true},
	{prefix: "/login", exact: true, public: true},
	{prefix: "/oidc/", public: true},
	{prefix: "/logout", exact: true, method: http.MethodPost, role: RoleViewer},

	// Operators: submitting jobs, the output files.
	{prefix: "/run", role: RoleOperator},
	{prefix: "/files", role: RoleOperator},
	{prefix: "/csv/", role: RoleOperator},
	{prefix: "/api/jobs/", suffix: "/csv", role: RoleOperator},
	{prefix: "/api/jobs", exact: true, method: http.MethodPost, role: RoleOperator},
	{prefix: "/api/available_tools", exact: true, role: RoleOperator},
	{prefix: "/api/selected_tool/", role: RoleOperator},

	// Viewers: job history and job output.
	{prefix: "/", exact: true, method: http.MethodGet, role: RoleViewer},
	{prefix: "/history/rows", exact: true, method: http.MethodGet, role: RoleViewer},
	{prefix: "/jobs", method: http.MethodGet, role: RoleViewer},
	{prefix: "/api/jobs", method: http.MethodGet, role: RoleViewer},

	// Administrators: tools, connections, hooks, settings, authentication.
	{prefix: "/settings", role: RoleAdmin},
	{prefix: "/hooks", role: RoleAdmin},
	{prefix: "/editors", role: RoleAdmin},
	{prefix: "/editor-settings", role: RoleAdmin},
	{prefix: "/connections", role: RoleAdmin},
	{prefix: "/tools", role: RoleAdmin},
	{prefix: "/security", role: RoleAdmin},
	{prefix: "/api/tool_files", role: RoleAdmin},
	{prefix: "/api/global_hooks", role: RoleAdmin},
	{prefix: "/api/settings", role: RoleAdmin},
	{prefix: "/api/editors", role: RoleAdmin},
	{prefix: "/api/editor_settings", role: RoleAdmin},
	{prefix: "/api/connections", role: RoleAdmin},
}

// Required returns the minimum role for a request and whether it is public.
// explicit is false when no rule matched (the administrator default applies).
func Required(method, path string) (role Role, public, explicit bool) {
	for _, r := range rules {
		if r.method != "" && r.method != method {
			continue
		}
		if r.exact {
			if path != r.prefix {
				continue
			}
		} else if !strings.HasPrefix(path, r.prefix) {
			continue
		}
		if r.suffix != "" && !strings.HasSuffix(path, r.suffix) {
			continue
		}
		return r.role, r.public, true
	}
	return RoleAdmin, false, false
}
