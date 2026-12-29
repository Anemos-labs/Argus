package codemap

type reference struct {
	Path string `json:"path"`
	Name string `json:"name,omitempty"` // Go alias, Python member, TS alias pattern
}

type file struct {
	OID     string      `json:"oid"`
	Size    int         `json:"size"`
	Name    string      `json:"name,omitempty"` // Go package or module
	Imports []reference `json:"imports,omitempty"`
	Defs    []string    `json:"defs,omitempty"` // package-level Go declarations
	Uses    []string    `json:"uses,omitempty"` // unqualified and qualified Go references
	BaseURL string      `json:"base_url,omitempty"`
	Partial bool        `json:"partial,omitempty"`
}

type snapshot struct {
	Version int              `json:"version"`
	Scope   string           `json:"scope"`
	Base    string           `json:"base"`
	Files   map[string]*file `json:"files"`
	Skipped int              `json:"skipped"`
}

type graph struct {
	paths   []string
	links   []Link
	partial bool
}

type Link struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
}
