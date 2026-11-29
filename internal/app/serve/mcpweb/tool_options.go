package mcpweb

// ToolOptions holds the plain-data configuration for the serve mcp surface.
type ToolOptions struct {
	Host       string
	Port       int
	Token      string
	Tools      string
	EditFormat string
	ReadDirs   []string
	WriteDirs  []string
	ShellAllow []string
	Approval   string
	Yolo       bool
	Auto       bool
	Debug      bool
}
