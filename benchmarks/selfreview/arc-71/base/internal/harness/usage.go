package harness

const Model = "chatgpt/gpt-6.3-astra"

type GroupBreakdown struct {
	Items []GroupUsage
}

type GroupUsage struct {
	Focus string
	Usage Stats
}

type Stats struct {
	// Groups is available in-process only and never enters benchmark archives.
	Groups       *GroupBreakdown `json:"-"`
	Workers      int             `json:"workers"`
	Steps        int             `json:"steps"`
	InputTokens  int             `json:"input_tokens"` // includes cache reads and writes
	CacheReads   int             `json:"cache_read_tokens"`
	OutputTokens int             `json:"output_tokens"`
	CostUSD      float64         `json:"cost_usd"` // amount billed per token
	ListUSD      float64         `json:"list_usd"` // usage priced at the API list price
	Plan         bool            `json:"plan"`
	Error        bool            `json:"error"`
}
