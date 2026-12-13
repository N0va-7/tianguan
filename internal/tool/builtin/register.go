package builtin

import "tianguan/internal/tool"

// RegisterAll registers the M1 basic local tool group.
func RegisterAll(r *tool.Registry) {
	r.MustRegister(fileRead{})
	r.MustRegister(fileWrite{})
	r.MustRegister(fileEdit{})
	r.MustRegister(mkdir{})
	r.MustRegister(globTool{})
	r.MustRegister(bashTool{})
	r.MustRegister(grepTool{})
	r.MustRegister(webfetchTool{})
	r.MustRegister(websearchTool{})
}
