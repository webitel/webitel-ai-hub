package aiprovider

// Document is one rerank candidate. The query stays on RerankRequest.Query.
type Document struct {
	ID   string
	Text string
}

// RerankRequest is the input for RerankClient.Rerank.
type RerankRequest struct {
	Query     string
	Documents []Document
}

// RerankResponse is the output of RerankClient.Rerank.
type RerankResponse struct {
	Hits []RankHit
	Meta Meta
}

// ResponseMeta implements MetaProvider.
func (r RerankResponse) ResponseMeta() Meta { return r.Meta }

// RankHit is one reranked document.
type RankHit struct {
	Index int
	ID    string
	Score float64
}
