package qa

// AskCommand 是问答助手的输入。
type AskCommand struct {
	ConversationID   string
	Question         string
	KnowledgeBaseIDs []string
}

// AskResult 是问答助手的输出。
type AskResult struct {
	Answer  string
	TurnID  string
	Tips    []string
	Sources []Source
}

// Source 是答案引用的检索来源。
type Source struct {
	Index      int
	KBID       string
	DocumentID string
	Content    string
	Score      float64
	Metadata   map[string]string
}
