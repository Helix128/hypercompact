package skills

// ExtraFile represents a companion file inside a skill directory (references/ or scripts/).
type ExtraFile struct {
	RelPath string `json:"rel_path"`
	Kind    string `json:"kind"` // "reference" | "script"
	Content string `json:"content"`
}

// SkillNode is a single addressable module inside a parsed SkillDoc tree.
type SkillNode struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Kind    string `json:"kind"` // "section" | "reference" | "script"
	Summary string `json:"summary"`
	RelPath string `json:"rel_path,omitempty"`
	Content string `json:"content"`
	Tokens  int    `json:"tokens"`
}

// NodeOutline is the compact Level-1 tree entry returned before opening a module.
type NodeOutline struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Kind    string `json:"kind"`
	Summary string `json:"summary"`
	Tokens  int    `json:"tokens"`
}

// SkillDoc is a parsed skill with its metadata, content hash, and modular tree nodes.
type SkillDoc struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	SourcePath  string      `json:"source_path"`
	RootDir     string      `json:"root_dir"`
	ContentHash string      `json:"content_hash"`
	TotalTokens int         `json:"total_tokens"`
	Nodes       []SkillNode `json:"nodes"`
}

// Index holds all indexed skills for offline search and lazy tree loading.
type Index struct {
	Version   int        `json:"version"`
	UpdatedAt string     `json:"updated_at"`
	Skills    []SkillDoc `json:"skills"`
}

// SearchHit is a ranked search result with compact Level-1 tree outlines.
type SearchHit struct {
	SkillID     string        `json:"skill_id"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Score       float64       `json:"score"`
	TotalTokens int           `json:"total_tokens"`
	Tree        []NodeOutline `json:"tree"`
}

// OpenResult contains the requested Level-2 module contents plus remaining outlines.
type OpenResult struct {
	SkillID      string        `json:"skill_id"`
	Name         string        `json:"name"`
	Loaded       []SkillNode   `json:"loaded"`
	LoadedTokens int           `json:"loaded_tokens"`
	TotalTokens  int           `json:"total_tokens"`
	Remaining    []NodeOutline `json:"remaining"`
}
